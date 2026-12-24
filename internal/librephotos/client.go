// Package librephotos fetches photos from a self-hosted LibrePhotos server
// (docs/librephotos.md): the albums of public share links, sign-in with a
// LibrePhotos account (JWT), thumbnails and photo files.
//
// The protocol, verified against LibrePhotos (backend apps/backend, branch
// dev) and a real server:
//
//   - GET  {base}/api/public/albums/s/{slug}/ → {"results": {"title",
//     "grouped_photos": [{"items": [{"image_hash", "type", "aspectRatio",
//     "date"}]}]}} without sign-in.
//   - POST {base}/api/auth/token/obtain/ {"username", "password"} →
//     {"access", "refresh"}; POST {base}/api/auth/token/refresh/ {"refresh"}
//     → {"access"[, "refresh"]}.
//   - GET  {base}/media/photos/{hash}[?original=1]: with "Authorization:
//     Bearer <access>" (JWTCookieAuthentication reads the header first, then
//     the jwt cookie) of the owner, or of a user it is shared with directly,
//     the ORIGINAL file (media.py UnifiedMediaAccessView._serve_original_media
//     → _generate_response_original; ?original=1 skips an edited picture for
//     the owner), behind nginx with Content-Disposition naming it. Users who
//     see it through a library or album share that keeps originals back, and
//     anonymous visitors of a public album, get a copy without metadata
//     (_library_copy_response). The Content-Type header is not to be trusted
//     (a JPEG copy is sent as image/webp): the bytes are sniffed.
//   - GET  {base}/media/square_thumbnails/{hash} (and thumbnails_big): small
//     pictures, anonymous for photos of a public album.
//
// Every request goes to the server the user named, only: redirects to
// another host are refused, the dialer refuses link-local, multicast and
// unspecified addresses (and loopback unless allowed), bodies and times are
// limited.
package librephotos

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"syscall"
	"time"

	"pliego/internal/i18n"
	"pliego/internal/media"
)

// Limits.
const (
	MaxAlbumJSON  = 16 << 20 // album answer
	MaxThumbnail  = 8 << 20  // one thumbnail
	MaxAuthJSON   = 1 << 20  // token answers
	MaxPhotos     = 10000    // photos of one album
	headerTimeout = 30 * time.Second
	dialTimeout   = 10 * time.Second
	shortTimeout  = 30 * time.Second // album, sign-in, thumbnail
)

// Error is a failure the UI explains to the user.
type Error struct {
	Status  int    // HTTP status for Pliego's answer
	Code    string // bad_link, unreachable, refused_host, not_found, sign_in_failed, signed_out, too_large, bad_answer, throttled
	Message string
	Msg     i18n.Msg // Message as an English format (In)
}

func (e *Error) Error() string { return e.Message }

// In writes the message in lang.
func (e *Error) In(lang string) string {
	if e.Msg.IsZero() {
		return e.Message
	}
	return e.Msg.In(lang)
}

// errf returns an Error; en is an English format (catalog).
func errf(status int, code, en string, a ...any) *Error {
	m := i18n.M(en, a...)
	return &Error{Status: status, Code: code, Message: m.String(), Msg: m}
}

// errRefusedAddr is the dialer's refusal of a reserved address.
var errRefusedAddr = errors.New("address refused")

// Options configure a Client.
type Options struct {
	// AllowLoopback lets the client reach 127.0.0.0/8 and ::1 (desktop mode:
	// LibrePhotos may run on the same computer). Server mode leaves it off so
	// a Pliego server cannot be made to call its own local services.
	AllowLoopback bool
	// Transport replaces the HTTP transport (tests). The address checks and
	// the redirect rule apply only with the default transport and always,
	// respectively.
	Transport http.RoundTripper
}

// Client talks to LibrePhotos servers.
type Client struct {
	http          *http.Client
	allowLoopback bool
}

// New returns a Client.
func New(o Options) *Client {
	c := &Client{allowLoopback: o.AllowLoopback}
	tr := o.Transport
	if tr == nil {
		d := &net.Dialer{Timeout: dialTimeout, Control: c.control}
		tr = &http.Transport{
			Proxy:                 nil, // never through a proxy: the user's own server on the LAN
			DialContext:           d.DialContext,
			TLSHandshakeTimeout:   dialTimeout,
			ResponseHeaderTimeout: headerTimeout,
			MaxIdleConnsPerHost:   4,
			IdleConnTimeout:       60 * time.Second,
		}
	}
	c.http = &http.Client{Transport: tr, CheckRedirect: sameHostRedirect}
	return c
}

// control refuses addresses a LibrePhotos server cannot have. It runs on the
// resolved address, so a host name that resolves (or re-resolves) to such an
// address is refused too.
func (c *Client) control(network, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return errRefusedAddr
	}
	if !AddrAllowed(ip, c.allowLoopback) {
		return fmt.Errorf("%w: %s", errRefusedAddr, ip)
	}
	return nil
}

// AddrAllowed reports whether the client may connect to ip.
func AddrAllowed(ip net.IP, loopback bool) bool {
	switch {
	case ip.IsUnspecified(), ip.IsMulticast(), ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast(), ip.IsInterfaceLocalMulticast():
		return false
	case ip.IsLoopback():
		return loopback
	}
	return true
}

// sameHostRedirect follows at most 5 redirects, all on the first request's
// scheme and host.
func sameHostRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errf(http.StatusBadGateway, "bad_answer", "the LibrePhotos server redirected too often")
	}
	first := via[0].URL
	if !strings.EqualFold(req.URL.Host, first.Host) || req.URL.Scheme != first.Scheme {
		return errf(http.StatusBadGateway, "refused_host", "the LibrePhotos server sent Pliego to another address (%s); Pliego only talks to %s", req.URL.Host, first.Host)
	}
	// Never carry the token to anything but the same host (Go keeps it on
	// same-host redirects only, too).
	return nil
}

var slugRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// ParseLink reads a public album link such as
// http://192.0.2.10:3000/public/s/0123abcd4567 (or its API form
// …/api/public/albums/s/<slug>/). It returns the server's base URL (scheme,
// host and any path prefix, no trailing slash) and the slug.
func ParseLink(link string) (base, slug string, err error) {
	link = strings.TrimSpace(link)
	bad := errf(http.StatusBadRequest, "bad_link", "this is not a LibrePhotos album link; it looks like http://192.0.2.10:3000/public/s/0123abcd4567")
	if link == "" || len(link) > 2048 {
		return "", "", bad
	}
	if !strings.Contains(link, "://") {
		link = "http://" + link
	}
	u, err := url.Parse(link)
	if err != nil || u.Host == "" || u.User != nil {
		return "", "", bad
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", "", bad
	}
	p := u.EscapedPath()
	// The single-page app may keep its route in the fragment (#/public/s/…).
	if u.Fragment != "" && strings.Contains(u.Fragment, "/s/") {
		p = strings.TrimSuffix(p, "/") + "/" + strings.TrimPrefix(u.Fragment, "/")
	}
	var prefix string
	for _, marker := range []string{"/api/public/albums/s/", "/public/s/", "/public/albums/s/"} {
		if i := strings.Index(p, marker); i >= 0 {
			prefix, slug = p[:i], p[i+len(marker):]
			break
		}
	}
	slug = strings.Trim(slug, "/")
	if j := strings.IndexByte(slug, '/'); j >= 0 {
		slug = slug[:j]
	}
	if !slugRe.MatchString(slug) {
		return "", "", bad
	}
	prefix = strings.TrimRight(prefix, "/")
	if prefix != "" && path.Clean(prefix) != prefix {
		return "", "", bad
	}
	return u.Scheme + "://" + strings.ToLower(u.Host) + prefix, slug, nil
}

// Photo is one picture of an album.
type Photo struct {
	Hash   string  `json:"hash"`
	Aspect float64 `json:"aspect"` // width / height, 0 when unknown
	Date   string  `json:"date,omitempty"`
}

// Album is a public album.
type Album struct {
	Title  string  `json:"title"`
	Owner  string  `json:"owner"` // the owner's LibrePhotos user name
	Photos []Photo `json:"photos"`
	Videos int     `json:"videos"` // left out: Pliego takes still photos only
}

var hashRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// ValidHash reports whether h can be a LibrePhotos image hash or id.
func ValidHash(h string) bool { return hashRe.MatchString(h) }

func (c *Client) do(ctx context.Context, method, u string, body any, bearer string) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, errf(http.StatusBadRequest, "bad_link", "invalid address")
	}
	req.Header.Set("User-Agent", "Pliego")
	req.Header.Set("Accept", "application/json, image/*;q=0.9, */*;q=0.5")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, netErr(req.URL.Host, err)
	}
	return res, nil
}

func netErr(host string, err error) error {
	var le *Error
	if errors.As(err, &le) {
		return le
	}
	if errors.Is(err, errRefusedAddr) {
		return errf(http.StatusForbidden, "refused_host", "Pliego does not connect to %s (a local or reserved address)", host)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errf(http.StatusGatewayTimeout, "unreachable", "the LibrePhotos server at %s did not answer in time", host)
	}
	if errors.Is(err, context.Canceled) {
		return errf(499, "canceled", "canceled")
	}
	return errf(http.StatusBadGateway, "unreachable", "cannot reach the LibrePhotos server at %s", host)
}

func readJSON(res *http.Response, max int64, v any) error {
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil {
		return errf(http.StatusBadGateway, "unreachable", "the LibrePhotos server stopped answering")
	}
	if int64(len(data)) > max {
		return errf(http.StatusBadGateway, "too_large", "the LibrePhotos answer is too large")
	}
	if err := json.Unmarshal(data, v); err != nil {
		return errf(http.StatusBadGateway, "bad_answer", "this server did not answer like LibrePhotos")
	}
	return nil
}

// drain discards (a bounded part of) a body and closes it.
func drain(res *http.Response) {
	io.CopyN(io.Discard, res.Body, 64<<10)
	res.Body.Close()
}

// Album reads a public album.
func (c *Client) Album(ctx context.Context, base, slug string) (*Album, error) {
	ctx, cancel := context.WithTimeout(ctx, shortTimeout)
	defer cancel()
	res, err := c.do(ctx, http.MethodGet, base+"/api/public/albums/s/"+url.PathEscape(slug)+"/", nil, "")
	if err != nil {
		return nil, err
	}
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusUnauthorized:
		drain(res)
		return nil, errf(http.StatusNotFound, "not_found", "this album is not shared (any more), or the link is wrong")
	case res.StatusCode != http.StatusOK:
		drain(res)
		return nil, errf(http.StatusBadGateway, "bad_answer", "the LibrePhotos server answered %d", res.StatusCode)
	}
	var doc struct {
		Results *struct {
			Title string `json:"title"`
			Owner struct {
				Username string `json:"username"`
			} `json:"owner"`
			GroupedPhotos []struct {
				Items []struct {
					ID          string   `json:"id"`
					ImageHash   string   `json:"image_hash"`
					Type        string   `json:"type"`
					Video       *bool    `json:"video"`
					AspectRatio *float64 `json:"aspectRatio"`
					Date        string   `json:"date"`
					Removed     bool     `json:"removed"`
					InTrash     bool     `json:"in_trashcan"`
				} `json:"items"`
			} `json:"grouped_photos"`
		} `json:"results"`
	}
	if err := readJSON(res, MaxAlbumJSON, &doc); err != nil {
		return nil, err
	}
	if doc.Results == nil {
		return nil, errf(http.StatusBadGateway, "bad_answer", "this server did not answer like LibrePhotos")
	}
	a := &Album{Title: strings.TrimSpace(doc.Results.Title), Owner: doc.Results.Owner.Username, Photos: []Photo{}}
	seen := map[string]bool{}
	for _, g := range doc.Results.GroupedPhotos {
		for _, it := range g.Items {
			if it.Removed || it.InTrash || !ValidHash(it.ImageHash) || seen[it.ImageHash] {
				continue
			}
			if (it.Type != "" && it.Type != "image") || (it.Video != nil && *it.Video) {
				a.Videos++
				continue
			}
			seen[it.ImageHash] = true
			p := Photo{Hash: it.ImageHash, Date: it.Date}
			if it.AspectRatio != nil && *it.AspectRatio > 0 && *it.AspectRatio < 100 {
				p.Aspect = *it.AspectRatio
			}
			a.Photos = append(a.Photos, p)
			if len(a.Photos) > MaxPhotos {
				return nil, errf(http.StatusBadGateway, "too_large", "this album has more than %d photos", MaxPhotos)
			}
		}
	}
	return a, nil
}

// Tokens are a LibrePhotos sign-in.
type Tokens struct {
	Access  string
	Refresh string
}

// authFailure maps a refused sign-in or renewal. LibrePhotos' own error
// text is never shown as is.
func authFailure(res *http.Response) error {
	defer drain(res)
	switch res.StatusCode {
	case http.StatusUnauthorized, http.StatusBadRequest, http.StatusForbidden:
		return errf(http.StatusForbidden, "sign_in_failed", "the user name or password is not right")
	case http.StatusTooManyRequests:
		return errf(http.StatusTooManyRequests, "throttled", "too many sign-in attempts; wait a minute and try again")
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return errf(http.StatusBadGateway, "bad_answer", "this server does not offer LibrePhotos sign-in")
	}
	return errf(http.StatusBadGateway, "bad_answer", "the LibrePhotos server answered %d", res.StatusCode)
}

// SignIn asks for a token pair. remember asks LibrePhotos for a longer,
// renewable refresh token (servers that do not know the flags ignore them).
func (c *Client) SignIn(ctx context.Context, base, user, pass string, remember bool) (*Tokens, error) {
	ctx, cancel := context.WithTimeout(ctx, shortTimeout)
	defer cancel()
	body := map[string]any{"username": user, "password": pass}
	if remember {
		body["remember_me"] = true
		body["renewable"] = true
	}
	res, err := c.do(ctx, http.MethodPost, base+"/api/auth/token/obtain/", body, "")
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, authFailure(res)
	}
	var t struct {
		Access  string `json:"access"`
		Refresh string `json:"refresh"`
	}
	if err := readJSON(res, MaxAuthJSON, &t); err != nil {
		return nil, err
	}
	if t.Access == "" {
		return nil, errf(http.StatusBadGateway, "bad_answer", "this server did not answer like LibrePhotos")
	}
	return &Tokens{Access: t.Access, Refresh: t.Refresh}, nil
}

// Refresh renews the access token. A refused refresh token is "signed_out".
func (c *Client) Refresh(ctx context.Context, base, refresh string) (*Tokens, error) {
	if refresh == "" {
		return nil, errf(http.StatusConflict, "signed_out", "you were signed out of LibrePhotos; sign in again")
	}
	ctx, cancel := context.WithTimeout(ctx, shortTimeout)
	defer cancel()
	res, err := c.do(ctx, http.MethodPost, base+"/api/auth/token/refresh/", map[string]any{"refresh": refresh}, "")
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusBadRequest || res.StatusCode == http.StatusForbidden {
		drain(res)
		return nil, errf(http.StatusConflict, "signed_out", "you were signed out of LibrePhotos; sign in again")
	}
	if res.StatusCode != http.StatusOK {
		return nil, authFailure(res)
	}
	var t struct {
		Access  string `json:"access"`
		Refresh string `json:"refresh"`
	}
	if err := readJSON(res, MaxAuthJSON, &t); err != nil {
		return nil, err
	}
	if t.Access == "" {
		return nil, errf(http.StatusBadGateway, "bad_answer", "this server did not answer like LibrePhotos")
	}
	if t.Refresh == "" {
		t.Refresh = refresh
	}
	return &Tokens{Access: t.Access, Refresh: t.Refresh}, nil
}

// Thumbnail returns a small picture of a photo and its sniffed content type.
func (c *Client) Thumbnail(ctx context.Context, base, hash string) ([]byte, string, error) {
	if !ValidHash(hash) {
		return nil, "", errf(http.StatusBadRequest, "bad_request", "invalid photo")
	}
	ctx, cancel := context.WithTimeout(ctx, shortTimeout)
	defer cancel()
	var last error
	for _, kind := range []string{"square_thumbnails", "thumbnails_big"} {
		res, err := c.do(ctx, http.MethodGet, base+"/media/"+kind+"/"+url.PathEscape(hash), nil, "")
		if err != nil {
			return nil, "", err
		}
		if res.StatusCode != http.StatusOK {
			drain(res)
			last = errf(http.StatusNotFound, "not_found", "no thumbnail")
			continue
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, MaxThumbnail+1))
		res.Body.Close()
		if err != nil {
			return nil, "", netErr(res.Request.URL.Host, err)
		}
		if len(data) > MaxThumbnail {
			return nil, "", errf(http.StatusBadGateway, "too_large", "the thumbnail is too large")
		}
		ct := map[string]string{media.FormatJPEG: "image/jpeg", media.FormatPNG: "image/png", media.FormatWebP: "image/webp",
			media.FormatGIF: "image/gif"}[media.Sniff(data)]
		if ct == "" {
			last = errf(http.StatusBadGateway, "bad_answer", "the thumbnail is not a picture")
			continue
		}
		return data, ct, nil
	}
	return nil, "", last
}

// Download is a photo file being fetched.
type Download struct {
	Body   io.Reader // the bytes; read them before Close
	Name   string    // the file name LibrePhotos gave (originals), else ""
	Format string    // sniffed: jpeg, png, webp, heic, …
	Size   int64     // Content-Length, -1 when unknown
	closer io.Closer
}

// Close ends the download.
func (d *Download) Close() error { return d.closer.Close() }

// Photo starts the download of a photo file: the original with the access
// token of a user who may see it, else (bearer "") the copy anonymous
// visitors get. A refused token is "signed_out" (refresh and retry).
//
// With a token it asks for ?original=1: the owner of a photo edited in
// LibrePhotos then gets the untouched original, not the edited picture
// (LibrePhotos ignores the parameter for anyone else).
func (c *Client) Photo(ctx context.Context, base, hash, bearer string) (*Download, error) {
	if !ValidHash(hash) {
		return nil, errf(http.StatusBadRequest, "bad_request", "invalid photo")
	}
	u := base + "/media/photos/" + url.PathEscape(hash)
	if bearer != "" {
		u += "?original=1"
	}
	res, err := c.do(ctx, http.MethodGet, u, nil, bearer)
	if err != nil {
		return nil, err
	}
	switch {
	case res.StatusCode == http.StatusUnauthorized && bearer != "":
		drain(res)
		return nil, errf(http.StatusConflict, "signed_out", "you were signed out of LibrePhotos; sign in again")
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusUnauthorized:
		drain(res)
		return nil, errf(http.StatusNotFound, "not_found", "LibrePhotos does not give this photo (any more)")
	case res.StatusCode != http.StatusOK:
		drain(res)
		return nil, errf(http.StatusBadGateway, "bad_answer", "the LibrePhotos server answered %d", res.StatusCode)
	}
	br := bufio.NewReaderSize(res.Body, 64<<10)
	head, _ := br.Peek(64)
	d := &Download{Body: br, Format: media.Sniff(head), Size: res.ContentLength, closer: res.Body}
	if _, params, err := mime.ParseMediaType(res.Header.Get("Content-Disposition")); err == nil {
		d.Name = path.Base(strings.ReplaceAll(params["filename"], "\\", "/"))
		if d.Name == "." || d.Name == "/" {
			d.Name = ""
		}
	}
	return d, nil
}

// Ext is the usual file extension of a sniffed format ("" when unknown).
func Ext(format string) string {
	switch format {
	case media.FormatJPEG:
		return ".jpg"
	case media.FormatTIFF:
		return ".tif"
	case media.FormatUnknown, "":
		return ""
	}
	return "." + format
}
