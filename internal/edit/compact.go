package edit

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"pliego/internal/model"
	"pliego/internal/yamlio"
)

// Compaction (editor.md §4.5.2): canonical normalized values → the YAML the
// importer would write. Defaults are omitted, colours are short and quoted,
// numbers are in their shortest form, small maps and lists flow.

// pair is one key: value of a mapping.
type pair struct {
	key string
	val *yaml.Node
}

// compactor knows the book defaults that decide what is omitted.
type compactor struct {
	font       string
	size       float64
	color      string // "#rrggbbaa"
	background string // "#rrggbbaa"
}

func newCompactor(b *model.Book) *compactor {
	if b == nil {
		return &compactor{font: "Arial", size: 12, color: "#000000ff", background: "#ffffffff"}
	}
	return &compactor{font: b.Defaults.Font, size: yamlio.RoundTo(b.Defaults.Size, 2),
		color: b.Defaults.Color, background: b.Defaults.Background}
}

// shortColour writes "#rrggbb" when the colour is opaque.
func shortColour(c string) string {
	if len(c) == 9 && strings.HasSuffix(c, "ff") {
		return c[:7]
	}
	return c
}

func colourNode(c string) *yaml.Node { return yamlio.Quoted(shortColour(c)) }

// generic converts a carried value (unknown and x- keys, x- items) to a node.
// Small maps and lists of scalars flow.
func generic(v any) *yaml.Node {
	switch x := v.(type) {
	case *OMap:
		m := yamlio.Map()
		if x.Len() <= 8 && allScalars(x) {
			m = yamlio.FlowMap()
		}
		for _, k := range x.Keys() {
			c, _ := x.Get(k)
			yamlio.Set(m, k, generic(c))
		}
		return m
	case []any:
		s := yamlio.Seq()
		flow := true
		for _, c := range x {
			if !isScalar(c) {
				flow = false
			}
		}
		if flow {
			s.Style = yaml.FlowStyle
		}
		for _, c := range x {
			yamlio.Append(s, generic(c))
		}
		return s
	case string:
		return yamlio.Str(x)
	case bool:
		return yamlio.Bool(x)
	case nil:
		return yamlio.Null()
	case json.Number:
		return generic(plainNumber(x))
	case int64:
		return yamlio.Int(x)
	case int:
		return yamlio.Int(int64(x))
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			return &yaml.Node{Kind: yaml.ScalarNode, Value: strconv.FormatFloat(x, 'f', -1, 64)}
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: strconv.FormatFloat(x, 'g', -1, 64)}
	}
	return yamlio.Null()
}

func isScalar(v any) bool {
	switch v.(type) {
	case *OMap, []any:
		return false
	}
	return true
}

func allScalars(m *OMap) bool {
	for _, k := range m.Keys() {
		c, _ := m.Get(k)
		if !isScalar(c) {
			return false
		}
	}
	return true
}

// addExtra appends the keys of o that are not in known, in order.
func addExtra(m *yaml.Node, o *OMap, known map[string]bool) {
	for _, k := range o.Keys() {
		if known[k] {
			continue
		}
		yamlio.Set(m, k, generic(get(o, k)))
	}
}

func hasExtra(o *OMap, known map[string]bool) bool {
	for _, k := range o.Keys() {
		if !known[k] {
			return true
		}
	}
	return false
}

func nums(a []any, decimals int) *yaml.Node {
	s := yamlio.FlowSeq()
	for _, c := range a {
		f, _ := num(c)
		yamlio.Append(s, yamlio.Num(f, decimals))
	}
	return s
}

// fillNode writes a normalized Fill (format §5.6).
func fillNode(f *OMap) *yaml.Node {
	kind, _ := getS(f, "kind")
	switch kind {
	case "image":
		m := yamlio.FlowMap()
		img, _ := getS(f, "image")
		fit, _ := getS(f, "fit")
		if fit == "tile" {
			yamlio.Set(m, "pattern", yamlio.Str(img))
		} else {
			yamlio.Set(m, "image", yamlio.Str(img))
			if fit != "fill" && fit != "" {
				yamlio.Set(m, "fit", yamlio.Str(fit))
			}
		}
		if t, ok := num(get(f, "tile")); ok {
			yamlio.Set(m, "tile", yamlio.MM(t))
		}
		if z := getF(f, "zoom"); has(f, "zoom") && z != 1 {
			yamlio.Set(m, "zoom", yamlio.Num(z, 4))
		}
		if fo := getA(f, "focus"); len(fo) == 2 && !equal(fo, []any{0.5, 0.5}) {
			yamlio.Set(m, "focus", nums(fo, 4))
		}
		addExtra(m, f, knownFill)
		return m
	case "gradient":
		m := yamlio.FlowMap()
		stops := getA(f, "stops")
		even := true
		for i, s := range stops {
			a, _ := s.([]any)
			if len(a) != 2 {
				continue
			}
			want := 0.0
			if len(stops) > 1 {
				want = float64(i) / float64(len(stops)-1)
			}
			p, _ := num(a[0])
			if math.Abs(p-model.Round6(want)) > 1e-9 && math.Abs(p-yamlio.RoundTo(want, 4)) > 1e-9 {
				even = false
			}
		}
		seq := yamlio.FlowSeq()
		for _, s := range stops {
			a, _ := s.([]any)
			if len(a) != 2 {
				continue
			}
			c, _ := a[1].(string)
			if even {
				yamlio.Append(seq, colourNode(c))
			} else {
				p, _ := num(a[0])
				yamlio.Append(seq, yamlio.FlowSeq(yamlio.Num(p, 4), colourNode(c)))
			}
		}
		yamlio.Set(m, "gradient", seq)
		if a := getF(f, "angle"); has(f, "angle") && a != 180 {
			yamlio.Set(m, "angle", yamlio.Num(a, 3))
		}
		if getB(f, "radial") {
			yamlio.Set(m, "radial", yamlio.Bool(true))
		}
		addExtra(m, f, knownFill)
		return m
	default:
		c, _ := getS(f, "color")
		if !hasExtra(f, knownFill) {
			return colourNode(c)
		}
		m := yamlio.FlowMap()
		yamlio.Set(m, "color", colourNode(c))
		addExtra(m, f, knownFill)
		return m
	}
}

// isDefaultColourFill: a plain colour fill of colour c with no extra keys.
func isDefaultColourFill(f *OMap, c string) bool {
	if f == nil {
		return true
	}
	kind, _ := getS(f, "kind")
	col, _ := getS(f, "color")
	return kind == "color" && col == c && !hasExtra(f, knownFill)
}

func borderNode(b *OMap) *yaml.Node {
	m := yamlio.FlowMap()
	yamlio.Set(m, "width", yamlio.MM(getF(b, "width")))
	c, _ := getS(b, "color")
	yamlio.Set(m, "color", colourNode(c))
	addExtra(m, b, knownBorder)
	return m
}

// ------------------------------------------------------------ spread root

// spreadPairs returns the YAML pairs of a spread root key (nil = omitted).
func (c *compactor) spreadPairs(s *OMap, key string) []pair {
	switch key {
	case "type":
		t, _ := getS(s, "type")
		return []pair{{"type", yamlio.Str(t)}}
	case "label":
		if l, ok := getS(s, "label"); ok {
			return []pair{{"label", yamlio.Str(l)}}
		}
		return nil
	case "background":
		bg := getM(s, "background")
		if bg == nil {
			return nil
		}
		if mode, _ := getS(bg, "mode"); mode == "split" {
			m := yamlio.Map()
			var first string
			for _, k := range bg.Keys() {
				if k == "mode" || !knownBackground[k] {
					continue
				}
				if first == "" {
					first = k
				}
				f := getM(bg, k)
				if isDefaultColourFill(f, c.background) {
					continue
				}
				yamlio.Set(m, k, fillNode(f))
			}
			if len(m.Content) == 0 && first != "" {
				// Every part has the default: one explicit part keeps it split.
				yamlio.Set(m, first, fillNode(getM(bg, first)))
			}
			addExtra(m, bg, knownBackground)
			return []pair{{"background", m}}
		}
		f := getM(bg, "fill")
		if isDefaultColourFill(f, c.background) {
			return nil
		}
		return []pair{{"background", fillNode(f)}}
	case "page_numbers":
		pn := getM(s, "page_numbers")
		if pn == nil {
			return nil
		}
		m := yamlio.FlowMap()
		if !getB(pn, "left") {
			yamlio.Set(m, "left", yamlio.Bool(false))
		}
		if !getB(pn, "right") {
			yamlio.Set(m, "right", yamlio.Bool(false))
		}
		addExtra(m, pn, knownToggle)
		if len(m.Content) == 0 {
			return nil
		}
		return []pair{{"page_numbers", m}}
	case "elements":
		return nil // built by the applier
	}
	if v, ok := s.Get(key); ok {
		return []pair{{key, generic(v)}}
	}
	return nil
}

// ------------------------------------------------------------- elements

// textGroupKeys are the YAML keys regenerated together for a text box.
var textGroupKeys = []string{"text", "font", "size", "color", "bold", "italic", "underline", "strike", "highlight", "letter_spacing", "align", "space_before", "space_after"}

// elementKeyOrder is the canonical YAML key order of an element (format §10),
// with the text group expanded.
func elementKeyOrder(typ string) []string {
	head := []string{"type", "id", "name", "on", "x", "y", "w", "h", "rotation", "opacity"}
	tail := []string{"border", "shadow", "locked", "hidden", "render", "baked"}
	var kind []string
	switch typ {
	case "photo":
		kind = kindElementKeys["photo"]
	case "image":
		kind = kindElementKeys["image"]
	case "text":
		kind = append(append([]string{}, textGroupKeys...), "line_height", "valign", "padding", "fill", "overflow")
	case "shape":
		kind = kindElementKeys["shape"]
	}
	return append(append(append([]string{}, head...), kind...), tail...)
}

// elementGroups lists the groups of a core element in canonical order. Each
// group is named by its normalized field; "text" stands for textGroupKeys.
func elementGroups(typ string) []string {
	out := []string{"type", "id", "name", "on", "x", "y", "w", "h", "rotation", "opacity"}
	out = append(out, kindElementKeys[typ]...)
	return append(out, "border", "shadow", "locked", "hidden", "render", "baked")
}

// groupYAMLKeys returns the YAML keys of a group.
func groupYAMLKeys(group string) []string {
	if group == "text" {
		return textGroupKeys
	}
	return []string{group}
}

// elementPairs returns the YAML pairs of one group of a canonical core element.
func (c *compactor) elementPairs(e *OMap, typ, group string) []pair {
	one := func(n *yaml.Node) []pair { return []pair{{group, n}} }
	v, present := e.Get(group)
	switch group {
	case "type", "id":
		s, _ := v.(string)
		return one(yamlio.Str(s))
	case "name", "on", "src", "mask", "overlay":
		if s, ok := v.(string); ok {
			return one(yamlio.Str(s))
		}
		return nil
	case "x", "y", "w", "h":
		f, _ := num(v)
		return one(yamlio.MM(f))
	case "rotation":
		if f, _ := num(v); f != 0 {
			return one(yamlio.Num(f, 3))
		}
		return nil
	case "opacity":
		if f, ok := num(v); ok && f != 1 {
			return one(yamlio.Num(f, 4))
		}
		return nil
	case "zoom":
		if f, ok := num(v); ok && f != 1 {
			return one(yamlio.Num(f, 4))
		}
		return nil
	case "fit":
		def := "fill"
		if typ == "image" {
			def = "contain"
		}
		if s, ok := v.(string); ok && s != def {
			return one(yamlio.Str(s))
		}
		return nil
	case "focus":
		if a, ok := v.([]any); ok && len(a) == 2 && !equal(a, []any{0.5, 0.5}) {
			return one(nums(a, 4))
		}
		return nil
	case "turn":
		if f, _ := num(v); f != 0 {
			return one(yamlio.Int(int64(f)))
		}
		return nil
	case "flip", "valign", "overflow", "effect", "shape", "render":
		def := map[string]string{"valign": "top", "overflow": "visible", "effect": "none", "shape": "rect", "render": "live"}[group]
		if s, ok := v.(string); ok && s != def {
			return one(yamlio.Str(s))
		}
		return nil
	case "adjust":
		a, _ := v.(*OMap)
		if a == nil {
			return nil
		}
		m := yamlio.FlowMap()
		for _, k := range a.Keys() {
			if !knownAdjust[k] {
				continue
			}
			if f := getF(a, k); f != 0 {
				yamlio.Set(m, k, yamlio.Num(f, 3))
			}
		}
		addExtra(m, a, knownAdjust)
		if len(m.Content) == 0 {
			return nil
		}
		return one(m)
	case "redeye":
		a, _ := v.([]any)
		if len(a) == 0 {
			return nil
		}
		s := yamlio.FlowSeq()
		for _, r := range a {
			ra, _ := r.([]any)
			yamlio.Append(s, nums(ra, 4))
		}
		return one(s)
	case "mask_invert", "locked", "hidden":
		if b, _ := v.(bool); b {
			return one(yamlio.Bool(true))
		}
		return nil
	case "fill":
		if typ == "shape" {
			f, _ := v.(*OMap)
			if f == nil || isDefaultColourFill(f, "#000000ff") {
				return nil
			}
			return one(fillNode(f))
		}
		if s, ok := v.(string); ok {
			return one(colourNode(s))
		}
		return nil
	case "line_height":
		if f, ok := num(v); ok {
			return one(yamlio.Num(f, 4))
		}
		return nil
	case "padding":
		a, _ := v.([]any)
		if len(a) != 4 {
			return nil
		}
		f := make([]float64, 4)
		for i := range a {
			f[i], _ = num(a[i])
		}
		if f[0] == f[1] && f[1] == f[2] && f[2] == f[3] {
			if f[0] == 0 {
				return nil
			}
			return one(yamlio.MM(f[0]))
		}
		return one(nums(a, 3))
	case "radius":
		if f, _ := num(v); f != 0 {
			return one(yamlio.MM(f))
		}
		return nil
	case "border", "stroke":
		b, _ := v.(*OMap)
		if b == nil {
			return nil
		}
		return one(borderNode(b))
	case "shadow":
		s, _ := v.(*OMap)
		if s == nil {
			return nil
		}
		m := yamlio.FlowMap()
		yamlio.Set(m, "x", yamlio.MM(getF(s, "x")))
		yamlio.Set(m, "y", yamlio.MM(getF(s, "y")))
		yamlio.Set(m, "blur", yamlio.MM(getF(s, "blur")))
		col, _ := getS(s, "color")
		yamlio.Set(m, "color", colourNode(col))
		addExtra(m, s, knownShadow)
		return one(m)
	case "caption":
		cp, _ := v.(*OMap)
		if cp == nil {
			return nil
		}
		m := yamlio.FlowMap()
		if s, _ := getS(cp, "text"); s != "" {
			yamlio.Set(m, "text", yamlio.Str(s))
		}
		if s, _ := getS(cp, "font"); s != "" {
			yamlio.Set(m, "font", yamlio.Str(s))
		}
		yamlio.Set(m, "size", yamlio.Num(getF(cp, "size"), 2))
		col, _ := getS(cp, "color")
		yamlio.Set(m, "color", colourNode(col))
		if s, _ := getS(cp, "align"); s != "" && s != "center" {
			yamlio.Set(m, "align", yamlio.Str(s))
		}
		if a, _ := cp.Get("box"); a != nil {
			if l, ok := a.([]any); ok && len(l) == 4 {
				yamlio.Set(m, "box", nums(l, 4))
			}
		}
		addExtra(m, cp, knownCaption)
		return one(m)
	case "baked":
		b, _ := v.(*OMap)
		if b == nil {
			return nil
		}
		m := yamlio.FlowMap()
		f, _ := getS(b, "file")
		yamlio.Set(m, "file", yamlio.Str(f))
		yamlio.Set(m, "bbox", nums(getA(b, "bbox"), 3))
		addExtra(m, b, knownBaked)
		return one(m)
	case "text":
		return c.textPairs(getA(e, "text"))
	}
	if present {
		return one(generic(v))
	}
	return nil
}

// extPairs returns the YAML pair of one key of an x- item (written as is,
// numbers of geometry keys rounded).
func extPairs(e *OMap, key string) []pair {
	v, ok := e.Get(key)
	if !ok {
		return nil
	}
	switch key {
	case "x", "y", "w", "h":
		if f, ok := num(v); ok {
			return []pair{{key, yamlio.MM(f)}}
		}
	case "rotation":
		if f, ok := num(v); ok {
			return []pair{{key, yamlio.Num(f, 3)}}
		}
	case "opacity":
		if f, ok := num(v); ok {
			return []pair{{key, yamlio.Num(f, 4)}}
		}
	case "baked":
		if b, ok := v.(*OMap); ok {
			m := yamlio.FlowMap()
			for _, k := range b.Keys() {
				if k == "bbox" {
					yamlio.Set(m, k, nums(getA(b, "bbox"), 3))
				} else {
					yamlio.Set(m, k, generic(get(b, k)))
				}
			}
			return []pair{{key, m}}
		}
	}
	return []pair{{key, generic(v)}}
}

// newElementNode builds a whole element node in canonical order.
func (c *compactor) newElementNode(e *OMap) *yaml.Node {
	m := yamlio.Map()
	typ, _ := getS(e, "type")
	if !isCore(typ) {
		for _, k := range e.Keys() {
			for _, p := range extPairs(e, k) {
				yamlio.Set(m, p.key, p.val)
			}
		}
		return m
	}
	for _, g := range elementGroups(typ) {
		for _, p := range c.elementPairs(e, typ, g) {
			yamlio.Set(m, p.key, p.val)
		}
	}
	addExtra(m, e, knownElement(typ))
	return m
}
