package edit

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"pliego/internal/yamlio"
)

// The watcher (editor.md §6.4): while a book has at least one event stream,
// poll book.yaml and spreads/ every PollEvery and images/ every MediaEvery.
// A file whose (size, mtime) differs from the last seen and from the last
// write recorded by the app is an outside change. No fsnotify (ADR-011).

type fileStat struct {
	size  int64
	mtime int64
}

type watcher struct {
	stop   chan struct{}
	done   chan struct{}
	files  map[string]fileStat // rel → last seen
	images map[string]bool     // names under images/ (lower-case key → true)
	names  map[string]string   // lower-case → name as listed
}

// Subscribe opens an event stream for a book. The caller must call
// Unsubscribe when the stream ends.
func (m *Manager) Subscribe(pid, session string) (*Sub, map[string]any, error) {
	b, err := m.book(pid)
	if err != nil {
		return nil, nil, err
	}
	s, n := m.hub.add(b, pid, session)
	if session != "" {
		m.locks.streamOpened(b, session)
	}
	if n == 1 {
		m.startWatcher(b)
	}
	hello := map[string]any{"server": m.server, "pid": pid, "session": strOrNil(session), "lock": m.lockState(b, session)}
	return s, hello, nil
}

// Unsubscribe ends an event stream.
func (m *Manager) Unsubscribe(s *Sub) {
	// The book the stream was opened on: its pid may no longer resolve (the
	// book was deleted or renamed) and its watcher must stop all the same.
	b := s.b
	left := m.hub.remove(s)
	if s.session != "" {
		m.locks.streamClosed(b, s.session)
	}
	if left == 0 {
		m.stopWatcher(b)
	}
}

func (m *Manager) startWatcher(b *bookState) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.watch != nil {
		return
	}
	w := &watcher{stop: make(chan struct{}), done: make(chan struct{})}
	w.files = scanFiles(b.dir)
	w.images, w.names = scanImages(b.dir)
	b.watch = w
	go m.watchLoop(b, w)
}

func (m *Manager) stopWatcher(b *bookState) {
	b.mu.Lock()
	w := b.watch
	if w != nil && m.hub.count(b) == 0 {
		b.watch = nil
		close(w.stop)
	} else {
		w = nil
	}
	b.mu.Unlock()
	if w != nil {
		<-w.done
	}
}

func (m *Manager) stopWatchers() {
	m.mu.Lock()
	var all []*bookState
	for _, b := range m.books {
		all = append(all, b)
	}
	m.mu.Unlock()
	for _, b := range all {
		b.mu.Lock()
		w := b.watch
		b.watch = nil
		if w != nil {
			close(w.stop)
		}
		b.mu.Unlock()
		if w != nil {
			<-w.done
		}
	}
}

func (m *Manager) watchLoop(b *bookState, w *watcher) {
	defer close(w.done)
	every := m.PollEvery
	if every <= 0 {
		every = time.Second
	}
	mediaEvery := m.MediaEvery
	if mediaEvery <= 0 {
		mediaEvery = 3 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	lastMedia := time.Now()
	for {
		select {
		case <-w.stop:
			return
		case <-t.C:
		}
		m.pollFiles(b, w)
		if time.Since(lastMedia) >= mediaEvery {
			lastMedia = time.Now()
			m.pollImages(b, w)
		}
	}
}

// scanFiles stats book.yaml and spreads/*.yaml.
func scanFiles(dir string) map[string]fileStat {
	out := map[string]fileStat{}
	if st, err := os.Stat(filepath.Join(dir, "book.yaml")); err == nil {
		out["book.yaml"] = fileStat{st.Size(), st.ModTime().UnixNano()}
	}
	ents, _ := os.ReadDir(filepath.Join(dir, "spreads"))
	for _, de := range ents {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".yaml") {
			continue
		}
		if info, err := de.Info(); err == nil {
			out["spreads/"+de.Name()] = fileStat{info.Size(), info.ModTime().UnixNano()}
		}
	}
	return out
}

// scanImages lists the files directly under images/ (names only).
func scanImages(dir string) (map[string]bool, map[string]string) {
	set := map[string]bool{}
	names := map[string]string{}
	ents, _ := os.ReadDir(filepath.Join(dir, "images"))
	for _, de := range ents {
		n := de.Name()
		if de.IsDir() || strings.HasPrefix(n, ".") {
			continue
		}
		k := strings.ToLower(n)
		set[k] = true
		names[k] = n
	}
	return set, names
}

func sidOf(rel string) string {
	if strings.HasPrefix(rel, "spreads/") {
		return strings.TrimSuffix(strings.TrimPrefix(rel, "spreads/"), ".yaml")
	}
	return ""
}

// pollFiles compares the files with the last seen state. b.mu is taken so a
// write by the app is either fully recorded or not seen at all.
func (m *Manager) pollFiles(b *bookState, w *watcher) {
	b.mu.Lock()
	now := scanFiles(b.dir)
	type change struct {
		rel string
		rev *string
	}
	var changes []change
	keys := make([]string, 0, len(now)+len(w.files))
	seen := map[string]bool{}
	for k := range now {
		keys = append(keys, k)
		seen[k] = true
	}
	for k := range w.files {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, rel := range keys {
		cur, exists := now[rel]
		old, had := w.files[rel]
		if exists == had && cur == old {
			continue
		}
		rec, recorded := b.writes[rel]
		if !exists {
			delete(w.files, rel)
			if recorded && rec.size == -1 {
				continue // removed by the app
			}
			changes = append(changes, change{rel, nil})
			continue
		}
		w.files[rel] = cur
		if recorded && rec.size == cur.size && rec.mtime == cur.mtime {
			continue // written by the app
		}
		data, err := os.ReadFile(filepath.Join(b.dir, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		rev := yamlio.Rev(data)
		if recorded && rec.rev == rev {
			continue // same bytes as the app wrote (only the time differs)
		}
		changes = append(changes, change{rel, &rev})
	}
	b.mu.Unlock()
	for _, c := range changes {
		m.hub.fileChanged(b, c.rel, sidOf(c.rel), c.rev, "outside", "")
	}
}

func (m *Manager) pollImages(b *bookState, w *watcher) {
	b.mu.Lock()
	set, names := scanImages(b.dir)
	var added, removed []string
	for k := range set {
		if !w.images[k] {
			added = append(added, "images/"+names[k])
		}
	}
	for k := range w.images {
		if !set[k] {
			removed = append(removed, "images/"+w.names[k])
		}
	}
	w.images, w.names = set, names
	b.mu.Unlock()
	sort.Strings(added)
	sort.Strings(removed)
	if len(added) > 0 || len(removed) > 0 {
		m.hub.mediaChanged(b, added, removed, "outside")
	}
}

// noteImage tells the watcher about a file the app put into images/. b.mu held.
func (b *bookState) noteImage(name string) {
	if b.watch == nil {
		return
	}
	k := strings.ToLower(name)
	b.watch.images[k] = true
	b.watch.names[k] = name
}
