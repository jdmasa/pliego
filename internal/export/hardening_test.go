package export

import (
	"bytes"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Regression tests for the M4 verification findings (job manager and plan
// robustness).

// A second job for the same book folder under another pid spelling must be
// refused, and must never delete the running job's temp folder.
func TestJobBusyBySameFolder(t *testing.T) {
	dir := copyProject(t, "export-fl20x15")
	plan := planFor(t, dir, SettingsInput{Preset: "fotoprix-fotolibro-20x15", DPI: ip(72), Only: []string{"s01"}})
	m := NewManager("0.1.0", true)
	j1, err := m.Create("export-fl20x15", plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	tmp1 := filepath.Join(dir, "exports", ".tmp-"+j1.ID())
	alias := *plan
	alias.Project = "EXPORT-FL20X15"
	alias.Dir = filepath.Join(filepath.Dir(dir), strings.ToUpper(filepath.Base(dir)))
	if _, err := os.Stat(alias.Dir); err != nil {
		t.Skip("file system is case-sensitive; the alias does not exist")
	}
	if _, err := m.Create("EXPORT-FL20X15", &alias, nil); apiCode(err) != "busy" {
		t.Fatalf("second job for the same folder: %v, want busy", err)
	}
	if _, err := os.Stat(tmp1); err != nil {
		t.Fatalf("the running job's temp folder was removed: %v", err)
	}
	sendRender(t, j1, plan.Renders[0], 64)
}

// CleanStale removes temp folders of no live job, and keeps the live ones.
func TestCleanStale(t *testing.T) {
	dir := copyProject(t, "export-fl20x15")
	plan := planFor(t, dir, SettingsInput{Preset: "fotoprix-fotolibro-20x15", DPI: ip(72), Only: []string{"s01"}})
	m := NewManager("0.1.0", true)
	j, err := m.Create("fl", plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, "exports", ".tmp-deadbeef")
	os.MkdirAll(stale, 0o755)
	os.WriteFile(filepath.Join(stale, "01_s01.png"), []byte("x"), 0o644)
	if n := m.CleanStale(dir); n != 1 {
		t.Errorf("CleanStale removed %d folders, want 1", n)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("stale temp folder kept")
	}
	if _, err := os.Stat(filepath.Join(dir, "exports", ".tmp-"+j.ID())); err != nil {
		t.Error("live temp folder removed")
	}
}

// y + h must not overflow into an "already received" repeat.
func TestPutRowsOverflow(t *testing.T) {
	dir := copyProject(t, "export-fl20x15")
	plan := planFor(t, dir, SettingsInput{Preset: "fotoprix-fotolibro-20x15", DPI: ip(72), Only: []string{"s01"}})
	j, err := NewManager("0.1.0", true).Create("fl", plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := plan.Renders[0]
	want := int64(r.Px[0] * 100 * 4)
	err = j.PutRows(0, math.MaxInt-10, 100, bytes.NewReader(make([]byte, want)), want)
	if apiCode(err) != "bad_request" {
		t.Fatalf("huge y: %v, want bad_request", err)
	}
}

// slowReader delivers its bytes only after release is closed.
type slowReader struct {
	r       io.Reader
	release chan struct{}
	once    sync.Once
	started chan struct{}
}

func (s *slowReader) Read(p []byte) (int, error) {
	s.once.Do(func() { close(s.started) })
	<-s.release
	return s.r.Read(p)
}

// Only one upload per job is read at a time: a concurrent PUT is refused
// before its band is allocated.
func TestPutRowsConcurrent(t *testing.T) {
	dir := copyProject(t, "export-fl20x15")
	plan := planFor(t, dir, SettingsInput{Preset: "fotoprix-fotolibro-20x15", DPI: ip(72), Only: []string{"s01"}})
	j, err := NewManager("0.1.0", true).Create("fl", plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := plan.Renders[0]
	n := int64(r.Px[0] * 10 * 4)
	slow := &slowReader{r: bytes.NewReader(make([]byte, n)), release: make(chan struct{}), started: make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- j.PutRows(0, 0, 10, slow, n) }()
	<-slow.started
	err = j.PutRows(0, 0, 10, bytes.NewReader(make([]byte, n)), n)
	if apiCode(err) != "out_of_order" {
		t.Errorf("concurrent upload: %v, want out_of_order", err)
	}
	close(slow.release)
	if err := <-done; err != nil {
		t.Fatalf("first upload: %v", err)
	}
	// The next band goes through once the first finished.
	if err := j.PutRows(0, 10, 10, bytes.NewReader(make([]byte, n)), n); err != nil {
		t.Fatalf("next band: %v", err)
	}
}

// A three-image cover whose spine is narrower than 1 px is an error in the
// plan (not a failed job after every row was sent).
func TestPlanEmptySpinePiece(t *testing.T) {
	a := testAnalysis(t, "export-fl20x15")
	p := mustPlan(t, a, SettingsInput{Preset: "fotoprix-fotolibro-20x15", DPI: ip(72), CoverLayout: sp("three"), SpineMM: fp(0), Only: []string{"cover"}})
	got := items(p, "empty_piece")
	if len(got) != 1 || got[0].Level != LevelError || !strings.Contains(got[0].Message, "spine") {
		t.Fatalf("empty_piece items: %+v", got)
	}
	// A normal spine is fine.
	p = mustPlan(t, a, SettingsInput{Preset: "fotoprix-fotolibro-20x15", DPI: ip(72), CoverLayout: sp("three"), Only: []string{"cover"}})
	if len(items(p, "empty_piece")) != 0 {
		t.Fatal("empty_piece for a normal spine")
	}
}

// Edited product sizes can never produce infinite or negative pixel sizes.
func TestPlanRejectsDegenerateProduct(t *testing.T) {
	a := testAnalysis(t, "export-fl20x15")
	tab, _ := Presets()
	g := clonePG(tab.Find("fotoprix-fotolibro-20x15").Product)
	g.Cover.Spine.Round = 5e-324
	_, err := BuildPlan(a, "fl", tab, SettingsInput{Preset: "fotoprix-fotolibro-20x15", Product: g})
	if _, ok := err.(*SettingsError); !ok {
		t.Fatalf("tiny spine round: %v, want a settings error", err)
	}
	g.Cover.Spine.Round = 0.1
	g.Cover.Logo.Rect[0] = math.Inf(1)
	if _, err := BuildPlan(a, "fl", tab, SettingsInput{Preset: "fotoprix-fotolibro-20x15", Product: g}); err == nil {
		t.Fatal("infinite logo rect accepted")
	}
}

// Every plan the builder returns has a hash of real content and positive sizes.
func TestPlanHashAndSizes(t *testing.T) {
	a := testAnalysis(t, "export-fl20x15")
	p := mustPlan(t, a, SettingsInput{Preset: "fotoprix-fotolibro-20x15"})
	if p.PlanHash == "" || p.PlanHash == "e3b0c44298fc1c14" {
		t.Fatalf("plan hash %q", p.PlanHash)
	}
	for _, r := range p.Renders {
		if r.Px[0] < 1 || r.Px[1] < 1 {
			t.Fatalf("render %d px %v", r.N, r.Px)
		}
	}
	_ = time.Now
}

// A photo ending at the source trim keeps the white bleed strip in fill mode:
// the finding gives its width and points to "Adapt" (O-F3). The same photo is
// 150-200 dpi in fill mode: a soft_resolution note (UX-F14).
func TestPlanEdgeStripAndSoftResolution(t *testing.T) {
	a := testAnalysis(t, "export-pb19")
	p := mustPlan(t, a, SettingsInput{Preset: "fotoprix-probook-21x21", Mapping: sp("fill"), Only: []string{"s03"}})
	var edge, soft *PreflightItem
	for i, it := range p.Preflight {
		if it.Element != nil && *it.Element == "e610" {
			switch it.Code {
			case "edge_in_safety_band":
				edge = &p.Preflight[i]
			case "soft_resolution":
				soft = &p.Preflight[i]
			}
		}
	}
	if edge == nil || !strings.Contains(edge.Message, "3.26 mm from the page edge") || !strings.Contains(edge.Message, "white strip of up to 3.26 mm") || !strings.Contains(edge.Message, "“Adapt”") {
		t.Fatalf("edge item: %+v", edge)
	}
	if soft == nil || soft.Level != LevelInfo || soft.Value.(int) < 150 || soft.Value.(int) >= 200 {
		t.Fatalf("soft_resolution: %+v", soft)
	}
	// In adapt the photo grows to the edge: no edge item, no Adapt hint needed.
	p = mustPlan(t, a, SettingsInput{Preset: "fotoprix-probook-21x21", Mapping: sp("adapt"), Only: []string{"s03"}})
	for _, it := range p.Preflight {
		if it.Code == "edge_in_safety_band" && it.Element != nil && *it.Element == "e610" {
			t.Fatalf("adapt: %+v", it)
		}
	}
}

// The missing-font message says how to fix it and never names the bundled
// fallback font as if it were a choice (UX-F12a).
func TestMissingFontMessage(t *testing.T) {
	m := missingFontMessage("Komika Text", "Go")
	if !strings.Contains(m, "Pliego's standard font") || !strings.Contains(m, "install “Komika Text”") || !strings.Contains(m, "press Check again") {
		t.Fatal(m)
	}
	if m := missingFontMessage("Helvetica", "Arial"); !strings.Contains(m, "printed with “Arial”") {
		t.Fatal(m)
	}
}

// Provider presets label each image by its place in the product, counting
// the added blank double pages (UX-F3).
func TestPlanTargetLabels(t *testing.T) {
	a := testAnalysis(t, "export-fl20x15")
	p := mustPlan(t, a, SettingsInput{Preset: "fotoprix-fotolibro-20x15", AddBlankSpreads: ip(3)})
	got := map[string]string{}
	for _, r := range p.Renders {
		got[r.Outputs[0].File] = r.TargetLabel
	}
	if got["00_cover.png"] != "Cover" || got["01_s01.png"] != "Double page 1 (pages 1-2)" || got["11_blank-1.png"] != "Double page 11 (pages 21-22)" {
		t.Fatalf("labels: %v", got)
	}
}
