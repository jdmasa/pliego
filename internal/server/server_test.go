package server

import (
	"encoding/json"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"pliego/internal/project"
)

const testToken = "test-token-0123456789abcdef"

// copyDir copies the test projects so that derived images (.cache/) are not
// written into the repository.
func copyDir(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() && d.Name() == ".cache" {
			return fs.SkipDir
		}
		out := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(out, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

var web = fstest.MapFS{
	"index.html":  {Data: []byte("<!doctype html><title>Pliego test UI</title>")},
	"js/main.js":  {Data: []byte("console.log('main');")},
	"css/app.css": {Data: []byte("body{}")},
	"img/a.svg":   {Data: []byte("<svg/>")},
	"test/t.js":   {Data: []byte("// not served")},
	"dev/mock.js": {Data: []byte("// not served")},
}

func newServer(t *testing.T, token string, hosts ...string) *Server {
	t.Helper()
	root := t.TempDir()
	copyDir(t, "../../testdata/projects", root)
	ws, err := project.NewWorkspace(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	return New(Config{Mode: ModeDesktop, Workspace: ws, Token: token, AllowedHosts: hosts, Web: web,
		Logger: log.New(io.Discard, "", 0)})
}

type resp struct {
	*httptest.ResponseRecorder
	t *testing.T
}

func (r resp) json() map[string]any {
	r.t.Helper()
	var v map[string]any
	if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
		r.t.Fatalf("not JSON (%d): %s", r.Code, r.Body.String())
	}
	return v
}

func (r resp) errCode() string {
	e, _ := r.json()["error"].(map[string]any)
	s, _ := e["code"].(string)
	return s
}

// get requests target (a raw, already-escaped path) with the session cookie.
func get(t *testing.T, s *Server, target string, hdr ...string) resp {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Host = "127.0.0.1:1234"
	req.AddCookie(&http.Cookie{Name: CookieName, Value: testToken})
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return resp{rec, t}
}

func TestAuth(t *testing.T) {
	s := newServer(t, testToken)

	// No cookie: 401 with a JSON error.
	req := httptest.NewRequest(http.MethodGet, "/api/app", nil)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if r := (resp{rec, t}); r.Code != http.StatusUnauthorized || r.errCode() != "unauthorized" {
		t.Errorf("no cookie: %d %s", r.Code, r.Body)
	}
	for _, p := range []string{"/api/projects", "/api/projects/sample-20x15", "/api/projects/sample-20x15/files/images/beach-sunset.jpg", "/api/nope"} {
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without cookie: %d", p, rec.Code)
		}
	}

	// Wrong cookie and wrong bearer.
	req = httptest.NewRequest(http.MethodGet, "/api/app", nil)
	req.AddCookie(&http.Cookie{Name: CookieName, Value: testToken + "x"})
	req.Header.Set("Authorization", "Bearer nope")
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong cookie: %d", rec.Code)
	}

	// Bearer token.
	req = httptest.NewRequest(http.MethodGet, "/api/app", nil)
	req.Header.Set("Authorization", "bearer "+testToken)
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("bearer: %d %s", rec.Code, rec.Body)
	}

	// Launch link with a wrong token.
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?t=wrong", nil))
	if rec.Code != http.StatusUnauthorized || len(rec.Result().Cookies()) != 0 {
		t.Errorf("wrong launch token: %d %v", rec.Code, rec.Result().Cookies())
	}

	// Launch link: sets the cookie and redirects to /.
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?t="+testToken, nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("launch link: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	cs := rec.Result().Cookies()
	if len(cs) != 1 {
		t.Fatalf("cookies = %v", cs)
	}
	c := cs[0]
	if c.Name != CookieName || c.Value != testToken || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Secure {
		t.Errorf("cookie = %+v", c)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("the launch response must not be cached")
	}
	// The cookie works.
	req = httptest.NewRequest(http.MethodGet, "/api/app", nil)
	req.AddCookie(c)
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("with cookie: %d", rec.Code)
	}
	// Behind an HTTPS proxy the cookie is Secure.
	req = httptest.NewRequest(http.MethodGet, "/?t="+testToken, nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if cs := rec.Result().Cookies(); len(cs) != 1 || !cs[0].Secure {
		t.Errorf("cookie behind https proxy: %v", cs)
	}

	// The UI itself needs no cookie, and no CORS headers are ever sent.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Origin", "http://evil.example")
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Pliego test UI") {
		t.Errorf("index: %d", rec.Code)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Error("CORS header sent")
	}
}

func TestNoTokenMeansNoAuth(t *testing.T) {
	s := newServer(t, "")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/app", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("no token configured: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?t=anything", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("launch link without a configured token must fail: %d", rec.Code)
	}
}

func TestHostCheckAndHeaders(t *testing.T) {
	s := newServer(t, testToken, "127.0.0.1:1234", "localhost:1234")
	if r := get(t, s, "/api/app"); r.Code != http.StatusOK {
		t.Errorf("allowed host: %d", r.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/app", nil)
	req.Host = "attacker.example:1234" // DNS rebinding
	req.AddCookie(&http.Cookie{Name: CookieName, Value: testToken})
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusMisdirectedRequest {
		t.Errorf("foreign Host: %d", rec.Code)
	}
	h := get(t, s, "/").Header()
	if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "DENY" || h.Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("security headers = %v", h)
	}
}

func TestPathTraversal(t *testing.T) {
	s := newServer(t, testToken)
	base := "/api/projects/sample-20x15/"
	for _, p := range []string{
		"files/..%2fbook.yaml",
		"files/..%2f..%2f..%2fgo.mod",
		"files/images%2f..%2f..%2fbroken-yaml%2fbook.yaml",
		"files/%2e%2e/%2e%2e/go.mod",
		"files/images/%2e%2e/book.yaml",
		"files/..%5c..%5cgo.mod",
		"files/images%5c..%5c..%5cgo.mod",
		"files/C:%5cWindows%5cwin.ini",
		"files/C:/Windows/win.ini",
		"files/%2fetc%2fpasswd",
		"files/images/beach-sunset.jpg%00.txt",
		"display/..%2fbook.yaml",
		"display/%2e%2e/book.yaml",
		"display/..%5cbook.yaml",
		"display/C:%5cWindows%5cwin.ini",
		"files/book.yaml",        // not under images/, assets/, fonts/ or import/
		"files/spreads/s01.yaml", // idem
		"files/.cache/display/x.jpg",
	} {
		r := get(t, s, base+p)
		if r.Code != http.StatusForbidden {
			t.Errorf("%s: %d, want 403 (%s)", p, r.Code, strings.TrimSpace(r.Body.String()))
		}
	}
	// Bad project ids never reach the file system.
	for _, p := range []string{"/api/projects/..%2f..%2fx", "/api/projects/%2e%2e", "/api/projects/..%5cx", "/api/projects/C:%5cx",
		"/api/projects/.hidden"} {
		r := get(t, s, p)
		if r.Code != http.StatusBadRequest && r.Code != http.StatusForbidden && r.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, r.Code)
		}
		if r.Code == http.StatusOK {
			t.Errorf("%s served", p)
		}
	}
	// Static files: no escape from the UI tree, and test/ and dev/ are not served.
	for _, p := range []string{"/js/..%2f..%2fgo.mod", "/js/../index.html", "/test/t.js", "/dev/mock.js", "/js/.hidden", "/go.mod"} {
		r := get(t, s, p)
		if r.Code == http.StatusOK {
			t.Errorf("%s: served (%s)", p, r.Body)
		}
	}
}

func TestSymlinkEscape(t *testing.T) {
	s := newServer(t, testToken)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.jpg"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.cfg.Workspace.Root, "sample-20x15", "images", "link")
	if err := linkDir(outside, dir); err != nil {
		t.Skipf("cannot create symlinks: %v", err)
	}
	// A symlink is refused with 403. On Windows the test may fall back to a junction, which Go does not
	// follow (filepath.EvalSymlinks fails), so the file is reported missing (404). Either way it is not served.
	r := get(t, s, "/api/projects/sample-20x15/files/images/link/secret.jpg")
	if r.Code != http.StatusForbidden && r.Code != http.StatusNotFound {
		t.Errorf("link escape: %d, want 403 (or 404 for a junction)", r.Code)
	}
}

func TestJSONEndpoints(t *testing.T) {
	s := newServer(t, testToken)

	app := get(t, s, "/api/app")
	if app.Code != http.StatusOK || !strings.HasPrefix(app.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("app: %d %s", app.Code, app.Header())
	}
	if v := app.json(); v["name"] != "pliego" || v["version"] != Version || v["mode"] != ModeDesktop || v["read_only"] != false || v["projects_root"] == nil {
		t.Errorf("app = %v", v)
	}

	list := get(t, s, "/api/projects").json()["projects"].([]any)
	if len(list) != 2 {
		t.Fatalf("projects = %v", list)
	}
	broken, sample := list[0].(map[string]any), list[1].(map[string]any)
	if broken["id"] != "broken-yaml" || broken["error"] == nil || broken["title"] != nil {
		t.Errorf("broken entry = %v", broken)
	}
	if e := broken["error"].(map[string]any); e["line"] != 4.0 || e["file"] != "book.yaml" || e["code"] != "yaml_error" {
		t.Errorf("broken error = %v", e)
	}
	if sample["id"] != "sample-20x15" || sample["title"] != "Sample 20x15" || sample["page_count"] != 4.0 || sample["cover"] != true {
		t.Errorf("sample entry = %v", sample)
	}

	pr := get(t, s, "/api/projects/sample-20x15")
	p := pr.json()
	if pr.Code != http.StatusOK || p["id"] != "sample-20x15" || p["rev"] == "" {
		t.Fatalf("project: %d %v", pr.Code, p)
	}
	book := p["book"].(map[string]any)
	if book["title"] != "Sample 20x15" || book["x-sample"] == nil {
		t.Errorf("book = %v", book)
	}
	if g := p["geometry"].(map[string]any); g["page_count"] != 4.0 || g["spine"] != 7.8 {
		t.Errorf("geometry = %v", g)
	}
	if sp := p["spreads"].([]any); len(sp) != 5 || sp[0].(map[string]any)["id"] != "cover" {
		t.Errorf("spreads = %v", sp)
	}
	if len(p["media"].([]any)) == 0 || len(p["problems"].([]any)) == 0 {
		t.Error("media and problems expected")
	}
	fontsObj := p["fonts"].(map[string]any)
	faces := fontsObj["faces"].([]any)
	if len(faces) == 0 {
		t.Fatal("no font faces")
	}

	// ETag / If-None-Match.
	etag := pr.Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	if r := get(t, s, "/api/projects/sample-20x15", "If-None-Match", etag); r.Code != http.StatusNotModified || r.Body.Len() != 0 {
		t.Errorf("If-None-Match: %d", r.Code)
	}

	// Broken book.yaml: 422 with file/line.
	b := get(t, s, "/api/projects/broken-yaml")
	if b.Code != http.StatusUnprocessableEntity || b.errCode() != "yaml_error" {
		t.Errorf("broken project: %d %s", b.Code, b.Body)
	}
	if e := b.json()["error"].(map[string]any); e["file"] != "book.yaml" || e["line"] != 4.0 {
		t.Errorf("broken project error = %v", e)
	}
	if r := get(t, s, "/api/projects/broken-yaml/spreads/s01"); r.Code != http.StatusUnprocessableEntity {
		t.Errorf("spread of a broken project: %d", r.Code)
	}

	// Spreads.
	sr := get(t, s, "/api/projects/sample-20x15/spreads/s01")
	sv := sr.json()
	if sr.Code != http.StatusOK || sv["id"] != "s01" || sv["rev"] == "" {
		t.Fatalf("spread: %d %v", sr.Code, sv)
	}
	if info := sv["info"].(map[string]any); info["label"] != "Pages 1-2" {
		t.Errorf("info = %v", info)
	}
	els := sv["spread"].(map[string]any)["elements"].([]any)
	if len(els) != 4 || els[1].(map[string]any)["src"] != "images/city-grid.png" {
		t.Errorf("elements = %v", els)
	}
	if probs := sv["problems"].([]any); len(probs) == 0 {
		t.Error("s01 has a deliberate unknown key")
	}
	if r := get(t, s, "/api/projects/sample-20x15/spreads/nope"); r.Code != http.StatusNotFound || r.errCode() != "not_found" {
		t.Errorf("unknown spread: %d", r.Code)
	}
	if r := get(t, s, "/api/projects/sample-20x15/spreads/bad%21id"); r.Code != http.StatusBadRequest {
		t.Errorf("invalid spread id: %d", r.Code)
	}
	if r := get(t, s, "/api/projects/nope"); r.Code != http.StatusNotFound {
		t.Errorf("unknown project: %d", r.Code)
	}
	if r := get(t, s, "/api/whatever"); r.Code != http.StatusNotFound || r.errCode() != "not_found" {
		t.Errorf("unknown endpoint: %d %s", r.Code, r.Body)
	}

	// Fonts.
	id := faces[0].(map[string]any)["id"].(string)
	if r := get(t, s, "/api/projects/sample-20x15/fonts/"+id); r.Code != http.StatusOK || !strings.HasPrefix(r.Header().Get("Content-Type"), "font/") {
		t.Errorf("font %s: %d %s", id, r.Code, r.Header().Get("Content-Type"))
	}
	for _, bad := range []string{"000000000000", "zz", "..%2f..%2fx"} {
		if r := get(t, s, "/api/projects/sample-20x15/fonts/"+bad); r.Code != http.StatusNotFound {
			t.Errorf("font %s: %d", bad, r.Code)
		}
	}
}

func TestFilesAndDisplay(t *testing.T) {
	s := newServer(t, testToken)
	f := get(t, s, "/api/projects/sample-20x15/files/images/beach-sunset.jpg")
	if f.Code != http.StatusOK || f.Header().Get("Content-Type") != "image/jpeg" || f.Header().Get("ETag") == "" {
		t.Fatalf("file: %d %v", f.Code, f.Header())
	}
	if csp := f.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
		t.Errorf("CSP = %q", csp)
	}
	orig, _ := os.ReadFile("../../testdata/projects/sample-20x15/images/beach-sunset.jpg")
	if f.Body.Len() != len(orig) {
		t.Errorf("file bytes = %d, want %d", f.Body.Len(), len(orig))
	}
	if r := get(t, s, "/api/projects/sample-20x15/files/images/beach-sunset.jpg", "If-None-Match", f.Header().Get("ETag")); r.Code != http.StatusNotModified {
		t.Errorf("file If-None-Match: %d", r.Code)
	}
	if r := get(t, s, "/api/projects/sample-20x15/files/images/missing.jpg"); r.Code != http.StatusNotFound {
		t.Errorf("missing file: %d", r.Code)
	}

	// A TIFF is not browser-native: /display derives a smaller PNG/JPEG.
	d := get(t, s, "/api/projects/sample-20x15/display/images/mountain.tif?max=256")
	if d.Code != http.StatusOK || d.Header().Get("X-Pliego-Display") != "derived" {
		t.Fatalf("display tif: %d %v %s", d.Code, d.Header(), d.Body)
	}
	if ct := d.Header().Get("Content-Type"); ct != "image/jpeg" && ct != "image/png" {
		t.Errorf("display content type = %q", ct)
	}
	if d.Header().Get("X-Pliego-Width") == "" {
		t.Error("X-Pliego-Width missing")
	}
	// A small JPEG with no orientation is served as is.
	o := get(t, s, "/api/projects/sample-20x15/display/images/lowres-snapshot.jpg")
	if o.Code != http.StatusOK || o.Header().Get("X-Pliego-Display") != "original" {
		t.Errorf("display original: %d %v", o.Code, o.Header())
	}
	if r := get(t, s, "/api/projects/sample-20x15/display/images/beach-sunset.jpg?max=-1"); r.Code != http.StatusBadRequest {
		t.Errorf("bad max: %d", r.Code)
	}
}

func TestStaticFiles(t *testing.T) {
	s := newServer(t, testToken)
	js := get(t, s, "/js/main.js")
	if js.Code != http.StatusOK || js.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Errorf("js: %d %q", js.Code, js.Header().Get("Content-Type"))
	}
	if r := get(t, s, "/js/main.js", "If-None-Match", js.Header().Get("ETag")); r.Code != http.StatusNotModified {
		t.Errorf("js If-None-Match: %d", r.Code)
	}
	if r := get(t, s, "/css/app.css"); r.Code != http.StatusOK || !strings.HasPrefix(r.Header().Get("Content-Type"), "text/css") {
		t.Errorf("css: %d", r.Code)
	}
	if r := get(t, s, "/js/missing.js"); r.Code != http.StatusNotFound {
		t.Errorf("missing js: %d", r.Code)
	}
	// --dev-web also serves the browser checks (web/test/) and the mock API (web/dev/).
	devWeb := fstest.MapFS{}
	for k, v := range web {
		devWeb[k] = v
	}
	devWeb["test/index.html"] = &fstest.MapFile{Data: []byte("<title>checks</title>")}
	dev := New(Config{Mode: ModeDesktop, Workspace: s.cfg.Workspace, Token: testToken, Web: devWeb, WebDev: true,
		Logger: log.New(io.Discard, "", 0)})
	for p, want := range map[string]string{"/test/": "<title>checks</title>", "/test/t.js": "// not served", "/dev/mock.js": "// not served"} {
		if r := get(t, dev, p); r.Code != http.StatusOK || r.Body.String() != want {
			t.Errorf("dev-web %s: %d %q", p, r.Code, r.Body)
		}
	}
	if r := get(t, dev, "/test/..%2f..%2fgo.mod"); r.Code == http.StatusOK {
		t.Errorf("dev-web traversal served: %s", r.Body)
	}

	// Without UI files the index explains that the UI is missing.
	ws := s.cfg.Workspace
	bare := New(Config{Mode: ModeServer, Workspace: ws, Logger: log.New(io.Discard, "", 0)})
	rec := httptest.NewRecorder()
	bare.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "not part of this build") {
		t.Errorf("fallback index: %d %s", rec.Code, rec.Body)
	}
	// Server mode does not reveal the projects root.
	rec = httptest.NewRecorder()
	bare.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/app", nil))
	var v map[string]any
	json.Unmarshal(rec.Body.Bytes(), &v)
	if v["projects_root"] != nil || v["mode"] != ModeServer {
		t.Errorf("server mode app = %v", v)
	}
}

func TestSafeContentType(t *testing.T) {
	cases := []struct {
		name     string
		head     string
		ctype    string
		download bool
	}{
		{"a.jpg", "", "image/jpeg", false},
		{"a.svg", "<svg/>", "image/svg+xml", false},
		{"a.html", "<html>", "application/octet-stream", true},
		{"a.bin", "<!DOCTYPE html><html>", "application/octet-stream", true},
		{"a.js", "", "application/octet-stream", true},
		{"a.xml", "<?xml version='1.0'?>", "application/octet-stream", true},
		{"a.ttf", "", "font/ttf", false},
	}
	for _, c := range cases {
		ct, dl := safeContentType(c.name, []byte(c.head))
		if ct != c.ctype || dl != c.download {
			t.Errorf("safeContentType(%q) = %q %v, want %q %v", c.name, ct, dl, c.ctype, c.download)
		}
	}
}

func TestPanicRecovery(t *testing.T) {
	s := newServer(t, "")
	h := s.api(func(w http.ResponseWriter, r *http.Request) { panic("boom") })
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/api/x", nil))
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"internal"`) {
		t.Errorf("panic: %d %s", rec.Code, rec.Body)
	}
}
