package edit

import (
	"sync"
)

// The event hub (editor.md §6.4): one subscription per open event stream
// (one per tab and book). Events are delivered on a buffered channel; a
// subscriber that does not keep up is dropped (its channel is closed), so
// the browser reconnects and re-checks the revs it holds.

// Event is one server-sent event.
type Event struct {
	Name string
	Data map[string]any
}

// Sub is one event stream.
type Sub struct {
	C       chan Event
	pid     string
	b       *bookState // the book it was opened on (still known once deleted)
	key     string
	session string
	closed  bool
}

// Session is the edit session the stream was opened with ("" = read-only).
func (s *Sub) Session() string { return s.session }

// Hub fans events out to the streams of each book folder.
type Hub struct {
	mu   sync.Mutex
	subs map[string]map[*Sub]bool // folder key → streams
}

func newHub() *Hub { return &Hub{subs: map[string]map[*Sub]bool{}} }

const subBuffer = 128

func (h *Hub) add(b *bookState, pid, session string) (*Sub, int) {
	s := &Sub{C: make(chan Event, subBuffer), pid: pid, b: b, key: folderKey(b.dir), session: session}
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.subs[s.key]
	if m == nil {
		m = map[*Sub]bool{}
		h.subs[s.key] = m
	}
	m[s] = true
	return s, len(m)
}

// remove unsubscribes s and returns how many streams the book still has.
func (h *Hub) remove(s *Sub) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.subs[s.key]
	if m[s] {
		delete(m, s)
		if !s.closed {
			s.closed = true
			close(s.C)
		}
	}
	if len(m) == 0 {
		delete(h.subs, s.key)
		return 0
	}
	return len(m)
}

// count returns the number of streams of a book.
func (h *Hub) count(b *bookState) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs[folderKey(b.dir)])
}

// send delivers an event to the streams of a book; only to those of one
// session when session != "".
func (h *Hub) send(b *bookState, name string, data map[string]any, session string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs[folderKey(b.dir)] {
		if session != "" && s.session != session {
			continue
		}
		if s.closed {
			continue
		}
		d := make(map[string]any, len(data)+1)
		for k, v := range data {
			d[k] = v
		}
		d["pid"] = s.pid
		select {
		case s.C <- Event{Name: name, Data: d}:
		default:
			// Too slow: drop it; the client reconnects and resynchronises.
			s.closed = true
			close(s.C)
		}
	}
}

func strOrNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// fileChanged broadcasts file-changed (rev nil = the file is gone).
func (h *Hub) fileChanged(b *bookState, rel, sid string, rev *string, by, session string) {
	var r any
	if rev != nil {
		r = *rev
	}
	h.send(b, "file-changed", map[string]any{"file": rel, "sid": strOrNil(sid), "rev": r, "by": by,
		"session": strOrNil(session)}, "")
}

// mediaChanged broadcasts media-changed.
func (h *Hub) mediaChanged(b *bookState, added, removed []string, by string) {
	if added == nil {
		added = []string{}
	}
	if removed == nil {
		removed = []string{}
	}
	h.send(b, "media-changed", map[string]any{"added": added, "removed": removed, "by": by}, "")
}

// lockEvent broadcasts the lock state; "mine" is computed per stream.
func (h *Hub) lockEvent(b *bookState, state, holderSession string, holder *Holder) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs[folderKey(b.dir)] {
		if s.closed {
			continue
		}
		d := map[string]any{"pid": s.pid, "state": state, "mine": holderSession != "" && s.session == holderSession,
			"holder": holder}
		select {
		case s.C <- Event{Name: "lock", Data: d}:
		default:
			s.closed = true
			close(s.C)
		}
	}
}

// closeAll ends every event stream (server shutdown), so the stream
// handlers return and http.Server.Shutdown does not wait out its timeout.
func (h *Hub) closeAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, m := range h.subs {
		for s := range m {
			if !s.closed {
				s.closed = true
				close(s.C)
			}
		}
	}
}

// closeBook sends a last event to every stream of b, ends them and forgets
// them (the book was deleted; a new book of the same folder starts afresh).
func (h *Hub) closeBook(b *bookState, name string, data map[string]any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	k := folderKey(b.dir)
	for s := range h.subs[k] {
		if s.closed || s.b != b {
			continue
		}
		d := map[string]any{"pid": s.pid}
		for k, v := range data {
			d[k] = v
		}
		select {
		case s.C <- Event{Name: name, Data: d}:
		default:
		}
		s.closed = true
		close(s.C)
		delete(h.subs[k], s)
	}
	if len(h.subs[k]) == 0 {
		delete(h.subs, k)
	}
}

// CloseStreams ends every open event stream (shutdown; see Close).
func (m *Manager) CloseStreams() { m.hub.closeAll() }
