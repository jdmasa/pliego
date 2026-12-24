package edit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"pliego/internal/media"
	"pliego/internal/model"
	"pliego/internal/project"
	"pliego/internal/yamlio"
)

// Photo uploads (editor.md §8): original bytes stored unchanged under
// images/, deduplicated by sha256, names cleaned with the importer's rules
// and never overwritten ("name (2).jpg").

// Uploaded is the answer of POST …/images (editor.md §8.2).
type Uploaded struct {
	Path         string  `json:"path"`
	Created      bool    `json:"created"`
	DuplicateOf  *string `json:"duplicate_of"`
	OriginalName string  `json:"original_name"`
	Media        any     `json:"media"`
}

// accepted are the upload formats Pliego can draw.
var accepted = map[string]bool{media.FormatJPEG: true, media.FormatPNG: true, media.FormatTIFF: true,
	media.FormatGIF: true, media.FormatWebP: true, media.FormatBMP: true}

// sniffUpload returns the format of an upload; unknown files that are
// recognised get "pdf" or "psd".
func sniffUpload(head []byte) string {
	f := media.Sniff(head)
	if f != media.FormatUnknown {
		return f
	}
	switch {
	case bytes.HasPrefix(head, []byte("%PDF")):
		return "pdf"
	case bytes.HasPrefix(head, []byte("8BPS")):
		return "psd"
	}
	return media.FormatUnknown
}

func unsupported(name, format string) *Error {
	msg := name + " is not a photo Pliego can use (JPEG, PNG, TIFF, GIF, WebP or BMP)"
	switch format {
	case media.FormatHEIC:
		msg = name + " is in HEIC format, which Pliego can't use yet; save it as JPEG"
	case media.FormatAVIF:
		msg = name + " is in AVIF format, which Pliego can't use yet; save it as JPEG"
	}
	return errf(http.StatusUnsupportedMediaType, "unsupported_media", "%s", msg).with("format", format)
}

// safeDir creates a project folder and checks it stays inside the project.
func safeDir(projectDir, relDir string) (string, error) {
	if err := model.ValidRelPath(relDir); err != nil {
		return "", errf(http.StatusForbidden, "forbidden", "invalid folder %q", relDir)
	}
	full := filepath.Join(projectDir, filepath.FromSlash(relDir))
	if err := os.MkdirAll(full, 0o755); err != nil {
		return "", errf(http.StatusInternalServerError, "io", "cannot create %s: %v", relDir, err)
	}
	real, err := project.Resolve(projectDir, relDir)
	if err != nil {
		return "", errf(http.StatusForbidden, "forbidden", "%s leads outside the project folder", relDir)
	}
	return real, nil
}

// spool streams r into a temp file in dir, hashing it. It fails with
// too_large past max bytes.
func spool(dir string, r io.Reader, max int64) (tmp string, sum string, n int64, err error) {
	f, err := os.CreateTemp(dir, ".upload-*.tmp")
	if err != nil {
		return "", "", 0, errf(http.StatusInternalServerError, "io", "cannot create a temporary file: %v", err)
	}
	name := f.Name()
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(name)
		}
	}()
	h := sha256.New()
	n, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(r, max+1))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return "", "", n, errf(http.StatusRequestEntityTooLarge, "too_large", "the file is larger than %s", sizeText(max)).with("limit", max)
		}
		return "", "", n, errf(http.StatusBadRequest, "bad_request", "the upload was interrupted: %v", err)
	}
	if n > max {
		return "", "", n, errf(http.StatusRequestEntityTooLarge, "too_large", "the file is larger than %s", sizeText(max)).with("limit", max)
	}
	if err := f.Sync(); err != nil {
		return "", "", n, errf(http.StatusInternalServerError, "io", "cannot write the file: %v", err)
	}
	if err := f.Close(); err != nil {
		return "", "", n, errf(http.StatusInternalServerError, "io", "cannot write the file: %v", err)
	}
	ok = true
	return name, hex.EncodeToString(h.Sum(nil)), n, nil
}

// fileHash returns the sha256 of a project file, cached by (size, mtime). b.mu held.
func (b *bookState) fileHash(rel, full string, st os.FileInfo) (string, error) {
	if e, ok := b.hashes[rel]; ok && e.size == st.Size() && e.mtime == st.ModTime().UnixNano() {
		return e.sum, nil
	}
	f, err := os.Open(full)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	b.hashes[rel] = hashEntry{size: st.Size(), mtime: st.ModTime().UnixNano(), sum: sum}
	return sum, nil
}

// storeFile moves a spooled temp file into relDir under a free version of
// name, unless a file with the same bytes is already there. b.mu held.
func (b *bookState) storeFile(relDir, fullDir, name, tmp, sum string, size int64) (rel string, created bool, dup *string, err error) {
	ents, err := os.ReadDir(fullDir)
	if err != nil {
		os.Remove(tmp)
		return "", false, nil, errf(http.StatusInternalServerError, "io", "cannot list %s: %v", relDir, err)
	}
	taken := map[string]bool{}
	for _, de := range ents {
		n := de.Name()
		taken[strings.ToLower(n)] = true
		if de.IsDir() || strings.HasPrefix(n, ".") {
			continue
		}
		info, err := de.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() != size {
			continue
		}
		r := relDir + "/" + n
		h, err := b.fileHash(r, filepath.Join(fullDir, n), info)
		if err == nil && h == sum {
			os.Remove(tmp)
			return r, false, &r, nil
		}
	}
	base := model.SafeFileName(name, "photo"+strings.ToLower(path.Ext(name)))
	if strings.HasPrefix(base, ".") {
		base = "_" + base
	}
	for i := 1; i < 100000; i++ {
		n := model.NumberedName(base, i)
		if taken[strings.ToLower(n)] {
			continue
		}
		dst := filepath.Join(fullDir, n)
		if err := yamlio.Rename(tmp, dst); err != nil {
			os.Remove(tmp)
			return "", false, nil, errf(http.StatusInternalServerError, "io", "could not write %s/%s: %v", relDir, n, err)
		}
		r := relDir + "/" + n
		if st, err := os.Stat(dst); err == nil {
			b.hashes[r] = hashEntry{size: st.Size(), mtime: st.ModTime().UnixNano(), sum: sum}
		}
		return r, true, nil, nil
	}
	os.Remove(tmp)
	return "", false, nil, errf(http.StatusInternalServerError, "io", "no free file name for %s", name)
}

// Upload is POST /api/projects/{pid}/images with one file.
func (m *Manager) Upload(pid, session, name string, r io.Reader) (*Uploaded, error) {
	b, err := m.book(pid)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	err = m.locks.check(b, session)
	b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	orig := path.Base(strings.ReplaceAll(name, "\\", "/"))
	if orig == "." || orig == "/" {
		orig = ""
	}
	dir, err := safeDir(b.dir, "images")
	if err != nil {
		return nil, err
	}
	max := m.MaxImageUpload
	if max <= 0 {
		max = DefaultMaxImageUpload
	}
	tmp, sum, n, err := spool(dir, r, max)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			os.Remove(tmp)
		}
	}()
	shown := orig
	if shown == "" {
		shown = "The file"
	}
	if n == 0 {
		return nil, errf(http.StatusUnprocessableEntity, "damaged", "%s is empty", shown)
	}
	head := make([]byte, 32)
	if f, err := os.Open(tmp); err == nil {
		k, _ := io.ReadFull(f, head)
		head = head[:k]
		f.Close()
	}
	format := sniffUpload(head)
	if !accepted[format] {
		return nil, unsupported(shown, format)
	}
	in, err := media.Probe(tmp)
	if err != nil || !in.Decodable || in.RawWidth <= 0 || in.RawHeight <= 0 {
		return nil, errf(http.StatusUnprocessableEntity, "damaged", "%s could not be read; the file may be damaged", shown)
	}
	if mp := float64(in.RawWidth) * float64(in.RawHeight) / 1e6; mp > MaxMegapixels {
		return nil, errf(http.StatusRequestEntityTooLarge, "too_many_pixels", "%s has %.0f megapixels; the most is %d", shown, mp, MaxMegapixels).
			with("megapixels", math.Round(mp*10)/10).with("limit", MaxMegapixels)
	}
	if orig == "" {
		orig = "photo." + map[string]string{media.FormatJPEG: "jpg", media.FormatTIFF: "tif"}[format]
		if strings.HasSuffix(orig, ".") {
			orig += format
		}
	}
	b.mu.Lock()
	if err := m.locks.check(b, session); err != nil {
		b.mu.Unlock()
		return nil, err
	}
	rel, created, dup, err := b.storeFile("images", dir, orig, tmp, sum, n)
	keep = true // storeFile moved or removed it
	if err == nil && created {
		b.noteImage(path.Base(rel))
	}
	b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if created {
		m.hub.mediaChanged(b, []string{rel}, nil, "app")
	}
	return &Uploaded{Path: rel, Created: created, DuplicateOf: dup, OriginalName: orig, Media: m.mediaEntry(pid, b.dir, rel)}, nil
}

// mediaEntry is the project media entry of a file (architecture §4.1).
func (m *Manager) mediaEntry(pid, dir, rel string) any {
	if a, err := m.WS.Open(pid); err == nil {
		for _, e := range a.Media {
			if e.Path == rel {
				return e
			}
		}
	}
	in, err := media.Probe(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		return nil
	}
	return project.MediaEntry{Path: rel, Format: in.Format, Width: in.Width, Height: in.Height, Orientation: in.Orientation,
		ICC: in.ICC, Alpha: in.Alpha, Bytes: in.Bytes, Modified: in.ModTime.UTC().Format(time.RFC3339),
		Taken: in.Taken, BrowserNative: in.BrowserNative}
}

// CopyResult is the answer of POST …/files/copy.
type CopyResult struct {
	Paths   map[string]string `json:"paths"`
	Created []string          `json:"created"`
	// Missing lists source paths that do not exist (a "missing photo" in the
	// source book). They are skipped, not an error: the pasted item keeps its
	// path and shows as a missing photo here too (review F10).
	Missing []string `json:"missing"`
}

// MaxCopyPaths is the most paths one files/copy call takes.
const MaxCopyPaths = 100

// CopyFiles is POST /api/projects/{pid}/files/copy (editor.md §8.3).
func (m *Manager) CopyFiles(pid, session, from string, paths []string) (*CopyResult, error) {
	b, err := m.book(pid)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 || len(paths) > MaxCopyPaths {
		return nil, errf(http.StatusBadRequest, "bad_request", "give 1 to %d paths", MaxCopyPaths)
	}
	for _, p := range paths {
		top, _, _ := strings.Cut(p, "/")
		if model.ValidRelPath(p) != nil || (top != "images" && top != "assets") || !strings.Contains(p, "/") {
			return nil, errf(http.StatusForbidden, "forbidden", "only files under images/ and assets/ can be copied: %q", p)
		}
	}
	srcDir, err := m.WS.ProjectDir(from)
	if err != nil {
		return nil, projectError(err, from)
	}
	b.mu.Lock()
	err = m.locks.check(b, session)
	b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	res := &CopyResult{Paths: map[string]string{}, Created: []string{}, Missing: []string{}}
	if folderKey(srcDir) == folderKey(b.dir) {
		for _, p := range paths {
			res.Paths[p] = p
		}
		return res, nil
	}
	var newImages []string
	seen := map[string]bool{}
	for _, p := range paths {
		if seen[p] {
			continue
		}
		seen[p] = true
		abs, _, err := project.ResolveFile(srcDir, p)
		if err != nil {
			if errors.Is(err, project.ErrForbidden) {
				return nil, errf(http.StatusForbidden, "forbidden", "%s leads outside the project folder", p).with("path", p)
			}
			res.Missing = append(res.Missing, p)
			continue
		}
		relDir := path.Dir(p)
		dir, err := safeDir(b.dir, relDir)
		if err != nil {
			return nil, err
		}
		f, err := os.Open(abs)
		if err != nil {
			res.Missing = append(res.Missing, p)
			continue
		}
		tmp, sum, n, err := spool(dir, f, math.MaxInt64-1)
		f.Close()
		if err != nil {
			return nil, err
		}
		b.mu.Lock()
		if err := m.locks.check(b, session); err != nil {
			b.mu.Unlock()
			os.Remove(tmp)
			return nil, err
		}
		rel, created, _, err := b.storeFile(relDir, dir, path.Base(p), tmp, sum, n)
		if err == nil && created && relDir == "images" {
			b.noteImage(path.Base(rel))
		}
		b.mu.Unlock()
		if err != nil {
			return nil, err
		}
		res.Paths[p] = rel
		if created {
			res.Created = append(res.Created, rel)
			if strings.HasPrefix(rel, "images/") {
				newImages = append(newImages, rel)
			}
		}
	}
	if len(newImages) > 0 {
		m.hub.mediaChanged(b, newImages, nil, "app")
	}
	return res, nil
}

// sizeText writes a byte count for messages ("200 MB").
func sizeText(n int64) string {
	if n >= 1<<20 {
		return strconv.FormatInt(n>>20, 10) + " MB"
	}
	return strconv.FormatInt(n, 10) + " bytes"
}
