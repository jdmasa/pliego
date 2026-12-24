package edit

import (
	"path/filepath"
	"testing"
	"time"
)

// A take-over by another Pliego process survives the old holder's heartbeat,
// even when that heartbeat read its own lock just before the take-over and
// lands just after it (editor.md §6). Both heartbeats run every 2 ms to make
// that instant likely; before the fix this failed within a few rounds.
func TestTakeoverSurvivesHeartbeat(t *testing.T) {
	root := testRoot(t)
	dir := filepath.Join(root, "imported")
	for i := 0; i < 15; i++ {
		m1, m2 := newTestManager(t, root), newTestManager(t, root)
		for _, m := range []*Manager{m1, m2} {
			m.Heartbeat = 2 * time.Millisecond
			m.Grace = time.Hour
		}
		old := acquire(t, m1, "imported")
		time.Sleep(10 * time.Millisecond) // m1's heartbeat is writing
		res, err := m2.Acquire("imported", testClient, "Edge", true)
		if err != nil || res.Mode != "edit" {
			t.Fatalf("round %d: take over: %v %+v", i, err, res)
		}
		time.Sleep(150 * time.Millisecond)
		if lf := readLock(dir); lf == nil || lf.Session != *res.Session {
			t.Fatalf("round %d: lock lost by the new holder: %+v", i, lf)
		}
		rev, s := getSpread(t, m1, "imported", "s01")
		_, err = m1.SaveSpread("imported", "s01", rev, old, body("spread", s))
		asErr(t, err, 423, "locked")
		m1.Close()
		m2.Close()
	}
}
