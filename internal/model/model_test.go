package model

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"pliego/internal/yamlio"
)

const projects = "../../testdata/projects"

func parse(t *testing.T, src string) *yaml.Node {
	t.Helper()
	n, err := yamlio.Parse([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return n
}

// find returns the first problem with the code (and, if given, a message substring).
func find(ps []Problem, code, substr string) *Problem {
	for i := range ps {
		if ps[i].Code == code && strings.Contains(ps[i].Message, substr) {
			return &ps[i]
		}
	}
	return nil
}

func TestLoadSample(t *testing.T) {
	p, err := Load(filepath.Join(projects, "sample-20x15"))
	if err != nil {
		t.Fatal(err)
	}
	b := p.Book
	if b == nil {
		t.Fatalf("book is nil: %+v", p.Problems)
	}
	if b.Title != "Sample 20x15" || b.Page.Width != 201 || b.Page.Height != 147 || b.Cover == nil || b.Cover.Layout != "wrap" {
		t.Errorf("book: %+v", b)
	}
	if b.Defaults.Color != "#222222ff" || b.PageNumbers == nil || b.PageNumbers.Color != "#555555ff" {
		t.Errorf("colours are not normalised to #rrggbbaa: %q %+v", b.Defaults.Color, b.PageNumbers)
	}
	if b.Extra == nil {
		t.Error("x-sample must be kept in Extra")
	} else if _, ok := b.Extra.Get("x-sample"); !ok {
		t.Error("x-sample missing from Extra")
	}
	ids := []string{}
	for _, e := range p.Spreads {
		ids = append(ids, e.ID+":"+e.Type)
	}
	if got := strings.Join(ids, ","); got != "cover:cover,endpaper-front:endpaper-front,s01:pages,s02:pages,endpaper-back:endpaper-back" {
		t.Errorf("spreads = %s", got)
	}
	if p.Layout.PageCount != 4 || p.Layout.Spine == nil || *p.Layout.Spine != 7.8 {
		t.Errorf("layout = %+v", p.Layout)
	}
	if e := p.Entry("s02"); e == nil || e.FirstPage != 3 {
		t.Errorf("s02 first page = %+v", e)
	}
	all := p.AllProblems()
	errs, _ := CountProblems(all)
	if errs != 0 {
		t.Errorf("sample has %d errors: %s", errs, dump(all))
	}
	// The sample's deliberate typo.
	pr := find(all, CodeUnknownKey, `"colour"`)
	if pr == nil {
		t.Fatalf("missing unknown_key problem for colour: %s", dump(all))
	}
	if pr.Level != LevelWarning || pr.File != "spreads/s01.yaml" || pr.Line != 37 || pr.Spread != "s01" || pr.Element != "e3" ||
		!strings.Contains(pr.Message, `did you mean "color"`) {
		t.Errorf("colour problem = %+v", pr)
	}
	// x- keys are never reported.
	if find(all, CodeUnknownKey, "x-note") != nil || find(all, CodeUnknownKey, "x-pha") != nil {
		t.Errorf("x- keys must not be reported: %s", dump(all))
	}

	s01 := p.Entry("s01").Spread
	if s01 == nil || len(s01.Elements) != 4 {
		t.Fatalf("s01 elements: %+v", s01)
	}
	photo := s01.Elements[1]
	if photo.Type != "photo" || photo.Rotation != -4 || photo.Zoom != 1.35 || photo.Focus != [2]float64{0.6, 0.45} ||
		photo.Src == nil || *photo.Src != "images/city-grid.png" || photo.Line != 15 {
		t.Errorf("photo e2 = %+v", photo)
	}
	text := s01.Elements[2]
	if len(text.Text) != 6 || text.Padding != [4]float64{4, 4, 4, 4} {
		t.Fatalf("text e3: %d paragraphs, padding %v", len(text.Text), text.Padding)
	}
	if r := text.Text[0].Runs[1]; r.Text != "city" || !r.Bold || r.Size != 20 || r.Color != "#2c6fbbff" || r.Font != "Go Mono" {
		t.Errorf("run inherits box style and applies its own: %+v", r)
	}
	img := s01.Elements[3]
	if img.Opacity != 0.9 || img.Shadow == nil || img.Shadow.Color != "#00000040" {
		t.Errorf("image e4 = %+v", img)
	}

	// The whole project marshals to JSON (the API does this).
	if _, err := json.Marshal(p.Book); err != nil {
		t.Errorf("book JSON: %v", err)
	}
	for _, e := range p.Spreads {
		if _, err := json.Marshal(e.Spread); err != nil {
			t.Errorf("%s JSON: %v", e.ID, err)
		}
	}
}

func TestLoadBrokenYAML(t *testing.T) {
	p, err := Load(filepath.Join(projects, "broken-yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Book != nil {
		t.Fatal("book must be nil when book.yaml cannot be parsed")
	}
	if p.BookDoc == nil || p.BookDoc.Err == nil || p.BookDoc.Err.Line != 4 {
		t.Fatalf("BookDoc.Err = %+v", p.BookDoc)
	}
	ps := p.AllProblems()
	if len(ps) != 1 || ps[0].Level != LevelError || ps[0].Code != CodeYAML || ps[0].File != "book.yaml" || ps[0].Line != 4 {
		t.Errorf("problems = %s", dump(ps))
	}
	if errs, _ := CountProblems(ps); errs != 1 {
		t.Errorf("CountProblems errors = %d", errs)
	}
}

func TestLoadNotProject(t *testing.T) {
	if _, err := Load(t.TempDir()); err != ErrNotProject {
		t.Errorf("err = %v, want ErrNotProject", err)
	}
}

// writeProject writes files into a temporary project folder.
func writeProject(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const miniBook = `pliego: "1.0"
title: Mini
page: {width: 200, height: 150}
endpapers: {front: false, back: false}
spreads: [s01, s02]
`

func TestLoadMissingAndUnlistedSpreads(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"book.yaml":         miniBook,
		"spreads/s01.yaml":  "type: pages\n",
		"spreads/s09.yaml":  "type: pages\n",
		"spreads/bad!.yaml": "type: pages\n",
	})
	p, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	ps := p.AllProblems()
	if pr := find(ps, CodeMissingFile, `"s02"`); pr == nil || pr.Level != LevelError || pr.File != "book.yaml" || pr.Line != 5 {
		t.Errorf("missing s02: %s", dump(ps))
	}
	if pr := find(ps, CodeUnlisted, "s09"); pr == nil || pr.Level != LevelWarning {
		t.Errorf("unlisted s09: %s", dump(ps))
	}
	if find(ps, CodeUnlisted, "bad!") == nil {
		t.Errorf("invalid spread file name not reported: %s", dump(ps))
	}
	if last := p.Spreads[len(p.Spreads)-1]; last.ID != "s09" || last.Listed || last.Index != -1 {
		t.Errorf("unlisted spread must come last: %+v", last)
	}
	if p.Layout.PageCount != 4 {
		t.Errorf("page count counts listed spreads only: %d", p.Layout.PageCount)
	}
}

func TestLoadSpreadYAMLError(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"book.yaml":        miniBook,
		"spreads/s01.yaml": "type: pages\n",
		"spreads/s02.yaml": "type: pages\nelements: [\n",
	})
	p, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	e := p.Entry("s02")
	if e.Doc == nil || e.Doc.Err == nil || e.Spread != nil {
		t.Fatalf("s02 must have a YAML error and no spread: %+v", e)
	}
	if pr := find(p.AllProblems(), CodeYAML, ""); pr == nil || pr.Level != LevelError || pr.File != "spreads/s02.yaml" || pr.Spread != "s02" {
		t.Errorf("yaml problem = %+v", pr)
	}
}

func TestOrderRules(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"book.yaml": `pliego: "1.0"
page: {width: 200, height: 150}
cover: {layout: one-piece, width: 400, height: 150}
endpapers: {front: false, back: false}
spreads: [s01, cover]
`,
		"spreads/s01.yaml":   "type: pages\n",
		"spreads/cover.yaml": "type: cover\n",
	})
	p, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	ps := p.AllProblems()
	if find(ps, CodeOrder, "the first spread must be the cover") == nil || find(ps, CodeOrder, "the cover must be the first spread") == nil {
		t.Errorf("order problems: %s", dump(ps))
	}
	if p.Book.Title != filepath.Base(dir) {
		t.Errorf("title defaults to the folder name: %q", p.Book.Title)
	}
}

func TestPageCountRule(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"book.yaml": `pliego: "1.0"
page: {width: 200, height: 150}
product: {page_count: {min: 6, step: 4}}
endpapers: {front: false, back: false}
spreads: [s01]
`,
		"spreads/s01.yaml": "type: pages\n",
	})
	p, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	pr := find(p.AllProblems(), CodePageCount, "")
	if pr == nil || pr.Level != LevelWarning || !strings.Contains(pr.Message, "at least 6") {
		t.Errorf("page count problem = %+v", pr)
	}
}

func TestNormalizeBookValidation(t *testing.T) {
	b, ps := NormalizeBook(parse(t, `pliego: "1.0"
title: T
page: {width: -5, height: 150}
defaults:
  color: #ff0000
titel: typo
x-mine: kept
`), "folder")
	if b.Title != "T" {
		t.Errorf("title = %q", b.Title)
	}
	if find(ps, CodeUnknownKey, `"titel"`) == nil {
		t.Errorf("unknown key: %s", dump(ps))
	}
	if find(ps, CodeUnknownKey, "x-mine") != nil {
		t.Errorf("x- key reported: %s", dump(ps))
	}
	errs, _ := CountProblems(ps)
	if errs == 0 {
		t.Errorf("a negative page width must be an error: %s", dump(ps))
	}
	// `#ff0000` unquoted is a YAML comment, so color is null: reported, default kept.
	if find(ps, CodeUnquotedColor, "") == nil {
		t.Errorf("unquoted colour not reported: %s", dump(ps))
	}
	if b.Defaults.Color != "#000000ff" {
		t.Errorf("defaults.color = %q", b.Defaults.Color)
	}
}

func TestNormalizeSpreadElements(t *testing.T) {
	book := DefaultBook()
	book.Page = Page{Width: 200, Height: 150, Bleed: 3, Safe: 10}
	s, ps := NormalizeSpread(parse(t, `type: pages
elements:
  - {type: photo, id: a, x: 1, y: 2, w: 30, h: 20, rotation: 370, zoom: 0.01}
  - {type: text, x: 0, y: 0, w: 10, h: 10, text: hello}
  - {type: photo, id: a, x: 0, y: 0, w: 10, h: 10}
  - {x: 0, y: 0, w: 10, h: 10}
  - {type: x-sticker, id: st, x: 0, y: 0, w: 5, h: 5, glitter: true}
`), SpreadContext{ID: "s01", File: "spreads/s01.yaml", ImpliedType: TypePages, Book: book})
	if s.Type != TypePages {
		t.Errorf("type = %q", s.Type)
	}
	if len(s.Elements) < 4 {
		t.Fatalf("elements = %d: %s", len(s.Elements), dump(ps))
	}
	if e := s.Elements[0]; e.Rotation != 10 || e.Zoom != 0.05 {
		t.Errorf("rotation normalised to 10 and zoom clamped to 0.05: %+v", e)
	}
	if e := s.Elements[1]; e.ID == "" || len(e.Text) != 1 || e.Text[0].Runs[0].Text != "hello" {
		t.Errorf("text element with a plain string: %+v", e)
	}
	seen := map[string]bool{}
	for _, e := range s.Elements {
		if seen[e.ID] {
			t.Errorf("duplicate id %q after normalising", e.ID)
		}
		seen[e.ID] = true
	}
	if find(ps, CodeInvalidValue, "type: every element needs a type") == nil {
		t.Errorf("element without a type: %s", dump(ps))
	}
	var ext *Element
	for _, e := range s.Elements {
		if e.Type == "x-sticker" {
			ext = e
		}
	}
	if ext == nil || ext.Raw == nil {
		t.Errorf("extension element must be kept raw: %+v", ext)
	}
}

func TestNormalizeSpreadTypeAndID(t *testing.T) {
	_, ps := NormalizeSpread(parse(t, "id: other\nelements: []\n"),
		SpreadContext{ID: "s01", File: "spreads/s01.yaml", ImpliedType: TypePages, Book: DefaultBook()})
	if find(ps, CodeInvalidValue, "every spread needs a type") == nil || find(ps, CodeInvalidValue, "must equal the file name") == nil {
		t.Errorf("problems: %s", dump(ps))
	}
}

func TestNormalizeRotation(t *testing.T) {
	for in, want := range map[float64]float64{0: 0, 180: 180, -180: 180, 190: -170, 360: 0, -90: -90, 725: 5, 330: -30} {
		if got := NormalizeRotation(in); got != want {
			t.Errorf("NormalizeRotation(%v) = %v, want %v", in, got, want)
		}
	}
}

func TestParseColor(t *testing.T) {
	ok := map[string]string{
		"#fff": "#ffffffff", "#FFF8": "#ffffff88", "#102030": "#102030ff", "#10203040": "#10203040",
		"red": "#ff0000ff", " White ": "#ffffffff", "transparent": "#00000000",
	}
	for in, want := range ok {
		if got, err := ParseColor(in); err != nil || got != want {
			t.Errorf("ParseColor(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "#12", "#12345", "#ggg", "clRed", "rgb(1,2,3)", "#1234567890"} {
		if _, err := ParseColor(bad); err == nil {
			t.Errorf("ParseColor(%q) accepted", bad)
		}
	}
}

func TestValidRelPath(t *testing.T) {
	for _, ok := range []string{"images/a.jpg", "assets/backgrounds/x y.png", "fonts/Go-Mono.ttf", "a"} {
		if err := ValidRelPath(ok); err != nil {
			t.Errorf("ValidRelPath(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "/etc/passwd", "../x", "images/../../x", "images/./a", `images\a.jpg`, "C:/x", "c:x",
		"images//a", "images/con.jpg", "images/NUL", "images/a.", "images/a ", "a\x00b", "images/"} {
		if err := ValidRelPath(bad); err == nil {
			t.Errorf("ValidRelPath(%q) accepted", bad)
		}
	}
}

func TestValidID(t *testing.T) {
	for _, ok := range []string{"s01", "cover", "endpaper-front", "a_b", strings.Repeat("x", 40)} {
		if !ValidID(ok) {
			t.Errorf("ValidID(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "a b", "a/b", "é", strings.Repeat("x", 41), "a.b"} {
		if ValidID(bad) {
			t.Errorf("ValidID(%q) = true", bad)
		}
	}
}

func TestProblemJSON(t *testing.T) {
	b, err := json.Marshal(Problem{Level: LevelWarning, Code: CodeUnknownKey, Message: "m"})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"level":"warning","code":"unknown_key","file":null,"line":null,"spread":null,"element":null,"message":"m"}`
	if string(b) != want {
		t.Errorf("got %s\nwant %s", b, want)
	}
}

func TestSaveToRoundTrip(t *testing.T) {
	p, err := Load(filepath.Join(projects, "sample-20x15"))
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := SaveTo(p, out); err != nil {
		t.Fatal(err)
	}
	// Images are not copied, so only compare the YAML-level result.
	q, err := Load(out)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(p.Book)
	b, _ := json.Marshal(q.Book)
	if string(a) != string(b) {
		t.Errorf("book changed after SaveTo:\n%s\n%s", a, b)
	}
	for _, e := range p.Spreads {
		f := q.Entry(e.ID)
		if f == nil {
			t.Errorf("%s missing after SaveTo", e.ID)
			continue
		}
		a, _ := json.Marshal(e.Spread)
		b, _ := json.Marshal(f.Spread)
		if string(a) != string(b) {
			t.Errorf("%s changed after SaveTo", e.ID)
		}
	}
}

func dump(ps []Problem) string {
	b, _ := json.MarshalIndent(ps, "", " ")
	return string(b)
}
