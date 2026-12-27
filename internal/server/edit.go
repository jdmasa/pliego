package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"pliego/internal/edit"
	"pliego/internal/i18n"
	"pliego/internal/yamlio"
)

// The editor's write API (docs/editor.md §3): sessions, events, saves,
// double page operations, photo uploads, file copies and the font list.
// Every non-GET endpoint needs the CSRF header (csrfOK); writes need the
// book's edit session (X-Pliego-Session) and file writes need If-Match.

// SessionHeader carries the edit session of a write.
const SessionHeader = "X-Pliego-Session"

func (s *Server) routesEdit(m *http.ServeMux) {
	s.edit = edit.NewManager(s.cfg.Workspace, s.cfg.Logger)
	if s.cfg.MaxImageUpload > 0 {
		s.edit.MaxImageUpload = s.cfg.MaxImageUpload
	}
	m.HandleFunc("POST /api/projects/{pid}/session", s.api(s.csrf(s.handleSessionOpen)))
	m.HandleFunc("DELETE /api/projects/{pid}/session/{session}", s.api(s.csrf(s.handleSessionClose)))
	m.HandleFunc("GET /api/events", s.api(s.handleEvents))
	m.HandleFunc("PUT /api/projects/{pid}/spreads/{sid}", s.api(s.csrf(s.handleSpreadPut)))
	m.HandleFunc("PUT /api/projects/{pid}/book", s.api(s.csrf(s.handleBookPut)))
	m.HandleFunc("POST /api/projects/{pid}/endpapers", s.api(s.csrf(s.handleEndpapers)))
	m.HandleFunc("DELETE /api/projects/{pid}", s.api(s.csrf(s.handleProjectDelete)))
	m.HandleFunc("POST /api/projects/{pid}/spreads", s.api(s.csrf(s.handleSpreadsAdd)))
	m.HandleFunc("DELETE /api/projects/{pid}/spreads/{sid}", s.api(s.csrf(s.handleSpreadDelete)))
	m.HandleFunc("POST /api/projects/{pid}/spreads/reorder", s.api(s.csrf(s.handleSpreadsReorder)))
	m.HandleFunc("POST /api/projects/{pid}/images", s.api(s.csrf(s.handleImageUpload)))
	m.HandleFunc("POST /api/projects/{pid}/files/copy", s.api(s.csrf(s.handleFilesCopy)))
	m.HandleFunc("POST /api/projects/{pid}/masks", s.api(s.csrf(s.handleMaskStore)))
	m.HandleFunc("POST /api/projects/{pid}/overlays", s.api(s.csrf(s.handleOverlayStore)))
	m.HandleFunc("GET /api/fonts", s.api(s.handleFontList))
	m.HandleFunc("GET /api/projects/{pid}/fonts", s.api(s.handleFamilyFaces))
	m.HandleFunc("POST /api/projects/{pid}/fonts/fetch", s.api(s.csrf(s.handleFontFetch))) // fontfetch.go
}

// editAppInfo is the "edit" member of GET /api/app.
func (s *Server) editAppInfo() map[string]any {
	max := int64(edit.DefaultMaxImageUpload)
	if s.edit != nil && s.edit.MaxImageUpload > 0 {
		max = s.edit.MaxImageUpload
	}
	info := map[string]any{"max_image_upload": max, "autosave_ms": edit.AutosaveMS, "max_spreads": edit.MaxSpreads}
	if s.cfg.Mode != ModeServer && s.edit != nil {
		info["trash_dir"] = s.edit.TrashPath() // like projects_root: not shown in server mode
	}
	return info
}

func (s *Server) handleEndpapers(w http.ResponseWriter, r *http.Request) {
	data, ok := readLimited(w, r, edit.MaxJSONBody)
	if !ok {
		return
	}
	var req edit.EndpapersRequest
	if !decodeJSON(w, r, data, &req) {
		return
	}
	res, err := s.edit.SetEndpapers(r.PathValue("pid"), r.Header.Get("If-Match"), r.Header.Get(SessionHeader), req)
	if err != nil {
		s.editErr(w, r, err)
		return
	}
	writeStatusJSON(w, http.StatusOK, localize(i18n.FromRequest(r), res))
}

// handleProjectDelete moves a whole book to <root>/.trash (edit.DeleteProject).
func (s *Server) handleProjectDelete(w http.ResponseWriter, r *http.Request) {
	res, err := s.edit.DeleteProject(r.PathValue("pid"), r.Header.Get(SessionHeader))
	var ee *edit.Error
	if err != nil && s.cfg.Mode == ModeServer && errors.As(err, &ee) && ee.Status >= 500 {
		// The message names folders of the server: log it, answer without it.
		s.cfg.Logger.Printf("delete project: %v", err)
		writeError(w, ee.Status, ee.Code, tr(r, "The book could not be moved to the trash. Try again later."), nil)
		return
	}
	if err != nil {
		s.editErr(w, r, err)
		return
	}
	if s.cfg.Mode == ModeServer {
		res.Trash, res.Folder = "", "" // the server's folders stay private, like projects_root
	}
	writeStatusJSON(w, http.StatusOK, localize(i18n.FromRequest(r), res))
}

// editErr writes an error of the edit package.
func (s *Server) editErr(w http.ResponseWriter, r *http.Request, err error) {
	lang := i18n.FromRequest(r)
	var ee *edit.Error
	if errors.As(err, &ee) {
		extra := ee.Extra
		if extra != nil && lang != i18n.EN {
			extra, _ = localize(lang, map[string]any(ee.Extra)).(map[string]any)
		}
		writeError(w, ee.Status, ee.Code, ee.In(lang), extra)
		return
	}
	var ye *yamlio.Error
	if errors.As(err, &ye) {
		yamlError(w, "", ye.Line, ye.Column, ye.Message)
		return
	}
	s.cfg.Logger.Printf("edit: %v", err)
	writeError(w, http.StatusInternalServerError, "internal", err.Error(), nil)
}

// readLimited reads a body of at most max bytes (413 too_large beyond).
func readLimited(w http.ResponseWriter, r *http.Request, max int64) ([]byte, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, max))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, "too_large", tr(r, "the request body is larger than %d bytes", max),
				map[string]any{"limit": max})
			return nil, false
		}
		writeError(w, http.StatusBadRequest, "bad_request", tr(r, "cannot read the request body: %v", err), nil)
		return nil, false
	}
	return data, true
}

func decodeJSON(w http.ResponseWriter, r *http.Request, data []byte, v any) bool {
	if err := json.Unmarshal(data, v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", tr(r, "the body is not valid JSON: %v", err), nil)
		return false
	}
	return true
}

func writeStatusJSON(w http.ResponseWriter, status int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "cannot encode response: "+err.Error(), nil)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	w.Write(data)
}

func (s *Server) handleSessionOpen(w http.ResponseWriter, r *http.Request) {
	data, ok := readLimited(w, r, edit.MaxJSONBody)
	if !ok {
		return
	}
	var req struct {
		Client   string `json:"client"`
		Label    string `json:"label"`
		TakeOver bool   `json:"take_over"`
	}
	if !decodeJSON(w, r, data, &req) {
		return
	}
	res, err := s.edit.Acquire(r.PathValue("pid"), req.Client, req.Label, req.TakeOver)
	if err != nil {
		s.editErr(w, r, err)
		return
	}
	writeStatusJSON(w, http.StatusOK, localize(i18n.FromRequest(r), res))
}

func (s *Server) handleSessionClose(w http.ResponseWriter, r *http.Request) {
	if err := s.edit.Release(r.PathValue("pid"), r.PathValue("session")); err != nil {
		s.editErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSpreadPut(w http.ResponseWriter, r *http.Request) {
	data, ok := readLimited(w, r, edit.MaxSpreadBody)
	if !ok {
		return
	}
	res, err := s.edit.SaveSpread(r.PathValue("pid"), r.PathValue("sid"), r.Header.Get("If-Match"), r.Header.Get(SessionHeader), data)
	if err != nil {
		s.editErr(w, r, err)
		return
	}
	writeStatusJSON(w, http.StatusOK, localize(i18n.FromRequest(r), res))
}

func (s *Server) handleBookPut(w http.ResponseWriter, r *http.Request) {
	data, ok := readLimited(w, r, edit.MaxBookBody)
	if !ok {
		return
	}
	res, err := s.edit.SaveBook(r.PathValue("pid"), r.Header.Get("If-Match"), r.Header.Get(SessionHeader), data)
	if err != nil {
		s.editErr(w, r, err)
		return
	}
	writeStatusJSON(w, http.StatusOK, localize(i18n.FromRequest(r), res))
}

func (s *Server) handleSpreadsAdd(w http.ResponseWriter, r *http.Request) {
	data, ok := readLimited(w, r, edit.MaxSpreadBody)
	if !ok {
		return
	}
	var req edit.AddRequest
	if !decodeJSON(w, r, data, &req) {
		return
	}
	res, err := s.edit.AddSpreads(r.PathValue("pid"), r.Header.Get("If-Match"), r.Header.Get(SessionHeader), req)
	if err != nil {
		s.editErr(w, r, err)
		return
	}
	writeStatusJSON(w, http.StatusCreated, localize(i18n.FromRequest(r), res))
}

func (s *Server) handleSpreadDelete(w http.ResponseWriter, r *http.Request) {
	res, err := s.edit.DeleteSpread(r.PathValue("pid"), r.PathValue("sid"), r.Header.Get("If-Match"),
		r.URL.Query().Get("rev"), r.Header.Get(SessionHeader))
	if err != nil {
		s.editErr(w, r, err)
		return
	}
	writeStatusJSON(w, http.StatusOK, localize(i18n.FromRequest(r), res))
}

func (s *Server) handleSpreadsReorder(w http.ResponseWriter, r *http.Request) {
	data, ok := readLimited(w, r, edit.MaxJSONBody)
	if !ok {
		return
	}
	var req struct {
		Order []string `json:"order"`
	}
	if !decodeJSON(w, r, data, &req) {
		return
	}
	res, err := s.edit.Reorder(r.PathValue("pid"), r.Header.Get("If-Match"), r.Header.Get(SessionHeader), req.Order)
	if err != nil {
		s.editErr(w, r, err)
		return
	}
	writeStatusJSON(w, http.StatusOK, localize(i18n.FromRequest(r), res))
}

// multipartOverhead is allowed on top of the photo size limit.
const multipartOverhead = 1 << 20

func (s *Server) handleImageUpload(w http.ResponseWriter, r *http.Request) {
	max := s.edit.MaxImageUpload
	if r.ContentLength > max+multipartOverhead {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", tr(r, "the file is larger than %d MB", max>>20),
			map[string]any{"limit": max})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, max+multipartOverhead)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", tr(r, "the body must be multipart/form-data with one part \"file\""), nil)
		return
	}
	part, err := mr.NextPart()
	if err != nil || part.FormName() != "file" {
		writeError(w, http.StatusBadRequest, "bad_request", tr(r, "the body must have exactly one part \"file\""), nil)
		return
	}
	defer part.Close()
	res, err := s.edit.Upload(r.PathValue("pid"), r.Header.Get(SessionHeader), part.FileName(), part)
	if err != nil {
		s.editErr(w, r, err)
		return
	}
	status := http.StatusOK
	if res.Created {
		status = http.StatusCreated
	}
	writeStatusJSON(w, status, localize(i18n.FromRequest(r), res))
}

// handleMaskStore is POST …/masks?name=pliego-<shape>-<W>x<H>.png with a PNG body (docs/masks.md).
func (s *Server) handleMaskStore(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > edit.MaxMaskUpload {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", tr(r, "the mask is larger than 4 MB"), map[string]any{"limit": edit.MaxMaskUpload})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, edit.MaxMaskUpload)
	res, err := s.edit.StoreMask(r.PathValue("pid"), r.Header.Get(SessionHeader), r.URL.Query().Get("name"), r.Body)
	if err != nil {
		s.editErr(w, r, err)
		return
	}
	status := http.StatusOK
	if res.Created {
		status = http.StatusCreated
	}
	writeStatusJSON(w, status, localize(i18n.FromRequest(r), res))
}

func (s *Server) handleFilesCopy(w http.ResponseWriter, r *http.Request) {
	data, ok := readLimited(w, r, edit.MaxJSONBody)
	if !ok {
		return
	}
	var req struct {
		From  string   `json:"from"`
		Paths []string `json:"paths"`
	}
	if !decodeJSON(w, r, data, &req) {
		return
	}
	res, err := s.edit.CopyFiles(r.PathValue("pid"), r.Header.Get(SessionHeader), req.From, req.Paths)
	if err != nil {
		s.editErr(w, r, err)
		return
	}
	writeStatusJSON(w, http.StatusOK, localize(i18n.FromRequest(r), res))
}

func (s *Server) handleFontList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, r, s.edit.Fonts())
}

func (s *Server) handleFamilyFaces(w http.ResponseWriter, r *http.Request) {
	res, err := s.edit.FamilyFacesOf(r.PathValue("pid"), r.URL.Query().Get("family"))
	if err != nil {
		s.editErr(w, r, err)
		return
	}
	writeJSON(w, r, res)
}

// handleEvents is the event stream of one tab and book (editor.md §6.4).
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	lang := i18n.FromRequest(r)
	sub, hello, err := s.edit.Subscribe(q.Get("pid"), q.Get("session"))
	if err != nil {
		s.editErr(w, r, err)
		return
	}
	defer s.edit.Unsubscribe(sub)
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	send := func(name string, data any) bool {
		b, err := json.Marshal(localize(lang, data))
		if err != nil {
			return false
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if _, err := io.WriteString(w, "retry: 2000\n\n"); err != nil {
		return
	}
	if !send("hello", hello) {
		return
	}
	every := s.edit.PingEvery
	if every <= 0 {
		every = 15 * time.Second
	}
	ping := time.NewTicker(every)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-sub.C:
			if !ok {
				return
			}
			if !send(ev.Name, ev.Data) {
				return
			}
		case <-ping.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		}
	}
}

// ShutdownStreams ends the editor's event streams. Register it with
// http.Server.RegisterOnShutdown so Shutdown only waits for real requests
// (pending saves) to finish.
func (s *Server) ShutdownStreams() {
	if s.edit != nil {
		s.edit.CloseStreams()
	}
}

// Close releases what the editor holds (book locks, watchers). Call it after
// http.Server.Shutdown returned.
func (s *Server) Close() {
	if s.edit != nil {
		s.edit.Close()
	}
}

// handleOverlayStore is POST …/overlays?name=pliego-<frame>-<W>x<H>.png with a PNG body: a built-in frame
// (polaroid, docs/masks.md).
func (s *Server) handleOverlayStore(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > edit.MaxMaskUpload {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", tr(r, "the frame is larger than 4 MB"), map[string]any{"limit": edit.MaxMaskUpload})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, edit.MaxMaskUpload)
	res, err := s.edit.StoreOverlay(r.PathValue("pid"), r.Header.Get(SessionHeader), r.URL.Query().Get("name"), r.Body)
	if err != nil {
		s.editErr(w, r, err)
		return
	}
	status := http.StatusOK
	if res.Created {
		status = http.StatusCreated
	}
	writeStatusJSON(w, status, localize(i18n.FromRequest(r), res))
}
