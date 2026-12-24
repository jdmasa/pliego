package newbook

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"pliego/internal/edit"
	"pliego/internal/export"
	"pliego/internal/model"
	"pliego/internal/project"
)

func mustFormats(t *testing.T) []Format {
	t.Helper()
	fs, err := Formats()
	if err != nil {
		t.Fatal(err)
	}
	return fs
}

func TestFormatsList(t *testing.T) {
	fs := mustFormats(t)
	ids := map[string]Format{}
	for _, f := range fs {
		if _, dup := ids[f.ID]; dup {
			t.Errorf("duplicate format id %s", f.ID)
		}
		ids[f.ID] = f
		if f.Name == "" || f.Group == "" || f.Note == "" {
			t.Errorf("%s: name/group/note missing: %+v", f.ID, f)
		}
		if !f.Pages.Allowed(f.Pages.Default) {
			t.Errorf("%s: default %d pages not allowed by %+v", f.ID, f.Pages.Default, f.Pages)
		}
		if !f.Custom && f.Pages.Default != f.Pages.Min {
			t.Errorf("%s: default %d is not the minimum %d", f.ID, f.Pages.Default, f.Pages.Min)
		}
	}
	for _, id := range []string{"fotoprix-fotolibro-20x15", "fotoprix-probook-21x21", "fotolibro-plus-20x15", "fotolibro-probook-19x19", CustomID} {
		if _, ok := ids[id]; !ok {
			t.Errorf("format %s missing", id)
		}
	}
	if fs[len(fs)-1].ID != CustomID {
		t.Errorf("custom size is not last")
	}
	fp := ids["fotoprix-fotolibro-20x15"]
	if *fp.Page != (Page{197, 144, 3}) || fp.Cover.Width != 207.5 || fp.Cover.Height != 153 || fp.Endpaper ||
		fp.Pages != (Pages{26, 170, 2, 26}) || fp.Cover.Base != 9.1 {
		t.Errorf("fotoprix 20x15 %+v page %+v cover %+v", fp, fp.Page, fp.Cover)
	}
	pb := ids["fotoprix-probook-21x21"]
	if *pb.Page != (Page{207, 196, 3}) || pb.Cover.Width != 218.5 || pb.Cover.Height != 208.5 || pb.Pages.Default != 40 {
		t.Errorf("probook %+v page %+v cover %+v", pb, pb.Page, pb.Cover)
	}
	// Providers with a bleed on the canvas (Hofmann 4.5 mm): the trim is the
	// nominal size.
	if h, ok := ids["hofmann-cuadrado-21x21"]; ok && (*h.Page != (Page{210, 210, 4.5}) || h.Cover.Width != 210 || h.Cover.Height != 210 || h.Cover.Bleed != 4.5) {
		t.Errorf("hofmann 21x21 page %+v cover %+v", h.Page, h.Cover)
	}
	if h, ok := ids["hofmann-apaisado-20x15"]; ok && (*h.Page != (Page{200, 150, 4.5}) || h.Cover.Width != 200 || h.Cover.Height != 150 || h.Pages.Default != 24) {
		t.Errorf("hofmann 20x15 page %+v cover %+v", h.Page, h.Cover)
	}
	if MaxPages != 2*edit.MaxSpreads {
		t.Errorf("MaxPages %d, editor allows %d", MaxPages, 2*edit.MaxSpreads)
	}
}

func TestPagesAllowed(t *testing.T) {
	p := Pages{Min: 20, Max: 60, Step: 10}
	for n, want := range map[int]bool{20: true, 30: true, 60: true, 22: false, 25: false, 10: false, 70: false, 0: false, -2: false} {
		if p.Allowed(n) != want {
			t.Errorf("Allowed(%d) = %v", n, !want)
		}
	}
	if !(Pages{Min: 2, Max: 500, Step: 2}).Allowed(500) || (Pages{Min: 2, Max: 500, Step: 2}).Allowed(501) {
		t.Error("custom range")
	}
}

func TestResolveValidation(t *testing.T) {
	cases := []struct {
		req   Request
		field string
	}{
		{Request{Title: "", Format: "fotoprix-fotolibro-20x15", Pages: 26}, "title"},
		{Request{Title: "   ", Format: "fotoprix-fotolibro-20x15", Pages: 26}, "title"},
		{Request{Title: "a\nb", Format: "fotoprix-fotolibro-20x15", Pages: 26}, "title"},
		{Request{Title: strings.Repeat("x", MaxTitle+1), Format: "fotoprix-fotolibro-20x15", Pages: 26}, "title"},
		{Request{Title: "x", Format: "nope", Pages: 26}, "format"},
		{Request{Title: "x", Format: "", Pages: 26}, "format"},
		{Request{Title: "x", Format: "fotoprix-fotolibro-20x15", Pages: 24}, "pages"},
		{Request{Title: "x", Format: "fotoprix-fotolibro-20x15", Pages: 27}, "pages"},
		{Request{Title: "x", Format: "fotoprix-fotolibro-20x15", Pages: 172}, "pages"},
		{Request{Title: "x", Format: "fotolibro-plus-20x15", Pages: 30}, "pages"},
		{Request{Title: "x", Format: CustomID, Pages: 20, Width: 10, Height: 200}, "width"},
		{Request{Title: "x", Format: CustomID, Pages: 20, Width: 200, Height: 601}, "height"},
		{Request{Title: "x", Format: CustomID, Pages: 20, Width: math.NaN(), Height: 200}, "width"},
		{Request{Title: "x", Format: CustomID, Pages: 502, Width: 200, Height: 200}, "pages"},
	}
	for i, c := range cases {
		_, _, _, err := Resolve(c.req)
		var ie *InvalidError
		if !errors.As(err, &ie) || ie.Field != c.field {
			t.Errorf("case %d: %v, want field %s", i, err, c.field)
		}
	}
	title, f, n, err := Resolve(Request{Title: "  Viaje a Roma ", Format: CustomID, Pages: 24, Width: 210, Height: 297})
	if err != nil || title != "Viaje a Roma" || n != 24 || f.Page.Width != 210 || f.Cover.Width != 216 || f.Endpaper {
		t.Errorf("custom: %q %+v %d %v", title, f, n, err)
	}
}

func create(t *testing.T, root string, req Request) *Result {
	t.Helper()
	res, err := Create(root, req)
	if err != nil {
		t.Fatalf("Create(%+v): %v", req, err)
	}
	return res
}

// Every format creates a book with no problems at all, the right spreads,
// and opens in the workspace.
func TestCreateEveryFormat(t *testing.T) {
	root := t.TempDir()
	for _, f := range mustFormats(t) {
		req := Request{Title: "Book " + f.ID, Format: f.ID, Pages: f.Pages.Default, Width: 200, Height: 200}
		res := create(t, root, req)
		dir := filepath.Join(root, res.Project)
		p, err := model.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		if ps := p.AllProblems(); len(ps) != 0 {
			t.Errorf("%s: problems %+v", f.ID, ps)
		}
		inner := req.Pages
		if f.Endpaper && f.EndpaperPages {
			inner -= 2 // Hofmann counts the two single pages: 24 = 1 + 11 doubles + 1
		}
		if p.Layout.PageCount != inner {
			t.Errorf("%s: %d pages, want %d", f.ID, p.Layout.PageCount, inner)
		}
		want := inner / 2
		if f.Cover != nil || f.Custom {
			want++
		}
		if f.Endpaper {
			want += 2
		}
		if len(p.Book.Spreads) != want {
			t.Errorf("%s: %d spreads, want %d", f.ID, len(p.Book.Spreads), want)
		}
		if p.Book.Defaults.Background != "#ffffffff" || p.Book.Title != req.Title {
			t.Errorf("%s: book %+v", f.ID, p.Book)
		}
		if _, err := os.Stat(filepath.Join(dir, ".gitignore")); err != nil {
			t.Error(err)
		}
	}
	ws, err := project.NewWorkspace(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(ws.List()); n != len(mustFormats(t)) {
		t.Errorf("workspace lists %d projects", n)
	}
}

// Provider formats map 1:1 onto their export preset: Export suggests the
// preset, the inner pages are scaled by exactly 1, and the cover panels fit
// the white area without gaps.
func TestProviderFormatsExportOneToOne(t *testing.T) {
	tab, err := export.Presets()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for _, f := range mustFormats(t) {
		if f.Preset == "" {
			continue
		}
		if s := tab.Suggest(f.Product); s == nil || s.ID != f.Preset {
			if len(tab.Find(f.Preset).SuggestFor) == 0 {
				// The preset has no suggest_for: Export cannot suggest it by
				// name (the user picks it in the export dialog).
				t.Logf("%s: preset has no suggest_for; Export suggests %s", f.ID, s.ID)
			} else {
				t.Errorf("%s: product %q suggests %v", f.ID, f.Product, s.ID)
			}
		}
		for _, pages := range []int{f.Pages.Min, f.Pages.Max} {
			res := create(t, root, Request{Title: f.ID, Format: f.ID, Pages: pages})
			a, err := project.Analyze(filepath.Join(root, res.Project), res.Project, nil)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := export.BuildPlan(a, res.Project, tab, export.SettingsInput{Preset: f.Preset})
			if err != nil {
				t.Fatalf("%s: %v", f.ID, err)
			}
			if plan.Target.Mode != "scale" || plan.Target.KInner == nil || math.Abs(*plan.Target.KInner-1) > 1e-9 {
				t.Errorf("%s %d pages: target %+v k %v", f.ID, pages, plan.Target, plan.Target.KInner)
			}
			if f.Cover != nil && (plan.Target.KCover == nil || math.Abs(*plan.Target.KCover-1) > 1e-9) {
				t.Errorf("%s: cover k %v", f.ID, plan.Target.KCover)
			}
			for _, it := range plan.Preflight {
				if it.Level == "error" || it.Code == "page_count_low" || it.Code == "page_count_high" {
					t.Errorf("%s %d pages: preflight %s %s", f.ID, pages, it.Code, it.Message)
				}
			}
		}
	}
}

func TestCreateFolderNames(t *testing.T) {
	root := t.TempDir()
	req := func(title string) Request {
		return Request{Title: title, Format: "fotolibro-probook-19x19", Pages: 20}
	}
	cases := map[string]string{
		"Viaje a Roma":        "Viaje a Roma",
		"../../evil":          "____evil",
		`a\b/c:d*e?f"g<h>i|j`: "a_b_c_d_e_f_g_h_i_j",
		"..":                  "book",
		".hidden":             "hidden",
		"CON":                 "_CON",
		"trailing dots...":    "trailing dots",
		"L'àvia fa 90 anys 🎂": "L'àvia fa 90 anys 🎂",
	}
	for title, want := range cases {
		res := create(t, root, req(title))
		if res.Project != want {
			t.Errorf("%q → folder %q, want %q", title, res.Project, want)
		}
		if !project.ValidPID(res.Project) {
			t.Errorf("%q → invalid pid %q", title, res.Project)
		}
		real, _ := filepath.EvalSymlinks(filepath.Join(root, res.Project))
		rootReal, _ := filepath.EvalSymlinks(root)
		if filepath.Dir(real) != rootReal {
			t.Errorf("%q escaped the root: %s", title, real)
		}
	}
	// Nothing was written outside the root.
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "evil")); err == nil {
		t.Error("a folder was created outside the root")
	}
}

func TestCreateNeverOverwrites(t *testing.T) {
	root := t.TempDir()
	// An unrelated folder (not a project) and a file with the title's name.
	os.Mkdir(filepath.Join(root, "Summer"), 0o755)
	os.WriteFile(filepath.Join(root, "Summer", "keep.txt"), []byte("mine"), 0o644)
	os.WriteFile(filepath.Join(root, "Summer-2"), []byte("a file"), 0o644)
	r := Request{Title: "Summer", Format: "fotoprix-probook-21x21", Pages: 40}
	a := create(t, root, r)
	b := create(t, root, r)
	r.Title = "SUMMER"
	c := create(t, root, r)
	if a.Project != "Summer-3" || b.Project != "Summer-4" {
		t.Errorf("folders %s %s", a.Project, b.Project)
	}
	if runtime.GOOS == "windows" && c.Project != "SUMMER-5" {
		t.Errorf("case-insensitive collision: %s", c.Project)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "Summer", "keep.txt")); string(data) != "mine" {
		t.Error("existing folder was touched")
	}
	if _, err := os.Stat(filepath.Join(root, "Summer", "book.yaml")); err == nil {
		t.Error("book.yaml written into an existing folder")
	}
	if a.Title != "Summer" {
		t.Errorf("title changed to %q", a.Title)
	}
}

func TestCreateConcurrent(t *testing.T) {
	root := t.TempDir()
	var wg sync.WaitGroup
	got := make([]string, 8)
	errs := make([]error, 8)
	for i := range got {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			res, err := Create(root, Request{Title: "Same", Format: "fotolibro-plus-20x15", Pages: 20})
			errs[i] = err
			if res != nil {
				got[i] = res.Project
			}
		}(i)
	}
	wg.Wait()
	seen := map[string]bool{}
	for i, p := range got {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if seen[strings.ToLower(p)] {
			t.Errorf("two books in %s", p)
		}
		seen[strings.ToLower(p)] = true
	}
}

func TestBookYAMLText(t *testing.T) {
	root := t.TempDir()
	res := create(t, root, Request{Title: "2025", Format: "fotoprix-fotolibro-20x15", Pages: 26})
	data, err := os.ReadFile(filepath.Join(root, res.Project, "book.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	for _, want := range []string{`pliego: "1.0"`, `title: "2025"`, "name: Fotolibro 20x15, Tapa dura laminada mate",
		"page_count: {min: 26, max: 170, step: 2}", "width: 197", "height: 144", "width: 207.5", "spine: {base: 9.1, per_page: 0.0347}",
		"endpapers: {front: false, back: false}", "  - s01 # pages 1-2", "  - s13 # pages 25-26", `background: "#ffffff"`} {
		if !strings.Contains(s, want) {
			t.Errorf("book.yaml lacks %q:\n%s", want, s)
		}
	}
	s01, _ := os.ReadFile(filepath.Join(root, res.Project, "spreads", "s01.yaml"))
	if !strings.Contains(string(s01), "# Pages 1-2. Left page x 0..197, right page x 197..394, fold at 197.\ntype: pages\n") {
		t.Errorf("s01.yaml:\n%s", s01)
	}
}

// The endpapers checkbox: off on a Hofmann book gives 24 plain pages; on for a
// custom size adds the two single pages in front of and behind the double pages.
func TestCreateEndpapersChoice(t *testing.T) {
	root := t.TempDir()
	off, on := false, true
	res := create(t, root, Request{Title: "Hofmann plain", Format: "hofmann-cuadrado-21x21", Pages: 24, Endpapers: &off})
	p, err := model.Load(filepath.Join(root, res.Project))
	if err != nil || p.Layout.PageCount != 24 || p.Book.Endpapers.Front || p.Book.Endpapers.Back || len(p.Book.Spreads) != 13 {
		t.Fatalf("off: %v %+v %v", err, p.Layout, p.Book.Spreads)
	}
	res = create(t, root, Request{Title: "Custom with", Format: CustomID, Pages: 20, Width: 200, Height: 200, Endpapers: &on})
	p, err = model.Load(filepath.Join(root, res.Project))
	if err != nil || p.Layout.PageCount != 20 || !p.Book.Endpapers.Front || len(p.Book.Spreads) != 13 ||
		p.Book.Spreads[1] != "endpaper-front" || p.Book.Spreads[12] != "endpaper-back" {
		t.Fatalf("on: %v %+v %v", err, p.Layout, p.Book.Spreads)
	}
	if ps := p.AllProblems(); len(ps) != 0 {
		t.Errorf("problems %+v", ps)
	}
	res = create(t, root, Request{Title: "Hofmann with", Format: "hofmann-cuadrado-21x21", Pages: 24})
	p, _ = model.Load(filepath.Join(root, res.Project))
	if p.Layout.PageCount != 22 || len(p.Book.Spreads) != 14 || len(p.AllProblems()) != 0 {
		t.Errorf("default: %+v %v %+v", p.Layout, p.Book.Spreads, p.AllProblems())
	}
}
