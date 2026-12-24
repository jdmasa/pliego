package server

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pliego/internal/project"
)

func newEmptyServer(t *testing.T, mode string) (*Server, string) {
	t.Helper()
	root := t.TempDir()
	ws, err := project.NewWorkspace(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(Config{Mode: mode, Workspace: ws, Token: testToken, Web: web, Logger: log.New(io.Discard, "", 0)})
	t.Cleanup(s.edit.Close)
	return s, ws.Root
}

func TestBookFormatsEndpoint(t *testing.T) {
	s, _ := newEmptyServer(t, ModeDesktop)
	r := get(t, s, "/api/book-formats")
	if r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	v := r.json()
	fs, _ := v["formats"].([]any)
	if len(fs) < 5 {
		t.Fatalf("formats %v", v)
	}
	first := fs[0].(map[string]any)
	if first["id"] != "fotoprix-fotolibro-20x15" || first["page"] == nil || first["pages"] == nil {
		t.Errorf("first format %v", first)
	}
	if fs[len(fs)-1].(map[string]any)["id"] != "custom" {
		t.Errorf("custom is not last")
	}
}

func TestProjectCreate(t *testing.T) {
	for _, mode := range []string{ModeDesktop, ModeServer} {
		s, root := newEmptyServer(t, mode)
		body := mustJSON(map[string]any{"title": "Viaje a Roma", "format": "fotoprix-probook-21x21", "pages": 40})
		r := exReq(t, s, "POST", "/api/projects", body, true, "Origin", "http://127.0.0.1:1234")
		if r.Code != 201 {
			t.Fatalf("%s: %d %s", mode, r.Code, r.Body.String())
		}
		v := r.json()
		if v["project"] != "Viaje a Roma" || v["pages"] != float64(40) {
			t.Errorf("%s: %v", mode, v)
		}
		if _, err := os.Stat(filepath.Join(root, "Viaje a Roma", "book.yaml")); err != nil {
			t.Error(err)
		}
		// It is listed and opens.
		if g := get(t, s, "/api/projects/Viaje%20a%20Roma"); g.Code != 200 {
			t.Errorf("open: %d %s", g.Code, g.Body.String())
		}
		// Same title again: a new folder, the first one is kept.
		r = exReq(t, s, "POST", "/api/projects", body, true)
		if r.Code != 201 || r.json()["project"] != "Viaje a Roma-2" {
			t.Errorf("second: %d %s", r.Code, r.Body.String())
		}
		lst := get(t, s, "/api/projects").json()["projects"].([]any)
		if len(lst) != 2 {
			t.Errorf("%d projects", len(lst))
		}
	}
}

func TestProjectCreateRejects(t *testing.T) {
	s, root := newEmptyServer(t, ModeDesktop)
	ok := mustJSON(map[string]any{"title": "x", "format": "fotoprix-fotolibro-20x15", "pages": 26})
	cases := []struct {
		name   string
		body   []byte
		csrf   bool
		hdr    []string
		status int
		field  string
	}{
		{"no csrf header", ok, false, nil, 403, ""},
		{"cross-site origin", ok, true, []string{"Origin", "http://evil.example"}, 403, ""},
		{"not json", []byte("{"), true, nil, 400, ""},
		{"empty title", mustJSON(map[string]any{"title": " ", "format": "fotoprix-fotolibro-20x15", "pages": 26}), true, nil, 422, "title"},
		{"unknown format", mustJSON(map[string]any{"title": "x", "format": "../x", "pages": 26}), true, nil, 422, "format"},
		{"odd pages", mustJSON(map[string]any{"title": "x", "format": "fotoprix-fotolibro-20x15", "pages": 27}), true, nil, 422, "pages"},
		{"too few pages", mustJSON(map[string]any{"title": "x", "format": "fotoprix-fotolibro-20x15", "pages": 2}), true, nil, 422, "pages"},
		{"too many pages", mustJSON(map[string]any{"title": "x", "format": "custom", "pages": 100000, "width": 200, "height": 200}), true, nil, 422, "pages"},
		{"custom too small", mustJSON(map[string]any{"title": "x", "format": "custom", "pages": 20, "width": 1, "height": 200}), true, nil, 422, "width"},
		{"big body", []byte(`{"title":"` + strings.Repeat("a", 2<<20) + `"}`), true, nil, 413, ""},
	}
	for _, c := range cases {
		r := exReq(t, s, "POST", "/api/projects", c.body, c.csrf, c.hdr...)
		if r.Code != c.status {
			t.Errorf("%s: %d %s", c.name, r.Code, r.Body.String())
			continue
		}
		if c.field != "" {
			if e := r.json()["error"].(map[string]any); e["field"] != c.field || e["code"] != "invalid" {
				t.Errorf("%s: %v", c.name, e)
			}
		}
	}
	// Unauthenticated.
	req := exReqNoAuth(t, s, ok)
	if req != 401 {
		t.Errorf("no cookie: %d", req)
	}
	// Traversal in the title stays inside the root.
	r := exReq(t, s, "POST", "/api/projects", mustJSON(map[string]any{"title": `..\..\escape`, "format": "fotolibro-plus-20x15", "pages": 20}), true)
	if r.Code != 201 {
		t.Fatalf("traversal title: %d %s", r.Code, r.Body.String())
	}
	pid := r.json()["project"].(string)
	if strings.ContainsAny(pid, `/\`) || strings.Contains(pid, "..") {
		t.Errorf("pid %q", pid)
	}
	if _, err := os.Stat(filepath.Join(root, pid, "book.yaml")); err != nil {
		t.Error(err)
	}
	ents, _ := os.ReadDir(filepath.Dir(root))
	for _, e := range ents {
		if strings.Contains(e.Name(), "escape") {
			t.Errorf("created outside the root: %s", e.Name())
		}
	}
}

func exReqNoAuth(t *testing.T, s *Server, body []byte) int {
	t.Helper()
	r := exReq(t, s, "POST", "/api/projects", body, true, "Cookie", "pliego_session=wrong")
	return r.Code
}

// DELETE /api/projects/{pid}: the book moves to <root>/.trash; CSRF, same
// origin and the edit lock are checked.
func TestProjectDelete(t *testing.T) {
	for _, mode := range []string{ModeDesktop, ModeServer} {
		s, root := newEmptyServer(t, mode)
		body := mustJSON(map[string]any{"title": "Prueba", "format": "custom", "pages": 20, "width": 200, "height": 150})
		if r := exReq(t, s, "POST", "/api/projects", body, true); r.Code != 201 {
			t.Fatalf("create: %d %s", r.Code, r.Body.String())
		}
		if r := exReq(t, s, "DELETE", "/api/projects/Prueba", nil, false); r.Code != 403 {
			t.Errorf("%s: no CSRF header: %d", mode, r.Code)
		}
		if r := exReq(t, s, "DELETE", "/api/projects/Prueba", nil, true, "Origin", "http://evil.example"); r.Code != 403 {
			t.Errorf("%s: foreign origin: %d", mode, r.Code)
		}
		if r := exReq(t, s, "DELETE", "/api/projects/%2e%2e", nil, true); r.Code < 400 {
			t.Errorf("%s: traversal: %d", mode, r.Code)
		}
		// An open editor window holds the book.
		ses := exReq(t, s, "POST", "/api/projects/Prueba/session", mustJSON(map[string]any{"client": "0123456789abcdef0123456789abcdef", "label": "T"}), true)
		sid, _ := ses.json()["session"].(string)
		if sid == "" {
			t.Fatalf("session: %s", ses.Body.String())
		}
		if r := exReq(t, s, "DELETE", "/api/projects/Prueba", nil, true); r.Code != 423 {
			t.Errorf("%s: locked: %d %s", mode, r.Code, r.Body.String())
		}
		r := exReq(t, s, "DELETE", "/api/projects/Prueba", nil, true, SessionHeader, sid)
		if r.Code != 200 {
			t.Fatalf("%s: delete: %d %s", mode, r.Code, r.Body.String())
		}
		v := r.json()
		if v["title"] != "Prueba" {
			t.Errorf("%s: %v", mode, v)
		}
		if mode == ModeServer && v["trash"] != "" {
			t.Errorf("server mode shows folders: %v", v)
		}
		ents, _ := os.ReadDir(filepath.Join(root, ".trash"))
		if len(ents) != 1 || !strings.HasPrefix(ents[0].Name(), "Prueba-") {
			t.Errorf("%s: trash %v", mode, ents)
		}
		if g := get(t, s, "/api/projects/Prueba"); g.Code != 404 {
			t.Errorf("%s: still open: %d", mode, g.Code)
		}
		if n := len(get(t, s, "/api/projects").json()["projects"].([]any)); n != 0 {
			t.Errorf("%s: list has %d", mode, n)
		}
		if r := exReq(t, s, "DELETE", "/api/projects/Prueba", nil, true); r.Code != 404 {
			t.Errorf("%s: twice: %d", mode, r.Code)
		}
		app := get(t, s, "/api/app").json()["edit"].(map[string]any)
		if _, has := app["trash_dir"]; has == (mode == ModeServer) {
			t.Errorf("%s: trash_dir %v", mode, app["trash_dir"])
		}
	}
}

// POST /api/projects/{pid}/endpapers needs the book rev and the session.
func TestEndpapersEndpoint(t *testing.T) {
	s, _ := newEmptyServer(t, ModeDesktop)
	body := mustJSON(map[string]any{"title": "Libro", "format": "custom", "pages": 20, "width": 200, "height": 150})
	exReq(t, s, "POST", "/api/projects", body, true)
	ses := exReq(t, s, "POST", "/api/projects/Libro/session", mustJSON(map[string]any{"client": "0123456789abcdef0123456789abcdef", "label": "T"}), true)
	sid, _ := ses.json()["session"].(string)
	rev := get(t, s, "/api/projects/Libro").json()["rev"]
	if rev == nil {
		rev = get(t, s, "/api/projects/Libro").json()["book_rev"]
	}
	on := mustJSON(map[string]any{"front": true, "back": true})
	if r := exReq(t, s, "POST", "/api/projects/Libro/endpapers", on, true, SessionHeader, sid); r.Code != 428 {
		t.Errorf("no If-Match: %d %s", r.Code, r.Body.String())
	}
	r := exReq(t, s, "POST", "/api/projects/Libro/endpapers", on, true, SessionHeader, sid, "If-Match", `"`+rev.(string)+`"`)
	if r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	v := r.json()
	l, _ := v["book_spreads"].([]any)
	if len(l) != 13 || l[1] != "endpaper-front" || l[12] != "endpaper-back" || v["book_rev"] == "" {
		t.Errorf("answer %v", v)
	}
}

// In server mode a failed create or delete does not show the server's
// folders (review L4, R2).
func TestServerModeHidesPathsIn500(t *testing.T) {
	s, root := newEmptyServer(t, ModeServer)
	body := mustJSON(map[string]any{"title": "Prueba", "format": "custom", "pages": 20, "width": 200, "height": 150})
	if r := exReq(t, s, "POST", "/api/projects", body, true); r.Code != 201 {
		t.Fatalf("create: %d %s", r.Code, r.Body.String())
	}
	// A file of the book open elsewhere: Windows refuses to move the folder.
	f, err := os.Open(filepath.Join(root, "Prueba", "book.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	r := exReq(t, s, "DELETE", "/api/projects/Prueba", nil, true)
	f.Close()
	if r.Code == 500 {
		if strings.Contains(r.Body.String(), filepath.Base(root)) {
			t.Errorf("delete: path in the answer: %s", r.Body.String())
		}
	} else if r.Code != 200 {
		t.Errorf("delete: %d %s", r.Code, r.Body.String())
	}
	// The projects root replaced by a file: nothing can be created.
	os.RemoveAll(root)
	if err := os.WriteFile(root, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(root)
	r = exReq(t, s, "POST", "/api/projects", body, true)
	if r.Code != 500 || strings.Contains(r.Body.String(), filepath.Base(root)) {
		t.Errorf("create: %d %s", r.Code, r.Body.String())
	}
}
