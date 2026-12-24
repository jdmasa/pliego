package server

import (
	"bytes"
	"io/fs"
	"log"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pliego/internal/librephotos/lptest"
	"pliego/internal/project"
)

// newLPServer serves the editor test books with a LibrePhotos config folder
// in a temporary directory; it returns the books root, the config folder and
// the log.
func newLPServer(t *testing.T, mode string) (*Server, string, string, *bytes.Buffer) {
	t.Helper()
	root, conf := t.TempDir(), t.TempDir()
	copyDir(t, "../../testdata/edit", root)
	old := lpConfigDir
	lpConfigDir = func() string { return conf }
	t.Cleanup(func() { lpConfigDir = old })
	ws, err := project.NewWorkspace(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	s := New(Config{Mode: mode, Workspace: ws, Token: testToken, Web: web, Logger: log.New(logs, "", 0)})
	t.Cleanup(s.edit.Close)
	return s, root, conf, logs
}

func TestLibrePhotosAuthAndCSRF(t *testing.T) {
	s, _, _, _ := newLPServer(t, ModeDesktop)
	for _, path := range []string{"/api/librephotos/albums", "/api/librephotos/albums/k/signin",
		"/api/librephotos/albums/k/signout", "/api/projects/imported/librephotos"} {
		if r := exReq(t, s, "POST", path, []byte(`{}`), false); r.Code != 403 {
			t.Errorf("%s without CSRF header: %d", path, r.Code)
		}
		if r := exReq(t, s, "POST", path, []byte(`{}`), true, "Origin", "https://evil.example"); r.Code != 403 {
			t.Errorf("%s cross-site: %d", path, r.Code)
		}
		req := httptest.NewRequest("POST", path, strings.NewReader(`{}`))
		req.Host = "127.0.0.1:1234"
		req.Header.Set(RequestHeader, "1")
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != 401 {
			t.Errorf("%s not signed in: %d", path, rec.Code)
		}
	}
	req := httptest.NewRequest("GET", "/api/librephotos/albums/k/thumbs/aaaa1111", nil)
	req.Host = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Errorf("thumbnail without sign-in: %d", rec.Code)
	}
}

func TestLibrePhotosImport(t *testing.T) {
	f := lptest.New()
	defer f.Close()
	s, root, conf, logs := newLPServer(t, ModeDesktop)
	sid := openSession(t, s, "imported")
	var bodies strings.Builder
	call := func(path string, body any, hdr ...string) resp {
		t.Helper()
		r := exReq(t, s, "POST", path, mustJSON(body), true, hdr...)
		bodies.WriteString(r.Body.String())
		return r
	}
	importOne := func(album, hash string) map[string]any {
		t.Helper()
		r := call("/api/projects/imported/librephotos", map[string]any{"album": album, "hash": hash}, SessionHeader, sid)
		if r.Code != 201 && r.Code != 200 {
			t.Fatalf("import %s: %d %s", hash, r.Code, r.Body.String())
		}
		return r.json()
	}

	r := call("/api/librephotos/albums", map[string]any{"link": f.Link()})
	if r.Code != 200 {
		t.Fatalf("album: %d %s", r.Code, r.Body.String())
	}
	al := r.json()
	key := al["album"].(string)
	photos := al["photos"].([]any)
	acc := al["account"].(map[string]any)
	if al["title"] != "Summer 2024" || len(photos) != 3 || al["videos"].(float64) != 1 || acc["signed_in"] != false || acc["can_remember"] != true {
		t.Fatalf("album answer: %v", al)
	}
	// Proxied thumbnail: the real type (JPEG), not the server's image/webp.
	th := get(t, s, photos[0].(map[string]any)["thumb"].(string))
	if th.Code != 200 || th.Header().Get("Content-Type") != "image/jpeg" || !bytes.Equal(th.Body.Bytes(), f.Photos[0].Reduced) {
		t.Errorf("thumbnail: %d %q", th.Code, th.Header().Get("Content-Type"))
	}
	if r := get(t, s, "/api/librephotos/albums/"+key+"/thumbs/zzzz9999"); r.Code != 404 {
		t.Errorf("thumbnail of a photo not in the album: %d", r.Code)
	}

	// Not signed in: the reduced copy, stored unchanged.
	v := importOne(key, "aaaa1111")
	if v["quality"] != "reduced" || v["width"].(float64) != 32 || v["height"].(float64) != 24 || v["path"] != "images/Summer 2024 001.jpg" {
		t.Errorf("reduced import: %v", v)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "imported", filepath.FromSlash(v["path"].(string)))); !bytes.Equal(got, f.Photos[0].Reduced) {
		t.Error("the reduced copy was not stored unchanged")
	}
	// Again: a duplicate.
	if v := importOne(key, "aaaa1111"); v["duplicate_of"] == nil {
		t.Errorf("second import not a duplicate: %v", v)
	}
	if r := call("/api/projects/imported/librephotos", map[string]any{"album": key, "hash": "zzzz9999"}, SessionHeader, sid); r.Code != 404 {
		t.Errorf("photo not in the album: %d", r.Code)
	}
	if r := call("/api/projects/imported/librephotos", map[string]any{"album": "nokey", "hash": "aaaa1111"}, SessionHeader, sid); r.Code != 404 || r.errCode() != "album_expired" {
		t.Errorf("unknown album: %d", r.Code)
	}
	if r := call("/api/projects/imported/librephotos", map[string]any{"album": key, "hash": "bbbb2222"}); r.Code == 200 || r.Code == 201 {
		t.Errorf("import without an edit session: %d", r.Code)
	}

	// Sign in: wrong, then right (remembered).
	if r := call("/api/librephotos/albums/"+key+"/signin", map[string]any{"username": "ana", "password": "wrong"}); r.Code != 403 || r.errCode() != "sign_in_failed" {
		t.Errorf("wrong password: %d %s", r.Code, r.Body.String())
	}
	r = call("/api/librephotos/albums/"+key+"/signin", map[string]any{"username": "ana", "password": "secret", "remember": true})
	if acc := r.json()["account"].(map[string]any); r.Code != 200 || acc["signed_in"] != true || acc["username"] != "ana" || acc["remembered"] != true {
		t.Fatalf("sign in: %d %s", r.Code, r.Body.String())
	}
	v = importOne(key, "aaaa1111")
	if v["quality"] != "original" || v["width"].(float64) != 64 || v["height"].(float64) != 48 || v["path"] != "images/IMG_0001.jpg" || v["duplicate_of"] != nil {
		t.Errorf("original import: %v", v)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "imported", "images", "IMG_0001.jpg")); !bytes.Equal(got, f.Photos[0].Original) {
		t.Error("the original was not stored unchanged")
	}
	if f.LastPhotoQuery != "original=1" {
		t.Errorf("query %q", f.LastPhotoQuery)
	}
	// Expired access token: renewed once (rotation), the import still works.
	f.ExpireAccess()
	if v := importOne(key, "bbbb2222"); v["quality"] != "original" {
		t.Errorf("after renewal: %v", v)
	}
	// Without the file name (no nginx), the owner still gets "original".
	f.NoDisposition = true
	if v := importOne(key, "cccc3333"); v["quality"] != "original" || v["path"] != "images/Summer 2024 003.jpg" {
		t.Errorf("owner without a file name: %v", v)
	}

	// Only the refresh token is kept, in the config folder; never in the book.
	saved, _ := os.ReadFile(filepath.Join(conf, "librephotos.json"))
	if !bytes.Contains(saved, []byte(f.Refresh())) || bytes.Contains(saved, []byte(f.Access())) || bytes.Contains(saved, []byte("secret")) {
		t.Errorf("config file: %s", saved)
	}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if data, _ := os.ReadFile(p); bytes.Contains(data, []byte("refresh-")) || bytes.Contains(data, []byte("access-")) {
				t.Errorf("a token in %s", p)
			}
		}
		return nil
	})

	// Refused refresh token: signed out, and the remembered sign-in is gone.
	f.ExpireAccess()
	f.RefuseRefresh = true
	if r := call("/api/projects/imported/librephotos", map[string]any{"album": key, "hash": "bbbb2222"}, SessionHeader, sid); r.Code != 409 || r.errCode() != "signed_out" {
		t.Errorf("refused refresh: %d %s", r.Code, r.Body.String())
	}
	if _, err := os.Stat(filepath.Join(conf, "librephotos.json")); err == nil {
		t.Error("remembered sign-in kept after the refresh token was refused")
	}
	f.RefuseRefresh = false
	call("/api/librephotos/albums/"+key+"/signin", map[string]any{"username": "ana", "password": "secret"})
	r = call("/api/librephotos/albums/"+key+"/signout", nil)
	if acc := r.json()["account"].(map[string]any); r.Code != 200 || acc["signed_in"] != false {
		t.Errorf("sign out: %d %s", r.Code, r.Body.String())
	}
	if v := importOne(key, "cccc3333"); v["quality"] != "reduced" {
		t.Errorf("after sign out: %v", v)
	}

	// No token or password in any answer or the log.
	all := bodies.String() + logs.String()
	for _, secret := range []string{"access-", "refresh-", "secret"} {
		if strings.Contains(all, secret) {
			t.Errorf("%q appears in an answer or the log", secret)
		}
	}
}

func TestLibrePhotosSharedUserGetsCopy(t *testing.T) {
	f := lptest.New()
	defer f.Close()
	f.User = "bob" // the album's owner
	s, _, _, _ := newLPServer(t, ModeDesktop)
	sid := openSession(t, s, "imported")
	key := exReq(t, s, "POST", "/api/librephotos/albums", mustJSON(map[string]any{"link": f.Link()}), true).json()["album"].(string)
	f.User, f.NoDisposition = "ana", true
	exReq(t, s, "POST", "/api/librephotos/albums/"+key+"/signin", mustJSON(map[string]any{"username": "ana", "password": "secret"}), true)
	r := exReq(t, s, "POST", "/api/projects/imported/librephotos", mustJSON(map[string]any{"album": key, "hash": "aaaa1111"}), true, SessionHeader, sid)
	if v := r.json(); v["quality"] != "copy" {
		t.Errorf("another user's photo without a file name: %d %v", r.Code, v)
	}
}

func TestLibrePhotosServerMode(t *testing.T) {
	f := lptest.New()
	defer f.Close()
	s, _, _, _ := newLPServer(t, ModeServer)
	r := exReq(t, s, "POST", "/api/librephotos/albums", mustJSON(map[string]any{"link": f.Link()}), true)
	if r.Code != 403 || r.errCode() != "refused_host" {
		t.Errorf("loopback in server mode: %d %s", r.Code, r.Body.String())
	}
	if f.Count("GET /api/public/albums/s/"+lptest.Slug+"/") != 0 {
		t.Error("the fake was contacted")
	}
	for _, link := range []string{"ftp://h/public/s/abc", "http://169.254.169.254/public/s/abc"} {
		if r := exReq(t, s, "POST", "/api/librephotos/albums", mustJSON(map[string]any{"link": link}), true); r.Code != 400 && r.Code != 403 {
			t.Errorf("%s: %d", link, r.Code)
		}
	}
}
