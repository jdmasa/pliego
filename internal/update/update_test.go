package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.2.0", "0.1.0", true}, {"1.10.0", "1.9.3", true}, {"v1.0.0", "0.9.9", true},
		{"0.1.0", "0.1.0", false}, {"0.1.0", "0.2.0", false}, {"1.0", "0.1.0", false},
		{"0.1.0", "dev", true}, {"x.y.z", "0.1.0", false},
	} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func fakeGitHub(t *testing.T, body string, status int) (*httptest.Server, *atomic.Int32) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		if ua := r.Header.Get("User-Agent"); ua != "Pliego/0.1.0" {
			t.Errorf("User-Agent %q", ua)
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

func TestCheck(t *testing.T) {
	srv, n := fakeGitHub(t, `{"tag_name":"v0.2.0","name":"Pliego 0.2.0","html_url":"https://github.com/jdmasa/pliego/releases/tag/v0.2.0"}`, 200)
	cache := filepath.Join(t.TempDir(), "update.json")
	c := &Checker{Current: "0.1.0", API: srv.URL, CacheFile: cache}
	i, err := c.Check(context.Background(), false)
	if err != nil || !i.Newer || i.Latest != "0.2.0" || i.URL == "" || i.Name != "Pliego 0.2.0" {
		t.Fatalf("%+v %v", i, err)
	}
	// Cached: no second request, also not for a new checker reading the file (a restart).
	c.Check(context.Background(), false)
	c2 := &Checker{Current: "0.2.0", API: srv.URL, CacheFile: cache}
	i2, _ := c2.Check(context.Background(), false)
	if n.Load() != 1 || i2.Newer || i2.Current != "0.2.0" {
		t.Fatalf("requests %d, %+v", n.Load(), i2)
	}
	// A forced check right after the last request is not sent either.
	c.Check(context.Background(), true)
	if n.Load() != 1 {
		t.Fatalf("forced within MinForce sent a request")
	}
}

func TestCheckNoReleaseAndBadAnswers(t *testing.T) {
	srv, _ := fakeGitHub(t, `{"message":"Not Found"}`, 404)
	i, err := (&Checker{Current: "0.1.0", API: srv.URL}).Check(context.Background(), false)
	if err != nil || i.Newer || i.Latest != "" {
		t.Fatalf("no release: %+v %v", i, err)
	}
	for name, body := range map[string]string{
		"pre-release": `{"tag_name":"v9.0.0","prerelease":true,"html_url":"https://github.com/jdmasa/pliego/releases/tag/v9.0.0"}`,
		"odd tag":     `{"tag_name":"nightly","html_url":"https://github.com/jdmasa/pliego/releases/tag/nightly"}`,
	} {
		srv, _ := fakeGitHub(t, body, 200)
		if i, _ := (&Checker{Current: "0.1.0", API: srv.URL}).Check(context.Background(), false); i.Newer {
			t.Errorf("%s: offered %+v", name, i)
		}
	}
	srv, _ = fakeGitHub(t, `{"tag_name":"v9.0.0","html_url":"https://evil.example/x"}`, 200)
	if i, err := (&Checker{Current: "0.1.0", API: srv.URL}).Check(context.Background(), false); err == nil || i.Newer {
		t.Errorf("foreign URL accepted: %+v", i)
	}
	srv, _ = fakeGitHub(t, `oops`, 500)
	if _, err := (&Checker{Current: "0.1.0", API: srv.URL}).Check(context.Background(), false); err == nil {
		t.Errorf("500 gave no error")
	}
}
