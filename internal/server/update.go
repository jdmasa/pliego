package server

// New-release check (docs/desktop.md, "Updates"):
//
//	GET  /api/update[?force=1]  → {enabled, current, latest, newer, url, name}
//	POST /api/update/open       → 204: opens the release page in the default browser (desktop mode only)
//
// Only when Config.UpdateCheck is set (desktop mode, unless --no-update-check or PLIEGO_NO_UPDATE_CHECK=1).

import (
	"context"
	"net/http"
	"time"

	"pliego/internal/desktop"
	"pliego/internal/update"
)

// openURL is replaced in tests.
var openURL = desktop.OpenBrowser

func (s *Server) routesUpdate(m *http.ServeMux) {
	if s.cfg.UpdateCheck && s.cfg.Mode != ModeServer {
		s.updates = update.New(Version)
		if s.cfg.UpdateAPI != "" {
			s.updates.API = s.cfg.UpdateAPI
			s.updates.CacheFile = ""
		}
	}
	m.HandleFunc("GET /api/update", s.api(s.handleUpdate))
	m.HandleFunc("POST /api/update/open", s.api(s.csrf(s.handleUpdateOpen)))
}

func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	if s.updates == nil {
		writeJSON(w, r, map[string]any{"enabled": false, "current": Version})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	info, err := s.updates.Check(ctx, r.URL.Query().Get("force") == "1")
	out := map[string]any{"enabled": true, "current": info.Current, "latest": info.Latest, "newer": info.Newer,
		"url": info.URL, "name": info.Name}
	if err != nil {
		s.cfg.Logger.Printf("update check: %v", err)
		out["error"] = tr(r, "could not reach GitHub to look for a new version")
	}
	writeJSON(w, r, out)
}

func (s *Server) handleUpdateOpen(w http.ResponseWriter, r *http.Request) {
	if s.updates == nil {
		writeError(w, http.StatusForbidden, "forbidden", tr(r, "the update check is off"), nil)
		return
	}
	info, _ := s.updates.Check(r.Context(), false) // the cached answer: only GitHub's own release page is opened
	if info.URL == "" {
		writeError(w, http.StatusNotFound, "not_found", tr(r, "no release found"), nil)
		return
	}
	if err := openURL(info.URL); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", tr(r, "cannot open the browser: %v", err), nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
