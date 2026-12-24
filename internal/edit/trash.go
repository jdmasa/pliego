package edit

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"pliego/internal/model"
)

// TrashDir is the folder inside the projects root that holds deleted books.
// Its name starts with a dot, so the project list never shows it.
const TrashDir = ".trash"

// TrashResult is the answer of DELETE /api/projects/{pid}.
type TrashResult struct {
	Project string `json:"project"`
	Title   string `json:"title"`
	Trash   string `json:"trash"`  // the folder the book was moved to
	Folder  string `json:"folder"` // the trash folder of the projects root
}

// renameDir moves a book folder (a variable so tests can make it fail).
var renameDir = os.Rename

// TrashPath is the trash folder of the projects root.
func (m *Manager) TrashPath() string { return filepath.Join(m.WS.Root, TrashDir) }

// DeleteProject moves a whole book to <root>/.trash/<name>-<timestamp>
// (nothing is erased, so a wrong click can be undone by moving the folder
// back). It refuses while another window edits the book; the session of the
// window that has the book open may delete it.
func (m *Manager) DeleteProject(pid, session string) (*TrashResult, error) {
	b, err := m.book(pid) // a direct child of the root with a book.yaml
	if err != nil {
		return nil, err
	}
	src := filepath.Join(m.WS.Root, pid)
	if folderKey(src) != folderKey(b.dir) || folderKey(filepath.Dir(b.dir)) != folderKey(m.WS.Root) {
		return nil, errf(http.StatusForbidden, "forbidden", "project %q is not a plain folder of the projects root", pid)
	}
	b.mu.Lock()
	title := pid
	if p, err := model.Load(b.dir); err == nil && p.Book != nil && p.Book.Title != "" {
		title = p.Book.Title
	}
	trash := m.TrashPath()
	if err := os.MkdirAll(trash, 0o755); err != nil {
		b.mu.Unlock()
		return nil, errf(http.StatusInternalServerError, "io", "cannot create the trash folder: %v", err)
	}
	ts := time.Now().Format("20060102-150405")
	base := trashBase(pid)
	name := base + "-" + ts
	for i := 2; i < 1000; i++ {
		if _, err := os.Lstat(filepath.Join(trash, name)); err != nil {
			break
		}
		name = base + "-" + ts + "-" + strconv.Itoa(i)
	}
	dst := filepath.Join(trash, name)
	if _, err := os.Lstat(dst); err == nil {
		b.mu.Unlock()
		return nil, errf(http.StatusInternalServerError, "io", "no free name in the trash folder")
	}

	// l.mu is held from the holder check to the end of the move, so no
	// session can be granted in between (grant refuses a deleted book).
	l := m.locks
	l.mu.Lock()
	lf, h := l.currentHolder(b)
	mine := false
	if lf != nil && session != "" {
		if s := l.session(session); s != nil && s.id == lf.Session && folderKey(s.b.dir) == folderKey(b.dir) {
			mine = true
		}
	}
	if h != nil && !mine {
		l.mu.Unlock()
		b.mu.Unlock()
		return nil, lockedErr(h)
	}
	// Move first: when it fails (on Windows a file of the book open in
	// another program), the editor keeps its session and its lock.
	if err := renameDir(src, dst); err != nil {
		l.mu.Unlock()
		b.mu.Unlock()
		return nil, errf(http.StatusInternalServerError, "io", "The book could not be moved to the trash (is a file of it open in another program?): %v", err)
	}
	b.deleted = true
	for id, s := range l.byID {
		if folderKey(s.b.dir) == folderKey(b.dir) {
			delete(l.byID, id)
			l.gone[id] = sessLost
			select {
			case <-s.released:
			default:
				close(s.released)
			}
			removeLock(dst, id) // the lock file went along with the book
		}
	}
	l.mu.Unlock()
	w := b.watch
	b.watch = nil
	if w != nil {
		close(w.stop)
	}
	m.mu.Lock()
	if m.books[folderKey(b.dir)] == b {
		delete(m.books, folderKey(b.dir))
	}
	m.mu.Unlock()
	b.mu.Unlock()
	// Every window of the book is told and its event stream ends (before the
	// watcher's last poll could report the files as gone).
	m.hub.closeBook(b, "book-deleted", map[string]any{"title": title})
	if w != nil {
		<-w.done
	}
	return &TrashResult{Project: pid, Title: title, Trash: dst, Folder: trash}, nil
}

// trashBase is the folder name cut so that name + "-<timestamp>-<n>" stays
// within the 255 characters of a file name (NTFS counts UTF-16 units; UTF-8
// bytes are never fewer), without a trailing dot or space.
func trashBase(pid string) string {
	const max = 200
	if len(pid) <= max {
		return pid
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(pid[cut]) {
		cut--
	}
	return strings.TrimRight(pid[:cut], ". ")
}
