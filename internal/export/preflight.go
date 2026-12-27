package export

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"pliego/internal/geometry"
	"pliego/internal/i18n"
	"pliego/internal/model"
	"pliego/internal/project"
)

// Preflight levels.
const (
	LevelError   = "error"
	LevelWarning = "warning"
	LevelInfo    = "info"
)

// PreflightItem is one finding shown before exporting (docs/export.md §8).
type PreflightItem struct {
	Code     string         `json:"code"`
	Level    string         `json:"level"`
	Source   string         `json:"source"`
	Render   *int           `json:"render"`
	SID      *string        `json:"sid"`
	Element  *string        `json:"element"`
	Where    string         `json:"where"`
	What     *What          `json:"what"`
	Message  string         `json:"message"`
	Value    any            `json:"value"`
	Fix      map[string]any `json:"fix"`
	FixLabel *string        `json:"fix_label"`

	msg, fixLabel i18n.Msg // Message and FixLabel as English formats (In)
}

// What describes the element of an item.
type What struct {
	Type string  `json:"type"`
	Text *string `json:"text"`
}

func strPtr(s string) *string { return &s }

func capFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

func cm1(mm float64) float64 { return mm / 10 } // for %.1f (decimal comma in Catalan)

func unreadableItem(e *model.SpreadEntry, info geometry.SpreadInfo) PreflightItem {
	where := info.Label
	if where == "" {
		where = "Spread " + e.ID // translated by localLabel
	}
	file, line := "spreads/"+e.ID+".yaml", 0
	if e.Doc != nil && e.Doc.Err != nil {
		line = e.Doc.Err.Line
	}
	loc := i18n.Raw(file)
	if line > 0 {
		loc = i18n.M("%s line %d", file, line)
	}
	if e.Doc == nil {
		loc = i18n.M("%s is missing", file)
	}
	return PreflightItem{Code: "unreadable_spread", Level: LevelError, SID: strPtr(e.ID), Where: where,
		msg: i18n.M("%s cannot be read (%s). Fix the file first.", label(where), loc)}
}

func (bd *builder) endpapersSkippedItem() PreflightItem {
	for _, pi := range bd.items {
		if pi.item.Code == "endpapers_skipped" {
			return PreflightItem{} // already reported
		}
	}
	msg := i18n.M("Your book has endpaper pages with photos or text. With these settings they are not exported.")
	if bd.pre.Target == "product" {
		msg = i18n.M("Your book has endpaper pages with photos or text. %s has no endpaper pages, so they are not exported. "+
			"To keep them, choose “Endpapers: as double pages” (each adds 2 pages).", bd.productName())
		if contains(bd.pre.EndpapersOptions, "page") {
			msg = i18n.M("Your book has endpaper pages with photos or text. With these settings they are not exported. "+
				"To keep them in %s, choose “Endpapers: as single pages”.", bd.productName())
		}
	}
	return PreflightItem{Code: "endpapers_skipped", Level: LevelWarning, Where: "Endpapers", msg: msg}
}

func (bd *builder) productName() string {
	if bd.s.Product != nil && bd.s.Product.Name != "" {
		name, _, _ := strings.Cut(bd.s.Product.Name, ",")
		return strings.TrimSpace(name)
	}
	return bd.pre.Name
}

// providerName is the preset's provider ("FotoPrix web", "Hofmann") for
// messages, or "the provider's editor".
func (bd *builder) providerName() any {
	if bd.pre.Provider != "" {
		return bd.pre.Provider
	}
	return i18n.M("the provider's editor")
}

// itemPhrase is "a photo", "a picture", "a coloured shape" or the text “…”.
func itemPhrase(el *model.Element) (phrase, *What) {
	switch {
	case el.Raw != nil:
		return phrase{kind: "picture"}, &What{Type: el.Type}
	case el.Type == "photo":
		return phrase{kind: "photo"}, &What{Type: "photo"}
	case el.Type == "image":
		return phrase{kind: "picture"}, &What{Type: "image"}
	case el.Type == "shape":
		return phrase{kind: "shape"}, &What{Type: "shape"}
	case el.Type == "text":
		t := []rune(plainText(el))
		if len(t) > 30 {
			t = append(t[:30], '…')
		}
		s := string(t)
		return phrase{kind: "text", text: s}, &What{Type: "text", Text: &s}
	}
	return phrase{}, &What{Type: el.Type}
}

// bookItems are the items that do not belong to one render.
func (bd *builder) bookItems() {
	s, plan := bd.s, bd.plan
	product := bd.pre.Target == "product"
	sids := map[string]bool{}
	hasInner := false
	for _, r := range plan.Renders {
		if r.SID != nil {
			sids[*r.SID] = true
		}
		if r.Kind == "spread" || r.Kind == "page" {
			hasInner = true
		}
	}
	// Fonts.
	if f := bd.a.Fonts; f != nil {
		for _, fam := range f.Families {
			if fam.Status != "missing" {
				continue
			}
			used := false
			var elem *string
			var sid *string
			for _, u := range fam.UsedBy {
				id, eid, _ := strings.Cut(u, "/")
				if sids[id] {
					used = true
					sid, elem = strPtr(id), strPtr(eid)
					break
				}
			}
			if len(fam.UsedBy) == 0 && hasInner && bd.b.PageNumbers != nil && bd.b.PageNumbers.Style != "none" &&
				strings.EqualFold(bd.b.PageNumbers.Font, fam.Family) {
				used = true
			}
			if !used {
				continue
			}
			bd.add(nil, PreflightItem{Code: "missing_font", Level: LevelWarning, SID: sid, Element: elem, Where: "Fonts",
				Value: fam.Family, msg: missingFontMsg(fam.Family, fam.Substitute)})
		}
	}
	if !product {
		return
	}
	g := s.Product
	name := bd.productName()
	pt := bd.pt
	if pt < g.Pages.Min {
		n := (g.Pages.Min - pt + 1) / 2
		label := i18n.M("Add %d blank double pages at the end", n)
		if n == 1 {
			label = i18n.M("Add 1 blank double page at the end")
		}
		bd.add(nil, PreflightItem{Code: "page_count_low", Level: LevelWarning, Where: "Pages", Value: pt,
			msg: i18n.M("This book has %d pages. %s needs at least %d. %s (in the background colour), or add pages in %s.",
				pt, name, g.Pages.Min, label, bd.providerName()),
			Fix: map[string]any{"add_blank_spreads": s.AddBlankSpreads + n}, fixLabel: label})
	} else if (pt-g.Pages.Min)%g.Pages.Step != 0 && !bd.oneEndpaper {
		// Blank double pages add 2 pages each: offer them only when they reach a step.
		n := 0
		for i := 1; i <= g.Pages.Step; i++ {
			if (pt+2*i-g.Pages.Min)%g.Pages.Step == 0 {
				n = i
				break
			}
		}
		if n > 0 {
			label := i18n.M("Add %d blank double pages at the end", n)
			if n == 1 {
				label = i18n.M("Add 1 blank double page at the end")
			}
			bd.add(nil, PreflightItem{Code: "page_count_step", Level: LevelWarning, Where: "Pages", Value: pt,
				msg: i18n.M("%s needs a page count in steps of %d. %s.", name, g.Pages.Step, label),
				Fix: map[string]any{"add_blank_spreads": s.AddBlankSpreads + n}, fixLabel: label})
		} else {
			bd.add(nil, PreflightItem{Code: "page_count_step", Level: LevelWarning, Where: "Pages", Value: pt,
				msg: i18n.M("This book has %d pages; %s needs a page count in steps of %d from %d. Blank double pages cannot reach it: add or remove pages in the book.",
					pt, name, g.Pages.Step, g.Pages.Min)})
		}
	}
	if bd.oneEndpaper {
		bd.add(nil, PreflightItem{Code: "endpapers_one_side", Level: LevelWarning, Where: "Endpapers", Value: pt,
			msg: i18n.M("%s uses a single page after the cover AND before the back cover: turn on both endpapers in Book settings, or neither.", bd.providerName())})
	}
	if pt > g.Pages.Max {
		bd.add(nil, PreflightItem{Code: "page_count_high", Level: LevelWarning, Where: "Pages", Value: pt,
			msg: i18n.M("This book has %d pages; %s allows at most %d. Choose another product or remove pages.", pt, name, g.Pages.Max)})
	}
	if s.Endpapers == "page" {
		n := 0
		for _, r := range plan.Renders {
			if r.Kind == "endpaper-front" || r.Kind == "endpaper-back" {
				n++
			}
		}
		if n > 0 {
			bd.add(nil, PreflightItem{Code: "endpapers_single", Level: LevelInfo, Where: "Endpapers", Value: n,
				msg: i18n.M("The first and last page are exported as single pages (%d images, no bleed on the glued edge). "+
					"%s counts them as pages: this book has %d pages in all.", n, bd.providerName(), pt)})
		}
	}
	if s.Endpapers == "inner" {
		n := 0
		for _, r := range plan.Renders {
			if r.Kind == "endpaper-front" || r.Kind == "endpaper-back" {
				n += 2
			}
		}
		if n > 0 {
			bd.add(nil, PreflightItem{Code: "endpapers_as_pages", Level: LevelInfo, Where: "Endpapers", Value: n,
				msg: i18n.M("The endpapers are exported as double pages (one half white). Use them as the first and last double page in %s. They add %d pages.", bd.providerName(), n)})
		}
	}
	// Mapping of the inner pages.
	a := bd.innerArea()
	m := mapArea(a, g.Inner.Width, g.Inner.Height, s.Mapping)
	pc := int(math.Floor(m.K*100 + 0.5))
	var msg i18n.Msg
	byHeight := g.Inner.Height/a[3] <= g.Inner.Width/a[2]
	sides, dim := i18n.M("left and right"), i18n.M("height")
	if !byHeight {
		sides, dim = i18n.M("top and bottom"), i18n.M("width")
	}
	shape := i18n.M("The pages of this book (%.1f × %.1f cm) have a different shape.", cm1(a[2]), cm1(a[3]))
	switch m.Mode {
	case "scale":
		msg = i18n.M("The pages are scaled to %d %% to fit the canvas exactly. Nothing is cut and no margins are added.", pc)
	case "adapt":
		msg = i18n.M("%s They are scaled to %d %% to the %s; photos touching the %s edges are extended, the rest gets the background colour.", shape, pc, dim, sides)
	case "fill":
		cut := math.Max(-m.GL, -m.GT) * m.K
		fs := i18n.M("left and right")
		if -m.GT > -m.GL {
			fs = i18n.M("top and bottom")
		}
		msg = i18n.M("%s They are scaled to %d %% to cover the canvas; about %.1f mm is cut at the %s.", shape, pc, cut, fs)
	case "fit":
		msg = i18n.M("%s They are scaled to %d %%; bands of background colour are added at the %s.", shape, pc, sides)
	}
	bd.add(nil, PreflightItem{Code: "mapping_used", Level: LevelInfo, Where: "Pages", Value: m.Mode, msg: msg})
	if s.CoverLayout == "three" && !s.CoverHinges && g.Cover.Hinge > 0 {
		for _, r := range plan.Renders {
			if r.Kind == "cover" && r.zones != nil && r.zones.product {
				bd.add(r, PreflightItem{Code: "hinges_dropped", Level: LevelInfo, Where: r.Label,
					msg: i18n.M("The %.1f cm strips next to the spine are left out of the three images.", cm1(g.Cover.Hinge))})
			}
		}
	}
}

func (bd *builder) mediaOK(path string) bool {
	in, ok := bd.a.MediaInfo(path)
	if !ok || in.Width == 0 || in.Height == 0 {
		return false
	}
	return in.Decodable || in.BrowserNative
}

// renderItems are the element checks of one render.
func (bd *builder) renderItems(r *Render) {
	product := bd.pre.Target == "product"
	k := r.K
	vx, vy := r.Area[0], r.Area[1]
	wt, ht := r.MM[0], r.MM[1]
	toT := func(b BBox) BBox {
		return BBox{k * (b[0] - vx), k * (b[1] - vy), k * (b[2] - vx), k * (b[3] - vy)}
	}
	// A single page (endpapers "page") is no inner canvas: no safety band or gutter.
	inner := product && (r.Kind == "spread" || r.Kind == "blank" || ((r.Kind == "endpaper-front" || r.Kind == "endpaper-back") && bd.s.Endpapers != "page"))
	var so, gu float64
	if inner {
		so, gu = bd.s.Product.Inner.Safety.Outer, bd.s.Product.Inner.Safety.Gutter
	}
	z := r.zones
	grown := 0
	var adaptGaps [4]float64 // gaps of "adapt" for the inner pages (left, top, right, bottom)
	if inner {
		g := bd.s.Product
		ma := mapArea(bd.innerArea(), g.Inner.Width, g.Inner.Height, "adapt")
		adaptGaps = [4]float64{ma.GL, ma.GT, ma.GR, ma.GB}
	}
	for _, pl := range r.place {
		el := pl.el
		if el.Hidden {
			continue
		}
		where := r.Label
		if r.Kind == "cover" && pl.zone != "" && pl.zone != "whole" {
			where = r.Label + " (" + pl.zone + ")" // translated by localLabel
		}
		phrase, what := itemPhrase(el)
		eid := strPtr(el.ID)
		item := func(code, level string, msg i18n.Msg, value any) {
			bd.add(r, PreflightItem{Code: code, Level: level, Element: eid, Where: where, What: what, msg: msg, Value: value})
		}
		if pl.grown {
			grown++
		}
		// Files.
		bakedPath, bakedBox, baked := bakedFile(el)
		bakedOK := baked && bd.mediaOK(bakedPath)
		if el.Raw != nil {
			if !bakedOK {
				if baked {
					item("missing_photo", LevelWarning, i18n.M("The file %s is missing or cannot be read. %s on %s will not be printed.",
						bakedPath, phrase.Cap(), label(where)), bakedPath)
				}
				continue
			}
		} else {
			if el.Type == "photo" && (el.Src == nil || *el.Src == "") && !bakedOK {
				item("empty_photo", LevelWarning, i18n.M("Empty photo frame on %s. It will not be printed; the background shows there.", label(where)), nil)
				continue
			}
			if !bakedOK {
				var missing []string
				for _, pr := range el.Paths() {
					if pr.Key == "baked.file" {
						continue
					}
					if !bd.mediaOK(pr.Path) {
						missing = append(missing, pr.Path)
					}
				}
				if len(missing) > 0 {
					item("missing_photo", LevelWarning, i18n.M("The file %s is missing or cannot be read. %s on %s will not be printed.",
						missing[0], phrase.Cap(), label(where)), missing[0])
					if el.Src != nil && contains(missing, *el.Src) {
						continue
					}
				}
			}
		}
		// Resolution at the target size.
		dpi := 0.0
		switch {
		case bakedOK:
			if in, ok := bd.a.MediaInfo(bakedPath); ok && bakedBox[2] > 0 {
				dpi = float64(in.Width) / (bakedBox[2] * k / 25.4)
			}
		case el.Type == "photo" && el.Src != nil:
			if in, ok := bd.a.MediaInfo(*el.Src); ok && in.Width > 0 && in.Height > 0 {
				dpi = project.EffectiveDPI(el, in.Width, in.Height) / k
			}
		}
		if dpi > 0 {
			n := int(math.Floor(dpi + 0.5))
			switch {
			case dpi < 150:
				item("low_resolution", LevelWarning, i18n.M("%s on %s is only %d dpi at this size. It will look blurry when printed.", phrase.Cap(), label(where), n), n)
			case dpi < 200:
				item("soft_resolution", LevelInfo, i18n.M("%s on %s is %d dpi at this size. It may look a little soft.", phrase.Cap(), label(where), n), n)
			}
		}

		// Geometry in target mm.
		isText := el.Type == "text" && el.Raw == nil
		box := toT(pl.g.bbox())
		cbox := box
		if isText {
			cbox = toT(pl.g.contentBBox(el.Padding))
		}
		if inner {
			if isText {
				outer := so > 0 && (cbox[0] < so-0.1 || cbox[1] < so-0.1 || cbox[2] > wt-so+0.1 || cbox[3] > ht-so+0.1)
				gut := gu > 0 && overlap1(cbox[0], cbox[2], wt/2-gu/2, wt/2+gu/2) > 0.1
				switch {
				case outer:
					item("text_in_safety_band", LevelWarning, i18n.M("%s on %s is very close to the edge (in the hatched area of the provider's editor). It may be cut off.", phrase.Cap(), label(where)), "outer")
				case gut:
					item("text_in_safety_band", LevelWarning, i18n.M("%s on %s is in the middle fold. It may disappear into the binding.", phrase.Cap(), label(where)), "gutter")
				}
			} else {
				if so > 0 {
					d := []float64{box[0], box[1], wt - box[2], ht - box[3]}
					for side, v := range d {
						if v > 0.1 && v < so {
							msg := i18n.M("%s on %s ends %s mm from the page edge, inside the provider's hatched band. After cutting, a white strip of up to %s mm may show. Move it in, or make it reach the edge.",
								phrase.Cap(), label(where), mmArg(v), mmArg(v))
							if r.Mode != "adapt" && pl.touch && growable(pl.src) && adaptGaps[side] > 0.01 {
								msg = i18n.M("%s With the page-shape mode “Adapt”, photos that touch the page edge are extended to the new edge.", msg)
							}
							item("edge_in_safety_band", LevelInfo, msg, r6(v))
							break
						}
					}
				}
				if gu > 0 {
					if ov := overlap1(box[0], box[2], wt/2-gu/2, wt/2+gu/2); ov > 0.1 {
						item("crosses_gutter", LevelInfo, i18n.M("%s on %s crosses the middle fold. The part in the fold (%.1f cm) will be hard to see.", phrase.Cap(), label(where), cm1(math.Min(ov, gu))), r6(ov))
					}
				}
			}
		}
		if product && !pl.touch {
			var sides []string
			var sideWords andList
			if cbox[0] < -0.5 {
				sides, sideWords = append(sides, "left"), append(sideWords, i18n.M("left"))
			}
			if cbox[2] > wt+0.5 {
				sides, sideWords = append(sides, "right"), append(sideWords, i18n.M("right"))
			}
			if cbox[1] < -0.5 {
				sides, sideWords = append(sides, "top"), append(sideWords, i18n.M("top"))
			}
			if cbox[3] > ht+0.5 {
				sides, sideWords = append(sides, "bottom"), append(sideWords, i18n.M("bottom"))
			}
			if len(sides) > 0 {
				level := LevelInfo
				if isText {
					level = LevelWarning
				}
				item("cut_off", level, i18n.M("Part of %s on %s is cut off at the %s by the new page size.", phrase, label(where), sideWords), sides)
			}
		}
		if z == nil {
			continue
		}
		if z.product {
			if lg := bd.s.Product.Cover.Logo; lg != nil {
				m := lg.Margin
				lr := BBox{lg.Rect[0] - m, lg.Rect[1] - m, lg.Rect[0] + lg.Rect[2] + m, lg.Rect[1] + lg.Rect[3] + m}
				if overlap1(box[0], box[2], lr[0], lr[2]) > 0 && overlap1(box[1], box[3], lr[1], lr[3]) > 0 {
					var prov any = bd.pre.Provider
					if bd.pre.Provider == "" {
						prov = i18n.M("The provider")
					}
					var what any = lg.What
					if lg.What == "" {
						what = i18n.M("its logo at the bottom centre of the back cover")
					}
					item("logo_zone", LevelWarning, i18n.M("%s prints %s. Part of %s is under it and will be covered.", prov, what, phrase), nil)
				}
			}
			hinges := [][2]float64{{z.B, z.B + z.H}, {z.B + z.H + z.S, z.B + 2*z.H + z.S}}
			if isText && z.H > 0 {
				for _, h := range hinges {
					if overlap1(cbox[0], cbox[2], h[0], h[1]) > 0.5 {
						item("cover_hinge", LevelInfo, i18n.M("%s is on the fold next to the spine. It may be hard to read there.", phrase.Cap()), nil)
						break
					}
				}
			}
			if z.hingesDropped && z.H > 0 {
				for _, h := range hinges {
					if overlap1(box[0], box[2], h[0], h[1]) > 0.5 {
						item("hinges_dropped", LevelWarning, i18n.M("%s is partly on the strip next to the spine, which is left out. That part will be missing.", phrase.Cap()), nil)
						break
					}
				}
			}
		}
		if len(z.cuts) == 2 {
			// pieces the element spans by more than 0.5 mm
			edges := []float64{math.Inf(-1), z.cuts[0], z.cuts[1], math.Inf(1)}
			var spans []int
			for i := 0; i < 3; i++ {
				if overlap1(box[0], box[2], edges[i], edges[i+1]) > 0.5 {
					spans = append(spans, i)
				}
			}
			if len(spans) > 1 {
				names := []i18n.Msg{i18n.M("back cover"), i18n.M("spine"), i18n.M("front cover")}
				var files []string
				for _, i := range spans {
					if i < len(r.Outputs) {
						files = append(files, r.Outputs[i].File)
					}
				}
				across := i18n.M("crosses from the %s into the %s", names[spans[0]], names[spans[len(spans)-1]])
				if len(spans) == 3 {
					across = i18n.M("reaches over the spine into the back and front covers")
				}
				item("split_by_cut", LevelInfo, i18n.M("%s %s. It is split between %s; put the images edge to edge to join it.",
					phrase.Cap(), across, andOf(files)), files)
			}
		}
	}
	if grown > 0 {
		msg := i18n.M("%d photos or shapes touching the page edge were extended to the new edge.", grown)
		if grown == 1 {
			msg = i18n.M("1 photo or shape touching the page edge was extended to the new edge.")
		}
		bd.add(r, PreflightItem{Code: "grown", Level: LevelInfo, Where: r.Label, Value: grown,
			msg: msg})
	}
}

func joinAnd(s []string) string {
	switch len(s) {
	case 0:
		return ""
	case 1:
		return s[0]
	}
	return strings.Join(s[:len(s)-1], ", ") + " and " + s[len(s)-1]
}

// missingFontMessage says what happens to a missing font and how to fix it.
// missingFontMessage is missingFontMsg in English.
func missingFontMessage(family, substitute string) string {
	return missingFontMsg(family, substitute).String()
}

func missingFontMsg(family, substitute string) i18n.Msg {
	var sub any = "“" + substitute + "”"
	if substitute == "" || strings.EqualFold(substitute, "Go") || strings.HasPrefix(substitute, "Go ") {
		sub = i18n.M("Pliego's standard font")
	}
	return i18n.M("The font “%s” is not on this computer. Its text will be printed with %s instead. "+
		"To use the right font, download it in the editor's Fonts tab (free fonts from Google Fonts or Font Squirrel) or install “%s” on this computer, then press Check again.", family, sub, family)
}

// andOf is an andList of plain words (file names).
func andOf(s []string) andList {
	out := make(andList, len(s))
	for i, x := range s {
		out[i] = x
	}
	return out
}
