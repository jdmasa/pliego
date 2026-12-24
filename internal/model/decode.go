package model

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"pliego/internal/i18n"
	"pliego/internal/yamlio"
)

// dec carries the context needed to report problems while normalizing.
type dec struct {
	file   string
	spread string
	elem   string
	probs  []Problem
}

// add reports a problem; en is an English format with a Catalan catalog
// entry (internal/i18n).
func (d *dec) add(level, code string, n *yaml.Node, en string, args ...any) {
	line := 0
	if n != nil {
		line = n.Line
	}
	d.probs = append(d.probs, Problemf(level, code, d.file, line, d.spread, d.elem, en, args...))
}

func (d *dec) errorf(n *yaml.Node, en string, args ...any) {
	d.add(LevelError, CodeInvalidValue, n, en, args...)
}

func (d *dec) warnf(n *yaml.Node, en string, args ...any) {
	d.add(LevelWarning, CodeInvalidValue, n, en, args...)
}

// kv is one key/value pair of a mapping node.
type kv struct {
	k, v *yaml.Node
}

// pairs lists the pairs of a mapping, reporting duplicate keys.
func (d *dec) pairs(n *yaml.Node) []kv {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	seen := map[string]bool{}
	var out []kv
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if seen[k.Value] {
			d.errorf(k, "duplicate key %q; the later value wins", k.Value)
			for j := range out {
				if out[j].k.Value == k.Value {
					out[j].v = v
				}
			}
			continue
		}
		seen[k.Value] = true
		out = append(out, kv{k, v})
	}
	return out
}

func isNull(n *yaml.Node) bool {
	return n == nil || (n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null")
}

var hexCommentRe = regexp.MustCompile(`^#\s*([0-9a-fA-F]{3,8})\b`)

// unquotedColor reports a null value whose comment looks like a hex colour:
// `color: #ff0000` parses as a comment (format §11).
func (d *dec) unquotedColor(k, v *yaml.Node) bool {
	if !isNull(v) || v.Value != "" {
		return false
	}
	for _, c := range []string{v.LineComment, k.LineComment} {
		if m := hexCommentRe.FindStringSubmatch(strings.TrimSpace(c)); m != nil {
			d.add(LevelWarning, CodeUnquotedColor, k, "%s: put quotes around \"#%s\" — in YAML a bare # starts a comment, so this value is empty", k.Value, m[1])
			return true
		}
	}
	return false
}

// num reads a number. ok is false (with a problem) when the node is not one.
func (d *dec) num(k, v *yaml.Node) (float64, bool) {
	if v.Kind == yaml.ScalarNode {
		switch v.ShortTag() {
		case "!!int", "!!float":
			f, err := strconv.ParseFloat(strings.ReplaceAll(v.Value, "_", ""), 64)
			if err != nil {
				var x float64
				if v.Decode(&x) == nil {
					f, err = x, nil
				}
			}
			if err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
				return f, true
			}
		}
	}
	d.errorf(v, "%s: expected a number, got %s", k.Value, describe(v))
	return 0, false
}

func (d *dec) intv(k, v *yaml.Node) (int, bool) {
	f, ok := d.num(k, v)
	if !ok {
		return 0, false
	}
	if f != math.Trunc(f) {
		d.errorf(v, "%s: expected a whole number, got %v", k.Value, f)
		return 0, false
	}
	return int(f), true
}

var yaml11Bools = map[string]bool{
	"yes": true, "no": false, "on": true, "off": false, "y": true, "n": false,
}

// boolv reads true/false. YAML 1.1 forms are rejected with a hint.
func (d *dec) boolv(k, v *yaml.Node) (bool, bool) {
	if v.Kind == yaml.ScalarNode {
		if v.ShortTag() == "!!bool" {
			var b bool
			if v.Decode(&b) == nil {
				return b, true
			}
		}
		if b, ok := yaml11Bools[strings.ToLower(v.Value)]; ok && v.Style == 0 {
			d.errorf(v, "%s: write %v instead of %q (only true/false are booleans)", k.Value, b, v.Value)
			return b, true
		}
	}
	d.errorf(v, "%s: expected true or false, got %s", k.Value, describe(v))
	return false, false
}

// str reads a scalar as a string (numbers are accepted as their text).
func (d *dec) str(k, v *yaml.Node) (string, bool) {
	if v.Kind == yaml.ScalarNode && !isNull(v) {
		return v.Value, true
	}
	d.errorf(v, "%s: expected text, got %s", k.Value, describe(v))
	return "", false
}

// optStr reads a string or null.
func (d *dec) optStr(k, v *yaml.Node) *string {
	if isNull(v) {
		return nil
	}
	s, ok := d.str(k, v)
	if !ok {
		return nil
	}
	return &s
}

// enum reads one of the allowed values.
func (d *dec) enum(k, v *yaml.Node, def string, allowed ...string) string {
	s, ok := d.str(k, v)
	if !ok {
		return def
	}
	for _, a := range allowed {
		if s == a {
			return s
		}
	}
	d.errorf(v, "%s: %q is not one of %s", k.Value, s, strings.Join(allowed, ", "))
	return def
}

// color reads a colour; ok is false when absent/invalid.
func (d *dec) color(k, v *yaml.Node) (string, bool) {
	if isNull(v) {
		d.unquotedColor(k, v)
		return "", false
	}
	s, ok := d.str(k, v)
	if !ok {
		return "", false
	}
	c, err := ParseColor(s)
	if err != nil {
		d.errorf(v, "%s: %v", k.Value, err)
		return "", false
	}
	return c, true
}

// optColor reads a colour or null.
func (d *dec) optColor(k, v *yaml.Node) *string {
	c, ok := d.color(k, v)
	if !ok {
		return nil
	}
	return &c
}

// path reads a project-relative path and validates it (format §2, §0.7).
func (d *dec) path(k, v *yaml.Node) (string, bool) {
	s, ok := d.str(k, v)
	if !ok {
		return "", false
	}
	if err := ValidRelPath(s); err != nil {
		d.errorf(v, "%s: %v", k.Value, err)
		return "", false
	}
	return s, true
}

func (d *dec) optPath(k, v *yaml.Node) *string {
	if isNull(v) {
		return nil
	}
	s, ok := d.path(k, v)
	if !ok {
		return nil
	}
	return &s
}

// numList reads a flow list of n numbers.
func (d *dec) numList(k, v *yaml.Node, n int) ([]float64, bool) {
	if v.Kind != yaml.SequenceNode || len(v.Content) != n {
		d.errorf(v, "%s: expected a list of %d numbers", k.Value, n)
		return nil, false
	}
	out := make([]float64, n)
	for i, c := range v.Content {
		f, ok := d.num(k, c)
		if !ok {
			return nil, false
		}
		out[i] = f
	}
	return out, true
}

// unknown keeps an unknown key in extra, warning unless it is an x- key.
func (d *dec) unknown(p kv, known []string, extra **OMap) {
	if *extra == nil {
		*extra = yamlio.NewOMap()
	}
	(*extra).Set(p.k.Value, yamlio.ToAny(p.v))
	if strings.HasPrefix(p.k.Value, "x-") {
		return
	}
	if s := suggest(p.k.Value, known); s != "" {
		d.add(LevelWarning, CodeUnknownKey, p.k, "unknown key %q; did you mean %q? (kept as is)", p.k.Value, s)
		return
	}
	d.add(LevelWarning, CodeUnknownKey, p.k, "unknown key %q (kept as is)", p.k.Value)
}

// describe names what a node holds, for messages (translatable).
func describe(v *yaml.Node) i18n.Msg {
	switch v.Kind {
	case yaml.MappingNode:
		return i18n.M("a mapping")
	case yaml.SequenceNode:
		return i18n.M("a list")
	}
	if isNull(v) {
		return i18n.M("nothing")
	}
	return i18n.Raw(fmt.Sprintf("%q", v.Value))
}

var synonyms = map[string]string{
	"colour": "color", "rotate": "rotation", "angle": "rotation", "alpha": "opacity",
	"image": "src", "file": "src", "path": "src", "width": "w", "height": "h",
	"left": "x", "top": "y", "font-size": "size", "font_size": "size", "fontsize": "size",
	"family": "font", "weight": "bold", "align_v": "valign", "vertical_align": "valign",
	"margin": "padding", "crop": "zoom", "background_color": "background",
}

// suggest returns the known key closest to k, or "".
func suggest(k string, known []string) string {
	lk := strings.ToLower(k)
	if s, ok := synonyms[lk]; ok {
		for _, kk := range known {
			if kk == s {
				return s
			}
		}
	}
	best, bestD := "", 3
	for _, kk := range known {
		if dd := levenshtein(lk, kk); dd < bestD {
			best, bestD = kk, dd
		}
	}
	if bestD > 2 || (bestD == 2 && len(k) <= 3) {
		return ""
	}
	return best
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			c := 1
			if ra[i-1] == rb[j-1] {
				c = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+c)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

func itoa(i int) string { return strconv.Itoa(i) }

// round6 rounds derived lengths so float noise does not leak into JSON.
func round6(x float64) float64 { return math.Round(x*1e6) / 1e6 }

// Round6 is exported for the geometry package.
func Round6(x float64) float64 { return round6(x) }
