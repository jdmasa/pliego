package edit

import (
	"encoding/json"
	"math"
	"strings"

	"pliego/internal/model"
	"pliego/internal/yamlio"
)

// Canonical values (editor.md §4.2): numbers are rounded by key, rotation is
// normalised, colours become "#rrggbbaa" lowercase, -0 becomes 0 and every
// number is a float64. Both the file side and the input side are
// canonicalised before they are compared or written, so what is written is
// exactly what is compared afterwards. Values under x- keys are left as
// they are (only their numbers become float64 or int64).

var decimalsByKey = map[string]int{
	// lengths (mm) and angles (degrees): 0.001
	"x": 3, "y": 3, "w": 3, "h": 3, "padding": 3, "radius": 3, "width": 3, "height": 3, "blur": 3,
	"left": 3, "right": 3, "first": 3, "tile": 3, "bbox": 3, "rotation": 3, "angle": 3,
	"bleed": 3, "safe": 3, "offset": 3, "base": 3, "per_page": 3,
	// relative values: 4 decimals
	"zoom": 4, "focus": 4, "opacity": 4, "redeye": 4, "line_height": 4,
	// points: 2 decimals
	"size": 2, "letter_spacing": 2, "space_before": 2, "space_after": 2,
}

// colourKeys hold colours wherever they appear (fill: the colour of a photo
// or text box; a Fill object is handled through its "color" key).
var colourKeys = map[string]bool{"color": true, "background": true, "highlight": true, "fill": true}

// canonical returns a canonical copy of v.
func canonical(v any) any { return canon(v, "", "") }

func canon(v any, key, parent string) any {
	switch x := v.(type) {
	case *OMap:
		out := yamlio.NewOMap()
		for _, k := range x.Keys() {
			c, _ := x.Get(k)
			if strings.HasPrefix(k, "x-") {
				out.Set(k, plainValues(c))
				continue
			}
			out.Set(k, canon(c, k, key))
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, c := range x {
			if key == "stops" {
				out[i] = canonStop(c)
				continue
			}
			out[i] = canon(c, key, parent)
		}
		return out
	case string:
		if colourKeys[key] || parent == "stops" {
			if c, err := model.ParseColor(x); err == nil {
				return c
			}
		}
		return x
	}
	f, ok := num(v)
	if !ok {
		return v
	}
	if parent == "adjust" {
		f = yamlio.RoundTo(f, 3)
	} else if d, ok := decimalsByKey[key]; ok {
		f = yamlio.RoundTo(f, d)
	}
	if key == "rotation" && parent != "" {
		f = model.NormalizeRotation(f)
		f = yamlio.RoundTo(f, 3)
	}
	if f == 0 {
		f = 0
	}
	return f
}

// canonStop canonicalises one gradient stop [pos, colour].
func canonStop(v any) any {
	a, ok := v.([]any)
	if !ok || len(a) != 2 {
		return canon(v, "", "")
	}
	out := []any{a[0], a[1]}
	if f, ok := num(a[0]); ok {
		out[0] = yamlio.RoundTo(f, 4) + 0
	}
	if s, ok := a[1].(string); ok {
		if c, err := model.ParseColor(s); err == nil {
			out[1] = c
		}
	}
	return out
}

// plainValues converts json.Number to int64/float64 inside a value that is
// carried unchanged (unknown and x- keys).
func plainValues(v any) any {
	switch x := v.(type) {
	case *OMap:
		out := yamlio.NewOMap()
		for _, k := range x.Keys() {
			c, _ := x.Get(k)
			out.Set(k, plainValues(c))
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, c := range x {
			out[i] = plainValues(c)
		}
		return out
	case json.Number:
		return plainNumber(x)
	case float64:
		if x == 0 {
			return 0.0
		}
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil
		}
	}
	return v
}
