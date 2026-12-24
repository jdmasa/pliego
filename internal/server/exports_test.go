package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"pliego/internal/project"
)

// exReq sends a request with the session cookie; csrf adds X-Pliego-Request.
func exReq(t *testing.T, s *Server, method, target string, body []byte, csrf bool, hdr ...string) resp {
	t.Helper()
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	req.Host = "127.0.0.1:1234"
	req.AddCookie(&http.Cookie{Name: CookieName, Value: testToken})
	if csrf {
		req.Header.Set(RequestHeader, "export")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return resp{rec, t}
}

var itoa = strconv.Itoa

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

type planResp struct {
	PlanHash string `json:"plan_hash"`
	Renders  []struct {
		N       int    `json:"n"`
		Px      [2]int `json:"px"`
		Outputs []struct {
			File string `json:"file"`
		} `json:"outputs"`
	} `json:"renders"`
	Preflight []struct {
		Code, Level string
	} `json:"preflight"`
}

func decode[T any](t *testing.T, r resp) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
		t.Fatalf("not JSON (%d): %s", r.Code, r.Body.String())
	}
	return v
}

// newExportServer serves the export test projects (testdata/export) in a
// temporary projects root.
func newExportServer(t *testing.T, mode string) *Server {
	t.Helper()
	root := t.TempDir()
	copyDir(t, "../../testdata/export", root)
	ws, err := project.NewWorkspace(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	return New(Config{Mode: mode, Workspace: ws, Token: testToken, Web: web, Logger: log.New(io.Discard, "", 0)})
}

func newServerMode(t *testing.T) *Server { return newExportServer(t, ModeServer) }

func TestExportPresetsAndApp(t *testing.T) {
	s := newServer(t, testToken)
	r := get(t, s, "/api/export-presets")
	if r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	v := r.json()
	ps, _ := v["presets"].([]any)
	if v["version"] != float64(1) || len(ps) != 7 { // 3 generic, 2 FotoPrix, 2 Hofmann
		t.Fatalf("presets %v", v)
	}
	app := get(t, s, "/api/app").json()
	ex, _ := app["export"].(map[string]any)
	if ex["open_folder"] != true || ex["max_render_px"] != float64(100000000) || ex["max_band_bytes"] != float64(67108864) {
		t.Errorf("app export %v", ex)
	}
	if ex := newServerMode(t); true {
		app := get(t, ex, "/api/app").json()
		if app["export"].(map[string]any)["open_folder"] != false {
			t.Error("open_folder in server mode")
		}
	}
	// Auth applies to the export API.
	req := httptest.NewRequest(http.MethodGet, "/api/export-presets", nil)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("no cookie: %d", rec.Code)
	}
}

func TestExportFlow(t *testing.T) {
	s := newExportServer(t, ModeDesktop)
	settings := map[string]any{"preset": "fotoprix-fotolibro-20x15", "dpi": 72, "add_blank_spreads": 3, "only": []string{"cover", "s01"}}
	base := "/api/projects/export-fl20x15"

	// CSRF: header required, foreign Origin refused.
	if r := exReq(t, s, "POST", base+"/export-plan", mustJSON(settings), false); r.Code != 403 || r.errCode() != "forbidden" {
		t.Fatalf("plan without header: %d", r.Code)
	}
	if r := exReq(t, s, "POST", base+"/export-plan", mustJSON(settings), true, "Origin", "http://evil.example"); r.Code != 403 {
		t.Fatalf("plan cross-origin: %d", r.Code)
	}
	if r := exReq(t, s, "POST", base+"/export-plan", []byte(`{"preset":"generic-bleed","dpi":5}`), true); r.Code != 400 || r.errCode() != "bad_request" {
		t.Fatalf("bad settings: %d %s", r.Code, r.Body)
	}
	if r := exReq(t, s, "POST", "/api/projects/..%2Fetc/export-plan", mustJSON(settings), true); r.Code != 400 && r.Code != 404 {
		t.Fatalf("bad pid: %d", r.Code)
	}
	r := exReq(t, s, "POST", base+"/export-plan", mustJSON(settings), true, "Origin", "http://127.0.0.1:1234")
	if r.Code != 200 {
		t.Fatalf("plan: %d %s", r.Code, r.Body)
	}
	plan := decode[planResp](t, r)
	if len(plan.Renders) != 2 || plan.Renders[0].Px != [2]int{1205, 434} || plan.Renders[1].Outputs[0].File != "01_s01.png" {
		t.Fatalf("plan renders %+v", plan.Renders)
	}

	create := func(hash string, confirmed bool) resp {
		return exReq(t, s, "POST", base+"/exports", mustJSON(map[string]any{"settings": settings, "plan_hash": hash, "confirmed": confirmed}), true)
	}
	if r := create("0000000000000000", true); r.Code != 409 || r.errCode() != "plan_changed" {
		t.Fatalf("stale hash: %d %s", r.Code, r.Body)
	}
	if r := create(plan.PlanHash, false); r.Code != 422 || r.errCode() != "not_confirmed" {
		t.Fatalf("not confirmed: %d %s", r.Code, r.Body)
	}
	r = create(plan.PlanHash, true)
	if r.Code != 202 {
		t.Fatalf("create: %d %s", r.Code, r.Body)
	}
	var created struct {
		Job struct {
			Job   string `json:"job"`
			State string `json:"state"`
		} `json:"job"`
	}
	json.Unmarshal(r.Body.Bytes(), &created)
	job := created.Job.Job
	if len(job) != 32 || created.Job.State != "rendering" {
		t.Fatalf("job %+v", created)
	}
	if r := create(plan.PlanHash, true); r.Code != 409 || r.errCode() != "busy" {
		t.Fatalf("second job: %d", r.Code)
	}
	jurl := "/api/exports/" + job

	// Rows.
	for n, rd := range plan.Renders {
		w, h := rd.Px[0], rd.Px[1]
		data := bytes.Repeat([]byte{200, 100, 50, 255}, w*h)
		if r := exReq(t, s, "PUT", jurl+"/renders/"+itoa(n)+"/rows?y=0&h=10", data[:w*10*4], false); r.Code != 403 {
			t.Fatalf("rows without header: %d", r.Code)
		}
		if r := exReq(t, s, "PUT", jurl+"/renders/"+itoa(n)+"/rows?y=0&h=10", data[:w*10*4-4], true); r.Code != 400 || r.errCode() != "wrong_size" {
			t.Fatalf("wrong size: %d %s", r.Code, r.Body)
		}
		if r := exReq(t, s, "PUT", jurl+"/renders/"+itoa(n)+"/rows?y=20&h=10", data[:w*10*4], true); r.Code != 409 || r.errCode() != "out_of_order" {
			t.Fatalf("out of order: %d %s", r.Code, r.Body)
		}
		if r := exReq(t, s, "POST", jurl+"/renders/"+itoa(n)+"/done", nil, true); r.Code != 409 {
			t.Fatalf("done early: %d", r.Code)
		}
		for y := 0; y < h; y += 256 {
			bh := min(256, h-y)
			if r := exReq(t, s, "PUT", jurl+"/renders/"+itoa(n)+"/rows?y="+itoa(y)+"&h="+itoa(bh), data[y*w*4:(y+bh)*w*4], true); r.Code != 204 {
				t.Fatalf("rows %d: %d %s", y, r.Code, r.Body)
			}
		}
		// exact repeat is ignored
		if r := exReq(t, s, "PUT", jurl+"/renders/"+itoa(n)+"/rows?y=0&h=10", data[:w*10*4], true); r.Code != 204 {
			t.Fatalf("repeat: %d %s", r.Code, r.Body)
		}
		st := get(t, s, jurl).json()
		if st["state"] != "rendering" {
			t.Fatalf("status %v", st)
		}
		r := exReq(t, s, "POST", jurl+"/renders/"+itoa(n)+"/done", nil, true)
		if r.Code != 200 {
			t.Fatalf("done: %d %s", r.Code, r.Body)
		}
		out, _ := r.json()["outputs"].([]any)
		if len(out) != 1 {
			t.Fatalf("outputs %v", out)
		}
	}
	r = exReq(t, s, "POST", jurl+"/finish", nil, true)
	if r.Code != 200 {
		t.Fatalf("finish: %d %s", r.Code, r.Body)
	}
	st := r.json()
	folder, _ := st["folder"].(string)
	path, _ := st["path"].(string)
	if st["state"] != "done" || folder == "" || !strings.HasSuffix(filepath.ToSlash(path), "/exports/"+folder) {
		t.Fatalf("finished %v", st)
	}
	for _, f := range []string{"00_cover.png", "01_s01.png", "export.yaml"} {
		if _, err := os.Stat(filepath.Join(path, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	// Rows after finish are refused.
	if r := exReq(t, s, "PUT", jurl+"/renders/0/rows?y=0&h=1", make([]byte, 1205*4), true); r.Code != 204 && r.Code != 409 {
		t.Errorf("rows after finish: %d", r.Code)
	}

	// List, ZIP, open.
	l := get(t, s, base+"/exports").json()
	ex, _ := l["exports"].([]any)
	if len(ex) != 1 || ex[0].(map[string]any)["name"] != folder {
		t.Fatalf("list %v", l)
	}
	z := get(t, s, base+"/exports/"+folder+"/zip")
	if z.Code != 200 || z.Header().Get("Content-Type") != "application/zip" ||
		!strings.Contains(z.Header().Get("Content-Disposition"), `filename="export-fl20x15-`+folder+`.zip"`) {
		t.Fatalf("zip %d %v", z.Code, z.Header())
	}
	zr, err := zip.NewReader(bytes.NewReader(z.Body.Bytes()), int64(z.Body.Len()))
	if err != nil || len(zr.File) != 3 || zr.File[2].Name != "export.yaml" {
		t.Fatalf("zip content: %v", err)
	}
	for _, bad := range []string{"..", "..%2F..%2Fbook.yaml", ".tmp-x", "20261216-183005-NOPE", "nothing"} {
		if r := get(t, s, base+"/exports/"+bad+"/zip"); r.Code != 404 && r.Code != 400 && r.Code != 301 {
			t.Errorf("zip %q: %d", bad, r.Code)
		}
	}
	var opened string
	orig := openFolder
	openFolder = func(p string) error { opened = p; return nil }
	defer func() { openFolder = orig }()
	if r := exReq(t, s, "POST", base+"/exports/"+folder+"/open", nil, false); r.Code != 403 {
		t.Errorf("open without header: %d", r.Code)
	}
	if r := exReq(t, s, "POST", base+"/exports/"+folder+"/open", nil, true); r.Code != 204 || opened != path {
		t.Errorf("open: %d %q vs %q", r.Code, opened, path)
	}
	if r := exReq(t, s, "POST", base+"/exports/..%2F..%2F/open", nil, true); r.Code != 404 && r.Code != 400 {
		t.Errorf("open traversal: %d", r.Code)
	}
	// Delete of a finished job forgets it but keeps the files.
	if r := exReq(t, s, "DELETE", jurl, nil, true); r.Code != 200 {
		t.Errorf("delete: %d", r.Code)
	}
	if r := get(t, s, jurl); r.Code != 404 {
		t.Errorf("forgotten job: %d", r.Code)
	}
	if _, err := os.Stat(filepath.Join(path, "00_cover.png")); err != nil {
		t.Error("files deleted")
	}
	if r := get(t, s, "/api/exports/notajob"); r.Code != 404 {
		t.Errorf("bad job id: %d", r.Code)
	}
}

func TestExportCancel(t *testing.T) {
	s := newExportServer(t, ModeDesktop)
	settings := map[string]any{"preset": "generic-bleed", "dpi": 72, "only": []string{"s01"}}
	base := "/api/projects/export-pb19"
	plan := decode[planResp](t, exReq(t, s, "POST", base+"/export-plan", mustJSON(settings), true))
	r := exReq(t, s, "POST", base+"/exports", mustJSON(map[string]any{"settings": settings, "plan_hash": plan.PlanHash, "confirmed": true}), true)
	if r.Code != 202 {
		t.Fatalf("create %d %s", r.Code, r.Body)
	}
	job := r.json()["job"].(map[string]any)["job"].(string)
	w := plan.Renders[0].Px[0]
	if r := exReq(t, s, "PUT", "/api/exports/"+job+"/renders/0/rows?y=0&h=4", make([]byte, w*16), true); r.Code != 204 {
		t.Fatalf("rows %d %s", r.Code, r.Body)
	}
	if r := exReq(t, s, "DELETE", "/api/exports/"+job, nil, false); r.Code != 403 {
		t.Errorf("delete without header: %d", r.Code)
	}
	r = exReq(t, s, "DELETE", "/api/exports/"+job, nil, true)
	if r.Code != 200 || r.json()["state"] != "canceled" {
		t.Fatalf("cancel %d %s", r.Code, r.Body)
	}
	dir, _ := s.cfg.Workspace.ProjectDir("export-pb19")
	ents, _ := os.ReadDir(filepath.Join(dir, "exports"))
	if len(ents) != 0 {
		t.Errorf("exports folder not empty after cancel: %v", ents)
	}
	if r := exReq(t, s, "PUT", "/api/exports/"+job+"/renders/0/rows?y=4&h=4", make([]byte, w*16), true); r.Code != 410 || r.errCode() != "gone" {
		t.Errorf("rows after cancel: %d", r.Code)
	}
	if r := exReq(t, s, "PUT", "/api/exports/"+job+"/renders/0/rows?y=0&h=4", make([]byte, 70<<20), true); r.Code != 413 {
		t.Errorf("oversized band: %d", r.Code)
	}
}

func TestExportOpenServerMode(t *testing.T) {
	s := newServerMode(t)
	called := false
	orig := openFolder
	openFolder = func(string) error { called = true; return nil }
	defer func() { openFolder = orig }()
	r := exReq(t, s, "POST", "/api/projects/export-fl20x15/exports/20261216-183005-generic-bleed/open", nil, true)
	if r.Code != 403 || r.errCode() != "forbidden" || called {
		t.Errorf("open in server mode: %d %s", r.Code, r.Body)
	}
}

func TestExportPreflightError(t *testing.T) {
	s := newExportServer(t, ModeDesktop)
	settings := map[string]any{"preset": "fotoprix-probook-21x21", "dpi": 1200}
	base := "/api/projects/export-pb19"
	plan := decode[planResp](t, exReq(t, s, "POST", base+"/export-plan", mustJSON(settings), true))
	hasErr := false
	for _, it := range plan.Preflight {
		if it.Level == "error" && it.Code == "too_large" {
			hasErr = true
		}
	}
	if !hasErr {
		t.Fatal("no too_large error")
	}
	r := exReq(t, s, "POST", base+"/exports", mustJSON(map[string]any{"settings": settings, "plan_hash": plan.PlanHash, "confirmed": true}), true)
	if r.Code != 422 || r.errCode() != "preflight_error" {
		t.Errorf("create with an error: %d %s", r.Code, r.Body)
	}
}

func TestDisplayLossless(t *testing.T) {
	s := newServer(t, testToken)
	r := get(t, s, "/api/projects/sample-20x15/display/images/beach-sunset.jpg?max=256&lossless=1")
	if r.Code != 200 || r.Header().Get("Content-Type") != "image/png" || r.Header().Get("X-Pliego-Display") != "derived" {
		t.Fatalf("lossless: %d %v", r.Code, r.Header())
	}
	r = get(t, s, "/api/projects/sample-20x15/display/images/beach-sunset.jpg?max=256")
	if r.Code != 200 || r.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("default derivative: %d %v", r.Code, r.Header())
	}
}
