package fonts

// Google Fonts download (architecture §5.1 step 3, docs/fonts.md): only when the user asks for one family. The CSS
// API is asked with a non-browser User-Agent, so it answers with TrueType URLs on fonts.gstatic.com; those files are
// downloaded, checked (they must parse and belong to the family) and returned. Storing them is internal/edit's job.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// MaxGoogleFontFile bounds one downloaded font file.
const MaxGoogleFontFile = 16 << 20

// ErrNotFound means the source has no family by that name.
var ErrNotFound = errors.New("font not found")

// Downloaded is one downloaded face (Google Fonts or Font Squirrel).
type Downloaded struct {
	Name   string // file name to store, e.g. "Open-Sans-BoldItalic.ttf"
	Data   []byte
	Weight int
	Style  string // normal | italic
}

// Google downloads families from Google Fonts.
type Google struct {
	CSSURL    string // default https://fonts.googleapis.com/css2
	UserAgent string // default "Pliego"
	Client    *http.Client
}

var familyRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ]{0,62}[A-Za-z0-9]$|^[A-Za-z0-9]$`)

// ValidGoogleFamily reports whether s can be a Google Fonts family name (letters, digits, single spaces).
func ValidGoogleFamily(s string) bool { return familyRe.MatchString(s) && !strings.Contains(s, "  ") }

var (
	faceRe   = regexp.MustCompile(`(?s)@font-face\s*\{(.*?)\}`)
	styleRe  = regexp.MustCompile(`font-style:\s*(normal|italic)`)
	weightRe = regexp.MustCompile(`font-weight:\s*(\d{3})`)
	srcRe    = regexp.MustCompile(`src:\s*url\((https://fonts\.gstatic\.com/[^)\s'"]+)\)\s*format\('truetype'\)`)
)

// Fetch downloads the regular, bold, italic and bold italic faces of family (those that exist).
func (g *Google) Fetch(ctx context.Context, family string) ([]Downloaded, error) {
	family = strings.TrimSpace(family)
	if !ValidGoogleFamily(family) {
		return nil, ErrNotFound
	}
	css, err := g.css(ctx, family)
	if err != nil {
		return nil, err
	}
	type want struct {
		url    string
		weight int
		style  string
	}
	var wants []want
	seen := map[string]bool{}
	for _, m := range faceRe.FindAllStringSubmatch(css, -1) {
		body := m[1]
		s, w, u := styleRe.FindStringSubmatch(body), weightRe.FindStringSubmatch(body), srcRe.FindStringSubmatch(body)
		if s == nil || w == nil || u == nil {
			continue
		}
		wt, _ := strconv.Atoi(w[1])
		key := s[1] + w[1]
		if seen[key] || (wt != 400 && wt != 700) {
			continue
		}
		seen[key] = true
		wants = append(wants, want{u[1], wt, s[1]})
	}
	if len(wants) == 0 {
		return nil, ErrNotFound
	}
	var out []Downloaded
	for _, w := range wants {
		data, err := g.get(ctx, w.url, MaxGoogleFontFile)
		if err != nil {
			return nil, err
		}
		faces, err := ParseFont(bytes.NewReader(data), int64(len(data)), "")
		if err != nil || len(faces) == 0 {
			return nil, fmt.Errorf("Google Fonts sent a file that is not a font")
		}
		if !strings.EqualFold(faces[0].Family, family) && !strings.HasPrefix(strings.ToLower(faces[0].Family), strings.ToLower(family)) {
			return nil, fmt.Errorf("Google Fonts sent the font %q instead of %q", faces[0].Family, family)
		}
		out = append(out, Downloaded{Name: googleFileName(family, w.weight, w.style), Data: data, Weight: w.weight, Style: w.style})
	}
	return out, nil
}

// css asks for the four usual faces; a family without some of them answers 400, so fewer are asked next.
func (g *Google) css(ctx context.Context, family string) (string, error) {
	base := g.CSSURL
	if base == "" {
		base = "https://fonts.googleapis.com/css2"
	}
	name := url.QueryEscape(family)
	for _, spec := range []string{":ital,wght@0,400;0,700;1,400;1,700", ":wght@400;700", ":ital@0;1", ""} {
		data, err := g.get(ctx, base+"?family="+name+spec, 1<<20)
		var se *statusError
		if errors.As(err, &se) && (se.code == http.StatusBadRequest || se.code == http.StatusNotFound) {
			continue
		}
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	return "", ErrNotFound
}

type statusError struct{ code int }

func (e *statusError) Error() string { return fmt.Sprintf("the font site answered %d", e.code) }

func (g *Google) get(ctx context.Context, u string, limit int64) ([]byte, error) {
	return fetchURL(ctx, g.Client, g.UserAgent, u, limit) // not a browser User-Agent: the CSS lists TrueType files
}

// fetchURL GETs u with User-Agent ua (default "Pliego") and returns at most limit bytes; a non-200 answer is a
// *statusError. Shared by the Google Fonts and Font Squirrel fetchers.
func fetchURL(ctx context.Context, cl *http.Client, ua, u string, limit int64) ([]byte, error) {
	if cl == nil {
		cl = &http.Client{Timeout: 60 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	if ua == "" {
		ua = "Pliego"
	}
	req.Header.Set("User-Agent", ua)
	res, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, &statusError{res.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("the downloaded file is too large")
	}
	return data, nil
}

// googleFileName is "<Family-With-Dashes>-<Regular|Bold|Italic|BoldItalic>.ttf".
func googleFileName(family string, weight int, style string) string {
	n := "Regular"
	switch {
	case weight >= 700 && style == "italic":
		n = "BoldItalic"
	case weight >= 700:
		n = "Bold"
	case style == "italic":
		n = "Italic"
	}
	return strings.ReplaceAll(family, " ", "-") + "-" + n + ".ttf"
}
