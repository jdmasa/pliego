package project

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pliego/internal/model"
)

const projects = "../../testdata/projects"

func TestValidPID(t *testing.T) {
	for _, ok := range []string{"sample-20x15", "Mi libro 2024", "a", "x.pliego"} {
		if !ValidPID(ok) {
			t.Errorf("ValidPID(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", ".", "..", ".hidden", "a/b", `a\b`, "C:", "a..b", "con", "a\x00", strings.Repeat("x", 256)} {
		if ValidPID(bad) {
			t.Errorf("ValidPID(%q) = true", bad)
		}
	}
}

func TestWithin(t *testing.T) {
	base := filepath.Join(t.TempDir(), "root")
	cases := []struct {
		path string
		want bool
	}{
		{base, true},
		{filepath.Join(base, "a", "b"), true},
		{base + "x", false}, // sibling with the same prefix
		{filepath.Dir(base), false},
	}
	for _, c := range cases {
		if got := Within(base, c.path); got != c.want {
			t.Errorf("Within(%q, %q) = %v, want %v", base, c.path, got, c.want)
		}
	}
}

func TestResolve(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "images"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "images", "a.jpg"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	abs, st, err := ResolveFile(dir, "images/a.jpg")
	if err != nil || st.Size() != 1 || !strings.HasSuffix(filepath.ToSlash(abs), "images/a.jpg") {
		t.Errorf("ResolveFile = %q %v %v", abs, st, err)
	}
	if _, _, err := ResolveFile(dir, "images"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a folder is not a file: %v", err)
	}
	if _, err := Resolve(dir, "images/missing.jpg"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing file: %v", err)
	}
	for _, bad := range []string{"../x", "images/../../x", `images\..\..\x`, "/etc/passwd", "C:/Windows/win.ini", "C:%5cx"} {
		if _, err := Resolve(dir, bad); !errors.Is(err, ErrForbidden) {
			t.Errorf("Resolve(%q) = %v, want ErrForbidden", bad, err)
		}
	}
}

func TestResolveSymlinkEscape(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("s"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := linkDir(outside, filepath.Join(dir, "images")); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	// ErrForbidden for a symlink; a Windows junction is not followed at all (ErrNotFound). Never served.
	if _, err := Resolve(dir, "images/secret.txt"); !errors.Is(err, ErrForbidden) && !errors.Is(err, ErrNotFound) {
		t.Errorf("link escape: %v, want ErrForbidden (or ErrNotFound for a junction)", err)
	}
}

func TestAnalyzeSample(t *testing.T) {
	a, err := Analyze(filepath.Join(projects, "sample-20x15"), "sample-20x15", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Infos) != 5 || a.Infos[0].ID != "cover" || a.Infos[0].Error != nil || a.Infos[0].Rev == nil {
		t.Fatalf("infos = %+v", a.Infos)
	}
	if in, ok := a.Info("s01"); !ok || in.Label != "Pages 1-2" {
		t.Errorf("Info(s01) = %+v %v", in, ok)
	}
	errs, warns := model.CountProblems(a.Problems)
	if errs != 0 || warns == 0 {
		t.Errorf("errors %d warnings %d: %s", errs, warns, MarshalProblems(a.Problems))
	}
	has := func(code, substr string) *model.Problem {
		for i := range a.Problems {
			if a.Problems[i].Code == code && strings.Contains(a.Problems[i].Message, substr) {
				return &a.Problems[i]
			}
		}
		return nil
	}
	if p := has(model.CodeUnusedImage, "unused-extra.jpg"); p == nil || p.Level != model.LevelInfo {
		t.Errorf("unused image: %+v", p)
	}
	if p := has(model.CodeLowResolution, "below 150 dpi"); p == nil || p.Spread != "s02" || p.Level != model.LevelWarning {
		t.Errorf("low resolution warning: %+v", p)
	}
	if p := has(model.CodeUnknownKey, "colour"); p == nil {
		t.Error("unknown key colour not reported")
	}
	// Media: every image under images/ and assets/, sorted, with its use count.
	byPath := map[string]MediaEntry{}
	for i, m := range a.Media {
		byPath[m.Path] = m
		if i > 0 && a.Media[i-1].Path >= m.Path {
			t.Errorf("media not sorted: %s before %s", a.Media[i-1].Path, m.Path)
		}
	}
	if m, ok := byPath["images/portrait-forest.jpg"]; !ok || m.Orientation != 6 || m.Used == 0 {
		t.Errorf("portrait-forest: %+v", m)
	}
	if m := byPath["images/unused-extra.jpg"]; m.Used != 0 {
		t.Errorf("unused-extra used = %d", m.Used)
	}
	if m, ok := byPath["images/mountain.tif"]; !ok || m.Format != "tiff" || m.BrowserNative {
		t.Errorf("mountain.tif: %+v", m)
	}
	if len(a.SpreadProblems("s01")) == 0 || len(a.SpreadProblems("nope")) != 0 {
		t.Error("SpreadProblems")
	}
	if a.Fonts == nil || len(a.Fonts.Families) == 0 {
		t.Errorf("fonts: %+v", a.Fonts)
	}
}

func TestAnalyzeBroken(t *testing.T) {
	a, err := Analyze(filepath.Join(projects, "broken-yaml"), "broken-yaml", nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Project.Book != nil || len(a.Problems) != 1 || a.Problems[0].Code != model.CodeYAML {
		t.Errorf("problems = %s", MarshalProblems(a.Problems))
	}
	if _, err := Analyze(t.TempDir(), "x", nil); !errors.Is(err, model.ErrNotProject) {
		t.Errorf("empty folder: %v", err)
	}
}

func TestEffectiveDPI(t *testing.T) {
	// A 1000 px wide picture filling a 25.4 mm square box: 1000 dpi; zoom 2 halves it.
	e := &model.Element{W: 25.4, H: 25.4, Zoom: 1, Fit: "fill"}
	if d := EffectiveDPI(e, 1000, 2000); d != 1000 {
		t.Errorf("fill = %v", d)
	}
	e.Zoom = 2
	if d := EffectiveDPI(e, 1000, 2000); d != 500 {
		t.Errorf("zoom 2 = %v", d)
	}
	e.Zoom, e.Fit = 1, "contain"
	if d := EffectiveDPI(e, 1000, 2000); d != 2000 {
		t.Errorf("contain = %v", d)
	}
	e.Fit, e.Turn = "fill", 90 // turned: 2000 × 1000
	if d := EffectiveDPI(e, 1000, 2000); d != 1000 {
		t.Errorf("turn 90 = %v", d)
	}
	if d := EffectiveDPI(&model.Element{}, 10, 10); d != 0 {
		t.Errorf("empty box = %v", d)
	}
}

func TestWorkspace(t *testing.T) {
	ws, err := NewWorkspace(projects, nil)
	if err != nil {
		t.Fatal(err)
	}
	list := ws.List()
	if len(list) != 2 {
		t.Fatalf("list = %+v", list)
	}
	// Sorted by title (the broken one sorts by id).
	if list[0].ID != "broken-yaml" || list[0].Error == nil || list[0].Error.Line != 4 || list[0].Title != nil {
		t.Errorf("broken entry = %+v (error %+v)", list[0], list[0].Error)
	}
	s := list[1]
	if s.ID != "sample-20x15" || s.Title == nil || *s.Title != "Sample 20x15" || *s.PageCount != 4 || *s.SpreadCount != 5 ||
		!*s.Cover || s.Problems == nil || s.Problems.Errors != 0 || s.Modified == nil {
		t.Errorf("sample entry = %+v", s)
	}
	a1, err := ws.Open("sample-20x15")
	if err != nil {
		t.Fatal(err)
	}
	a2, _ := ws.Open("sample-20x15")
	if a1 != a2 {
		t.Error("an unchanged project must come from the cache")
	}
	for pid, want := range map[string]error{"../x": ErrBadID, "nope": ErrNotFound, ".git": ErrBadID, "a/b": ErrBadID} {
		if _, err := ws.Open(pid); !errors.Is(err, want) {
			t.Errorf("Open(%q) = %v, want %v", pid, err, want)
		}
	}
	if _, err := NewWorkspace(filepath.Join(projects, "sample-20x15", "book.yaml"), nil); err == nil {
		t.Error("a file is not a projects root")
	}
}

func TestWorkspaceCacheInvalidation(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "p")
	if err := os.MkdirAll(filepath.Join(dir, "spreads"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("book.yaml", "pliego: \"1.0\"\ntitle: One\npage: {width: 200, height: 150}\nendpapers: {front: false, back: false}\nspreads: []\n")
	ws, err := NewWorkspace(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	a, err := ws.Open("p")
	if err != nil || a.Project.Book.Title != "One" {
		t.Fatalf("open: %v", err)
	}
	write("book.yaml", "pliego: \"1.0\"\ntitle: Two!\npage: {width: 200, height: 150}\nendpapers: {front: false, back: false}\nspreads: []\n")
	a, err = ws.Open("p")
	if err != nil || a.Project.Book.Title != "Two!" {
		t.Errorf("edited book.yaml not picked up: %v %q", err, a.Project.Book.Title)
	}
}
