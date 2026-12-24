package edit

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"pliego/internal/model"
	"pliego/internal/yamlio"
)

// One writer per book (editor.md §6): the lock is <project>/.cache/lock, a
// JSON file written atomically, so two Pliego processes on the same folder
// respect each other. Sessions of this process live in memory: a session is
// alive while its tab keeps an event stream open and for Grace after the
// last stream closed.

// LockRel is the lock file, relative to the project folder.
const LockRel = ".cache/lock"

type lockFile struct {
	Session   string    `json:"session"`
	Client    string    `json:"client"`
	Label     string    `json:"label"`
	Server    string    `json:"server"`
	OSPid     int       `json:"os_pid"`
	Host      string    `json:"host"`
	Acquired  time.Time `json:"acquired"`
	Heartbeat time.Time `json:"heartbeat"`
}

// Holder describes who edits a book (Session answers, lock events).
type Holder struct {
	Label string `json:"label"`
	Since string `json:"since"`
	Here  bool   `json:"here"`
	// SameTab is set only in a Session answer: the holder is an earlier
	// editor of this same browser tab that is still saving and letting go
	// (or a duplicated tab). The client waits a moment and asks again.
	SameTab bool `json:"same_tab,omitempty"`
}

// SessionResult is the answer of POST …/session (editor.md §3.3).
type SessionResult struct {
	Session  *string  `json:"session"`
	Mode     string   `json:"mode"`
	Reason   string   `json:"reason,omitempty"`
	Features []string `json:"features,omitempty"`
	File     string   `json:"file,omitempty"`
	Line     int      `json:"line,omitempty"`
	Holder   *Holder  `json:"holder"`
}

const (
	sessLive = iota
	sessExpired
	sessLost
)

type editSession struct {
	id, client, label string
	b                 *bookState
	acquired          time.Time
	streams           int
	lastSeen          time.Time
	state             int
	released          chan struct{}
}

type locks struct {
	m    *Manager
	mu   sync.Mutex
	byID map[string]*editSession
	gone map[string]int // ended sessions: id → state (sessExpired, sessLost)
	// alias maps the id a reloaded tab used before to the session it was
	// given back under a new id (see Acquire). The old id stays valid for
	// writes for a while, so keepalive saves sent while the old page closed
	// still land; releasing the old id only drops the alias.
	alias   map[string]sessAlias
	janitor bool
	stop    chan struct{}
}

type sessAlias struct {
	to    string
	until time.Time
}

func newLocks(m *Manager) *locks {
	return &locks{m: m, byID: map[string]*editSession{}, gone: map[string]int{}, alias: map[string]sessAlias{},
		stop: make(chan struct{})}
}

// session returns the live session of an id or of a recent alias. l.mu held.
func (l *locks) session(id string) *editSession {
	if s := l.byID[id]; s != nil {
		return s
	}
	if a, ok := l.alias[id]; ok {
		if time.Now().Before(a.until) {
			return l.byID[a.to]
		}
		delete(l.alias, id)
	}
	return nil
}

var clientRe = regexp.MustCompile(`^[0-9a-fA-F]{16,64}$`)

func lockPath(dir string) string { return filepath.Join(dir, filepath.FromSlash(LockRel)) }

// readLock reads the lock file (nil when missing or unreadable).
func readLock(dir string) *lockFile {
	var data []byte
	var err error
	// On Windows a read can fail for a moment while another process replaces
	// the file (rename): try again rather than taking the lock for absent.
	for i := 0; i < 6; i++ {
		if data, err = os.ReadFile(lockPath(dir)); err == nil || errors.Is(err, fs.ErrNotExist) {
			break
		}
		time.Sleep(time.Duration(10*(i+1)) * time.Millisecond)
	}
	if err != nil {
		return nil
	}
	var lf lockFile
	if json.Unmarshal(data, &lf) != nil || lf.Session == "" {
		return nil
	}
	// The heartbeat refreshes only the file's time (see sweep).
	if info, err := os.Stat(lockPath(dir)); err == nil && info.ModTime().After(lf.Heartbeat) {
		lf.Heartbeat = info.ModTime().UTC()
	}
	return &lf
}

func writeLock(dir string, lf *lockFile) error {
	data, err := json.MarshalIndent(lf, "", "  ")
	if err != nil {
		return err
	}
	_, err = yamlio.WriteAtomic(lockPath(dir), append(data, '\n'))
	return err
}

// removeLock removes the lock file when it still names session.
func removeLock(dir, session string) {
	if lf := readLock(dir); lf != nil && lf.Session == session {
		os.Remove(lockPath(dir))
	}
}

func (l *locks) stale(lf *lockFile, now time.Time) bool {
	if now.Sub(lf.Heartbeat) > l.m.StaleAfter {
		return true
	}
	// Another Pliego on this machine that was killed (Task Manager, a crash):
	// its lock is free at once instead of after StaleAfter (review UX-2).
	return lf.Server != l.m.server && lf.OSPid > 0 && lf.Host == hostName() && !processAlive(lf.OSPid)
}

func holderOf(lf *lockFile, server string) *Holder {
	if lf == nil {
		return nil
	}
	return &Holder{Label: lf.Label, Since: lf.Acquired.UTC().Format(time.RFC3339), Here: lf.Server == server}
}

// currentHolder returns the live holder of a book (nil = free). l.mu held.
func (l *locks) currentHolder(b *bookState) (*lockFile, *Holder) {
	lf := readLock(b.dir)
	if lf == nil || l.stale(lf, time.Now()) {
		return nil, nil
	}
	if lf.Server == l.m.server {
		if s := l.byID[lf.Session]; s == nil || s.state != sessLive {
			return nil, nil // a leftover of this process
		}
	}
	return lf, holderOf(lf, l.m.server)
}

func hostName() string {
	h, _ := os.Hostname()
	return h
}

// Acquire is POST /api/projects/{pid}/session (editor.md §6.2).
func (m *Manager) Acquire(pid, client, label string, takeOver bool) (*SessionResult, error) {
	b, err := m.book(pid)
	if err != nil {
		return nil, err
	}
	if !clientRe.MatchString(client) {
		return nil, errf(http.StatusBadRequest, "bad_request", "client must be 16 to 64 hex digits")
	}
	client = strings.ToLower(client)
	label = strings.TrimSpace(label)
	if r := []rune(label); len(r) > 60 {
		label = string(r[:60])
	}
	if label == "" {
		label = "Browser"
	}
	p, err := model.Load(b.dir)
	if err != nil {
		return nil, projectError(err, pid)
	}
	if p.Book == nil {
		res := &SessionResult{Mode: "read_only", Reason: "book_error", File: "book.yaml"}
		if p.BookDoc.Err != nil {
			res.Line = p.BookDoc.Err.Line
		}
		return res, nil
	}
	if len(p.Book.Requires) > 0 {
		return &SessionResult{Mode: "read_only", Reason: "requires", Features: p.Book.Requires}, nil
	}
	l := m.locks
	l.mu.Lock()
	lf, holder := l.currentHolder(b)
	if lf != nil && lf.Client == client && lf.Server == m.server {
		s := l.byID[lf.Session]
		if s.streams == 0 {
			// The same tab again after a reload: the old page is gone (no
			// event stream). Give the lock back, under a new session id so a
			// late release from the old page cannot end the new one.
			res, err := l.rotate(s)
			l.mu.Unlock()
			return res, err
		}
		if !takeOver {
			// A live page of the same tab id: an earlier editor of this tab
			// still finishing, or a duplicated tab (sessionStorage is
			// copied). Never two writers: answer read-only.
			l.mu.Unlock()
			holder.SameTab = true
			return &SessionResult{Mode: "read_only", Reason: "locked", Holder: holder}, nil
		}
	}
	if lf != nil {
		if !takeOver {
			l.mu.Unlock()
			return &SessionResult{Mode: "read_only", Reason: "locked", Holder: holder}, nil
		}
		if hs := l.byID[lf.Session]; hs != nil && lf.Server == m.server {
			// Ask the holder (a tab of this process) to save and let go.
			released := hs.released
			hid := hs.id
			l.mu.Unlock()
			m.hub.send(b, "lock-request", map[string]any{"from": map[string]any{"label": label},
				"deadline_ms": m.TakeoverWait.Milliseconds()}, hid)
			select {
			case <-released:
			case <-time.After(m.TakeoverWait):
			}
			l.mu.Lock()
			if hs.state == sessLive && l.byID[hs.id] == hs {
				l.end(hs, sessLost, "taken_over")
			}
		}
		// Another process: its heartbeat notices the new lock file.
	}
	res, err := l.grant(b, client, label)
	l.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return res, nil
}

// rotate gives a session back under a new id (a reloaded tab). l.mu held.
func (l *locks) rotate(old *editSession) (*SessionResult, error) {
	now := time.Now()
	s := &editSession{id: randomHex(16), client: old.client, label: old.label, b: old.b, acquired: old.acquired,
		lastSeen: now, released: make(chan struct{})}
	lf := &lockFile{Session: s.id, Client: s.client, Label: s.label, Server: l.m.server, OSPid: os.Getpid(),
		Host: hostName(), Acquired: s.acquired.UTC(), Heartbeat: now.UTC()}
	if err := writeLock(s.b.dir, lf); err != nil {
		return nil, errf(http.StatusInternalServerError, "io", "cannot write the lock file: %v", err)
	}
	delete(l.byID, old.id)
	select {
	case <-old.released:
	default:
		close(old.released)
	}
	old.state = sessLost
	l.byID[s.id] = s
	keep := l.m.StaleAfter
	if keep < l.m.Grace {
		keep = l.m.Grace
	}
	l.alias[old.id] = sessAlias{to: s.id, until: now.Add(keep)}
	for k, a := range l.alias {
		if a.to == old.id {
			l.alias[k] = sessAlias{to: s.id, until: a.until}
		}
	}
	l.startJanitor()
	l.m.hub.lockEvent(s.b, "held", s.id, holderOf(lf, l.m.server))
	id := s.id
	return &SessionResult{Session: &id, Mode: "edit"}, nil
}

// grant creates a session and writes the lock file. l.mu held.
func (l *locks) grant(b *bookState, client, label string) (*SessionResult, error) {
	if b.deleted {
		return nil, errf(http.StatusNotFound, "not_found", "project %q not found", b.pid)
	}
	now := time.Now()
	s := &editSession{id: randomHex(16), client: client, label: label, b: b, acquired: now, lastSeen: now,
		released: make(chan struct{})}
	lf := &lockFile{Session: s.id, Client: client, Label: label, Server: l.m.server, OSPid: os.Getpid(),
		Host: hostName(), Acquired: now.UTC(), Heartbeat: now.UTC()}
	if err := writeLock(b.dir, lf); err != nil {
		return nil, errf(http.StatusInternalServerError, "io", "cannot write the lock file: %v", err)
	}
	l.byID[s.id] = s
	cleanUploadTemps(b.dir)
	cleanWriteTemps(b.dir)
	l.startJanitor()
	h := holderOf(lf, l.m.server)
	l.m.hub.lockEvent(b, "held", s.id, h)
	id := s.id
	return &SessionResult{Session: &id, Mode: "edit"}, nil
}

// end finishes a session (expired or lost). l.mu held.
func (l *locks) end(s *editSession, state int, reason string) {
	s.state = state
	delete(l.byID, s.id)
	l.gone[s.id] = state
	select {
	case <-s.released:
	default:
		close(s.released)
	}
	if state == sessExpired {
		removeLock(s.b.dir, s.id)
		reason = "expired"
	}
	l.m.hub.send(s.b, "lock-lost", map[string]any{"reason": reason}, s.id)
	lf, h := l.currentHolder(s.b)
	if lf == nil {
		l.m.hub.lockEvent(s.b, "free", "", nil)
	} else {
		l.m.hub.lockEvent(s.b, "held", lf.Session, h)
	}
}

// Release is DELETE /api/projects/{pid}/session/{session}; idempotent.
func (m *Manager) Release(pid, session string) error {
	b, err := m.book(pid)
	if err != nil {
		return err
	}
	l := m.locks
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.alias[session]; ok {
		// A late release from the page before a reload: the session lives
		// on under its new id.
		delete(l.alias, session)
		return nil
	}
	s := l.byID[session]
	if s == nil || folderKey(s.b.dir) != folderKey(b.dir) {
		return nil
	}
	delete(l.byID, session)
	l.gone[session] = sessLost
	select {
	case <-s.released:
	default:
		close(s.released)
	}
	removeLock(b.dir, session)
	m.hub.lockEvent(b, "free", "", nil)
	return nil
}

func lockedErr(h *Holder) *Error {
	e := errf(http.StatusLocked, "locked", "this book is being edited in another window")
	return e.with("holder", h)
}

// check is the write check (editor.md §6.3); b.mu is held by the caller.
func (l *locks) check(b *bookState, session string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if session == "" {
		_, h := l.currentHolder(b)
		return lockedErr(h)
	}
	s := l.session(session)
	if s == nil {
		if l.gone[session] == sessExpired {
			return errf(http.StatusLocked, "session_expired", "the edit session timed out")
		}
		_, h := l.currentHolder(b)
		if h == nil && l.gone[session] == 0 {
			// A session this process never gave out (Pliego was started again)
			// and nobody holds the book: the page asks for a new session and
			// saves, instead of thinking another window took it (review UX-2).
			return errf(http.StatusLocked, "session_expired", "the edit session timed out")
		}
		return lockedErr(h)
	}
	if folderKey(s.b.dir) != folderKey(b.dir) {
		_, h := l.currentHolder(b)
		return lockedErr(h)
	}
	now := time.Now()
	if s.streams == 0 && now.Sub(s.lastSeen) > l.m.Grace {
		l.end(s, sessExpired, "expired")
		return errf(http.StatusLocked, "session_expired", "the edit session timed out")
	}
	lf := readLock(b.dir)
	if lf == nil && !lockMissing(b.dir) {
		// The lock file is there but can't be read just now: never write over
		// it (it may be another process's take-over); the client retries.
		return errf(http.StatusServiceUnavailable, "io", "the lock file can't be read just now")
	}
	if lf == nil {
		// Someone cleared .cache: nobody else holds it, so write it again.
		lf = &lockFile{Session: s.id, Client: s.client, Label: s.label, Server: l.m.server, OSPid: os.Getpid(),
			Host: hostName(), Acquired: s.acquired.UTC(), Heartbeat: now.UTC()}
		if err := writeLock(b.dir, lf); err != nil {
			return errf(http.StatusInternalServerError, "io", "cannot write the lock file: %v", err)
		}
		return nil
	}
	if lf.Session != s.id {
		l.end(s, sessLost, "taken_over")
		return lockedErr(holderOf(lf, l.m.server))
	}
	return nil
}

// LockState is the "lock" member of hello events.
func (m *Manager) lockState(b *bookState, session string) map[string]any {
	l := m.locks
	l.mu.Lock()
	defer l.mu.Unlock()
	lf, h := l.currentHolder(b)
	if lf == nil {
		return map[string]any{"state": "free", "mine": false, "holder": nil}
	}
	return map[string]any{"state": "held", "mine": session != "" && lf.Session == session, "holder": h}
}

// streamOpened / streamClosed keep a session alive while its tab listens.
func (l *locks) streamOpened(b *bookState, session string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if s := l.byID[session]; s != nil && folderKey(s.b.dir) == folderKey(b.dir) {
		s.streams++
		s.lastSeen = time.Now()
	}
}

func (l *locks) streamClosed(b *bookState, session string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if s := l.byID[session]; s != nil && folderKey(s.b.dir) == folderKey(b.dir) {
		if s.streams > 0 {
			s.streams--
		}
		s.lastSeen = time.Now()
	}
}

// startJanitor runs the heartbeat loop while sessions exist. l.mu held.
func (l *locks) startJanitor() {
	if l.janitor {
		return
	}
	l.janitor = true
	go l.loop()
}

func (l *locks) loop() {
	t := time.NewTicker(l.tick())
	defer t.Stop()
	for {
		select {
		case <-l.stop:
			return
		case <-t.C:
		}
		l.mu.Lock()
		l.sweep(time.Now())
		if len(l.byID) == 0 {
			l.janitor = false
			l.mu.Unlock()
			return
		}
		l.mu.Unlock()
	}
}

// tick is the janitor period: the heartbeat, or less when the grace is short.
func (l *locks) tick() time.Duration {
	d := l.m.Heartbeat
	if g := l.m.Grace / 2; g > 0 && g < d {
		d = g
	}
	if d <= 0 {
		d = time.Second
	}
	return d
}

// sweep expires dead sessions and refreshes the heartbeat of live ones. l.mu held.
func (l *locks) sweep(now time.Time) {
	for k, a := range l.alias {
		if !now.Before(a.until) {
			delete(l.alias, k)
		}
	}
	for _, s := range l.byID {
		if s.streams == 0 && now.Sub(s.lastSeen) > l.m.Grace {
			l.end(s, sessExpired, "expired")
			continue
		}
		lf := readLock(s.b.dir)
		if lf != nil && lf.Session != s.id {
			l.end(s, sessLost, "taken_over")
			continue
		}
		if lf == nil {
			if !lockMissing(s.b.dir) {
				continue // unreadable for a moment: never write over it; next tick
			}
			// Someone cleared .cache: nobody else holds it, so write it again.
			lf = &lockFile{Session: s.id, Client: s.client, Label: s.label, Server: l.m.server, OSPid: os.Getpid(),
				Host: hostName(), Acquired: s.acquired.UTC(), Heartbeat: now.UTC()}
			if err := writeLock(s.b.dir, lf); err != nil {
				l.m.Logger.Printf("edit: cannot write the lock of %s: %v", s.b.dir, err)
			}
			continue
		}
		if now.Sub(lf.Heartbeat) >= l.m.Heartbeat/2 {
			// Refresh only the file's time, never its content (readLock counts
			// the later of the two). Reading and then rewriting the file is not
			// atomic: a write landing just after another process's take-over
			// (a Windows rename can wait for readers) put our session back and
			// both processes thought they held the book. A late touch only
			// freshens the new holder's lock.
			if err := os.Chtimes(lockPath(s.b.dir), now, now); err != nil && !errors.Is(err, fs.ErrNotExist) {
				l.m.Logger.Printf("edit: cannot refresh the lock of %s: %v", s.b.dir, err)
			}
		}
	}
}

// cleanUploadTemps removes stale upload temp files of a book (§8.1).
func cleanUploadTemps(dir string) {
	for _, sub := range []string{"images", "assets"} {
		filepath.WalkDir(filepath.Join(dir, sub), func(p string, de fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if !de.IsDir() && strings.HasPrefix(de.Name(), ".upload-") && strings.HasSuffix(de.Name(), ".tmp") {
				if info, err := de.Info(); err == nil && time.Since(info.ModTime()) > time.Minute {
					os.Remove(p)
				}
			}
			return nil
		})
	}
}

// Close stops the background work of the manager (tests, shutdown). Locks
// held by this process are released.
func (m *Manager) Close() {
	m.stopWatchers()
	l := m.locks
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-l.stop:
	default:
		close(l.stop)
	}
	for _, s := range l.byID {
		removeLock(s.b.dir, s.id)
		delete(l.byID, s.id)
	}
}

// cleanWriteTemps removes temp files of atomic writes (".pliego-*.tmp", see
// yamlio.WriteAtomic) older than a minute: left only when the process was
// killed between writing and renaming (review data-F3).
func cleanWriteTemps(dir string) {
	for _, sub := range []string{"", "spreads", ".cache"} {
		ents, err := os.ReadDir(filepath.Join(dir, sub))
		if err != nil {
			continue
		}
		for _, de := range ents {
			n := de.Name()
			if de.IsDir() || !strings.HasPrefix(n, ".pliego-") || !strings.HasSuffix(n, ".tmp") {
				continue
			}
			if info, err := de.Info(); err == nil && time.Since(info.ModTime()) > time.Minute {
				os.Remove(filepath.Join(dir, sub, n))
			}
		}
	}
}

// lockMissing reports whether the book has no lock file at all.
func lockMissing(dir string) bool {
	_, err := os.Stat(lockPath(dir))
	return errors.Is(err, fs.ErrNotExist)
}
