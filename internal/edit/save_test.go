package edit

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"pliego/internal/model"
	"pliego/internal/yamlio"
)

// testRoot copies testdata/edit (both books) to a temporary root.
func testRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, b := range []string{"imported", "handwritten"} {
		copyTree(t, filepath.Join("..", "..", "testdata", "edit", b), filepath.Join(root, b), false)
	}
	return root
}

type fixture struct {
	t    *testing.T
	root string
	m    *Manager
	sess map[string]string
}

func newFixture(t *testing.T) *fixture {
	root := testRoot(t)
	m := newTestManager(t, root)
	m.Grace = time.Hour
	return &fixture{t: t, root: root, m: m, sess: map[string]string{}}
}

func (f *fixture) session(pid string) string {
	if s := f.sess[pid]; s != "" {
		return s
	}
	f.sess[pid] = acquire(f.t, f.m, pid)
	return f.sess[pid]
}

func (f *fixture) path(pid, rel string) string {
	return filepath.Join(f.root, pid, filepath.FromSlash(rel))
}

// put GETs a spread, lets mutate change it and PUTs it.
func (f *fixture) put(pid, sid string, mutate func(s map[string]any)) (*SpreadResult, []byte, []byte, error) {
	f.t.Helper()
	rev, s := getSpread(f.t, f.m, pid, sid)
	mutate(s)
	before := readFile(f.t, f.path(pid, "spreads/"+sid+".yaml"))
	res, err := f.m.SaveSpread(pid, sid, rev, f.session(pid), body("spread", s))
	after := readFile(f.t, f.path(pid, "spreads/"+sid+".yaml"))
	return res, before, after, err
}

func trimmed(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			out = append(out, strings.TrimSpace(l))
		}
	}
	sort.Strings(out)
	return out
}

// expectDiff checks the removed and added lines (trimmed, any order).
func expectDiff(t *testing.T, before, after []byte, removed, added []string) {
	t.Helper()
	r, a := lineDiff(before, after)
	gr, ga := trimmed(r), trimmed(a)
	wr, wa := trimmed(removed), trimmed(added)
	if strings.Join(gr, "\n") != strings.Join(wr, "\n") || strings.Join(ga, "\n") != strings.Join(wa, "\n") {
		t.Errorf("diff:\nremoved %q\n  want %q\nadded %q\n  want %q\n--- after:\n%s", gr, wr, ga, wa, after)
	}
}

func asErr(t *testing.T, err error, status int, code string) *Error {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Status != status || e.Code != code {
		t.Fatalf("want %d %s, got %v", status, code, err)
	}
	return e
}

func TestTestdataStable(t *testing.T) {
	err := filepath.WalkDir(filepath.Join("..", "..", "testdata", "edit", "imported"), func(p string, de os.DirEntry, err error) error {
		if err != nil || de.IsDir() || !strings.HasSuffix(p, ".yaml") {
			return err
		}
		data := readFile(t, p)
		root, err := yamlio.Parse(data)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		out, _ := yamlio.Encode(root)
		if string(out) != string(data) {
			t.Errorf("%s does not re-encode byte for byte:\n%s", p, out)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := textGolden(t, filepath.Join("..", "..", "testdata", "edit", "imported")); n != 3 {
		t.Errorf("%d text elements checked, want 3", n)
	}
}

func TestNoOpTestdata(t *testing.T) {
	f := newFixture(t)
	for _, pid := range []string{"imported", "handwritten"} {
		for _, sid := range spreadIDs(t, filepath.Join(f.root, pid)) {
			res, before, after, err := f.put(pid, sid, func(map[string]any) {})
			if err != nil {
				t.Fatalf("%s/%s: %v", pid, sid, err)
			}
			if res.Changed || string(before) != string(after) {
				t.Errorf("%s/%s: changed=%v", pid, sid, res.Changed)
			}
		}
		a, _ := f.m.WS.Open(pid)
		res, err := f.m.SaveBook(pid, a.Project.BookDoc.Rev, f.session(pid), body("book", a.Project.Book))
		if err != nil || res.Changed {
			t.Errorf("%s book: %v %+v", pid, err, res)
		}
	}
}

// §5.1: move a text by (10, 5) with its baked bbox.
func TestExampleMoveText(t *testing.T) {
	f := newFixture(t)
	res, before, after, err := f.put("imported", "s01", func(s map[string]any) {
		e := elementByID(t, s, "e428")
		e["x"], e["y"] = 237.1, 59.7
		e["baked"].(map[string]any)["bbox"] = []any{237.1, 59.7, 154.8, 34.3}
	})
	if err != nil || !res.Changed {
		t.Fatalf("%v %+v", err, res)
	}
	// The id-less photo gets its id written on the first changed save.
	r, a := lineDiff(before, after)
	var idLine string
	for _, l := range a {
		if strings.HasPrefix(strings.TrimSpace(l), "id: ") {
			idLine = l
		}
	}
	if idLine == "" {
		t.Fatalf("no id written: %q %q", r, a)
	}
	expectDiff(t, before, after,
		[]string{"x: 227.1", "y: 54.7", "baked: {file: import/baked/e428.png, bbox: [227.1, 54.7, 154.8, 34.3]}"},
		[]string{"x: 237.1", "y: 59.7", "baked: {file: import/baked/e428.png, bbox: [237.1, 59.7, 154.8, 34.3]}", idLine})
	found := false
	for _, n := range res.Notes {
		if n.Code == "ids_written" {
			found = true
		}
	}
	if !found {
		t.Errorf("no ids_written note: %+v", res.Notes)
	}
	if !strings.Contains(string(after), "src: images/b.png # the second photo") {
		t.Errorf("line comment lost:\n%s", after)
	}
	// A second save of the same file writes no more ids.
	res, before, after, err = f.put("imported", "s01", func(s map[string]any) {
		elementByID(t, s, "e176")["w"] = 170
		elementByID(t, s, "e176")["h"] = 127.5
	})
	if err != nil {
		t.Fatal(err)
	}
	// §5.2: resize keeps the crop: only w and h change.
	expectDiff(t, before, after, []string{"w: 152.8", "h: 114.6"}, []string{"w: 170", "h: 127.5"})
	for _, n := range res.Notes {
		if n.Code == "ids_written" {
			t.Errorf("ids written twice")
		}
	}
}

// §5.3: drag the cover title onto the back cover.
func TestExampleCoverMove(t *testing.T) {
	f := newFixture(t)
	res, before, after, err := f.put("imported", "cover", func(s map[string]any) {
		e := elementByID(t, s, "e172")
		e["on"], e["x"] = "back", 30
		e["_origin"] = []any{0, 0}
		e["baked"].(map[string]any)["bbox"] = []any{30, 61.7, 191, 32}
	})
	if err != nil || !res.Changed {
		t.Fatalf("%v %+v", err, res)
	}
	expectDiff(t, before, after,
		[]string{"on: front", "x: 9", "baked: {file: import/baked/e172.png, bbox: [9, 61.7, 191, 32]}"},
		[]string{"on: back", "x: 30", "baked: {file: import/baked/e172.png, bbox: [30, 61.7, 191, 32]}"})
}

// §5.6: replace a photo.
func TestExampleReplacePhoto(t *testing.T) {
	f := newFixture(t)
	_, before, after, err := f.put("imported", "cover", func(s map[string]any) {
		elementByID(t, s, "e10")["src"] = "images/IMG_0042.jpg"
	})
	if err != nil {
		t.Fatal(err)
	}
	expectDiff(t, before, after, []string{"src: images/a.jpg"}, []string{"src: images/IMG_0042.jpg"})
}

// §5.7: a typo in a rich text keeps its runs; only that line changes.
func TestExampleTypoRichText(t *testing.T) {
	f := newFixture(t)
	_, before, after, err := f.put("imported", "s02", func(s map[string]any) {
		e := elementByID(t, s, "e518")
		run := e["text"].([]any)[0].(map[string]any)["runs"].([]any)[0].(map[string]any)
		run["text"] = strings.Replace(run["text"].(string), "...", "…", 1)
	})
	if err != nil {
		t.Fatal(err)
	}
	expectDiff(t, before, after,
		[]string{"- El Jose viatja a Porto per feina i s'hi troba... el Torres! Mengen"},
		[]string{"- El Jose viatja a Porto per feina i s'hi troba… el Torres! Mengen"})
}

// §5.8 and §4.8: baked items.
func TestBaked(t *testing.T) {
	f := newFixture(t)
	// The UI asked first and sends render: live.
	_, before, after, err := f.put("imported", "s02", func(s map[string]any) {
		e := elementByID(t, s, "e1136")
		e["zoom"], e["render"] = 1.2, "live"
	})
	if err != nil {
		t.Fatal(err)
	}
	expectDiff(t, before, after, []string{"render: baked"}, []string{"zoom: 1.2"})
	if !strings.Contains(string(after), "    zoom: 1.2\n    adjust:") {
		t.Errorf("zoom not before adjust:\n%s", after)
	}

	// Safety net: a non-move edit that still says baked is saved live with a note.
	f2 := newFixture(t)
	res, before, after, err := f2.put("imported", "s02", func(s map[string]any) {
		elementByID(t, s, "e1136")["zoom"] = 1.5
	})
	if err != nil {
		t.Fatal(err)
	}
	expectDiff(t, before, after, []string{"render: baked"}, []string{"zoom: 1.5"})
	if len(res.Notes) != 1 || res.Notes[0].Code != "baked_to_live" || res.Notes[0].Element != "e1136" {
		t.Errorf("notes %+v", res.Notes)
	}

	// A pure move (bbox moved alike, opacity changed) stays baked.
	f3 := newFixture(t)
	res, before, after, err = f3.put("imported", "s02", func(s map[string]any) {
		e := elementByID(t, s, "e1136")
		e["x"], e["y"], e["opacity"] = 220, 20.5, 0.5
		e["baked"].(map[string]any)["bbox"] = []any{220, 20.5, 157.4, 118}
	})
	if err != nil {
		t.Fatal(err)
	}
	expectDiff(t, before, after,
		[]string{"x: 210", "y: 16.5", "baked: {file: import/baked/e1136.png, bbox: [210, 16.5, 157.4, 118]}"},
		[]string{"x: 220", "y: 20.5", "opacity: 0.5", "baked: {file: import/baked/e1136.png, bbox: [220, 20.5, 157.4, 118]}"})
	if len(res.Notes) != 0 {
		t.Errorf("notes %+v", res.Notes)
	}
	// A move without the bbox is not pure.
	res, _, after, err = f3.put("imported", "s02", func(s map[string]any) {
		elementByID(t, s, "e1136")["x"] = 225
	})
	if err != nil || len(res.Notes) != 1 || strings.Contains(string(after), "render: baked") {
		t.Errorf("move without bbox: %v %+v\n%s", err, res, after)
	}
}

func TestUnknownKeys(t *testing.T) {
	f := newFixture(t)
	// Dropping an element's x-pha.
	_, _, _, err := f.put("imported", "s01", func(s map[string]any) {
		delete(elementByID(t, s, "e176"), "x-pha")
	})
	e := asErr(t, err, 422, "would_drop_data")
	miss := e.Extra["missing"].([]Missing)
	if len(miss) != 1 || miss[0].Path != "x-pha" || miss[0].Element == nil || *miss[0].Element != "e176" {
		t.Errorf("missing %+v", miss)
	}
	// Dropping the spread's x-pha and an unknown key of an element.
	_, _, _, err = f.put("imported", "s02", func(s map[string]any) {
		delete(s, "x-pha")
		delete(elementByID(t, s, "e1136"), "x-unknown-thing")
	})
	e = asErr(t, err, 422, "would_drop_data")
	if miss := e.Extra["missing"].([]Missing); len(miss) != 2 {
		t.Errorf("missing %+v", miss)
	}
	// Deleting the element takes its keys with it.
	res, before, after, err := f.put("imported", "s02", func(s map[string]any) {
		els := s["elements"].([]any)
		s["elements"] = els[:1]
	})
	if err != nil || !res.Changed {
		t.Fatalf("delete element: %v", err)
	}
	if strings.Contains(string(after), "e1136") || !strings.Contains(string(after), "x-pha: {id: 18, class: Sheet, v: 14}") {
		t.Errorf("after delete:\n%s", after)
	}
	_ = before
	// An x- item moves, but its own data cannot change.
	_, before, after, err = f.put("imported", "s01", func(s map[string]any) {
		elementByID(t, s, "e900")["x"] = 305
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(after), "x: 305") || !strings.Contains(string(after), "x-data: [1, 2, 3]") || !strings.Contains(string(after), "shape: star") {
		t.Errorf("x- item:\n%s", after)
	}
	_, _, _, err = f.put("imported", "s01", func(s map[string]any) {
		elementByID(t, s, "e900")["shape"] = "moon"
	})
	asErr(t, err, 422, "invalid")
	// Values of unknown keys survive an edit of the same element.
	_, _, after, err = f.put("imported", "s01", func(s map[string]any) {
		elementByID(t, s, "e176")["x"] = 16
	})
	if err != nil || !strings.Contains(string(after), "x-pha: {id: 176, class: FrameBox, v: 13}") {
		t.Errorf("x-pha lost: %v\n%s", err, after)
	}
	// Book: x- keys must come back.
	a, _ := f.m.WS.Open("imported")
	g, _ := toGeneric(a.Project.Book)
	bk := g.(*OMap)
	nb := yamlio.NewOMap()
	for _, k := range bk.Keys() {
		if k != "x-book-note" {
			nb.Set(k, get(bk, k))
		}
	}
	_, err = f.m.SaveBook("imported", a.Project.BookDoc.Rev, f.session("imported"), body("book", nb))
	asErr(t, err, 422, "would_drop_data")
}

func TestValidation(t *testing.T) {
	f := newFixture(t)
	cases := map[string]func(s map[string]any){
		"type":     func(s map[string]any) { s["type"] = "cover" },
		"w":        func(s map[string]any) { elementByID(t, s, "e176")["w"] = -1 },
		"elemtype": func(s map[string]any) { elementByID(t, s, "e176")["type"] = "text" },
		"dup id":   func(s map[string]any) { elementByID(t, s, "e428")["id"] = "e176" },
		"path":     func(s map[string]any) { elementByID(t, s, "e176")["src"] = "../../etc/passwd" },
		"abs path": func(s map[string]any) { elementByID(t, s, "e176")["src"] = "C:/Windows/win.ini" },
		"on":       func(s map[string]any) { elementByID(t, s, "e176")["on"] = "front" },
		"colour":   func(s map[string]any) { elementByID(t, s, "e176")["fill"] = "red-ish" },
		"bad id":   func(s map[string]any) { elementByID(t, s, "e176")["id"] = "a b" },
		"new type": func(s map[string]any) {
			s["elements"] = append(s["elements"].([]any), map[string]any{"type": "video", "id": "z", "x": 1, "y": 1, "w": 1, "h": 1})
		},
		"text runs":  func(s map[string]any) { elementByID(t, s, "e428")["text"] = "plain" },
		"opacity":    func(s map[string]any) { elementByID(t, s, "e176")["opacity"] = 2 },
		"zoom":       func(s map[string]any) { elementByID(t, s, "e176")["zoom"] = 0 },
		"turn":       func(s map[string]any) { elementByID(t, s, "e176")["turn"] = 45 },
		"page_numbe": func(s map[string]any) { s["page_numbers"] = map[string]any{"left": "no", "right": true} },
	}
	for name, mut := range cases {
		_, before, after, err := f.put("imported", "s01", mut)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		asErr(t, err, 422, "invalid")
		if string(before) != string(after) {
			t.Errorf("%s: file touched", name)
		}
	}
	// Book fixed keys.
	a, _ := f.m.WS.Open("imported")
	g, _ := toGeneric(a.Project.Book)
	bk := g.(*OMap)
	bk.Set("spreads", []any{"cover", "endpaper-front", "s02", "s01", "s03", "endpaper-back"})
	_, err := f.m.SaveBook("imported", a.Project.BookDoc.Rev, f.session("imported"), body("book", bk))
	asErr(t, err, 422, "invalid")
	// An editable book key changes one line.
	before := readFile(t, f.path("imported", "book.yaml"))
	bk.Set("spreads", []any{"cover", "endpaper-front", "s01", "s02", "s03", "endpaper-back"})
	bk.Set("title", "New title")
	res, err := f.m.SaveBook("imported", a.Project.BookDoc.Rev, f.session("imported"), body("book", bk))
	if err != nil || !res.Changed {
		t.Fatalf("%v %+v", err, res)
	}
	expectDiff(t, before, readFile(t, f.path("imported", "book.yaml")), []string{"title: Edit test"}, []string{"title: New title"})
}

func TestRevisions(t *testing.T) {
	f := newFixture(t)
	sess := f.session("imported")
	rev, s := getSpread(t, f.m, "imported", "s01")
	_, err := f.m.SaveSpread("imported", "s01", "", sess, body("spread", s))
	asErr(t, err, 428, "precondition_required")
	elementByID(t, s, "e176")["x"] = 20
	if _, err := f.m.SaveSpread("imported", "s01", `"`+rev+`"`, sess, body("spread", s)); err != nil {
		t.Fatal(err)
	}
	elementByID(t, s, "e176")["x"] = 25
	_, err = f.m.SaveSpread("imported", "s01", rev, sess, body("spread", s))
	e := asErr(t, err, 409, "conflict")
	cur, _ := e.Extra["current_rev"].(*string)
	if cur == nil || *cur == rev || e.Extra["current"] == nil {
		t.Errorf("conflict extra %+v", e.Extra)
	}
	// A spread that is gone.
	os.Remove(f.path("imported", "spreads/s03.yaml"))
	_, err = f.m.SaveSpread("imported", "s03", rev, sess, body("spread", map[string]any{"type": "pages"}))
	asErr(t, err, 409, "conflict")
	// Book rev.
	a, _ := f.m.WS.Open("imported")
	_, err = f.m.SaveBook("imported", "0000000000000000", sess, body("book", a.Project.Book))
	asErr(t, err, 409, "conflict")
	// A YAML error on disk is never overwritten.
	p := f.path("imported", "spreads/s02.yaml")
	bad := []byte("type: pages\nelements: [\n")
	os.WriteFile(p, bad, 0o644)
	_, err = f.m.SaveSpread("imported", "s02", yamlio.Rev(bad), sess, body("spread", map[string]any{"type": "pages"}))
	asErr(t, err, 422, "yaml_error")
	if string(readFile(t, p)) != string(bad) {
		t.Errorf("broken file overwritten")
	}
}

func TestAtomicWriteFailure(t *testing.T) {
	f := newFixture(t)
	writeHook = func(path string, data []byte) error {
		// Simulate a crash after the temp file was written: the rename never happens.
		tmp := path + ".partial"
		os.WriteFile(tmp, data[:len(data)/2], 0o644)
		os.Remove(tmp)
		return errors.New("disk full")
	}
	defer func() { writeHook = nil }()
	_, before, after, err := f.put("imported", "s01", func(s map[string]any) { elementByID(t, s, "e176")["x"] = 99 })
	asErr(t, err, 500, "io")
	if string(before) != string(after) {
		t.Errorf("file changed after a failed write")
	}
	// The real WriteAtomic leaves no temp file behind.
	writeHook = nil
	if _, _, _, err := f.put("imported", "s01", func(s map[string]any) { elementByID(t, s, "e176")["x"] = 99 }); err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(f.path("imported", "spreads"))
	for _, de := range ents {
		if strings.HasSuffix(de.Name(), ".tmp") {
			t.Errorf("temp file left: %s", de.Name())
		}
	}
}

func TestReadBackCheck(t *testing.T) {
	p, _ := model.Load(filepath.Join("..", "..", "testdata", "edit", "imported"))
	e := p.Entry("s01")
	ctx := model.SpreadContext{ID: "s01", File: "spreads/s01.yaml", ImpliedType: e.Type, Book: p.Book}
	want, _ := canonicalOf(e.Spread)
	if err := checkSpreadBytes(e.Doc.Data, ctx, want); err != nil {
		t.Fatalf("unchanged bytes: %v", err)
	}
	els := getA(want, "elements")
	els[0].(*OMap).Set("x", 1.0)
	if err := checkSpreadBytes(e.Doc.Data, ctx, want); err == nil || !strings.Contains(err.Error(), "x") {
		t.Errorf("mismatch not found: %v", err)
	}
}

func TestHandwritten(t *testing.T) {
	f := newFixture(t)
	_, before, after, err := f.put("handwritten", "s01", func(s map[string]any) {
		elementByID(t, s, "t1")["x"] = 112
	})
	if err != nil {
		t.Fatal(err)
	}
	a := string(after)
	for _, want := range []string{"x: 112", "# wide", "color: white", "# a photo and a caption", "text: Hello"} {
		if !strings.Contains(a, want) {
			t.Errorf("missing %q:\n%s", want, a)
		}
	}
	_ = before
}

func TestDerivedComments(t *testing.T) {
	// Book list comments.
	root := yamlio.Map()
	seq := yamlio.Seq()
	for _, id := range []string{"cover", "s05", "s01", "x", "endpaper-back"} {
		yamlio.Append(seq, yamlio.Str(id))
	}
	seq.Content[1].LineComment = "# pages 9-10"
	seq.Content[2].LineComment = "# my own note"
	yamlio.Set(root, "spreads", seq)
	refreshBookComments(root, map[string]string{"cover": "cover", "s05": "pages", "s01": "pages", "x": "pages", "endpaper-back": "endpaper-back"}, 1)
	got := []string{seq.Content[0].LineComment, seq.Content[1].LineComment, seq.Content[2].LineComment, seq.Content[3].LineComment, seq.Content[4].LineComment}
	want := []string{"", "# pages 1-2", "# my own note", "# pages 5-6", ""}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("book comments %q, want %q", got, want)
	}
	// Spread head comments.
	n := yamlio.Map()
	n.HeadComment = "# Cover: back 210 + spine 11 + front 210 mm\n# Imported from FotoLibro (sheet 5)."
	refreshSpreadHead(n, coverHead(210, 12.2))
	if n.HeadComment != "# Cover: back 210 + spine 12.2 + front 210 mm\n# Imported from FotoLibro (sheet 5)." {
		t.Errorf("head %q", n.HeadComment)
	}
	n.HeadComment = "# my notes"
	refreshSpreadHead(n, pagesHead(3, 201))
	if n.HeadComment != "# my notes" {
		t.Errorf("foreign head changed: %q", n.HeadComment)
	}
}

func TestCanonical(t *testing.T) {
	v, _ := decodeOrdered([]byte(`{"x": 1.00049, "rotation": 190, "color": "#FFF", "zoom": 1.23456, "x-a": {"n": 1.123456789}, "e": {"rotation": -180}}`))
	c := canonical(v).(*OMap)
	if getF(c, "x") != 1 || getF(c, "rotation") != 190 && getF(c, "rotation") != -170 {
		t.Errorf("canonical %s", keyString(c))
	}
	if s, _ := getS(c, "color"); s != "#ffffffff" {
		t.Errorf("colour %q", s)
	}
	if getF(c, "zoom") != 1.2346 {
		t.Errorf("zoom %v", get(c, "zoom"))
	}
	if f := getF(getM(c, "x-a"), "n"); f != 1.123456789 {
		t.Errorf("x- value changed: %v", f)
	}
	if f := getF(getM(c, "e"), "rotation"); f != 180 {
		t.Errorf("rotation -180 → %v", f)
	}
	if !equal(mustDecode(`{"a": 12, "b": [1, 2]}`), mustDecode(`{"b": [1.0, 2], "a": 12.0}`)) {
		t.Errorf("12 != 12.0")
	}
	if equal(mustDecode(`{"b": [2, 1]}`), mustDecode(`{"b": [1, 2]}`)) {
		t.Errorf("array order ignored")
	}
}

func mustDecode(s string) any {
	v, err := decodeOrdered([]byte(s))
	if err != nil {
		panic(err)
	}
	return canonical(v)
}

func TestDerivedKeysIgnored(t *testing.T) {
	f := newFixture(t)
	res, _, _, err := f.put("imported", "cover", func(s map[string]any) {
		e := elementByID(t, s, "e10")
		e["_origin"] = []any{1234, 5}
		e["_line"] = 99
		s["_whatever"] = json.Number("1")
	})
	if err != nil || res.Changed {
		t.Errorf("derived keys changed the file: %v %+v", err, res)
	}
}
