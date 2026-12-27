package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pliego/internal/project"
)

// newEditServer serves the editor test books (testdata/edit) in a temporary root.
func newEditServer(t *testing.T) *Server {
	t.Helper()
	root := t.TempDir()
	copyDir(t, "../../testdata/edit", root)
	ws, err := project.NewWorkspace(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(Config{Mode: ModeDesktop, Workspace: ws, Token: testToken, Web: web, Logger: log.New(io.Discard, "", 0)})
	t.Cleanup(s.edit.Close)
	return s
}

func openSession(t *testing.T, s *Server, pid string) string {
	t.Helper()
	r := exReq(t, s, "POST", "/api/projects/"+pid+"/session", mustJSON(map[string]any{"client": "0123456789abcdef", "label": "Test"}), true)
	v := r.json()
	if r.Code != 200 || v["mode"] != "edit" {
		t.Fatalf("session: %d %s", r.Code, r.Body.String())
	}
	return v["session"].(string)
}

func spreadJSON(t *testing.T, s *Server, pid, sid string) (string, map[string]any) {
	t.Helper()
	r := get(t, s, "/api/projects/"+pid+"/spreads/"+sid)
	if r.Code != 200 {
		t.Fatalf("GET spread: %d %s", r.Code, r.Body.String())
	}
	v := r.json()
	return v["rev"].(string), v["spread"].(map[string]any)
}

func jpegBytes(t *testing.T, seed uint8) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 16, 12))
	for i := range img.Pix {
		img.Pix[i] = uint8(i) + seed
	}
	img.Set(0, 0, color.RGBA{seed, 0, 0, 255})
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func multipartBody(t *testing.T, field, name string, data []byte) ([]byte, string) {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	fw, err := w.CreateFormFile(field, name)
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(data)
	w.Close()
	return b.Bytes(), w.FormDataContentType()
}

// editEndpoints are every non-GET endpoint of the editor.
var editEndpoints = []struct{ method, path string }{
	{"POST", "/api/projects/imported/session"},
	{"DELETE", "/api/projects/imported/session/0123"},
	{"PUT", "/api/projects/imported/spreads/s01"},
	{"PUT", "/api/projects/imported/book"},
	{"POST", "/api/projects/imported/spreads"},
	{"DELETE", "/api/projects/imported/spreads/s01?rev=x"},
	{"POST", "/api/projects/imported/spreads/reorder"},
	{"POST", "/api/projects/imported/images"},
	{"POST", "/api/projects/imported/files/copy"},
	{"POST", "/api/projects/imported/masks?name=pliego-heart-64x32.png"},
	{"POST", "/api/projects/imported/overlays?name=pliego-polaroid-64x32.png"},
	{"POST", "/api/projects/imported/fonts/fetch"},
}

func TestEditAuthAndCSRF(t *testing.T) {
	s := newEditServer(t)
	for _, ep := range editEndpoints {
		// No CSRF header.
		if r := exReq(t, s, ep.method, ep.path, []byte(`{}`), false); r.Code != 403 || r.errCode() != "forbidden" {
			t.Errorf("%s %s without CSRF header: %d %s", ep.method, ep.path, r.Code, r.Body.String())
		}
		// Cross-site Origin.
		if r := exReq(t, s, ep.method, ep.path, []byte(`{}`), true, "Origin", "https://evil.example"); r.Code != 403 {
			t.Errorf("%s %s cross-site: %d", ep.method, ep.path, r.Code)
		}
		// Not signed in.
		req := httptest.NewRequest(ep.method, ep.path, strings.NewReader(`{}`))
		req.Header.Set(RequestHeader, "1")
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != 401 {
			t.Errorf("%s %s unauthenticated: %d", ep.method, ep.path, rec.Code)
		}
	}
	for _, p := range []string{"/api/events?pid=imported", "/api/fonts", "/api/projects/imported/fonts?family=Arial"} {
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if rec.Code != 401 {
			t.Errorf("GET %s unauthenticated: %d", p, rec.Code)
		}
	}
	// Writes without the session: 423.
	for _, ep := range editEndpoints[2:] {
		b := `{"spread":{"type":"pages"},"book":{},"order":[],"from":"handwritten","paths":["images/a.jpg"]}`
		if ep.path == "/api/projects/imported/spreads" {
			b = `{"count":1}`
		}
		r := exReq(t, s, ep.method, ep.path, []byte(b), true, "If-Match", "x")
		if ep.path == "/api/projects/imported/images" {
			body, ct := multipartBody(t, "file", "a.jpg", jpegBytes(t, 1))
			r = exReq(t, s, ep.method, ep.path, body, true, "Content-Type", ct)
		}
		if r.Code != 423 || r.errCode() != "locked" {
			t.Errorf("%s %s without session: %d %s", ep.method, ep.path, r.Code, r.Body.String())
		}
	}
}

func TestEditFlow(t *testing.T) {
	s := newEditServer(t)
	app := get(t, s, "/api/app").json()
	if app["read_only"] != false || app["edit"].(map[string]any)["autosave_ms"] != 2000.0 {
		t.Errorf("app %+v", app)
	}
	sess := openSession(t, s, "imported")
	// A second tab is read-only.
	r := exReq(t, s, "POST", "/api/projects/imported/session", mustJSON(map[string]any{"client": "fedcba9876543210"}), true)
	if v := r.json(); v["mode"] != "read_only" || v["reason"] != "locked" || v["session"] != nil {
		t.Errorf("second tab %s", r.Body.String())
	}
	rev, sp := spreadJSON(t, s, "imported", "s01")
	put := func(rev string, sp map[string]any, hdr ...string) resp {
		h := append([]string{"If-Match", `"` + rev + `"`, SessionHeader, sess}, hdr...)
		return exReq(t, s, "PUT", "/api/projects/imported/spreads/s01", mustJSON(map[string]any{"spread": sp}), true, h...)
	}
	if r := put(rev, sp); r.Code != 200 || r.json()["changed"] != false || r.json()["rev"] != rev {
		t.Errorf("no-op: %d %s", r.Code, r.Body.String())
	}
	sp["elements"].([]any)[0].(map[string]any)["x"] = 20
	r = put(rev, sp)
	if r.Code != 200 || r.json()["changed"] != true {
		t.Fatalf("save: %d %s", r.Code, r.Body.String())
	}
	if r := put(rev, sp); r.Code != 409 || r.errCode() != "conflict" || r.json()["error"].(map[string]any)["current_rev"] == nil {
		t.Errorf("stale: %d %s", r.Code, r.Body.String())
	}
	r = exReq(t, s, "PUT", "/api/projects/imported/spreads/s01", mustJSON(map[string]any{"spread": sp}), true, SessionHeader, sess)
	if r.Code != 428 {
		t.Errorf("no If-Match: %d", r.Code)
	}
	delete(sp["elements"].([]any)[0].(map[string]any), "x-pha")
	cur, _ := spreadJSON(t, s, "imported", "s01")
	if r := put(cur, sp); r.Code != 422 || r.errCode() != "would_drop_data" {
		t.Errorf("drop: %d %s", r.Code, r.Body.String())
	}
	// Too large.
	big := bytes.Repeat([]byte("x"), 9<<20)
	if r := exReq(t, s, "PUT", "/api/projects/imported/spreads/s01", big, true, "If-Match", cur, SessionHeader, sess); r.Code != 413 {
		t.Errorf("big body: %d", r.Code)
	}

	// Double pages.
	brev := get(t, s, "/api/projects/imported").json()["rev"].(string)
	r = exReq(t, s, "POST", "/api/projects/imported/spreads", mustJSON(map[string]any{"after": nil, "count": 3}), true, "If-Match", brev, SessionHeader, sess)
	if r.Code != 201 {
		t.Fatalf("add: %d %s", r.Code, r.Body.String())
	}
	v := r.json()
	if len(v["created"].([]any)) != 3 || v["geometry"].(map[string]any)["page_count"] != 12.0 {
		t.Errorf("add answer %s", r.Body.String())
	}
	brev = v["book_rev"].(string)
	rev4, _ := spreadJSON(t, s, "imported", "s04")
	r = exReq(t, s, "DELETE", "/api/projects/imported/spreads/s04?rev="+rev4, nil, true, "If-Match", brev, SessionHeader, sess)
	if r.Code != 200 || r.json()["deleted"].(map[string]any)["trash"] == nil {
		t.Fatalf("delete: %d %s", r.Code, r.Body.String())
	}
	brev = r.json()["book_rev"].(string)
	order := []string{"cover", "endpaper-front", "s02", "s01", "s03", "s05", "s06", "endpaper-back"}
	r = exReq(t, s, "POST", "/api/projects/imported/spreads/reorder", mustJSON(map[string]any{"order": order}), true, "If-Match", brev, SessionHeader, sess)
	if r.Code != 200 {
		t.Fatalf("reorder: %d %s", r.Code, r.Body.String())
	}

	// Photos.
	img := jpegBytes(t, 3)
	body, ct := multipartBody(t, "file", "IMG_1.jpg", img)
	r = exReq(t, s, "POST", "/api/projects/imported/images", body, true, "Content-Type", ct, SessionHeader, sess)
	if r.Code != 201 || r.json()["path"] != "images/IMG_1.jpg" || r.json()["media"] == nil {
		t.Fatalf("upload: %d %s", r.Code, r.Body.String())
	}
	body, ct = multipartBody(t, "file", "copy.jpg", img)
	r = exReq(t, s, "POST", "/api/projects/imported/images", body, true, "Content-Type", ct, SessionHeader, sess)
	if r.Code != 200 || r.json()["duplicate_of"] != "images/IMG_1.jpg" {
		t.Errorf("duplicate: %d %s", r.Code, r.Body.String())
	}
	body, ct = multipartBody(t, "file", "IMG_9.HEIC", append([]byte("\x00\x00\x00\x18ftypheic"), make([]byte, 40)...))
	r = exReq(t, s, "POST", "/api/projects/imported/images", body, true, "Content-Type", ct, SessionHeader, sess)
	if r.Code != 415 || r.json()["error"].(map[string]any)["format"] != "heic" {
		t.Errorf("heic: %d %s", r.Code, r.Body.String())
	}
	body, ct = multipartBody(t, "other", "a.jpg", img)
	if r := exReq(t, s, "POST", "/api/projects/imported/images", body, true, "Content-Type", ct, SessionHeader, sess); r.Code != 400 {
		t.Errorf("wrong part: %d", r.Code)
	}
	s.edit.MaxImageUpload = 50
	body, ct = multipartBody(t, "file", "big.jpg", img)
	if r := exReq(t, s, "POST", "/api/projects/imported/images", body, true, "Content-Type", ct, SessionHeader, sess); r.Code != 413 || r.errCode() != "too_large" {
		t.Errorf("too large: %d %s", r.Code, r.Body.String())
	}
	s.edit.MaxImageUpload = 200 << 20

	// Copy into the other book.
	hs := openSession(t, s, "handwritten")
	r = exReq(t, s, "POST", "/api/projects/handwritten/files/copy", mustJSON(map[string]any{"from": "imported", "paths": []string{"images/IMG_1.jpg"}}), true, SessionHeader, hs)
	if r.Code != 200 || r.json()["paths"].(map[string]any)["images/IMG_1.jpg"] != "images/IMG_1.jpg" {
		t.Errorf("copy: %d %s", r.Code, r.Body.String())
	}
	r = exReq(t, s, "POST", "/api/projects/handwritten/files/copy", mustJSON(map[string]any{"from": "imported", "paths": []string{"../imported/book.yaml"}}), true, SessionHeader, hs)
	if r.Code != 403 {
		t.Errorf("copy traversal: %d", r.Code)
	}

	// Fonts.
	if r := get(t, s, "/api/fonts"); r.Code != 200 || r.json()["ready"] != true {
		t.Errorf("fonts: %d %s", r.Code, r.Body.String())
	}
	r = get(t, s, "/api/projects/imported/fonts?family=Nobody%20Font")
	if r.Code != 200 || r.json()["status"] != "missing" {
		t.Errorf("family: %d %s", r.Code, r.Body.String())
	}
	if faces := r.json()["faces"].([]any); len(faces) > 0 {
		url := faces[0].(map[string]any)["url"].(string)
		if fr := get(t, s, url); fr.Code != 200 {
			t.Errorf("face %s: %d", url, fr.Code)
		}
	}

	// Release, then the second tab can edit.
	if r := exReq(t, s, "DELETE", "/api/projects/imported/session/"+sess, nil, true); r.Code != 204 {
		t.Errorf("release: %d", r.Code)
	}
	r = exReq(t, s, "POST", "/api/projects/imported/session", mustJSON(map[string]any{"client": "fedcba9876543210"}), true)
	if r.json()["mode"] != "edit" {
		t.Errorf("after release: %s", r.Body.String())
	}
}

func TestEditPathTraversal(t *testing.T) {
	s := newEditServer(t)
	sess := openSession(t, s, "imported")
	for _, p := range []string{
		"/api/projects/..%2Fimported/session",
		"/api/projects/%2E%2E/session",
		"/api/projects/nope/session",
	} {
		r := exReq(t, s, "POST", p, mustJSON(map[string]any{"client": "0123456789abcdef"}), true)
		if r.Code != 400 && r.Code != 404 && r.Code != 403 {
			t.Errorf("POST %s: %d", p, r.Code)
		}
	}
	for _, sid := range []string{"..%2Fbook", "a%20b"} {
		r := exReq(t, s, "PUT", "/api/projects/imported/spreads/"+sid, []byte(`{"spread":{}}`), true, "If-Match", "x", SessionHeader, sess)
		if r.Code != 400 {
			t.Errorf("PUT spread %s: %d %s", sid, r.Code, r.Body.String())
		}
	}
	r := exReq(t, s, "POST", "/api/projects/imported/spreads", mustJSON(map[string]any{"after": "s01", "restore": "../../book.yaml"}), true,
		"If-Match", get(t, s, "/api/projects/imported").json()["rev"].(string), SessionHeader, sess)
	if r.Code != 400 {
		t.Errorf("restore traversal: %d", r.Code)
	}
	rev, sp := spreadJSON(t, s, "imported", "s01")
	sp["elements"].([]any)[0].(map[string]any)["src"] = "../../../secret.jpg"
	r = exReq(t, s, "PUT", "/api/projects/imported/spreads/s01", mustJSON(map[string]any{"spread": sp}), true, "If-Match", rev, SessionHeader, sess)
	if r.Code != 422 || r.errCode() != "invalid" {
		t.Errorf("src traversal: %d %s", r.Code, r.Body.String())
	}
	if r := get(t, s, "/api/events?pid=../imported"); r.Code != 400 && r.Code != 404 {
		t.Errorf("events traversal: %d", r.Code)
	}
}

func TestEditEventStream(t *testing.T) {
	s := newEditServer(t)
	s.edit.PingEvery = 50 * time.Millisecond
	ts := httptest.NewServer(s)
	defer ts.Close()
	req, _ := http.NewRequest("GET", ts.URL+"/api/events?pid=imported", nil)
	req.AddCookie(&http.Cookie{Name: CookieName, Value: testToken})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("events: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	br := bufio.NewReader(resp.Body)
	var event string
	sawHello, sawPing := false, false
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !(sawHello && sawPing) {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: ") && event == "hello":
			var v map[string]any
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &v); err != nil || v["pid"] != "imported" {
				t.Errorf("hello data %q", line)
			}
			sawHello = true
		case line == ": ping":
			sawPing = true
		}
	}
	if !sawHello || !sawPing {
		t.Errorf("hello %v ping %v", sawHello, sawPing)
	}
}
