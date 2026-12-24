package edit

import (
	"math"

	"pliego/internal/i18n"
	"pliego/internal/model"
)

// Baked fallbacks (editor.md §4.8, format §6.4): an element with
// render: baked stays baked only for a pure move. A non-move edit that
// arrives with render: baked is saved as live (keeping `baked`) and noted.

// Note is one entry of the notes of a save answer.
type Note struct {
	Code    string   `json:"code"`
	Element string   `json:"element,omitempty"`
	Family  string   `json:"family,omitempty"`
	Message string   `json:"message"`
	Msg     i18n.Msg `json:"-"` // Message as an English format (In)
}

// pureMoveKeys may differ in a pure move.
var pureMoveKeys = set("x", "y", "on", "baked", "name", "locked", "hidden", "opacity", "render")

// isPureMove reports whether ne differs from oe only by a move (with baked.bbox
// moved alike) and keys that do not change the drawing.
func isPureMove(oe, ne *OMap, origins map[string][2]float64) bool {
	keys := map[string]bool{}
	for _, k := range oe.Keys() {
		keys[k] = true
	}
	for _, k := range ne.Keys() {
		keys[k] = true
	}
	for k := range keys {
		if pureMoveKeys[k] {
			continue
		}
		if !equal(get(oe, k), get(ne, k)) {
			return false
		}
	}
	origin := func(e *OMap) [2]float64 {
		if on, ok := getS(e, "on"); ok {
			return origins[on]
		}
		return [2]float64{}
	}
	oo, no := origin(oe), origin(ne)
	dx := getF(ne, "x") + no[0] - getF(oe, "x") - oo[0]
	dy := getF(ne, "y") + no[1] - getF(oe, "y") - oo[1]
	ob, nb := getM(oe, "baked"), getM(ne, "baked")
	if ob == nil || nb == nil {
		return ob == nil && nb == nil
	}
	for _, k := range nb.Keys() {
		if k != "bbox" && !equal(get(ob, k), get(nb, k)) {
			return false
		}
	}
	for _, k := range ob.Keys() {
		if k != "bbox" && !has(nb, k) {
			return false
		}
	}
	obb, nbb := getA(ob, "bbox"), getA(nb, "bbox")
	if len(obb) != 4 || len(nbb) != 4 {
		return equal(obb, nbb)
	}
	f := func(a []any, i int) float64 { x, _ := num(a[i]); return x }
	const tol = 0.0015
	near := func(a, b float64) bool { return math.Abs(a-b) <= tol }
	return near(f(nbb, 0)+no[0]-f(obb, 0)-oo[0], dx) && near(f(nbb, 1)+no[1]-f(obb, 1)-oo[1], dy) &&
		near(f(nbb, 2), f(obb, 2)) && near(f(nbb, 3), f(obb, 3))
}

// bakedCheck switches baked core elements with a non-move edit to live.
func bakedCheck(old, new *OMap, origins map[string][2]float64) []Note {
	oldByID := map[string]*OMap{}
	for _, x := range getA(old, "elements") {
		if e, ok := x.(*OMap); ok {
			if id, ok := getS(e, "id"); ok {
				oldByID[id] = e
			}
		}
	}
	var notes []Note
	for _, x := range getA(new, "elements") {
		ne, ok := x.(*OMap)
		if !ok {
			continue
		}
		typ, _ := getS(ne, "type")
		if r, _ := getS(ne, "render"); r != "baked" || !isCore(typ) {
			continue
		}
		id, _ := getS(ne, "id")
		oe := oldByID[id]
		if oe == nil {
			continue
		}
		if r, _ := getS(oe, "render"); r != "baked" {
			continue // switched back to the imported look on purpose
		}
		if isPureMove(oe, ne, origins) {
			continue
		}
		ne.Set("render", "live")
		notes = append(notes, Note{Code: "baked_to_live", Element: id,
			Message: noteMsg(id).String(), Msg: noteMsg(id)})
	}
	return notes
}

func noteMsg(id string) i18n.Msg {
	return i18n.M("Pliego now draws “%s” itself, because it was changed in a way FotoLibro's picture cannot show.", id)
}

// newNote returns a note whose message is the English format en.
func newNote(code, element, family, en string, args ...any) Note {
	m := i18n.M(en, args...)
	return Note{Code: code, Element: element, Family: family, Message: m.String(), Msg: m}
}

// In returns the note in lang.
func (n Note) In(lang string) Note {
	if !n.Msg.IsZero() {
		n.Message = n.Msg.In(lang)
	}
	return n
}

// In returns the result with its notes and problems in lang.
func (r *SpreadResult) In(lang string) *SpreadResult {
	if r == nil || lang != i18n.CA {
		return r
	}
	c := *r
	c.Notes = make([]Note, len(r.Notes))
	for i, n := range r.Notes {
		c.Notes[i] = n.In(lang)
	}
	c.Problems = model.Localize(lang, r.Problems)
	return &c
}
