package model

import (
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Format version implemented by this package.
const FormatVersion = "1.0"

var (
	bookKeys       = []string{"pliego", "requires", "title", "language", "product", "page", "cover", "endpapers", "spreads", "page_numbers", "defaults", "export"}
	productKeys    = []string{"name", "page_count"}
	pageCountKeys  = []string{"min", "max", "step"}
	pageKeys       = []string{"width", "height", "bleed", "safe"}
	coverKeys      = []string{"layout", "width", "height", "bleed", "safe", "spine"}
	endpaperKeys   = []string{"front", "back"}
	pageNumberKeys = []string{"style", "format", "position", "offset", "first", "font", "size", "color"}
	defaultsKeys   = []string{"font", "size", "color", "background"}
	exportKeys     = []string{"format", "dpi", "bleed", "single_pages", "jpeg_quality"}
	pnPositions    = []string{"bottom-outside", "bottom-center", "bottom-inside", "top-outside", "top-center", "top-inside"}
)

// DefaultBook returns a book with every default filled in.
func DefaultBook() *Book {
	return &Book{
		Pliego:    FormatVersion,
		Requires:  []string{},
		Language:  "en",
		Product:   Product{PageCount: PageCount{Step: 2}},
		Page:      Page{Bleed: 3, Safe: 10},
		Endpapers: Endpapers{Front: true, Back: true},
		Spreads:   []string{},
		Defaults: Defaults{
			Font: "Arial", Size: 12,
			Color: MustColor("#000000"), Background: MustColor("#ffffff"),
		},
		Export:      Export{Format: "tiff", DPI: 300, Bleed: true, SinglePages: "spread", JPEGQuality: 100},
		SpreadLines: map[string]int{},
	}
}

// NormalizeBook normalizes a parsed book.yaml (format §4). title defaults to
// the folder name.
func NormalizeBook(root *yaml.Node, folderName string) (*Book, []Problem) {
	d := &dec{file: "book.yaml"}
	b := DefaultBook()
	b.Title = folderName
	var seen = map[string]*yaml.Node{}
	var pnNode, pnKey *yaml.Node

	for _, p := range d.pairs(root) {
		seen[p.k.Value] = p.v
		switch p.k.Value {
		case "pliego":
			s, ok := d.str(p.k, p.v)
			if !ok {
				break
			}
			b.Pliego = s
			if p.v.ShortTag() != "!!str" {
				d.add(LevelWarning, CodeInvalidValue, p.v, "pliego: write the version as a quoted string, e.g. \"1.0\"")
			}
			major, _, _ := strings.Cut(s, ".")
			if major != "1" {
				d.errorf(p.v, "pliego: format version %q is not supported (this reader understands 1.x)", s)
			}
		case "requires":
			if isNull(p.v) {
				break
			}
			if p.v.Kind != yaml.SequenceNode {
				d.errorf(p.v, "requires: expected a list of feature names")
				break
			}
			for _, c := range p.v.Content {
				if s, ok := d.str(p.k, c); ok {
					b.Requires = append(b.Requires, s)
					d.add(LevelWarning, CodeUnsupportedFeature, c, "requires: feature %q is not supported by this version; the project is read-only", s)
				}
			}
		case "title":
			if s, ok := d.str(p.k, p.v); ok {
				b.Title = s
			}
		case "language":
			if s, ok := d.str(p.k, p.v); ok {
				b.Language = s
			}
		case "product":
			d.product(p.v, &b.Product)
		case "page":
			d.page(p.v, &b.Page)
		case "cover":
			b.Cover = d.cover(p.k, p.v)
		case "endpapers":
			d.endpapers(p.k, p.v, &b.Endpapers)
		case "spreads":
			b.SpreadsLine = p.k.Line
			if p.v.Kind != yaml.SequenceNode {
				d.errorf(p.v, "spreads: expected a list of spread ids")
				break
			}
			for _, c := range p.v.Content {
				s, ok := d.str(p.k, c)
				if !ok {
					continue
				}
				if !ValidID(s) {
					d.errorf(c, "spreads: %q is not a valid spread id (letters, digits, _ and -, at most 40)", s)
					continue
				}
				if _, dup := b.SpreadLines[s]; dup {
					d.add(LevelError, CodeOrder, c, "spreads: %q is listed twice", s)
					continue
				}
				b.SpreadLines[s] = c.Line
				b.Spreads = append(b.Spreads, s)
			}
		case "page_numbers":
			pnKey, pnNode = p.k, p.v
		case "defaults":
			d.defaults(p.v, &b.Defaults)
		case "export":
			d.export(p.v, &b.Export)
		default:
			d.unknown(p, bookKeys, &b.Extra)
		}
	}
	// page_numbers depends on defaults, so it is read last.
	if pnNode != nil {
		b.PageNumbers = d.pageNumbers(pnKey, pnNode, b.Defaults)
	}
	if seen["pliego"] == nil {
		d.errorf(root, "pliego: the format version is required (add `pliego: \"1.0\"`)")
	}
	if seen["page"] == nil {
		d.errorf(root, "page: the page size is required (page: {width: …, height: …})")
	}
	if seen["spreads"] == nil {
		d.errorf(root, "spreads: the list of spreads is required")
	}
	return b, d.probs
}

func (d *dec) product(n *yaml.Node, p *Product) {
	if isNull(n) {
		return
	}
	if n.Kind != yaml.MappingNode {
		d.errorf(n, "product: expected a mapping")
		return
	}
	for _, q := range d.pairs(n) {
		switch q.k.Value {
		case "name":
			p.Name = d.optStr(q.k, q.v)
		case "page_count":
			if q.v.Kind != yaml.MappingNode {
				d.errorf(q.v, "page_count: expected {min, max, step}")
				continue
			}
			for _, r := range d.pairs(q.v) {
				switch r.k.Value {
				case "min", "max":
					if i, ok := d.intv(r.k, r.v); ok {
						if r.k.Value == "min" {
							p.PageCount.Min = &i
						} else {
							p.PageCount.Max = &i
						}
					}
				case "step":
					if i, ok := d.intv(r.k, r.v); ok {
						if i <= 0 || i%2 != 0 {
							d.errorf(r.v, "step: must be a positive even number")
						} else {
							p.PageCount.Step = i
						}
					}
				default:
					d.unknown(r, pageCountKeys, &p.PageCount.Extra)
				}
			}
		default:
			d.unknown(q, productKeys, &p.Extra)
		}
	}
}

func (d *dec) positive(k, v *yaml.Node, dst *float64, allowZero bool) {
	f, ok := d.num(k, v)
	if !ok {
		return
	}
	if f < 0 || (!allowZero && f == 0) {
		if allowZero {
			d.errorf(v, "%s: must be greater than or equal to 0", k.Value)
		} else {
			d.errorf(v, "%s: must be greater than 0", k.Value)
		}
		return
	}
	*dst = f
}

func (d *dec) page(n *yaml.Node, p *Page) {
	if n.Kind != yaml.MappingNode {
		d.errorf(n, "page: expected {width, height, bleed, safe}")
		return
	}
	var hasW, hasH bool
	for _, q := range d.pairs(n) {
		switch q.k.Value {
		case "width":
			hasW = true
			d.positive(q.k, q.v, &p.Width, false)
		case "height":
			hasH = true
			d.positive(q.k, q.v, &p.Height, false)
		case "bleed":
			d.positive(q.k, q.v, &p.Bleed, true)
		case "safe":
			d.positive(q.k, q.v, &p.Safe, true)
		default:
			d.unknown(q, pageKeys, &p.Extra)
		}
	}
	if !hasW || !hasH {
		d.errorf(n, "page: width and height are required")
	}
}

func (d *dec) cover(k, n *yaml.Node) *Cover {
	if isNull(n) || (n.Kind == yaml.ScalarNode && n.Value == "none") {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		d.errorf(n, "cover: expected a mapping or `none`")
		return nil
	}
	c := &Cover{Layout: "wrap", Bleed: 6, Safe: 10}
	var hasW, hasH bool
	for _, q := range d.pairs(n) {
		switch q.k.Value {
		case "layout":
			c.Layout = d.enum(q.k, q.v, "wrap", "wrap", "one-piece")
		case "width":
			hasW = true
			d.positive(q.k, q.v, &c.Width, false)
		case "height":
			hasH = true
			d.positive(q.k, q.v, &c.Height, false)
		case "bleed":
			d.positive(q.k, q.v, &c.Bleed, true)
		case "safe":
			d.positive(q.k, q.v, &c.Safe, true)
		case "spine":
			c.Spine = d.spine(q.k, q.v)
		default:
			d.unknown(q, coverKeys, &c.Extra)
		}
	}
	if !hasW || !hasH {
		d.errorf(n, "cover: width and height are required")
	}
	if c.Layout == "wrap" && c.Spine == nil {
		d.errorf(n, "cover: a wrap cover needs `spine` (a width, {base, per_page} or {table})")
	}
	if c.Layout == "one-piece" {
		c.Spine = nil
	}
	return c
}

func (d *dec) spine(k, n *yaml.Node) *Spine {
	if n.Kind == yaml.ScalarNode {
		f, ok := d.num(k, n)
		if !ok {
			return nil
		}
		if f < 0 {
			d.errorf(n, "spine: must not be negative")
			return nil
		}
		return &Spine{Fixed: &f}
	}
	if n.Kind != yaml.MappingNode {
		d.errorf(n, "spine: expected a number, {base, per_page} or {table}")
		return nil
	}
	s := &Spine{IsRule: true}
	for _, q := range d.pairs(n) {
		switch q.k.Value {
		case "base":
			d.positive(q.k, q.v, &s.Base, true)
		case "per_page":
			d.positive(q.k, q.v, &s.PerPage, true)
		case "table":
			if q.v.Kind != yaml.MappingNode {
				d.errorf(q.v, "table: expected {page count: width, …}")
				continue
			}
			s.Table = map[int]float64{}
			for _, r := range d.pairs(q.v) {
				pc, err := strconv.Atoi(r.k.Value)
				if err != nil || pc <= 0 {
					d.errorf(r.k, "table: %q is not a page count", r.k.Value)
					continue
				}
				if f, ok := d.num(r.k, r.v); ok {
					s.Table[pc] = f
				}
			}
		default:
			d.unknown(q, []string{"base", "per_page", "table"}, &s.Extra)
		}
	}
	return s
}

func (d *dec) endpapers(k, n *yaml.Node, e *Endpapers) {
	if n.Kind == yaml.ScalarNode {
		if b, ok := d.boolv(k, n); ok {
			e.Front, e.Back = b, b
		}
		return
	}
	if n.Kind != yaml.MappingNode {
		d.errorf(n, "endpapers: expected true, false or {front, back}")
		return
	}
	for _, q := range d.pairs(n) {
		switch q.k.Value {
		case "front":
			if b, ok := d.boolv(q.k, q.v); ok {
				e.Front = b
			}
		case "back":
			if b, ok := d.boolv(q.k, q.v); ok {
				e.Back = b
			}
		default:
			d.unknown(q, endpaperKeys, &e.Extra)
		}
	}
}

func (d *dec) pageNumbers(k, n *yaml.Node, def Defaults) *PageNumbers {
	if isNull(n) || (n.Kind == yaml.ScalarNode && n.Value == "none") {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		d.errorf(n, "page_numbers: expected a mapping or `none`")
		return nil
	}
	p := &PageNumbers{Style: "arabic", Format: "%1", Position: "bottom-outside", Offset: 6, First: 1,
		Font: def.Font, Size: 9, Color: def.Color}
	for _, q := range d.pairs(n) {
		switch q.k.Value {
		case "style":
			p.Style = d.enum(q.k, q.v, "arabic", "none", "arabic", "roman", "ROMAN")
		case "format":
			if s, ok := d.str(q.k, q.v); ok {
				p.Format = s
			}
		case "position":
			p.Position = d.enum(q.k, q.v, "bottom-outside", pnPositions...)
		case "offset":
			if f, ok := d.num(q.k, q.v); ok {
				p.Offset = f
			}
		case "first":
			if i, ok := d.intv(q.k, q.v); ok {
				p.First = i
			}
		case "font":
			if s, ok := d.str(q.k, q.v); ok {
				p.Font = s
			}
		case "size":
			d.positive(q.k, q.v, &p.Size, false)
		case "color":
			if c, ok := d.color(q.k, q.v); ok {
				p.Color = c
			}
		default:
			d.unknown(q, pageNumberKeys, &p.Extra)
		}
	}
	if p.Style == "none" {
		return nil
	}
	return p
}

func (d *dec) defaults(n *yaml.Node, def *Defaults) {
	if n.Kind != yaml.MappingNode {
		d.errorf(n, "defaults: expected a mapping")
		return
	}
	for _, q := range d.pairs(n) {
		switch q.k.Value {
		case "font":
			if s, ok := d.str(q.k, q.v); ok {
				def.Font = s
			}
		case "size":
			d.positive(q.k, q.v, &def.Size, false)
		case "color":
			if c, ok := d.color(q.k, q.v); ok {
				def.Color = c
			}
		case "background":
			if c, ok := d.color(q.k, q.v); ok {
				def.Background = c
			}
		default:
			d.unknown(q, defaultsKeys, &def.Extra)
		}
	}
}

func (d *dec) export(n *yaml.Node, e *Export) {
	if n.Kind != yaml.MappingNode {
		d.errorf(n, "export: expected a mapping")
		return
	}
	for _, q := range d.pairs(n) {
		switch q.k.Value {
		case "format":
			s, _ := d.str(q.k, q.v)
			switch strings.ToLower(s) {
			case "tiff", "tif":
				e.Format = "tiff"
			case "png":
				e.Format = "png"
			case "jpeg", "jpg":
				e.Format = "jpeg"
			default:
				d.errorf(q.v, "format: %q is not one of tiff, png, jpeg", s)
			}
		case "dpi":
			d.positive(q.k, q.v, &e.DPI, false)
		case "bleed":
			if b, ok := d.boolv(q.k, q.v); ok {
				e.Bleed = b
			}
		case "single_pages":
			e.SinglePages = d.enum(q.k, q.v, "spread", "spread", "page")
		case "jpeg_quality":
			if i, ok := d.intv(q.k, q.v); ok {
				if i < 1 || i > 100 {
					d.errorf(q.v, "jpeg_quality: must be between 1 and 100")
				} else {
					e.JPEGQuality = i
				}
			}
		default:
			d.unknown(q, exportKeys, &e.Extra)
		}
	}
}
