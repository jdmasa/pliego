package project

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"pliego/internal/fonts"
	"pliego/internal/geometry"
	"pliego/internal/i18n"
	"pliego/internal/media"
	"pliego/internal/model"
)

// MediaEntry is one image of the project (architecture §4.1 Media).
type MediaEntry struct {
	Path          string `json:"path"`
	Format        string `json:"format"`
	Width         int    `json:"width"`
	Height        int    `json:"height"`
	Orientation   int    `json:"orientation"`
	ICC           bool   `json:"icc"`
	Alpha         bool   `json:"alpha"`
	Bytes         int64  `json:"bytes"`
	Modified      string `json:"modified"`
	Taken         string `json:"taken,omitempty"` // EXIF shot date, camera local time "2006-01-02T15:04:05"
	BrowserNative bool   `json:"browser_native"`
	Used          int    `json:"used"`
}

// Analysis is a fully checked project.
type Analysis struct {
	Project  *model.Project
	Infos    []geometry.SpreadInfo
	Media    []MediaEntry
	Fonts    *fonts.Resolution
	Problems []model.Problem
	Modified time.Time

	media map[string]media.Info
}

// Info returns the SpreadInfo of a spread id.
func (a *Analysis) Info(id string) (geometry.SpreadInfo, bool) {
	for _, in := range a.Infos {
		if in.ID == id {
			return in, true
		}
	}
	return geometry.SpreadInfo{}, false
}

// SpreadProblems returns the problems that belong to one spread.
func (a *Analysis) SpreadProblems(id string) []model.Problem {
	out := []model.Problem{}
	for _, p := range a.Problems {
		if p.Spread == id {
			out = append(out, p)
		}
	}
	return out
}

// MediaInfo returns the probe result of a project-relative image path.
func (a *Analysis) MediaInfo(rel string) (media.Info, bool) {
	in, ok := a.media[rel]
	return in, ok
}

var imageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".jpe": true, ".png": true, ".gif": true, ".webp": true, ".tif": true,
	".tiff": true, ".bmp": true, ".heic": true, ".heif": true, ".avif": true,
}

type ref struct {
	spread, element, file, key, path string
	line                             int
	baked                            bool // the element renders baked
	photo                            bool
	el                               *model.Element
}

// Analyze loads and checks a project folder. The resolver may be nil
// (fonts are then reported as project or missing only).
func Analyze(dir, pid string, resolver *fonts.Resolver) (*Analysis, error) {
	p, err := model.Load(dir)
	if err != nil {
		return nil, err
	}
	a := &Analysis{Project: p, Media: []MediaEntry{}, media: map[string]media.Info{}}
	a.Modified = modified(p.Dir)
	if p.Book == nil {
		a.Problems = p.AllProblems()
		a.Fonts = &fonts.Resolution{Faces: []fonts.FontFace{}, Families: []fonts.FamilyStatus{}}
		return a, nil
	}
	b := p.Book
	extra := map[string][]model.Problem{} // per spread id; "" = project-wide

	// Geometry.
	for _, e := range p.Spreads {
		in := geometry.Info(b, p.Layout, e.ID, e.Type, e.FirstPage)
		if e.Doc != nil {
			rev := e.Doc.Rev
			in.Rev = &rev
			if e.Doc.Err != nil {
				l, c := e.Doc.Err.Line, e.Doc.Err.Column
				in.Error = &geometry.SpreadError{Code: model.CodeYAML, Message: e.Doc.Err.Message, Line: &l, Column: &c}
			}
		} else {
			in.Error = geometry.NewSpreadError(model.CodeMissingFile, "spreads/%s.yaml does not exist", e.ID)
		}
		a.Infos = append(a.Infos, in)
	}

	// References from spreads.
	var refs []ref
	for _, e := range p.Spreads {
		if e.Spread == nil {
			continue
		}
		file := e.Doc.Path
		for _, pth := range e.Spread.Background.Paths() {
			refs = append(refs, ref{spread: e.ID, file: file, key: "background", path: pth})
		}
		for _, el := range e.Spread.Elements {
			if el.Raw != nil {
				// Extension elements: only a baked raster is understood.
				if bk, ok := el.Raw.Get("baked"); ok {
					if m, ok := bk.(*model.OMap); ok {
						if f, ok := m.Get("file"); ok {
							if s, ok := f.(string); ok && model.ValidRelPath(s) == nil {
								refs = append(refs, ref{spread: e.ID, element: el.ID, file: file, line: el.Line, key: "baked.file", path: s, baked: true, el: el})
							}
						}
					}
				}
				continue
			}
			for _, pr := range el.Paths() {
				refs = append(refs, ref{spread: e.ID, element: el.ID, file: file, line: el.Line, key: pr.Key, path: pr.Path,
					baked: el.Render == "baked", photo: el.Type == "photo" && pr.Key == "src", el: el})
			}
		}
	}

	// Media files under images/ and assets/.
	used := map[string]int{}
	for _, r := range refs {
		used[r.path]++
	}
	paths := map[string]bool{}
	for _, top := range []string{"images", "assets"} {
		root := filepath.Join(p.Dir, top)
		filepath.WalkDir(root, func(fp string, de fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if strings.HasPrefix(de.Name(), ".") {
				if de.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if de.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(p.Dir, fp)
			if err != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			if imageExts[strings.ToLower(path.Ext(rel))] || used[rel] > 0 {
				paths[rel] = true
			}
			return nil
		})
	}
	for _, r := range refs {
		if !strings.HasPrefix(r.path, "images/") && !strings.HasPrefix(r.path, "assets/") {
			paths[r.path] = true
		}
	}

	exists := map[string]bool{}
	escapes := map[string]bool{}
	for rel := range paths {
		abs, _, err := ResolveFile(p.Dir, rel)
		if err != nil {
			if errors.Is(err, ErrForbidden) {
				escapes[rel] = true
			}
			continue
		}
		exists[rel] = true
		in, err := media.Probe(abs)
		if err != nil {
			continue
		}
		a.media[rel] = in
		a.Media = append(a.Media, MediaEntry{
			Path: rel, Format: in.Format, Width: in.Width, Height: in.Height, Orientation: in.Orientation,
			ICC: in.ICC, Alpha: in.Alpha, Bytes: in.Bytes, Modified: in.ModTime.UTC().Format(time.RFC3339),
			Taken: in.Taken, BrowserNative: in.BrowserNative, Used: used[rel],
		})
		if in.Format == media.FormatUnknown || in.Err != "" {
			if in.Err == "" {
				extra[""] = append(extra[""], model.Problemf(model.LevelWarning, model.CodeUnsupported, rel, 0, "", "",
					"%s: not a recognised image format", rel))
			} else { // the decoder's own words stay English
				extra[""] = append(extra[""], model.Problem{Level: model.LevelWarning, Code: model.CodeUnsupported, File: rel,
					Message: fmt.Sprintf("%s: %s", rel, in.Err)})
			}
		}
		if strings.HasPrefix(rel, "images/") && used[rel] == 0 {
			extra[""] = append(extra[""], model.Problemf(model.LevelInfo, model.CodeUnusedImage, rel, 0, "", "",
				"%s is not used in any spread", rel))
		}
	}
	sort.Slice(a.Media, func(i, j int) bool { return a.Media[i].Path < a.Media[j].Path })

	// Reference checks.
	dpi := b.Export.DPI
	for _, r := range refs {
		pr := func(level, code, en string, args ...any) {
			extra[r.spread] = append(extra[r.spread], model.Problemf(level, code, r.file, r.line, r.spread, r.element, en, args...))
		}
		switch {
		case escapes[r.path]:
			pr(model.LevelError, model.CodeInvalidValue, "%s: %s leads outside the project folder (symlink)", r.key, r.path)
			continue
		case !exists[r.path]:
			if r.key == "baked.file" {
				if r.baked {
					pr(model.LevelWarning, model.CodeBakedMissing, "render: baked, but %s is missing; the element is drawn live", r.path)
				}
				continue
			}
			pr(model.LevelWarning, model.CodeMissingFile, "%s: %s does not exist", r.key, r.path)
			continue
		}
		in := a.media[r.path]
		if r.key != "baked.file" && !in.Decodable && in.Format != "" {
			pr(model.LevelWarning, model.CodeUnsupported, "%s: %s (%s) cannot be displayed in this version", r.key, r.path, in.Format)
			continue
		}
		if r.photo && !r.baked && !r.el.Hidden && in.Width > 0 && in.Height > 0 {
			eff := EffectiveDPI(r.el, in.Width, in.Height)
			switch {
			case eff < 150:
				pr(model.LevelWarning, model.CodeLowResolution, "Photo is %.0f dpi at this size (%.0f dpi export); below 150 dpi it will look soft.", eff, dpi)
			case eff < 200:
				pr(model.LevelInfo, model.CodeLowResolution, "Photo is %.0f dpi at this size (%.0f dpi export); 200 dpi or more is recommended.", eff, dpi)
			}
		}
	}

	// Fonts.
	uses := FontUses(p)
	a.Fonts = resolver.Resolve(p.Dir, pid, uses)
	for _, f := range a.Fonts.Families {
		if f.Status != "missing" {
			continue
		}
		pr := model.Problemf(model.LevelWarning, model.CodeMissingFont, "book.yaml", 0, "", "",
			"Font family %q is not available; text is drawn with %q.", f.Family, f.Substitute)
		if len(f.UsedBy) > 0 {
			sid, eid, _ := strings.Cut(f.UsedBy[0], "/")
			pr.Spread, pr.Element = sid, eid
			pr.File = "spreads/" + sid + ".yaml"
			if e := p.Entry(sid); e != nil && e.Spread != nil {
				for _, el := range e.Spread.Elements {
					if el.ID == eid {
						pr.Line = el.Line
					}
				}
			}
			if len(f.UsedBy) > 1 {
				pr.Msg = i18n.M("Font family %q is not available; text is drawn with %q. Used by %d elements.", f.Family, f.Substitute, len(f.UsedBy))
				pr.Message = pr.Msg.String()
			}
			extra[sid] = append(extra[sid], pr)
		} else {
			extra[""] = append(extra[""], pr)
		}
	}

	// Problems: book, then each spread in order, then project-wide extras.
	a.Problems = append(a.Problems, p.Problems...)
	for _, e := range p.Spreads {
		a.Problems = append(a.Problems, e.Problems...)
		a.Problems = append(a.Problems, extra[e.ID]...)
	}
	a.Problems = append(a.Problems, extra[""]...)
	if a.Problems == nil {
		a.Problems = []model.Problem{}
	}
	return a, nil
}

// EffectiveDPI is the visible window width in source px per inch of box
// width (format §5.2). iw, ih are the upright picture size.
func EffectiveDPI(e *model.Element, iw, ih int) float64 {
	w, h := float64(iw), float64(ih)
	if e.Turn == 90 || e.Turn == 270 {
		w, h = h, w
	}
	if e.W <= 0 || e.H <= 0 || w <= 0 || h <= 0 {
		return 0
	}
	a := e.W / e.H
	var bw float64
	if e.Fit == "contain" {
		if w/h > a {
			bw = w
		} else {
			bw = h * a
		}
	} else {
		if w/h > a {
			bw = h * a
		} else {
			bw = w
		}
	}
	zoom := e.Zoom
	if zoom <= 0 {
		zoom = 1
	}
	return (bw / zoom) / (e.W / 25.4)
}

// FontUses lists the families a project uses, in order of first use:
// text in spreads, then page numbers, then defaults.font.
func FontUses(p *model.Project) []fonts.Use {
	var order []string
	byLower := map[string]*fonts.Use{}
	add := func(family, user string) {
		if family == "" {
			return
		}
		k := strings.ToLower(family)
		u, ok := byLower[k]
		if !ok {
			u = &fonts.Use{Family: family, UsedBy: []string{}}
			byLower[k] = u
			order = append(order, k)
		}
		if user != "" {
			for _, x := range u.UsedBy {
				if x == user {
					return
				}
			}
			u.UsedBy = append(u.UsedBy, user)
		}
	}
	for _, e := range p.Spreads {
		if e.Spread == nil {
			continue
		}
		for _, el := range e.Spread.Elements {
			if el.Type != "text" || el.Raw != nil {
				continue
			}
			user := e.ID + "/" + el.ID
			for _, para := range el.Text {
				if len(para.Runs) == 0 {
					add(para.Style.Font, user)
				}
				for _, r := range para.Runs {
					add(r.Font, user)
				}
			}
		}
	}
	if p.Book != nil {
		if p.Book.PageNumbers != nil {
			add(p.Book.PageNumbers.Font, "")
		}
		add(p.Book.Defaults.Font, "")
	}
	out := make([]fonts.Use, 0, len(order))
	for _, k := range order {
		out = append(out, *byLower[k])
	}
	return out
}

// modified is the newest mtime of book.yaml and spreads/*.yaml.
func modified(dir string) time.Time {
	var t time.Time
	if st, err := os.Stat(filepath.Join(dir, "book.yaml")); err == nil {
		t = st.ModTime()
	}
	ents, _ := os.ReadDir(filepath.Join(dir, "spreads"))
	for _, de := range ents {
		if !strings.HasSuffix(de.Name(), ".yaml") {
			continue
		}
		if info, err := de.Info(); err == nil && info.ModTime().After(t) {
			t = info.ModTime()
		}
	}
	return t
}

// fingerprint summarises every file an analysis depends on, so a cached
// analysis can be reused until something changes.
func fingerprint(dir string) string {
	h := sha256.New()
	add := func(p string, info fs.FileInfo) {
		fmt.Fprintf(h, "%s\x00%d\x00%d\n", p, info.Size(), info.ModTime().UnixNano())
	}
	if st, err := os.Stat(filepath.Join(dir, "book.yaml")); err == nil {
		add("book.yaml", st)
	}
	for _, top := range []string{"spreads", "images", "assets", "fonts", "import"} {
		filepath.WalkDir(filepath.Join(dir, top), func(fp string, de fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if info, err := de.Info(); err == nil {
				add(fp, info)
			}
			return nil
		})
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// analysisCache caches analyses by project folder and fingerprint.
type analysisCache struct {
	mu sync.Mutex
	m  map[string]cached
}

type cached struct {
	fp string
	a  *Analysis
}

func (c *analysisCache) get(dir, pid string, r *fonts.Resolver) (*Analysis, error) {
	fp := fingerprint(dir)
	c.mu.Lock()
	if e, ok := c.m[dir]; ok && e.fp == fp {
		c.mu.Unlock()
		return e.a, nil
	}
	c.mu.Unlock()
	a, err := Analyze(dir, pid, r)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]cached{}
	}
	c.m[dir] = cached{fp, a}
	c.mu.Unlock()
	return a, nil
}

// MarshalProblems is a helper for tests and the CLI.
func MarshalProblems(ps []model.Problem) string {
	b, _ := json.MarshalIndent(ps, "", "  ")
	return string(b)
}
