package edit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeleteProject(t *testing.T) {
	f := newFixture(t)
	m := f.m
	// Missing, not a project, traversal, the trash itself, the root.
	for _, pid := range []string{"nope", "", ".", "..", "../imported", ".trash", "a/b", "a\\b", "imported/spreads", "C:", "x..y"} {
		if _, err := m.DeleteProject(pid, ""); err == nil {
			t.Errorf("%q: want an error", pid)
		}
	}
	os.Mkdir(filepath.Join(f.root, "plain-folder"), 0o755)
	_, err := m.DeleteProject("plain-folder", "")
	asErr(t, err, 404, "not_found")
	if _, err := os.Stat(filepath.Join(f.root, "plain-folder")); err != nil {
		t.Error("a folder without book.yaml must stay")
	}

	// Locked by a live session: refused without it, allowed with it.
	sess := f.session("imported")
	_, err = m.DeleteProject("imported", "")
	asErr(t, err, 423, "locked")
	_, err = m.DeleteProject("imported", "0123456789abcdef")
	asErr(t, err, 423, "locked")
	if _, err := os.Stat(f.path("imported", "book.yaml")); err != nil {
		t.Fatal("locked book must stay")
	}
	res, err := m.DeleteProject("imported", sess)
	if err != nil {
		t.Fatal(err)
	}
	// Compare resolved paths: on CI the temp folder may be given in its 8.3 short form (RUNNER~1).
	sameDir := func(a, b string) bool {
		ra, ea := filepath.EvalSymlinks(a)
		rb, eb := filepath.EvalSymlinks(b)
		return ea == nil && eb == nil && strings.EqualFold(ra, rb)
	}
	if res.Title != "Edit test" || res.Project != "imported" || !sameDir(filepath.Dir(res.Trash), filepath.Join(f.root, ".trash")) ||
		!strings.HasPrefix(filepath.Base(res.Trash), "imported-") {
		t.Errorf("result %+v", res)
	}
	if _, err := os.Stat(f.path("imported", "book.yaml")); err == nil {
		t.Error("the book is still there")
	}
	if _, err := os.Stat(filepath.Join(res.Trash, "book.yaml")); err != nil {
		t.Errorf("not in the trash: %v", err)
	}
	if _, err := os.Stat(filepath.Join(res.Trash, ".cache", "lock")); err == nil {
		t.Error("the lock file went into the trash")
	}
	for _, e := range m.WS.List() {
		if e.ID == "imported" || strings.HasPrefix(e.ID, ".") {
			t.Errorf("list shows %q", e.ID)
		}
	}
	_, err = m.DeleteProject("imported", "")
	asErr(t, err, 404, "not_found")

	// Same name deleted again in the same second: the trash keeps both.
	copyTree(t, filepath.Join("..", "..", "testdata", "edit", "imported"), f.path("imported", ""), false)
	res2, err := m.DeleteProject("imported", "")
	if err != nil {
		t.Fatal(err)
	}
	if res2.Trash == res.Trash {
		t.Fatal("trash name reused")
	}
	for _, d := range []string{res.Trash, res2.Trash} {
		if _, err := os.Stat(filepath.Join(d, "book.yaml")); err != nil {
			t.Errorf("%s: %v", d, err)
		}
	}
	// A free book (no session at all) is deleted too.
	if _, err := m.DeleteProject("handwritten", ""); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteProjectSymlink(t *testing.T) {
	f := newFixture(t)
	if err := os.Symlink(f.path("imported", ""), filepath.Join(f.root, "link")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	if _, err := f.m.DeleteProject("link", ""); err == nil {
		t.Error("a link to another folder must not be moved")
	}
	if _, err := os.Stat(f.path("imported", "book.yaml")); err != nil {
		t.Error("target was touched")
	}
}
