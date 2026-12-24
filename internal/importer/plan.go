package importer

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"pliego/internal/i18n"
	"pliego/internal/model"
	"pliego/internal/pha"
)

// imp is one running import.
type imp struct {
	ctx       context.Context
	opt       Options
	src       string
	dir       string // temporary output folder
	f         *pha.File
	book      *pha.Book
	u         units
	sourceSHA string

	product     *Product
	productWarn string
	spineDesc   string

	// Book geometry (px at u.ppi).
	pageW, pageH      int32
	pageBleed         int32
	pageSafe          int32
	hasPageSafe       bool
	cover             bool
	coverLayout       string // wrap | one-piece
	coverW, coverH    int32
	coverBleed        int32
	coverSafe         int32
	hasCoverSafe      bool
	spinePx           int32
	endFront, endBack bool
	innerSpreads      int

	spreads []*spreadPlan

	// Files written.
	images     map[uint32]*fileOut // ImageData id → images/…
	masks      map[uint32]*fileOut // FrameBoxMask id → assets/masks/…
	clips      map[uint32]*fileOut // ImageData of a clipart ImageBox → assets/cliparts/…
	bySHA      map[string]*fileOut
	usedNames  map[string]bool // lower-case project-relative paths
	baked      map[uint32]string
	bakedFmt   map[uint32]uint32
	thumbs     map[uint32]string // Sheet id → import/thumbs/…
	objSpread  map[uint32]string
	objElement map[uint32]string
	fontUses   map[string]*fontUse
	fontOrder  []string
	fontStatus map[string]*ReportFont

	rep      *Report
	warnings []string
	dropped  []ReportDropped
}

// spreadPlan is one Pliego spread.
type spreadPlan struct {
	id      string
	typ     string // model.TypeCover, …
	sp      *pha.Spread
	offX    int32 // px subtracted from x (single-page sheets: the page's left edge)
	label   string
	pages   []int32
	els     []*elemPlan
	thumb   string
	elCount int
}

// elemPlan is one imported element.
type elemPlan struct {
	el     *pha.Element
	sp     *spreadPlan
	id     string
	typ    string // photo | text | image | shape | x-pha-…
	result string // live | baked | placeholder
	reason string // why baked (plain language)
	notes  []string
	node   *yaml.Node
	text   *textPlan
	fonts  []fontKey
}

func (im *imp) warnf(en string, a ...any) {
	im.warnings = append(im.warnings, fmt.Sprintf(en, a...))
}

func pageCats(sp *pha.Spread) map[int32]*pha.Page {
	m := map[int32]*pha.Page{}
	for _, pr := range sp.Pages {
		if pr.Page != nil {
			if _, ok := m[pr.Page.Category]; !ok {
				m[pr.Page.Category] = pr.Page
			}
		}
	}
	return m
}

// plan validates the book and decides the Pliego structure.
func (im *imp) plan() error {
	f := im.f
	name := im.opt.SourceName
	im.book = f.Book(im.opt.Release)
	b := im.book
	if b.Album == nil || len(b.Spreads) == 0 {
		detail := i18n.M("it has no album record")
		if b.Album != nil {
			detail = i18n.M("it has no spreads")
		}
		if len(f.Problems) > 0 {
			detail = i18n.M("%s; %s", detail, f.Problems[0])
		}
		return newErr(CodeDamaged, nil, "“%s” looks damaged (%s). If you have a backup copy of this book, try that one.", name, detail)
	}
	al := b.Album
	im.u = units{ppi: b.PixelsPerInch()}
	im.product, im.productWarn = LookupProduct(int(al.ID), int(al.CoverID), im.opt.DBPaths)

	// Photobooks only: a puzzle or other product has no inner pages, or a
	// product mask, or a non-254 dpi canvas.
	hasInner, productMask := false, false
	for _, sp := range b.Spreads {
		if sp.Sheet == nil {
			continue
		}
		if _, ok := pageCats(sp)[pha.CategoryInner]; ok {
			hasInner = true
		}
		for _, el := range sp.Elements {
			if el.Class == pha.ClassProductMaskBox || (el.Layer != nil && el.Layer.Name == pha.NameProductMask) {
				productMask = true
			}
		}
	}
	if !hasInner || productMask {
		what := i18n.M("another kind of FotoLibro product")
		if im.product != nil && im.product.Name != "" {
			what = i18n.M("a “%s”", im.product.Name)
		}
		return newErr(CodeNotPhotobook, nil, "“%s” is %s, not a photobook. Pliego can only import FotoLibro photobooks.", name, what)
	}

	// Classify the sheets.
	inner := 0
	for _, sp := range b.Spreads {
		if sp.Sheet == nil {
			im.warnf("Spread %d (object %d) is missing from the file and was skipped.", sp.Index+1, sp.ID)
			continue
		}
		cats := pageCats(sp)
		p := &spreadPlan{sp: sp}
		for _, pr := range sp.Pages {
			if pr.Page != nil {
				p.pages = append(p.pages, pr.Page.Number)
			}
		}
		switch {
		case cats[pha.CategoryBackCover] != nil || cats[pha.CategoryFrontCover] != nil:
			p.id, p.typ, p.label = model.TypeCover, model.TypeCover, "Cover"
			back, front := cats[pha.CategoryBackCover], cats[pha.CategoryFrontCover]
			if back == nil || front == nil {
				return newErr(CodeDamaged, nil, "“%s” looks damaged: the cover has only one page.", name)
			}
			im.cover, im.coverLayout = true, "wrap"
			im.coverW, im.coverH = back.Right-back.Left, back.Bottom-back.Top
			im.spinePx = front.Left - back.Right
			if back.MarginLeft > 0 {
				im.coverSafe, im.hasCoverSafe = back.MarginLeft, true
			}
			im.coverBleed = sp.Sheet.BleedLeft
			if im.spinePx != al.BackSize {
				im.warnf("The spine on the cover sheet is %d px wide but the album says %d px; the cover sheet was used.", im.spinePx, al.BackSize)
			}
		case cats[pha.CategoryOnePieceCover] != nil:
			pg := cats[pha.CategoryOnePieceCover]
			p.id, p.typ, p.label = model.TypeCover, model.TypeCover, "Cover"
			im.cover, im.coverLayout = true, "one-piece"
			im.coverW, im.coverH = pg.Right-pg.Left, pg.Bottom-pg.Top
			im.coverBleed = sp.Sheet.BleedLeft
			p.offX = pg.Left
		case cats[pha.CategoryFirstSingle] != nil:
			pg := cats[pha.CategoryFirstSingle]
			p.id, p.typ, p.label = model.TypeEndpaperFront, model.TypeEndpaperFront, "Front endpaper"
			p.offX = pg.Left
			im.endFront = true
		case cats[pha.CategoryLastSingle] != nil:
			pg := cats[pha.CategoryLastSingle]
			p.id, p.typ, p.label = model.TypeEndpaperBack, model.TypeEndpaperBack, "Back endpaper"
			p.offX = pg.Left
			im.endBack = true
		case cats[pha.CategoryInner] != nil:
			inner++
			p.id, p.typ = fmt.Sprintf("s%02d", inner), model.TypePages
			nums := []string{}
			for _, n := range p.pages {
				if n > 0 {
					nums = append(nums, fmt.Sprint(n))
				}
			}
			p.label = "Pages " + strings.Join(nums, "-")
			pg := cats[pha.CategoryInner]
			if im.pageW == 0 {
				im.pageW, im.pageH = pg.Right-pg.Left, pg.Bottom-pg.Top
				im.pageBleed = sp.Sheet.BleedLeft
				if pg.MarginLeft > 0 {
					im.pageSafe, im.hasPageSafe = pg.MarginLeft, true
				}
			}
		default:
			im.warnf("Spread %d (object %d) has no recognised pages and was skipped.", sp.Index+1, sp.ID)
			continue
		}
		im.spreads = append(im.spreads, p)
	}
	im.innerSpreads = inner
	if im.pageW == 0 {
		return newErr(CodeNotPhotobook, nil, "“%s” has no inner pages, so it is not a photobook Pliego can import.", name)
	}
	// Single-page sheets: the page sits on one half; keep only its own x range.
	if mm := int32(al.HorzSizeMM); mm > 0 && im.u.ppi == 254 && mm*10 != im.pageW {
		im.warnf("The album says the page is %d mm wide but the page rectangles are %.1f mm; the rectangles were used.", mm, im.u.mm(float64(im.pageW)))
	}
	pages := 2 * inner
	if int(al.NumberOfPages) != pages {
		im.warnf("The album says %d pages, but %d inner spreads (%d pages) were found.", al.NumberOfPages, inner, pages)
	}
	// Order check: Pliego wants cover, endpaper-front, pages…, endpaper-back.
	order := make([]string, 0, len(im.spreads))
	for _, p := range im.spreads {
		order = append(order, p.typ)
	}
	if !sort.SliceIsSorted(im.spreads, func(i, j int) bool { return typeRank(im.spreads[i].typ) < typeRank(im.spreads[j].typ) }) {
		im.warnf("The spreads are in an unusual order (%s); they were put in book order.", strings.Join(order, ", "))
		sort.SliceStable(im.spreads, func(i, j int) bool { return typeRank(im.spreads[i].typ) < typeRank(im.spreads[j].typ) })
	}
	// Duplicate special spreads would break the order rules: keep the first.
	seen := map[string]bool{}
	kept := im.spreads[:0]
	for _, p := range im.spreads {
		if p.typ != model.TypePages && seen[p.typ] {
			im.warnf("A second %s spread (object %d) was found; only the first was imported.", p.typ, p.sp.ID)
			continue
		}
		seen[p.typ] = true
		kept = append(kept, p)
	}
	im.spreads = kept
	return nil
}

func typeRank(t string) int {
	switch t {
	case model.TypeCover:
		return 0
	case model.TypeEndpaperFront:
		return 1
	case model.TypeEndpaperBack:
		return 3
	}
	return 2
}

// pageCount is the Pliego page count (2 per inner spread).
func (im *imp) pageCount() int { return 2 * im.innerSpreads }
