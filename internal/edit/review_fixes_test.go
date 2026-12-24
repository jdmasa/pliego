package edit

// Regression tests for the M3a review findings (editor.md §14, "review fixes").

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func reviewSetup(t *testing.T) (string, *Manager) {
	t.Helper()
	root := t.TempDir()
	copyTree(t, filepath.Join("..", "..", "testdata", "edit", "imported"), filepath.Join(root, "imp"), false)
	return root, newTestManager(t, root)
}

func errCode(err error) string {
	var ee *Error
	if errors.As(err, &ee) {
		return ee.Code
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

// Deeply nested JSON is refused with 400, not a fatal stack overflow.
func TestDeepJSONRefused(t *testing.T) {
	n := 200000
	b := []byte(`{"spread":` + strings.Repeat("[", n) + strings.Repeat("]", n) + `}`)
	if _, err := decodeOrdered(b); err == nil || !strings.Contains(err.Error(), "deeper") {
		t.Fatalf("deep JSON: %v", err)
	}
	_, err := decodeInput(b, "spread")
	var ee *Error
	if !errors.As(err, &ee) || ee.Status != 400 {
		t.Fatalf("decodeInput: %v", err)
	}
	ok := []byte(`{"spread":{"a":` + strings.Repeat("[", MaxJSONDepth-3) + strings.Repeat("]", MaxJSONDepth-3) + `}}`)
	if _, err := decodeOrdered(ok); err != nil {
		t.Fatalf("nesting under the limit: %v", err)
	}
}

// A duplicated tab (same client id, the first page still listening) opens
// read-only; it never shares the holder's session.
func TestSameClientLiveTabReadOnly(t *testing.T) {
	_, m := reviewSetup(t)
	a := acquire(t, m, "imp")
	sub, _, err := m.Subscribe("imp", a)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Unsubscribe(sub)
	b, err := m.Acquire("imp", testClient, "Edge", false)
	if err != nil {
		t.Fatal(err)
	}
	if b.Mode != "read_only" || b.Reason != "locked" || b.Holder == nil || !b.Holder.SameTab {
		t.Fatalf("duplicate tab: %+v", b)
	}
	// Taking over from the duplicate works like any take-over.
	go func() {
		for ev := range sub.C {
			if ev.Name == "lock-request" {
				m.Release("imp", a)
			}
		}
	}()
	c, err := m.Acquire("imp", testClient, "Edge", true)
	if err != nil || c.Mode != "edit" || *c.Session == a {
		t.Fatalf("take over by the duplicate: %v %+v", err, c)
	}
	rev, s := getSpread(t, m, "imp", "s01")
	_, err = m.SaveSpread("imp", "s01", rev, a, body("spread", s))
	if errCode(err) != "locked" {
		t.Fatalf("old holder still writes: %v", err)
	}
}

// Leaving and re-opening a book in the same tab: the old editor's late
// release must not end the re-opened editor's session.
func TestLateReleaseKeepsReopenedSession(t *testing.T) {
	_, m := reviewSetup(t)
	old := acquire(t, m, "imp")
	nw := acquire(t, m, "imp") // no stream open: given back under a new id
	sub, _, _ := m.Subscribe("imp", nw)
	defer m.Unsubscribe(sub)
	_ = m.Release("imp", old)
	rev, s := getSpread(t, m, "imp", "s01")
	elementByID(t, s, "e176")["x"] = 33
	if _, err := m.SaveSpread("imp", "s01", rev, nw, body("spread", s)); err != nil {
		t.Fatalf("save by the re-opened editor: %v", err)
	}
}

// The heartbeat never writes back a lock another process took in between.
func TestHeartbeatKeepsTakenOverLock(t *testing.T) {
	root, m := reviewSetup(t)
	s := acquire(t, m, "imp")
	sub, _, _ := m.Subscribe("imp", s)
	defer m.Unsubscribe(sub)
	dir := filepath.Join(root, "imp")
	other := &lockFile{Session: "other", Client: "ffffffffffffffff", Label: "Other", Server: "otherproc",
		Acquired: time.Now().UTC(), Heartbeat: time.Now().UTC()}
	if err := writeLock(dir, other); err != nil {
		t.Fatal(err)
	}
	m.locks.mu.Lock()
	m.locks.sweep(time.Now().Add(time.Hour)) // a due heartbeat
	m.locks.mu.Unlock()
	if lf := readLock(dir); lf == nil || lf.Session != "other" {
		t.Fatalf("heartbeat overwrote the take-over: %+v", lf)
	}
}

const idlessExt = "type: pages\nelements:\n  - type: x-sticker\n    x: 1\n    y: 1\n    w: 5\n    h: 5\n    shape: star\n  - type: x-sticker\n    x: 50\n    y: 1\n    w: 5\n    h: 5\n    shape: circle\n"

// Id-less x- items get distinct ids in the JSON, and deleting the first of
// two keeps the second one intact (review F4).
func TestIdlessExtensionItems(t *testing.T) {
	root, m := reviewSetup(t)
	p := filepath.Join(root, "imp", "spreads", "s02.yaml")
	if err := os.WriteFile(p, []byte(idlessExt), 0o644); err != nil {
		t.Fatal(err)
	}
	sess := acquire(t, m, "imp")
	rev, s := getSpread(t, m, "imp", "s02")
	els := s["elements"].([]any)
	id0, _ := els[0].(map[string]any)["id"].(string)
	id1, _ := els[1].(map[string]any)["id"].(string)
	if id0 == "" || id1 == "" || id0 == id1 {
		t.Fatalf("ids of id-less x- items: %q %q", id0, id1)
	}
	// A no-op save writes nothing.
	before := readFile(t, p)
	if _, err := m.SaveSpread("imp", "s02", rev, sess, body("spread", s)); err != nil {
		t.Fatal(err)
	}
	if string(readFile(t, p)) != string(before) {
		t.Fatalf("no-op save changed the file")
	}
	// Delete the first: the second keeps its shape; its id is written.
	s["elements"] = els[1:]
	if _, err := m.SaveSpread("imp", "s02", rev, sess, body("spread", s)); err != nil {
		t.Fatalf("delete the first id-less x- item: %v", err)
	}
	got := string(readFile(t, p))
	if strings.Contains(got, "star") || !strings.Contains(got, "shape: circle") || !strings.Contains(got, "id: "+id1) {
		t.Fatalf("after delete:\n%s", got)
	}
	_, s2 := getSpread(t, m, "imp", "s02")
	if e := s2["elements"].([]any); len(e) != 1 || e[0].(map[string]any)["id"] != id1 {
		t.Fatalf("read back: %v", e)
	}
}

// A file with a second YAML document is a YAML error, never silently cut
// down to its first document by a save (review F5).
func TestSecondYAMLDocumentRefused(t *testing.T) {
	root, m := reviewSetup(t)
	p := filepath.Join(root, "imp", "spreads", "s01.yaml")
	orig := readFile(t, p)
	if err := os.WriteFile(p, append(append([]byte{}, orig...), []byte("---\nnotes: keep me\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.spreadDoc("imp", "s01"); err == nil {
		doc, _ := m.spreadDoc("imp", "s01")
		if doc != nil && doc["spread"] != nil {
			t.Fatalf("a two-document file was read as a spread")
		}
	}
	sess := acquire(t, m, "imp")
	_, err := m.SaveSpread("imp", "s01", "0000000000000000", sess, []byte(`{"spread":{"type":"pages","elements":[]}}`))
	if err == nil {
		t.Fatalf("saved over a two-document file")
	}
	if !strings.Contains(string(readFile(t, p)), "keep me") {
		t.Fatalf("second document lost")
	}
}

// A paragraph made only of soft line breaks round-trips (review F11).
func TestSoftBreakOnlyRuns(t *testing.T) {
	_, m := reviewSetup(t)
	sess := acquire(t, m, "imp")
	sub, _, _ := m.Subscribe("imp", sess)
	defer m.Unsubscribe(sub)
	for _, txt := range []string{"\n", "\n\n", "Hello\n", "\nHello", "a\n\n"} {
		for _, italic := range []bool{false, true} {
			rev, s := getSpread(t, m, "imp", "s01")
			e := elementByID(t, s, "e428")
			p0 := e["text"].([]any)[0].(map[string]any)
			base := p0["runs"].([]any)[0].(map[string]any)
			r := map[string]any{}
			for k, v := range base {
				r[k] = v
			}
			r["text"] = txt
			if italic {
				r["italic"] = !(base["italic"] == true)
			}
			p0["runs"] = []any{r}
			e["text"] = []any{p0}
			if _, err := m.SaveSpread("imp", "s01", rev, sess, body("spread", s)); err != nil {
				t.Errorf("runs [%q] italic=%v: %v", txt, italic, err)
				continue
			}
			_, s2 := getSpread(t, m, "imp", "s01")
			got := elementByID(t, s2, "e428")["text"].([]any)[0].(map[string]any)["runs"].([]any)
			if len(got) != 1 || got[0].(map[string]any)["text"] != txt {
				t.Errorf("runs [%q] italic=%v read back as %v", txt, italic, got)
			}
		}
	}
}

// Temp files of an interrupted atomic write are removed when a session
// starts, once they are older than a minute (review data-F3).
func TestStaleWriteTempsRemoved(t *testing.T) {
	root, m := reviewSetup(t)
	old := filepath.Join(root, "imp", "spreads", ".pliego-123.tmp")
	fresh := filepath.Join(root, "imp", ".pliego-456.tmp")
	for _, p := range []string{old, fresh} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-5 * time.Minute)
	os.Chtimes(old, past, past)
	acquire(t, m, "imp")
	if _, err := os.Stat(old); err == nil {
		t.Errorf("stale temp file kept")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("fresh temp file removed: %v", err)
	}
}

// After Pliego is started again, a page's old session is unknown. When
// nobody holds the book the answer is session_expired (the page asks for a
// new session and saves), not "locked by another window" (review UX-2).
func TestUnknownSessionAfterRestart(t *testing.T) {
	root, m := reviewSetup(t)
	rev, s := getSpread(t, m, "imp", "s01")
	_, err := m.SaveSpread("imp", "s01", rev, "0123456789abcdef0123456789abcdef", body("spread", s))
	if errCode(err) != "session_expired" {
		t.Fatalf("unknown session on a free book: %v", err)
	}
	// Someone holds it: locked.
	m2 := newTestManager(t, root)
	acquire(t, m2, "imp")
	_, err = m.SaveSpread("imp", "s01", rev, "0123456789abcdef0123456789abcdef", body("spread", s))
	if errCode(err) != "locked" {
		t.Fatalf("unknown session on a held book: %v", err)
	}
}

// The lock of a Pliego process that no longer runs is free at once.
func TestDeadProcessLockIsFree(t *testing.T) {
	root, m := reviewSetup(t)
	dir := filepath.Join(root, "imp")
	now := time.Now().UTC()
	dead := &lockFile{Session: "dead", Client: "ffffffffffffffff", Label: "Old", Server: "gone", OSPid: 0x7ffffff0,
		Host: hostName(), Acquired: now, Heartbeat: now}
	if err := writeLock(dir, dead); err != nil {
		t.Fatal(err)
	}
	res, err := m.Acquire("imp", testClient, "Edge", false)
	if err != nil || res.Mode != "edit" {
		t.Fatalf("lock of a dead process: %v %+v", err, res)
	}
}
