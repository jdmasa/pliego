package server

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"

	"pliego/internal/project"
)

func newUpdateServer(t *testing.T, mode string, on bool, api string) *Server {
	t.Helper()
	ws, err := project.NewWorkspace(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return New(Config{Mode: mode, Workspace: ws, Token: testToken, Web: web, Logger: log.New(io.Discard, "", 0),
		UpdateCheck: on, UpdateAPI: api})
}

func TestUpdateCheck(t *testing.T) {
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"v99.0.0","name":"Pliego 99","html_url":"https://github.com/jdmasa/pliego/releases/tag/v99.0.0"}`))
	}))
	defer gh.Close()

	s := newUpdateServer(t, ModeDesktop, true, gh.URL)
	v := decode[map[string]any](t, exReq(t, s, "GET", "/api/update", nil, false))
	if v["enabled"] != true || v["newer"] != true || v["latest"] != "99.0.0" || v["current"] != Version {
		t.Fatalf("%v", v)
	}
	app := decode[map[string]any](t, exReq(t, s, "GET", "/api/app", nil, false))
	if u, _ := app["update"].(map[string]any); u["enabled"] != true {
		t.Fatalf("app %v", app["update"])
	}

	// Open: needs the CSRF header, then opens GitHub's release page only.
	orig := openURL
	opened := ""
	openURL = func(u string) error { opened = u; return nil }
	defer func() { openURL = orig }()
	if r := exReq(t, s, "POST", "/api/update/open", nil, false); r.Code != http.StatusForbidden {
		t.Fatalf("no csrf: %d", r.Code)
	}
	if r := exReq(t, s, "POST", "/api/update/open", nil, true); r.Code != http.StatusNoContent || opened != "https://github.com/jdmasa/pliego/releases/tag/v99.0.0" {
		t.Fatalf("open: %d %q", r.Code, opened)
	}

	// Off: by flag, and always in server mode.
	for _, s := range []*Server{newUpdateServer(t, ModeDesktop, false, gh.URL), newUpdateServer(t, ModeServer, true, gh.URL)} {
		v := decode[map[string]any](t, exReq(t, s, "GET", "/api/update", nil, false))
		if v["enabled"] != false {
			t.Fatalf("not off: %v", v)
		}
		if r := exReq(t, s, "POST", "/api/update/open", nil, true); r.Code != http.StatusForbidden {
			t.Fatalf("open when off: %d", r.Code)
		}
	}
}
