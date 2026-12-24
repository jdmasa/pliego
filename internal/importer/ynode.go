package importer

import (
	"gopkg.in/yaml.v3"

	"pliego/internal/yamlio"
)

// Small helpers that build yaml.Node trees for the canonical writer
// (yamlio.Encode, format §10). They are thin names for the shared builders
// in yamlio/build.go, which the editor's save pipeline (internal/edit) uses
// too, so imported and edited files are written the same way.

func ymap() *yaml.Node                        { return yamlio.Map() }
func yflowMap() *yaml.Node                    { return yamlio.FlowMap() }
func yseq() *yaml.Node                        { return yamlio.Seq() }
func yflowSeq(items ...*yaml.Node) *yaml.Node { return yamlio.FlowSeq(items...) }

// yset appends key: value to a mapping node (nil values are skipped).
func yset(m *yaml.Node, key string, v *yaml.Node) *yaml.Node { return yamlio.Set(m, key, v) }

// yget returns the value of the first occurrence of a key in a mapping node.
func yget(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func yappend(s *yaml.Node, v ...*yaml.Node) *yaml.Node { return yamlio.Append(s, v...) }

// ystr is a string scalar. yaml.v3 quotes it when a plain scalar would be read
// back as another type ("yes", "0x10", "012", "1.0").
func ystr(s string) *yaml.Node { return yamlio.Str(s) }

// yquoted is a double-quoted string (hex colours, flags).
func yquoted(s string) *yaml.Node { return yamlio.Quoted(s) }

// yliteral is a literal block scalar (|) when the text allows it.
func yliteral(s string) *yaml.Node { return yamlio.Literal(s) }

func ybool(b bool) *yaml.Node { return yamlio.Bool(b) }

func yint(i int64) *yaml.Node { return yamlio.Int(i) }

// ynum is a number rounded to `decimals` places in its shortest form (12, 15.4, -3).
func ynum(f float64, decimals int) *yaml.Node { return yamlio.Num(f, decimals) }

// ymm is a length in mm (0.001 precision, format §2).
func ymm(f float64) *yaml.Node { return yamlio.MM(f) }

func fmtNum(f float64, decimals int) string { return yamlio.FmtNum(f, decimals) }

func roundTo(f float64, decimals int) float64 { return yamlio.RoundTo(f, decimals) }

// ycomment sets a line comment on a node.
func ycomment(n *yaml.Node, c string) *yaml.Node {
	n.LineComment = c
	return n
}
