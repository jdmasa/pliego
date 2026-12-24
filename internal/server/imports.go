package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"pliego/internal/fonts"
	"pliego/internal/i18n"
	"pliego/internal/importer"
	"pliego/internal/pha"
	"pliego/internal/project"
)

// FotoLibro import from the browser (architecture §4.2, M2):
//
//	GET    /api/imports/check?name=TITLE   → {title, folder, exists, suggestion}
//	POST   /api/imports?name=&conflict=fail|copy|replace&release=current
//	       multipart/form-data with one part "file" (the .PhA), streamed to a
//	       temporary file; needs the X-Pliego-Request header (CSRF guard)
//	       → 202 {job}; the import runs in the background
//	GET    /api/imports/{job}              → JobStatus (poll for progress)
//	DELETE /api/imports/{job}              → cancel (needs X-Pliego-Request)
//
// No path on the server machine is ever taken from the client: the upload is
// the only input, and the destination is <projects root>/<safe folder name>.

// DefaultMaxUpload is the default upload limit (FotoLibro books are 4 MB to
// 2 GB; the 2 GB 2023.PhA must fit).
const DefaultMaxUpload int64 = 4 << 30

// RequestHeader must be present on state-changing import requests. A
// cross-site page cannot send a custom header without a CORS preflight, which
// this server never grants.
const RequestHeader = "X-Pliego-Request"

// JobStatus is GET /api/imports/{job}.
type JobStatus struct {
	Job      string    `json:"job"`
	State    string    `json:"state"` // queued | running | done | failed | canceled
	Stage    string    `json:"stage"`
	Stages   []string  `json:"stages"`
	Done     int       `json:"done"`
	Total    int       `json:"total"`
	Progress float64   `json:"progress"` // 0..1 over all stages
	Title    string    `json:"title"`
	Folder   string    `json:"folder"`
	Source   string    `json:"source"`
	Bytes    int64     `json:"bytes"`
	Project  string    `json:"project,omitempty"` // pid when done
	Report   any       `json:"report,omitempty"`  // import/report.yaml when done
	Error    *jobError `json:"error,omitempty"`
	Started  string    `json:"started"`
	Finished string    `json:"finished,omitempty"`
}

type jobError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	err     error  // for the message in the reader's language
}

type importJob struct {
	mu       sync.Mutex
	st       JobStatus
	cancel   context.CancelFunc
	finished time.Time
}

type importManager struct {
	mu   sync.Mutex
	jobs map[string]*importJob
	run  chan struct{} // one import at a time
	// stopped holds client job ids cancelled before their upload finished
	// (the job did not exist yet): such an upload is never imported.
	stopped map[string]time.Time
}

func newImportManager() *importManager {
	return &importManager{jobs: map[string]*importJob{}, run: make(chan struct{}, 1), stopped: map[string]time.Time{}}
}

// jobIDRe is the form of a job id; the browser picks its own id (random hex)
// so Stop can cancel an import whose upload response has not arrived yet.
var jobIDRe = regexp.MustCompile(`^[0-9a-f]{16,64}$`)

// stop records that the client cancelled job id before it existed.
func (m *importManager) stop(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, t := range m.stopped {
		if time.Since(t) > time.Hour {
			delete(m.stopped, k)
		}
	}
	m.stopped[id] = time.Now()
}

func (m *importManager) wasStopped(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.stopped[id]
	return ok
}

// addNew registers a job under a new id. It fails when the id is taken, and
// reports whether the client already cancelled it (then the job is added
// as canceled and must not run).
func (m *importManager) addNew(j *importJob) (ok, stopped bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, taken := m.jobs[j.st.Job]; taken {
		return false, false
	}
	m.forgetStale()
	_, stopped = m.stopped[j.st.Job]
	m.jobs[j.st.Job] = j
	return true, stopped
}

// forgetStale forgets jobs finished more than an hour ago (m.mu held).
func (m *importManager) forgetStale() {
	for id, old := range m.jobs {
		old.mu.Lock()
		stale := !old.finished.IsZero() && time.Since(old.finished) > time.Hour
		old.mu.Unlock()
		if stale {
			delete(m.jobs, id)
		}
	}
}

func (m *importManager) get(id string) *importJob {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.jobs[id]
}

func (j *importJob) status() JobStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	s := j.st
	return s
}

func newJobID() string {
	b := make([]byte, 12)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// stageWeight gives each stage a share of the overall progress bar.
var stageWeight = map[importer.Stage][2]float64{
	importer.StageReading: {0, 0.15}, importer.StagePhotos: {0.15, 0.35},
	importer.StageSpreads: {0.35, 0.8}, importer.StageFonts: {0.8, 0.85}, importer.StageWriting: {0.85, 1},
}

func (s *Server) maxUpload() int64 {
	if s.cfg.MaxUpload > 0 {
		return s.cfg.MaxUpload
	}
	return DefaultMaxUpload
}

// csrfOK checks the custom header and, when the browser sends one, that the
// Origin is this server.
func csrfOK(r *http.Request) bool {
	if r.Header.Get(RequestHeader) == "" {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" && o != "null" {
		u, err := url.Parse(o)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			return false
		}
	}
	return true
}

func (s *Server) handleImportCheck(w http.ResponseWriter, r *http.Request) {
	title := strings.TrimSpace(r.URL.Query().Get("name"))
	if title == "" {
		title = importer.TitleFromFile(r.URL.Query().Get("file"))
	}
	folder := importer.FolderName(title)
	_, err := os.Stat(filepath.Join(s.cfg.Workspace.Root, folder))
	exists := err == nil
	out := map[string]any{"title": title, "folder": folder, "exists": exists, "suggestion": nil,
		"max_upload": s.maxUpload()}
	if exists {
		out["suggestion"] = importer.FreeName(s.cfg.Workspace.Root, folder)
	}
	writeJSON(w, r, out)
}

func (s *Server) handleImportStatus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("job")
	j := s.imports.get(id)
	if j == nil && s.imports.wasStopped(id) {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, r, stoppedStatus(id).in(i18n.FromRequest(r)))
		return
	}
	if j == nil {
		writeError(w, http.StatusNotFound, "not_found", tr(r, "no such import"), nil)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, j.status().in(i18n.FromRequest(r)))
}

func (s *Server) handleImportCancel(w http.ResponseWriter, r *http.Request) {
	if !csrfOK(r) {
		writeError(w, http.StatusForbidden, "forbidden", tr(r, "missing %s header", RequestHeader), nil)
		return
	}
	id := r.PathValue("job")
	j := s.imports.get(id)
	if j == nil {
		// The upload may still be arriving: remember the id so that upload
		// is never imported (handleImportUpload checks it).
		if !jobIDRe.MatchString(id) {
			writeError(w, http.StatusNotFound, "not_found", tr(r, "no such import"), nil)
			return
		}
		s.imports.stop(id)
		if j = s.imports.get(id); j == nil {
			writeJSON(w, r, stoppedStatus(id).in(i18n.FromRequest(r)))
			return
		}
	}
	j.cancel()
	writeJSON(w, r, j.status().in(i18n.FromRequest(r)))
}

// stoppedStatus is the status of an import cancelled before its upload finished.
func stoppedStatus(id string) JobStatus {
	st := JobStatus{Job: id, State: "canceled", Error: &jobError{Code: importer.CodeCanceled, Message: "The import was cancelled."}}
	for _, s := range importer.Stages {
		st.Stages = append(st.Stages, string(s))
	}
	return st
}

// handleImportUpload streams the uploaded .PhA to a temporary file (never
// held in memory), then starts the import in the background.
func (s *Server) handleImportUpload(w http.ResponseWriter, r *http.Request) {
	if !csrfOK(r) {
		writeError(w, http.StatusForbidden, "forbidden", tr(r, "missing %s header", RequestHeader), nil)
		return
	}
	limit := s.maxUpload()
	if r.ContentLength > limit+1<<20 {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large",
			tr(r, "The file is larger than the %d MB this Pliego accepts.", limit>>20), nil)
		return
	}
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/form-data" {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media", tr(r, "send the file as multipart/form-data"), nil)
		return
	}
	q := r.URL.Query()
	title, conflict, release := strings.TrimSpace(q.Get("name")), q.Get("conflict"), q.Get("release")
	jobID := q.Get("job")
	if jobID == "" {
		jobID = newJobID()
	} else if !jobIDRe.MatchString(jobID) {
		writeError(w, http.StatusBadRequest, "bad_request", tr(r, "job must be 16 to 64 lowercase hex digits"), nil)
		return
	}
	if conflict == "" {
		conflict = "fail"
	}
	if conflict != "fail" && conflict != "copy" && conflict != "replace" {
		writeError(w, http.StatusBadRequest, "bad_request", tr(r, "conflict must be fail, copy or replace"), nil)
		return
	}
	rel, err := pha.ParseRelease(release)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error(), nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", tr(r, "cannot read the upload: %v", err), nil)
		return
	}
	var tmpPath, fileName string
	var size int64
	cleanup := func() {
		if tmpPath != "" {
			os.Remove(tmpPath)
		}
	}
	// The upload is removed on every way out of this handler, a panic
	// included, until runImport takes it over.
	handedOff := false
	defer func() {
		if !handedOff {
			cleanup()
		}
	}()
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			cleanup()
			s.uploadError(w, r, err)
			return
		}
		if part.FormName() != "file" || tmpPath != "" {
			part.Close()
			continue
		}
		fileName = filepath.Base(strings.ReplaceAll(part.FileName(), "\\", "/"))
		tmp, err := os.CreateTemp("", "pliego-upload-*.PhA")
		if err != nil {
			part.Close()
			writeError(w, http.StatusInternalServerError, "internal", tr(r, "cannot store the upload: %v", err), nil)
			return
		}
		tmpPath = tmp.Name()
		size, err = io.Copy(tmp, part)
		if cerr := tmp.Close(); err == nil {
			err = cerr
		}
		part.Close()
		if err != nil {
			cleanup()
			s.uploadError(w, r, err)
			return
		}
		if size > limit {
			cleanup()
			writeError(w, http.StatusRequestEntityTooLarge, "too_large",
				tr(r, "The file is larger than the %d MB this Pliego accepts.", limit>>20), nil)
			return
		}
	}
	if tmpPath == "" || size == 0 {
		cleanup()
		writeError(w, http.StatusBadRequest, "bad_request", tr(r, "no file was uploaded (form field \"file\")"), nil)
		return
	}
	if fileName == "" || fileName == "." {
		fileName = "book.PhA"
	}
	// Quick check before queueing: the signature.
	if head, err := readHead(tmpPath, len(pha.Magic)); err != nil || string(head) != pha.Magic {
		cleanup()
		writeError(w, http.StatusUnprocessableEntity, importer.CodeNotPhA,
			tr(r, "“%s” is not a FotoLibro book. Choose a .PhA file saved by FotoPrix FotoLibro.", fileName), nil)
		return
	}
	if title == "" {
		title = importer.TitleFromFile(fileName)
	}
	root := s.cfg.Workspace.Root
	folder := importer.FolderName(title)
	exists := false
	if _, err := os.Stat(filepath.Join(root, folder)); err == nil {
		exists = true
	}
	switch {
	case exists && conflict == "fail":
		cleanup()
		writeError(w, http.StatusConflict, importer.CodeExists,
			tr(r, "A project called “%s” already exists.", folder),
			map[string]any{"folder": folder, "suggestion": importer.FreeName(root, folder)})
		return
	case exists && conflict == "copy":
		folder = importer.FreeName(root, folder)
		title = folder
	}
	if !project.ValidPID(folder) {
		cleanup()
		writeError(w, http.StatusBadRequest, "bad_request", tr(r, "this project name cannot be used as a folder name"), nil)
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	j := &importJob{cancel: cancel, st: JobStatus{
		Job: jobID, State: "queued", Title: title, Folder: folder, Source: fileName, Bytes: size,
		Started: time.Now().UTC().Format(time.RFC3339),
	}}
	for _, st := range importer.Stages {
		j.st.Stages = append(j.st.Stages, string(st))
	}
	ok, stopped := s.imports.addNew(j)
	if !ok {
		cancel()
		writeError(w, http.StatusConflict, "bad_request", tr(r, "this import id is already in use"), nil)
		return
	}
	if stopped || s.imports.wasStopped(jobID) {
		// Stop was pressed while the file was still uploading: nothing is
		// imported, and the job reports "canceled".
		cancel()
		s.finishJob(j, "", nil, context.Canceled)
		writeJSONStatus(w, http.StatusAccepted, j.status().in(i18n.FromRequest(r)))
		return
	}
	handedOff = true
	go s.runImport(ctx, j, tmpPath, filepath.Join(root, folder), importer.Options{
		Release: rel, Title: title, SourceName: fileName, Replace: exists && conflict == "replace",
	})
	writeJSONStatus(w, http.StatusAccepted, j.status().in(i18n.FromRequest(r)))
}

func writeJSONStatus(w http.ResponseWriter, code int, v any) {
	data, _ := json.Marshal(v)
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	w.Write(data)
}

func (s *Server) uploadError(w http.ResponseWriter, r *http.Request, err error) {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large",
			tr(r, "The file is larger than the %d MB this Pliego accepts.", s.maxUpload()>>20), nil)
		return
	}
	writeError(w, http.StatusBadRequest, "upload_failed",
		tr(r, "The upload was interrupted (%v). If FotoLibro has this book open, close FotoLibro and try again.", err), nil)
}

func readHead(p string, n int) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b := make([]byte, n)
	_, err = io.ReadFull(f, b)
	return b, err
}

// runImport runs one import job; the uploaded file is always removed.
func (s *Server) runImport(ctx context.Context, j *importJob, tmpPath, dest string, opt importer.Options) {
	// This runs in its own goroutine: a panic here would end the whole
	// program, so it becomes a failed job instead.
	defer func() {
		if p := recover(); p != nil {
			s.cfg.Logger.Printf("import %s panicked: %v\n%s", j.st.Source, p, debug.Stack())
			s.finishJob(j, "", nil, i18n.Errorf("internal error while importing: %v", p))
		}
	}()
	defer os.Remove(tmpPath)
	defer j.cancel()
	select {
	case s.imports.run <- struct{}{}:
		defer func() { <-s.imports.run }()
	case <-ctx.Done():
		s.finishJob(j, "", nil, ctx.Err())
		return
	}
	j.mu.Lock()
	j.st.State, j.st.Stage = "running", string(importer.StageReading)
	j.mu.Unlock()
	var res *fonts.Resolver
	if s.cfg.Workspace != nil {
		res = s.cfg.Workspace.Fonts
	}
	if res != nil && res.Local != nil {
		idx := res.Local
		opt.Fonts = func(family string) []fonts.FaceRef {
			idx.Wait(2 * time.Minute)
			return idx.Lookup(family)
		}
	}
	opt.Resolver = res
	opt.Progress = func(st importer.Stage, done, total int) {
		j.mu.Lock()
		defer j.mu.Unlock()
		j.st.Stage, j.st.Done, j.st.Total = string(st), done, total
		w := stageWeight[st]
		frac := 0.0
		if total > 0 {
			frac = float64(done) / float64(total)
		}
		if p := w[0] + (w[1]-w[0])*frac; p > j.st.Progress {
			j.st.Progress = p
		}
	}
	result, err := importer.Import(ctx, tmpPath, dest, opt)
	if err != nil {
		s.finishJob(j, "", nil, err)
		return
	}
	if result.Leftover != "" {
		s.cfg.Logger.Printf("import %s: the replaced project could not be deleted completely; %s is left (removed by the next import)", j.st.Source, result.Leftover)
	}
	rep, rerr := importer.ReadReport(result.Dir)
	if rerr != nil {
		s.cfg.Logger.Printf("import report of %s: %v", result.Dir, rerr)
	}
	s.finishJob(j, filepath.Base(result.Dir), rep, nil)
}

func (s *Server) finishJob(j *importJob, pid string, report any, err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.finished = time.Now()
	j.st.Finished = j.finished.UTC().Format(time.RFC3339)
	switch {
	case err == nil:
		j.st.State, j.st.Project, j.st.Report, j.st.Progress = "done", pid, report, 1
	case errors.Is(err, context.Canceled) || importer.ErrorCode(err) == importer.CodeCanceled:
		j.st.State = "canceled"
		j.st.Error = &jobError{Code: importer.CodeCanceled, Message: "The import was cancelled."}
	default:
		code := importer.ErrorCode(err)
		if code == "" {
			code = "internal"
		}
		j.st.State = "failed"
		j.st.Error = &jobError{Code: code, Message: err.Error(), err: err}
		if code == "internal" || code == importer.CodeIO {
			s.cfg.Logger.Printf("import %s failed: %v", j.st.Source, err)
		}
	}
}

// CleanupUploads removes leftover upload files older than a day (after a crash).
func CleanupUploads() {
	matches, _ := filepath.Glob(filepath.Join(os.TempDir(), "pliego-upload-*.PhA"))
	for _, m := range matches {
		if st, err := os.Stat(m); err == nil && time.Since(st.ModTime()) > 24*time.Hour {
			os.Remove(m)
		}
	}
}
