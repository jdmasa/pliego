package server

import (
	"errors"
	"net/http"

	"pliego/internal/edit"
	"pliego/internal/i18n"
	"pliego/internal/library"
)

// The user library (docs/layouts.md):
//
//	GET    /api/library/layouts        → {layouts: [...], limits, unreadable}
//	POST   /api/library/layouts        {name, kind, designed_for, items} → 201 layout
//	PATCH  /api/library/layouts/{id}   {name} → layout
//	DELETE /api/library/layouts/{id}   → {id}
//
// Writes need the CSRF header and a same-origin Origin (csrf), like every other write. The layouts live in
// one folder per Pliego process (Config.LibraryDir): in server mode all users of the server share it.

func (s *Server) routesLibrary(m *http.ServeMux) {
	m.HandleFunc("GET /api/library/layouts", s.api(s.handleLayoutList))
	m.HandleFunc("POST /api/library/layouts", s.api(s.csrf(s.handleLayoutCreate)))
	m.HandleFunc("PATCH /api/library/layouts/{id}", s.api(s.csrf(s.handleLayoutRename)))
	m.HandleFunc("DELETE /api/library/layouts/{id}", s.api(s.csrf(s.handleLayoutDelete)))
}

func (s *Server) libErr(w http.ResponseWriter, r *http.Request, err error) {
	var ie *library.InvalidError
	switch {
	case errors.As(err, &ie):
		writeError(w, http.StatusUnprocessableEntity, "invalid", ie.In(i18n.FromRequest(r)), map[string]any{"field": ie.Field})
	case errors.Is(err, library.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", tr(r, "That layout does not exist (any more)."), nil)
	case errors.Is(err, library.ErrExists):
		writeError(w, http.StatusConflict, "name_taken", tr(r, "There is already a layout with that name. Choose another name."), nil)
	case errors.Is(err, library.ErrReadOnly):
		writeError(w, http.StatusForbidden, "read_only", tr(r, "The starter layouts cannot be renamed or deleted."), nil)
	case errors.Is(err, library.ErrFull):
		writeError(w, http.StatusConflict, "full", tr(r, "The layout library is full. Delete some layouts first."), nil)
	default:
		s.cfg.Logger.Printf("library: %v", err)
		writeError(w, http.StatusInternalServerError, "internal", tr(r, "The layout library could not be used: %s", i18n.Localize(i18n.FromRequest(r), err)), nil)
	}
}

func (s *Server) handleLayoutList(w http.ResponseWriter, r *http.Request) {
	ls, bad := s.lib.List()
	writeJSON(w, r, map[string]any{
		"layouts": localizeLayouts(i18n.FromRequest(r), ls), "unreadable": bad,
		"limits": map[string]any{"name_max": library.MaxName, "items_max": library.MaxItems},
	})
}

func (s *Server) handleLayoutCreate(w http.ResponseWriter, r *http.Request) {
	data, ok := readLimited(w, r, library.MaxFileSize)
	if !ok {
		return
	}
	var l library.Layout
	if !decodeJSON(w, r, data, &l) {
		return
	}
	got, err := s.lib.Create(l)
	if err != nil {
		s.libErr(w, r, err)
		return
	}
	writeStatusJSON(w, http.StatusCreated, got)
}

func (s *Server) handleLayoutRename(w http.ResponseWriter, r *http.Request) {
	data, ok := readLimited(w, r, edit.MaxJSONBody)
	if !ok {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, data, &req) {
		return
	}
	got, err := s.lib.Rename(r.PathValue("id"), req.Name)
	if err != nil {
		s.libErr(w, r, err)
		return
	}
	writeStatusJSON(w, http.StatusOK, got)
}

func (s *Server) handleLayoutDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.lib.Delete(id); err != nil {
		s.libErr(w, r, err)
		return
	}
	writeStatusJSON(w, http.StatusOK, map[string]any{"id": id})
}

// localizeLayouts writes the starter layouts' names and text placeholders in
// lang (the English texts are catalog keys). User layouts keep their names.
func localizeLayouts(lang string, ls []library.Layout) []library.Layout {
	if lang == i18n.EN || ls == nil {
		return ls
	}
	out := make([]library.Layout, len(ls))
	for i, l := range ls {
		if l.Starter {
			l.Name = i18n.T(lang, l.Name)
			items := make([]library.Item, len(l.Items))
			for j, it := range l.Items {
				if it.Text != nil && it.Text.Placeholder != "" {
					t := *it.Text
					t.Placeholder = i18n.T(lang, t.Placeholder)
					it.Text = &t
				}
				items[j] = it
			}
			l.Items = items
		}
		out[i] = l
	}
	return out
}
