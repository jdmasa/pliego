// Package newbook creates empty photobooks: the "New photobook" dialog of the
// start screen (docs/start-screen.md). It offers a list of book formats and
// writes a new project folder (book.yaml, a cover, endpapers when the format
// has them, and blank double pages) under the projects root.
//
// The provider formats are derived from the export presets
// (internal/export/presets.yaml, target: product): the book is sized so that
// its spreads map onto the provider's canvas 1:1 (export mode "scale", k = 1,
// nothing cut), and its product name makes Export suggest that preset.
package newbook

import (
	"math"
	"strings"

	"pliego/internal/export"
	"pliego/internal/i18n"
)

// Limits of a new book.
const (
	// MaxPages is the largest page count of a new book (the editor's limit:
	// edit.MaxSpreads double pages).
	MaxPages = 500
	// MinCustomMM and MaxCustomMM bound a custom page width or height.
	MinCustomMM = 50
	MaxCustomMM = 600
	// MaxTitle is the longest title, in characters.
	MaxTitle = 120
	// DefaultBleed is the page bleed of every new book (mm, format default).
	DefaultBleed = 3
	// CustomID is the format id of a custom size.
	CustomID = "custom"
)

// Format is one choice of the dialog (GET /api/book-formats).
type Format struct {
	ID       string `json:"id"`
	Group    string `json:"group"`     // optgroup: the provider, "FotoLibro (old sizes)" or "Other"
	Name     string `json:"name"`      // option text
	Note     string `json:"note"`      // one line under the select
	Preset   string `json:"preset"`    // export preset that matches 1:1 ("" = none)
	Product  string `json:"product"`   // product.name written to book.yaml ("" = none)
	Custom   bool   `json:"custom"`    // width and height come from the request
	Page     *Page  `json:"page"`      // nil for custom
	Cover    *Cover `json:"cover"`     // nil = no printed cover
	Endpaper bool   `json:"endpapers"` // the first and last page are single pages (default for this format)
	// EndpaperPages: the provider counts those two pages in its page count (Hofmann: 24 = 1 + 11 double pages + 1).
	EndpaperPages bool  `json:"endpaper_pages"`
	Pages         Pages `json:"pages"`

	noteMsg i18n.Msg // Note as an English format (In)
}

// Page is the trimmed page size and bleed (mm).
type Page struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	Bleed  float64 `json:"bleed"`
}

// Cover is a wrap cover: one panel, the height, bleed and the spine rule (mm).
type Cover struct {
	Width   float64 `json:"width"`
	Height  float64 `json:"height"`
	Bleed   float64 `json:"bleed"`
	Base    float64 `json:"spine_base"`
	PerPage float64 `json:"spine_per_page"`
}

// Pages is the page count range and the default.
type Pages struct {
	Min     int `json:"min"`
	Max     int `json:"max"`
	Step    int `json:"step"`
	Default int `json:"default"`
}

// Allowed reports whether n pages are allowed: even, within min..max, and on
// the step counted from min.
func (p Pages) Allowed(n int) bool {
	if n < 2 || n%2 != 0 || n < p.Min || n > p.Max {
		return false
	}
	step := p.Step
	if step < 2 {
		step = 2
	}
	return (n-p.Min)%step == 0
}

// oldFotoLibro are the sizes of the discontinued FotoLibro program, so a new
// book can match the user's imported ones (values as the importer writes them).
var oldFotoLibro = []Format{
	{
		ID: "fotolibro-plus-20x15", Group: "FotoLibro (old sizes)", Name: "Fotolibro Plus 20x15 (as in FotoLibro)",
		Product:  "Fotolibro Plus 20x15, Tapa Acolchada",
		Page:     &Page{Width: 201, Height: 147, Bleed: DefaultBleed},
		Cover:    &Cover{Width: 210, Height: 153, Bleed: 6, Base: 7, PerPage: 0.2},
		Endpaper: true,
		Pages:    Pages{Min: 20, Max: 60, Step: 20},
	},
	{
		ID: "fotolibro-probook-19x19", Group: "FotoLibro (old sizes)", Name: "ProBook 19x19 (as in FotoLibro)",
		Product:  "ProBook 19x19, Tapa Acolchada",
		Page:     &Page{Width: 190, Height: 190, Bleed: DefaultBleed},
		Cover:    &Cover{Width: 199, Height: 196, Bleed: 6, Base: 9, PerPage: 0.4},
		Endpaper: true,
		Pages:    Pages{Min: 20, Max: 60, Step: 10},
	},
}

// custom is the "Custom size" choice.
var custom = Format{
	ID: CustomID, Group: "Other", Name: "Custom size", Custom: true,
	Note:    "Any page size. Export makes images at the book's own size for any print shop.",
	noteMsg: i18n.M("Any page size. Export makes images at the book's own size for any print shop."),
	Pages:   Pages{Min: 2, Max: MaxPages, Step: 2, Default: 20},
}

// Formats lists every choice: the provider products of the export presets
// (in presets.yaml order), the old FotoLibro sizes, then "Custom size".
func Formats() ([]Format, error) {
	table, err := export.Presets()
	if err != nil {
		return nil, err
	}
	var out []Format
	for _, p := range table.Presets {
		if f, ok := fromPreset(table, p); ok {
			out = append(out, f)
		}
	}
	for _, f := range oldFotoLibro {
		f.Pages.Default = f.Pages.Min
		if s := table.Suggest(f.Product); s != nil && s.Target == "product" {
			f.noteMsg = i18n.M("The size of the old FotoLibro books. Export fits it onto “%s”.", s.Name)
			f.Note = f.noteMsg.String()
		} else {
			f.noteMsg = i18n.M("The size of the old FotoLibro books.")
			f.Note = f.noteMsg.String()
		}
		out = append(out, f)
	}
	out = append(out, custom)
	return out, nil
}

// Find returns the format with an id.
func Find(id string) (Format, bool) {
	all, err := Formats()
	if err != nil {
		return Format{}, false
	}
	for _, f := range all {
		if f.ID == id {
			return f, true
		}
	}
	return Format{}, false
}

// fromPreset derives a book format from a product preset so that export maps
// it 1:1: the spread's source area (bleed box or trim box) has exactly the
// canvas size, and the cover panel equals the provider's back panel + hinge at
// the white area's height (export.md §5.2, §5.5).
func fromPreset(table *export.PresetTable, p *export.Preset) (Format, bool) {
	if p.Target != "product" || p.Product == nil {
		return Format{}, false
	}
	pr := p.Product
	in := pr.Inner
	if in.Width <= 0 || in.Height <= 0 {
		return Format{}, false
	}
	// The provider's bleed (cover.bleed, e.g. Hofmann 4.5 mm) is the book's bleed
	// too, so the book's trim lands on the provider's cut line; providers that
	// cut at the canvas edge (FotoPrix, bleed 0) get the format default, 3 mm.
	bleed := float64(DefaultBleed)
	if pr.Cover.Bleed > 0 {
		bleed = pr.Cover.Bleed
	}
	page := &Page{Bleed: bleed}
	if in.SourceArea == "trim" {
		page.Width, page.Height = in.Width/2, in.Height
	} else {
		page.Width, page.Height = (in.Width-2*bleed)/2, in.Height-2*bleed
	}
	page.Width, page.Height = round3(page.Width), round3(page.Height)
	if page.Width < 20 || page.Height < 20 {
		return Format{}, false
	}
	var cover *Cover
	if c := pr.Cover; c.Height > 0 && (c.Back > 0 || c.Front > 0) {
		// The panel is the cut part of the back zone (back + hinge − bleed) and
		// the height the cut part of the white area, so export's k is 1 (§5.5).
		panel := math.Max(c.Back, c.Front) + c.Hinge - c.Bleed
		cb := 6.0
		if c.Bleed > 0 {
			cb = c.Bleed
		}
		cover = &Cover{Width: round3(panel), Height: round3(c.Height - 2*c.Bleed), Bleed: cb, Base: c.Spine.Base, PerPage: c.Spine.PerPage}
	}
	pages := Pages{Min: pr.Pages.Min, Max: pr.Pages.Max, Step: pr.Pages.Step}
	if pages.Step < 2 || pages.Step%2 != 0 {
		pages.Step = 2
	}
	if pages.Min < 2 {
		pages.Min = 2
	}
	if pages.Min%2 != 0 {
		pages.Min++
	}
	if pages.Max <= 0 || pages.Max > MaxPages {
		pages.Max = MaxPages
	}
	if pages.Min > pages.Max {
		return Format{}, false
	}
	pages.Default = pages.Min
	group := p.Provider
	if group == "" {
		group = "Print shops"
	}
	name := pr.Name
	if name == "" {
		name = p.Name
	}
	f := Format{
		ID: p.ID, Group: group, Name: name, Preset: p.ID, Product: productName(table, p),
		Page: page, Cover: cover, Endpaper: p.Endpapers != "" && p.Endpapers != "skip", EndpaperPages: p.Endpapers == "page", Pages: pages,
	}
	f.noteMsg = i18n.M("Made to measure for “%s”: export fills its pages exactly, nothing is cut.", i18n.LocalText(p.Name))
	f.Note = f.noteMsg.String()
	return f, true
}

// productName is the product.name that makes Export suggest preset p
// (PresetTable.Suggest matches a prefix of the product name).
func productName(table *export.PresetTable, p *export.Preset) string {
	cands := []string{p.Product.Name}
	cands = append(cands, p.SuggestFor...)
	cands = append(cands, p.Name)
	for _, c := range cands {
		if strings.TrimSpace(c) != "" && table.Suggest(c) == p {
			return c
		}
	}
	if p.Product.Name != "" {
		return p.Product.Name
	}
	return p.Name
}

func round3(f float64) float64 { return math.Round(f*1000) / 1000 }

// CustomFormat builds the format of a custom page size (mm): bleed 3, a wrap
// cover panel 6 mm wider and taller than the page (close to the FotoLibro
// books), a spine of 6 mm + 0.1 mm per page, no endpapers.
func CustomFormat(width, height float64) Format {
	f := custom
	f.Page = &Page{Width: round3(width), Height: round3(height), Bleed: DefaultBleed}
	f.Cover = &Cover{Width: round3(width + 6), Height: round3(height + 6), Bleed: 6, Base: 6, PerPage: 0.1}
	f.Pages.Default = 20
	return f
}

// In returns the format with its texts in lang. Group and name are catalog
// keys when Pliego wrote them (provider and product names have no entry and
// stay as they are).
func (f Format) In(lang string) Format {
	if lang != i18n.CA {
		return f
	}
	f.Group = i18n.T(lang, f.Group)
	f.Name = i18n.T(lang, f.Name)
	if !f.noteMsg.IsZero() {
		f.Note = f.noteMsg.In(lang)
	}
	return f
}

// Localize returns the formats in lang.
func Localize(lang string, fs []Format) []Format {
	if lang != i18n.CA {
		return fs
	}
	out := make([]Format, len(fs))
	for i, f := range fs {
		out[i] = f.In(lang)
	}
	return out
}
