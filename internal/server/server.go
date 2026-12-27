// Package server implements the Pliego HTTP API and serves the web UI
// (architecture §4).
package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"strings"

	"pliego/internal/edit"
	"pliego/internal/export"
	"pliego/internal/i18n"
	"pliego/internal/library"
	"pliego/internal/model"
	"pliego/internal/project"
	"pliego/internal/update"
)

// Modes.
const (
	ModeDesktop = "desktop"
	ModeServer  = "server"
)

// Version is the application version reported by /api/app. Release builds set it from the git tag:
// -ldflags "-X pliego/internal/server.Version=1.2.3" (build/windows/build.ps1, .github/workflows/release.yml).
var Version = "0.1.0"

// Config configures the HTTP handler.
type Config struct {
	Mode      string
	Workspace *project.Workspace
	// Token is required on /api/* (cookie or bearer). "" disables auth
	// (server mode with --insecure-no-auth, or tests).
	Token string
	// AllowedHosts are the only Host header values accepted ("" = any).
	// Desktop mode sets 127.0.0.1:<port> and localhost:<port>.
	AllowedHosts []string
	// Web is the UI file tree (index.html, css/, js/, img/).
	Web fs.FS
	// WebDev re-reads UI files on every request (--dev-web).
	WebDev bool
	// Logger receives internal errors (nil = log.Default()).
	Logger *log.Logger
	// MaxUpload is the largest .PhA upload accepted, in bytes (0 = DefaultMaxUpload).
	MaxUpload int64
	// MaxImageUpload is the largest photo upload in bytes (0 = edit.DefaultMaxImageUpload).
	MaxImageUpload int64
	// LibraryDir is the user library folder (layouts; docs/layouts.md). "" = library.Resolve("")
	// ($PLIEGO_LIBRARY, else <user config dir>/pliego/library).
	LibraryDir string
	// UpdateCheck lets the UI ask GitHub for a newer release (update.go; desktop mode only).
	UpdateCheck bool
	// UpdateAPI replaces the GitHub releases URL (tests).
	UpdateAPI string
	// GoogleFontsURL replaces https://fonts.googleapis.com/css2 (tests; fontfetch.go).
	GoogleFontsURL string
	// FontSquirrelURL replaces https://www.fontsquirrel.com (tests; fontfetch.go).
	FontSquirrelURL string
}

// Server is the HTTP handler.
type Server struct {
	cfg     Config
	mux     *http.ServeMux
	static  *staticFiles
	imports *importManager
	exports *export.Manager // print export jobs (exports.go)
	edit    *edit.Manager   // editor write API (edit.go)
	lp      *lpState        // LibrePhotos photos (librephotos.go)
	lib     *library.Store  // user library: layouts (library.go)
	updates *update.Checker // new-release check (update.go); nil = off
}

// CookieName is the session cookie.
const CookieName = "pliego_session"

// New builds the handler.
func New(cfg Config) *Server {
	if cfg.Logger == nil {
		cfg.Logger = log.Default()
	}
	s := &Server{cfg: cfg, mux: http.NewServeMux(), static: newStatic(cfg.Web), imports: newImportManager()}
	s.static.noCache = cfg.WebDev
	s.lib = library.Open(library.Resolve(cfg.LibraryDir))
	m := s.mux
	s.routesLibrary(m)     // user library: layouts (library.go)
	s.routesExport(m)      // print export (exports.go)
	s.routesEdit(m)        // editor write API (edit.go)
	s.routesLibrePhotos(m) // photos from LibrePhotos (librephotos.go)
	s.routesNewBook(m)     // "New photobook" (newbook.go)
	s.routesUpdate(m)      // new-release check (update.go)
	// FotoLibro import (imports.go).
	m.HandleFunc("GET /api/imports/check", s.api(s.handleImportCheck))
	m.HandleFunc("POST /api/imports", s.api(s.handleImportUpload))
	m.HandleFunc("GET /api/imports/{job}", s.api(s.handleImportStatus))
	m.HandleFunc("DELETE /api/imports/{job}", s.api(s.handleImportCancel))
	m.HandleFunc("GET /api/app", s.api(s.handleApp))
	m.HandleFunc("GET /api/projects", s.api(s.handleProjects))
	m.HandleFunc("GET /api/projects/{pid}", s.api(s.handleProject))
	m.HandleFunc("GET /api/projects/{pid}/spreads/{sid}", s.api(s.handleSpread))
	m.HandleFunc("GET /api/projects/{pid}/files/{path...}", s.api(s.handleFile))
	m.HandleFunc("GET /api/projects/{pid}/display/{path...}", s.api(s.handleDisplay))
	m.HandleFunc("GET /api/projects/{pid}/fonts/{fid}", s.api(s.handleFont))
	m.HandleFunc("/api/", s.api(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", tr(r, "no such API endpoint: %s", r.URL.Path), nil)
	}))
	m.HandleFunc("GET /{$}", s.handleIndex)
	m.HandleFunc("GET /css/", s.static.serve)
	m.HandleFunc("GET /js/", s.static.serve)
	m.HandleFunc("GET /img/", s.static.serve)
	if cfg.WebDev {
		// --dev-web only: the browser unit checks (web/test/index.html) and the
		// mock API they import. Never served from the embedded UI.
		m.HandleFunc("GET /test/{$}", func(w http.ResponseWriter, r *http.Request) { s.static.serveFile(w, r, "test/index.html") })
		m.HandleFunc("GET /test/", s.static.serve)
		m.HandleFunc("GET /dev/", s.static.serve)
	}
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "404 not found", http.StatusNotFound)
	})
	return s
}

// ServeHTTP applies the Host check and common headers, then routes.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	if len(s.cfg.AllowedHosts) > 0 && !s.hostAllowed(r.Host) {
		writeError(w, http.StatusMisdirectedRequest, "misdirected", tr(r, "unexpected Host header %s", quote(r.Host)), nil)
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) hostAllowed(host string) bool {
	for _, a := range s.cfg.AllowedHosts {
		if strings.EqualFold(host, a) {
			return true
		}
	}
	return false
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

// authorized checks the session cookie or bearer token.
func (s *Server) authorized(r *http.Request) bool {
	if s.cfg.Token == "" {
		return true
	}
	if c, err := r.Cookie(CookieName); err == nil && tokenEqual(c.Value, s.cfg.Token) {
		return true
	}
	if a := r.Header.Get("Authorization"); len(a) > 7 && strings.EqualFold(a[:7], "bearer ") {
		return tokenEqual(strings.TrimSpace(a[7:]), s.cfg.Token)
	}
	return false
}

func tokenEqual(a, b string) bool {
	ha, hb := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

// api wraps an API handler with authentication and panic recovery.
func (s *Server) api(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				s.cfg.Logger.Printf("panic serving %s: %v", r.URL.Path, v)
				writeError(w, http.StatusInternalServerError, "internal", tr(r, "internal error"), nil)
			}
		}()
		if !s.authorized(r) {
			writeError(w, http.StatusUnauthorized, "unauthorized",
				tr(r, "not signed in: open Pliego from the link printed in its console window"), nil)
			return
		}
		h(w, r)
	}
}

// writeError writes {"error": {"code", "message", ...extra}}.
func writeError(w http.ResponseWriter, status int, code, message string, extra map[string]any) {
	body := map[string]any{"code": code, "message": message}
	for k, v := range extra {
		body[k] = v
	}
	data, _ := json.Marshal(map[string]any{"error": body})
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Del("ETag")
	h.Del("Last-Modified")
	w.WriteHeader(status)
	w.Write(data)
	w.Write([]byte("\n"))
}

// writeJSON writes a JSON body with an ETag (hash of the body) and honours
// If-None-Match.
func writeJSON(w http.ResponseWriter, r *http.Request, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", tr(r, "cannot encode response: %v", err), nil)
		return
	}
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:])[:16] + `"`
	h := w.Header()
	h.Set("ETag", etag)
	h.Set("Cache-Control", "no-cache")
	if etagMatch(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", "application/json; charset=utf-8")
	w.Write(data)
}

func etagMatch(header, etag string) bool {
	if header == "" {
		return false
	}
	for _, part := range strings.Split(header, ",") {
		p := strings.TrimSpace(part)
		p = strings.TrimPrefix(p, "W/")
		if p == "*" || p == etag {
			return true
		}
	}
	return false
}

// tr translates the English format en to the language of r (docs/i18n.md).
func tr(r *http.Request, en string, args ...any) string {
	return i18n.T(i18n.FromRequest(r), en, args...)
}

// projectErr maps workspace errors to HTTP errors. what is a translated
// noun phrase (projectWhat, fileWhat).
func projectErr(w http.ResponseWriter, r *http.Request, err error, what i18n.Msg) {
	lang := i18n.FromRequest(r)
	switch {
	case errors.Is(err, project.ErrBadID):
		writeError(w, http.StatusBadRequest, "bad_request", tr(r, "invalid %s", what.In(lang)), nil)
	case errors.Is(err, project.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", tr(r, "%s is outside the allowed folder", what.In(lang)), nil)
	case errors.Is(err, project.ErrNotFound), errors.Is(err, model.ErrNotProject):
		writeError(w, http.StatusNotFound, "not_found", tr(r, "%s not found", what.In(lang)), nil)
	default:
		writeError(w, http.StatusInternalServerError, "internal", i18n.Localize(lang, err), nil)
	}
}

func projectWhat(pid string) i18n.Msg { return i18n.M("project %s", quote(pid)) }
func fileWhat(rel string) i18n.Msg    { return i18n.M("file %s", quote(rel)) }

// handleIndex serves index.html, or exchanges a launch token for a cookie.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if t := r.URL.Query().Get("t"); t != "" {
		if s.cfg.Token == "" || !tokenEqual(t, s.cfg.Token) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte("This Pliego link is not valid (any more). Use the link printed in the Pliego console window.\n"))
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name: CookieName, Value: s.cfg.Token, Path: "/", HttpOnly: true,
			SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		})
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.static.serveFile(w, r, "index.html")
}

// indexHTMLFallback is served when the UI files are missing from the build.
var indexHTMLFallback = []byte(`<!doctype html><meta charset="utf-8"><title>Pliego</title>
<p>The Pliego web UI is not part of this build. The API is available under <code>/api/</code>.</p>
`)
