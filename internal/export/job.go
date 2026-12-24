package export

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"pliego/internal/i18n"
)

// Job limits (docs/export.md §9.4).
const (
	MaxActiveJobs  = 2
	MaxBandRows    = 2048
	MaxBandBytes   = 64 << 20
	AbandonAfter   = 10 * time.Minute
	ForgetAfter    = time.Hour
	ExportsDir     = "exports"
	tmpPrefix      = ".tmp-"
	jobStateRender = "rendering"
)

// Job states.
const (
	StateRendering = jobStateRender
	StateFinishing = "finishing"
	StateDone      = "done"
	StateFailed    = "failed"
	StateCanceled  = "canceled"
)

// JobStatus is GET /api/exports/{job} (§9.3).
type JobStatus struct {
	Job          string     `json:"job"`
	Project      string     `json:"project"`
	State        string     `json:"state"`
	Preset       string     `json:"preset"`
	RendersTotal int        `json:"renders_total"`
	RendersDone  int        `json:"renders_done"`
	RowsTotal    int64      `json:"rows_total"`
	RowsDone     int64      `json:"rows_done"`
	Progress     float64    `json:"progress"`
	Current      *Current   `json:"current"`
	Files        []FileInfo `json:"files"`
	Folder       *string    `json:"folder"`
	Path         *string    `json:"path"`
	Error        *JobError  `json:"error"`
	Started      string     `json:"started"`
	Finished     *string    `json:"finished"`
}

// Current is the render being received.
type Current struct {
	N     int `json:"n"`
	NextY int `json:"next_y"`
}

// JobError is the error of a failed job.
type JobError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	msg     i18n.Msg
}

// FileInfo is one written file (§9.3).
type FileInfo struct {
	File   string `json:"file"`
	Px     [2]int `json:"px"`
	Bytes  int64  `json:"bytes"`
	Sha256 string `json:"sha256"`
}

// Error is an API error of a job operation.
type Error struct {
	Status int
	Code   string
	Msg    string
	Extra  map[string]any
	msg    i18n.Msg
}

func (e *Error) Error() string { return e.Msg }

// In writes the message in lang.
func (e *Error) In(lang string) string {
	if e.msg.IsZero() {
		return e.Msg
	}
	return e.msg.In(lang)
}

func jobErr(status int, code string, msg i18n.Msg, extra map[string]any) *Error {
	return &Error{Status: status, Code: code, Msg: msg.String(), Extra: extra, msg: msg}
}

// Manager holds the export jobs of a server.
type Manager struct {
	// Software is written into the files ("Pliego <version>").
	Software string
	// Version is the application version (export.yaml).
	Version string
	// ShowPath reports absolute folder paths in job status (desktop mode).
	ShowPath bool
	// Now is the clock (tests).
	Now func() time.Time

	mu      sync.Mutex
	jobs    map[string]*Job
	sweeper bool
}

// NewManager returns an empty manager.
func NewManager(version string, showPath bool) *Manager {
	return &Manager{Software: "Pliego " + version, Version: version, ShowPath: showPath, Now: time.Now, jobs: map[string]*Job{}}
}

// Job is one export in progress or finished.
type Job struct {
	m         *Manager
	mu        sync.Mutex
	id        string
	pid       string
	plan      *Plan
	exports   string // <project>/exports
	tmp       string // <project>/exports/.tmp-<job>
	state     string
	cur       int
	nextY     int
	buf       *RGB
	encoding  bool
	receiving bool // a band upload is being read (one at a time)
	rowsDone  int64
	files     []FileInfo
	outputs   map[int][]FileInfo
	folder    string
	err       *JobError
	started   time.Time
	finished  time.Time
	last      time.Time
	confirmed []PreflightItem
}

func newJobID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// sameFolder reports whether two project folders are the same folder. The
// pid of a request is not a key: on Windows the same folder can be named in
// another letter case (export verification R-F1).
func sameFolder(a, b string) bool {
	ca, cb := canonicalDir(a), canonicalDir(b)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func canonicalDir(d string) string {
	if real, err := filepath.EvalSymlinks(d); err == nil {
		d = real
	}
	if abs, err := filepath.Abs(d); err == nil {
		d = abs
	}
	return filepath.Clean(d)
}

// liveIDsLocked returns the ids of the running jobs of a project folder (m.mu held).
func (m *Manager) liveIDsLocked(dir string) map[string]bool {
	ids := map[string]bool{}
	for _, j := range m.jobs {
		j.mu.Lock()
		live := j.state == StateRendering || j.state == StateFinishing
		jdir := j.plan.Dir
		j.mu.Unlock()
		if live && sameFolder(jdir, dir) {
			ids[j.id] = true
		}
	}
	return ids
}

// cleanStaleLocked removes the .tmp-* folders of a project's exports folder
// that belong to no running job (m.mu held). Returns the number removed.
func (m *Manager) cleanStaleLocked(dir string) int {
	exports := filepath.Join(dir, ExportsDir)
	ents, err := os.ReadDir(exports)
	if err != nil {
		return 0
	}
	live := m.liveIDsLocked(dir)
	n := 0
	for _, de := range ents {
		name := de.Name()
		if !de.IsDir() || !strings.HasPrefix(name, tmpPrefix) || live[strings.TrimPrefix(name, tmpPrefix)] {
			continue
		}
		p := filepath.Join(exports, name)
		if !insideProject(dir, p) {
			continue
		}
		if os.RemoveAll(p) == nil {
			n++
		}
	}
	return n
}

// CleanStale removes leftover temp folders (for example after a crash) of a
// project that no running job uses. Returns the number removed.
func (m *Manager) CleanStale(dir string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cleanStaleLocked(dir)
}

// Create starts a job for a plan whose preflight the user confirmed.
func (m *Manager) Create(pid string, plan *Plan, confirmed []PreflightItem) (*Job, error) {
	if plan == nil || plan.PlanHash == "" || len(plan.Renders) == 0 {
		return nil, jobErr(http.StatusUnprocessableEntity, "preflight_error", i18n.M("there is nothing to export with these settings"), nil)
	}
	for _, it := range plan.Preflight {
		if it.Level == LevelError {
			return nil, jobErr(http.StatusUnprocessableEntity, "preflight_error", itemMsg(it), map[string]any{"item": it})
		}
	}
	m.Sweep()
	m.mu.Lock()
	defer m.mu.Unlock()
	active := 0
	for _, j := range m.jobs {
		j.mu.Lock()
		live := j.state == StateRendering || j.state == StateFinishing
		jdir, jid := j.plan.Dir, j.id
		j.mu.Unlock()
		if !live {
			continue
		}
		if sameFolder(jdir, plan.Dir) {
			return nil, jobErr(http.StatusConflict, "busy", i18n.M("an export of this book is already running"), map[string]any{"job": jid})
		}
		active++
	}
	if active >= MaxActiveJobs {
		return nil, jobErr(http.StatusConflict, "busy", i18n.M("two exports are already running; wait for one to finish"), map[string]any{"job": nil})
	}
	id, err := newJobID()
	if err != nil {
		return nil, err
	}
	exports := filepath.Join(plan.Dir, ExportsDir)
	if err := os.MkdirAll(exports, 0o755); err != nil {
		return nil, jobErr(http.StatusInternalServerError, "io", i18n.M("cannot create the exports folder: %v", err), nil)
	}
	if !insideProject(plan.Dir, exports) {
		return nil, jobErr(http.StatusForbidden, "forbidden", i18n.M("the exports folder leads outside the project folder"), nil)
	}
	// Remove stale temp folders of this project (no live job uses them).
	m.cleanStaleLocked(plan.Dir)
	tmp := filepath.Join(exports, tmpPrefix+id)
	if err := os.Mkdir(tmp, 0o755); err != nil {
		return nil, jobErr(http.StatusInternalServerError, "io", i18n.M("cannot create the export folder: %v", err), nil)
	}
	now := m.now()
	j := &Job{m: m, id: id, pid: pid, plan: plan, exports: exports, tmp: tmp, state: StateRendering,
		outputs: map[int][]FileInfo{}, started: now, last: now, confirmed: confirmed, files: []FileInfo{}}
	m.jobs[id] = j
	if !m.sweeper {
		m.sweeper = true
		go m.sweepLoop()
	}
	return j, nil
}

// sweepLoop runs Sweep every 30 s while jobs exist.
func (m *Manager) sweepLoop() {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for range t.C {
		m.Sweep()
		m.mu.Lock()
		if len(m.jobs) == 0 {
			m.sweeper = false
			m.mu.Unlock()
			return
		}
		m.mu.Unlock()
	}
}

// Sweep fails abandoned jobs and forgets old finished ones.
func (m *Manager) Sweep() {
	now := m.now()
	m.mu.Lock()
	jobs := make([]*Job, 0, len(m.jobs))
	for _, j := range m.jobs {
		jobs = append(jobs, j)
	}
	m.mu.Unlock()
	for _, j := range jobs {
		j.mu.Lock()
		switch {
		case (j.state == StateRendering || j.state == StateFinishing) && !j.encoding && now.Sub(j.last) > AbandonAfter:
			j.failLocked("abandoned", i18n.M("the browser stopped sending pages for 10 minutes; the export was stopped"))
		case !j.finished.IsZero() && now.Sub(j.finished) > ForgetAfter:
			j.mu.Unlock()
			m.mu.Lock()
			delete(m.jobs, j.id)
			m.mu.Unlock()
			continue
		}
		j.mu.Unlock()
	}
}

// Get returns a job by id.
func (m *Manager) Get(id string) (*Job, bool) {
	m.Sweep()
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	return j, ok
}

func (m *Manager) forget(id string) {
	m.mu.Lock()
	delete(m.jobs, id)
	m.mu.Unlock()
}

// ID returns the job id.
func (j *Job) ID() string { return j.id }

// Plan returns the job's plan.
func (j *Job) Plan() *Plan { return j.plan }

// failLocked marks the job failed and removes its temp folder (j.mu held).
func (j *Job) failLocked(code string, msg i18n.Msg) {
	if j.state != StateRendering && j.state != StateFinishing {
		return
	}
	j.state = StateFailed
	j.err = &JobError{Code: code, Message: msg.String(), msg: msg}
	j.buf = nil
	j.finished = j.m.now()
	os.RemoveAll(j.tmp)
}

// Status returns the job status.
func (j *Job) Status() JobStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.statusLocked()
}

func (j *Job) statusLocked() JobStatus {
	st := JobStatus{
		Job: j.id, Project: j.pid, State: j.state, Preset: j.plan.Settings.Preset,
		RendersTotal: len(j.plan.Renders), RendersDone: j.cur, RowsTotal: j.plan.Totals.Rows,
		Files: append([]FileInfo{}, j.files...), Error: j.err, Started: j.started.Format(time.RFC3339),
	}
	st.RowsDone = j.rowsDone
	if j.state == StateRendering && j.cur < len(j.plan.Renders) {
		st.Current = &Current{N: j.cur, NextY: j.nextY}
		st.RowsDone += int64(j.nextY)
	}
	if st.RowsTotal > 0 {
		st.Progress = float64(int64(float64(st.RowsDone)/float64(st.RowsTotal)*10000)) / 10000
	}
	if j.folder != "" {
		f := j.folder
		st.Folder = &f
		if j.m.ShowPath {
			p := filepath.Join(j.exports, j.folder)
			st.Path = &p
		}
	}
	if !j.finished.IsZero() {
		f := j.finished.Format(time.RFC3339)
		st.Finished = &f
	}
	return st
}

func (j *Job) liveCheckLocked() *Error {
	switch j.state {
	case StateRendering:
		return nil
	case StateFailed, StateCanceled:
		return jobErr(http.StatusGone, "gone", i18n.M("this export was %s", stateWord(j.state)), map[string]any{"state": j.state})
	}
	return jobErr(http.StatusConflict, "out_of_order", i18n.M("this export is %s", stateWord(j.state)), map[string]any{"state": j.state})
}

// PutRows receives rows [y, y+h) of render n as raw RGBA (§9.2 Rows). It
// returns nil for an exact repeat of rows already received.
func (j *Job) PutRows(n, y, h int, body io.Reader, length int64) error {
	j.mu.Lock()
	if e := j.liveCheckLocked(); e != nil {
		j.mu.Unlock()
		return e
	}
	j.last = j.m.now()
	if n < 0 || n >= len(j.plan.Renders) {
		j.mu.Unlock()
		return jobErr(http.StatusNotFound, "not_found", i18n.M("render %d is not part of this export", n), nil)
	}
	r := j.plan.Renders[n]
	W, H := r.Px[0], r.Px[1]
	if h < 1 || h > MaxBandRows || y < 0 || y > H-h {
		j.mu.Unlock()
		return jobErr(http.StatusBadRequest, "bad_request", i18n.M("rows y=%d h=%d are outside 0..%d (at most %d rows at a time)", y, h, H, MaxBandRows), nil)
	}
	want := int64(W) * int64(h) * 4
	if want > MaxBandBytes || length > MaxBandBytes {
		j.mu.Unlock()
		return jobErr(http.StatusRequestEntityTooLarge, "too_large", i18n.M("a band may hold at most %d bytes; send fewer rows", MaxBandBytes), nil)
	}
	if length >= 0 && length != want {
		j.mu.Unlock()
		return jobErr(http.StatusBadRequest, "wrong_size", i18n.M("expected exactly %d bytes (%d × %d × 4), got %d", want, W, h, length), map[string]any{"expected": want})
	}
	if n < j.cur || (n == j.cur && y+h <= j.nextY) {
		j.mu.Unlock()
		io.Copy(io.Discard, io.LimitReader(body, want))
		return nil // safe retry of rows already received
	}
	if n != j.cur || y != j.nextY || j.encoding || j.receiving {
		e := jobErr(http.StatusConflict, "out_of_order", i18n.M("expected render %d rows from y=%d", j.cur, j.nextY),
			map[string]any{"n": j.cur, "next_y": j.nextY})
		if j.receiving {
			e.Msg = "another band of this export is being received; send the bands one at a time"
		}
		j.mu.Unlock()
		return e
	}
	// One upload at a time: a second concurrent PUT is refused before its band
	// is allocated, so memory stays at one band per job.
	j.receiving = true
	j.mu.Unlock()
	defer func() {
		j.mu.Lock()
		j.receiving = false
		j.mu.Unlock()
	}()

	// Read outside the lock; status requests stay fast during uploads.
	data := make([]byte, want)
	got, err := io.ReadFull(body, data)
	if err != nil && err != io.ErrUnexpectedEOF {
		return jobErr(http.StatusBadRequest, "wrong_size", i18n.M("expected exactly %d bytes, the upload ended after %d", want, got), map[string]any{"expected": want})
	}
	if int64(got) != want {
		return jobErr(http.StatusBadRequest, "wrong_size", i18n.M("expected exactly %d bytes, got %d", want, got), map[string]any{"expected": want})
	}
	if extra, _ := io.CopyN(io.Discard, body, 1); extra > 0 {
		return jobErr(http.StatusBadRequest, "wrong_size", i18n.M("expected exactly %d bytes, got more", want), map[string]any{"expected": want})
	}

	j.mu.Lock()
	defer j.mu.Unlock()
	if e := j.liveCheckLocked(); e != nil {
		return e
	}
	if n != j.cur || y != j.nextY {
		if n < j.cur || y+h <= j.nextY {
			return nil
		}
		return jobErr(http.StatusConflict, "out_of_order", i18n.M("expected render %d rows from y=%d", j.cur, j.nextY),
			map[string]any{"n": j.cur, "next_y": j.nextY})
	}
	if j.buf == nil || j.buf.W != W || j.buf.H != H {
		j.buf = &RGB{W: W, H: H, Pix: make([]byte, W*H*3)}
	}
	compositeRows(j.buf.Pix[y*W*3:(y+h)*W*3], data)
	j.nextY = y + h
	j.last = j.m.now()
	return nil
}

// compositeRows converts RGBA to RGB over white: c' = (c·a + 255·(255−a) + 127) / 255.
func compositeRows(dst, src []byte) {
	for i, o := 0, 0; i+3 < len(src); i, o = i+4, o+3 {
		a := uint32(src[i+3])
		if a == 255 {
			dst[o], dst[o+1], dst[o+2] = src[i], src[i+1], src[i+2]
			continue
		}
		w := 255 * (255 - a)
		dst[o] = byte((uint32(src[i])*a + w + 127) / 255)
		dst[o+1] = byte((uint32(src[i+1])*a + w + 127) / 255)
		dst[o+2] = byte((uint32(src[i+2])*a + w + 127) / 255)
	}
}

// Done encodes every output of render n once all its rows arrived.
func (j *Job) Done(n int) ([]FileInfo, error) {
	j.mu.Lock()
	if out, ok := j.outputs[n]; ok {
		j.mu.Unlock()
		return out, nil // repeat
	}
	if e := j.liveCheckLocked(); e != nil {
		j.mu.Unlock()
		return nil, e
	}
	j.last = j.m.now()
	if n < 0 || n >= len(j.plan.Renders) {
		j.mu.Unlock()
		return nil, jobErr(http.StatusNotFound, "not_found", i18n.M("render %d is not part of this export", n), nil)
	}
	r := j.plan.Renders[n]
	if n != j.cur || j.nextY != r.Px[1] || j.buf == nil || j.encoding {
		e := jobErr(http.StatusConflict, "out_of_order", i18n.M("render %d is not complete: expected render %d rows from y=%d", n, j.cur, j.nextY),
			map[string]any{"n": j.cur, "next_y": j.nextY})
		j.mu.Unlock()
		return nil, e
	}
	j.encoding = true
	buf, tmp := j.buf, j.tmp
	j.mu.Unlock()

	infos, err := j.encodeOutputs(r, buf, tmp)

	j.mu.Lock()
	defer j.mu.Unlock()
	j.encoding = false
	j.last = j.m.now()
	if j.state != StateRendering {
		os.RemoveAll(j.tmp)
		return nil, j.liveCheckLocked()
	}
	if err != nil {
		j.failLocked("io", i18n.M("cannot write %v", err))
		return nil, jobErr(http.StatusInternalServerError, "io", i18n.M("cannot write the export files: %v", err), nil)
	}
	j.outputs[n] = infos
	j.files = append(j.files, infos...)
	j.buf = nil
	j.rowsDone += int64(r.Px[1])
	j.cur++
	j.nextY = 0
	return infos, nil
}

func (j *Job) encodeOutputs(r *Render, buf *RGB, dir string) ([]FileInfo, error) {
	opts := EncodeOptions{DPI: j.plan.Settings.DPI, Software: j.m.Software, Time: j.m.now()}
	var out []FileInfo
	for _, o := range r.Outputs {
		img := buf.Crop(o.Rect[0], o.Rect[0]+o.Rect[2])
		fi, err := writeImageFile(filepath.Join(dir, o.File), img, j.plan.Settings.Format, opts)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", o.File, err)
		}
		fi.File = o.File
		out = append(out, fi)
	}
	return out, nil
}

func writeImageFile(path string, img *RGB, format string, opts EncodeOptions) (FileInfo, error) {
	f, err := os.Create(path)
	if err != nil {
		return FileInfo{}, err
	}
	h := sha256.New()
	cw := &countWriter{w: io.MultiWriter(f, h)}
	bw := bufio.NewWriterSize(cw, 1<<20)
	err = Encode(bw, img, format, opts)
	if err == nil {
		err = bw.Flush()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
		return FileInfo{}, err
	}
	return FileInfo{Px: [2]int{img.W, img.H}, Bytes: cw.n, Sha256: hex.EncodeToString(h.Sum(nil))}, nil
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// Finish writes export.yaml and moves the files to their final folder.
func (j *Job) Finish() (JobStatus, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.state == StateDone {
		return j.statusLocked(), nil
	}
	if e := j.liveCheckLocked(); e != nil {
		return JobStatus{}, e
	}
	j.last = j.m.now()
	if j.cur != len(j.plan.Renders) || j.encoding {
		return JobStatus{}, jobErr(http.StatusConflict, "out_of_order", i18n.M("%d of %d pages are done", j.cur, len(j.plan.Renders)),
			map[string]any{"n": j.cur, "next_y": j.nextY})
	}
	j.state = StateFinishing
	now := j.m.now()
	data, err := Manifest(j.plan, j.outputs, j.confirmed, now, j.m.Version)
	if err == nil {
		err = os.WriteFile(filepath.Join(j.tmp, "export.yaml"), data, 0o644)
	}
	if err != nil {
		j.failLocked("io", i18n.M("cannot write export.yaml: %v", err))
		return JobStatus{}, jobErr(http.StatusInternalServerError, "io", i18n.M("cannot write export.yaml: %v", err), nil)
	}
	base := now.Format("20060102-150405") + "-" + j.plan.Settings.Preset
	name := base
	for i := 2; ; i++ {
		if _, err := os.Lstat(filepath.Join(j.exports, name)); os.IsNotExist(err) {
			break
		}
		if i > 1000 {
			j.failLocked("io", i18n.M("no free export folder name"))
			return JobStatus{}, jobErr(http.StatusInternalServerError, "io", i18n.M("no free export folder name"), nil)
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
	if err := os.Rename(j.tmp, filepath.Join(j.exports, name)); err != nil {
		j.failLocked("io", i18n.M("cannot rename the export folder: %v", err))
		return JobStatus{}, jobErr(http.StatusInternalServerError, "io", i18n.M("cannot rename the export folder: %v", err), nil)
	}
	j.folder = name
	j.state = StateDone
	j.finished = now
	return j.statusLocked(), nil
}

// Cancel stops a running job and removes its temp folder; a finished job is
// only forgotten (its files are never deleted).
func (j *Job) Cancel() JobStatus {
	j.mu.Lock()
	switch j.state {
	case StateRendering, StateFinishing:
		j.state = StateCanceled
		j.buf = nil
		j.finished = j.m.now()
		os.RemoveAll(j.tmp)
	case StateDone:
		st := j.statusLocked()
		j.mu.Unlock()
		j.m.forget(j.id)
		return st
	}
	st := j.statusLocked()
	j.mu.Unlock()
	return st
}
