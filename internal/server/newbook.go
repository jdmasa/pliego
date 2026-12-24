package server

import (
	"errors"
	"net/http"

	"pliego/internal/edit"
	"pliego/internal/i18n"
	"pliego/internal/newbook"
)

// "New photobook" (docs/start-screen.md):
//
//	GET  /api/book-formats → {formats: [...], limits: {...}}
//	POST /api/projects     {title, format, pages, width?, height?}
//	                       → 201 {project, title, format, pages}
//
// POST needs the CSRF header and a same-origin Origin (csrfOK), like every
// other write. The folder is <projects root>/<safe name from the title>; a
// taken name gets "-2", "-3", …: nothing is ever overwritten.

func (s *Server) routesNewBook(m *http.ServeMux) {
	m.HandleFunc("GET /api/book-formats", s.api(s.handleBookFormats))
	m.HandleFunc("POST /api/projects", s.api(s.csrf(s.handleProjectCreate)))
}

func (s *Server) handleBookFormats(w http.ResponseWriter, r *http.Request) {
	fs, err := newbook.Formats()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error(), nil)
		return
	}
	writeJSON(w, r, map[string]any{
		"formats": newbook.Localize(i18n.FromRequest(r), fs),
		"limits": map[string]any{
			"title_max": newbook.MaxTitle, "pages_max": newbook.MaxPages,
			"custom_min_mm": newbook.MinCustomMM, "custom_max_mm": newbook.MaxCustomMM,
		},
	})
}

func (s *Server) handleProjectCreate(w http.ResponseWriter, r *http.Request) {
	data, ok := readLimited(w, r, edit.MaxJSONBody)
	if !ok {
		return
	}
	var req newbook.Request
	if !decodeJSON(w, r, data, &req) {
		return
	}
	res, err := newbook.Create(s.cfg.Workspace.Root, req)
	if err != nil {
		var ie *newbook.InvalidError
		if errors.As(err, &ie) {
			writeError(w, http.StatusUnprocessableEntity, "invalid", ie.In(i18n.FromRequest(r)), map[string]any{"field": ie.Field})
			return
		}
		s.cfg.Logger.Printf("new photobook: %v", err)
		msg := tr(r, "The photobook could not be created: %s", i18n.Localize(i18n.FromRequest(r), err))
		if s.cfg.Mode == ModeServer {
			msg = tr(r, "The photobook could not be created. Try again later.") // no server paths
		}
		writeError(w, http.StatusInternalServerError, "internal", msg, nil)
		return
	}
	writeStatusJSON(w, http.StatusCreated, res)
}
