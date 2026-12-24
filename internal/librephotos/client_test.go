package librephotos_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pliego/internal/librephotos"
	"pliego/internal/librephotos/lptest"
)

func code(err error) string {
	var le *librephotos.Error
	if errors.As(err, &le) {
		return le.Code
	}
	if err == nil {
		return ""
	}
	return "other: " + err.Error()
}

func TestParseLink(t *testing.T) {
	good := map[string][2]string{
		"http://192.0.2.10:3000/public/s/0123abcd4567":                  {"http://192.0.2.10:3000", "0123abcd4567"},
		"  http://192.0.2.10:3000/public/s/0123abcd4567/  ":             {"http://192.0.2.10:3000", "0123abcd4567"},
		"192.0.2.10:3000/public/s/0123abcd4567":                         {"http://192.0.2.10:3000", "0123abcd4567"},
		"https://Photos.Example.org/public/s/abc_DEF-1?x=1":             {"https://photos.example.org", "abc_DEF-1"},
		"http://nas.lan/librephotos/public/s/abc":                       {"http://nas.lan/librephotos", "abc"},
		"http://192.0.2.10:3000/api/public/albums/s/0123abcd4567/":      {"http://192.0.2.10:3000", "0123abcd4567"},
		"http://192.0.2.10:3000/#/public/s/0123abcd4567":                {"http://192.0.2.10:3000", "0123abcd4567"},
		"http://192.0.2.10:3000/public/s/0123abcd4567/photo/3c6e5b5c8d": {"http://192.0.2.10:3000", "0123abcd4567"},
	}
	for in, want := range good {
		base, slug, err := librephotos.ParseLink(in)
		if err != nil || base != want[0] || slug != want[1] {
			t.Errorf("ParseLink(%q) = %q, %q, %v; want %v", in, base, slug, err, want)
		}
	}
	for _, in := range []string{"", "hello", "ftp://h/public/s/abc", "file:///c:/public/s/abc", "http://u:p@h/public/s/abc",
		"http://h/public/s/", "http://h/public/s/a%2Fb", "http://h/x/../public/s/abc", "http://h/albums/abc", "javascript:alert(1)//public/s/abc"} {
		if _, _, err := librephotos.ParseLink(in); code(err) != "bad_link" {
			t.Errorf("ParseLink(%q): %v, want bad_link", in, err)
		}
	}
}

func TestAddrAllowed(t *testing.T) {
	for ip, want := range map[string][2]bool{ // {without loopback, with loopback}
		"192.0.2.10": {true, true}, "10.0.0.2": {true, true}, "8.8.8.8": {true, true},
		"127.0.0.1": {false, true}, "::1": {false, true},
		"169.254.169.254": {false, false}, "fe80::1": {false, false}, "0.0.0.0": {false, false}, "::": {false, false},
		"224.0.0.1": {false, false},
	} {
		if g0, g1 := librephotos.AddrAllowed(net.ParseIP(ip), false), librephotos.AddrAllowed(net.ParseIP(ip), true); g0 != want[0] || g1 != want[1] {
			t.Errorf("%s: %v %v, want %v", ip, g0, g1, want)
		}
	}
}

func TestAlbumAndPhotos(t *testing.T) {
	f := lptest.New()
	defer f.Close()
	c := librephotos.New(librephotos.Options{AllowLoopback: true})
	ctx := context.Background()
	base, slug, err := librephotos.ParseLink(f.Link())
	if err != nil {
		t.Fatal(err)
	}
	a, err := c.Album(ctx, base, slug)
	if err != nil {
		t.Fatal(err)
	}
	if a.Title != "Summer 2024" || a.Owner != "ana" || len(a.Photos) != 3 || a.Videos != 1 || a.Photos[0].Hash != "aaaa1111" || a.Photos[0].Aspect != 0.75 {
		t.Fatalf("album %+v", a)
	}
	if _, err := c.Album(ctx, base, "nope"); code(err) != "not_found" {
		t.Errorf("unknown slug: %v", err)
	}
	// Thumbnail: sent as image/webp, really JPEG → sniffed.
	data, ct, err := c.Thumbnail(ctx, base, "aaaa1111")
	if err != nil || ct != "image/jpeg" || !bytes.Equal(data, f.Photos[0].Reduced) {
		t.Errorf("thumbnail: %q %v", ct, err)
	}
	// Anonymous photo: the reduced copy, format sniffed, no name.
	d, err := c.Photo(ctx, base, "aaaa1111", "")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(d.Body)
	d.Close()
	if !bytes.Equal(got, f.Photos[0].Reduced) || d.Format != "jpeg" || d.Name != "" || f.LastPhotoQuery != "" {
		t.Errorf("anonymous photo: %d bytes, %q, %q", len(got), d.Format, d.Name)
	}
	// Sign-in: wrong password, then right.
	if _, err := c.SignIn(ctx, base, "ana", "wrong", false); code(err) != "sign_in_failed" {
		t.Errorf("wrong password: %v", err)
	}
	tok, err := c.SignIn(ctx, base, "ana", "secret", true)
	if err != nil || tok.Access == "" || tok.Refresh == "" {
		t.Fatalf("sign in: %+v %v", tok, err)
	}
	if f.LastSignIn["remember_me"] != true || f.LastSignIn["renewable"] != true {
		t.Errorf("remember flags not sent: %v", f.LastSignIn)
	}
	d, err = c.Photo(ctx, base, "bbbb2222", tok.Access)
	if err != nil {
		t.Fatal(err)
	}
	got, _ = io.ReadAll(d.Body)
	d.Close()
	if !bytes.Equal(got, f.Photos[1].Original) || d.Name != "IMG_0002.jpg" || f.LastPhotoQuery != "original=1" {
		t.Errorf("original: %d bytes, name %q", len(got), d.Name)
	}
	// Expired token → signed_out; renewal rotates the refresh token.
	f.ExpireAccess()
	if _, err := c.Photo(ctx, base, "bbbb2222", tok.Access); code(err) != "signed_out" {
		t.Errorf("expired: %v", err)
	}
	t2, err := c.Refresh(ctx, base, tok.Refresh)
	if err != nil || t2.Access == tok.Access || t2.Refresh == tok.Refresh {
		t.Fatalf("refresh: %+v %v", t2, err)
	}
	if _, err := c.Refresh(ctx, base, tok.Refresh); code(err) != "signed_out" {
		t.Errorf("old refresh token: %v", err)
	}
	// Tokens only went where they belong.
	if len(f.Bearers["/media/square_thumbnails/aaaa1111"]) != 0 {
		t.Error("a token was sent with a thumbnail request")
	}
}

func TestRedirectToOtherHostRefused(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("the other host was contacted")
	}))
	defer other.Close()
	f := lptest.New()
	defer f.Close()
	c := librephotos.New(librephotos.Options{AllowLoopback: true})
	base, slug, _ := librephotos.ParseLink(f.Link())
	// 127.0.0.1 vs localhost: another host name, same machine — still refused.
	f.RedirectAlbum = strings.Replace(other.URL, "127.0.0.1", "localhost", 1) + "/api/public/albums/s/" + lptest.Slug + "/"
	if _, err := c.Album(context.Background(), base, slug); code(err) != "refused_host" {
		t.Errorf("redirect to another host: %v", err)
	}
	// A redirect on the same host is followed.
	f.RedirectAlbum = ""
	same := httptest.NewServer(http.RedirectHandler(f.URL+"/api/public/albums/s/"+lptest.Slug+"/", http.StatusFound))
	defer same.Close()
	if _, err := c.Album(context.Background(), same.URL, slug); code(err) != "refused_host" {
		t.Errorf("redirect from a different port: %v", err)
	}
}

func TestLimitsAndAddresses(t *testing.T) {
	f := lptest.New()
	defer f.Close()
	base, slug, _ := librephotos.ParseLink(f.Link())
	f.AlbumPadding = librephotos.MaxAlbumJSON + 10
	c := librephotos.New(librephotos.Options{AllowLoopback: true})
	if _, err := c.Album(context.Background(), base, slug); code(err) != "too_large" {
		t.Errorf("huge album answer: %v", err)
	}
	f.AlbumPadding = 0
	// Server mode: loopback is refused at connect time.
	strict := librephotos.New(librephotos.Options{})
	if _, err := strict.Album(context.Background(), base, slug); code(err) != "refused_host" {
		t.Errorf("loopback in server mode: %v", err)
	}
	if f.Count("GET /api/public/albums/s/"+lptest.Slug+"/") != 1 {
		t.Errorf("requests: %v", f.Requests)
	}
	// Not LibrePhotos at all.
	html := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>")) }))
	defer html.Close()
	if _, err := c.Album(context.Background(), html.URL, slug); code(err) != "bad_answer" {
		t.Errorf("html answer: %v", err)
	}
	// Nobody listening.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	if _, err := c.Album(context.Background(), "http://"+addr, slug); code(err) != "unreachable" {
		t.Errorf("closed port: %v", err)
	}
	if _, _, err := c.Thumbnail(context.Background(), base, "../etc"); code(err) != "bad_request" {
		t.Errorf("bad hash: %v", err)
	}
}

func TestAccountsPersistOnlyRefreshToken(t *testing.T) {
	dir := t.TempDir()
	a := &librephotos.Accounts{Dir: dir}
	a.Set("http://h:3000", librephotos.Account{Username: "ana", Access: "ACCESS-TOKEN", Refresh: "REFRESH-TOKEN", Remember: false})
	if _, err := os.Stat(filepath.Join(dir, librephotos.FileName)); err == nil {
		t.Fatal("written without remember")
	}
	a.Set("http://h:3000", librephotos.Account{Username: "ana", Access: "ACCESS-TOKEN", Refresh: "REFRESH-TOKEN", Remember: true})
	data, err := os.ReadFile(filepath.Join(dir, librephotos.FileName))
	if err != nil || !bytes.Contains(data, []byte("REFRESH-TOKEN")) || bytes.Contains(data, []byte("ACCESS-TOKEN")) {
		t.Fatalf("file: %s %v", data, err)
	}
	b := &librephotos.Accounts{Dir: dir}
	acc, ok := b.Get("HTTP://H:3000")
	if !ok || acc.Username != "ana" || acc.Refresh != "REFRESH-TOKEN" || acc.Access != "" || !acc.Remember {
		t.Fatalf("reloaded: %+v %v", acc, ok)
	}
	b.Forget("http://h:3000")
	if _, err := os.Stat(filepath.Join(dir, librephotos.FileName)); err == nil {
		t.Error("file kept after sign out")
	}
	none := &librephotos.Accounts{}
	none.Set("http://h", librephotos.Account{Username: "x", Refresh: "r", Remember: true}) // Dir "": memory only
	if _, ok := none.Get("http://h"); !ok {
		t.Error("memory account lost")
	}
}
