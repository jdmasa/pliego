package server

// Download of a missing font into a book (docs/fonts.md): Google Fonts first, then Font Squirrel.
//
//	POST /api/projects/{pid}/fonts/fetch {family}  → 201 {family, files, added, source}
//
// Needs the book's edit session. Only runs when the user asks for one family; nothing is fetched by itself.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"pliego/internal/edit"
	"pliego/internal/fonts"
	"pliego/internal/i18n"
)

// fontClient replaces the HTTP client in tests (nil = the fetchers' default).
var fontClient *http.Client

func (s *Server) google() *fonts.Google {
	return &fonts.Google{CSSURL: s.cfg.GoogleFontsURL, UserAgent: "Pliego/" + Version, Client: fontClient}
}

func (s *Server) squirrel() *fonts.Squirrel {
	return &fonts.Squirrel{Base: s.cfg.FontSquirrelURL, UserAgent: "Pliego/" + Version, Client: fontClient}
}

func (s *Server) handleFontFetch(w http.ResponseWriter, r *http.Request) {
	if err := s.edit.CheckSession(r.PathValue("pid"), r.Header.Get(SessionHeader)); err != nil {
		s.editErr(w, r, err) // refused before anything is downloaded
		return
	}
	data, ok := readLimited(w, r, edit.MaxJSONBody)
	if !ok {
		return
	}
	var req struct {
		Family string `json:"family"`
	}
	if !decodeJSON(w, r, data, &req) {
		return
	}
	family := strings.TrimSpace(req.Family)
	if !fonts.ValidGoogleFamily(family) {
		writeError(w, http.StatusBadRequest, "bad_request", tr(r, "%s is not a font name the font sites could have", quote(family)), nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()

	// 1. Google Fonts.
	source := "Google Fonts"
	origin := "Google Fonts, https://fonts.google.com/specimen/" + url.PathEscape(family)
	licence := "open-source licence (SIL OFL or Apache 2.0, see the specimen page)"
	got, err := s.google().Fetch(ctx, family)
	gErr := err
	// 2. Font Squirrel, when Google does not have it (or cannot be reached).
	if err != nil {
		source = "Font Squirrel"
		page, lic := fonts.SquirrelPages(family)
		origin, licence = "Font Squirrel, "+page, "free for commercial use, see "+lic
		got, err = s.squirrel().Fetch(ctx, family)
	}
	if err != nil {
		if errors.Is(err, fonts.ErrNotFound) && errors.Is(gErr, fonts.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", tr(r, "the font %s is not on Google Fonts or Font Squirrel", quote(family)), nil)
			return
		}
		if errors.Is(err, fonts.ErrNotFound) { // Font Squirrel does not have it and Google failed: report Google's error
			err = gErr
		}
		s.cfg.Logger.Printf("font fetch %s: google: %v; font squirrel: %v", family, gErr, err)
		writeError(w, http.StatusBadGateway, "unavailable", tr(r, "the font could not be downloaded: %v", err), nil)
		return
	}
	files := make([]edit.FontFile, len(got))
	for i, f := range got {
		files[i] = edit.FontFile{Name: f.Name, Data: f.Data}
	}
	res, err := s.edit.StoreFonts(r.PathValue("pid"), r.Header.Get(SessionHeader), family, origin, licence, files)
	if err != nil {
		s.editErr(w, r, err)
		return
	}
	res.Source = source
	writeStatusJSON(w, http.StatusCreated, localize(i18n.FromRequest(r), res))
}
