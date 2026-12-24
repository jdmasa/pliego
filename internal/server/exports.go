package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"pliego/internal/desktop"
	"pliego/internal/export"
	"pliego/internal/i18n"
)

// Print export (milestone 4, docs/export.md §9):
//
//	GET    /api/export-presets                          → {version, presets}
//	POST   /api/projects/{pid}/export-plan               ExportSettings → Plan
//	POST   /api/projects/{pid}/exports                   {settings, plan_hash, confirmed} → 202 {job, plan}
//	GET    /api/projects/{pid}/exports                   → {exports: [ExportSummary]}
//	GET    /api/exports/{job}                            → JobStatus
//	PUT    /api/exports/{job}/renders/{n}/rows?y=&h=     raw RGBA → 204
//	POST   /api/exports/{job}/renders/{n}/done           → {n, outputs, status}
//	POST   /api/exports/{job}/finish                     → JobStatus
//	DELETE /api/exports/{job}                            → JobStatus
//	GET    /api/projects/{pid}/exports/{name}/zip        → application/zip
//	POST   /api/projects/{pid}/exports/{name}/open       → 204 (desktop mode only)
//	DELETE /api/projects/{pid}/exports/{name}            → 204 (removes a finished export folder)
//
// Every non-GET request needs the X-Pliego-Request header and a same-origin
// Origin (csrfOK). The browser renders; Go validates, encodes and writes
// files only under <project>/exports/.

// openFolder is replaced in tests.
var openFolder = desktop.OpenFolder

// maxSettingsBody bounds JSON bodies (settings with an edited product).
const maxSettingsBody = 1 << 20

var exportJobRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (s *Server) routesExport(m *http.ServeMux) {
	s.exports = export.NewManager(Version, s.cfg.Mode != ModeServer)
	m.HandleFunc("GET /api/export-presets", s.api(s.handleExportPresets))
	m.HandleFunc("POST /api/projects/{pid}/export-plan", s.api(s.csrf(s.handleExportPlan)))
	m.HandleFunc("POST /api/projects/{pid}/exports", s.api(s.csrf(s.handleExportCreate)))
	m.HandleFunc("GET /api/projects/{pid}/exports", s.api(s.handleExportList))
	m.HandleFunc("GET /api/projects/{pid}/exports/{name}/zip", s.api(s.handleExportZip))
	m.HandleFunc("DELETE /api/projects/{pid}/exports/{name}", s.api(s.csrf(s.handleExportDelete)))
	m.HandleFunc("POST /api/projects/{pid}/exports/{name}/open", s.api(s.csrf(s.handleExportOpen)))
	m.HandleFunc("GET /api/exports/{job}", s.api(s.handleExportStatus))
	m.HandleFunc("DELETE /api/exports/{job}", s.api(s.csrf(s.handleExportCancel)))
	m.HandleFunc("PUT /api/exports/{job}/renders/{n}/rows", s.api(s.csrf(s.handleExportRows)))
	m.HandleFunc("POST /api/exports/{job}/renders/{n}/done", s.api(s.csrf(s.handleExportDone)))
	m.HandleFunc("POST /api/exports/{job}/finish", s.api(s.csrf(s.handleExportFinish)))
	s.cleanStaleExports()
}

// exportAppInfo is the "export" entry of GET /api/app.
func (s *Server) exportAppInfo() map[string]any {
	return map[string]any{"open_folder": s.cfg.Mode != ModeServer, "max_render_px": export.MaxRenderPixels,
		"max_band_bytes": export.MaxBandBytes}
}

// csrf rejects state-changing requests without the custom header or from
// another origin (ADR-019).
func (s *Server) csrf(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !csrfOK(r) {
			writeError(w, http.StatusForbidden, "forbidden", tr(r, "missing %s header or cross-site request", RequestHeader), nil)
			return
		}
		h(w, r)
	}
}

func exportErr(w http.ResponseWriter, r *http.Request, err error) {
	lang := i18n.FromRequest(r)
	var je *export.Error
	if errors.As(err, &je) {
		writeError(w, je.Status, je.Code, je.In(lang), je.Extra)
		return
	}
	var se *export.SettingsError
	if errors.As(err, &se) {
		writeError(w, http.StatusBadRequest, "bad_request", se.In(lang), nil)
		return
	}
	writeError(w, http.StatusInternalServerError, "internal", err.Error(), nil)
}

func (s *Server) handleExportPresets(w http.ResponseWriter, r *http.Request) {
	t, err := export.Presets()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error(), nil)
		return
	}
	writeJSON(w, r, t.In(i18n.FromRequest(r)))
}

// plan builds the plan of {pid} for raw settings JSON, writing any error.
func (s *Server) plan(w http.ResponseWriter, r *http.Request, raw []byte) (*export.Plan, bool) {
	in, err := export.DecodeSettings(raw)
	if err != nil {
		exportErr(w, r, err)
		return nil, false
	}
	t, err := export.Presets()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error(), nil)
		return nil, false
	}
	a, ok := s.open(w, r)
	if !ok {
		return nil, false
	}
	plan, err := export.BuildPlan(a, r.PathValue("pid"), t, in)
	if errors.Is(err, export.ErrBookUnreadable) {
		e := a.Project.BookDoc.Err
		yamlError(w, "book.yaml", e.Line, e.Column, e.Message)
		return nil, false
	}
	if err != nil {
		exportErr(w, r, err)
		return nil, false
	}
	return plan, true
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSettingsBody))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", tr(r, "the request body is too large"), nil)
		return nil, false
	}
	return data, true
}

func (s *Server) handleExportPlan(w http.ResponseWriter, r *http.Request) {
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	plan, ok := s.plan(w, r, body)
	if !ok {
		return
	}
	writeExportJSON(w, http.StatusOK, plan.In(i18n.FromRequest(r)))
}

func (s *Server) handleExportCreate(w http.ResponseWriter, r *http.Request) {
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	var req struct {
		Settings  json.RawMessage         `json:"settings"`
		PlanHash  string                  `json:"plan_hash"`
		Confirmed bool                    `json:"confirmed"`
		Browser   *export.BrowserFindings `json:"browser"`
	}
	if err := json.Unmarshal(body, &req); err != nil || len(req.Settings) == 0 {
		writeError(w, http.StatusBadRequest, "bad_request", tr(r, "expected {settings, plan_hash, confirmed}"), nil)
		return
	}
	plan, ok := s.plan(w, r, req.Settings)
	if !ok {
		return
	}
	if req.PlanHash != plan.PlanHash {
		writeError(w, http.StatusConflict, "plan_changed",
			tr(r, "the book or the settings changed since the check; check again"), map[string]any{"plan_hash": plan.PlanHash})
		return
	}
	warnings := false
	for _, it := range plan.Preflight {
		switch it.Level {
		case export.LevelError:
			li := it.In(i18n.FromRequest(r))
			writeError(w, http.StatusUnprocessableEntity, "preflight_error", li.Message, map[string]any{"item": li})
			return
		case export.LevelWarning:
			warnings = true
		}
	}
	record, browserWarn, err := export.MergeBrowser(plan, req.Browser)
	if err != nil {
		exportErr(w, r, err)
		return
	}
	if (warnings || browserWarn) && !req.Confirmed {
		writeError(w, http.StatusUnprocessableEntity, "not_confirmed", tr(r, "confirm that you have read the warnings first"), nil)
		return
	}
	if len(plan.Renders) == 0 {
		writeError(w, http.StatusUnprocessableEntity, "preflight_error", tr(r, "there is nothing to export with these settings"), nil)
		return
	}
	j, err := s.exports.Create(r.PathValue("pid"), plan, record)
	if err != nil {
		exportErr(w, r, err)
		return
	}
	writeExportJSON(w, http.StatusAccepted, map[string]any{"job": j.Status().In(i18n.FromRequest(r)), "plan": plan.In(i18n.FromRequest(r))})
}

func (s *Server) job(w http.ResponseWriter, r *http.Request) (*export.Job, bool) {
	id := r.PathValue("job")
	if exportJobRe.MatchString(id) {
		if j, ok := s.exports.Get(id); ok {
			return j, true
		}
	}
	writeError(w, http.StatusNotFound, "not_found", tr(r, "export %s not found", quote(id)), nil)
	return nil, false
}

func renderN(w http.ResponseWriter, r *http.Request) (int, bool) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 {
		writeError(w, http.StatusBadRequest, "bad_request", tr(r, "render number must be a whole number ≥ 0"), nil)
		return 0, false
	}
	return n, true
}

func (s *Server) handleExportStatus(w http.ResponseWriter, r *http.Request) {
	j, ok := s.job(w, r)
	if !ok {
		return
	}
	writeJSONStatus(w, http.StatusOK, j.Status().In(i18n.FromRequest(r)))
}

func (s *Server) handleExportCancel(w http.ResponseWriter, r *http.Request) {
	j, ok := s.job(w, r)
	if !ok {
		return
	}
	writeJSONStatus(w, http.StatusOK, j.Cancel())
}

func (s *Server) handleExportRows(w http.ResponseWriter, r *http.Request) {
	j, ok := s.job(w, r)
	if !ok {
		return
	}
	n, ok := renderN(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	y, err1 := strconv.Atoi(q.Get("y"))
	h, err2 := strconv.Atoi(q.Get("h"))
	if err1 != nil || err2 != nil {
		writeError(w, http.StatusBadRequest, "bad_request", tr(r, "y and h must be whole numbers"), nil)
		return
	}
	if r.ContentLength > export.MaxBandBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", tr(r, "a band may hold at most 64 MiB; send fewer rows"), nil)
		return
	}
	body := http.MaxBytesReader(w, r.Body, export.MaxBandBytes+1)
	if err := j.PutRows(n, y, h, body, r.ContentLength); err != nil {
		exportErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleExportDone(w http.ResponseWriter, r *http.Request) {
	j, ok := s.job(w, r)
	if !ok {
		return
	}
	n, ok := renderN(w, r)
	if !ok {
		return
	}
	out, err := j.Done(n)
	if err != nil {
		exportErr(w, r, err)
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]any{"n": n, "outputs": out, "status": j.Status().In(i18n.FromRequest(r))})
}

func (s *Server) handleExportFinish(w http.ResponseWriter, r *http.Request) {
	j, ok := s.job(w, r)
	if !ok {
		return
	}
	st, err := j.Finish()
	if err != nil {
		exportErr(w, r, err)
		return
	}
	writeJSONStatus(w, http.StatusOK, st)
}

func (s *Server) handleExportList(w http.ResponseWriter, r *http.Request) {
	pid := r.PathValue("pid")
	dir, err := s.cfg.Workspace.ProjectDir(pid)
	if err != nil {
		projectErr(w, r, err, projectWhat(pid))
		return
	}
	s.exports.CleanStale(dir)
	writeJSONStatus(w, http.StatusOK, map[string]any{"exports": export.List(dir)})
}

// exportDir validates {pid} and {name} and returns the export folder.
func (s *Server) exportDir(w http.ResponseWriter, r *http.Request) (string, bool) {
	pid := r.PathValue("pid")
	dir, err := s.cfg.Workspace.ProjectDir(pid)
	if err != nil {
		projectErr(w, r, err, projectWhat(pid))
		return "", false
	}
	name := r.PathValue("name")
	ed, err := export.ExportDir(dir, name)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", tr(r, "export %s not found", quote(name)), nil)
		return "", false
	}
	return ed, true
}

// asciiName keeps a file name readable by every browser.
func asciiName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' || r == '/' || r == ';' {
			b.WriteByte('_')
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *Server) handleExportZip(w http.ResponseWriter, r *http.Request) {
	dir, ok := s.exportDir(w, r)
	if !ok {
		return
	}
	name := r.PathValue("pid") + "-" + r.PathValue("name") + ".zip"
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", `attachment; filename="`+asciiName(name)+`"; filename*=UTF-8''`+url.PathEscape(name))
	h.Set("Cache-Control", "no-store")
	if err := export.WriteZip(w, dir); err != nil {
		s.cfg.Logger.Printf("export zip %s: %v", dir, err)
	}
}

func (s *Server) handleExportOpen(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Mode == ModeServer {
		writeError(w, http.StatusForbidden, "forbidden", tr(r, "opening folders is only possible when Pliego runs on this computer"), nil)
		return
	}
	dir, ok := s.exportDir(w, r)
	if !ok {
		return
	}
	if err := openFolder(dir); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", tr(r, "cannot open the folder: %v", err), nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleExportDelete removes a finished export folder (the dialog's
// "Delete" under Earlier exports).
func (s *Server) handleExportDelete(w http.ResponseWriter, r *http.Request) {
	pid := r.PathValue("pid")
	dir, err := s.cfg.Workspace.ProjectDir(pid)
	if err != nil {
		projectErr(w, r, err, projectWhat(pid))
		return
	}
	name := r.PathValue("name")
	if err := export.DeleteExport(dir, name); err != nil {
		if errors.Is(err, export.ErrNoExport) {
			writeError(w, http.StatusNotFound, "not_found", tr(r, "export %s not found", quote(name)), nil)
			return
		}
		writeError(w, http.StatusConflict, "in_use", tr(r, "the export could not be deleted: %s", i18n.Localize(i18n.FromRequest(r), err)), nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// writeExportJSON writes a JSON response, or a 500 when the value cannot be
// encoded (never an empty 200/202 body).
func writeExportJSON(w http.ResponseWriter, code int, v any) {
	if _, err := json.Marshal(v); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "the export plan cannot be encoded: "+err.Error(), nil)
		return
	}
	writeJSONStatus(w, code, v)
}

// cleanStaleExports removes temp folders left in the projects' exports
// folders by a crash or a kill (no job is running when the server starts).
func (s *Server) cleanStaleExports() {
	ws := s.cfg.Workspace
	if ws == nil {
		return
	}
	ents, err := os.ReadDir(ws.Root)
	if err != nil {
		return
	}
	for _, de := range ents {
		if !de.IsDir() {
			continue
		}
		sub, err := os.ReadDir(filepath.Join(ws.Root, de.Name(), export.ExportsDir))
		if err != nil {
			continue
		}
		stale := false
		for _, e := range sub {
			if e.IsDir() && strings.HasPrefix(e.Name(), ".tmp-") {
				stale = true
				break
			}
		}
		if !stale {
			continue
		}
		if dir, err := ws.ProjectDir(de.Name()); err == nil {
			if n := s.exports.CleanStale(dir); n > 0 {
				s.cfg.Logger.Printf("export: removed %d unfinished export folder(s) of %s", n, de.Name())
			}
		}
	}
}
