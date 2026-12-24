// Package export implements print export (milestone 4, docs/export.md):
// presets, settings, the export plan (mapping geometry, cover re-layout,
// mapped docs, outputs), server-side preflight, export jobs that receive
// rendered rows from the browser, the TIFF/PNG/JPEG encoders, export.yaml and
// ZIP downloads. The browser is the only renderer (ADR-009); this package
// never draws.
package export

import (
	_ "embed"
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"pliego/internal/geometry"
)

//go:embed presets.yaml
var presetsYAML []byte

// PresetTable is presets.yaml.
type PresetTable struct {
	Version int       `yaml:"version" json:"version"`
	Presets []*Preset `yaml:"presets" json:"presets"`
}

// Preset is one entry of presets.yaml (docs/export.md §3.2).
type Preset struct {
	ID               string           `yaml:"id" json:"id"`
	Name             string           `yaml:"name" json:"name"`
	Provider         string           `yaml:"provider" json:"provider"`
	Notes            string           `yaml:"notes" json:"notes"`
	SuggestFor       []string         `yaml:"suggest_for" json:"suggest_for"`
	Target           string           `yaml:"target" json:"target"`
	Book             *BookArea        `yaml:"book,omitempty" json:"book,omitempty"`
	Product          *ProductGeometry `yaml:"product,omitempty" json:"product,omitempty"`
	Formats          []string         `yaml:"formats" json:"formats"`
	Format           string           `yaml:"format" json:"format"`
	DPI              int              `yaml:"dpi" json:"dpi"`
	CoverLayouts     []string         `yaml:"cover_layouts" json:"cover_layouts"`
	CoverLayout      string           `yaml:"cover_layout" json:"cover_layout"`
	CoverHinges      bool             `yaml:"cover_hinges" json:"cover_hinges"`
	EndpapersOptions []string         `yaml:"endpapers_options" json:"endpapers_options"`
	Endpapers        string           `yaml:"endpapers" json:"endpapers"`
	Mappings         []string         `yaml:"mappings,omitempty" json:"mappings"`
	Mapping          string           `yaml:"mapping,omitempty" json:"mapping"`
	// Derived holds numbers for display only (never trusted from a client).
	Derived *PresetDerived `yaml:"-" json:"derived,omitempty"`
}

// BookArea is the `book` block of a book-size preset.
type BookArea struct {
	Area        string `yaml:"area" json:"area"` // bleed | trim
	SinglePages bool   `yaml:"single_pages" json:"single_pages"`
}

// ProductGeometry is a provider product, all lengths in mm (§3.2).
type ProductGeometry struct {
	Name     string        `yaml:"name" json:"name"`
	Measured string        `yaml:"measured" json:"measured"`
	Pages    PageRange     `yaml:"pages" json:"pages"`
	Inner    InnerGeometry `yaml:"inner" json:"inner"`
	Cover    CoverGeometry `yaml:"cover" json:"cover"`
}

// PageRange is the page count a product accepts.
type PageRange struct {
	Min  int `yaml:"min" json:"min"`
	Max  int `yaml:"max" json:"max"`
	Step int `yaml:"step" json:"step"`
}

// InnerGeometry is the double-page canvas.
type InnerGeometry struct {
	Width      float64 `yaml:"width" json:"width"`
	Height     float64 `yaml:"height" json:"height"`
	SourceArea string  `yaml:"source_area" json:"source_area"` // bleed | trim
	Safety     Safety  `yaml:"safety" json:"safety"`
}

// Safety is the provider's hatched band: outer edges and a centred gutter.
type Safety struct {
	Outer  float64 `yaml:"outer" json:"outer"`
	Gutter float64 `yaml:"gutter" json:"gutter"`
}

// CoverGeometry is the cover's white area (the whole exported canvas).
type CoverGeometry struct {
	Height float64 `yaml:"height" json:"height"`
	Back   float64 `yaml:"back" json:"back"`
	Hinge  float64 `yaml:"hinge" json:"hinge"`
	Front  float64 `yaml:"front" json:"front"`
	// Bleed is the part of the canvas outside the cut line on all four sides
	// (included in Height, Back and Front; 0 = the canvas is cut exactly at its
	// edge, FotoPrix). The source cover's trim is mapped inside it (§5.5).
	Bleed     float64        `yaml:"bleed,omitempty" json:"bleed,omitempty"`
	Spine     SpineRule      `yaml:"spine" json:"spine"`
	Logo      *LogoZone      `yaml:"logo,omitempty" json:"logo"`
	Reference *CoverRefSheet `yaml:"reference,omitempty" json:"reference,omitempty"`
}

// SpineRule computes the spine: round_to(base + per_page × pages, round).
type SpineRule struct {
	Base    float64 `yaml:"base" json:"base"`
	PerPage float64 `yaml:"per_page" json:"per_page"`
	Round   float64 `yaml:"round" json:"round"`
}

// LogoZone is the provider's logo rectangle in white-area coordinates.
type LogoZone struct {
	Rect   [4]float64 `yaml:"rect" json:"rect"`
	Margin float64    `yaml:"margin" json:"margin"`
	// What completes the logo_zone message "<provider> prints <what>." (default
	// "its logo at the bottom centre of the back cover").
	What string `yaml:"what,omitempty" json:"what,omitempty"`
}

// CoverRefSheet is informative only (white area + grey wrap; never exported).
type CoverRefSheet struct {
	Sheet [2]float64 `yaml:"sheet" json:"sheet"`
}

// PresetDerived are display numbers at the preset's default dpi.
type PresetDerived struct {
	InnerPx     *[2]int     `json:"inner_px,omitempty"`
	SpineMinMM  *float64    `json:"spine_min_mm,omitempty"`
	SpineMaxMM  *float64    `json:"spine_max_mm,omitempty"`
	CoverMinMM  *[2]float64 `json:"cover_min_mm,omitempty"`
	CoverMinPx  *[2]int     `json:"cover_min_px,omitempty"`
	ReferencePx *[2]int     `json:"reference_px,omitempty"`
}

// MinSpineRound is the smallest spine rounding step accepted (mm).
const MinSpineRound = 0.01

// SpineFor returns the spine width for a page count (§3.2).
func (c CoverGeometry) SpineFor(pages int) float64 {
	v := c.Spine.Base + c.Spine.PerPage*float64(pages)
	if c.Spine.Round > 0 {
		v = math.Floor(v/c.Spine.Round+0.5+1e-9) * c.Spine.Round
	}
	return r6(v)
}

// Width returns the white-area width for a spine.
func (c CoverGeometry) Width(spine float64) float64 {
	return r6(c.Back + 2*c.Hinge + spine + c.Front)
}

func r6(x float64) float64 { return math.Round(x*1e6) / 1e6 }

// Px converts target mm to pixels (round half up, §5.1).
func Px(mm float64, dpi int) int { return geometry.PxRound(r6(mm), float64(dpi)) }

var (
	tableOnce sync.Once
	table     *PresetTable
	tableErr  error
)

// Presets returns the embedded preset table (parsed and validated once).
func Presets() (*PresetTable, error) {
	tableOnce.Do(func() {
		table, tableErr = ParsePresets(presetsYAML)
	})
	return table, tableErr
}

// Find returns a preset by id.
func (t *PresetTable) Find(id string) *Preset {
	for _, p := range t.Presets {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// Suggest returns the preset whose suggest_for matches a product name.
func (t *PresetTable) Suggest(product string) *Preset {
	low := strings.ToLower(product)
	for _, p := range t.Presets {
		for _, s := range p.SuggestFor {
			if s != "" && strings.HasPrefix(low, strings.ToLower(s)) {
				return p
			}
		}
	}
	return t.Find("generic-bleed")
}

var presetIDRe = regexp.MustCompile(`^[a-z0-9-]{1,60}$`)

// Enumerations.
var (
	allFormats      = []string{FormatTIFF, FormatPNG, FormatJPEG}
	allCoverLayouts = []string{"one", "three", "none"}
	allEndpapers    = []string{"sheet", "page", "inner", "skip"}
	allMappings     = []string{"auto", "adapt", "fill", "fit"}
)

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func subset(list, all []string) bool {
	for _, x := range list {
		if !contains(all, x) {
			return false
		}
	}
	return true
}

// ParsePresets parses and validates a preset table.
func ParsePresets(data []byte) (*PresetTable, error) {
	var t PresetTable
	if err := yaml.Unmarshal(data, &t); err != nil {
		return nil, fmt.Errorf("presets.yaml: %w", err)
	}
	if t.Version != 1 {
		return nil, fmt.Errorf("presets.yaml: version %d is not supported", t.Version)
	}
	seen := map[string]bool{}
	for i, p := range t.Presets {
		where := fmt.Sprintf("presets.yaml preset %d (%s)", i+1, p.ID)
		bad := func(format string, args ...any) error {
			return fmt.Errorf("%s: %s", where, fmt.Sprintf(format, args...))
		}
		if !presetIDRe.MatchString(p.ID) {
			return nil, bad("id must match [a-z0-9-]{1,60}")
		}
		if seen[p.ID] {
			return nil, bad("duplicate id")
		}
		seen[p.ID] = true
		if p.Name == "" {
			return nil, bad("name is empty")
		}
		if len(p.Formats) == 0 || !subset(p.Formats, allFormats) || !contains(p.Formats, p.Format) {
			return nil, bad("formats must be a subset of tiff, png, jpeg that contains format")
		}
		if p.DPI < 72 || p.DPI > 1200 {
			return nil, bad("dpi must be 72..1200")
		}
		if !subset(p.CoverLayouts, allCoverLayouts) || !contains(p.CoverLayouts, p.CoverLayout) {
			return nil, bad("cover_layouts must contain cover_layout")
		}
		if !subset(p.EndpapersOptions, allEndpapers) || !contains(p.EndpapersOptions, p.Endpapers) {
			return nil, bad("endpapers_options must contain endpapers")
		}
		switch p.Target {
		case "book":
			if p.Book == nil || (p.Book.Area != "bleed" && p.Book.Area != "trim") {
				return nil, bad("target book needs book: {area: bleed|trim}")
			}
			if p.Product != nil || len(p.Mappings) > 0 || contains(p.EndpapersOptions, "inner") {
				return nil, bad("target book cannot have product, mappings or endpapers inner")
			}
		case "product":
			if p.Product == nil {
				return nil, bad("target product needs a product block")
			}
			if err := p.Product.Validate(); err != nil {
				return nil, bad("%v", err)
			}
			if !subset(p.Mappings, allMappings) || !contains(p.Mappings, p.Mapping) {
				return nil, bad("mappings must contain mapping")
			}
			if contains(p.EndpapersOptions, "sheet") {
				return nil, bad("product presets offer endpapers page, inner or skip only")
			}
		default:
			return nil, bad("target must be book or product")
		}
		p.Derived = derive(p)
	}
	if len(t.Presets) == 0 {
		return nil, fmt.Errorf("presets.yaml: no presets")
	}
	return &t, nil
}

func derive(p *Preset) *PresetDerived {
	if p.Product == nil {
		return nil
	}
	g := p.Product
	d := &PresetDerived{}
	in := [2]int{Px(g.Inner.Width, p.DPI), Px(g.Inner.Height, p.DPI)}
	d.InnerPx = &in
	smin, smax := g.Cover.SpineFor(g.Pages.Min), g.Cover.SpineFor(g.Pages.Max)
	d.SpineMinMM, d.SpineMaxMM = &smin, &smax
	cmm := [2]float64{g.Cover.Width(smin), g.Cover.Height}
	cpx := [2]int{Px(cmm[0], p.DPI), Px(cmm[1], p.DPI)}
	d.CoverMinMM, d.CoverMinPx = &cmm, &cpx
	if g.Cover.Reference != nil {
		r := [2]int{Px(g.Cover.Reference.Sheet[0], p.DPI), Px(g.Cover.Reference.Sheet[1], p.DPI)}
		d.ReferencePx = &r
	}
	return d
}

// Validate checks a product geometry (§4 `product`).
func (g *ProductGeometry) Validate() error {
	pos := func(name string, v float64) error {
		if !(v > 0) || math.IsInf(v, 0) {
			return fmt.Errorf("product %s must be greater than 0", name)
		}
		return nil
	}
	nonneg := func(name string, v float64) error {
		if !(v >= 0) || math.IsInf(v, 0) {
			return fmt.Errorf("product %s must be 0 or more", name)
		}
		return nil
	}
	if g.Pages.Min < 2 || g.Pages.Max < g.Pages.Min || g.Pages.Max > 2000 || g.Pages.Step < 1 {
		return fmt.Errorf("product pages: need 2 ≤ min ≤ max ≤ 2000 and step ≥ 1")
	}
	in, c := g.Inner, g.Cover
	if in.Width < 20 || in.Width > 2000 || in.Height < 20 || in.Height > 2000 {
		return fmt.Errorf("product inner width and height must be 20..2000 mm")
	}
	if in.SourceArea != "bleed" && in.SourceArea != "trim" {
		return fmt.Errorf("product inner source_area must be bleed or trim")
	}
	if c.Height < 20 || c.Height > 1000 {
		return fmt.Errorf("product cover height must be 20..1000 mm")
	}
	for _, e := range []error{
		nonneg("inner safety outer", in.Safety.Outer), nonneg("inner safety gutter", in.Safety.Gutter),
		pos("cover back", c.Back), pos("cover front", c.Front), nonneg("cover hinge", c.Hinge), nonneg("cover bleed", c.Bleed),
		pos("cover spine base", c.Spine.Base), nonneg("cover spine per_page", c.Spine.PerPage),
		pos("cover spine round", c.Spine.Round),
	} {
		if e != nil {
			return e
		}
	}
	if 2*in.Safety.Outer >= math.Min(in.Width, in.Height) || in.Safety.Gutter >= in.Width/2 {
		return fmt.Errorf("product safety bands must be less than half the canvas")
	}
	if c.Back > 2000 || c.Front > 2000 || c.Hinge > 200 || c.Spine.Base > 200 || c.Spine.PerPage > 10 {
		return fmt.Errorf("product cover sizes are out of range")
	}
	if 2*c.Bleed >= c.Height || c.Bleed >= c.Back || c.Bleed >= c.Front {
		return fmt.Errorf("product cover bleed must be less than half the height and less than the back and front panels")
	}
	// The spine is rounded to a step: a step near 0 would overflow (v/round),
	// so it must be at least 0.01 mm (export verification R-F4).
	if c.Spine.Round < MinSpineRound || c.Spine.Round > 100 {
		return fmt.Errorf("product cover spine round must be %g..100 mm", MinSpineRound)
	}
	if c.Logo != nil {
		r := c.Logo.Rect
		finite := true
		for _, v := range []float64{r[0], r[1], r[2], r[3], c.Logo.Margin} {
			if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 5000 {
				finite = false
			}
		}
		if !finite || !(r[2] > 0 && r[3] > 0) || c.Logo.Margin < 0 {
			return fmt.Errorf("product cover logo rect needs a positive width and height")
		}
	}
	return nil
}
