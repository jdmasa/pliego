package server

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"

	"pliego/internal/project"
)

func libServer(t *testing.T, mode string) (*Server, string) {
	t.Helper()
	ws, err := project.NewWorkspace(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "lib")
	s := New(Config{Mode: mode, Workspace: ws, Token: testToken, Web: web, LibraryDir: dir, Logger: log.New(io.Discard, "", 0)})
	t.Cleanup(s.edit.Close)
	return s, dir
}

func layoutBody(name string) []byte {
	return mustJSON(map[string]any{
		"name": name, "kind": "single", "designed_for": map[string]any{"width": 200, "height": 150},
		"items": []any{map[string]any{"type": "photo", "x": 0.1, "y": 0.1, "w": 0.8, "h": 0.8, "fit": "fill"}},
	})
}

func TestLibraryLayouts(t *testing.T) {
	for _, mode := range []string{ModeDesktop, ModeServer} {
		s, dir := libServer(t, mode)
		list := func() []any { return get(t, s, "/api/library/layouts").json()["layouts"].([]any) }
		n0 := len(list())
		if n0 < 12 {
			t.Fatalf("%s: starters %d", mode, n0)
		}
		if r := exReq(t, s, "POST", "/api/library/layouts", layoutBody("A"), false); r.Code != 403 {
			t.Errorf("%s: no CSRF header: %d", mode, r.Code)
		}
		if r := exReq(t, s, "POST", "/api/library/layouts", layoutBody("A"), true, "Origin", "http://evil.example"); r.Code != 403 {
			t.Errorf("%s: cross-site: %d", mode, r.Code)
		}
		r := exReq(t, s, "POST", "/api/library/layouts", layoutBody("My page"), true, "Origin", "http://127.0.0.1:1234")
		if r.Code != 201 || r.json()["id"] != "My-page" {
			t.Fatalf("%s: create %d %s", mode, r.Code, r.Body.String())
		}
		if _, err := os.Stat(filepath.Join(dir, "layouts", "My-page.yaml")); err != nil {
			t.Error(err)
		}
		if r := exReq(t, s, "POST", "/api/library/layouts", layoutBody("my page"), true); r.Code != 409 {
			t.Errorf("%s: duplicate name: %d", mode, r.Code)
		}
		if r := exReq(t, s, "POST", "/api/library/layouts", []byte(`{"name":"x","kind":"single"}`), true); r.Code != 422 {
			t.Errorf("%s: invalid: %d", mode, r.Code)
		}
		if len(list()) != n0+1 {
			t.Errorf("%s: list", mode)
		}
		if r := exReq(t, s, "PATCH", "/api/library/layouts/My-page", mustJSON(map[string]any{"name": "Renamed"}), true); r.Code != 200 || r.json()["name"] != "Renamed" {
			t.Errorf("%s: rename %d %s", mode, r.Code, r.Body.String())
		}
		if r := exReq(t, s, "PATCH", "/api/library/layouts/starter:full-double", mustJSON(map[string]any{"name": "Z"}), true); r.Code != 403 {
			t.Errorf("%s: starter rename: %d", mode, r.Code)
		}
		if r := exReq(t, s, "DELETE", "/api/library/layouts/starter:full-double", nil, true); r.Code != 403 {
			t.Errorf("%s: starter delete: %d", mode, r.Code)
		}
		if r := exReq(t, s, "DELETE", "/api/library/layouts/..%2f..%2fx", nil, true); r.Code != 404 && r.Code != 400 {
			t.Errorf("%s: traversal: %d", mode, r.Code)
		}
		if r := exReq(t, s, "DELETE", "/api/library/layouts/My-page", nil, false); r.Code != 403 {
			t.Errorf("%s: delete without header: %d", mode, r.Code)
		}
		if r := exReq(t, s, "DELETE", "/api/library/layouts/My-page", nil, true); r.Code != 200 {
			t.Errorf("%s: delete: %d", mode, r.Code)
		}
		if len(list()) != n0 {
			t.Errorf("%s: list after delete", mode)
		}
		big := make([]byte, 70<<10)
		if r := exReq(t, s, "POST", "/api/library/layouts", big, true); r.Code != 413 {
			t.Errorf("%s: big body: %d", mode, r.Code)
		}
	}
}
