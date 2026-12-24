package edit

import (
	"fmt"
	"math"
	"strings"

	"pliego/internal/model"
)

// Validation of the input (editor.md §4.3). The input is canonical generic
// JSON. Validation catches what the reader would reject or change, so the
// save's read-back check only ever fails on a writer bug.

// InputProblem is one entry of a 422 invalid answer.
type InputProblem struct {
	Path    string  `json:"path"`
	Element *string `json:"element"`
	Message string  `json:"message"`
}

type validator struct {
	probs []InputProblem
	elem  *string
	// ctx
	spreadType string
	wrap       bool
	maxEls     int
}

func (v *validator) bad(path, format string, args ...any) {
	v.probs = append(v.probs, InputProblem{Path: path, Element: v.elem, Message: fmt.Sprintf(format, args...)})
}

func (v *validator) finite(m *OMap, path, k string, required bool) (float64, bool) {
	x, present := m.Get(k)
	if !present || x == nil {
		if required {
			v.bad(path+k, "%s is required", k)
		}
		return 0, false
	}
	f, ok := num(x)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		v.bad(path+k, "%s must be a number", k)
		return 0, false
	}
	return f, true
}

func (v *validator) rangeNum(m *OMap, path, k string, lo, hi float64, loOpen bool) {
	f, ok := v.finite(m, path, k, false)
	if !ok {
		return
	}
	if f > hi || f < lo || (loOpen && f == lo) {
		if loOpen {
			v.bad(path+k, "%s must be greater than %g and at most %g", k, lo, hi)
		} else {
			v.bad(path+k, "%s must be between %g and %g", k, lo, hi)
		}
	}
}

func (v *validator) boolKey(m *OMap, path, k string) {
	if x, ok := m.Get(k); ok {
		if _, isB := x.(bool); !isB {
			v.bad(path+k, "%s must be true or false", k)
		}
	}
}

func (v *validator) enumKey(m *OMap, path, k string, nullable bool, allowed ...string) {
	x, ok := m.Get(k)
	if !ok {
		return
	}
	if x == nil {
		if !nullable {
			v.bad(path+k, "%s must be one of %s", k, strings.Join(allowed, ", "))
		}
		return
	}
	s, isS := x.(string)
	if isS {
		for _, a := range allowed {
			if s == a {
				return
			}
		}
	}
	v.bad(path+k, "%s must be one of %s", k, strings.Join(allowed, ", "))
}

func (v *validator) strKey(m *OMap, path, k string, nullable bool) {
	x, ok := m.Get(k)
	if !ok {
		return
	}
	if x == nil && nullable {
		return
	}
	if _, isS := x.(string); !isS {
		v.bad(path+k, "%s must be text", k)
	}
}

func (v *validator) colourKey(m *OMap, path, k string, nullable bool) {
	x, ok := m.Get(k)
	if !ok {
		return
	}
	if x == nil && nullable {
		return
	}
	s, isS := x.(string)
	if !isS {
		v.bad(path+k, "%s must be a colour \"#rrggbbaa\"", k)
		return
	}
	if _, err := model.ParseColor(s); err != nil {
		v.bad(path+k, "%s: %v", k, err)
	}
}

func (v *validator) pathKey(m *OMap, path, k string, nullable bool) {
	x, ok := m.Get(k)
	if !ok {
		return
	}
	if x == nil && nullable {
		return
	}
	s, isS := x.(string)
	if !isS {
		v.bad(path+k, "%s must be a project-relative path", k)
		return
	}
	if err := model.ValidRelPath(s); err != nil {
		v.bad(path+k, "%s: %v", k, err)
	}
}

func (v *validator) numList(m *OMap, path, k string, n int) []float64 {
	x, ok := m.Get(k)
	if !ok {
		return nil
	}
	a, isA := x.([]any)
	if !isA || len(a) != n {
		v.bad(path+k, "%s must be a list of %d numbers", k, n)
		return nil
	}
	out := make([]float64, n)
	for i, c := range a {
		f, ok := num(c)
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
			v.bad(path+k, "%s must be a list of %d numbers", k, n)
			return nil
		}
		out[i] = f
	}
	return out
}

func (v *validator) object(m *OMap, path, k string, nullable bool) (*OMap, bool) {
	x, ok := m.Get(k)
	if !ok || (x == nil && nullable) {
		return nil, false
	}
	o, isO := x.(*OMap)
	if !isO {
		v.bad(path+k, "%s must be an object", k)
		return nil, false
	}
	return o, true
}

// fill validates a normalized Fill object.
func (v *validator) fill(f *OMap, path string) {
	kind, _ := getS(f, "kind")
	switch kind {
	case "color":
		v.colourKey(f, path, "color", false)
		if !has(f, "color") {
			v.bad(path+"color", "a colour fill needs color")
		}
	case "image":
		v.pathKey(f, path, "image", false)
		if s, _ := getS(f, "image"); s == "" {
			v.bad(path+"image", "an image fill needs image")
		}
		v.enumKey(f, path, "fit", false, "fill", "contain", "stretch", "tile")
		if x, ok := f.Get("tile"); ok && x != nil {
			v.rangeNum(f, path, "tile", 0, 10000, true)
		}
		v.rangeNum(f, path, "zoom", 0.05, 100, false)
		v.numList(f, path, "focus", 2)
	case "gradient":
		stops, isA := get(f, "stops").([]any)
		if !isA || len(stops) == 0 {
			v.bad(path+"stops", "a gradient needs at least one stop")
		}
		for i, s := range stops {
			a, ok := s.([]any)
			if !ok || len(a) != 2 {
				v.bad(fmt.Sprintf("%sstops[%d]", path, i), "a stop is [position, colour]")
				continue
			}
			p, ok := num(a[0])
			if !ok || p < 0 || p > 1 {
				v.bad(fmt.Sprintf("%sstops[%d]", path, i), "stop positions run from 0 to 1")
			}
			c, _ := a[1].(string)
			if _, err := model.ParseColor(c); err != nil {
				v.bad(fmt.Sprintf("%sstops[%d]", path, i), "stop colour: %v", err)
			}
		}
		v.finite(f, path, "angle", false)
		v.boolKey(f, path, "radial")
	default:
		v.bad(path+"kind", "a fill is a color, image or gradient")
	}
}

func (v *validator) border(m *OMap, path, k string) {
	b, ok := v.object(m, path, k, true)
	if !ok {
		return
	}
	v.rangeNum(b, path+k+".", "width", 0, 10000, false)
	v.colourKey(b, path+k+".", "color", false)
}

// validateSpread checks a canonical spread input against the disk spread
// (type, ids). Elements of a non-core type that exist on disk are only
// checked for their geometry.
func validateSpread(in *OMap, diskType string, book *model.Book, oldByID map[string]*OMap) []InputProblem {
	v := &validator{spreadType: diskType, maxEls: 2000}
	v.wrap = diskType == model.TypeCover && book.Cover != nil && book.Cover.Layout == "wrap"
	if t, _ := getS(in, "type"); t != diskType {
		v.bad("type", "a spread cannot change its type (it is %s)", diskType)
	}
	if x, ok := in.Get("label"); ok && x != nil {
		if _, isS := x.(string); !isS {
			v.bad("label", "label must be text or null")
		}
	}
	if bg, ok := v.object(in, "", "background", false); ok {
		mode, _ := getS(bg, "mode")
		switch mode {
		case "whole":
			if f, ok := v.object(bg, "background.", "fill", false); ok {
				v.fill(f, "background.fill.")
			} else {
				v.bad("background.fill", "a whole background needs a fill")
			}
		case "split":
			var parts []string
			switch {
			case diskType == model.TypePages:
				parts = []string{"left", "right"}
			case v.wrap:
				parts = []string{"back", "spine", "front"}
			default:
				v.bad("background.mode", "a split background is only allowed on double pages and wrap covers")
			}
			for _, p := range parts {
				if f, ok := v.object(bg, "background.", p, false); ok {
					v.fill(f, "background."+p+".")
				} else {
					v.bad("background."+p, "a split background needs %s", strings.Join(parts, ", "))
				}
			}
		default:
			v.bad("background.mode", "background mode must be whole or split")
		}
	}
	if pn, ok := v.object(in, "", "page_numbers", false); ok {
		v.boolKey(pn, "page_numbers.", "left")
		v.boolKey(pn, "page_numbers.", "right")
	}
	els, isA := get(in, "elements").([]any)
	if x, ok := in.Get("elements"); ok && x != nil && !isA {
		v.bad("elements", "elements must be a list")
	}
	if len(els) > v.maxEls {
		v.bad("elements", "a spread holds at most %d items", v.maxEls)
	}
	ids := map[string]bool{}
	for i, x := range els {
		path := fmt.Sprintf("elements[%d].", i)
		e, ok := x.(*OMap)
		if !ok {
			v.bad(path[:len(path)-1], "each element must be an object")
			continue
		}
		id, hasID := getS(e, "id")
		v.elem = nil
		if hasID {
			idc := id
			v.elem = &idc
		}
		typ, _ := getS(e, "type")
		old := oldByID[id]
		if hasID {
			if !model.ValidID(id) {
				v.bad(path+"id", "id %q is not valid (letters, digits, _ and -, at most 40)", id)
			} else if ids[id] {
				v.bad(path+"id", "id %q is used twice in this spread", id)
			}
			ids[id] = true
		}
		core := typ == "photo" || typ == "text" || typ == "image" || typ == "shape"
		if old != nil {
			if ot, _ := getS(old, "type"); ot != typ {
				v.bad(path+"type", "an item cannot change its type (it is %s)", ot)
				continue
			}
		} else if !core && !strings.HasPrefix(typ, "x-") {
			v.bad(path+"type", "type must be photo, text, image, shape or x-…")
			continue
		}
		if !core {
			if !hasID && old == nil && x != nil {
				// x- items without an id are matched by order (see apply.go).
			}
			v.extElement(e, path)
			continue
		}
		if !hasID {
			v.bad(path+"id", "every item needs an id")
		}
		v.element(e, typ, path)
	}
	return v.probs
}

// extElement checks the editable geometry of an x- (or unknown type) item.
func (v *validator) extElement(e *OMap, path string) {
	for _, k := range []string{"x", "y", "rotation"} {
		v.finite(e, path, k, false)
	}
	for _, k := range []string{"w", "h"} {
		if _, ok := e.Get(k); ok {
			v.rangeNum(e, path, k, 0, 10000, true)
		}
	}
	if _, ok := e.Get("opacity"); ok {
		v.rangeNum(e, path, "opacity", 0, 1, false)
	}
	v.boolKey(e, path, "locked")
	v.boolKey(e, path, "hidden")
}

func (v *validator) element(e *OMap, typ, path string) {
	v.finite(e, path, "x", true)
	v.finite(e, path, "y", true)
	for _, k := range []string{"w", "h"} {
		if _, ok := v.finite(e, path, k, true); ok {
			v.rangeNum(e, path, k, 0, 10000, true)
		}
	}
	v.finite(e, path, "rotation", false)
	v.rangeNum(e, path, "opacity", 0, 1, false)
	v.strKey(e, path, "name", true)
	if x, ok := e.Get("on"); ok && x != nil {
		if !v.wrap {
			v.bad(path+"on", "on is only allowed on a wrap cover")
		} else {
			v.enumKey(e, path, "on", true, "back", "spine", "front")
		}
	}
	v.border(e, path, "border")
	if s, ok := v.object(e, path, "shadow", true); ok {
		v.finite(s, path+"shadow.", "x", false)
		v.finite(s, path+"shadow.", "y", false)
		v.rangeNum(s, path+"shadow.", "blur", 0, 10000, false)
		v.colourKey(s, path+"shadow.", "color", false)
	}
	v.boolKey(e, path, "locked")
	v.boolKey(e, path, "hidden")
	v.enumKey(e, path, "render", false, "live", "baked")
	if b, ok := v.object(e, path, "baked", true); ok {
		v.pathKey(b, path+"baked.", "file", false)
		if !has(b, "file") {
			v.bad(path+"baked.file", "baked needs file")
		}
		if v.numList(b, path+"baked.", "bbox", 4) == nil && !has(b, "bbox") {
			v.bad(path+"baked.bbox", "baked needs bbox")
		}
	}
	switch typ {
	case "photo", "image":
		v.pathKey(e, path, "src", typ == "photo")
		if typ == "image" {
			if s, _ := getS(e, "src"); s == "" {
				v.bad(path+"src", "an image needs src")
			}
			v.enumKey(e, path, "fit", false, "contain", "stretch", "fill")
		} else {
			v.enumKey(e, path, "fit", false, "fill", "contain")
		}
		v.rangeNum(e, path, "zoom", 0.05, 100, false)
		v.numList(e, path, "focus", 2)
		if x, ok := e.Get("turn"); ok {
			f, isN := num(x)
			if !isN || (f != 0 && f != 90 && f != 180 && f != 270) {
				v.bad(path+"turn", "turn must be 0, 90, 180 or 270")
			}
		}
		v.enumKey(e, path, "flip", true, "h", "v", "hv")
		if a, ok := v.object(e, path, "adjust", false); ok {
			for _, k := range []string{"brightness", "contrast", "saturation", "cyan_red", "magenta_green", "yellow_blue"} {
				v.rangeNum(a, path+"adjust.", k, -100, 100, false)
			}
			for _, k := range []string{"red", "green", "blue"} {
				v.rangeNum(a, path+"adjust.", k, -255, 255, false)
			}
		}
		v.enumKey(e, path, "effect", false, "none", "bw", "sepia", "negative")
		if x, ok := e.Get("redeye"); ok && x != nil {
			a, isA := x.([]any)
			if !isA {
				v.bad(path+"redeye", "redeye must be a list of [fx, fy, r]")
			}
			for _, r := range a {
				ra, ok := r.([]any)
				if !ok || len(ra) != 3 {
					v.bad(path+"redeye", "redeye must be a list of [fx, fy, r]")
					break
				}
				for _, c := range ra {
					if _, ok := num(c); !ok {
						v.bad(path+"redeye", "redeye must be a list of [fx, fy, r]")
					}
				}
			}
		}
		v.pathKey(e, path, "mask", true)
		v.boolKey(e, path, "mask_invert")
		if typ == "photo" {
			v.pathKey(e, path, "overlay", true)
			if c, ok := v.object(e, path, "caption", true); ok {
				cp := path + "caption."
				if x, ok := c.Get("text"); ok {
					if s, isS := x.(string); !isS || len([]rune(s)) > 500 {
						v.bad(cp+"text", "caption text must be a string of at most 500 characters")
					}
				}
				if x, ok := c.Get("font"); ok {
					if _, isS := x.(string); !isS {
						v.bad(cp+"font", "caption font must be a string")
					}
				}
				v.rangeNum(c, cp, "size", 1, 400, false)
				v.colourKey(c, cp, "color", false)
				v.enumKey(c, cp, "align", false, "left", "center", "right")
				if x, ok := c.Get("box"); ok {
					a, isA := x.([]any)
					good := isA && len(a) == 4
					if good {
						f := make([]float64, 4)
						for i := range a {
							if f[i], good = num(a[i]); !good {
								break
							}
						}
						good = good && f[0] >= 0 && f[1] >= 0 && f[2] > 0 && f[3] > 0 && f[0]+f[2] <= 1.0001 && f[1]+f[3] <= 1.0001
					}
					if !good {
						v.bad(cp+"box", "caption box must be [x, y, w, h] as fractions of the frame (0 to 1)")
					}
				}
			}
			v.colourKey(e, path, "fill", true)
		}
	case "text":
		v.text(e, path)
		v.enumKey(e, path, "valign", false, "top", "middle", "bottom")
		if x, ok := e.Get("line_height"); ok {
			if s, isS := x.(string); isS {
				if s != "normal" {
					v.bad(path+"line_height", "line_height is \"normal\" or a positive number")
				}
			} else {
				v.rangeNum(e, path, "line_height", 0, 100, true)
			}
		}
		if p := v.numList(e, path, "padding", 4); p != nil {
			for _, f := range p {
				if f < 0 {
					v.bad(path+"padding", "padding must not be negative")
					break
				}
			}
		}
		v.colourKey(e, path, "fill", true)
		v.enumKey(e, path, "overflow", false, "visible", "clip")
	case "shape":
		v.enumKey(e, path, "shape", false, "rect", "ellipse")
		if f, ok := v.object(e, path, "fill", false); ok {
			v.fill(f, path+"fill.")
		}
		v.border(e, path, "stroke")
		v.rangeNum(e, path, "radius", 0, 10000, false)
	}
}

func (v *validator) style(s *OMap, path string) {
	v.strKey(s, path, "font", false)
	v.rangeNum(s, path, "size", 0.5, 2000, false)
	v.colourKey(s, path, "color", false)
	for _, k := range []string{"bold", "italic", "underline", "strike"} {
		v.boolKey(s, path, k)
	}
	v.colourKey(s, path, "highlight", true)
	v.finite(s, path, "letter_spacing", false)
}

func (v *validator) text(e *OMap, path string) {
	x, ok := e.Get("text")
	if !ok {
		return
	}
	paras, isA := x.([]any)
	if !isA {
		v.bad(path+"text", "text must be a list of paragraphs")
		return
	}
	for i, px := range paras {
		pp := fmt.Sprintf("%stext[%d].", path, i)
		p, ok := px.(*OMap)
		if !ok {
			v.bad(pp[:len(pp)-1], "a paragraph must be an object")
			continue
		}
		v.enumKey(p, pp, "align", false, "left", "center", "right", "justify")
		v.enumKey(p, pp, "list", true, "bullet", "number")
		v.rangeNum(p, pp, "space_before", 0, 10000, false)
		v.rangeNum(p, pp, "space_after", 0, 10000, false)
		if in, ok := v.object(p, pp, "indent", false); ok {
			for _, k := range []string{"left", "right", "first"} {
				v.finite(in, pp+"indent.", k, false)
			}
		}
		if st, ok := v.object(p, pp, "style", false); ok {
			v.style(st, pp+"style.")
		} else {
			v.bad(pp+"style", "a paragraph needs its style")
		}
		runs, isA := get(p, "runs").([]any)
		if x, ok := p.Get("runs"); ok && x != nil && !isA {
			v.bad(pp+"runs", "runs must be a list")
		}
		for j, rx := range runs {
			rp := fmt.Sprintf("%sruns[%d].", pp, j)
			r, ok := rx.(*OMap)
			if !ok {
				v.bad(rp[:len(rp)-1], "a run must be an object")
				continue
			}
			if _, ok := getS(r, "text"); !ok {
				v.bad(rp+"text", "a run needs text")
			}
			v.style(r, rp)
		}
	}
}

// bookFixed are the book keys the API never changes (editor.md §4.3).
var bookFixed = []string{"pliego", "requires", "page", "cover", "endpapers", "spreads"}

// validateBook checks a canonical book input against the disk book.
func validateBook(in, old *OMap) []InputProblem {
	v := &validator{}
	for _, k := range bookFixed {
		if !equal(get(in, k), get(old, k)) {
			if k == "spreads" {
				v.bad(k, "the order of the double pages is changed with the double page tools")
			} else {
				v.bad(k, "%s is fixed for the life of the project", k)
			}
		}
	}
	v.strKey(in, "", "title", false)
	v.strKey(in, "", "language", false)
	if p, ok := v.object(in, "", "product", false); ok {
		v.strKey(p, "product.", "name", true)
		if pc, ok := v.object(p, "product.", "page_count", false); ok {
			for _, k := range []string{"min", "max"} {
				if x, ok := pc.Get(k); ok && x != nil {
					f, isN := num(x)
					if !isN || f != math.Trunc(f) || f < 0 {
						v.bad("product.page_count."+k, "%s must be a whole number", k)
					}
				}
			}
			if x, ok := pc.Get("step"); ok {
				f, isN := num(x)
				if !isN || f != math.Trunc(f) || f <= 0 || int(f)%2 != 0 {
					v.bad("product.page_count.step", "step must be a positive even number")
				}
			}
		}
	}
	if pn, ok := v.object(in, "", "page_numbers", true); ok {
		v.enumKey(pn, "page_numbers.", "style", false, "arabic", "roman", "ROMAN")
		v.strKey(pn, "page_numbers.", "format", false)
		v.enumKey(pn, "page_numbers.", "position", false, "bottom-outside", "bottom-center", "bottom-inside", "top-outside", "top-center", "top-inside")
		v.finite(pn, "page_numbers.", "offset", false)
		if x, ok := pn.Get("first"); ok {
			if f, isN := num(x); !isN || f != math.Trunc(f) {
				v.bad("page_numbers.first", "first must be a whole number")
			}
		}
		v.strKey(pn, "page_numbers.", "font", false)
		v.rangeNum(pn, "page_numbers.", "size", 0, 2000, true)
		v.colourKey(pn, "page_numbers.", "color", false)
	}
	if d, ok := v.object(in, "", "defaults", false); ok {
		v.strKey(d, "defaults.", "font", false)
		v.rangeNum(d, "defaults.", "size", 0, 2000, true)
		v.colourKey(d, "defaults.", "color", false)
		v.colourKey(d, "defaults.", "background", false)
	}
	if e, ok := v.object(in, "", "export", false); ok {
		v.enumKey(e, "export.", "format", false, "tiff", "png", "jpeg")
		v.rangeNum(e, "export.", "dpi", 0, 100000, true)
		v.boolKey(e, "export.", "bleed")
		v.enumKey(e, "export.", "single_pages", false, "spread", "page")
		if x, ok := e.Get("jpeg_quality"); ok {
			if f, isN := num(x); !isN || f != math.Trunc(f) || f < 1 || f > 100 {
				v.bad("export.jpeg_quality", "jpeg_quality must be between 1 and 100")
			}
		}
	}
	return v.probs
}
