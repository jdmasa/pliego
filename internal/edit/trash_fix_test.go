package edit

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Deleting a book with open event streams stops its watcher and ends the
// streams with book-deleted; a new book of the same folder name later is not
// watched by the old watcher (review R1).
func TestDeleteProjectEndsStreams(t *testing.T) {
	f := newFixture(t)
	m := f.m
	sess := f.session("imported")
	b, _ := m.book("imported")
	sub, _, err := m.Subscribe("imported", sess)
	if err != nil {
		t.Fatal(err)
	}
	ro, _, _ := m.Subscribe("imported", "")
	if _, err := m.DeleteProject("imported", sess); err != nil {
		t.Fatal(err)
	}
	for _, s := range []*Sub{sub, ro} {
		waitEvent(t, s, "book-deleted", nil)
		select {
		case _, open := <-s.C:
			if open {
				t.Error("stream still open after book-deleted")
			}
		case <-time.After(time.Second):
			t.Error("stream not closed")
		}
	}
	b.mu.Lock()
	w := b.watch
	b.mu.Unlock()
	if w != nil {
		t.Error("the watcher still runs after the delete")
	}
	m.Unsubscribe(sub)
	m.Unsubscribe(ro)
	// A new book in the same folder: the app's own writes are not "outside".
	copyTree(t, filepath.Join("..", "..", "testdata", "edit", "imported"), f.path("imported", ""), false)
	delete(f.sess, "imported")
	s2 := f.session("imported")
	sub2, _, err := m.Subscribe("imported", s2)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Unsubscribe(sub2)
	if _, _, _, err := f.put("imported", "s01", func(s map[string]any) { elementByID(t, s, "e176")["w"] = 170 }); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(300 * time.Millisecond)
	for {
		select {
		case ev := <-sub2.C:
			if ev.Name == "file-changed" && ev.Data["by"] == "outside" {
				t.Fatalf("own write reported as outside: %v", ev.Data)
			}
			continue
		case <-deadline:
		}
		break
	}
}

// When the move to the trash fails, the window that asked keeps its lock
// (review R2).
func TestDeleteProjectRenameFailKeepsLock(t *testing.T) {
	f := newFixture(t)
	m := f.m
	sess := f.session("imported")
	old := renameDir
	renameDir = func(string, string) error { return errors.New(`rename D:\secret\path: Access is denied.`) }
	defer func() { renameDir = old }()
	_, err := m.DeleteProject("imported", sess)
	asErr(t, err, 500, "io")
	if lf := readLock(f.path("imported", "")); lf == nil || lf.Session != sess {
		t.Fatalf("lock lost: %+v", lf)
	}
	if _, _, _, err := f.put("imported", "s01", func(map[string]any) {}); err != nil {
		t.Fatalf("the editor cannot save after a failed delete: %v", err)
	}
}

// No session can be granted between the holder check and the move (review R2).
func TestDeleteProjectNoGrantDuringMove(t *testing.T) {
	f := newFixture(t)
	m := f.m
	old := renameDir
	got := make(chan string, 1)
	renameDir = func(a, b string) error {
		go func() {
			res, err := m.Acquire("handwritten", testClient, "Edge", false)
			switch {
			case err != nil:
				got <- "error"
			default:
				got <- res.Mode
			}
		}()
		time.Sleep(100 * time.Millisecond)
		return old(a, b)
	}
	defer func() { renameDir = old }()
	if _, err := m.DeleteProject("handwritten", ""); err != nil {
		t.Fatal(err)
	}
	if mode := <-got; mode == "edit" {
		t.Error("a session was granted for a book being deleted")
	}
	if _, err := os.Stat(f.path("handwritten", "")); err == nil {
		t.Error("the folder came back")
	}
}

// A very long folder name still gets a trash name within 255 characters (L3).
func TestDeleteProjectLongName(t *testing.T) {
	f := newFixture(t)
	long := strings.Repeat("a", 240)
	if err := os.Rename(f.path("handwritten", ""), filepath.Join(f.root, long)); err != nil {
		t.Skip("long names not possible here:", err)
	}
	var names []string
	for i := 0; i < 2; i++ {
		res, err := f.m.DeleteProject(long, "")
		if err != nil {
			t.Fatal(err)
		}
		if n := len(filepath.Base(res.Trash)); n > 255 {
			t.Errorf("trash name of %d characters", n)
		}
		names = append(names, res.Trash)
		copyTree(t, filepath.Join("..", "..", "testdata", "edit", "imported"), filepath.Join(f.root, long), false)
	}
	if names[0] == names[1] {
		t.Error("trash name reused")
	}
}
