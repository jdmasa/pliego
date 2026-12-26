package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"pliego/internal/fonts"
	"pliego/internal/geometry"
	"pliego/internal/i18n"
	"pliego/internal/media"
	"pliego/internal/model"
	"pliego/internal/project"
)

func (s *Server) handleApp(w http.ResponseWriter, r *http.Request) {
	var root *string
	if s.cfg.Mode != ModeServer && s.cfg.Workspace != nil {
		root = &s.cfg.Workspace.Root
	}
	writeJSON(w, r, map[string]any{
		"name": "pliego", "version": Version, "format": model.FormatVersion, "mode": s.cfg.Mode,
		"read_only": false, "projects_root": root,
		"import": map[string]any{"max_upload": s.maxUpload()}, // FotoLibro .PhA upload (imports.go)
		"export": s.exportAppInfo(),                           // print export (exports.go)
		"edit":   s.editAppInfo(),                             // editor (edit.go)
		"update": map[string]any{"enabled": s.updates != nil}, // new-release check (update.go)
	})
}

func (s *Server) handleProjects(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, r, map[string]any{"projects": s.cfg.Workspace.List()})
}

// open validates {pid} and returns the project analysis, writing the error.
func (s *Server) open(w http.ResponseWriter, r *http.Request) (*project.Analysis, bool) {
	pid := r.PathValue("pid")
	a, err := s.cfg.Workspace.Open(pid)
	if err != nil {
		projectErr(w, r, err, projectWhat(pid))
		return nil, false
	}
	return a, true
}

func yamlError(w http.ResponseWriter, file string, line, column int, msg string) {
	writeError(w, http.StatusUnprocessableEntity, "yaml_error", file+": "+msg,
		map[string]any{"file": file, "line": line, "column": column})
}

func (s *Server) handleProject(w http.ResponseWriter, r *http.Request) {
	a, ok := s.open(w, r)
	if !ok {
		return
	}
	p := a.Project
	if p.Book == nil {
		e := p.BookDoc.Err
		yamlError(w, "book.yaml", e.Line, e.Column, e.Message)
		return
	}
	writeJSON(w, r, map[string]any{
		"id":       r.PathValue("pid"),
		"rev":      p.BookDoc.Rev,
		"book":     p.Book,
		"geometry": map[string]any{"page_count": p.Layout.PageCount, "spine": p.Layout.Spine},
		"spreads":  geometry.Localize(i18n.FromRequest(r), a.Infos),
		"media":    a.Media,
		"fonts":    a.Fonts,
		"problems": model.Localize(i18n.FromRequest(r), a.Problems),
	})
}

func (s *Server) handleSpread(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("sid")
	if !model.ValidID(sid) {
		writeError(w, http.StatusBadRequest, "bad_request", tr(r, "invalid spread id %s", quote(sid)), nil)
		return
	}
	a, ok := s.open(w, r)
	if !ok {
		return
	}
	p := a.Project
	if p.Book == nil {
		e := p.BookDoc.Err
		yamlError(w, "book.yaml", e.Line, e.Column, e.Message)
		return
	}
	e := p.Entry(sid)
	if e == nil {
		writeError(w, http.StatusNotFound, "not_found", tr(r, "spread %s not found", quote(sid)), nil)
		return
	}
	if e.Doc == nil {
		writeError(w, http.StatusNotFound, "not_found",
			tr(r, "spread %q is listed in book.yaml but spreads/%s.yaml does not exist", sid, sid), nil)
		return
	}
	if e.Doc.Err != nil {
		yamlError(w, e.Doc.Path, e.Doc.Err.Line, e.Doc.Err.Column, e.Doc.Err.Message)
		return
	}
	info, _ := a.Info(sid)
	writeJSON(w, r, map[string]any{
		"id":       sid,
		"rev":      e.Doc.Rev,
		"info":     info.In(i18n.FromRequest(r)),
		"spread":   e.Spread,
		"problems": model.Localize(i18n.FromRequest(r), a.SpreadProblems(sid)),
	})
}

// allowedTop are the folders whose original bytes may be served.
var allowedTop = map[string]bool{"images": true, "assets": true, "fonts": true, "import": true}

// projectFile validates {pid} and {path...} and resolves the file.
func (s *Server) projectFile(w http.ResponseWriter, r *http.Request) (dir, rel, abs string, st os.FileInfo, ok bool) {
	pid := r.PathValue("pid")
	dir, err := s.cfg.Workspace.ProjectDir(pid)
	if err != nil {
		projectErr(w, r, err, projectWhat(pid))
		return
	}
	rel = r.PathValue("path")
	top, _, _ := strings.Cut(rel, "/")
	if !allowedTop[top] || model.ValidRelPath(rel) != nil {
		writeError(w, http.StatusForbidden, "forbidden", tr(r, "only files under images/, assets/, fonts/ and import/ can be read"), nil)
		return
	}
	abs, st, err = project.ResolveFile(dir, rel)
	if err != nil {
		projectErr(w, r, err, fileWhat(rel))
		return
	}
	return dir, rel, abs, st, true
}

type revKey struct {
	path  string
	size  int64
	mtime int64
}

var (
	revMu    sync.Mutex
	revCache = map[revKey]string{}
)

// fileRev is the first 16 hex digits of sha256(file), cached by stat.
func fileRev(path string, st os.FileInfo) (string, error) {
	k := revKey{path, st.Size(), st.ModTime().UnixNano()}
	revMu.Lock()
	if r, ok := revCache[k]; ok {
		revMu.Unlock()
		return r, nil
	}
	revMu.Unlock()
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	r := hex.EncodeToString(h.Sum(nil))[:16]
	revMu.Lock()
	if len(revCache) > 50000 {
		revCache = map[revKey]string{}
	}
	revCache[k] = r
	revMu.Unlock()
	return r, nil
}

// safeContentType returns a Content-Type for served project files. Types a
// browser could execute as a document are downgraded to a download.
func safeContentType(name string, head []byte) (ctype string, download bool) {
	ctype = typeByExt(name)
	if ctype == "" {
		ctype = http.DetectContentType(head)
	}
	low := strings.ToLower(ctype)
	if strings.HasPrefix(low, "text/html") || strings.Contains(low, "javascript") ||
		(strings.Contains(low, "xml") && !strings.HasPrefix(low, "image/svg")) {
		return "application/octet-stream", true
	}
	return ctype, false
}

// sandboxHeaders stop a served file from running scripts on our origin.
func sandboxHeaders(h http.Header) {
	h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'; sandbox")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
}

func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	_, rel, abs, st, ok := s.projectFile(w, r)
	if !ok {
		return
	}
	f, err := os.Open(abs)
	if err != nil {
		projectErr(w, r, project.ErrNotFound, fileWhat(rel))
		return
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error(), nil)
		return
	}
	ctype, download := safeContentType(rel, head[:n])
	rev, err := fileRev(abs, st)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error(), nil)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	if download {
		h.Set("Content-Disposition", "attachment")
	}
	h.Set("Cache-Control", "no-cache")
	h.Set("ETag", `"`+rev+`"`)
	sandboxHeaders(h)
	http.ServeContent(w, r, "", st.ModTime(), f)
}

var formatTypes = map[string]string{
	media.FormatJPEG: "image/jpeg", media.FormatPNG: "image/png", media.FormatGIF: "image/gif",
	media.FormatWebP: "image/webp",
}

func (s *Server) handleDisplay(w http.ResponseWriter, r *http.Request) {
	max := 0
	if q := r.URL.Query().Get("max"); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "bad_request", tr(r, "max must be a whole number ≥ 0"), nil)
			return
		}
		max = media.RoundMax(n)
	}
	dir, rel, abs, st, ok := s.projectFile(w, r)
	if !ok {
		return
	}
	in, err := media.Probe(abs)
	if err != nil {
		projectErr(w, r, project.ErrNotFound, fileWhat(rel))
		return
	}
	if !in.Decodable {
		msg := in.Err
		if msg == "" {
			msg = tr(r, "unsupported image format")
		}
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media", rel+": "+msg,
			map[string]any{"format": in.Format})
		return
	}
	h := w.Header()
	h.Set("X-Pliego-Width", strconv.Itoa(in.Width))
	h.Set("X-Pliego-Height", strconv.Itoa(in.Height))
	h.Set("Cache-Control", "no-cache")
	sandboxHeaders(h)
	if media.CanServeOriginal(in, max) {
		f, err := os.Open(abs)
		if err != nil {
			projectErr(w, r, project.ErrNotFound, fileWhat(rel))
			return
		}
		defer f.Close()
		rev, err := fileRev(abs, st)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal", err.Error(), nil)
			return
		}
		h.Set("Content-Type", formatTypes[in.Format])
		h.Set("ETag", `"`+rev+`"`)
		h.Set("X-Pliego-Display", "original")
		http.ServeContent(w, r, "", st.ModTime(), f)
		return
	}
	// lossless=1: PNG derivatives for the print export (docs/export.md §12.3).
	d, err := media.DeriveOpts(dir, rel, abs, in, max, r.URL.Query().Get("lossless") == "1")
	if err != nil {
		if errors.Is(err, media.ErrUnsupported) {
			writeError(w, http.StatusUnsupportedMediaType, "unsupported_media", rel+": "+err.Error(), nil)
			return
		}
		writeError(w, http.StatusInternalServerError, "internal", err.Error(), nil)
		return
	}
	sum := sha256.Sum256(d.Data)
	h.Set("Content-Type", d.ContentType)
	h.Set("ETag", `"`+hex.EncodeToString(sum[:])[:16]+`"`)
	h.Set("X-Pliego-Display", "derived")
	http.ServeContent(w, r, "", st.ModTime(), bytes.NewReader(d.Data))
}

func (s *Server) handleFont(w http.ResponseWriter, r *http.Request) {
	fid := r.PathValue("fid")
	if len(fid) != 12 || strings.Trim(fid, "0123456789abcdef") != "" {
		writeError(w, http.StatusNotFound, "not_found", tr(r, "font face %s not found", quote(fid)), nil)
		return
	}
	a, ok := s.open(w, r)
	if !ok {
		return
	}
	var ref fonts.FaceRef
	found := false
	if a.Fonts != nil {
		ref, found = a.Fonts.Ref(fid)
	}
	if !found && s.edit != nil {
		ref, found = s.edit.FaceRef(r.PathValue("pid"), fid) // a family the editor offered (GET …/fonts?family=)
	}
	if !found {
		writeError(w, http.StatusNotFound, "not_found", tr(r, "font face %s is not used by this project", quote(fid)), nil)
		return
	}
	data, ctype, err := fonts.Bytes(ref)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", tr(r, "font face %s cannot be read", quote(fid)), nil)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Cache-Control", "private, max-age=86400")
	sum := sha256.Sum256(data)
	h.Set("ETag", `"`+hex.EncodeToString(sum[:])[:16]+`"`)
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}
