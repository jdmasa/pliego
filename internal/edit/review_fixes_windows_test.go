package edit

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A spread file held open by another program for a moment (an antivirus, a
// cloud sync): the save waits for the rename instead of failing (review F9).
func TestSaveWhileFileHeldOpen(t *testing.T) {
	root, m := reviewSetup(t)
	sess := acquire(t, m, "imp")
	rev, s := getSpread(t, m, "imp", "s01")
	elementByID(t, s, "e176")["x"] = 41
	p := filepath.Join(root, "imp", "spreads", "s01.yaml")
	f, err := os.Open(p) // no FILE_SHARE_DELETE: a rename onto it fails while open
	if err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(120 * time.Millisecond); f.Close() }()
	if _, err := m.SaveSpread("imp", "s01", rev, sess, body("spread", s)); err != nil {
		t.Fatalf("save while the file was open for a moment: %v", err)
	}
}

// A spread file another program holds without any sharing can't be read: the
// answer is a retryable io error, not a conflict without a revision (review
// data-F1).
func TestSaveUnreadableFileIsIO(t *testing.T) {
	root, m := reviewSetup(t)
	sess := acquire(t, m, "imp")
	rev, s := getSpread(t, m, "imp", "s01")
	elementByID(t, s, "e176")["x"] = 42
	p := filepath.Join(root, "imp", "spreads", "s01.yaml")
	name, _ := syscall.UTF16PtrFromString(p)
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.SaveSpread("imp", "s01", rev, sess, body("spread", s))
	syscall.CloseHandle(h)
	var code string
	var status int
	if ee, ok := err.(*Error); ok {
		code, status = ee.Code, ee.Status
	}
	if code != "io" || status < 500 {
		t.Fatalf("held file: %v (code %q status %d)", err, code, status)
	}
	if _, err := m.SaveSpread("imp", "s01", rev, sess, body("spread", s)); err != nil {
		t.Fatalf("save after the file was free again: %v", err)
	}
}
