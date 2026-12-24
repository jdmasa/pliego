package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func samplePhA(t *testing.T, name string) string {
	t.Helper()
	d := os.Getenv("PLIEGO_PHA_SAMPLES")
	if d == "" {
		d = "../../../samples" // a samples folder next to the repository
	}
	p := filepath.Join(d, name)
	if _, err := os.Stat(p); err != nil {
		t.Skipf("sample %s not found (set PLIEGO_PHA_SAMPLES)", p)
	}
	return p
}

func uploadReq(t *testing.T, file, fileName, query string, csrf bool) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", fileName)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(data)
	mw.Close()
	r := httptest.NewRequest("POST", "/api/imports?"+query, &body)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.AddCookie(&http.Cookie{Name: CookieName, Value: testToken})
	if csrf {
		r.Header.Set(RequestHeader, "import")
	}
	return r
}

func doReq(s *Server, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func jsonBody(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("not JSON (%d): %s", w.Code, w.Body.String())
	}
	return v
}

func waitJob(t *testing.T, s *Server, job string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		r := httptest.NewRequest("GET", "/api/imports/"+job, nil)
		r.AddCookie(&http.Cookie{Name: CookieName, Value: testToken})
		v := jsonBody(t, doReq(s, r))
		switch v["state"] {
		case "done", "failed", "canceled":
			return v
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("import did not finish")
	return nil
}

func TestImportUpload(t *testing.T) {
	src := samplePhA(t, "T05_text.PhA")
	s := newServer(t, testToken)

	// CSRF guard and authentication.
	if w := doReq(s, uploadReq(t, src, "T05_text.PhA", "name=T05", false)); w.Code != http.StatusForbidden {
		t.Fatalf("without %s: %d", RequestHeader, w.Code)
	}
	r := uploadReq(t, src, "T05_text.PhA", "name=T05", true)
	r.Header.Set("Origin", "http://evil.example")
	if w := doReq(s, r); w.Code != http.StatusForbidden {
		t.Fatalf("foreign Origin: %d", w.Code)
	}
	r = uploadReq(t, src, "T05_text.PhA", "name=T05", true)
	r.Header.Del("Cookie")
	if w := doReq(s, r); w.Code != http.StatusUnauthorized {
		t.Fatalf("without cookie: %d", w.Code)
	}

	// A file that is not a .PhA.
	notes := filepath.Join(t.TempDir(), "notes.PhA")
	os.WriteFile(notes, []byte("not a FotoLibro book"), 0o644)
	w := doReq(s, uploadReq(t, notes, "notes.PhA", "name=notes", true))
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "not_pha") {
		t.Fatalf("not a PhA: %d %s", w.Code, w.Body.String())
	}

	// A real import: 202, then poll to done; the report comes from report.yaml.
	w = doReq(s, uploadReq(t, src, "T05_text.PhA", "name=My+book", true))
	if w.Code != http.StatusAccepted {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	st := waitJob(t, s, jsonBody(t, w)["job"].(string))
	if st["state"] != "done" || st["project"] != "My book" {
		t.Fatalf("job %v", st)
	}
	rep := st["report"].(map[string]any)
	sum := rep["summary"].(map[string]any)
	if sum["spreads"].(float64) != 13 || sum["texts"].(float64) < 1 || rep["source"].(map[string]any)["name"] != "T05_text.PhA" {
		t.Fatalf("report summary %v", sum)
	}
	if _, ok := rep["source"].(map[string]any)["path"]; ok {
		t.Fatal("an upload must not record a server path")
	}
	root := s.cfg.Workspace.Root
	if _, err := os.Stat(filepath.Join(root, "My book", "book.yaml")); err != nil {
		t.Fatal("project not created")
	}
	// The project is listed.
	lr := httptest.NewRequest("GET", "/api/projects", nil)
	lr.AddCookie(&http.Cookie{Name: CookieName, Value: testToken})
	if !strings.Contains(doReq(s, lr).Body.String(), `"id":"My book"`) {
		t.Fatal("imported project not listed")
	}

	// Name taken: check endpoint, 409 with a suggestion, then copy and replace.
	cr := httptest.NewRequest("GET", "/api/imports/check?name=My+book", nil)
	cr.AddCookie(&http.Cookie{Name: CookieName, Value: testToken})
	if v := jsonBody(t, doReq(s, cr)); v["exists"] != true || v["suggestion"] != "My book-2" {
		t.Fatalf("check %v", v)
	}
	w = doReq(s, uploadReq(t, src, "T05_text.PhA", "name=My+book", true))
	if w.Code != http.StatusConflict || jsonBody(t, w)["error"].(map[string]any)["suggestion"] != "My book-2" {
		t.Fatalf("conflict: %d %s", w.Code, w.Body.String())
	}
	w = doReq(s, uploadReq(t, src, "T05_text.PhA", "name=My+book&conflict=copy", true))
	if st := waitJob(t, s, jsonBody(t, w)["job"].(string)); st["project"] != "My book-2" {
		t.Fatalf("copy: %v", st)
	}
	os.WriteFile(filepath.Join(root, "My book", "marker.txt"), []byte("old"), 0o644)
	w = doReq(s, uploadReq(t, src, "T05_text.PhA", "name=My+book&conflict=replace", true))
	if st := waitJob(t, s, jsonBody(t, w)["job"].(string)); st["state"] != "done" {
		t.Fatalf("replace: %v", st)
	}
	if _, err := os.Stat(filepath.Join(root, "My book", "marker.txt")); err == nil {
		t.Fatal("replace kept the old project")
	}

	// Upload limit.
	s.cfg.MaxUpload = 1 << 20
	w = doReq(s, uploadReq(t, src, "T05_text.PhA", "name=big", true))
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("too large: %d", w.Code)
	}
	// No leftovers in the projects root.
	ents, _ := os.ReadDir(root)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".pliego") {
			t.Fatalf("leftover %s", e.Name())
		}
	}
	// /api/app advertises the import limit.
	ar := httptest.NewRequest("GET", "/api/app", nil)
	ar.AddCookie(&http.Cookie{Name: CookieName, Value: testToken})
	if !strings.Contains(doReq(s, ar).Body.String(), `"max_upload":1048576`) {
		t.Fatal("/api/app import limit")
	}
}

func TestImportCancel(t *testing.T) {
	src := samplePhA(t, "T03_rot30.PhA")
	s := newServer(t, testToken)
	w := doReq(s, uploadReq(t, src, "T03_rot30.PhA", "name=cancelled", true))
	if w.Code != http.StatusAccepted {
		t.Fatalf("upload: %d", w.Code)
	}
	job := jsonBody(t, w)["job"].(string)
	r := httptest.NewRequest("DELETE", "/api/imports/"+job, nil)
	r.AddCookie(&http.Cookie{Name: CookieName, Value: testToken})
	if w := doReq(s, r); w.Code != http.StatusForbidden {
		t.Fatalf("cancel without %s: %d", RequestHeader, w.Code)
	}
	r.Header.Set(RequestHeader, "import")
	doReq(s, r)
	st := waitJob(t, s, job)
	if st["state"] == "done" {
		t.Skip("the import finished before the cancel arrived")
	}
	if st["state"] != "canceled" {
		t.Fatalf("state %v", st)
	}
	if _, err := os.Stat(filepath.Join(s.cfg.Workspace.Root, "cancelled")); err == nil {
		t.Fatal("a cancelled import must not create the project")
	}
}

// Stop pressed while the file is still uploading (verifier V1): the browser
// sends its own job id with the upload and cancels that id; the upload that
// arrives afterwards is never imported, and the job reports "canceled".
func TestImportStopBeforeUploadFinished(t *testing.T) {
	src := samplePhA(t, "T05_text.PhA")
	s := newServer(t, testToken)
	const job = "0123456789abcdef01234567"
	del := func(id string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("DELETE", "/api/imports/"+id, nil)
		r.AddCookie(&http.Cookie{Name: CookieName, Value: testToken})
		r.Header.Set(RequestHeader, "import")
		return doReq(s, r)
	}
	if w := del(job); w.Code != http.StatusOK || jsonBody(t, w)["state"] != "canceled" {
		t.Fatalf("early cancel: %d %s", w.Code, w.Body.String())
	}
	if w := del("not-a-job-id"); w.Code != http.StatusNotFound {
		t.Fatalf("bad id: %d", w.Code)
	}
	w := doReq(s, uploadReq(t, src, "T05_text.PhA", "name=stopped&job="+job, true))
	if w.Code != http.StatusAccepted || jsonBody(t, w)["state"] != "canceled" {
		t.Fatalf("upload after stop: %d %s", w.Code, w.Body.String())
	}
	if st := waitJob(t, s, job); st["state"] != "canceled" {
		t.Fatalf("job %v", st)
	}
	if _, err := os.Stat(filepath.Join(s.cfg.Workspace.Root, "stopped")); err == nil {
		t.Fatal("a stopped upload must not be imported")
	}
	// A job id is used once; a malformed one is refused.
	if w := doReq(s, uploadReq(t, src, "T05_text.PhA", "name=again&job="+job, true)); w.Code != http.StatusConflict {
		t.Fatalf("reused id: %d", w.Code)
	}
	if w := doReq(s, uploadReq(t, src, "T05_text.PhA", "name=again&job=XYZ", true)); w.Code != http.StatusBadRequest {
		t.Fatalf("bad id: %d", w.Code)
	}
	// The browser's id also works for a normal import.
	const job2 = "fedcba9876543210fedcba98"
	w = doReq(s, uploadReq(t, src, "T05_text.PhA", "name=normal&job="+job2, true))
	if w.Code != http.StatusAccepted || jsonBody(t, w)["job"] != job2 {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	if st := waitJob(t, s, job2); st["state"] != "done" || st["project"] != "normal" {
		t.Fatalf("job %v", st)
	}
	leftUploads(t)
}

// Names that once crashed the import (verifier F1, F7) give a valid folder,
// and no upload is left in the temporary folder.
func TestImportLongTitle(t *testing.T) {
	src := samplePhA(t, "T05_text.PhA")
	s := newServer(t, testToken)
	title := "Viaje." + strings.Repeat("x", 200)
	cr := httptest.NewRequest("GET", "/api/imports/check?name="+title, nil)
	cr.AddCookie(&http.Cookie{Name: CookieName, Value: testToken})
	if w := doReq(s, cr); w.Code != http.StatusOK {
		t.Fatalf("check: %d %s", w.Code, w.Body.String())
	}
	w := doReq(s, uploadReq(t, src, "T05_text.PhA", "name="+title, true))
	if w.Code != http.StatusAccepted {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	if st := waitJob(t, s, jsonBody(t, w)["job"].(string)); st["state"] != "done" {
		t.Fatalf("job %v", st)
	}
	leftUploads(t)
}

// leftUploads fails when an upload younger than a minute is still in %TEMP%.
func leftUploads(t *testing.T) {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(os.TempDir(), "pliego-upload-*.PhA"))
	for _, m := range matches {
		if st, err := os.Stat(m); err == nil && time.Since(st.ModTime()) < time.Minute {
			// runImport removes its upload when the job ends; give it a moment.
			time.Sleep(200 * time.Millisecond)
			if _, err := os.Stat(m); err == nil {
				t.Errorf("upload left behind: %s", m)
			}
		}
	}
}
