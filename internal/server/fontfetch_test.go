package server

import (
	"archive/zip"
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"

	"pliego/internal/project"
)

// goMonoZip is a Font Squirrel-like download: the font in a sub-folder, plus files that must be ignored.
func goMonoZip(t *testing.T) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range map[string][]byte{"Go Mono/GoMono.ttf": gomono.TTF, "readme.txt": []byte("hi"), "Go Mono/notes.html": []byte("<p>")} {
		f, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		f.Write(data)
	}
	zw.Close()
	return buf.Bytes()
}

// fakeGoogleFonts serves a css2 answer for the family "Go" (regular and bold) and the two TrueType files, and
// plays Font Squirrel for "Go Mono" (familyinfo and the ZIP download).
func fakeGoogleFonts(t *testing.T) *httptest.Server {
	var srv *httptest.Server
	zipData := goMonoZip(t)
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/familyinfo/go-mono":
			io.WriteString(w, `[{"family_name":"Go Mono","style_name":"Regular","filename":"GoMono.ttf","family_urlname":"Go-Mono"}]`)
		case strings.HasPrefix(r.URL.Path, "/api/familyinfo/"):
			io.WriteString(w, `[]`) // Font Squirrel's answer for an unknown family
		case r.URL.Path == "/fonts/download/Go-Mono":
			w.Write(zipData)
		case r.URL.Path == "/css2":
			fam := r.URL.Query().Get("family")
			if (fam != "Go" && !strings.HasPrefix(fam, "Go:")) || strings.Contains(fam, "ital") { // like Google: unknown axis values → 400
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			// The fake gstatic is this server; Google's real URLs are https://fonts.gstatic.com/…, which the fetcher
			// requires, so the test rewrites them through the client's transport below.
			io.WriteString(w, "@font-face {\n  font-family: 'Go';\n  font-style: normal;\n  font-weight: 400;\n  src: url(https://fonts.gstatic.com/s/go/regular.ttf) format('truetype');\n}\n"+
				"@font-face {\n  font-family: 'Go';\n  font-style: normal;\n  font-weight: 700;\n  src: url(https://fonts.gstatic.com/s/go/bold.ttf) format('truetype');\n}\n")
		case r.URL.Path == "/s/go/regular.ttf":
			w.Write(goregular.TTF)
		case r.URL.Path == "/s/go/bold.ttf":
			w.Write(gobold.TTF)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// gstaticToFake sends requests for fonts.gstatic.com to the fake server.
type gstaticToFake struct{ fake string }

func (g gstaticToFake) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host == "fonts.gstatic.com" {
		r2 := r.Clone(r.Context())
		r2.URL.Scheme, r2.URL.Host = "http", strings.TrimPrefix(g.fake, "http://")
		return http.DefaultTransport.RoundTrip(r2)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func TestFontFetch(t *testing.T) {
	g := fakeGoogleFonts(t)
	root := t.TempDir()
	copyDir(t, "../../testdata/edit", root)
	ws, err := project.NewWorkspace(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(Config{Mode: ModeDesktop, Workspace: ws, Token: testToken, Web: web, Logger: log.New(io.Discard, "", 0),
		GoogleFontsURL: g.URL + "/css2", FontSquirrelURL: g.URL})
	t.Cleanup(s.edit.Close)
	fontClient = &http.Client{Transport: gstaticToFake{g.URL}}
	t.Cleanup(func() { fontClient = nil })

	// Without the edit session: refused, nothing written.
	r := exReq(t, s, "POST", "/api/projects/imported/fonts/fetch", mustJSON(map[string]any{"family": "Go"}), true)
	if r.Code != http.StatusLocked && r.Code != http.StatusConflict && r.Code != http.StatusForbidden {
		t.Fatalf("no session: %d %s", r.Code, r.Body.String())
	}
	sess := openSession(t, s, "imported")
	fetch := func(family string) resp {
		return exReq(t, s, "POST", "/api/projects/imported/fonts/fetch", mustJSON(map[string]any{"family": family}), true, SessionHeader, sess)
	}
	r = fetch("Go")
	v := r.json()
	if r.Code != http.StatusCreated || v["added"] != float64(2) || v["source"] != "Google Fonts" {
		t.Fatalf("fetch: %d %s", r.Code, r.Body.String())
	}
	dir := filepath.Join(root, "imported", "fonts")
	for _, f := range []string{"Go-Regular.ttf", "Go-Bold.ttf"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s not written: %v", f, err)
		}
	}
	lic, _ := os.ReadFile(filepath.Join(dir, "LICENSES.md"))
	if !strings.Contains(string(lic), "`fonts/Go-Bold.ttf`") || !strings.Contains(string(lic), "Google Fonts") {
		t.Errorf("LICENSES.md: %s", lic)
	}
	// Again: nothing new, files kept.
	if v := fetch("Go").json(); v["added"] != float64(0) {
		t.Errorf("second fetch added %v", v["added"])
	}
	// The project now resolves the family from its fonts/ folder.
	p := exReq(t, s, "GET", "/api/projects/imported/fonts?family=Go", nil, false).json()
	if p["status"] != "project" {
		t.Errorf("family status after download: %v", p["status"])
	}
	// Not on Google: Font Squirrel. Only the font file of the ZIP is kept, under a safe name.
	r = fetch("Go Mono")
	if v := r.json(); r.Code != http.StatusCreated || v["source"] != "Font Squirrel" || v["added"] != float64(1) {
		t.Fatalf("font squirrel: %d %s", r.Code, r.Body.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "Go-Mono-Regular.ttf")); err != nil {
		t.Errorf("Go-Mono-Regular.ttf not written: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 4 { // Go-Regular, Go-Bold, Go-Mono-Regular, LICENSES.md
		t.Errorf("fonts/ holds %d entries", len(entries))
	}
	lic, _ = os.ReadFile(filepath.Join(dir, "LICENSES.md"))
	if !strings.Contains(string(lic), "Font Squirrel, https://www.fontsquirrel.com/fonts/Go-Mono") {
		t.Errorf("LICENSES.md has no Font Squirrel row: %s", lic)
	}
	// Unknown family (neither site) and bad names.
	if r := fetch("Nope Sans"); r.Code != http.StatusNotFound || !strings.Contains(r.Body.String(), "Font Squirrel") {
		t.Errorf("unknown family: %d %s", r.Code, r.Body.String())
	}
	for _, bad := range []string{"", "../x", "a\nb", strings.Repeat("x", 80)} {
		if r := fetch(bad); r.Code != http.StatusBadRequest {
			t.Errorf("bad name %q: %d", bad, r.Code)
		}
	}
}
