package model

import (
	"fmt"
	"math"
	"strings"

	"gopkg.in/yaml.v3"

	"pliego/internal/yamlio"
)

var (
	spreadKeys  = []string{"type", "id", "label", "background", "page_numbers", "elements", "designed_for"}
	commonKeys  = []string{"type", "id", "name", "x", "y", "w", "h", "on", "rotation", "opacity", "border", "shadow", "locked", "hidden", "render", "baked"}
	photoKeys   = []string{"src", "fit", "zoom", "focus", "turn", "flip", "adjust", "effect", "redeye", "mask", "mask_invert", "overlay", "caption", "fill"}
	imageKeys   = []string{"src", "fit", "zoom", "focus", "turn", "flip", "adjust", "effect", "mask", "mask_invert"}
	styleKeys   = []string{"font", "size", "color", "bold", "italic", "underline", "strike", "highlight", "letter_spacing"}
	textBoxKeys = append([]string{"text", "align", "space_before", "space_after", "line_height", "valign", "padding", "fill", "overflow"}, styleKeys...)
	paraKeys    = append([]string{"align", "list", "space_before", "space_after", "indent", "runs", "text"}, styleKeys...)
	runKeys     = append([]string{"text"}, styleKeys...)
	shapeKeys   = []string{"shape", "fill", "stroke", "radius"}
	adjustKeys  = []string{"brightness", "contrast", "saturation", "cyan_red", "magenta_green", "yellow_blue", "red", "green", "blue"}
	fillKeys    = []string{"color", "image", "pattern", "gradient", "fit", "tile", "zoom", "focus", "angle", "radial"}
	borderKeys  = []string{"width", "color"}
	shadowKeys  = []string{"x", "y", "blur", "color"}
	captionKeys = []string{"text", "font", "size", "color", "align", "box"}
	bakedKeys   = []string{"file", "bbox"}
	indentKeys  = []string{"left", "right", "first"}
	splitPages  = []string{"left", "right"}
	splitCover  = []string{"back", "spine", "front"}
	spreadTypes = []string{TypeCover, TypeEndpaperFront, TypePages, TypeEndpaperBack}
)

// SpreadContext is what normalizing a spread needs to know about the book.
type SpreadContext struct {
	ID          string
	File        string // "spreads/<id>.yaml"
	ImpliedType string // type implied by id or position, used when `type` is missing
	Book        *Book
	// Origins holds the panel origins of a wrap cover (back, spine, front).
	Origins map[string][2]float64
}

// ImpliedType returns the spread type suggested by an id.
func ImpliedType(id string) string {
	switch id {
	case TypeCover, TypeEndpaperFront, TypeEndpaperBack:
		return id
	}
	return TypePages
}

// NormalizeSpread normalizes a parsed spread file (format §5).
func NormalizeSpread(root *yaml.Node, ctx SpreadContext) (*Spread, []Problem) {
	d := &dec{file: ctx.File, spread: ctx.ID}
	s := &Spread{Type: ctx.ImpliedType, PageNumbers: PageNumbersToggle{Left: true, Right: true}}
	if s.Type == "" {
		s.Type = ImpliedType(ctx.ID)
	}
	ps := d.pairs(root)

	// The type decides how the background and `on` are read, so read it first.
	hasType := false
	for _, p := range ps {
		if p.k.Value != "type" {
			continue
		}
		hasType = true
		t, ok := d.str(p.k, p.v)
		if !ok {
			break
		}
		valid := false
		for _, st := range spreadTypes {
			if t == st {
				valid = true
			}
		}
		switch {
		case valid:
			s.Type = t
		case t == "page":
			d.errorf(p.v, "type: `page` is only for single-page layouts in the library, not for project spreads")
		default:
			d.errorf(p.v, "type: %q is not a spread type (cover, endpaper-front, pages, endpaper-back)", t)
		}
	}
	if !hasType {
		d.errorf(root, "type: every spread needs a type (cover, endpaper-front, pages, endpaper-back); assuming %s", s.Type)
	}

	var bgNode, bgKey *yaml.Node
	for _, p := range ps {
		switch p.k.Value {
		case "type":
		case "id":
			if id, ok := d.str(p.k, p.v); ok && id != ctx.ID {
				d.errorf(p.v, "id: %q must equal the file name %q", id, ctx.ID)
			}
		case "label":
			s.Label = d.optStr(p.k, p.v)
		case "background":
			bgKey, bgNode = p.k, p.v
		case "page_numbers":
			d.pageToggle(p.k, p.v, &s.PageNumbers)
		case "elements":
			if isNull(p.v) {
				break
			}
			if p.v.Kind != yaml.SequenceNode {
				d.errorf(p.v, "elements: expected a list")
				break
			}
			for _, en := range p.v.Content {
				if e := d.element(en, s.Type, ctx); e != nil {
					s.Elements = append(s.Elements, e)
				}
			}
		case "designed_for":
			if s.Extra == nil {
				s.Extra = yamlio.NewOMap()
			}
			s.Extra.Set(p.k.Value, yamlio.ToAny(p.v))
		default:
			d.unknown(p, spreadKeys, &s.Extra)
		}
	}
	s.Background = d.background(bgKey, bgNode, s.Type, ctx.Book)
	assignIDs(d, s.Elements)
	return s, d.probs
}

func (d *dec) pageToggle(k, n *yaml.Node, t *PageNumbersToggle) {
	if n.Kind == yaml.ScalarNode {
		if b, ok := d.boolv(k, n); ok {
			t.Left, t.Right = b, b
		}
		return
	}
	if n.Kind != yaml.MappingNode {
		d.errorf(n, "page_numbers: expected {left: false} or {right: false}")
		return
	}
	for _, q := range d.pairs(n) {
		switch q.k.Value {
		case "left":
			if b, ok := d.boolv(q.k, q.v); ok {
				t.Left = b
			}
		case "right":
			if b, ok := d.boolv(q.k, q.v); ok {
				t.Right = b
			}
		default:
			d.unknown(q, []string{"left", "right"}, &t.Extra)
		}
	}
}

// assignIDs gives missing, invalid or duplicate element ids a fresh "eN".
func assignIDs(d *dec, els []*Element) {
	used := map[string]bool{}
	for _, e := range els {
		if e.ID != "" {
			if used[e.ID] {
				d.elem = e.ID
				d.add(LevelError, CodeInvalidValue, &yaml.Node{Line: e.Line}, "id: %q is used by more than one element in this spread", e.ID)
				d.elem = ""
				e.ID = ""
				continue
			}
			used[e.ID] = true
		}
	}
	n := 1
	for _, e := range els {
		// Extension (x-) and unknown items get one too: the editor needs a
		// stable identity for every item (format §5: "the app adds one when
		// it is missing"); it is written to the file on the next changed save.
		if e.ID != "" {
			continue
		}
		for used[fmt.Sprintf("e%d", n)] {
			n++
		}
		e.ID = fmt.Sprintf("e%d", n)
		used[e.ID] = true
	}
}

func defaultFill(color string) *Fill { return &Fill{Kind: "color", Color: color} }

func (d *dec) background(k, n *yaml.Node, spreadType string, book *Book) Background {
	def := book.Defaults.Background
	whole := Background{Mode: "whole", Fill: defaultFill(def)}
	if n == nil || isNull(n) {
		if k != nil {
			d.unquotedColor(k, n)
		}
		return whole
	}
	if n.Kind == yaml.MappingNode {
		isSplit := false
		for _, p := range d.pairs(n) {
			for _, part := range append(append([]string{}, splitPages...), splitCover...) {
				if p.k.Value == part {
					isSplit = true
				}
			}
		}
		if isSplit {
			var parts []string
			switch {
			case spreadType == TypePages:
				parts = splitPages
			case spreadType == TypeCover && (book.Cover == nil || book.Cover.Layout == "wrap"):
				parts = splitCover
			default:
				d.errorf(n, "background: a split background is only allowed on pages spreads (left/right) and wrap covers (back/spine/front)")
				return whole
			}
			bg := Background{Mode: "split"}
			got := map[string]*Fill{}
			for _, p := range d.pairs(n) {
				known := false
				for _, part := range parts {
					if p.k.Value == part {
						known = true
						got[part] = d.fill(p.k, p.v, def)
					}
				}
				if !known {
					d.unknown(p, parts, &bg.Extra)
				}
			}
			for _, part := range parts {
				f := got[part]
				if f == nil {
					f = defaultFill(def)
				}
				bg.Parts = append(bg.Parts, BackgroundPart{Name: part, Fill: f})
			}
			return bg
		}
	}
	return Background{Mode: "whole", Fill: d.fill(k, n, def)}
}

// fill reads a Fill (format §5.6). def is used when the value is invalid.
func (d *dec) fill(k, n *yaml.Node, def string) *Fill {
	if isNull(n) {
		d.unquotedColor(k, n)
		return defaultFill(def)
	}
	if n.Kind == yaml.ScalarNode {
		if c, ok := d.color(k, n); ok {
			return defaultFill(c)
		}
		return defaultFill(def)
	}
	if n.Kind != yaml.MappingNode {
		d.errorf(n, "%s: expected a colour, {image}, {pattern} or {gradient}", k.Value)
		return defaultFill(def)
	}
	f := &Fill{Kind: "color", Color: def, Zoom: 1, Focus: [2]float64{0.5, 0.5}, Angle: 180}
	kind := ""
	var fit string
	for _, p := range d.pairs(n) {
		switch p.k.Value {
		case "color":
			kind = "color"
			if c, ok := d.color(p.k, p.v); ok {
				f.Color = c
			}
		case "image", "pattern":
			kind = "image"
			if s, ok := d.path(p.k, p.v); ok {
				f.Image = s
			}
			if p.k.Value == "pattern" && fit == "" {
				fit = "tile"
			}
		case "gradient":
			kind = "gradient"
			f.Stops = d.stops(p.k, p.v)
		case "fit":
			fit = d.enum(p.k, p.v, "fill", "fill", "contain", "stretch", "tile")
		case "tile":
			var t float64
			d.positive(p.k, p.v, &t, false)
			if t > 0 {
				f.Tile = &t
			}
		case "zoom":
			if z, ok := d.num(p.k, p.v); ok {
				f.Zoom = clampZoom(d, p.v, z)
			}
		case "focus":
			if l, ok := d.numList(p.k, p.v, 2); ok {
				f.Focus = [2]float64{l[0], l[1]}
			}
		case "angle":
			if a, ok := d.num(p.k, p.v); ok {
				f.Angle = a
			}
		case "radial":
			if b, ok := d.boolv(p.k, p.v); ok {
				f.Radial = b
			}
		default:
			d.unknown(p, fillKeys, &f.Extra)
		}
	}
	switch kind {
	case "":
		d.errorf(n, "%s: a fill needs color, image, pattern or gradient", k.Value)
		return defaultFill(def)
	case "image":
		f.Kind = "image"
		if fit == "" {
			fit = "fill"
		}
		f.Fit = fit
		if f.Image == "" {
			return defaultFill(def)
		}
	case "gradient":
		f.Kind = "gradient"
	}
	return f
}

func (d *dec) stops(k, n *yaml.Node) []Stop {
	if n.Kind != yaml.SequenceNode || len(n.Content) == 0 {
		d.errorf(n, "gradient: expected a list of colours or [position, colour] pairs")
		return nil
	}
	var out []Stop
	count := len(n.Content)
	for i, c := range n.Content {
		pos := 0.0
		if count > 1 {
			pos = float64(i) / float64(count-1)
		}
		if c.Kind == yaml.SequenceNode {
			if len(c.Content) != 2 {
				d.errorf(c, "gradient: a stop is a colour or [position, colour]")
				continue
			}
			p, ok := d.num(k, c.Content[0])
			if !ok {
				continue
			}
			if p < 0 || p > 1 {
				d.errorf(c, "gradient: stop positions run from 0 to 1")
				p = math.Max(0, math.Min(1, p))
			}
			col, ok := d.color(k, c.Content[1])
			if !ok {
				continue
			}
			out = append(out, Stop{Pos: p, Color: col})
			continue
		}
		if col, ok := d.color(k, c); ok {
			out = append(out, Stop{Pos: round6(pos), Color: col})
		}
	}
	return out
}

func clampZoom(d *dec, n *yaml.Node, z float64) float64 {
	if z < 0.05 {
		d.errorf(n, "zoom: must be at least 0.05")
		return 0.05
	}
	return z
}

func (d *dec) border(k, n *yaml.Node) *Border {
	if isNull(n) {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		d.errorf(n, "%s: expected {width, color}", k.Value)
		return nil
	}
	b := &Border{Width: 0, Color: MustColor("#000000")}
	for _, p := range d.pairs(n) {
		switch p.k.Value {
		case "width":
			d.positive(p.k, p.v, &b.Width, true)
		case "color":
			if c, ok := d.color(p.k, p.v); ok {
				b.Color = c
			}
		default:
			d.unknown(p, borderKeys, &b.Extra)
		}
	}
	return b
}

func (d *dec) shadow(k, n *yaml.Node) *Shadow {
	if isNull(n) {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		d.errorf(n, "shadow: expected {x, y, blur, color}")
		return nil
	}
	s := &Shadow{Color: MustColor("#00000080")}
	for _, p := range d.pairs(n) {
		switch p.k.Value {
		case "x", "y":
			if f, ok := d.num(p.k, p.v); ok {
				if p.k.Value == "x" {
					s.X = f
				} else {
					s.Y = f
				}
			}
		case "blur":
			d.positive(p.k, p.v, &s.Blur, true)
		case "color":
			if c, ok := d.color(p.k, p.v); ok {
				s.Color = c
			}
		default:
			d.unknown(p, shadowKeys, &s.Extra)
		}
	}
	return s
}

// DefaultCaptionBox is the bottom strip of a polaroid frame.
var DefaultCaptionBox = [4]float64{0.05, 0.8, 0.9, 0.18}

func (d *dec) caption(k, n *yaml.Node) *Caption {
	if isNull(n) {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		d.errorf(n, "caption: expected {text, font, size, color, align, box}")
		return nil
	}
	c := &Caption{Size: 10, Color: MustColor("#333333"), Align: "center", Box: DefaultCaptionBox}
	for _, p := range d.pairs(n) {
		switch p.k.Value {
		case "text":
			c.Text, _ = d.str(p.k, p.v)
		case "font":
			c.Font, _ = d.str(p.k, p.v)
		case "size":
			d.positive(p.k, p.v, &c.Size, false)
		case "color":
			if col, ok := d.color(p.k, p.v); ok {
				c.Color = col
			}
		case "align":
			c.Align = d.enum(p.k, p.v, "center", "left", "center", "right")
		case "box":
			if l, ok := d.numList(p.k, p.v, 4); ok {
				if l[0] < 0 || l[1] < 0 || l[2] <= 0 || l[3] <= 0 || l[0]+l[2] > 1.0001 || l[1]+l[3] > 1.0001 {
					d.errorf(p.v, "caption.box: expected [x, y, w, h] as fractions of the frame (0 to 1)")
				} else {
					c.Box = [4]float64{l[0], l[1], l[2], l[3]}
				}
			}
		default:
			d.unknown(p, captionKeys, &c.Extra)
		}
	}
	return c
}

func (d *dec) baked(k, n *yaml.Node) *Baked {
	if isNull(n) {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		d.errorf(n, "baked: expected {file, bbox}")
		return nil
	}
	b := &Baked{}
	var hasFile, hasBox bool
	for _, p := range d.pairs(n) {
		switch p.k.Value {
		case "file":
			if s, ok := d.path(p.k, p.v); ok {
				b.File, hasFile = s, true
			}
		case "bbox":
			if l, ok := d.numList(p.k, p.v, 4); ok {
				b.BBox = [4]float64{l[0], l[1], l[2], l[3]}
				hasBox = true
			}
		default:
			d.unknown(p, bakedKeys, &b.Extra)
		}
	}
	if !hasFile || !hasBox {
		d.errorf(n, "baked: needs both file and bbox")
		return nil
	}
	return b
}

func (d *dec) adjust(k, n *yaml.Node, a *Adjust) {
	if isNull(n) {
		return
	}
	if n.Kind != yaml.MappingNode {
		d.errorf(n, "adjust: expected a mapping of sliders (-100…100)")
		return
	}
	for _, p := range d.pairs(n) {
		var dst *float64
		switch p.k.Value {
		case "brightness":
			dst = &a.Brightness
		case "contrast":
			dst = &a.Contrast
		case "saturation":
			dst = &a.Saturation
		case "cyan_red":
			dst = &a.CyanRed
		case "magenta_green":
			dst = &a.MagentaGreen
		case "yellow_blue":
			dst = &a.YellowBlue
		case "red":
			dst = &a.Red
		case "green":
			dst = &a.Green
		case "blue":
			dst = &a.Blue
		default:
			d.unknown(p, adjustKeys, &a.Extra)
			continue
		}
		limit := 100.0
		if dst == &a.Red || dst == &a.Green || dst == &a.Blue {
			limit = 255 // additive offsets in 8-bit levels
		}
		if f, ok := d.num(p.k, p.v); ok {
			if f < -limit || f > limit {
				d.errorf(p.v, "%s: must be between %g and %g", p.k.Value, -limit, limit)
				f = math.Max(-limit, math.Min(limit, f))
			}
			*dst = f
		}
	}
}

// NormalizeRotation maps degrees into (-180, 180].
func NormalizeRotation(r float64) float64 {
	r = math.Mod(r, 360)
	if r <= -180 {
		r += 360
	} else if r > 180 {
		r -= 360
	}
	return round6(r)
}

// element normalizes one element node.
func (d *dec) element(n *yaml.Node, spreadType string, ctx SpreadContext) *Element {
	if n.Kind != yaml.MappingNode {
		d.errorf(n, "elements: each element must be a mapping with a type")
		return nil
	}
	ps := d.pairs(n)
	e := &Element{Line: n.Line, Opacity: 1, Render: "live", Zoom: 1, Focus: [2]float64{0.5, 0.5},
		Effect: "none", VAlign: "top", LineHeight: "normal", Overflow: "visible", Shape: "rect"}
	for _, p := range ps {
		switch p.k.Value {
		case "type":
			e.Type, _ = d.str(p.k, p.v)
		case "id":
			if s, ok := d.str(p.k, p.v); ok {
				if ValidID(s) {
					e.ID = s
				} else {
					d.errorf(p.v, "id: %q is not a valid id (letters, digits, _ and -, at most 40)", s)
				}
			}
		}
	}
	d.elem = e.ID
	defer func() { d.elem = "" }()

	isWrap := spreadType == TypeCover && ctx.Book != nil && ctx.Book.Cover != nil && ctx.Book.Cover.Layout == "wrap"
	setOn := func(k, v *yaml.Node) {
		s, ok := d.str(k, v)
		if !ok {
			return
		}
		if !isWrap {
			d.errorf(v, "on: only elements of a wrap cover can be anchored to a panel")
			return
		}
		o, ok := ctx.Origins[s]
		if !ok {
			d.errorf(v, "on: %q is not one of back, spine, front", s)
			return
		}
		e.On = &s
		e.Origin = [2]float64{round6(o[0]), round6(o[1])}
	}

	switch {
	case e.Type == "":
		d.errorf(n, "type: every element needs a type (photo, text, image, shape or x-…)")
		e.Raw = yamlio.ToAny(n).(*OMap)
		return e
	case strings.HasPrefix(e.Type, "x-"):
		e.Raw = yamlio.ToAny(n).(*OMap)
		for _, p := range ps {
			if p.k.Value == "on" {
				setOn(p.k, p.v)
			}
		}
		return e
	case e.Type != "photo" && e.Type != "text" && e.Type != "image" && e.Type != "shape":
		d.errorf(n, "type: %q is not an element type (photo, text, image, shape or x-…); it is kept but not drawn", e.Type)
		e.Raw = yamlio.ToAny(n).(*OMap)
		return e
	}

	var kindKeys []string
	switch e.Type {
	case "photo":
		kindKeys = photoKeys
		e.Fit = "fill"
	case "image":
		kindKeys = imageKeys
		e.Fit = "contain"
	case "text":
		kindKeys = textBoxKeys
	case "shape":
		kindKeys = shapeKeys
		e.Fill = defaultFill(MustColor("#000000"))
	}
	known := append(append([]string{}, commonKeys...), kindKeys...)
	isKind := func(k string) bool {
		for _, kk := range kindKeys {
			if kk == k {
				return true
			}
		}
		return false
	}

	var has = map[string]bool{}
	tb := &textBox{}
	for _, p := range ps {
		key := p.k.Value
		has[key] = true
		switch key {
		case "type", "id":
		case "name":
			e.Name = d.optStr(p.k, p.v)
		case "x", "y":
			if f, ok := d.num(p.k, p.v); ok {
				if key == "x" {
					e.X = f
				} else {
					e.Y = f
				}
			}
		case "w", "h":
			if f, ok := d.num(p.k, p.v); ok {
				if f <= 0 {
					d.errorf(p.v, "%s: must be greater than 0", key)
				} else if key == "w" {
					e.W = f
				} else {
					e.H = f
				}
			}
		case "on":
			if !isNull(p.v) {
				setOn(p.k, p.v)
			}
		case "rotation":
			if f, ok := d.num(p.k, p.v); ok {
				e.Rotation = NormalizeRotation(f)
			}
		case "opacity":
			if f, ok := d.num(p.k, p.v); ok {
				if f < 0 || f > 1 {
					d.errorf(p.v, "opacity: must be between 0 and 1")
					f = math.Max(0, math.Min(1, f))
				}
				e.Opacity = f
			}
		case "border":
			e.Border = d.border(p.k, p.v)
		case "shadow":
			e.Shadow = d.shadow(p.k, p.v)
		case "locked":
			e.Locked, _ = d.boolv(p.k, p.v)
		case "hidden":
			e.Hidden, _ = d.boolv(p.k, p.v)
		case "render":
			e.Render = d.enum(p.k, p.v, "live", "live", "baked")
		case "baked":
			e.Baked = d.baked(p.k, p.v)
		default:
			if !isKind(key) {
				d.unknown(p, known, &e.Extra)
				continue
			}
			switch e.Type {
			case "photo", "image":
				d.pictureKey(p, e)
			case "text":
				d.textBoxKey(p, e, tb)
			case "shape":
				d.shapeKey(p, e)
			}
		}
	}
	for _, req := range []string{"x", "y", "w", "h"} {
		if !has[req] {
			d.errorf(n, "%s: required", req)
		}
	}
	if e.Type == "image" && e.Src == nil {
		d.errorf(n, "src: an image element needs src")
	}
	if e.Type == "text" {
		e.Text = d.paragraphs(tb, ctx.Book)
	}
	if e.Border != nil && e.Mask != nil {
		d.add(LevelWarning, CodeBorderWithMask, n, "border is ignored because the element has a mask")
	}
	if e.Render == "baked" && e.Baked == nil {
		d.add(LevelWarning, CodeBakedMissing, n, "render: baked, but there is no baked raster; the element is drawn live")
	}
	return e
}

func (d *dec) pictureKey(p kv, e *Element) {
	switch p.k.Value {
	case "src":
		e.Src = d.optPath(p.k, p.v)
	case "fit":
		if e.Type == "photo" {
			e.Fit = d.enum(p.k, p.v, "fill", "fill", "contain")
		} else {
			e.Fit = d.enum(p.k, p.v, "contain", "contain", "stretch", "fill")
		}
	case "zoom":
		if z, ok := d.num(p.k, p.v); ok {
			e.Zoom = clampZoom(d, p.v, z)
		}
	case "focus":
		if l, ok := d.numList(p.k, p.v, 2); ok {
			e.Focus = [2]float64{l[0], l[1]}
		}
	case "turn":
		if t, ok := d.intv(p.k, p.v); ok {
			t = ((t % 360) + 360) % 360
			if t%90 != 0 {
				d.errorf(p.v, "turn: must be 0, 90, 180 or 270")
			} else {
				e.Turn = t
			}
		}
	case "flip":
		if isNull(p.v) {
			return
		}
		s, _ := d.str(p.k, p.v)
		switch s {
		case "h", "v", "hv":
			e.Flip = &s
		case "vh":
			hv := "hv"
			e.Flip = &hv
		case "none", "":
		default:
			d.errorf(p.v, "flip: %q is not one of h, v, hv", s)
		}
	case "adjust":
		d.adjust(p.k, p.v, &e.Adjust)
	case "effect":
		e.Effect = d.enum(p.k, p.v, "none", "none", "bw", "sepia", "negative")
	case "redeye":
		if isNull(p.v) {
			return
		}
		if p.v.Kind != yaml.SequenceNode {
			d.errorf(p.v, "redeye: expected a list of [fx, fy, r]")
			return
		}
		for _, c := range p.v.Content {
			if l, ok := d.numList(p.k, c, 3); ok {
				e.Redeye = append(e.Redeye, [3]float64{l[0], l[1], l[2]})
			}
		}
	case "mask":
		e.Mask = d.optPath(p.k, p.v)
	case "mask_invert":
		e.MaskInvert, _ = d.boolv(p.k, p.v)
	case "overlay":
		e.Overlay = d.optPath(p.k, p.v)
	case "caption":
		if e.Type == "photo" {
			e.Caption = d.caption(p.k, p.v)
		}
	case "fill":
		e.FillColor = d.optColor(p.k, p.v)
	}
}

func (d *dec) shapeKey(p kv, e *Element) {
	switch p.k.Value {
	case "shape":
		e.Shape = d.enum(p.k, p.v, "rect", "rect", "ellipse")
	case "fill":
		e.Fill = d.fill(p.k, p.v, MustColor("#000000"))
	case "stroke":
		e.Stroke = d.border(p.k, p.v)
	case "radius":
		d.positive(p.k, p.v, &e.Radius, true)
	}
}

// ------------------------------------------------------------------- text

// styleOv is a set of style overrides at one level (box, paragraph or run).
type styleOv struct {
	font                            *string
	size, letterSpacing             *float64
	color                           *string
	bold, italic, underline, strike *bool
	highlightSet                    bool
	highlight                       *string
}

func (o styleOv) apply(s Style) Style {
	if o.font != nil {
		s.Font = *o.font
	}
	if o.size != nil {
		s.Size = *o.size
	}
	if o.color != nil {
		s.Color = *o.color
	}
	if o.bold != nil {
		s.Bold = *o.bold
	}
	if o.italic != nil {
		s.Italic = *o.italic
	}
	if o.underline != nil {
		s.Underline = *o.underline
	}
	if o.strike != nil {
		s.Strike = *o.strike
	}
	if o.highlightSet {
		s.Highlight = o.highlight
	}
	if o.letterSpacing != nil {
		s.LetterSpacing = *o.letterSpacing
	}
	return s
}

// styleKey reads a style key into o; it reports whether the key is a style key.
func (d *dec) styleKey(p kv, o *styleOv) bool {
	switch p.k.Value {
	case "font":
		if s, ok := d.str(p.k, p.v); ok {
			o.font = &s
		}
	case "size":
		var f float64
		d.positive(p.k, p.v, &f, false)
		if f > 0 {
			o.size = &f
		}
	case "color":
		if c, ok := d.color(p.k, p.v); ok {
			o.color = &c
		}
	case "bold", "italic", "underline", "strike":
		b, ok := d.boolv(p.k, p.v)
		if !ok {
			return true
		}
		switch p.k.Value {
		case "bold":
			o.bold = &b
		case "italic":
			o.italic = &b
		case "underline":
			o.underline = &b
		case "strike":
			o.strike = &b
		}
	case "highlight":
		o.highlightSet = true
		o.highlight = d.optColor(p.k, p.v)
	case "letter_spacing":
		if f, ok := d.num(p.k, p.v); ok {
			o.letterSpacing = &f
		}
	default:
		return false
	}
	return true
}

// paraProps are the paragraph-level keys that may also be set on the box.
type paraProps struct {
	align                   *string
	spaceBefore, spaceAfter *float64
}

func (d *dec) paraKey(p kv, pp *paraProps) bool {
	switch p.k.Value {
	case "align":
		s := d.enum(p.k, p.v, "left", "left", "center", "right", "justify")
		pp.align = &s
	case "space_before", "space_after":
		var f float64
		d.positive(p.k, p.v, &f, true)
		if p.k.Value == "space_before" {
			pp.spaceBefore = &f
		} else {
			pp.spaceAfter = &f
		}
	default:
		return false
	}
	return true
}

type textBox struct {
	style    styleOv
	para     paraProps
	textKey  *yaml.Node
	textNode *yaml.Node
}

func (d *dec) textBoxKey(p kv, e *Element, tb *textBox) {
	if d.styleKey(p, &tb.style) || d.paraKey(p, &tb.para) {
		return
	}
	switch p.k.Value {
	case "text":
		tb.textKey, tb.textNode = p.k, p.v
	case "line_height":
		if p.v.Kind == yaml.ScalarNode && p.v.Value == "normal" {
			e.LineHeight = "normal"
			return
		}
		if f, ok := d.num(p.k, p.v); ok {
			if f <= 0 {
				d.errorf(p.v, "line_height: must be `normal` or a positive multiple")
			} else {
				e.LineHeight = f
			}
		}
	case "valign":
		e.VAlign = d.enum(p.k, p.v, "top", "top", "middle", "bottom")
	case "padding":
		if p.v.Kind == yaml.ScalarNode {
			var f float64
			d.positive(p.k, p.v, &f, true)
			e.Padding = [4]float64{f, f, f, f}
			return
		}
		if p.v.Kind == yaml.SequenceNode && len(p.v.Content) == 2 {
			if l, ok := d.numList(p.k, p.v, 2); ok {
				e.Padding = [4]float64{l[0], l[1], l[0], l[1]}
			}
			return
		}
		if l, ok := d.numList(p.k, p.v, 4); ok {
			e.Padding = [4]float64{l[0], l[1], l[2], l[3]}
		}
	case "fill":
		e.FillColor = d.optColor(p.k, p.v)
	case "overflow":
		e.Overflow = d.enum(p.k, p.v, "visible", "visible", "clip")
	}
}

func baseParagraph(pp paraProps, style Style) Paragraph {
	p := Paragraph{Align: "left", Style: style}
	if pp.align != nil {
		p.Align = *pp.align
	}
	if pp.spaceBefore != nil {
		p.SpaceBefore = *pp.spaceBefore
	}
	if pp.spaceAfter != nil {
		p.SpaceAfter = *pp.spaceAfter
	}
	return p
}

// paragraphs expands the simple or rich text form into resolved paragraphs.
func (d *dec) paragraphs(tb *textBox, book *Book) []Paragraph {
	def := Style{Font: "Arial", Size: 12, Color: MustColor("#000000")}
	if book != nil {
		def = Style{Font: book.Defaults.Font, Size: book.Defaults.Size, Color: book.Defaults.Color}
	}
	box := tb.style.apply(def)
	out := []Paragraph{}
	n := tb.textNode
	if n == nil || isNull(n) {
		return out
	}
	plain := func(text string) Paragraph {
		p := baseParagraph(tb.para, box)
		if text != "" {
			p.Runs = []Run{{Text: text, Style: box}}
		}
		return p
	}
	if n.Kind == yaml.ScalarNode {
		text := strings.ReplaceAll(n.Value, "\r\n", "\n")
		if n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
			text = strings.TrimSuffix(text, "\n")
		}
		for _, line := range strings.Split(text, "\n") {
			out = append(out, plain(line))
		}
		return out
	}
	if n.Kind != yaml.SequenceNode {
		d.errorf(n, "text: expected a string or a list of paragraphs")
		return out
	}
	for _, pn := range n.Content {
		switch pn.Kind {
		case yaml.ScalarNode:
			if isNull(pn) {
				out = append(out, plain(""))
			} else {
				out = append(out, plain(pn.Value))
			}
		case yaml.MappingNode:
			out = append(out, d.paragraph(pn, tb, box))
		default:
			d.errorf(pn, "text: a paragraph is a string or a mapping with runs")
		}
	}
	return out
}

func (d *dec) paragraph(n *yaml.Node, tb *textBox, box Style) Paragraph {
	var ov styleOv
	pp := tb.para
	var runsNode, textNode *yaml.Node
	var extra *OMap
	var indent Indent
	var list *string
	for _, p := range d.pairs(n) {
		if d.styleKey(p, &ov) || d.paraKey(p, &pp) {
			continue
		}
		switch p.k.Value {
		case "runs":
			runsNode = p.v
		case "text":
			textNode = p.v
		case "list":
			if !isNull(p.v) {
				s := d.enum(p.k, p.v, "bullet", "bullet", "number")
				list = &s
			}
		case "indent":
			d.indent(p.k, p.v, &indent)
		default:
			d.unknown(p, paraKeys, &extra)
		}
	}
	style := ov.apply(box)
	para := baseParagraph(pp, style)
	para.List, para.Indent, para.Extra = list, indent, extra
	if runsNode == nil && textNode != nil {
		runsNode = &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{textNode}}
	}
	if runsNode == nil || isNull(runsNode) {
		return para
	}
	if runsNode.Kind != yaml.SequenceNode {
		d.errorf(runsNode, "runs: expected a list of strings or {text, …} maps")
		return para
	}
	for _, rn := range runsNode.Content {
		switch rn.Kind {
		case yaml.ScalarNode:
			if !isNull(rn) && rn.Value != "" {
				para.Runs = append(para.Runs, Run{Text: rn.Value, Style: style})
			}
		case yaml.MappingNode:
			var rov styleOv
			r := Run{}
			hasText := false
			for _, p := range d.pairs(rn) {
				if d.styleKey(p, &rov) {
					continue
				}
				if p.k.Value == "text" {
					if !isNull(p.v) {
						r.Text, _ = d.str(p.k, p.v)
					}
					hasText = true
					continue
				}
				d.unknown(p, runKeys, &r.Extra)
			}
			if !hasText {
				d.errorf(rn, "runs: a run map needs text")
			}
			r.Style = rov.apply(style)
			para.Runs = append(para.Runs, r)
		default:
			d.errorf(rn, "runs: expected a string or {text, …}")
		}
	}
	return para
}

func (d *dec) indent(k, n *yaml.Node, in *Indent) {
	if n.Kind == yaml.ScalarNode {
		if f, ok := d.num(k, n); ok {
			in.Left = f
		}
		return
	}
	if n.Kind != yaml.MappingNode {
		d.errorf(n, "indent: expected {left, right, first}")
		return
	}
	for _, p := range d.pairs(n) {
		switch p.k.Value {
		case "left", "right", "first":
			if f, ok := d.num(p.k, p.v); ok {
				switch p.k.Value {
				case "left":
					in.Left = f
				case "right":
					in.Right = f
				default:
					in.First = f
				}
			}
		default:
			d.unknown(p, indentKeys, &in.Extra)
		}
	}
}

// BackgroundPaths lists the image files a background references.
func (b Background) Paths() []string {
	var out []string
	add := func(f *Fill) {
		if f != nil && f.Kind == "image" && f.Image != "" {
			out = append(out, f.Image)
		}
	}
	add(b.Fill)
	for _, p := range b.Parts {
		add(p.Fill)
	}
	return out
}
