package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"pliego/internal/edit"
	"pliego/internal/i18n"
	"pliego/internal/librephotos"
	"pliego/internal/media"
	"pliego/internal/project"
)

// Photos from a LibrePhotos server (docs/librephotos.md). The Pliego server
// does every request to LibrePhotos; the browser only talks to Pliego.
//
//	POST /api/librephotos/albums                 {link} → album (key, title, photos, account)
//	GET  /api/librephotos/albums/{key}/thumbs/{hash}     thumbnail (proxied, sniffed type)
//	POST /api/librephotos/albums/{key}/signin    {username, password, remember} → {account}
//	POST /api/librephotos/albums/{key}/signout   → {account}
//	POST /api/projects/{pid}/librephotos         {album, hash} (+ edit session) → Uploaded + quality
//
// An album key pins the LibrePhotos server named by the pasted link: the
// other endpoints only reach that server and only the photos of that album.
//
// Server mode (docs/librephotos.md §5): the same endpoints, but Pliego never
// connects to its own loopback addresses and never remembers a sign-in on
// disk (tokens live in memory until sign-out or restart). LAN addresses stay
// allowed, because a self-hosted LibrePhotos lives there; requests only go to
// fixed LibrePhotos paths and only answers that parse as LibrePhotos JSON or
// sniff as pictures come back, so the endpoints cannot read arbitrary pages.

// lpConfigDir is where remembered sign-ins go (desktop mode). Tests replace it.
var lpConfigDir = librephotos.DefaultDir

// lpAlbumTTL is how long a resolved album stays usable.
const lpAlbumTTL = 6 * time.Hour

// lpImportTimeout bounds the download of one photo.
const lpImportTimeout = 10 * time.Minute

type lpState struct {
	client   *librephotos.Client
	accounts *librephotos.Accounts
	remember bool

	mu     sync.Mutex
	albums map[string]*lpAlbum
	// renew serialises token renewals: LibrePhotos may rotate (and
	// blacklist) refresh tokens, so two parallel renewals would sign out.
	renew sync.Mutex
}

type lpAlbum struct {
	base    string
	title   string
	owner   string         // LibrePhotos user name of the album's owner
	index   map[string]int // hash → position (1-based)
	created time.Time
}

func (s *Server) routesLibrePhotos(m *http.ServeMux) {
	desktop := s.cfg.Mode != ModeServer
	st := &lpState{
		client:   librephotos.New(librephotos.Options{AllowLoopback: desktop}),
		accounts: &librephotos.Accounts{},
		albums:   map[string]*lpAlbum{},
	}
	if desktop {
		st.accounts.Dir = lpConfigDir()
		st.remember = st.accounts.Dir != ""
	}
	s.lp = st
	m.HandleFunc("POST /api/librephotos/albums", s.api(s.csrf(s.handleLPAlbum)))
	m.HandleFunc("GET /api/librephotos/albums/{key}/thumbs/{hash}", s.api(s.handleLPThumb))
	m.HandleFunc("POST /api/librephotos/albums/{key}/signin", s.api(s.csrf(s.handleLPSignIn)))
	m.HandleFunc("POST /api/librephotos/albums/{key}/signout", s.api(s.csrf(s.handleLPSignOut)))
	m.HandleFunc("POST /api/projects/{pid}/librephotos", s.api(s.csrf(s.handleLPImport)))
}

func lpErr(w http.ResponseWriter, r *http.Request, err error) {
	var le *librephotos.Error
	if errors.As(err, &le) {
		status := le.Status
		if status == 499 {
			status = http.StatusBadRequest
		}
		writeError(w, status, le.Code, le.In(i18n.FromRequest(r)), nil)
		return
	}
	writeError(w, http.StatusBadGateway, "unreachable", tr(r, "cannot reach the LibrePhotos server"), nil)
}

func newKey() string {
	b := make([]byte, 12)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// album returns a resolved album, writing the error when it is unknown.
func (s *Server) lpAlbum(w http.ResponseWriter, r *http.Request, key string) (*lpAlbum, bool) {
	s.lp.mu.Lock()
	defer s.lp.mu.Unlock()
	a := s.lp.albums[key]
	if a == nil || time.Since(a.created) > lpAlbumTTL {
		writeError(w, http.StatusNotFound, "album_expired", tr(r, "open the LibrePhotos link again"), nil)
		return nil, false
	}
	return a, true
}

func (s *Server) lpAccount(base string) map[string]any {
	acc, ok := s.lp.accounts.Get(base)
	return map[string]any{"server": base, "signed_in": ok, "username": acc.Username, "remembered": ok && acc.Remember,
		"can_remember": s.lp.remember}
}

func (s *Server) handleLPAlbum(w http.ResponseWriter, r *http.Request) {
	data, ok := readLimited(w, r, edit.MaxJSONBody)
	if !ok {
		return
	}
	var req struct {
		Link string `json:"link"`
	}
	if !decodeJSON(w, r, data, &req) {
		return
	}
	base, slug, err := librephotos.ParseLink(req.Link)
	if err != nil {
		lpErr(w, r, err)
		return
	}
	al, err := s.lp.client.Album(r.Context(), base, slug)
	if err != nil {
		lpErr(w, r, err)
		return
	}
	a := &lpAlbum{base: base, title: al.Title, owner: al.Owner, index: map[string]int{}, created: time.Now()}
	for i, p := range al.Photos {
		a.index[p.Hash] = i + 1
	}
	key := newKey()
	s.lp.mu.Lock()
	for k, old := range s.lp.albums { // keep a handful, drop expired ones
		if time.Since(old.created) > lpAlbumTTL || len(s.lp.albums) >= 32 {
			delete(s.lp.albums, k)
		}
	}
	s.lp.albums[key] = a
	s.lp.mu.Unlock()
	photos := make([]map[string]any, 0, len(al.Photos))
	for _, p := range al.Photos {
		photos = append(photos, map[string]any{"hash": p.Hash, "aspect": p.Aspect, "date": p.Date,
			"thumb": "/api/librephotos/albums/" + key + "/thumbs/" + p.Hash})
	}
	writeStatusJSON(w, http.StatusOK, map[string]any{"album": key, "server": base, "title": al.Title,
		"photos": photos, "videos": al.Videos, "account": s.lpAccount(base)})
}

func (s *Server) handleLPThumb(w http.ResponseWriter, r *http.Request) {
	a, ok := s.lpAlbum(w, r, r.PathValue("key"))
	if !ok {
		return
	}
	hash := r.PathValue("hash")
	if _, in := a.index[hash]; !in {
		writeError(w, http.StatusNotFound, "not_found", tr(r, "this photo is not in the album"), nil)
		return
	}
	data, ct, err := s.lp.client.Thumbnail(r.Context(), a.base, hash)
	if err != nil {
		lpErr(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("Cache-Control", "private, max-age=3600")
	w.Write(data)
}

func (s *Server) handleLPSignIn(w http.ResponseWriter, r *http.Request) {
	a, ok := s.lpAlbum(w, r, r.PathValue("key"))
	if !ok {
		return
	}
	data, ok := readLimited(w, r, 64<<10)
	if !ok {
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}
	if !decodeJSON(w, r, data, &req) {
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "bad_request", tr(r, "type your LibrePhotos user name and password"), nil)
		return
	}
	remember := req.Remember && s.lp.remember
	t, err := s.lp.client.SignIn(r.Context(), a.base, req.Username, req.Password, remember)
	if err != nil {
		lpErr(w, r, err)
		return
	}
	s.lp.accounts.Set(a.base, librephotos.Account{Username: req.Username, Access: t.Access, Refresh: t.Refresh, Remember: remember})
	writeStatusJSON(w, http.StatusOK, map[string]any{"account": s.lpAccount(a.base)})
}

func (s *Server) handleLPSignOut(w http.ResponseWriter, r *http.Request) {
	a, ok := s.lpAlbum(w, r, r.PathValue("key"))
	if !ok {
		return
	}
	s.lp.accounts.Forget(a.base)
	writeStatusJSON(w, http.StatusOK, map[string]any{"account": s.lpAccount(a.base)})
}

// lpRenew returns a working access token for base: the stored one when it
// differs from failed, else a renewed one. A refused refresh token forgets
// the sign-in ("signed_out").
func (s *Server) lpRenew(ctx context.Context, base, failed string) (string, error) {
	s.lp.renew.Lock()
	defer s.lp.renew.Unlock()
	acc, ok := s.lp.accounts.Get(base)
	if !ok {
		return "", &librephotos.Error{Status: http.StatusConflict, Code: "signed_out", Message: "you were signed out of LibrePhotos; sign in again", Msg: i18n.M("you were signed out of LibrePhotos; sign in again")}
	}
	if acc.Access != "" && acc.Access != failed {
		return acc.Access, nil // another request renewed it meanwhile
	}
	t, err := s.lp.client.Refresh(ctx, base, acc.Refresh)
	if err != nil {
		var le *librephotos.Error
		if errors.As(err, &le) && le.Code == "signed_out" {
			s.lp.accounts.Forget(base)
		}
		return "", err
	}
	acc.Access, acc.Refresh = t.Access, t.Refresh
	s.lp.accounts.Set(base, acc)
	return acc.Access, nil
}

// lpDownload starts the download of a photo: with the sign-in when there is
// one (renewing the token once), else anonymously.
func (s *Server) lpDownload(ctx context.Context, base, hash string) (*librephotos.Download, bool, error) {
	acc, ok := s.lp.accounts.Get(base)
	if !ok {
		d, err := s.lp.client.Photo(ctx, base, hash, "")
		return d, false, err
	}
	access := acc.Access
	var err error
	if access == "" {
		if access, err = s.lpRenew(ctx, base, ""); err != nil {
			return nil, true, err
		}
	}
	d, err := s.lp.client.Photo(ctx, base, hash, access)
	var le *librephotos.Error
	if errors.As(err, &le) && le.Code == "signed_out" {
		if access, err = s.lpRenew(ctx, base, access); err != nil {
			return nil, true, err
		}
		d, err = s.lp.client.Photo(ctx, base, hash, access)
	}
	return d, true, err
}

// lpUsable are the formats Pliego takes (editor.md §8.1).
var lpUsable = map[string]bool{media.FormatJPEG: true, media.FormatPNG: true, media.FormatTIFF: true,
	media.FormatGIF: true, media.FormatWebP: true, media.FormatBMP: true}

func (s *Server) handleLPImport(w http.ResponseWriter, r *http.Request) {
	data, ok := readLimited(w, r, edit.MaxJSONBody)
	if !ok {
		return
	}
	var req struct {
		Album string `json:"album"`
		Hash  string `json:"hash"`
	}
	if !decodeJSON(w, r, data, &req) {
		return
	}
	pid := r.PathValue("pid")
	a, ok := s.lpAlbum(w, r, req.Album)
	if !ok {
		return
	}
	pos, in := a.index[req.Hash]
	if !in {
		writeError(w, http.StatusNotFound, "not_found", tr(r, "this photo is not in the album"), nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), lpImportTimeout)
	defer cancel()
	d, signedIn, err := s.lpDownload(ctx, a.base, req.Hash)
	if err != nil {
		lpErr(w, r, err)
		return
	}
	defer func() { d.Close() }()
	// LibrePhotos gives the owner (and users it is shared with directly) the
	// original file, naming it when behind its nginx; anyone else gets a copy
	// without metadata, never named (docs/librephotos.md §4).
	quality := "reduced"
	if signedIn {
		quality = "copy" // signed in, but LibrePhotos may keep the original back
		acc, _ := s.lp.accounts.Get(a.base)
		if d.Name != "" || (a.owner != "" && strings.EqualFold(acc.Username, a.owner)) {
			quality = "original"
		}
	}
	var unusable string
	if signedIn && !lpUsable[d.Format] && (d.Format == media.FormatHEIC || d.Format == media.FormatAVIF) {
		// An iPhone original Pliego can't draw yet (ADR-023): take the copy
		// LibrePhotos makes for visitors instead, and say so.
		unusable = d.Format
		d.Close()
		if d, err = s.lp.client.Photo(ctx, a.base, req.Hash, ""); err != nil {
			lpErr(w, r, err)
			return
		}
		quality = "reduced"
	}
	name := d.Name
	if name == "" {
		title := a.title
		if title == "" {
			title = "LibrePhotos"
		}
		name = fmt.Sprintf("%s %03d%s", title, pos, librephotos.Ext(d.Format))
	}
	if d.Size > s.edit.MaxImageUpload {
		max := s.edit.MaxImageUpload
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", tr(r, "the photo is larger than %d MB", max>>20),
			map[string]any{"limit": max})
		return
	}
	res, err := s.edit.Upload(pid, r.Header.Get(SessionHeader), name, d.Body)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "unreachable", tr(r, "the photo took too long to download from LibrePhotos"), nil)
			return
		}
		s.editErr(w, r, err)
		return
	}
	out := map[string]any{"path": res.Path, "created": res.Created, "duplicate_of": res.DuplicateOf,
		"original_name": res.OriginalName, "media": res.Media, "quality": quality, "width": 0, "height": 0}
	if me, ok := res.Media.(project.MediaEntry); ok {
		out["width"], out["height"] = me.Width, me.Height
	}
	if unusable != "" {
		out["original_format"] = unusable
	}
	status := http.StatusOK
	if res.Created {
		status = http.StatusCreated
	}
	writeStatusJSON(w, status, out)
}
