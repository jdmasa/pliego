package fonts

// Font Squirrel download (docs/fonts.md): the second place Pliego looks for a missing font, after Google Fonts.
// Font Squirrel lists only fonts that are free for commercial use and has a public API:
//
//	GET https://www.fontsquirrel.com/api/familyinfo/<family-urlname>  → [{family_name, style_name, filename, …}]
//	GET https://www.fontsquirrel.com/fonts/download/<family-urlname>    → a ZIP with the font files
//
// Only .ttf/.otf files are taken from the ZIP (never its paths); each must parse as a font of the family.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// Font Squirrel limits.
const (
	MaxSquirrelZip   = 32 << 20
	MaxSquirrelFiles = 12
)

// Squirrel downloads families from Font Squirrel.
type Squirrel struct {
	Base      string // default https://www.fontsquirrel.com
	UserAgent string // default "Pliego"
	Client    *http.Client
}

// SquirrelURLName is the family's name in Font Squirrel URLs ("Komika Text" → "Komika-Text").
func SquirrelURLName(family string) string {
	return strings.ReplaceAll(strings.TrimSpace(family), " ", "-")
}

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]+`)

// Fetch downloads the faces of family. ErrNotFound when Font Squirrel does not have it.
func (s *Squirrel) Fetch(ctx context.Context, family string) ([]Downloaded, error) {
	family = strings.TrimSpace(family)
	if !ValidGoogleFamily(family) { // the same simple names: letters, digits, single spaces
		return nil, ErrNotFound
	}
	base := s.Base
	if base == "" {
		base = "https://www.fontsquirrel.com"
	}
	urlName := url.PathEscape(SquirrelURLName(family))
	info, err := fetchURL(ctx, s.Client, s.UserAgent, base+"/api/familyinfo/"+strings.ToLower(urlName), 1<<20)
	var se *statusError
	if errors.As(err, &se) && se.code == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var faces []struct {
		Family   string `json:"family_name"`
		Style    string `json:"style_name"`
		Filename string `json:"filename"`
		URLName  string `json:"family_urlname"`
	}
	if json.Unmarshal(info, &faces) != nil || len(faces) == 0 || !strings.EqualFold(faces[0].Family, family) {
		return nil, ErrNotFound // an unknown family answers an empty list (or something else)
	}
	style := map[string]string{} // file name in the ZIP (lower case) → style name
	for _, f := range faces {
		style[strings.ToLower(f.Filename)] = f.Style
	}
	dl := faces[0].URLName
	if dl == "" {
		dl = SquirrelURLName(family)
	}
	data, err := fetchURL(ctx, s.Client, s.UserAgent, base+"/fonts/download/"+url.PathEscape(dl), MaxSquirrelZip)
	if errors.As(err, &se) && se.code == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("Font Squirrel sent a file that is not a ZIP")
	}
	var out []Downloaded
	// A download can bundle related families ("Komika Text Tight" next to "Komika Text"): keep the files of
	// exactly this family, or, when there are none, those whose family starts with its name.
	type cand struct {
		base, ext string
		data      []byte
		face      Face
		exact     bool
	}
	var cands []cand
	for _, zf := range zr.File {
		base := path.Base(strings.ReplaceAll(zf.Name, `\`, "/"))
		ext := strings.ToLower(path.Ext(base))
		if (ext != ".ttf" && ext != ".otf") || strings.HasPrefix(base, ".") || zf.UncompressedSize64 > MaxGoogleFontFile {
			continue
		}
		if len(cands) >= 4*MaxSquirrelFiles {
			break
		}
		rc, err := zf.Open()
		if err != nil {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(rc, MaxGoogleFontFile+1))
		rc.Close()
		if err != nil || len(b) > MaxGoogleFontFile {
			continue
		}
		parsed, err := ParseFont(bytes.NewReader(b), int64(len(b)), "")
		if err != nil || len(parsed) == 0 {
			continue
		}
		exact := strings.EqualFold(parsed[0].Family, family)
		if !exact && !strings.HasPrefix(strings.ToLower(parsed[0].Family), strings.ToLower(family)) {
			continue
		}
		cands = append(cands, cand{base, ext, b, parsed[0], exact})
	}
	anyExact := false
	for _, c := range cands {
		anyExact = anyExact || c.exact
	}
	used := map[string]bool{}
	for _, c := range cands {
		if (anyExact && !c.exact) || len(out) >= MaxSquirrelFiles {
			continue
		}
		st := ""
		if c.exact {
			st = style[strings.ToLower(c.base)]
		}
		if st == "" {
			st = c.face.Subfamily
		}
		st = nonAlnum.ReplaceAllString(st, "")
		if st == "" {
			st = "Regular"
		}
		stem := nonAlnum.ReplaceAllString(c.face.Family, "-") // the file's own family ("Komika-Text-Tight" when bundled)
		if c.exact {
			stem = nonAlnum.ReplaceAllString(family, "-")
		}
		name := stem + "-" + st
		for i := 2; used[strings.ToLower(name)]; i++ {
			name = fmt.Sprintf("%s-%s%d", stem, st, i)
		}
		used[strings.ToLower(name)] = true
		sty := "normal"
		if c.face.Italic {
			sty = "italic"
		}
		out = append(out, Downloaded{Name: name + c.ext, Data: c.data, Weight: c.face.Weight, Style: sty})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("the Font Squirrel download has no font files of %q", family)
	}
	return out, nil
}

// SquirrelPages returns the family's page and licence page on Font Squirrel.
func SquirrelPages(family string) (page, licence string) {
	n := url.PathEscape(SquirrelURLName(family))
	return "https://www.fontsquirrel.com/fonts/" + n, "https://www.fontsquirrel.com/license/" + n
}
