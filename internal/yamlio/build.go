package yamlio

import (
	"math"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Helpers that build yaml.Node trees for the canonical writer (Encode,
// format §10): callers leave defaults out, numbers use their shortest form,
// hex colours and strings YAML could misread are quoted, small maps and lists
// use flow style. Shared by the importer and the editor's save pipeline
// (internal/edit), so both write the same text.

// Map is an empty block mapping.
func Map() *yaml.Node { return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"} }

// FlowMap is an empty flow mapping ({a: 1}).
func FlowMap() *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle}
}

// Seq is an empty block sequence.
func Seq() *yaml.Node { return &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"} }

// FlowSeq is a flow sequence ([a, b]) of items.
func FlowSeq(items ...*yaml.Node) *yaml.Node {
	return &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle, Content: items}
}

// Set appends key: value to a mapping node (nil values are skipped).
func Set(m *yaml.Node, key string, v *yaml.Node) *yaml.Node {
	if v == nil {
		return m
	}
	// Keys are plain: yaml.v3 reads `on:` and `y:` as strings (YAML 1.2).
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, v)
	return m
}

// Get returns the value of a key in a mapping node (the last one when the key
// is repeated, as the reader does), or nil.
func Get(m *yaml.Node, key string) *yaml.Node {
	if m == nil {
		return nil
	}
	var out *yaml.Node
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			out = m.Content[i+1]
		}
	}
	return out
}

// Append appends items to a sequence node.
func Append(s *yaml.Node, v ...*yaml.Node) *yaml.Node {
	s.Content = append(s.Content, v...)
	return s
}

// Str is a string scalar, double-quoted when a plain scalar would be read
// back as another type ("yes", "0x10", "012", "1.0", "#…").
func Str(s string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
	if NeedsQuotes(s) {
		n.Style = yaml.DoubleQuotedStyle
	}
	return n
}

// NeedsQuotes reports whether a string must be quoted to stay a string.
func NeedsQuotes(s string) bool {
	if s == "" {
		return true
	}
	switch strings.ToLower(s) {
	case "yes", "no", "on", "off", "y", "n", "true", "false", "null", "~":
		return true
	}
	if strings.HasPrefix(s, "#") || strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		return true
	}
	if _, err := strconv.ParseFloat(s, 64); err == nil {
		return true
	}
	return false
}

// Quoted is a double-quoted string (hex colours, flags).
func Quoted(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s, Style: yaml.DoubleQuotedStyle}
}

// Literal is a literal block scalar (|) when the text has line breaks.
func Literal(s string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
	if strings.Contains(s, "\n") {
		n.Style = yaml.LiteralStyle
	}
	return n
}

// Bool is true or false.
func Bool(b bool) *yaml.Node {
	v := "false"
	if b {
		v = "true"
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: v}
}

// Int is an integer scalar.
func Int(i int64) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.FormatInt(i, 10)}
}

// Null is an explicit null.
func Null() *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"} }

// Num is a number rounded to `decimals` places in its shortest form (12, 15.4, -3).
func Num(f float64, decimals int) *yaml.Node {
	// No explicit tag: "12" must not be written as "!!float 12".
	return &yaml.Node{Kind: yaml.ScalarNode, Value: FmtNum(f, decimals)}
}

// MM is a length in mm (0.001 precision, format §2).
func MM(f float64) *yaml.Node { return Num(f, 3) }

// FmtNum formats a number rounded to decimals places, shortest form, no "-0".
func FmtNum(f float64, decimals int) string {
	f = RoundTo(f, decimals)
	if f == 0 {
		f = 0 // no "-0"
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// RoundTo rounds f to decimals places.
func RoundTo(f float64, decimals int) float64 {
	p := math.Pow(10, float64(decimals))
	return math.Round(f*p) / p
}
