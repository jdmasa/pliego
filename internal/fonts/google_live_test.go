package fonts

import (
	"context"
	"os"
	"testing"
)

// TestGoogleLive talks to the real Google Fonts; run with PLIEGO_LIVE=1 (skipped otherwise).
func TestGoogleLive(t *testing.T) {
	if os.Getenv("PLIEGO_LIVE") != "1" {
		t.Skip("set PLIEGO_LIVE=1 to ask the real Google Fonts")
	}
	g := &Google{UserAgent: "Pliego-test"}
	for fam, want := range map[string]int{"Open Sans": 4, "Lobster": 1} {
		files, err := g.Fetch(context.Background(), fam)
		if err != nil || len(files) != want {
			t.Errorf("%s: %d files, %v", fam, len(files), err)
		}
		for _, f := range files {
			t.Logf("%s: %s %d bytes", fam, f.Name, len(f.Data))
		}
	}
	if _, err := g.Fetch(context.Background(), "Definitely Not A Font Xyz"); err != ErrNotFound {
		t.Errorf("unknown family: %v", err)
	}
}

// TestSquirrelLive talks to the real Font Squirrel; run with PLIEGO_LIVE=1 (skipped otherwise).
func TestSquirrelLive(t *testing.T) {
	if os.Getenv("PLIEGO_LIVE") != "1" {
		t.Skip("set PLIEGO_LIVE=1 to ask the real Font Squirrel")
	}
	s := &Squirrel{UserAgent: "Pliego-test"}
	files, err := s.Fetch(context.Background(), "Komika Text")
	if err != nil || len(files) == 0 {
		t.Fatalf("Komika Text: %d files, %v", len(files), err)
	}
	for _, f := range files {
		t.Logf("Komika Text: %s %d bytes", f.Name, len(f.Data))
	}
	if _, err := s.Fetch(context.Background(), "Definitely Not A Font Xyz"); err != ErrNotFound {
		t.Errorf("unknown family: %v", err)
	}
}
