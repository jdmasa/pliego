package export

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"

	"pliego/internal/geometry"
	"pliego/internal/i18n"
	"pliego/internal/model"
	"pliego/internal/project"
)

// Limits of one render (§5.1).
const (
	MaxRenderSide   = 30000
	MaxRenderPixels = 100_000_000
)

// Plan is Go's complete description of an export (docs/export.md §9.3).
type Plan struct {
	PlanHash  string           `json:"plan_hash"`
	Project   string           `json:"project"`
	BookRev   string           `json:"book_rev"`
	Settings  Settings         `json:"settings"`
	Preset    PresetRef        `json:"preset"`
	Product   *ProductGeometry `json:"product"`
	Book      BookSummary      `json:"book"`
	Target    TargetSummary    `json:"target"`
	Renders   []*Render        `json:"renders"`
	Preflight []PreflightItem  `json:"preflight"`
	Totals    Totals           `json:"totals"`

	// Title is the book title (export.yaml).
	Title string `json:"-"`
	// Dir is the project folder.
	Dir string `json:"-"`
}

// PresetRef names the preset of a plan.
type PresetRef struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Target   string `json:"target"`
}

// BookSummary describes the source book.
type BookSummary struct {
	PageCount int           `json:"page_count"`
	Page      [2]float64    `json:"page"`
	Bleed     float64       `json:"bleed"`
	Cover     *CoverSummary `json:"cover"`
}

// CoverSummary describes the source cover.
type CoverSummary struct {
	Layout string  `json:"layout"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	Spine  float64 `json:"spine"`
	Bleed  float64 `json:"bleed"`
}

// TargetSummary describes what is exported.
type TargetSummary struct {
	PageCount int         `json:"page_count"`
	SpineMM   *float64    `json:"spine_mm"`
	InnerMM   *[2]float64 `json:"inner_mm"`
	InnerPx   *[2]int     `json:"inner_px"`
	CoverMM   *[2]float64 `json:"cover_mm"`
	CoverPx   *[2]int     `json:"cover_px"`
	Mode      string      `json:"mode"`
	KInner    *float64    `json:"k_inner"`
	KCover    *float64    `json:"k_cover"`
}

// Totals sums the plan (§9.3).
type Totals struct {
	Renders        int   `json:"renders"`
	Files          int   `json:"files"`
	Pixels         int64 `json:"pixels"`
	Rows           int64 `json:"rows"`
	EstimatedBytes int64 `json:"estimated_bytes"`
}

// Render is one rasterisation by the browser (§9.3).
type Render struct {
	N      int     `json:"n"`
	Number int     `json:"number"` // NN in the file names (full-export numbering)
	Kind   string  `json:"kind"`
	SID    *string `json:"sid"`
	Label  string  `json:"label"`
	// TargetLabel says what the image is in the product (provider presets:
	// "Double page 2 (pages 3-4)" counting the target book's double pages, so
	// added endpapers and blanks are counted); the book label otherwise.
	TargetLabel string     `json:"target_label"`
	Mode        string     `json:"mode"`
	Px          [2]int     `json:"px"`
	MM          [2]float64 `json:"mm"`
	K           float64    `json:"k"`
	Area        Box        `json:"area"`
	Doc         *Doc       `json:"doc"`
	Outputs     []Output   `json:"outputs"`
	Guides      Guides     `json:"guides"`

	sourceRev string
	place     []placement
	zones     *coverZones
}

// Doc is a mapped doc: the spread-response shape in virtual mm (§5.6).
type Doc struct {
	ID     string              `json:"id"`
	Rev    string              `json:"rev"`
	Info   geometry.SpreadInfo `json:"info"`
	Spread *model.Spread       `json:"spread"`
}

// Output is one file cut from a render (§6, §9.3).
type Output struct {
	File  string     `json:"file"`
	Piece string     `json:"piece"`
	Rect  [4]int     `json:"rect"` // x, y, w, h px on the render
	MM    [2]float64 `json:"mm"`
	// MMRect is the piece's nominal rect in target mm on the render.
	MMRect Box `json:"mm_rect"`
}

// Guides are drawn over the dialog's previews only (target mm).
type Guides struct {
	Safety [][4]float64 `json:"safety"`
	Gutter *Box         `json:"gutter"`
	Folds  []float64    `json:"folds"`
	Hinges [][2]float64 `json:"hinges"`
	Cuts   []float64    `json:"cuts"`
	Logo   *Box         `json:"logo"`
}

// placement is one element of a render after mapping.
type placement struct {
	src   *model.Element
	el    *model.Element // as emitted in the mapped doc
	g     geom           // virtual absolute placement
	zone  string         // cover zone: back | spine | front | whole
	grown bool
	touch bool // touches an outer source trim edge
}

type coverZones struct {
	B, H, S, F, Wt, Ht float64
	product            bool
	cuts               []float64 // mm, three-image layout
	hingesDropped      bool
}

// ErrBookUnreadable is returned when book.yaml cannot be parsed.
var ErrBookUnreadable = errors.New("book.yaml cannot be read")

type builder struct {
	a     *project.Analysis
	p     *model.Project
	b     *model.Book
	s     Settings
	pre   *Preset
	plan  *Plan
	items []pending
	ext   string
	pt    int // target page count
	spine float64
	// oneEndpaper: endpapers "page" on a product with only one of the two on.
	oneEndpaper bool
}

type pending struct {
	r    *Render // nil = book-wide
	item PreflightItem
}

// BuildPlan computes the export plan of an analysed project (no side effects).
func BuildPlan(a *project.Analysis, pid string, t *PresetTable, in SettingsInput) (*Plan, error) {
	s, pre, err := Normalize(t, in)
	if err != nil {
		return nil, err
	}
	p := a.Project
	if p.Book == nil {
		return nil, ErrBookUnreadable
	}
	b := p.Book
	bd := &builder{a: a, p: p, b: b, s: s, pre: pre, ext: Ext(s.Format)}
	plan := &Plan{
		Project: pid, BookRev: p.BookDoc.Rev, Settings: s,
		Preset:  PresetRef{pre.ID, pre.Name, pre.Provider, pre.Target},
		Product: s.Product, Renders: []*Render{}, Preflight: []PreflightItem{},
		Title: b.Title, Dir: p.Dir,
	}
	bd.plan = plan
	plan.Book = BookSummary{PageCount: p.Layout.PageCount, Page: [2]float64{b.Page.Width, b.Page.Height}, Bleed: b.Page.Bleed}
	srcSpine := 0.0
	if p.Layout.Spine != nil {
		srcSpine = *p.Layout.Spine
	}
	if b.Cover != nil {
		plan.Book.Cover = &CoverSummary{b.Cover.Layout, b.Cover.Width, b.Cover.Height, srcSpine, b.Cover.Bleed}
	}

	var listed []*model.SpreadEntry
	inner, endpapers := 0, 0
	for _, e := range p.Spreads {
		if !e.Listed {
			continue
		}
		listed = append(listed, e)
		switch e.Type {
		case model.TypePages:
			inner++
		case model.TypeEndpaperFront, model.TypeEndpaperBack:
			endpapers++
		}
	}
	bd.pt = 2*inner + 2*s.AddBlankSpreads
	product := pre.Target == "product"
	switch {
	case s.Endpapers == "inner":
		bd.pt += 2 * endpapers
	case s.Endpapers == "page" && product:
		bd.pt += endpapers // single pages: 1 + 11 double pages + 1 = 24
		bd.oneEndpaper = endpapers == 1
	}
	plan.Target.PageCount = bd.pt
	if product {
		g := s.Product
		bd.spine = g.Cover.SpineFor(bd.pt)
		if s.SpineMM != nil {
			bd.spine = *s.SpineMM
		}
		sp := bd.spine
		plan.Target.SpineMM = &sp
		imm := [2]float64{g.Inner.Width, g.Inner.Height}
		ipx := [2]int{Px(imm[0], s.DPI), Px(imm[1], s.DPI)}
		plan.Target.InnerMM, plan.Target.InnerPx = &imm, &ipx
		ctop := [2]float64{g.Cover.Width(bd.spine), g.Cover.Height}
		if !finitePos(bd.spine+1) || !finitePos(ctop[0]) || !finitePos(ctop[1]) {
			return nil, badSettings("these measurements give a cover size that cannot be computed; check the spine and cover numbers")
		}
		cpx := [2]int{Px(ctop[0], s.DPI), Px(ctop[1], s.DPI)}
		plan.Target.CoverMM, plan.Target.CoverPx = &ctop, &cpx
		a := bd.innerArea()
		m := mapArea(a, g.Inner.Width, g.Inner.Height, s.Mapping)
		plan.Target.Mode = m.Mode
		k := r12(m.K)
		plan.Target.KInner = &k
		if b.Cover != nil {
			bl := g.Cover.Bleed
			kc := r12((g.Cover.Height - 2*bl) / b.Cover.Height)
			if b.Cover.Layout != "wrap" {
				kc = r12(mapArea(Box{0, 0, b.Cover.Width, b.Cover.Height}, ctop[0]-2*bl, ctop[1]-2*bl, s.Mapping).K)
			}
			plan.Target.KCover = &kc
		}
	} else {
		plan.Target.Mode = "identity"
		one := 1.0
		plan.Target.KInner, plan.Target.KCover = &one, &one
		if p.Layout.Spine != nil {
			sp := *p.Layout.Spine
			plan.Target.SpineMM = &sp
		}
		a := bd.bookSpreadArea()
		imm := [2]float64{r6(a[2]), r6(a[3])}
		ipx := [2]int{Px(imm[0], s.DPI), Px(imm[1], s.DPI)}
		plan.Target.InnerMM, plan.Target.InnerPx = &imm, &ipx
		if b.Cover != nil {
			ca := bd.bookCoverArea()
			cmm := [2]float64{r6(ca[2]), r6(ca[3])}
			cpx := [2]int{Px(cmm[0], s.DPI), Px(cmm[1], s.DPI)}
			plan.Target.CoverMM, plan.Target.CoverPx = &cmm, &cpx
		}
	}

	// Renders in book order: cover, front endpaper, spreads, blanks, back endpaper.
	var all []*Render
	hasCover := false
	for _, e := range listed {
		if e.Type == model.TypeCover {
			hasCover = true
		}
	}
	var backEndpaper *model.SpreadEntry
	blanksDone := false
	addBlanks := func() {
		if blanksDone {
			return
		}
		blanksDone = true
		for i := 1; i <= s.AddBlankSpreads; i++ {
			all = append(all, bd.blankRender(i))
		}
	}
	for _, e := range listed {
		info, _ := a.Info(e.ID)
		readable := e.Doc != nil && e.Doc.Err == nil && e.Spread != nil && info.Error == nil
		switch e.Type {
		case model.TypeCover:
			if s.CoverLayout == "none" {
				continue
			}
		case model.TypeEndpaperFront, model.TypeEndpaperBack:
			if s.Endpapers == "skip" {
				if readable && endpaperHasContent(e.Spread) {
					if it := bd.endpapersSkippedItem(); it.Code != "" {
						bd.add(nil, it)
					}
				}
				continue
			}
			if e.Type == model.TypeEndpaperBack {
				backEndpaper = e
				continue
			}
		}
		if !readable {
			bd.add(nil, unreadableItem(e, info))
			// keep the numbering stable: a placeholder number is consumed
			all = append(all, nil)
			continue
		}
		all = append(all, bd.spreadRender(e, info))
	}
	addBlanks()
	if e := backEndpaper; e != nil {
		info, _ := a.Info(e.ID)
		if e.Doc != nil && e.Doc.Err == nil && e.Spread != nil && info.Error == nil {
			all = append(all, bd.spreadRender(e, info))
		} else {
			bd.add(nil, unreadableItem(e, info))
			all = append(all, nil)
		}
	}
	if product && !hasCover && s.CoverLayout != "none" {
		bd.add(nil, PreflightItem{Code: "no_cover", Level: LevelInfo, msg: i18n.M("This book has no cover. Make the cover in %s.", bd.providerName())})
	}

	// Numbers and file names.
	digits := 2
	if len(all) > 100 {
		digits = 3
	}
	only := map[string]bool{}
	for _, id := range s.Only {
		only[id] = true
	}
	frontSingle := false
	for _, r := range all {
		if r != nil && r.Kind == model.TypeEndpaperFront {
			frontSingle = true
		}
	}
	inner = 0 // double pages of the target book, in order
	for i, r := range all {
		if r == nil {
			if product {
				inner++ // an unreadable spread still takes its place
			}
			continue
		}
		r.Number = i
		bd.nameOutputs(r, digits)
		r.TargetLabel = r.Label
		firstPage := 1 // with a single first page the double pages are 2-3, 4-5, …
		if product && s.Endpapers == "page" && frontSingle {
			firstPage = 2
		}
		single := product && s.Endpapers == "page" && (r.Kind == model.TypeEndpaperFront || r.Kind == model.TypeEndpaperBack)
		if single {
			r.TargetLabel = "First page (single)"
			if r.Kind == model.TypeEndpaperBack {
				r.TargetLabel = "Last page (single)"
			}
		} else if product && r.Kind != "cover" {
			inner++
			r.TargetLabel = fmt.Sprintf("Double page %d (pages %d-%d)", inner, 2*inner-2+firstPage, 2*inner-1+firstPage)
		}
		if s.Only != nil && (r.SID == nil || !only[*r.SID]) && !only[r.Doc.ID] {
			continue
		}
		r.N = len(plan.Renders)
		plan.Renders = append(plan.Renders, r)
		// A piece narrower than one pixel cannot be written (R-F3).
		for _, o := range r.Outputs {
			if o.Rect[2] < 1 {
				msg := i18n.M("The image %s would be less than 1 pixel wide at %d dpi.", o.File, s.DPI)
				if o.Piece == "spine" {
					msg = i18n.M("The spine (%s mm) is too narrow to be its own image at %d dpi (less than 1 pixel). "+
						"Choose a wider spine under Measurements, a higher dpi, or the one-image cover.", mmArg(o.MM[0]), s.DPI)
				}
				bd.add(r, PreflightItem{Code: "empty_piece", Level: LevelError, Where: r.Label, Value: o.File, msg: msg})
			}
		}
	}

	// Preflight: book-wide items, then per render.
	bd.bookItems()
	for _, r := range plan.Renders {
		bd.renderItems(r)
	}
	included := map[*Render]bool{}
	for _, r := range plan.Renders {
		included[r] = true
	}
	for _, pi := range bd.items {
		it := pi.item
		if pi.r != nil {
			if !included[pi.r] {
				continue
			}
			n := pi.r.N
			it.Render = &n
			if pi.r.SID != nil {
				sid := *pi.r.SID
				it.SID = &sid
			}
		}
		it.Source = "server"
		plan.Preflight = append(plan.Preflight, it)
	}
	sort.SliceStable(plan.Preflight, func(i, j int) bool {
		return levelRank(plan.Preflight[i].Level) < levelRank(plan.Preflight[j].Level)
	})

	for _, r := range plan.Renders {
		plan.Totals.Renders++
		plan.Totals.Files += len(r.Outputs)
		plan.Totals.Pixels += int64(r.Px[0]) * int64(r.Px[1])
		plan.Totals.Rows += int64(r.Px[1])
	}
	plan.Totals.EstimatedBytes = plan.Totals.Pixels * 3
	h, err := planHash(plan, p)
	if err != nil {
		// Never hand out a plan whose hash is not over its content (R-F4).
		return nil, badSettings("these settings give an export plan that cannot be computed (%v); check the measurements", err)
	}
	plan.PlanHash = h
	return plan, nil
}

func r12(x float64) float64 { return math.Round(x*1e12) / 1e12 }

// fmtMM writes a length in mm with at most 2 decimals.
func fmtMM(v float64) string { return strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64) }

// finitePos reports a finite number greater than 0.
func finitePos(x float64) bool { return x > 0 && !math.IsInf(x, 0) && !math.IsNaN(x) }

func levelRank(l string) int {
	switch l {
	case LevelError:
		return 0
	case LevelWarning:
		return 1
	}
	return 2
}

func (bd *builder) add(r *Render, it PreflightItem) {
	if !it.msg.IsZero() {
		it.Message = it.msg.String()
	}
	if !it.fixLabel.IsZero() {
		s := it.fixLabel.String()
		it.FixLabel = &s
	}
	bd.items = append(bd.items, pending{r, it})
}

// innerArea is the source area of an inner spread for a product preset.
func (bd *builder) innerArea() Box {
	b := bd.b
	tw, th, bl := 2*b.Page.Width, b.Page.Height, b.Page.Bleed
	if bd.s.Product != nil && bd.s.Product.Inner.SourceArea == "trim" {
		return Box{0, 0, tw, th}
	}
	return Box{-bl, -bl, r6(tw + 2*bl), r6(th + 2*bl)}
}

// bookSpreadArea is the source area of an inner spread for a book preset.
func (bd *builder) bookSpreadArea() Box {
	b := bd.b
	tw, th, bl := 2*b.Page.Width, b.Page.Height, b.Page.Bleed
	if bd.s.Book.Area == "trim" {
		return Box{0, 0, tw, th}
	}
	return Box{-bl, -bl, r6(tw + 2*bl), r6(th + 2*bl)}
}

func (bd *builder) bookCoverArea() Box {
	c := bd.b.Cover
	s := 0.0
	if bd.p.Layout.Spine != nil && c.Layout == "wrap" {
		s = *bd.p.Layout.Spine
	}
	tw := c.Width
	if c.Layout == "wrap" {
		tw = r6(2*c.Width + s)
	}
	if bd.s.Book.Area == "trim" {
		return Box{0, 0, tw, c.Height}
	}
	return Box{-c.Bleed, -c.Bleed, r6(tw + 2*c.Bleed), r6(c.Height + 2*c.Bleed)}
}

func sidPtr(s string) *string { return &s }

// newRender fills the common fields of a render for an area mapped onto a
// target of wt × ht mm.
func (bd *builder) newRender(kind, sid, label string, m mapping, wt, ht float64) *Render {
	r := &Render{Kind: kind, Label: label, Mode: m.Mode, K: r12(m.K)}
	if sid != "" {
		r.SID = sidPtr(sid)
	}
	r.MM = [2]float64{r6(wt), r6(ht)}
	r.Px = [2]int{Px(wt, bd.s.DPI), Px(ht, bd.s.DPI)}
	r.Area = Box{r6(m.V[0]), r6(m.V[1]), r6(m.V[2]), r6(m.V[3])}
	r.Guides = Guides{Safety: [][4]float64{}, Folds: []float64{}, Hinges: [][2]float64{}, Cuts: []float64{}}
	if r.Px[0] < 1 || r.Px[1] < 1 || !finitePos(wt) || !finitePos(ht) {
		bd.add(r, PreflightItem{Code: "bad_size", Level: LevelError, Where: label, Value: []int{r.Px[0], r.Px[1]},
			msg: i18n.M("%s would be an image without pixels (%s × %s mm). Check the measurements.", asLabel(label), mmArg(wt), mmArg(ht))})
		if r.Px[0] < 1 {
			r.Px[0] = 1
		}
		if r.Px[1] < 1 {
			r.Px[1] = 1
		}
	} else if r.Px[0] > MaxRenderSide || r.Px[1] > MaxRenderSide || int64(r.Px[0])*int64(r.Px[1]) > MaxRenderPixels {
		bd.add(r, PreflightItem{Code: "too_large", Level: LevelError, Where: label, Value: []int{r.Px[0], r.Px[1]},
			msg: i18n.M("These settings make an image of %d × %d pixels, more than Pliego can export. Choose a lower dpi.", r.Px[0], r.Px[1])})
	}
	return r
}

// spreadRender builds the render of a listed, readable spread.
func (bd *builder) spreadRender(e *model.SpreadEntry, info geometry.SpreadInfo) *Render {
	product := bd.pre.Target == "product"
	switch e.Type {
	case model.TypeCover:
		if product {
			return bd.productCover(e, info)
		}
		return bd.bookCover(e, info)
	case model.TypeEndpaperFront, model.TypeEndpaperBack:
		return bd.endpaperRender(e, info)
	}
	if product {
		g := bd.s.Product
		a := bd.innerArea()
		m := mapArea(a, g.Inner.Width, g.Inner.Height, bd.s.Mapping)
		r := bd.newRender("spread", e.ID, info.Label, m, g.Inner.Width, g.Inner.Height)
		all4 := [4]bool{true, true, true, true}
		bd.mapElements(r, e.Spread, m, info.Trim[0], info.Trim[1], all4)
		r.Doc = bd.doc(e, info, m.V, r)
		bd.innerGuides(r)
		r.sourceRev = e.Doc.Rev
		return r
	}
	a := bd.bookSpreadArea()
	m := identityMapping(a)
	kind := "spread"
	if bd.s.Book.SinglePages {
		kind = "page"
	}
	r := bd.newRender(kind, e.ID, info.Label, m, a[2], a[3])
	bd.mapElements(r, e.Spread, m, info.Trim[0], info.Trim[1], [4]bool{})
	r.Doc = bd.doc(e, info, a, r)
	for _, f := range info.Folds {
		r.Guides.Folds = append(r.Guides.Folds, r6(f-a[0]))
	}
	r.sourceRev = e.Doc.Rev
	return r
}

func (bd *builder) doc(e *model.SpreadEntry, info geometry.SpreadInfo, bleedBox Box, r *Render) *Doc {
	in := info
	in.BleedBox = Box{r6(bleedBox[0]), r6(bleedBox[1]), r6(bleedBox[2]), r6(bleedBox[3])}
	in.ExportPx = r.Px
	sp := *e.Spread
	sp.Elements = make([]*model.Element, len(r.place))
	for i, pl := range r.place {
		sp.Elements[i] = pl.el
	}
	return &Doc{ID: e.ID, Rev: e.Doc.Rev, Info: in, Spread: &sp}
}

// innerGuides sets the provider's safety band and gutter (target mm).
func (bd *builder) innerGuides(r *Render) {
	g := bd.s.Product
	wt, ht, so, gu := g.Inner.Width, g.Inner.Height, g.Inner.Safety.Outer, g.Inner.Safety.Gutter
	if so > 0 {
		r.Guides.Safety = [][4]float64{{0, 0, wt, so}, {0, r6(ht - so), wt, so}, {0, 0, so, ht}, {r6(wt - so), 0, so, ht}}
	}
	if gu > 0 {
		gb := Box{r6(wt/2 - gu/2), 0, gu, ht}
		r.Guides.Gutter = &gb
	}
	r.Guides.Folds = []float64{r6(wt / 2)}
}

// mapElements places every element of a spread in virtual space, growing
// edge-touching elements when the mapping grows (§5.2).
func (bd *builder) mapElements(r *Render, sp *model.Spread, m mapping, tw, th float64, allowed [4]bool) {
	tol := bd.s.EdgeTolerance
	gaps := [4]float64{m.GL, m.GT, m.GR, m.GB}
	for _, el := range sp.Elements {
		g := elemGeom(el)
		bb := g.bbox()
		t := touches(bb, tw, th, tol)
		pl := placement{src: el, el: el, g: g, touch: t[0] || t[1] || t[2] || t[3]}
		if m.Grow && growable(el) {
			if nb, grown := growBBox(bb, t, allowed, gaps, m.V); grown {
				x, y, w, h := boxFromBBox(nb, g.Rot)
				pl.el = placed(el, x, y, w, h, 0, 0)
				pl.g = geom{x, y, w, h, g.Rot}
				pl.grown = true
			}
		}
		r.place = append(r.place, pl)
	}
}

// blankRender is an added blank double page in the background colour (§5.4).
func (bd *builder) blankRender(i int) *Render {
	g := bd.s.Product
	a := bd.innerArea()
	m := mapArea(a, g.Inner.Width, g.Inner.Height, bd.s.Mapping)
	id := fmt.Sprintf("blank-%d", i)
	label := fmt.Sprintf("Blank double page %d", i)
	r := bd.newRender("blank", "", label, m, g.Inner.Width, g.Inner.Height)
	info := geometry.Info(bd.b, bd.p.Layout, id, model.TypePages, 0)
	info.Label = label
	info.File = ""
	for i := range info.Pages {
		info.Pages[i].Number = nil
	}
	info.BleedBox = Box{r6(m.V[0]), r6(m.V[1]), r6(m.V[2]), r6(m.V[3])}
	info.ExportPx = r.Px
	bg := bd.b.Defaults.Background
	if bg == "" {
		bg = "#ffffffff"
	}
	sp := &model.Spread{
		Type:        model.TypePages,
		Background:  model.Background{Mode: "whole", Fill: &model.Fill{Kind: "color", Color: bg}},
		PageNumbers: model.PageNumbersToggle{Left: false, Right: false},
		Elements:    []*model.Element{},
	}
	r.Doc = &Doc{ID: id, Rev: "", Info: info, Spread: sp}
	bd.innerGuides(r)
	return r
}

// endpaperRender builds an endpaper render (sheet, page or inner, §5.4).
func (bd *builder) endpaperRender(e *model.SpreadEntry, info geometry.SpreadInfo) *Render {
	b := bd.b
	pw, ph, bl := b.Page.Width, b.Page.Height, b.Page.Bleed
	front := e.Type == model.TypeEndpaperFront
	useBleed := true
	if bd.pre.Target == "book" {
		useBleed = bd.s.Book.Area == "bleed"
	} else {
		useBleed = bd.s.Product.Inner.SourceArea == "bleed"
	}
	eb := 0.0
	if useBleed {
		eb = bl
	}
	sheet := Box{-eb, -eb, r6(2*pw + 2*eb), r6(ph + 2*eb)}
	if front {
		sheet[0] = r6(-pw - eb)
	}
	page := Box{-eb, -eb, r6(pw + 2*eb), r6(ph + 2*eb)}
	kind := e.Type
	var r *Render
	switch bd.s.Endpapers {
	case "inner":
		g := bd.s.Product
		m := mapArea(sheet, g.Inner.Width, g.Inner.Height, bd.s.Mapping)
		r = bd.newRender(kind, e.ID, info.Label, m, g.Inner.Width, g.Inner.Height)
		allowed := [4]bool{false, true, true, true}
		if !front {
			allowed = [4]bool{true, true, false, true}
		}
		bd.mapElements(r, e.Spread, m, pw, ph, allowed)
		pb := Box{-bl, -bl, r6(pw + 2*bl), r6(ph + 2*bl)}
		x0, y0, x1, y1 := pb[0], m.V[1], pb[0]+pb[2], m.V[1]+m.V[3]
		if front {
			x1 = m.V[0] + m.V[2]
		} else {
			x0 = m.V[0]
		}
		r.Doc = bd.doc(e, info, Box{x0, y0, x1 - x0, y1 - y0}, r)
		bd.innerGuides(r)
	case "page":
		if bd.pre.Target == "product" {
			// A provider's single page (Hofmann): half of the double page canvas,
			// mapped like the spreads. Bleed on the outer edge, the top and the
			// bottom; none at the glued edge (the front page is the right half of
			// its sheet, the back page the left half; docs/export.md §5.4).
			g := bd.s.Product
			if front {
				page = Box{0, -eb, r6(pw + eb), r6(ph + 2*eb)}
			} else {
				page = Box{-eb, -eb, r6(pw + eb), r6(ph + 2*eb)}
			}
			wt := g.Inner.Width / 2
			m := mapArea(page, wt, g.Inner.Height, bd.s.Mapping)
			// Keep the glued edge on the glued edge: the horizontal gap goes outside.
			allowed := [4]bool{false, true, true, true}
			if front {
				m.V[0], m.GR, m.GL = 0, m.GL+m.GR, 0
			} else {
				m.V[0], m.GL, m.GR = pw-m.V[2], m.GL+m.GR, 0
				allowed = [4]bool{true, true, false, true}
			}
			r = bd.newRender(kind, e.ID, info.Label, m, wt, g.Inner.Height)
			bd.mapElements(r, e.Spread, m, pw, ph, allowed)
			r.Doc = bd.doc(e, info, m.V, r)
			break
		}
		m := identityMapping(page)
		r = bd.newRender(kind, e.ID, info.Label, m, page[2], page[3])
		bd.mapElements(r, e.Spread, m, pw, ph, [4]bool{})
		r.Doc = bd.doc(e, info, page, r)
	default: // sheet
		m := identityMapping(sheet)
		r = bd.newRender(kind, e.ID, info.Label, m, sheet[2], sheet[3])
		bd.mapElements(r, e.Spread, m, pw, ph, [4]bool{})
		r.Doc = bd.doc(e, info, page, r)
		r.Guides.Folds = []float64{r6(pw + eb)} // the fold, in target mm
	}
	r.sourceRev = e.Doc.Rev
	return r
}

// bookCover is the identity cover render of a book-size preset.
func (bd *builder) bookCover(e *model.SpreadEntry, info geometry.SpreadInfo) *Render {
	a := bd.bookCoverArea()
	m := identityMapping(a)
	r := bd.newRender("cover", e.ID, info.Label, m, a[2], a[3])
	bd.mapElements(r, e.Spread, m, info.Trim[0], info.Trim[1], [4]bool{})
	r.Doc = bd.doc(e, info, a, r)
	z := &coverZones{Wt: a[2], Ht: a[3]}
	for _, f := range info.Folds {
		r.Guides.Folds = append(r.Guides.Folds, r6(f-a[0]))
	}
	if bd.s.CoverLayout == "three" && len(info.Folds) == 2 {
		z.cuts = []float64{r6(info.Folds[0] - a[0]), r6(info.Folds[1] - a[0])}
		r.Guides.Cuts = append([]float64{}, z.cuts...)
	}
	r.zones = z
	r.sourceRev = e.Doc.Rev
	return r
}

// productCover re-lays a wrap cover by panel onto the white area (§5.5), or
// maps a one-piece cover as a whole.
func (bd *builder) productCover(e *model.SpreadEntry, info geometry.SpreadInfo) *Render {
	g := bd.s.Product
	c := g.Cover
	B, H, S, F, Ht := c.Back, c.Hinge, bd.spine, c.Front, c.Height
	Wt := c.Width(S)
	src := bd.b.Cover
	tol := bd.s.EdgeTolerance
	z := &coverZones{B: B, H: H, S: S, F: F, Wt: Wt, Ht: Ht, product: true}
	var r *Render
	// bl: the canvas part outside the cut line (cover.bleed); the source trim is
	// mapped onto the cut area inside it, o = bl in virtual mm.
	bl := c.Bleed
	if src.Layout != "wrap" {
		m := mapArea(Box{0, 0, src.Width, src.Height}, Wt-2*bl, Ht-2*bl, bd.s.Mapping)
		if o := bl / m.K; o > 0 {
			m.V = Box{m.V[0] - o, m.V[1] - o, m.V[2] + 2*o, m.V[3] + 2*o}
			m.GL, m.GT, m.GR, m.GB = m.GL+o, m.GT+o, m.GR+o, m.GB+o
		}
		r = bd.newRender("cover", e.ID, info.Label, m, Wt, Ht)
		bd.mapElements(r, e.Spread, m, src.Width, src.Height, [4]bool{true, true, true, true})
		in := info
		in.BleedBox = m.V
		r.Doc = bd.doc(e, in, m.V, r)
		bd.add(r, PreflightItem{Code: "cover_one_piece", Level: LevelInfo, Where: info.Label,
			msg: i18n.M("This book's cover is one piece without a spine. It is scaled as a whole; check the spine area.")})
	} else {
		cw, ch := src.Width, src.Height
		s := 0.0
		if bd.p.Layout.Spine != nil {
			s = *bd.p.Layout.Spine
		}
		tw := 2*cw + s
		k := (Ht - 2*bl) / ch
		o := bl / k
		vw, vh := Wt/k, Ht/k
		m := mapping{Mode: "panels", K: k, V: Box{0 - o, 0 - o, vw, vh}} // 0 − o: never −0 (JSON, plan hash)
		r = bd.newRender("cover", e.ID, info.Label, m, Wt, Ht)
		mid := func(a, b float64) float64 { return (a + b) / 2 }
		// Target x → virtual x: (x − bl)/k. Each panel is centred on the cut part
		// of its zone.
		delta := map[string]float64{
			"back":  (mid(bl, B+H)-bl)/k - cw/2,
			"spine": (mid(B+H, B+H+S)-bl)/k - (cw + s/2),
			"front": (mid(B+H+S, Wt-bl)-bl)/k - (cw + s + cw/2),
			"whole": (Wt/2-bl)/k - tw/2,
		}
		gL := delta["back"] + o
		gR := vw - o - (tw + delta["front"])
		for _, el := range e.Spread.Elements {
			g0 := elemGeom(el)
			bb := g0.bbox()
			zone := ""
			if el.On != nil {
				zone = *el.On
			} else if overlap1(bb[0], bb[2], 0, cw) > 0.5 && overlap1(bb[0], bb[2], cw+s, tw) > 0.5 {
				zone = "whole"
			} else {
				cx := (bb[0] + bb[2]) / 2
				switch {
				case cx <= cw:
					zone = "back"
				case cx <= cw+s:
					zone = "spine"
				default:
					zone = "front"
				}
			}
			d := delta[zone]
			ng := geom{g0.X + d, g0.Y, g0.W, g0.H, g0.Rot}
			t := touches(bb, tw, ch, tol)
			pl := placement{src: el, zone: zone, touch: t[0] || t[1] || t[2] || t[3]}
			// Top and bottom grow only into a cover bleed (gap o; 0 without one).
			allowed := [4]bool{zone == "back" || zone == "whole", true, zone == "front" || zone == "whole", true}
			if growable(el) {
				if nb, grown := growBBox(ng.bbox(), t, allowed, [4]float64{gL, o, gR, o}, m.V); grown {
					x, y, w, h := boxFromBBox(nb, g0.Rot)
					ng = geom{x, y, w, h, g0.Rot}
					pl.grown = true
				}
			}
			pl.g = ng
			pl.el = placed(el, ng.X, ng.Y, ng.W, ng.H, d, 0)
			r.place = append(r.place, pl)
		}
		in := info
		th := (Ht - 2*bl) / k
		in.Trim = [2]float64{r6((Wt - 2*bl) / k), r6(th)}
		in.Bleed = r6(o)
		in.Origins = nil
		in.Folds = []float64{r6((B + H - bl) / k), r6((B + H + S - bl) / k)}
		in.Pages = []geometry.Page{
			{Role: "back-cover", Label: "Back cover", Rect: Box{0, 0, r6((B + H - bl) / k), r6(th)}, Safe: src.Safe},
			{Role: "spine", Label: "Spine", Rect: Box{r6((B + H - bl) / k), 0, r6(S / k), r6(th)}},
			{Role: "front-cover", Label: "Front cover", Rect: Box{r6((B + H + S - bl) / k), 0, r6((H + F - bl) / k), r6(th)}, Safe: src.Safe},
		}
		r.Doc = bd.doc(e, in, m.V, r)
		bd.add(r, PreflightItem{Code: "cover_relayout", Level: LevelInfo, Where: info.Label, Value: r6(S),
			msg: i18n.M("The cover is rearranged for the new size: back cover, spine and front cover each keep their content. The spine is %.2f cm (for %d pages).",
				S/10, bd.pt)})
	}
	r.Guides.Folds = []float64{r6(B + H), r6(B + H + S)}
	if H > 0 { // Hofmann covers have no hinge strips
		r.Guides.Hinges = [][2]float64{{r6(B), r6(H)}, {r6(B + H + S), r6(H)}}
	}
	if c.Logo != nil {
		l := c.Logo.Rect
		r.Guides.Logo = &l
	}
	if bd.s.CoverLayout == "three" {
		z.cuts = []float64{r6(B + H), r6(B + H + S)}
		if bd.s.CoverHinges || H == 0 {
			r.Guides.Cuts = []float64{r6(B + H), r6(B + H + S)}
		} else {
			z.hingesDropped = true
			r.Guides.Cuts = []float64{r6(B), r6(B + H), r6(B + H + S), r6(B + 2*H + S)}
		}
	}
	r.zones = z
	r.sourceRev = e.Doc.Rev
	return r
}

// nameOutputs sets the outputs (files and pixel rects) of a render (§6, §10).
func (bd *builder) nameOutputs(r *Render, digits int) {
	nn := fmt.Sprintf("%0*d", digits, r.Number)
	W, Hp := r.Px[0], r.Px[1]
	wt, ht := r.MM[0], r.MM[1]
	X := func(x float64) int { return int(math.Floor(x*float64(W)/wt + 0.5)) }
	out := func(file, piece string, x0, x1 int, m0, m1 float64) Output {
		return Output{File: file, Piece: piece, Rect: [4]int{x0, 0, x1 - x0, Hp}, MM: [2]float64{r6(m1 - m0), r6(ht)},
			MMRect: Box{r6(m0), 0, r6(m1 - m0), r6(ht)}}
	}
	name := "cover"
	if r.Kind != "cover" {
		name = r.Doc.ID
	}
	switch {
	case r.Kind == "cover" && r.zones != nil && len(r.zones.cuts) == 2:
		z := r.zones
		c1, c2 := z.cuts[0], z.cuts[1]
		b0, b1, s0, s1, f0, f1 := 0.0, c1, c1, c2, c2, wt
		if z.product && z.hingesDropped {
			b1, f0 = z.B, z.B+2*z.H+z.S
		}
		r.Outputs = []Output{
			out(nn+"a_"+name+"-back"+bd.ext, "back", X(b0), X(b1), b0, b1),
			out(nn+"b_"+name+"-spine"+bd.ext, "spine", X(s0), X(s1), s0, s1),
			out(nn+"c_"+name+"-front"+bd.ext, "front", X(f0), W, f0, f1),
		}
	case r.Kind == "page":
		b := bd.b
		eb := 0.0
		if bd.s.Book.Area == "bleed" {
			eb = b.Page.Bleed
		}
		ax := r.Area[0]
		l1 := b.Page.Width + eb - ax
		r0 := b.Page.Width - eb - ax
		r.Outputs = []Output{
			out(nn+"_"+name+"-left"+bd.ext, "left", 0, X(l1), 0, l1),
			out(nn+"_"+name+"-right"+bd.ext, "right", X(r0), W, r0, wt),
		}
	default:
		r.Outputs = []Output{out(nn+"_"+name+bd.ext, "whole", 0, W, 0, wt)}
	}
}

// planHash is the first 16 hex digits of sha256 over the canonical JSON of
// {settings, product, book_rev, spread revs, renders without doc}.
func planHash(plan *Plan, p *model.Project) (string, error) {
	revs := map[string]string{}
	for _, e := range p.Spreads {
		if e.Listed && e.Doc != nil {
			revs[e.ID] = e.Doc.Rev
		}
	}
	rs := make([]Render, len(plan.Renders))
	for i, r := range plan.Renders {
		rs[i] = *r
		rs[i].Doc = nil
	}
	data, err := json.Marshal(map[string]any{
		"settings": plan.Settings, "product": plan.Product, "book_rev": plan.BookRev, "revs": revs, "renders": rs,
	})
	if err != nil {
		return "", err
	}
	// The whole plan (with the docs) must encode too, or the response is empty.
	if _, err := json.Marshal(plan); err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:16], nil
}

// endpaperHasContent reports a visible element or a non-white background.
func endpaperHasContent(sp *model.Spread) bool {
	for _, el := range sp.Elements {
		if !el.Hidden {
			return true
		}
	}
	bg := sp.Background
	fills := []*model.Fill{bg.Fill}
	for _, p := range bg.Parts {
		fills = append(fills, p.Fill)
	}
	for _, f := range fills {
		if f == nil {
			continue
		}
		if f.Kind != "color" || !isWhite(f.Color) {
			return true
		}
	}
	return false
}

func isWhite(c string) bool {
	switch len(c) {
	case 7:
		return c == "#ffffff" || c == "#FFFFFF"
	case 9:
		return c[7:] == "00" || c[:7] == "#ffffff" || c[:7] == "#FFFFFF"
	}
	return c == ""
}
