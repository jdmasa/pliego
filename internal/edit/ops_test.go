package edit

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pliego/internal/model"
	"pliego/internal/project"
)

func bookRev(t *testing.T, m *Manager, pid string) string {
	t.Helper()
	a, err := m.WS.Open(pid)
	if err != nil {
		t.Fatal(err)
	}
	return a.Project.BookDoc.Rev
}

func strp(s string) *string { return &s }

// §5.4: add double pages at the end; the spine follows.
func TestAddSpreads(t *testing.T) {
	f := newFixture(t)
	sess := f.session("imported")
	before := readFile(t, f.path("imported", "book.yaml"))
	cover := readFile(t, f.path("imported", "spreads/cover.yaml"))
	_, err := f.m.AddSpreads("imported", "", sess, AddRequest{Count: 1})
	asErr(t, err, 428, "precondition_required")
	res, err := f.m.AddSpreads("imported", bookRev(t, f.m, "imported"), sess, AddRequest{Count: 3})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Created, ",") != "s04,s05,s06" || len(res.Docs) != 3 {
		t.Errorf("created %v docs %d", res.Created, len(res.Docs))
	}
	if res.Geometry["page_count"] != 12 || *(res.Geometry["spine"].(*float64)) != 9.4 {
		t.Errorf("geometry %+v", res.Geometry)
	}
	expectDiff(t, before, readFile(t, f.path("imported", "book.yaml")), nil,
		[]string{"- s04 # pages 7-8", "- s05 # pages 9-10", "- s06 # pages 11-12"})
	if got := string(readFile(t, f.path("imported", "spreads/s05.yaml"))); got != "# Pages 9-10. Left page x 0..201, right page x 201..402, fold at 201.\ntype: pages\n" {
		t.Errorf("new spread file:\n%s", got)
	}
	if string(readFile(t, f.path("imported", "spreads/cover.yaml"))) != string(cover) {
		t.Errorf("cover.yaml written")
	}
	// The cover head comment follows the spine at its next save.
	_, _, after, err := f.put("imported", "cover", func(s map[string]any) { elementByID(t, s, "e10")["x"] = 21 })
	if err != nil || !strings.HasPrefix(string(after), "# Cover: back 210 + spine 9.4 + front 210 mm\n# Imported from FotoLibro (sheet 5).\n") {
		t.Errorf("cover head: %v\n%s", err, after)
	}
	// After the cover: the new spread becomes the first double page.
	res, err = f.m.AddSpreads("imported", res.BookRev, sess, AddRequest{After: strp("cover"), Count: 1})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.BookSpreads, ",") != "cover,endpaper-front,s07,s01,s02,s03,s04,s05,s06,endpaper-back" {
		t.Errorf("order %v", res.BookSpreads)
	}
	_, err = f.m.AddSpreads("imported", res.BookRev, sess, AddRequest{After: strp("endpaper-back"), Count: 1})
	asErr(t, err, 422, "invalid")
	_, err = f.m.AddSpreads("imported", res.BookRev, sess, AddRequest{Count: 51})
	asErr(t, err, 422, "invalid")
	_, err = f.m.AddSpreads("imported", "0000000000000000", sess, AddRequest{Count: 1})
	asErr(t, err, 409, "conflict")
}

func TestDeleteRestoreReorder(t *testing.T) {
	f := newFixture(t)
	sess := f.session("imported")
	s02 := readFile(t, f.path("imported", "spreads/s02.yaml"))
	rev02, _ := getSpread(t, f.m, "imported", "s02")
	brev := bookRev(t, f.m, "imported")
	_, err := f.m.DeleteSpread("imported", "s02", brev, "", sess)
	asErr(t, err, 428, "precondition_required")
	_, err = f.m.DeleteSpread("imported", "s02", brev, "0000000000000000", sess)
	asErr(t, err, 409, "conflict")
	_, err = f.m.DeleteSpread("imported", "cover", brev, "x", sess)
	asErr(t, err, 422, "not_pages")
	res, err := f.m.DeleteSpread("imported", "s02", brev, rev02, sess)
	if err != nil {
		t.Fatal(err)
	}
	d := res.Deleted
	if d == nil || d.ID != "s02" || d.After == nil || *d.After != "s01" || d.Trash == nil || d.Doc == nil {
		t.Fatalf("deleted %+v", d)
	}
	if fileExists(f.path("imported", "spreads/s02.yaml")) || string(readFile(t, f.path("imported", ".cache/deleted/"+*d.Trash))) != string(s02) {
		t.Errorf("trash")
	}
	book := string(readFile(t, f.path("imported", "book.yaml")))
	if strings.Contains(book, "s02") || !strings.Contains(book, "- s03 # pages 3-4") {
		t.Errorf("book after delete:\n%s", book)
	}
	// Undo: restore byte for byte.
	res, err = f.m.AddSpreads("imported", res.BookRev, sess, AddRequest{After: d.After, Restore: *d.Trash})
	if err != nil {
		t.Fatal(err)
	}
	if string(readFile(t, f.path("imported", "spreads/s02.yaml"))) != string(s02) ||
		strings.Join(res.BookSpreads, ",") != "cover,endpaper-front,s01,s02,s03,endpaper-back" {
		t.Errorf("restore: %v", res.BookSpreads)
	}
	if r, _ := getSpread(t, f.m, "imported", "s02"); r != rev02 {
		t.Errorf("restored rev %s != %s", r, rev02)
	}
	// Restoring again: the id exists.
	_, err = f.m.AddSpreads("imported", res.BookRev, sess, AddRequest{After: d.After, ID: "s02", Spread: []byte(`{"type":"pages"}`)})
	asErr(t, err, 409, "exists")
	// Delete again, empty the trash, restore from the document.
	res, err = f.m.DeleteSpread("imported", "s02", res.BookRev, rev02, sess)
	if err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(f.path("imported", ".cache/deleted"))
	doc := res.Deleted.Doc["spread"]
	g, _ := toGeneric(doc)
	raw, _ := g.(*OMap).MarshalJSON()
	if len(res.Deleted.Comments) != 1 || res.Deleted.Comments[0] != "# Imported from FotoLibro (sheet 18)." {
		t.Errorf("deleted comments: %q", res.Deleted.Comments)
	}
	res, err = f.m.AddSpreads("imported", res.BookRev, sess, AddRequest{After: strp("s01"), ID: "s02", Spread: raw, Comments: res.Deleted.Comments})
	if err != nil {
		t.Fatal(err)
	}
	back := readFile(t, f.path("imported", "spreads/s02.yaml"))
	if string(back) != string(s02) {
		// review data-F2: the fallback restore keeps the head comment too.
		t.Errorf("restore from the document is not byte-identical:\n%s", back)
	}
	if !strings.Contains(string(back), "e518") || !strings.Contains(string(back), "x-pha: {id: 18, class: Sheet, v: 14}") {
		t.Errorf("restored from document:\n%s", back)
	}
	// The next free number skips trashed ids.
	res2, err := f.m.DeleteSpread("imported", "s03", res.BookRev, func() string { r, _ := getSpread(t, f.m, "imported", "s03"); return r }(), sess)
	if err != nil {
		t.Fatal(err)
	}
	res, err = f.m.AddSpreads("imported", res2.BookRev, sess, AddRequest{Count: 1})
	if err != nil || res.Created[0] != "s04" {
		t.Errorf("next free: %v %v", err, res)
	}

	// §5.5: reorder writes only book.yaml.
	snap := map[string]string{}
	for _, sid := range []string{"s01", "s02", "s04"} {
		snap[sid] = string(readFile(t, f.path("imported", "spreads/"+sid+".yaml")))
	}
	before := readFile(t, f.path("imported", "book.yaml"))
	res, err = f.m.Reorder("imported", res.BookRev, sess, []string{"cover", "endpaper-front", "s04", "s01", "s02", "endpaper-back"})
	if err != nil {
		t.Fatal(err)
	}
	expectDiff(t, before, readFile(t, f.path("imported", "book.yaml")),
		[]string{"- s01 # pages 1-2", "- s02 # pages 3-4", "- s04 # pages 5-6"},
		[]string{"- s04 # pages 1-2", "- s01 # pages 3-4", "- s02 # pages 5-6"})
	for sid, data := range snap {
		if string(readFile(t, f.path("imported", "spreads/"+sid+".yaml"))) != data {
			t.Errorf("%s written by reorder", sid)
		}
	}
	_, err = f.m.Reorder("imported", res.BookRev, sess, []string{"endpaper-front", "cover", "s04", "s01", "s02", "endpaper-back"})
	asErr(t, err, 422, "not_pages")
	_, err = f.m.Reorder("imported", res.BookRev, sess, []string{"cover", "endpaper-front", "s04", "s01", "endpaper-back"})
	asErr(t, err, 422, "invalid")
	// The last double page cannot go.
	for _, sid := range []string{"s04", "s01"} {
		r, _ := getSpread(t, f.m, "imported", sid)
		if res, err = f.m.DeleteSpread("imported", sid, res.BookRev, r, sess); err != nil {
			t.Fatal(err)
		}
	}
	r, _ := getSpread(t, f.m, "imported", "s02")
	_, err = f.m.DeleteSpread("imported", "s02", res.BookRev, r, sess)
	asErr(t, err, 422, "last_spread")
}

func TestLocks(t *testing.T) {
	root := testRoot(t)
	m := newTestManager(t, root)
	m.Grace = time.Hour
	s0 := acquire(t, m, "imported")
	// The same tab again after a reload (no event stream open) gets the
	// lock back under a new session id; the old id stays valid for a
	// late keepalive save, and its late release does not end the new one.
	s1 := acquire(t, m, "imported")
	if s1 == s0 {
		t.Errorf("reload got the same session id back")
	}
	if err := m.Release("imported", s0); err != nil {
		t.Fatal(err)
	}
	if rev, s := getSpread(t, m, "imported", "s01"); true {
		if _, err := m.SaveSpread("imported", "s01", rev, s1, body("spread", s)); err != nil {
			t.Fatalf("save after the late release of the old id: %v", err)
		}
	}
	other := "fedcba9876543210fedcba9876543210"
	res, err := m.Acquire("imported", other, "Firefox", false)
	if err != nil || res.Mode != "read_only" || res.Reason != "locked" || res.Holder == nil || !res.Holder.Here || res.Holder.Label != "Test" {
		t.Fatalf("second tab: %v %+v", err, res)
	}
	_, err = m.Acquire("imported", "nothex", "x", false)
	asErr(t, err, 400, "bad_request")

	// Take over in-process: the holder is asked and releases.
	sub, _, err := m.Subscribe("imported", s1)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for ev := range sub.C {
			if ev.Name == "lock-request" {
				m.Release("imported", s1)
			}
		}
	}()
	res, err = m.Acquire("imported", other, "Firefox", true)
	if err != nil || res.Mode != "edit" {
		t.Fatalf("take over: %v %+v", err, res)
	}
	s2 := *res.Session
	m.Unsubscribe(sub)
	rev, s := getSpread(t, m, "imported", "s01")
	_, err = m.SaveSpread("imported", "s01", rev, s1, body("spread", s))
	asErr(t, err, 423, "locked")
	_, err = m.SaveSpread("imported", "s01", rev, "", body("spread", s))
	asErr(t, err, 423, "locked")
	if _, err = m.SaveSpread("imported", "s01", rev, s2, body("spread", s)); err != nil {
		t.Fatal(err)
	}

	// Another process on the same folder.
	m2 := newTestManager(t, root)
	m2.Grace = time.Hour
	res, err = m2.Acquire("imported", testClient, "Edge", false)
	if err != nil || res.Mode != "read_only" || res.Holder == nil || res.Holder.Here {
		t.Fatalf("other process: %v %+v", err, res)
	}
	res, err = m2.Acquire("imported", testClient, "Edge", true)
	if err != nil || res.Mode != "edit" {
		t.Fatalf("other process take over: %v %+v", err, res)
	}
	_, err = m.SaveSpread("imported", "s01", rev, s2, body("spread", s))
	asErr(t, err, 423, "locked")
	// The first process stops refreshing; its heartbeat no longer counts.
	m2.Close()
	if fileExists(filepath.Join(root, "imported", ".cache", "lock")) {
		t.Errorf("lock file left after Close")
	}

	// A stale lock file of a dead process may be taken.
	lf := &lockFile{Session: "dead", Client: "aaaaaaaaaaaaaaaa", Label: "Old", Server: "gone", Acquired: time.Now().Add(-time.Hour), Heartbeat: time.Now().Add(-time.Minute)}
	writeLock(filepath.Join(root, "handwritten"), lf)
	// Its file is as old as its last heartbeat (the heartbeat touches the file).
	os.Chtimes(lockPath(filepath.Join(root, "handwritten")), lf.Heartbeat, lf.Heartbeat)
	if acquire(t, m, "handwritten") == "" {
		t.Errorf("stale lock not taken")
	}
}

func TestSessionExpiry(t *testing.T) {
	root := testRoot(t)
	m := newTestManager(t, root) // Grace 200 ms
	s := acquire(t, m, "imported")
	sub, _, _ := m.Subscribe("imported", s)
	time.Sleep(400 * time.Millisecond)
	rev, doc := getSpread(t, m, "imported", "s01")
	if _, err := m.SaveSpread("imported", "s01", rev, s, body("spread", doc)); err != nil {
		t.Fatalf("alive while the stream is open: %v", err)
	}
	m.Unsubscribe(sub)
	time.Sleep(500 * time.Millisecond)
	_, err := m.SaveSpread("imported", "s01", rev, s, body("spread", doc))
	asErr(t, err, 423, "session_expired")
	if fileExists(filepath.Join(root, "imported", ".cache", "lock")) {
		t.Errorf("lock file of an expired session left")
	}
	// A new session is granted at once.
	if s2 := acquire(t, m, "imported"); s2 == s {
		t.Errorf("same session after expiry")
	}
}

func waitEvent(t *testing.T, sub *Sub, name string, ok func(map[string]any) bool) map[string]any {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev, open := <-sub.C:
			if !open {
				t.Fatalf("stream closed waiting for %s", name)
			}
			if ev.Name == name && (ok == nil || ok(ev.Data)) {
				return ev.Data
			}
		case <-deadline:
			t.Fatalf("no %s event", name)
		}
	}
}

func TestEvents(t *testing.T) {
	root := testRoot(t)
	m := newTestManager(t, root)
	m.Grace = time.Hour
	sess := acquire(t, m, "imported")
	sub, hello, err := m.Subscribe("imported", "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Unsubscribe(sub)
	lock := hello["lock"].(map[string]any)
	if hello["server"] != m.ServerID() || lock["state"] != "held" || lock["mine"] != false {
		t.Errorf("hello %+v", hello)
	}
	// Own write: reported by the app, never as outside.
	rev, s := getSpread(t, m, "imported", "s01")
	elementByID(t, s, "e176")["x"] = 33
	if _, err := m.SaveSpread("imported", "s01", rev, sess, body("spread", s)); err != nil {
		t.Fatal(err)
	}
	d := waitEvent(t, sub, "file-changed", nil)
	if d["by"] != "app" || d["sid"] != "s01" || d["session"] != sess || d["pid"] != "imported" {
		t.Errorf("app event %+v", d)
	}
	time.Sleep(100 * time.Millisecond)
	// Outside change.
	p := filepath.Join(root, "imported", "spreads", "s03.yaml")
	data := append(readFile(t, p), []byte("label: changed\n")...)
	os.WriteFile(p, data, 0o644)
	d = waitEvent(t, sub, "file-changed", func(d map[string]any) bool { return d["sid"] == "s03" })
	if d["by"] != "outside" || d["rev"] == nil {
		t.Errorf("outside event %+v", d)
	}
	// A file that disappears.
	os.Remove(p)
	d = waitEvent(t, sub, "file-changed", func(d map[string]any) bool { return d["sid"] == "s03" })
	if d["rev"] != nil {
		t.Errorf("gone event %+v", d)
	}
	// A photo put in images/ by another program.
	os.MkdirAll(filepath.Join(root, "imported", "images"), 0o755)
	os.WriteFile(filepath.Join(root, "imported", "images", "new.jpg"), testJPEG(t, 10, 10, 1), 0o644)
	d = waitEvent(t, sub, "media-changed", nil)
	if a := d["added"].([]string); len(a) != 1 || a[0] != "images/new.jpg" || d["by"] != "outside" {
		t.Errorf("media event %+v", d)
	}
	// No outside event for our own write must have been sent.
	for {
		select {
		case ev := <-sub.C:
			if ev.Name == "file-changed" && ev.Data["sid"] == "s01" {
				t.Errorf("own write reported again: %+v", ev.Data)
			}
			continue
		default:
		}
		break
	}
	// Lock events.
	m.Release("imported", sess)
	d = waitEvent(t, sub, "lock", nil)
	if d["state"] != "free" {
		t.Errorf("lock event %+v", d)
	}
}

func testJPEG(t *testing.T, w, h int, seed uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x) + seed, uint8(y), seed, 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// pngHeader is a PNG signature and IHDR chunk claiming w × h pixels.
func pngHeader(w, h uint32) []byte {
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
	ihdr[8], ihdr[9] = 8, 2
	binary.Write(&b, binary.BigEndian, uint32(13))
	chunk := append([]byte("IHDR"), ihdr...)
	b.Write(chunk)
	binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(chunk))
	return b.Bytes()
}

func noTemps(t *testing.T, dir string) {
	t.Helper()
	ents, _ := os.ReadDir(dir)
	for _, de := range ents {
		if strings.HasPrefix(de.Name(), ".upload-") {
			t.Errorf("temp file left: %s", de.Name())
		}
	}
}

func TestUploads(t *testing.T) {
	f := newFixture(t)
	sess := f.session("imported")
	img := testJPEG(t, 40, 30, 1)
	up := func(name string, data []byte) (*Uploaded, error) {
		return f.m.Upload("imported", sess, name, bytes.NewReader(data))
	}
	res, err := up("IMG_0042.jpg", img)
	if err != nil || !res.Created || res.Path != "images/IMG_0042.jpg" || res.DuplicateOf != nil {
		t.Fatalf("upload: %v %+v", err, res)
	}
	me, ok := res.Media.(project.MediaEntry)
	if !ok || me.Width != 40 || me.Height != 30 || me.Format != "jpeg" {
		t.Errorf("media %+v", res.Media)
	}
	if !bytes.Equal(readFile(t, f.path("imported", "images/IMG_0042.jpg")), img) {
		t.Errorf("bytes changed")
	}
	// Same bytes, another name: a duplicate.
	res, err = up("IMG_0042 copy.jpg", img)
	if err != nil || res.Created || res.DuplicateOf == nil || *res.DuplicateOf != "images/IMG_0042.jpg" || res.OriginalName != "IMG_0042 copy.jpg" {
		t.Errorf("duplicate: %v %+v", err, res)
	}
	// Other bytes, same name in another case: numbered.
	res, err = up("img_0042.JPG", testJPEG(t, 40, 30, 7))
	if err != nil || res.Path != "images/img_0042 (2).JPG" {
		t.Errorf("clash: %v %+v", err, res)
	}
	// Names are cleaned.
	res, err = up(`..\evil:name?.jpg`, testJPEG(t, 8, 8, 9))
	if err != nil || strings.ContainsAny(strings.TrimPrefix(res.Path, "images/"), `\/:?`) || !strings.HasPrefix(res.Path, "images/") {
		t.Errorf("cleaned name: %v %+v", err, res)
	}
	// Refusals.
	heic := append([]byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic"), make([]byte, 64)...)
	_, err = up("IMG_9.HEIC", heic)
	if e := asErr(t, err, 415, "unsupported_media"); e.Extra["format"] != "heic" {
		t.Errorf("heic format %v", e.Extra)
	}
	avif := append([]byte("\x00\x00\x00\x1cftypavif"), make([]byte, 64)...)
	_, err = up("photo.avif", avif)
	if e := asErr(t, err, 415, "unsupported_media"); e.Extra["format"] != "avif" {
		t.Errorf("avif format %v", e.Extra)
	}
	_, err = up("notes.pdf", []byte("%PDF-1.4 hello"))
	if e := asErr(t, err, 415, "unsupported_media"); e.Extra["format"] != "pdf" {
		t.Errorf("pdf format %v", e.Extra)
	}
	_, err = up("x.bin", []byte("hello world, not a picture"))
	asErr(t, err, 415, "unsupported_media")
	_, err = up("IMG_3.jpg", img[:20])
	asErr(t, err, 422, "damaged")
	_, err = up("pano.png", pngHeader(20000, 10000))
	if e := asErr(t, err, 413, "too_many_pixels"); e.Extra["megapixels"] != 200.0 {
		t.Errorf("megapixels %v", e.Extra)
	}
	f.m.MaxImageUpload = 100
	_, err = up("scan.jpg", img)
	asErr(t, err, 413, "too_large")
	f.m.MaxImageUpload = DefaultMaxImageUpload
	noTemps(t, f.path("imported", "images"))
	// Without the session.
	_, err = f.m.Upload("imported", "", "a.jpg", bytes.NewReader(img))
	asErr(t, err, 423, "locked")
	// Stale temp files go when a session starts.
	tmp := f.path("handwritten", "images/.upload-old.tmp")
	os.MkdirAll(filepath.Dir(tmp), 0o755)
	os.WriteFile(tmp, []byte("x"), 0o644)
	old := time.Now().Add(-time.Hour)
	os.Chtimes(tmp, old, old)
	f.session("handwritten")
	if fileExists(tmp) {
		t.Errorf("stale temp file kept")
	}
}

func TestCopyFiles(t *testing.T) {
	f := newFixture(t)
	os.MkdirAll(f.path("imported", "images"), 0o755)
	os.MkdirAll(f.path("imported", "assets/masks"), 0o755)
	a := testJPEG(t, 20, 20, 3)
	os.WriteFile(f.path("imported", "images/a.jpg"), a, 0o644)
	os.WriteFile(f.path("imported", "assets/masks/m.png"), pngHeader(2, 2), 0o644)
	os.MkdirAll(f.path("handwritten", "images"), 0o755)
	os.WriteFile(f.path("handwritten", "images/a.jpg"), testJPEG(t, 20, 20, 4), 0o644)
	sess := f.session("handwritten")
	res, err := f.m.CopyFiles("handwritten", sess, "imported", []string{"images/a.jpg", "assets/masks/m.png"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Paths["images/a.jpg"] != "images/a (2).jpg" || res.Paths["assets/masks/m.png"] != "assets/masks/m.png" || len(res.Created) != 2 {
		t.Errorf("copy %+v", res)
	}
	if !bytes.Equal(readFile(t, f.path("handwritten", "images/a (2).jpg")), a) {
		t.Errorf("bytes")
	}
	// Again: duplicates, nothing created.
	res, err = f.m.CopyFiles("handwritten", sess, "imported", []string{"images/a.jpg"})
	if err != nil || res.Paths["images/a.jpg"] != "images/a (2).jpg" || len(res.Created) != 0 {
		t.Errorf("copy again: %v %+v", err, res)
	}
	// A missing source photo is skipped and reported; the others are copied (review F10).
	res, err = f.m.CopyFiles("handwritten", sess, "imported", []string{"images/missing.jpg", "images/a.jpg"})
	if err != nil || len(res.Missing) != 1 || res.Missing[0] != "images/missing.jpg" || res.Paths["images/a.jpg"] != "images/a (2).jpg" {
		t.Errorf("copy with one missing photo: %v %+v", err, res)
	}
	if _, ok := res.Paths["images/missing.jpg"]; ok {
		t.Errorf("a missing photo got a path: %+v", res)
	}
	for _, bad := range []string{"../imported/images/a.jpg", "spreads/s01.yaml", "book.yaml", "images/../book.yaml", "/etc/passwd", "C:/x.jpg"} {
		_, err = f.m.CopyFiles("handwritten", sess, "imported", []string{bad})
		asErr(t, err, 403, "forbidden")
	}
	_, err = f.m.CopyFiles("handwritten", sess, "../x", []string{"images/a.jpg"})
	if err == nil {
		t.Errorf("bad source project accepted")
	}
	_, err = f.m.CopyFiles("handwritten", "", "imported", []string{"images/a.jpg"})
	asErr(t, err, 423, "locked")
}

func TestPathTraversalPIDs(t *testing.T) {
	f := newFixture(t)
	for _, pid := range []string{"..", "../imported", "imported/../handwritten", "", "C:", "nope"} {
		if _, err := f.m.Acquire(pid, testClient, "x", false); err == nil {
			t.Errorf("pid %q accepted", pid)
		}
		if _, err := f.m.SaveSpread(pid, "s01", "x", "y", []byte(`{"spread":{}}`)); err == nil {
			t.Errorf("save pid %q accepted", pid)
		}
	}
	for _, sid := range []string{"../book", "s01/../../x", "a b"} {
		_, err := f.m.SaveSpread("imported", sid, "x", f.session("imported"), []byte(`{"spread":{}}`))
		asErr(t, err, 400, "bad_request")
		_, err = f.m.DeleteSpread("imported", sid, "x", "y", f.session("imported"))
		asErr(t, err, 400, "bad_request")
	}
	// Restore names cannot leave the trash.
	_, err := f.m.AddSpreads("imported", bookRev(t, f.m, "imported"), f.session("imported"), AddRequest{Restore: "../../book.yaml"})
	asErr(t, err, 400, "bad_request")
}

var _ = model.TypePages
