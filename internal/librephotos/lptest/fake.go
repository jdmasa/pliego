// Package lptest is a fake LibrePhotos server for tests: a public album, JWT
// sign-in with renewal and rotation, originals for the signed-in owner and
// reduced copies (sent with a wrong Content-Type, as the real server does)
// for anonymous visitors.
package lptest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
)

// Slug is the share slug of the fake album.
const Slug = "0123abcd4567"

// Photo is one photo of the fake album.
type Photo struct {
	Hash     string
	Original []byte // served to the signed-in owner
	Name     string // Content-Disposition file name of the original
	Reduced  []byte // served to anonymous visitors (and as thumbnails)
	Video    bool
}

// Fake is the server. Change its fields before the requests.
type Fake struct {
	*httptest.Server
	Title    string
	Photos   []Photo
	User     string
	Password string
	// RedirectAlbum, when set, answers the album request with a redirect there.
	RedirectAlbum string
	// RefuseRefresh makes every renewal fail (the refresh token expired).
	RefuseRefresh bool
	// AlbumPadding adds that many bytes of JSON whitespace to the album answer.
	AlbumPadding int

	mu      sync.Mutex
	n       int
	access  string
	refresh string
	// Requests counts requests by "METHOD path".
	Requests map[string]int
	// Bearers lists the bearer tokens received, by path.
	Bearers map[string][]string
	// LastSignIn is the body of the last sign-in request (without password).
	LastSignIn map[string]any
	// LastPhotoQuery is the query string of the last /media/photos/ request.
	LastPhotoQuery string
	// NoDisposition leaves Content-Disposition out of originals (LibrePhotos
	// serving files itself, without its nginx).
	NoDisposition bool
}

// JPEG returns a small JPEG of w × h pixels.
func JPEG(w, h int, seed uint8) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(i/7) + seed
	}
	img.Set(0, 0, color.RGBA{seed, 1, 2, 255})
	var b bytes.Buffer
	jpeg.Encode(&b, img, nil)
	return b.Bytes()
}

// HEIC returns bytes that sniff as HEIC (not a real picture).
func HEIC() []byte {
	return append([]byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic"), make([]byte, 64)...)
}

// New starts a fake server with three photos and one video, user "ana" /
// "secret".
func New() *Fake {
	f := &Fake{Title: "Summer 2024", User: "ana", Password: "secret", Requests: map[string]int{}, Bearers: map[string][]string{}}
	f.Photos = []Photo{
		{Hash: "aaaa1111", Original: JPEG(64, 48, 1), Name: "IMG_0001.jpg", Reduced: JPEG(32, 24, 1)},
		{Hash: "bbbb2222", Original: JPEG(48, 64, 2), Name: "IMG_0002.jpg", Reduced: JPEG(24, 32, 2)},
		{Hash: "cccc3333", Original: JPEG(40, 40, 3), Name: "IMG_0003.jpg", Reduced: JPEG(20, 20, 3)},
		{Hash: "dddd4444", Video: true},
	}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	return f
}

// Link is the public link of the album.
func (f *Fake) Link() string { return f.URL + "/public/s/" + Slug }

// ExpireAccess makes the current access token invalid (renewal still works).
func (f *Fake) ExpireAccess() {
	f.mu.Lock()
	f.access = "expired-" + f.access
	f.mu.Unlock()
}

// Access is the current valid access token.
func (f *Fake) Access() string { f.mu.Lock(); defer f.mu.Unlock(); return f.access }

// Refresh is the current valid refresh token.
func (f *Fake) Refresh() string { f.mu.Lock(); defer f.mu.Unlock(); return f.refresh }

// Count returns how often "METHOD path" was requested.
func (f *Fake) Count(key string) int { f.mu.Lock(); defer f.mu.Unlock(); return f.Requests[key] }

func (f *Fake) photo(hash string) *Photo {
	for i := range f.Photos {
		if f.Photos[i].Hash == hash {
			return &f.Photos[i]
		}
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Requests[r.Method+" "+r.URL.Path]++
	bearer := ""
	if a := r.Header.Get("Authorization"); strings.HasPrefix(a, "Bearer ") {
		bearer = a[7:]
		f.Bearers[r.URL.Path] = append(f.Bearers[r.URL.Path], bearer)
	}
	p := r.URL.Path
	switch {
	case r.Method == "GET" && (p == "/api/public/albums/s/"+Slug+"/" || p == "/api/public/albums/s/"+Slug):
		if f.RedirectAlbum != "" {
			http.Redirect(w, r, f.RedirectAlbum, http.StatusFound)
			return
		}
		items := []map[string]any{}
		for _, ph := range f.Photos {
			typ := "image"
			if ph.Video {
				typ = "video"
			}
			items = append(items, map[string]any{"id": "id-" + ph.Hash, "image_hash": ph.Hash, "url": ph.Hash, "type": typ,
				"aspectRatio": 0.75, "date": "2025-02-16T00:00:00+00:00", "removed": false, "in_trashcan": false})
		}
		doc := map[string]any{"results": map[string]any{"id": 1, "title": f.Title, "owner": map[string]any{"id": 1, "username": f.User}, "grouped_photos": []any{
			map[string]any{"date": "2025-02-16", "location": "", "items": items}}}, "sharing_settings": map[string]any{}}
		data, _ := json.Marshal(doc)
		w.Header().Set("Content-Type", "application/json")
		w.Write(data)
		w.Write(bytes.Repeat([]byte(" "), f.AlbumPadding))
	case strings.HasPrefix(p, "/api/public/albums/s/"):
		writeJSON(w, 404, map[string]any{"errors": []any{map[string]any{"field": "detail", "message": "Not found."}}})
	case r.Method == "POST" && p == "/api/auth/token/obtain/":
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		pw := body["password"]
		delete(body, "password")
		f.LastSignIn = body
		if body["username"] != f.User || pw != f.Password {
			writeJSON(w, 401, map[string]any{"errors": []any{map[string]any{"field": "detail", "message": "No active account found with the given credentials"}}})
			return
		}
		f.n++
		f.access, f.refresh = fmt.Sprintf("access-%d", f.n), fmt.Sprintf("refresh-%d", f.n)
		writeJSON(w, 200, map[string]any{"access": f.access, "refresh": f.refresh})
	case r.Method == "POST" && p == "/api/auth/token/refresh/":
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if f.RefuseRefresh || f.refresh == "" || body["refresh"] != f.refresh {
			writeJSON(w, 401, map[string]any{"errors": []any{map[string]any{"field": "detail", "message": "Token is invalid"}}})
			return
		}
		f.n++
		f.access, f.refresh = fmt.Sprintf("access-%d", f.n), fmt.Sprintf("refresh-%d", f.n) // rotation
		writeJSON(w, 200, map[string]any{"access": f.access, "refresh": f.refresh})
	case r.Method == "GET" && strings.HasPrefix(p, "/media/photos/"):
		ph := f.photo(strings.TrimPrefix(p, "/media/photos/"))
		f.LastPhotoQuery = r.URL.RawQuery
		if bearer != "" && (bearer != f.access || f.access == "") {
			w.WriteHeader(401)
			return
		}
		if ph == nil || ph.Video {
			w.WriteHeader(404)
			return
		}
		if bearer != "" {
			w.Header().Set("Content-Type", "image/jpeg")
			if !f.NoDisposition {
				w.Header().Set("Content-Disposition", `inline; filename="`+ph.Name+`"`)
			}
			w.Write(ph.Original)
			return
		}
		w.Header().Set("Content-Type", "image/webp") // the real server's lie
		w.Write(ph.Reduced)
	case r.Method == "GET" && strings.HasPrefix(p, "/media/square_thumbnails/"):
		ph := f.photo(strings.TrimPrefix(p, "/media/square_thumbnails/"))
		if ph == nil || ph.Video {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "image/webp")
		w.Write(ph.Reduced)
	default:
		w.WriteHeader(404)
	}
}
