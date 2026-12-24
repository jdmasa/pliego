package edit

import (
	"strings"
)

// The would_drop_data check (editor.md §4.4): every unknown or x- key on disk
// must come back in the input at the same place, unless the object that held
// it is gone.

// Missing is one entry of a 422 would_drop_data answer.
type Missing struct {
	Element *string `json:"element"`
	Path    string  `json:"path"`
}

func set(keys ...string) map[string]bool {
	m := map[string]bool{}
	for _, k := range keys {
		m[k] = true
	}
	return m
}

var (
	knownSpread     = set("type", "label", "background", "page_numbers", "elements")
	knownBackground = set("mode", "fill", "left", "right", "back", "spine", "front")
	knownFill       = set("kind", "color", "image", "fit", "tile", "zoom", "focus", "stops", "angle", "radial")
	knownToggle     = set("left", "right")
	knownBorder     = set("width", "color")
	knownShadow     = set("x", "y", "blur", "color")
	knownCaption    = set("text", "font", "size", "color", "align", "box")
	knownBaked      = set("file", "bbox")
	knownAdjust     = set("brightness", "contrast", "saturation", "cyan_red", "magenta_green", "yellow_blue", "red", "green", "blue")
	knownPara       = set("align", "list", "space_before", "space_after", "indent", "style", "runs")
	knownIndent     = set("left", "right", "first")
	knownRun        = set("text", "font", "size", "color", "bold", "italic", "underline", "strike", "highlight", "letter_spacing")

	commonElementKeys = []string{"type", "id", "name", "x", "y", "w", "h", "on", "rotation", "opacity", "border", "shadow", "locked", "hidden", "render", "baked"}
	kindElementKeys   = map[string][]string{
		"photo": {"src", "fit", "zoom", "focus", "turn", "flip", "adjust", "effect", "redeye", "mask", "mask_invert", "overlay", "caption", "fill"},
		"image": {"src", "fit", "zoom", "focus", "turn", "flip", "adjust", "effect", "mask", "mask_invert"},
		"text":  {"text", "valign", "line_height", "padding", "fill", "overflow"},
		"shape": {"shape", "fill", "stroke", "radius"},
	}
	// extEditable are the keys of an x- item the editor may change (§4.5).
	extEditable = set("x", "y", "w", "h", "rotation", "opacity", "locked", "hidden", "baked")
)

// knownElement returns the JSON keys of a core element type, or nil.
func knownElement(typ string) map[string]bool {
	kk, ok := kindElementKeys[typ]
	if !ok {
		return nil
	}
	return set(append(append([]string{}, commonElementKeys...), kk...)...)
}

func isCore(typ string) bool { _, ok := kindElementKeys[typ]; return ok }

type dropper struct {
	out  []Missing
	elem *string
}

func (d *dropper) miss(path string) {
	d.out = append(d.out, Missing{Element: d.elem, Path: path})
}

// unknownKeys checks the unknown keys of old (relative to known) are in new.
func (d *dropper) unknownKeys(old, new *OMap, known map[string]bool, prefix string) {
	if old == nil {
		return
	}
	for _, k := range old.Keys() {
		if known[k] {
			continue
		}
		if new == nil || !has(new, k) {
			d.miss(prefix + k)
		}
	}
}

// fill checks a Fill object pair.
func (d *dropper) fill(old, new *OMap, prefix string) {
	d.unknownKeys(old, new, knownFill, prefix)
}

// dropCheck compares two canonical spreads.
func dropCheck(old, new *OMap) []Missing {
	d := &dropper{}
	d.unknownKeys(old, new, knownSpread, "")
	if ob := getM(old, "background"); ob != nil {
		nb := getM(new, "background")
		if mode, _ := getS(ob, "mode"); mode == "split" {
			d.unknownKeys(ob, nb, knownBackground, "background.")
		}
		for _, part := range []string{"fill", "left", "right", "back", "spine", "front"} {
			if of := getM(ob, part); of != nil {
				d.fill(of, getM(nb, part), "background."+part+".")
			}
		}
	}
	d.unknownKeys(getM(old, "page_numbers"), getM(new, "page_numbers"), knownToggle, "page_numbers.")

	newEls := elementIndex(getA(new, "elements"))
	for i, x := range getA(old, "elements") {
		oe, ok := x.(*OMap)
		if !ok {
			continue
		}
		ne := newEls.match(oe, i)
		if ne == nil {
			continue // deleted: its keys go with it
		}
		id, hasID := getS(oe, "id")
		d.elem = nil
		if hasID {
			d.elem = &id
		}
		typ, _ := getS(oe, "type")
		if !isCore(typ) {
			for _, k := range oe.Keys() {
				if !extEditable[k] && !has(ne, k) {
					d.miss(k)
				}
			}
			if ob := getM(oe, "baked"); ob != nil {
				d.unknownKeys(ob, getM(ne, "baked"), knownBaked, "baked.")
			}
			continue
		}
		d.unknownKeys(oe, ne, knownElement(typ), "")
		for k, known := range map[string]map[string]bool{"baked": knownBaked, "border": knownBorder, "shadow": knownShadow, "adjust": knownAdjust, "stroke": knownBorder} {
			if om := getM(oe, k); om != nil {
				d.unknownKeys(om, getM(ne, k), known, k+".")
			}
		}
		if typ == "shape" {
			if of := getM(oe, "fill"); of != nil {
				d.fill(of, getM(ne, "fill"), "fill.")
			}
		}
		if typ == "text" {
			d.textKeys(getA(oe, "text"), getA(ne, "text"))
		}
	}
	d.elem = nil
	return d.out
}

// textKeys: the multiset of unknown (key, value) pairs of paragraphs, their
// indents and runs must be contained in the input's.
func (d *dropper) textKeys(old, new []any) {
	collect := func(paras []any) map[string]int {
		m := map[string]int{}
		add := func(o *OMap, known map[string]bool, prefix string) {
			if o == nil {
				return
			}
			for _, k := range o.Keys() {
				if !known[k] {
					m[prefix+k+"\x00"+keyString(get(o, k))]++
				}
			}
		}
		for _, px := range paras {
			p, _ := px.(*OMap)
			add(p, knownPara, "")
			add(getM(p, "indent"), knownIndent, "indent.")
			for _, rx := range getA(p, "runs") {
				r, _ := rx.(*OMap)
				add(r, knownRun, "runs.")
			}
		}
		return m
	}
	have := collect(new)
	for k, n := range collect(old) {
		if have[k] < n {
			key, _, _ := strings.Cut(k, "\x00")
			path := "text[*]." + key
			if strings.HasPrefix(key, "runs.") {
				path = "text[*].runs[*]." + strings.TrimPrefix(key, "runs.")
			}
			d.miss(path)
		}
	}
}

// elIndex matches old elements to input elements: by id, and items without
// an id (x- items only) by their order among such items.
type elIndex struct {
	byID  map[string]*OMap
	noID  []*OMap
	oldNo map[int]int // old index → position among old id-less items (filled lazily)
}

func elementIndex(els []any) *elIndex {
	ix := &elIndex{byID: map[string]*OMap{}}
	for _, x := range els {
		e, ok := x.(*OMap)
		if !ok {
			continue
		}
		if id, ok := getS(e, "id"); ok {
			ix.byID[id] = e
		} else {
			ix.noID = append(ix.noID, e)
		}
	}
	return ix
}

// match returns the input element that corresponds to old element oe (the
// i-th old element). Id-less old items are matched in order: callers must
// call match for old elements in order.
func (ix *elIndex) match(oe *OMap, i int) *OMap {
	if id, ok := getS(oe, "id"); ok {
		return ix.byID[id]
	}
	if ix.oldNo == nil {
		ix.oldNo = map[int]int{}
	}
	n := len(ix.oldNo)
	ix.oldNo[i] = n
	if n < len(ix.noID) {
		return ix.noID[n]
	}
	return nil
}
