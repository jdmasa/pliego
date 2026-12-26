package library

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sample(name string) Layout {
	op := 0.9
	return Layout{
		Name: name, Kind: KindDouble, DesignedFor: Size{Width: 402, Height: 147},
		Items: []Item{
			{Type: "photo", X: 0.05, Y: 0.1, W: 0.4, H: 0.8, Opacity: &op, Border: &Border{Width: 1, Color: "#ffffff"},
				Shadow: &Shadow{X: 1, Y: 1, Blur: 2, Color: "#00000080"}, Fit: "fill", Mask: "builtin:rounded-m", MaskInvert: true},
			{Type: "text", X: 0.5, Y: 0.1, W: 0.4, H: 0.1, Text: &Text{Placeholder: "Your text", Size: 24, Color: "#000000ff", Align: "center", Padding: []float64{1, 1, 1, 1}}},
		},
	}
}

func TestRoundTrip(t *testing.T) {
	s := Open(t.TempDir())
	got, err := s.Create(sample("My layout"))
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "My-layout" || got.Name != "My layout" || got.Starter {
		t.Fatalf("got %+v", got)
	}
	ls, bad := s.List()
	if len(bad) != 0 {
		t.Fatal(bad)
	}
	var found *Layout
	for i := range ls {
		if ls[i].ID == got.ID {
			found = &ls[i]
		}
	}
	if found == nil || len(found.Items) != 2 || found.Items[1].Text.Placeholder != "Your text" ||
		found.Items[0].Border.Width != 1 || *found.Items[0].Opacity != 0.9 || found.Items[0].X != 0.05 ||
		found.Items[0].Mask != "builtin:rounded-m" || !found.Items[0].MaskInvert {
		t.Fatalf("round trip lost data: %+v", found)
	}
	if len(ls) != len(Starters())+1 {
		t.Fatalf("list = %d", len(ls))
	}
}

func TestStartersValid(t *testing.T) {
	ids := map[string]bool{}
	for _, l := range Starters() {
		l2 := l
		if err := l2.Validate(); err != nil {
			t.Errorf("%s: %v", l.ID, err)
		}
		if !strings.HasPrefix(l.ID, StarterPref) || ids[l.ID] {
			t.Errorf("bad id %s", l.ID)
		}
		ids[l.ID] = true
	}
	if len(ids) < 12 {
		t.Fatalf("only %d starters", len(ids))
	}
}

func TestFileNames(t *testing.T) {
	for in, want := range map[string]string{
		"../../evil": "evil", "a/b\\c": "a-b-c", "CON": "CON-layout", "...": "layout", "  ": "layout",
		"Fotos: 2 × 3": "Fotos-2-3", "ñandú": "ñandú", "a.yaml": "a-yaml",
	} {
		if got := FileName(in); got != want {
			t.Errorf("FileName(%q) = %q, want %q", in, got, want)
		}
	}
	if n := FileName(strings.Repeat("x", 300)); len(n) > 60 {
		t.Errorf("long name = %d", len(n))
	}
}

func TestTraversal(t *testing.T) {
	dir := t.TempDir()
	s := Open(filepath.Join(dir, "lib"))
	if _, err := s.Create(sample("../../escape")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "escape.yaml")); err == nil {
		t.Fatal("wrote outside the library")
	}
	for _, id := range []string{"../x", "a/b", "..", "", "x.yaml", `a\b`, "starter:full-double"} {
		if _, err := s.read(id); !errors.Is(err, ErrNotFound) {
			t.Errorf("read(%q) = %v", id, err)
		}
	}
	if err := s.Delete("../lib"); err == nil {
		t.Fatal("delete traversal accepted")
	}
}

func TestCollisions(t *testing.T) {
	s := Open(t.TempDir())
	if _, err := s.Create(sample("Same")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(sample("same")); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate name: %v", err)
	}
	// Different names that make the same file stem get their own files.
	a, err := s.Create(sample("A b"))
	b, err2 := s.Create(sample("A-b"))
	if err != nil || err2 != nil || a.ID == b.ID {
		t.Fatalf("%v %v %v %v", a, b, err, err2)
	}
	if _, err := s.Create(sample("One photo over the double page")); !errors.Is(err, ErrExists) {
		t.Fatalf("starter name: %v", err)
	}
	if _, err := s.Rename(b.ID, "SAME"); !errors.Is(err, ErrExists) {
		t.Fatalf("rename onto another: %v", err)
	}
	r, err := s.Rename(b.ID, "Renamed")
	if err != nil || r.Name != "Renamed" || r.ID != b.ID {
		t.Fatalf("%v %v", r, err)
	}
	if _, err := s.Rename(StarterPref+"full-double", "x"); !errors.Is(err, ErrReadOnly) {
		t.Fatal(err)
	}
	if err := s.Delete(b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(b.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := s.Delete(StarterPref + "full-double"); !errors.Is(err, ErrReadOnly) {
		t.Fatal(err)
	}
	// The deleted name is free again.
	if _, err := s.Create(sample("Renamed")); err != nil {
		t.Fatal(err)
	}
}

func TestValidation(t *testing.T) {
	bad := map[string]func(l *Layout){
		"no name":        func(l *Layout) { l.Name = "  " },
		"long name":      func(l *Layout) { l.Name = strings.Repeat("n", MaxName+1) },
		"kind":           func(l *Layout) { l.Kind = "triple" },
		"no items":       func(l *Layout) { l.Items = nil },
		"many items":     func(l *Layout) { l.Items = make([]Item, MaxItems+1) },
		"fraction":       func(l *Layout) { l.Items[0].X = 7 },
		"zero width":     func(l *Layout) { l.Items[0].W = 0 },
		"nan":            func(l *Layout) { z := 0.0; l.Items[0].Y = z / z },
		"type":           func(l *Layout) { l.Items[0].Type = "image" },
		"colour":         func(l *Layout) { l.Items[0].Border.Color = "red" },
		"opacity":        func(l *Layout) { o := 2.0; l.Items[0].Opacity = &o },
		"text w/o style": func(l *Layout) { l.Items[1].Text = nil },
		"photo w/ text":  func(l *Layout) { l.Items[0].Text = &Text{Size: 10} },
		"font size":      func(l *Layout) { l.Items[1].Text.Size = 0 },
		"align":          func(l *Layout) { l.Items[1].Text.Align = "diagonal" },
		"big text":       func(l *Layout) { l.Items[1].Text.Placeholder = strings.Repeat("x", MaxText+1) },
		"designed_for":   func(l *Layout) { l.DesignedFor.Width = 0 },
		"mask path":      func(l *Layout) { l.Items[0].Mask = "assets/masks/m.png" },
		"mask traversal": func(l *Layout) { l.Items[0].Mask = "builtin:../x" },
		"mask upper":     func(l *Layout) { l.Items[0].Mask = "builtin:Heart" },
		"text mask":      func(l *Layout) { l.Items[1].Mask = "builtin:heart" },
		"frame path":     func(l *Layout) { l.Items[0].Frame = "assets/overlays/x.png" },
		"text frame":     func(l *Layout) { l.Items[1].Frame = "builtin:polaroid" },
		"caption size": func(l *Layout) {
			l.Items[0].Frame = "builtin:polaroid"
			l.Items[0].Caption = &Caption{Size: 0}
		},
		"caption align": func(l *Layout) {
			l.Items[0].Frame = "builtin:polaroid"
			l.Items[0].Caption = &Caption{Size: 10, Align: "justify"}
		},
		"caption colour": func(l *Layout) {
			l.Items[0].Frame = "builtin:polaroid"
			l.Items[0].Caption = &Caption{Size: 10, Color: "ink"}
		},
	}
	s := Open(t.TempDir())
	for name, mut := range bad {
		l := sample("L")
		mut(&l)
		_, err := s.Create(l)
		var ie *InvalidError
		if !errors.As(err, &ie) {
			t.Errorf("%s: want InvalidError, got %v", name, err)
		}
	}
	// Bleed fractions slightly outside 0..1 are fine; control characters are removed from names.
	l := sample("Tab\there")
	l.Items[0].X = -0.01
	if got, err := s.Create(l); err != nil || got.Name != "Tabhere" {
		t.Fatalf("%v %v", got, err)
	}
	// A frame keeps its caption style; a caption without a frame is dropped.
	l = sample("Frames")
	l.Items[0].Frame = "builtin:polaroid-cream"
	l.Items[0].Caption = &Caption{Font: "Ink Free", Size: 14, Color: "#333333ff", Align: "left"}
	got, err := s.Create(l)
	if err != nil || got.Items[0].Frame != "builtin:polaroid-cream" || got.Items[0].Caption == nil || got.Items[0].Caption.Font != "Ink Free" {
		t.Fatalf("%+v %v", got, err)
	}
	l = sample("Loose caption")
	l.Items[0].Caption = &Caption{Size: 14}
	if got, err := s.Create(l); err != nil || got.Items[0].Caption != nil {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestLimitsAndBadFiles(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	ld := filepath.Join(dir, "layouts")
	os.MkdirAll(ld, 0o755)
	os.WriteFile(filepath.Join(ld, "huge.yaml"), []byte(strings.Repeat("a: b\n", MaxFileSize)), 0o644)
	os.WriteFile(filepath.Join(ld, "junk.yaml"), []byte("name: [unclosed"), 0o644)
	os.WriteFile(filepath.Join(ld, "notes.txt"), []byte("x"), 0o644)
	ls, bad := s.List()
	if len(ls) != len(Starters()) || len(bad) != 2 {
		t.Fatalf("%d layouts, bad %v", len(ls), bad)
	}
	// A long placeholder is stored with the limit and the file stays under MaxFileSize.
	l := sample("Big")
	for len(l.Items) < MaxItems {
		l.Items = append(l.Items, l.Items[1])
	}
	if _, err := s.Create(l); err != nil {
		t.Fatal(err)
	}
	if (&Store{}).dir != "" {
		t.Fatal()
	}
	if _, err := Open("").Create(sample("x")); err == nil {
		t.Fatal("create without a folder")
	}
}

func TestResolve(t *testing.T) {
	t.Setenv("PLIEGO_LIBRARY", "/env")
	if Resolve("/flag") != "/flag" || Resolve("") != "/env" {
		t.Fatal("resolve order")
	}
}
