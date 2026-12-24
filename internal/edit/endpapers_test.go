package edit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pliego/internal/model"
)

func bp(v bool) *bool { return &v }

func loadOK(t *testing.T, f *fixture, pid string) *model.Project {
	t.Helper()
	p, err := model.Load(filepath.Join(f.root, pid))
	if err != nil {
		t.Fatal(err)
	}
	if errs, _ := model.CountProblems(p.AllProblems()); errs != 0 {
		t.Fatalf("%s has errors: %+v", pid, p.AllProblems())
	}
	return p
}

// Endpapers off and on again: files go to .cache/deleted and come back; the
// book stays valid and the page count (inner pages only) does not change.
func TestSetEndpapers(t *testing.T) {
	f := newFixture(t)
	sess := f.session("imported")
	rev := func() string { return bookRev(t, f.m, "imported") }
	if _, err := f.m.SetEndpapers("imported", rev(), "", EndpapersRequest{Front: bp(false)}); err == nil {
		t.Fatal("no session: want locked")
	} else {
		asErr(t, err, 423, "locked")
	}
	_, err := f.m.SetEndpapers("imported", rev(), sess, EndpapersRequest{})
	asErr(t, err, 400, "bad_request")

	res, err := f.m.SetEndpapers("imported", rev(), sess, EndpapersRequest{Front: bp(false), Back: bp(false)})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.BookSpreads, ",") != "cover,s01,s02,s03" || res.Endpapers.Front || res.Endpapers.Back ||
		strings.Join(res.Removed, ",") != "endpaper-front,endpaper-back" || res.Geometry["page_count"] != 6 {
		t.Fatalf("off: %+v removed %v", res.BookSpreads, res.Removed)
	}
	if !strings.Contains(string(readFile(t, f.path("imported", "book.yaml"))), "endpapers: {front: false, back: false}") {
		t.Errorf("book.yaml:\n%s", readFile(t, f.path("imported", "book.yaml")))
	}
	if fileExists(f.path("imported", "spreads/endpaper-front.yaml")) {
		t.Error("the endpaper file should be in the trash")
	}
	loadOK(t, f, "imported")

	// On again: the trash copies come back, in their places.
	res, err = f.m.SetEndpapers("imported", rev(), sess, EndpapersRequest{Front: bp(true), Back: bp(true)})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.BookSpreads, ",") != "cover,endpaper-front,s01,s02,s03,endpaper-back" || len(res.Restored) != 2 {
		t.Fatalf("on: %v restored %v", res.BookSpreads, res.Restored)
	}
	if strings.Contains(string(readFile(t, f.path("imported", "book.yaml"))), "endpapers") {
		t.Error("both on is the default: no endpapers key")
	}
	if string(readFile(t, f.path("imported", "spreads/endpaper-front.yaml"))) != "# Front endpaper\ntype: endpaper-front\n" {
		t.Error("restored file differs")
	}
	loadOK(t, f, "imported")

	// A page with content asks first; with discard it goes to the trash and "on" brings it back.
	text := "type: endpaper-front\nelements:\n  - {type: text, id: e300, x: 20, y: 60, w: 161, h: 20, text: \"For grandpa\", font: Go Mono, size: 18}\n"
	if err := os.WriteFile(f.path("imported", "spreads/endpaper-front.yaml"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = f.m.SetEndpapers("imported", rev(), sess, EndpapersRequest{Front: bp(false)})
	e := asErr(t, err, 409, "has_content")
	if e.Extra["spread"] != "endpaper-front" || !strings.Contains(e.Message, "first page") {
		t.Errorf("has_content %+v", e)
	}
	if !fileExists(f.path("imported", "spreads/endpaper-front.yaml")) {
		t.Fatal("refused: nothing moved")
	}
	if _, err := f.m.SetEndpapers("imported", rev(), sess, EndpapersRequest{Front: bp(false), Discard: true}); err != nil {
		t.Fatal(err)
	}
	if res, err = f.m.SetEndpapers("imported", rev(), sess, EndpapersRequest{Front: bp(true)}); err != nil {
		t.Fatal(err)
	}
	if string(readFile(t, f.path("imported", "spreads/endpaper-front.yaml"))) != text {
		t.Error("the content did not come back")
	}
	// No trash copy: a blank page of the right type.
	if _, err := f.m.SetEndpapers("imported", rev(), sess, EndpapersRequest{Back: bp(false)}); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(f.path("imported", ".cache/deleted"))
	if _, err := f.m.SetEndpapers("imported", rev(), sess, EndpapersRequest{Back: bp(true)}); err != nil {
		t.Fatal(err)
	}
	if string(readFile(t, f.path("imported", "spreads/endpaper-back.yaml"))) != "type: endpaper-back\n" {
		t.Errorf("blank page:\n%s", readFile(t, f.path("imported", "spreads/endpaper-back.yaml")))
	}
	p := loadOK(t, f, "imported")
	if p.Spreads[len(p.Spreads)-1].Type != model.TypeEndpaperBack {
		t.Error("back endpaper is not last")
	}
	// A stale book rev is refused.
	_, err = f.m.SetEndpapers("imported", "0000000000000000", sess, EndpapersRequest{Back: bp(false)})
	asErr(t, err, 409, "conflict")
}

// A book without a cover: the front endpaper is the first spread.
func TestSetEndpapersNoCover(t *testing.T) {
	f := newFixture(t)
	bk := f.path("handwritten", "book.yaml")
	data, _ := os.ReadFile(bk)
	os.WriteFile(bk, []byte(strings.Replace(string(data), "spreads:", "endpapers: false\nspreads:", 1)), 0o644)
	sess := f.session("handwritten")
	res, err := f.m.SetEndpapers("handwritten", bookRev(t, f.m, "handwritten"), sess, EndpapersRequest{Front: bp(true), Back: bp(true)})
	if err != nil {
		t.Fatal(err)
	}
	l := res.BookSpreads
	if l[0] != "endpaper-front" || l[len(l)-1] != "endpaper-back" {
		t.Errorf("list %v", l)
	}
	loadOK(t, f, "handwritten")
	if res, err = f.m.SetEndpapers("handwritten", bookRev(t, f.m, "handwritten"), sess, EndpapersRequest{Front: bp(false), Back: bp(false)}); err != nil || len(res.BookSpreads) != len(l)-2 {
		t.Fatalf("%v %v", err, res)
	}
	loadOK(t, f, "handwritten")
}

// An endpaper whose id is not its type name (s00 of type endpaper-front)
// comes back from the trash when turned on again (review L1).
func TestSetEndpapersRestoreOtherID(t *testing.T) {
	f := newFixture(t)
	bk := f.path("imported", "book.yaml")
	data, _ := os.ReadFile(bk)
	os.WriteFile(bk, []byte(strings.Replace(string(data), "  - endpaper-front\n", "  - s00\n", 1)), 0o644)
	text := "type: endpaper-front\nbackground: {color: \"#336699\"}\n"
	os.Remove(f.path("imported", "spreads/endpaper-front.yaml"))
	os.WriteFile(f.path("imported", "spreads/s00.yaml"), []byte(text), 0o644)
	loadOK(t, f, "imported")
	sess := f.session("imported")
	rev := func() string { return bookRev(t, f.m, "imported") }
	if _, err := f.m.SetEndpapers("imported", rev(), sess, EndpapersRequest{Front: bp(false), Discard: true}); err != nil {
		t.Fatal(err)
	}
	res, err := f.m.SetEndpapers("imported", rev(), sess, EndpapersRequest{Front: bp(true)})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Restored) != 1 {
		t.Fatalf("not restored: %+v", res)
	}
	got := ""
	for _, id := range res.BookSpreads[1:2] {
		got = string(readFile(t, f.path("imported", "spreads/"+id+".yaml")))
	}
	if got != text {
		t.Errorf("restored %v:\n%s", res.BookSpreads, got)
	}
	loadOK(t, f, "imported")
}

// An endpaper file that can't be read is not trashed without asking (L2).
func TestSetEndpapersUnreadableAsks(t *testing.T) {
	f := newFixture(t)
	os.WriteFile(f.path("imported", "spreads/endpaper-back.yaml"), []byte("type: endpaper-back\nelements: [\n"), 0o644)
	sess := f.session("imported")
	_, err := f.m.SetEndpapers("imported", bookRev(t, f.m, "imported"), sess, EndpapersRequest{Back: bp(false)})
	asErr(t, err, 409, "has_content")
	if !fileExists(f.path("imported", "spreads/endpaper-back.yaml")) {
		t.Error("moved without asking")
	}
}
