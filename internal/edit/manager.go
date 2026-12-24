// Package edit is the editor's save pipeline and everything around it
// (editor.md §3–§9): canonical minimal-edit saves with revisions, spread
// operations, the one-writer lock, change events and photo uploads.
package edit

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"pliego/internal/geometry"
	"pliego/internal/i18n"
	"pliego/internal/model"
	"pliego/internal/project"
	"pliego/internal/yamlio"
)

// Limits (editor.md §3.1, §9.1).
const (
	MaxSpreadBody         = 8 << 20
	MaxBookBody           = 1 << 20
	MaxJSONBody           = 1 << 20
	DefaultMaxImageUpload = 200 << 20
	MaxSpreads            = 250
	MaxMegapixels         = 150
	AutosaveMS            = 2000
)

// Error is an API error with its HTTP status and code (editor.md §3.3).
type Error struct {
	Status  int
	Code    string
	Message string
	Extra   map[string]any
	Msg     i18n.Msg // Message as an English format (In)
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// In writes the message in lang.
func (e *Error) In(lang string) string {
	if e.Msg.IsZero() {
		return e.Message
	}
	return e.Msg.In(lang)
}

// errf returns an API error; en is an English format (Catalan catalog).
func errf(status int, code, en string, args ...any) *Error {
	m := i18n.M(en, args...)
	return &Error{Status: status, Code: code, Message: m.String(), Msg: m}
}

func (e *Error) with(k string, v any) *Error {
	if e.Extra == nil {
		e.Extra = map[string]any{}
	}
	e.Extra[k] = v
	return e
}

// Errors without extra fields.
var (
	ErrLastSpread = errf(http.StatusUnprocessableEntity, "last_spread", "a book needs at least one double page")
	ErrNotPages   = errf(http.StatusUnprocessableEntity, "not_pages", "the cover and the endpapers can't be deleted or moved")
)

// Manager owns the per-book write mutexes, the locks, the event hub and the
// watchers of one Pliego process.
type Manager struct {
	WS             *project.Workspace
	Logger         *log.Logger
	MaxImageUpload int64

	// Timing (editor.md §6); tests shorten them.
	Heartbeat    time.Duration // lock file refresh (10 s)
	StaleAfter   time.Duration // a lock older than this may be taken (30 s)
	Grace        time.Duration // a session lives this long after its last stream closed (20 s)
	TakeoverWait time.Duration // how long a holder may take to release (5 s)
	PollEvery    time.Duration // watcher: book.yaml and spreads/ (1 s)
	MediaEvery   time.Duration // watcher: images/ (3 s)
	PingEvery    time.Duration // SSE comment ping (15 s)

	server string // random id of this process

	mu    sync.Mutex
	books map[string]*bookState // by folder key

	hub   *Hub
	locks *locks
}

// NewManager creates the manager of a workspace.
func NewManager(ws *project.Workspace, logger *log.Logger) *Manager {
	if logger == nil {
		logger = log.Default()
	}
	m := &Manager{WS: ws, Logger: logger, MaxImageUpload: DefaultMaxImageUpload,
		Heartbeat: 10 * time.Second, StaleAfter: 30 * time.Second, Grace: 20 * time.Second,
		TakeoverWait: 5 * time.Second, PollEvery: time.Second, MediaEvery: 3 * time.Second,
		PingEvery: 15 * time.Second,
		server:    randomHex(8), books: map[string]*bookState{}}
	m.hub = newHub()
	m.locks = newLocks(m)
	return m
}

// ServerID is the random id of this process (lock files, hello events).
func (m *Manager) ServerID() string { return m.server }

// Hub returns the event hub.
func (m *Manager) Hub() *Hub { return m.hub }

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// bookState is what the manager keeps per project folder.
type bookState struct {
	mu     sync.Mutex // the write mutex: every write to this book is serialised
	dir    string
	pid    string
	writes map[string]stamp // rel path → last write by the app
	hashes map[string]hashEntry
	watch  *watcher // set while the book has event streams
	// deleted: moved to the trash (DeleteProject); set with b.mu and the
	// locks' mutex held, so grant never writes a lock into a gone folder.
	deleted bool
}

type stamp struct {
	size  int64
	mtime int64
	rev   string
}

type hashEntry struct {
	size  int64
	mtime int64
	sum   string
}

func folderKey(dir string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(dir)
	}
	return dir
}

// book returns the state of a project, resolving {pid}.
func (m *Manager) book(pid string) (*bookState, error) {
	dir, err := m.WS.ProjectDir(pid)
	if err != nil {
		return nil, projectError(err, pid)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	k := folderKey(dir)
	b := m.books[k]
	if b == nil {
		b = &bookState{dir: dir, pid: pid, writes: map[string]stamp{}, hashes: map[string]hashEntry{}}
		m.books[k] = b
	}
	b.pid = pid
	return b, nil
}

func projectError(err error, pid string) *Error {
	switch err {
	case project.ErrBadID:
		return errf(http.StatusBadRequest, "bad_request", "invalid project %q", pid)
	case project.ErrForbidden:
		return errf(http.StatusForbidden, "forbidden", "project %q is outside the allowed folder", pid)
	case project.ErrNotFound, model.ErrNotProject:
		return errf(http.StatusNotFound, "not_found", "project %q not found", pid)
	}
	return errf(http.StatusInternalServerError, "internal", "%v", err)
}

// record notes a file written by the app so the watcher does not report it.
func (b *bookState) record(rel string, data []byte) {
	full := filepath.Join(b.dir, filepath.FromSlash(rel))
	st, err := os.Stat(full)
	if err != nil {
		delete(b.writes, rel)
		return
	}
	b.writes[rel] = stamp{size: st.Size(), mtime: st.ModTime().UnixNano(), rev: yamlio.Rev(data)}
}

// recordGone notes a file removed by the app.
func (b *bookState) recordGone(rel string) { b.writes[rel] = stamp{size: -1} }

// CleanRev strips quotes and a weak prefix from an If-Match value.
func CleanRev(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "W/")
	return strings.Trim(s, `"`)
}

func yamlErr(file string, e *yamlio.Error) *Error {
	return errf(http.StatusUnprocessableEntity, "yaml_error", "%s: %s", file, e.Message).
		with("file", file).with("line", e.Line).with("column", e.Column)
}

// spreadDoc is the GET spread response of a spread (architecture §4.1).
func (m *Manager) spreadDoc(pid, sid string) (map[string]any, error) {
	a, err := m.WS.Open(pid)
	if err != nil {
		return nil, err
	}
	p := a.Project
	if p.Book == nil {
		return nil, yamlErr("book.yaml", p.BookDoc.Err)
	}
	e := p.Entry(sid)
	if e == nil || e.Doc == nil {
		return nil, nil
	}
	if e.Doc.Err != nil {
		return nil, yamlErr(e.Doc.Path, e.Doc.Err)
	}
	info, _ := a.Info(sid)
	return map[string]any{"id": sid, "rev": e.Doc.Rev, "info": info, "spread": e.Spread, "problems": a.SpreadProblems(sid)}, nil
}

// geometryOf is the "geometry" member of answers.
func geometryOf(p *model.Project) map[string]any {
	return map[string]any{"page_count": p.Layout.PageCount, "spine": p.Layout.Spine}
}

func infosOrEmpty(in []geometry.SpreadInfo) []geometry.SpreadInfo {
	if in == nil {
		return []geometry.SpreadInfo{}
	}
	return in
}
