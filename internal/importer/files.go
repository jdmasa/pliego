package importer

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"pliego/internal/media"
	"pliego/internal/model"
	"pliego/internal/pha"
)

// fileOut is an original file written into the project byte for byte.
type fileOut struct {
	Rel        string // project-relative path
	SHA256     string
	Bytes      int64
	Identical  bool     // the written file's sha256 equals the bytes in the .PhA
	Original   string   // author's original path (layer Name / mask Name)
	Objects    []uint32 // .PhA ImageData / FrameBoxMask ids stored as this file
	UsedBy     []string // "spread/element"
	ExifOrient int
}

// baseName returns the last element of a Windows or POSIX path.
func baseName(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	return path.Base(strings.TrimRight(p, "/"))
}

// Limits and name cleaning are shared with the editor's photo upload
// (model/names.go, format §8.1).
const (
	maxNameBytes = model.MaxNameBytes
	maxExtBytes  = model.MaxExtBytes
)

func safeFileName(name, fallback string) string { return model.SafeFileName(name, fallback) }
func validName(name, fallback string) string    { return model.ValidName(name, fallback) }
func truncName(name string, max int) string     { return model.TruncName(name, max) }

// originalName is the file name for an original photo, clipart or mask: the
// base name of the author's path with an extension matching the real format,
// or fallback when there is no usable name.
func originalName(orig, ext, fallback string) string {
	if strings.TrimSpace(orig) == "" {
		return fallback
	}
	return validName(withExt(safeFileName(baseName(orig), fallback), ext), fallback)
}

// withExt makes sure name carries an extension matching the real format:
// a matching extension is kept as written (".JPG", ".jpeg"), anything else
// gets the sniffed one.
func withExt(name, ext string) string {
	cur := strings.ToLower(filepath.Ext(name))
	same := map[string][]string{".jpg": {".jpg", ".jpeg", ".jpe", ".jfif"}, ".png": {".png"}, ".tif": {".tif", ".tiff"}}
	for _, e := range same[ext] {
		if cur == e {
			return name
		}
	}
	if ext == ".bin" && cur != "" {
		return name
	}
	return strings.TrimSuffix(name, filepath.Ext(name)) + ext
}

// uniqueRel returns dir/name, or dir/"name (2).ext", … when the name is taken
// (case-insensitively, as on Windows).
func (im *imp) uniqueRel(dir, name string) string {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; ; i++ {
		n := name
		if i > 1 {
			n = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		rel := dir + "/" + n
		if !im.usedNames[strings.ToLower(rel)] {
			im.usedNames[strings.ToLower(rel)] = true
			return rel
		}
	}
}

func extForMagic(magic string, fileType int32) string {
	switch magic {
	case "JPEG":
		return ".jpg"
	case "PNG":
		return ".png"
	case "TIFF":
		return ".tif"
	}
	switch fileType {
	case pha.FileTypeJPEG:
		return ".jpg"
	case pha.FileTypePNG:
		return ".png"
	case pha.FileTypeTIFF:
		return ".tif"
	}
	return ".bin"
}

// copyOriginal streams a blob into dir/<name>, deduplicating by sha256, and
// verifies the written file against the bytes in the .PhA.
func (im *imp) copyOriginal(blob pha.Blob, dir, name string) (*fileOut, bool, error) {
	absDir := filepath.Join(im.dir, filepath.FromSlash(dir))
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return nil, false, err
	}
	tmp, err := os.CreateTemp(absDir, ".copy-*")
	if err != nil {
		return nil, false, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename
	h := sha256.New()
	n, err := im.f.CopyBlob(io.MultiWriter(tmp, h), blob)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, false, err
	}
	if n != blob.Length {
		return nil, false, fmt.Errorf("short read: %d of %d bytes", n, blob.Length)
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if fo, ok := im.bySHA[sum]; ok {
		return fo, true, nil
	}
	rel := im.uniqueRel(dir, name)
	abs := filepath.Join(im.dir, filepath.FromSlash(rel))
	if err := os.Rename(tmpName, abs); err != nil {
		return nil, false, err
	}
	// Verify: the file on disk must hash to the bytes read from the .PhA.
	got, err := fileSHA256(abs)
	if err != nil {
		return nil, false, err
	}
	fo := &fileOut{Rel: rel, SHA256: sum, Bytes: n, Identical: got == sum}
	if !fo.Identical {
		return nil, false, fmt.Errorf("%s: written file differs from the original (sha256 %s, expected %s)", rel, got, sum)
	}
	im.bySHA[sum] = fo
	return fo, false, nil
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// copyPhotos writes every original photo, clipart and mask the imported
// elements use (stage "photos").
func (im *imp) copyPhotos() error {
	type job struct {
		kind string // image | clip | mask
		id   uint32
		blob pha.Blob
		name string
		dir  string
		ref  string
		orig string
		ori  int
	}
	var jobs []job
	seen := map[string]bool{}
	for _, p := range im.spreads {
		for _, el := range p.sp.Elements {
			if el.Layer == nil || skipElement(el) {
				continue
			}
			ref := p.id + "/e" + fmt.Sprint(el.ID)
			l := el.Layer
			if el.Image != nil && el.ImageObject != nil && el.Image.Data.Length > 0 {
				kind, dir := "image", "images"
				if l.ImageBox != nil {
					kind, dir = "clip", "assets/cliparts"
				}
				ext := extForMagic(el.Image.Info.Magic, el.Image.FileType)
				fallback := fmt.Sprintf("photo-%d%s", el.ImageObject.ID(), ext)
				name := originalName(l.Name, ext, fallback)
				k := kind + fmt.Sprint(el.ImageObject.ID())
				if !seen[k] {
					seen[k] = true
					jobs = append(jobs, job{kind, el.ImageObject.ID(), el.Image.Data, name, dir, ref, l.Name, el.Image.Info.ExifOrientation})
				} else {
					jobs = append(jobs, job{kind: kind, id: el.ImageObject.ID(), ref: ref})
				}
			}
			if el.Mask != nil && el.MaskObject != nil && el.Mask.Stream.Length > 0 {
				ext := extForMagic(el.Mask.StreamInfo.Magic, el.Mask.FileType)
				fallback := fmt.Sprintf("mask-%d%s", el.MaskObject.ID(), ext)
				name := originalName(el.Mask.Name, ext, fallback)
				k := "mask" + fmt.Sprint(el.MaskObject.ID())
				if !seen[k] {
					seen[k] = true
					jobs = append(jobs, job{"mask", el.MaskObject.ID(), el.Mask.Stream, name, "assets/masks", ref, el.Mask.Name, 0})
				} else {
					jobs = append(jobs, job{kind: "mask", id: el.MaskObject.ID(), ref: ref})
				}
			}
		}
	}
	total := 0
	for _, j := range jobs {
		if j.blob.Length > 0 {
			total++
		}
	}
	done := 0
	im.progress(StagePhotos, 0, total)
	for _, j := range jobs {
		if err := im.canceled(); err != nil {
			return err
		}
		table := map[string]map[uint32]*fileOut{"image": im.images, "clip": im.clips, "mask": im.masks}[j.kind]
		if j.blob.Length == 0 { // another user of an already copied object
			if fo := table[j.id]; fo != nil {
				fo.UsedBy = append(fo.UsedBy, j.ref)
			}
			continue
		}
		fo, dup, err := im.copyOriginal(j.blob, j.dir, j.name)
		if err != nil {
			return fmt.Errorf("copying %s: %w", j.name, err)
		}
		if !dup {
			fo.Original, fo.ExifOrient = j.orig, j.ori
			if j.kind != "mask" {
				// The orientation Pliego will display the file with (TIFF tag
				// 274 and PNG eXIf included), not only JPEG EXIF.
				if o := fileOrientation(filepath.Join(im.dir, filepath.FromSlash(fo.Rel))); o > 0 {
					fo.ExifOrient = o
				}
			}
		}
		fo.Objects = append(fo.Objects, j.id)
		fo.UsedBy = append(fo.UsedBy, j.ref)
		table[j.id] = fo
		done++
		im.progress(StagePhotos, done, total)
	}
	return nil
}

// skipElement reports elements that are not imported at all (provider
// artefacts, deleted reserved slots, an empty %BACK%).
func skipElement(el *pha.Element) bool {
	if el.Layer == nil || el.IsProviderArtefact() {
		return true
	}
	if el.Layer.Name == pha.NameBack && (el.Text == nil || strings.TrimSpace(el.Text.PlainText) == "") {
		return true
	}
	if isTemplatePrompt(el) {
		return true
	}
	if el.IsEmpty() && el.Class != pha.ClassFrameBox {
		return true
	}
	return false
}

// bitmapJob is one cached render or thumbnail to extract.
type bitmapJob struct {
	id  uint32 // object id
	bm  pha.Bitmap
	rel string // without extension: import/baked/e176
	out *string
}

// extractBitmaps writes cached renders and thumbnails (stage "spreads"):
// TIEBITMAPRAW → lossless PNG; TIFF/JPEG/PNG payloads are kept as they are.
func (im *imp) extractBitmaps(jobs []bitmapJob) error {
	total := len(jobs)
	im.progress(StageSpreads, 0, total)
	var (
		mu    sync.Mutex
		done  int
		first error
		wg    sync.WaitGroup
	)
	ch := make(chan *bitmapJob)
	for w := 0; w < im.opt.Workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range ch {
				rel, err := im.safeWriteBitmap(j.bm, j.rel)
				mu.Lock()
				if err != nil && first == nil {
					first = fmt.Errorf("%s: %w", j.rel, err)
				}
				*j.out = rel
				done++
				im.progress(StageSpreads, done, total)
				mu.Unlock()
			}
		}()
	}
	for i := range jobs {
		if im.canceled() != nil {
			break
		}
		mu.Lock()
		stop := first != nil
		mu.Unlock()
		if stop {
			break
		}
		ch <- &jobs[i]
	}
	close(ch)
	wg.Wait()
	if err := im.canceled(); err != nil {
		return err
	}
	return first
}

func (im *imp) writeBitmap(bm pha.Bitmap, relNoExt string) (string, error) {
	data, err := im.f.ReadBlob(bm.Blob())
	if err != nil {
		return "", err
	}
	var ext string
	switch pha.Sniff(data) {
	case "TIEBITMAPRAW":
		img, err := pha.DecodeRaw(data, false)
		if err != nil {
			return "", err
		}
		var buf bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(&buf, img); err != nil {
			return "", err
		}
		data, ext = buf.Bytes(), ".png"
	case "TIFF":
		ext = ".tif"
	case "PNG":
		ext = ".png"
	case "JPEG":
		ext = ".jpg"
	default:
		return "", errors.New("unknown render format " + pha.Sniff(data))
	}
	rel := relNoExt + ext
	abs := filepath.Join(im.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", err
	}
	return rel, os.WriteFile(abs, data, 0o644)
}

// isTemplatePrompt reports a FotoLibro sample text that was never typed over:
// a text box still flagged InvalidContent. FotoLibro's product templates
// carry such prompts ("Inserte el texto del lomo aquí" on the spine,
// "Título / Nombre / Empresa" on the first endpaper); typing into the box
// clears the flag (the filled %BACK% boxes of 2023 and 2024 have flags 0xA4,
// the untouched ones 0xA5).
func isTemplatePrompt(el *pha.Element) bool {
	return el.Class == pha.ClassRTFBox && el.Layer != nil && el.Layer.Flags&pha.FlagInvalidContent != 0
}

// safeWriteBitmap is writeBitmap with a panic (a corrupt render header that
// slipped past the decoder's checks) turned into an error: it runs in a worker
// goroutine, where a panic would end the whole program.
func (im *imp) safeWriteBitmap(bm pha.Bitmap, relNoExt string) (rel string, err error) {
	defer func() {
		if p := recover(); p != nil {
			rel, err = "", fmt.Errorf("cached picture cannot be decoded (internal error: %v)", p)
		}
	}()
	return im.writeBitmap(bm, relNoExt)
}

// fileOrientation is the EXIF orientation (1-8) the media layer applies when
// it displays the file, or 0 when the file cannot be probed.
func fileOrientation(abs string) int {
	in, err := media.Probe(abs)
	if err != nil || in.Orientation < 1 || in.Orientation > 8 {
		return 0
	}
	return in.Orientation
}
