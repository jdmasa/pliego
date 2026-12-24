package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Regression tests for the M4 verification findings (HTTP side).

// The same book under another letter case is the same book: a second export
// is busy and the first one's temp folder survives (R-F1).
func TestExportBusyPidCase(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("case-insensitive file system needed")
	}
	s := newExportServer(t, ModeDesktop)
	settings := map[string]any{"preset": "generic-bleed", "dpi": 72, "only": []string{"s01"}}
	start := func(pid string) resp {
		base := "/api/projects/" + pid
		plan := decode[planResp](t, exReq(t, s, "POST", base+"/export-plan", mustJSON(settings), true))
		return exReq(t, s, "POST", base+"/exports", mustJSON(map[string]any{"settings": settings, "plan_hash": plan.PlanHash, "confirmed": true}), true)
	}
	r := start("export-pb19")
	if r.Code != 202 {
		t.Fatalf("first: %d %s", r.Code, r.Body)
	}
	job := r.json()["job"].(map[string]any)["job"].(string)
	dir, _ := s.cfg.Workspace.ProjectDir("export-pb19")
	tmp := filepath.Join(dir, "exports", ".tmp-"+job)
	r2 := start("EXPORT-PB19")
	if r2.Code != 409 || r2.errCode() != "busy" {
		t.Fatalf("second under another case: %d %s", r2.Code, r2.Body)
	}
	if _, err := os.Stat(tmp); err != nil {
		t.Fatalf("first job's temp folder removed: %v", err)
	}
}

// Degenerate edited product sizes are a 400, never an empty 200/202 (R-F4).
func TestExportDegenerateProduct(t *testing.T) {
	s := newExportServer(t, ModeDesktop)
	presets := get(t, s, "/api/export-presets").json()["presets"].([]any)
	var product map[string]any
	for _, p := range presets {
		if pm := p.(map[string]any); pm["id"] == "fotoprix-fotolibro-20x15" {
			product = pm["product"].(map[string]any)
		}
	}
	product["cover"].(map[string]any)["spine"].(map[string]any)["round"] = 5e-324
	settings := map[string]any{"preset": "fotoprix-fotolibro-20x15", "product": product}
	r := exReq(t, s, "POST", "/api/projects/export-fl20x15/export-plan", mustJSON(settings), true)
	if r.Code != 400 || r.errCode() != "bad_request" {
		t.Fatalf("tiny spine round: %d %q", r.Code, r.Body.String())
	}
	r = exReq(t, s, "POST", "/api/projects/export-fl20x15/exports", mustJSON(map[string]any{"settings": settings, "plan_hash": "e3b0c44298fc1c14", "confirmed": true}), true)
	if r.Code != 400 {
		t.Fatalf("create with tiny spine round: %d %q", r.Code, r.Body.String())
	}
	// The book is not blocked afterwards.
	ok := map[string]any{"preset": "generic-bleed", "dpi": 72, "only": []string{"s01"}}
	plan := decode[planResp](t, exReq(t, s, "POST", "/api/projects/export-fl20x15/export-plan", mustJSON(ok), true))
	if r := exReq(t, s, "POST", "/api/projects/export-fl20x15/exports", mustJSON(map[string]any{"settings": ok, "plan_hash": plan.PlanHash, "confirmed": true}), true); r.Code != 202 {
		t.Fatalf("normal export afterwards: %d %s", r.Code, r.Body)
	}
}

// A zero-width spine piece is a preflight error, so no job starts (R-F3).
func TestExportZeroSpinePiece(t *testing.T) {
	s := newExportServer(t, ModeDesktop)
	settings := map[string]any{"preset": "fotoprix-fotolibro-20x15", "dpi": 72, "cover_layout": "three", "spine_mm": 0, "only": []string{"cover"}}
	base := "/api/projects/export-fl20x15"
	plan := decode[planResp](t, exReq(t, s, "POST", base+"/export-plan", mustJSON(settings), true))
	found := false
	for _, it := range plan.Preflight {
		if it.Code == "empty_piece" && it.Level == "error" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no empty_piece error: %+v", plan.Preflight)
	}
	r := exReq(t, s, "POST", base+"/exports", mustJSON(map[string]any{"settings": settings, "plan_hash": plan.PlanHash, "confirmed": true}), true)
	if r.Code != 422 || r.errCode() != "preflight_error" {
		t.Fatalf("create: %d %s", r.Code, r.Body)
	}
}

// Browser findings are recorded in export.yaml; withdrawn box-based items
// are not; invalid findings are refused. Earlier exports can be deleted, and
// leftover temp folders disappear when the list is read.
func TestExportBrowserFindingsAndDelete(t *testing.T) {
	s := newExportServer(t, ModeDesktop)
	base := "/api/projects/export-fl20x15"
	settings := map[string]any{"preset": "fotoprix-fotolibro-20x15", "dpi": 72, "cover_layout": "three", "only": []string{"cover"}}
	var plan struct {
		PlanHash string `json:"plan_hash"`
		Renders  []struct {
			Px [2]int `json:"px"`
		} `json:"renders"`
		Preflight []struct {
			Code    string  `json:"code"`
			Level   string  `json:"level"`
			Render  *int    `json:"render"`
			Element *string `json:"element"`
		} `json:"preflight"`
	}
	r := exReq(t, s, "POST", base+"/export-plan", mustJSON(settings), true)
	if err := json.Unmarshal(r.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	var dismissed []map[string]any
	for _, it := range plan.Preflight {
		if it.Code == "split_by_cut" && it.Element != nil {
			dismissed = append(dismissed, map[string]any{"code": it.Code, "render": it.Render, "element": *it.Element})
		}
	}
	if len(dismissed) == 0 {
		t.Fatal("test book has no split_by_cut item")
	}
	zero := 0
	overflow := map[string]any{"code": "text_overflow", "level": "warning", "render": zero, "element": "e425", "where": "Cover",
		"message": "The text “X” on Cover does not fit in its box."}
	create := func(browser map[string]any, confirmed bool) resp {
		return exReq(t, s, "POST", base+"/exports", mustJSON(map[string]any{"settings": settings, "plan_hash": plan.PlanHash, "confirmed": confirmed, "browser": browser}), true)
	}
	// Withdrawing a warning is refused.
	if r := create(map[string]any{"dismissed": []map[string]any{{"code": "logo_zone", "render": 0, "element": "e425"}}}, true); r.Code != 400 {
		t.Fatalf("dismissing logo_zone: %d %s", r.Code, r.Body)
	}
	// A browser warning needs the confirmation.
	if r := create(map[string]any{"items": []any{overflow}}, false); r.Code != 422 || r.errCode() != "not_confirmed" {
		t.Fatalf("browser warning without confirmation: %d %s", r.Code, r.Body)
	}
	r = create(map[string]any{"items": []any{overflow}, "dismissed": dismissed}, true)
	if r.Code != 202 {
		t.Fatalf("create: %d %s", r.Code, r.Body)
	}
	job := r.json()["job"].(map[string]any)["job"].(string)
	w, h := plan.Renders[0].Px[0], plan.Renders[0].Px[1]
	if r := exReq(t, s, "PUT", "/api/exports/"+job+"/renders/0/rows?y=0&h="+itoa(h), make([]byte, w*h*4), true); r.Code != 204 {
		t.Fatalf("rows: %d %s", r.Code, r.Body)
	}
	if r := exReq(t, s, "POST", "/api/exports/"+job+"/renders/0/done", nil, true); r.Code != 200 {
		t.Fatalf("done: %d %s", r.Code, r.Body)
	}
	fin := exReq(t, s, "POST", "/api/exports/"+job+"/finish", nil, true)
	if fin.Code != 200 {
		t.Fatalf("finish: %d %s", fin.Code, fin.Body)
	}
	folder := fin.json()["folder"].(string)
	dir, _ := s.cfg.Workspace.ProjectDir("export-fl20x15")
	y, err := os.ReadFile(filepath.Join(dir, "exports", folder, "export.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	ys := string(y)
	if !strings.Contains(ys, "code: text_overflow") || !strings.Contains(ys, "source: browser") || strings.Contains(ys, "split_by_cut") {
		t.Errorf("export.yaml preflight:\n%s", ys[strings.Index(ys, "preflight:"):])
	}
	if !strings.Contains(ys, "actual_mm:") || !strings.Contains(ys, "label: Cover") {
		t.Errorf("export.yaml lacks actual_mm or label")
	}

	// List: summary fields; a leftover temp folder is removed.
	stale := filepath.Join(dir, "exports", ".tmp-0badc0de")
	os.MkdirAll(stale, 0o755)
	list := exReq(t, s, "GET", base+"/exports", nil, false).json()["exports"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["cover_layout"] != "three" {
		t.Fatalf("list: %v", list)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("stale temp folder kept by the list")
	}

	// Delete: header required, unknown names 404, then gone.
	if r := exReq(t, s, "DELETE", base+"/exports/"+folder, nil, false); r.Code != 403 {
		t.Errorf("delete without header: %d", r.Code)
	}
	if r := exReq(t, s, "DELETE", base+"/exports/..%2F..%2Fbook.yaml", nil, true); r.Code != 404 && r.Code != 400 {
		t.Errorf("delete traversal: %d", r.Code)
	}
	if r := exReq(t, s, "DELETE", base+"/exports/"+folder, nil, true); r.Code != 204 {
		t.Fatalf("delete: %d %s", r.Code, r.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, "exports", folder)); !os.IsNotExist(err) {
		t.Error("export folder still there")
	}
	if _, err := os.Stat(filepath.Join(dir, "book.yaml")); err != nil {
		t.Error("book.yaml removed")
	}
	if r := exReq(t, s, "DELETE", base+"/exports/"+folder, nil, true); r.Code != 404 {
		t.Errorf("delete again: %d", r.Code)
	}
}

// Leftover temp folders are removed when the server starts (R-F8).
func TestExportStaleAtStart(t *testing.T) {
	s := newExportServer(t, ModeDesktop)
	dir, _ := s.cfg.Workspace.ProjectDir("export-pb19")
	stale := filepath.Join(dir, "exports", ".tmp-feedface")
	os.MkdirAll(stale, 0o755)
	s2 := New(s.cfg)
	_ = s2
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("stale temp folder kept at start")
	}
}
