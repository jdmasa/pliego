package model

import (
	"encoding/json"

	"pliego/internal/yamlio"
)

// OMap is the ordered map used for unknown and x- keys.
type OMap = yamlio.OMap

// withExtra marshals v (an alias type without MarshalJSON) and appends extra.
func withExtra(v any, extra *OMap) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return extra.AppendTo(b)
}

// ---------------------------------------------------------------- book.yaml

// Book is the normalized book.yaml (format §4).
type Book struct {
	Pliego      string       `json:"pliego"`
	Requires    []string     `json:"requires"`
	Title       string       `json:"title"`
	Language    string       `json:"language"`
	Product     Product      `json:"product"`
	Page        Page         `json:"page"`
	Cover       *Cover       `json:"cover"`
	Endpapers   Endpapers    `json:"endpapers"`
	Spreads     []string     `json:"spreads"`
	PageNumbers *PageNumbers `json:"page_numbers"`
	Defaults    Defaults     `json:"defaults"`
	Export      Export       `json:"export"`
	Extra       *OMap        `json:"-"`

	// SpreadLines maps a listed spread id to its line in book.yaml.
	SpreadLines map[string]int `json:"-"`
	// SpreadsLine is the line of the `spreads:` key.
	SpreadsLine int `json:"-"`
}

func (b Book) MarshalJSON() ([]byte, error) { type a Book; return withExtra(a(b), b.Extra) }

// Product is informational, plus the page count constraint.
type Product struct {
	Name      *string   `json:"name"`
	PageCount PageCount `json:"page_count"`
	Extra     *OMap     `json:"-"`
}

func (p Product) MarshalJSON() ([]byte, error) { type a Product; return withExtra(a(p), p.Extra) }

// PageCount is the product's page count constraint (warnings only).
type PageCount struct {
	Min   *int  `json:"min"`
	Max   *int  `json:"max"`
	Step  int   `json:"step"`
	Extra *OMap `json:"-"`
}

func (p PageCount) MarshalJSON() ([]byte, error) { type a PageCount; return withExtra(a(p), p.Extra) }

// Page is the trimmed inner page size, fixed for the life of the project.
type Page struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	Bleed  float64 `json:"bleed"`
	Safe   float64 `json:"safe"`
	Extra  *OMap   `json:"-"`
}

func (p Page) MarshalJSON() ([]byte, error) { type a Page; return withExtra(a(p), p.Extra) }

// Cover describes a printed cover.
type Cover struct {
	Layout string  `json:"layout"` // wrap | one-piece
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	Bleed  float64 `json:"bleed"`
	Safe   float64 `json:"safe"`
	Spine  *Spine  `json:"spine"`
	Extra  *OMap   `json:"-"`
}

func (c Cover) MarshalJSON() ([]byte, error) { type a Cover; return withExtra(a(c), c.Extra) }

// Spine is a fixed width, a base + per-page rule, or a table by page count.
type Spine struct {
	Fixed   *float64
	Base    float64
	PerPage float64
	Table   map[int]float64
	IsRule  bool
	Extra   *OMap
}

func (s Spine) MarshalJSON() ([]byte, error) {
	switch {
	case s.Fixed != nil:
		return json.Marshal(*s.Fixed)
	case s.Table != nil:
		t := map[string]float64{}
		for k, v := range s.Table {
			t[itoa(k)] = v
		}
		return withExtra(struct {
			Table map[string]float64 `json:"table"`
		}{t}, s.Extra)
	default:
		return withExtra(struct {
			Base    float64 `json:"base"`
			PerPage float64 `json:"per_page"`
		}{s.Base, s.PerPage}, s.Extra)
	}
}

// Endpapers says which endpapers the book has.
type Endpapers struct {
	Front bool  `json:"front"`
	Back  bool  `json:"back"`
	Extra *OMap `json:"-"`
}

func (e Endpapers) MarshalJSON() ([]byte, error) { type a Endpapers; return withExtra(a(e), e.Extra) }

// PageNumbers configures printed page numbers (format §4.1).
type PageNumbers struct {
	Style    string  `json:"style"`
	Format   string  `json:"format"`
	Position string  `json:"position"`
	Offset   float64 `json:"offset"`
	First    int     `json:"first"`
	Font     string  `json:"font"`
	Size     float64 `json:"size"`
	Color    string  `json:"color"`
	Extra    *OMap   `json:"-"`
}

func (p PageNumbers) MarshalJSON() ([]byte, error) {
	type a PageNumbers
	return withExtra(a(p), p.Extra)
}

// Defaults apply to text and spreads that say nothing.
type Defaults struct {
	Font       string  `json:"font"`
	Size       float64 `json:"size"`
	Color      string  `json:"color"`
	Background string  `json:"background"`
	Extra      *OMap   `json:"-"`
}

func (d Defaults) MarshalJSON() ([]byte, error) { type a Defaults; return withExtra(a(d), d.Extra) }

// Export holds the export settings.
type Export struct {
	Format      string  `json:"format"`
	DPI         float64 `json:"dpi"`
	Bleed       bool    `json:"bleed"`
	SinglePages string  `json:"single_pages"`
	JPEGQuality int     `json:"jpeg_quality"`
	Extra       *OMap   `json:"-"`
}

func (e Export) MarshalJSON() ([]byte, error) { type a Export; return withExtra(a(e), e.Extra) }

// -------------------------------------------------------------- spread files

// Spread types.
const (
	TypeCover         = "cover"
	TypeEndpaperFront = "endpaper-front"
	TypePages         = "pages"
	TypeEndpaperBack  = "endpaper-back"
)

// Spread is a normalized spread file (format §5).
type Spread struct {
	Type        string            `json:"type"`
	Label       *string           `json:"label"`
	Background  Background        `json:"background"`
	PageNumbers PageNumbersToggle `json:"page_numbers"`
	Elements    []*Element        `json:"elements"`
	Extra       *OMap             `json:"-"`
}

func (s Spread) MarshalJSON() ([]byte, error) {
	type a Spread
	if s.Elements == nil {
		s.Elements = []*Element{}
	}
	return withExtra(a(s), s.Extra)
}

// PageNumbersToggle hides the page number on one page of a spread.
type PageNumbersToggle struct {
	Left  bool  `json:"left"`
	Right bool  `json:"right"`
	Extra *OMap `json:"-"`
}

func (p PageNumbersToggle) MarshalJSON() ([]byte, error) {
	type a PageNumbersToggle
	return withExtra(a(p), p.Extra)
}

// Background is a whole-spread Fill or one Fill per page/panel.
type Background struct {
	Mode  string // whole | split
	Fill  *Fill
	Parts []BackgroundPart
	Extra *OMap
}

// BackgroundPart is one page or panel of a split background.
type BackgroundPart struct {
	Name string
	Fill *Fill
}

func (b Background) MarshalJSON() ([]byte, error) {
	m := yamlio.NewOMap()
	m.Set("mode", b.Mode)
	if b.Mode == "whole" {
		m.Set("fill", b.Fill)
	} else {
		for _, p := range b.Parts {
			m.Set(p.Name, p.Fill)
		}
	}
	for _, k := range b.Extra.Keys() {
		v, _ := b.Extra.Get(k)
		m.Set(k, v)
	}
	return m.MarshalJSON()
}

// Fill is a colour, an image (pattern = image with fit tile) or a gradient.
type Fill struct {
	Kind   string // color | image | gradient
	Color  string
	Image  string
	Fit    string
	Tile   *float64
	Zoom   float64
	Focus  [2]float64
	Stops  []Stop
	Angle  float64
	Radial bool
	Extra  *OMap
}

func (f Fill) MarshalJSON() ([]byte, error) {
	m := yamlio.NewOMap()
	m.Set("kind", f.Kind)
	switch f.Kind {
	case "color":
		m.Set("color", f.Color)
	case "image":
		m.Set("image", f.Image)
		m.Set("fit", f.Fit)
		m.Set("tile", f.Tile)
		m.Set("zoom", f.Zoom)
		m.Set("focus", f.Focus)
	case "gradient":
		stops := f.Stops
		if stops == nil {
			stops = []Stop{}
		}
		m.Set("stops", stops)
		m.Set("angle", f.Angle)
		m.Set("radial", f.Radial)
	}
	for _, k := range f.Extra.Keys() {
		v, _ := f.Extra.Get(k)
		m.Set(k, v)
	}
	return m.MarshalJSON()
}

// Stop is one gradient stop, marshalled as [pos, color].
type Stop struct {
	Pos   float64
	Color string
}

func (s Stop) MarshalJSON() ([]byte, error) { return json.Marshal([]any{s.Pos, s.Color}) }

// Border is a ring drawn inside the box edge (also used for shape strokes).
type Border struct {
	Width float64 `json:"width"`
	Color string  `json:"color"`
	Extra *OMap   `json:"-"`
}

func (b Border) MarshalJSON() ([]byte, error) { type a Border; return withExtra(a(b), b.Extra) }

// Shadow is a drop shadow of the element's silhouette.
type Shadow struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Blur  float64 `json:"blur"`
	Color string  `json:"color"`
	Extra *OMap   `json:"-"`
}

func (s Shadow) MarshalJSON() ([]byte, error) { type a Shadow; return withExtra(a(s), s.Extra) }

// Caption is the text printed on a photo's frame (docs/masks.md, "Polaroid
// frames"): it belongs to the photo, so it moves, rotates and resizes with it.
// Box is [x, y, w, h] as fractions of the element box (unrotated); Size is in
// points; an empty Font means the book's default text font.
type Caption struct {
	Text  string     `json:"text"`
	Font  string     `json:"font"`
	Size  float64    `json:"size"`
	Color string     `json:"color"`
	Align string     `json:"align"`
	Box   [4]float64 `json:"box"`
	Extra *OMap      `json:"-"`
}

func (c Caption) MarshalJSON() ([]byte, error) { type a Caption; return withExtra(a(c), c.Extra) }

// Baked is an import fallback raster.
type Baked struct {
	File  string     `json:"file"`
	BBox  [4]float64 `json:"bbox"`
	Extra *OMap      `json:"-"`
}

func (b Baked) MarshalJSON() ([]byte, error) { type a Baked; return withExtra(a(b), b.Extra) }

// Adjust holds the colour adjustment sliders, each -100..100, plus the
// additive red/green/blue offsets.
type Adjust struct {
	Brightness   float64 `json:"brightness"`
	Contrast     float64 `json:"contrast"`
	Saturation   float64 `json:"saturation"`
	CyanRed      float64 `json:"cyan_red"`
	MagentaGreen float64 `json:"magenta_green"`
	YellowBlue   float64 `json:"yellow_blue"`
	// Red, Green, Blue are additive per-channel offsets in 8-bit levels
	// (-255..255), applied first: c = clamp(c + v/255) (format §9.5 step 0;
	// FotoLibro FrameBox Red/Green/Blue, confirmed by test T11a).
	Red   float64 `json:"red"`
	Green float64 `json:"green"`
	Blue  float64 `json:"blue"`
	Extra *OMap   `json:"-"`
}

func (a Adjust) MarshalJSON() ([]byte, error) { type t Adjust; return withExtra(t(a), a.Extra) }

// Style is a fully resolved character style.
type Style struct {
	Font          string  `json:"font"`
	Size          float64 `json:"size"`
	Color         string  `json:"color"`
	Bold          bool    `json:"bold"`
	Italic        bool    `json:"italic"`
	Underline     bool    `json:"underline"`
	Strike        bool    `json:"strike"`
	Highlight     *string `json:"highlight"`
	LetterSpacing float64 `json:"letter_spacing"`
}

// Indent is a paragraph indent in mm.
type Indent struct {
	Left  float64 `json:"left"`
	Right float64 `json:"right"`
	First float64 `json:"first"`
	Extra *OMap   `json:"-"`
}

func (i Indent) MarshalJSON() ([]byte, error) { type a Indent; return withExtra(a(i), i.Extra) }

// Paragraph is one normalized paragraph of a text element.
type Paragraph struct {
	Align       string  `json:"align"`
	List        *string `json:"list"`
	SpaceBefore float64 `json:"space_before"`
	SpaceAfter  float64 `json:"space_after"`
	Indent      Indent  `json:"indent"`
	Style       Style   `json:"style"`
	Runs        []Run   `json:"runs"`
	Extra       *OMap   `json:"-"`
}

func (p Paragraph) MarshalJSON() ([]byte, error) {
	type a Paragraph
	if p.Runs == nil {
		p.Runs = []Run{}
	}
	return withExtra(a(p), p.Extra)
}

// Run is a piece of text with its fully resolved style.
type Run struct {
	Text string `json:"text"`
	Style
	Extra *OMap `json:"-"`
}

func (r Run) MarshalJSON() ([]byte, error) { type a Run; return withExtra(a(r), r.Extra) }

// Element is one element of a spread. Type selects the active fields.
type Element struct {
	Type     string
	ID       string
	Name     *string
	X, Y     float64
	W, H     float64
	On       *string
	Rotation float64
	Opacity  float64
	Border   *Border
	Shadow   *Shadow
	Locked   bool
	Hidden   bool
	Render   string
	Baked    *Baked

	// photo and image
	Src        *string
	Fit        string
	Zoom       float64
	Focus      [2]float64
	Turn       int
	Flip       *string
	Adjust     Adjust
	Effect     string
	Redeye     [][3]float64
	Mask       *string
	MaskInvert bool
	Overlay    *string
	Caption    *Caption // photo: text on its frame
	FillColor  *string  // photo and text: colour behind the content

	// text
	Text       []Paragraph
	VAlign     string
	LineHeight any // "normal" or a number
	Padding    [4]float64
	Overflow   string

	// shape
	Shape  string
	Fill   *Fill
	Stroke *Border
	Radius float64

	// Raw holds an extension (x-) or unknown element exactly as written.
	Raw *OMap
	// Extra holds unknown and x- keys of a known element type.
	Extra *OMap

	Origin [2]float64
	Line   int
}

// MarshalJSON writes the keys of the element's type in canonical order.
func (e Element) MarshalJSON() ([]byte, error) {
	m := yamlio.NewOMap()
	if e.Raw != nil {
		for _, k := range e.Raw.Keys() {
			v, _ := e.Raw.Get(k)
			m.Set(k, v)
			if k == "type" && e.ID != "" {
				m.Set("id", e.ID) // the normalized id (assigned when missing or invalid)
			}
		}
		if e.ID != "" {
			m.Set("id", e.ID)
		}
		m.Set("_origin", e.Origin)
		m.Set("_line", e.Line)
		return m.MarshalJSON()
	}
	m.Set("type", e.Type)
	m.Set("id", e.ID)
	m.Set("name", e.Name)
	m.Set("x", e.X)
	m.Set("y", e.Y)
	m.Set("w", e.W)
	m.Set("h", e.H)
	m.Set("on", e.On)
	m.Set("rotation", e.Rotation)
	m.Set("opacity", e.Opacity)
	switch e.Type {
	case "photo", "image":
		m.Set("src", e.Src)
		m.Set("fit", e.Fit)
		m.Set("zoom", e.Zoom)
		m.Set("focus", e.Focus)
		m.Set("turn", e.Turn)
		m.Set("flip", e.Flip)
		m.Set("adjust", e.Adjust)
		m.Set("effect", e.Effect)
		if e.Type == "photo" {
			r := e.Redeye
			if r == nil {
				r = [][3]float64{}
			}
			m.Set("redeye", r)
		}
		m.Set("mask", e.Mask)
		m.Set("mask_invert", e.MaskInvert)
		if e.Type == "photo" {
			m.Set("overlay", e.Overlay)
			m.Set("caption", e.Caption)
			m.Set("fill", e.FillColor)
		}
	case "text":
		t := e.Text
		if t == nil {
			t = []Paragraph{}
		}
		m.Set("text", t)
		m.Set("valign", e.VAlign)
		m.Set("line_height", e.LineHeight)
		m.Set("padding", e.Padding)
		m.Set("fill", e.FillColor)
		m.Set("overflow", e.Overflow)
	case "shape":
		m.Set("shape", e.Shape)
		m.Set("fill", e.Fill)
		m.Set("stroke", e.Stroke)
		m.Set("radius", e.Radius)
	}
	m.Set("border", e.Border)
	m.Set("shadow", e.Shadow)
	m.Set("locked", e.Locked)
	m.Set("hidden", e.Hidden)
	m.Set("render", e.Render)
	m.Set("baked", e.Baked)
	for _, k := range e.Extra.Keys() {
		v, _ := e.Extra.Get(k)
		m.Set(k, v)
	}
	m.Set("_origin", e.Origin)
	m.Set("_line", e.Line)
	return m.MarshalJSON()
}

// Paths returns the project-relative files an element references, with the key
// that references them.
func (e *Element) Paths() []PathRef {
	var out []PathRef
	add := func(key string, p *string) {
		if p != nil && *p != "" {
			out = append(out, PathRef{Key: key, Path: *p})
		}
	}
	add("src", e.Src)
	add("mask", e.Mask)
	add("overlay", e.Overlay)
	if e.Baked != nil {
		add("baked.file", &e.Baked.File)
	}
	if e.Fill != nil && e.Fill.Kind == "image" {
		add("fill.image", &e.Fill.Image)
	}
	return out
}

// PathRef is a file reference of an element or a background.
type PathRef struct {
	Key  string
	Path string
}
