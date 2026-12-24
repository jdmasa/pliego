package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"
)

// contentTypes are set explicitly: on Windows the registry may map .js to
// text/plain, which browsers refuse for ES modules.
var contentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".htm":   "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".json":  "application/json; charset=utf-8",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".jpe":   "image/jpeg",
	".gif":   "image/gif",
	".webp":  "image/webp",
	".ico":   "image/x-icon",
	".tif":   "image/tiff",
	".tiff":  "image/tiff",
	".bmp":   "image/bmp",
	".heic":  "image/heic",
	".heif":  "image/heif",
	".avif":  "image/avif",
	".ttf":   "font/ttf",
	".otf":   "font/otf",
	".ttc":   "font/collection",
	".otc":   "font/collection",
	".woff":  "font/woff",
	".woff2": "font/woff2",
	".txt":   "text/plain; charset=utf-8",
	".md":    "text/plain; charset=utf-8",
	".yaml":  "text/plain; charset=utf-8",
	".yml":   "text/plain; charset=utf-8",
	".csv":   "text/plain; charset=utf-8",
	".map":   "application/json; charset=utf-8",
}

func typeByExt(name string) string {
	return contentTypes[strings.ToLower(path.Ext(name))]
}

type staticFile struct {
	data    []byte
	etag    string
	modTime time.Time
}

// staticFiles serves the embedded (or on-disk, with --dev-web) UI.
type staticFiles struct {
	fsys  fs.FS
	mu    sync.Mutex
	cache map[string]staticFile
	// noCache re-reads files on every request (dev mode, os.DirFS).
	noCache bool
}

func newStatic(fsys fs.FS) *staticFiles {
	return &staticFiles{fsys: fsys, cache: map[string]staticFile{}}
}

func (s *staticFiles) load(name string) (staticFile, bool) {
	if s.fsys == nil {
		return staticFile{}, false
	}
	if !s.noCache {
		s.mu.Lock()
		f, ok := s.cache[name]
		s.mu.Unlock()
		if ok {
			return f, true
		}
	}
	st, err := fs.Stat(s.fsys, name)
	if err != nil || st.IsDir() {
		return staticFile{}, false
	}
	data, err := fs.ReadFile(s.fsys, name)
	if err != nil {
		return staticFile{}, false
	}
	sum := sha256.Sum256(data)
	f := staticFile{data: data, etag: `"` + hex.EncodeToString(sum[:])[:16] + `"`, modTime: st.ModTime()}
	if !s.noCache {
		s.mu.Lock()
		s.cache[name] = f
		s.mu.Unlock()
	}
	return f, true
}

// serve handles /css/*, /js/* and /img/*.
func (s *staticFiles) serve(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name == "" || strings.Contains(name, "..") || strings.HasPrefix(path.Base(name), ".") {
		http.Error(w, "404 not found", http.StatusNotFound)
		return
	}
	s.serveFile(w, r, name)
}

func (s *staticFiles) serveFile(w http.ResponseWriter, r *http.Request, name string) {
	f, ok := s.load(name)
	if !ok {
		if name == "index.html" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.Write(indexHTMLFallback)
			return
		}
		http.Error(w, "404 not found", http.StatusNotFound)
		return
	}
	h := w.Header()
	if ct := typeByExt(name); ct != "" {
		h.Set("Content-Type", ct)
	}
	h.Set("Cache-Control", "no-cache")
	h.Set("ETag", f.etag)
	http.ServeContent(w, r, name, f.modTime, bytes.NewReader(f.data))
}
