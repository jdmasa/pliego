package edit

import (
	"strings"

	"gopkg.in/yaml.v3"

	"pliego/internal/yamlio"
)

// Text compaction (editor.md §4.5.1): normalized paragraphs → the simple or
// rich text form, exactly as the importer writes it (internal/importer/
// text.go: planText, simple, writeText, paraNode, styleKeys, layKeys). The
// golden test (text_test.go) checks the equivalence on every text of the
// real books and of testdata.

type tStyle struct {
	font                            string
	size                            float64
	color                           string
	bold, italic, underline, strike bool
	highlight                       *string
	ls                              float64
}

func (a tStyle) eq(b tStyle) bool {
	if (a.highlight == nil) != (b.highlight == nil) || (a.highlight != nil && *a.highlight != *b.highlight) {
		return false
	}
	a.highlight, b.highlight = nil, nil
	return a == b
}

type tRun struct {
	text  string
	st    tStyle
	extra *OMap
}

type tPara struct {
	align       string
	list        *string
	sb, sa      float64
	indent      [3]float64
	indentExtra *OMap
	st          tStyle
	runs        []tRun
	extra       *OMap
}

func (p tPara) layZero() bool {
	return p.sb == 0 && p.sa == 0 && p.indent == [3]float64{} && p.indentExtra.Len() == 0
}

func readStyle(o *OMap) tStyle {
	s := tStyle{size: getF(o, "size"), ls: getF(o, "letter_spacing"),
		bold: getB(o, "bold"), italic: getB(o, "italic"), underline: getB(o, "underline"), strike: getB(o, "strike")}
	s.font, _ = getS(o, "font")
	s.color, _ = getS(o, "color")
	s.highlight = strPtr(o, "highlight")
	return s
}

func extraOf(o *OMap, known map[string]bool) *OMap {
	var out *OMap
	for _, k := range o.Keys() {
		if known[k] {
			continue
		}
		if out == nil {
			out = yamlio.NewOMap()
		}
		out.Set(k, get(o, k))
	}
	return out
}

func readParas(paras []any) []tPara {
	out := make([]tPara, 0, len(paras))
	for _, px := range paras {
		p, _ := px.(*OMap)
		if p == nil {
			continue
		}
		tp := tPara{list: strPtr(p, "list"), sb: getF(p, "space_before"), sa: getF(p, "space_after"),
			extra: extraOf(p, knownPara)}
		tp.align, _ = getS(p, "align")
		if in := getM(p, "indent"); in != nil {
			tp.indent = [3]float64{getF(in, "left"), getF(in, "right"), getF(in, "first")}
			tp.indentExtra = extraOf(in, knownIndent)
		}
		if st := getM(p, "style"); st != nil {
			tp.st = readStyle(st)
		}
		for _, rx := range getA(p, "runs") {
			r, _ := rx.(*OMap)
			if r == nil {
				continue
			}
			t, _ := getS(r, "text")
			tp.runs = append(tp.runs, tRun{text: t, st: readStyle(r), extra: extraOf(r, knownRun)})
		}
		out = append(out, tp)
	}
	return out
}

// styleKeys writes the keys of st that differ from base (full: the box
// level, where omitted keys mean the book defaults).
func (c *compactor) styleKeys(m *yaml.Node, st, base tStyle, full bool) {
	if full || st.font != base.font {
		yamlio.Set(m, "font", yamlio.Str(st.font))
	}
	if full || st.size != base.size {
		yamlio.Set(m, "size", yamlio.Num(st.size, 2))
	}
	if (full && st.color != c.color) || (!full && st.color != base.color) {
		yamlio.Set(m, "color", colourNode(st.color))
	}
	b := func(k string, v, bv bool) {
		if (full && v) || (!full && v != bv) {
			yamlio.Set(m, k, yamlio.Bool(v))
		}
	}
	b("bold", st.bold, base.bold)
	b("italic", st.italic, base.italic)
	b("underline", st.underline, base.underline)
	b("strike", st.strike, base.strike)
	hlDiff := (st.highlight == nil) != (base.highlight == nil) || (st.highlight != nil && *st.highlight != *base.highlight)
	if (full && st.highlight != nil) || (!full && hlDiff) {
		if st.highlight == nil {
			yamlio.Set(m, "highlight", yamlio.Null())
		} else {
			yamlio.Set(m, "highlight", colourNode(*st.highlight))
		}
	}
	if (full && st.ls != 0) || (!full && st.ls != base.ls) {
		yamlio.Set(m, "letter_spacing", yamlio.Num(st.ls, 2))
	}
}

func layKeys(m *yaml.Node, p tPara) {
	if p.indent != [3]float64{} || p.indentExtra.Len() > 0 {
		in := yamlio.FlowMap()
		for i, k := range []string{"left", "right", "first"} {
			if p.indent[i] != 0 {
				yamlio.Set(in, k, yamlio.MM(p.indent[i]))
			}
		}
		if p.indentExtra != nil {
			addExtra(in, p.indentExtra, nil)
		}
		yamlio.Set(m, "indent", in)
	}
	if p.sb != 0 {
		yamlio.Set(m, "space_before", yamlio.Num(p.sb, 2))
	}
	if p.sa != 0 {
		yamlio.Set(m, "space_after", yamlio.Num(p.sa, 2))
	}
}

// textPlan is the compacted form of a text.
type textPlan struct {
	paras    []tPara
	box      tStyle
	boxAlign string
}

func planParas(paras []tPara) *textPlan {
	tp := &textPlan{paras: paras, boxAlign: "left"}
	// Box style: the style with the most characters (runs that are not only
	// white space), the first one on a tie; with no characters, the style of
	// the first empty paragraph.
	type cnt struct {
		st tStyle
		n  int
	}
	var counts []cnt
	for _, p := range paras {
		for _, r := range p.runs {
			if strings.TrimSpace(r.text) == "" {
				continue
			}
			found := false
			for i := range counts {
				if counts[i].st.eq(r.st) {
					counts[i].n += len([]rune(r.text))
					found = true
					break
				}
			}
			if !found {
				counts = append(counts, cnt{r.st, len([]rune(r.text))})
			}
		}
	}
	best := -1
	for _, c := range counts {
		if c.n > best {
			best, tp.box = c.n, c.st
		}
	}
	if best < 0 {
		found := false
		for _, p := range paras {
			if len(p.runs) == 0 {
				tp.box, found = p.st, true
				break
			}
		}
		if !found && len(paras) > 0 {
			tp.box = paras[0].st
			if len(paras[0].runs) > 0 {
				tp.box = paras[0].runs[0].st
			}
		}
	}
	// Box alignment: the alignment of the most paragraphs with text.
	var order []string
	ac := map[string]int{}
	for _, p := range paras {
		if len(p.runs) > 0 || len(paras) == 1 {
			if ac[p.align] == 0 {
				order = append(order, p.align)
			}
			ac[p.align]++
		}
	}
	best = -1
	for _, a := range order {
		if ac[a] > best {
			best, tp.boxAlign = ac[a], a
		}
	}
	return tp
}

// simple reports whether the text fits the simple form.
func (tp *textPlan) simple() bool {
	for _, p := range tp.paras {
		if p.align != tp.boxAlign || !p.layZero() || p.list != nil || p.extra.Len() > 0 {
			return false
		}
		if !p.st.eq(tp.box) {
			return false
		}
		for _, r := range p.runs {
			if !r.st.eq(tp.box) || r.extra.Len() > 0 || strings.Contains(r.text, "\n") {
				return false
			}
		}
	}
	return true
}

func (c *compactor) paraNode(tp *textPlan, p tPara) *yaml.Node {
	if len(p.runs) == 0 {
		// An empty paragraph takes vertical space: its style sets its height.
		m := yamlio.FlowMap()
		if p.align != tp.boxAlign {
			yamlio.Set(m, "align", yamlio.Str(p.align))
		}
		if p.list != nil {
			yamlio.Set(m, "list", yamlio.Str(*p.list))
		}
		c.styleKeys(m, p.st, tp.box, false)
		layKeys(m, p)
		if p.extra != nil {
			addExtra(m, p.extra, nil)
		}
		if len(m.Content) == 0 {
			return yamlio.Str("")
		}
		return m
	}
	same := p.align == tp.boxAlign && p.layZero() && p.list == nil && p.extra.Len() == 0 && p.st.eq(tp.box)
	for _, r := range p.runs {
		if !r.st.eq(tp.box) || r.extra.Len() > 0 {
			same = false
		}
	}
	if same {
		var s strings.Builder
		for _, r := range p.runs {
			s.WriteString(r.text)
		}
		return textStr(s.String())
	}
	m := yamlio.Map()
	if p.align != tp.boxAlign {
		yamlio.Set(m, "align", yamlio.Str(p.align))
	}
	if p.list != nil {
		yamlio.Set(m, "list", yamlio.Str(*p.list))
	}
	layKeys(m, p)
	c.styleKeys(m, p.st, tp.box, false)
	runs := yamlio.Seq()
	for _, r := range p.runs {
		if r.st.eq(p.st) && r.extra.Len() == 0 {
			yamlio.Append(runs, textStr(r.text))
			continue
		}
		rm := yamlio.FlowMap()
		yamlio.Set(rm, "text", yamlio.Str(r.text))
		c.styleKeys(rm, r.st, p.st, false)
		if r.extra != nil {
			addExtra(rm, r.extra, nil)
		}
		yamlio.Append(runs, rm)
	}
	yamlio.Set(m, "runs", runs)
	if p.extra != nil {
		addExtra(m, p.extra, nil)
	}
	return m
}

// textPairs returns the pairs of the text group of a text box.
func (c *compactor) textPairs(paras []any) []pair {
	ps := readParas(paras)
	if len(ps) == 0 {
		return nil
	}
	tp := planParas(ps)
	var text *yaml.Node
	if tp.simple() {
		lines := make([]string, len(ps))
		for i, p := range ps {
			for _, r := range p.runs {
				lines[i] += r.text
			}
		}
		if len(lines) == 1 {
			text = yamlio.Str(lines[0])
		} else if n := yamlio.Literal(strings.Join(lines, "\n") + "\n"); simpleRoundTrips(n, lines) {
			text = n
		}
	}
	if text == nil {
		text = yamlio.Seq()
		for _, p := range ps {
			yamlio.Append(text, c.paraNode(tp, p))
		}
	}
	m := yamlio.Map()
	yamlio.Set(m, "text", text)
	c.styleKeys(m, tp.box, tStyle{}, true)
	if tp.boxAlign != "left" {
		yamlio.Set(m, "align", yamlio.Str(tp.boxAlign))
	}
	out := make([]pair, 0, len(m.Content)/2)
	for i := 0; i+1 < len(m.Content); i += 2 {
		out = append(out, pair{m.Content[i].Value, m.Content[i+1]})
	}
	return out
}

// simpleRoundTrips reports whether a literal block keeps exactly the lines
// after the writer and the reader (see importer/text.go).
func simpleRoundTrips(n *yaml.Node, lines []string) bool {
	data, err := yamlio.Encode(yamlio.Set(yamlio.Map(), "text", n))
	if err != nil {
		return false
	}
	root, err := yamlio.Parse(data)
	if err != nil {
		return false
	}
	v := yamlio.Get(root, "text")
	if v == nil || v.Kind != yaml.ScalarNode {
		return false
	}
	s := strings.ReplaceAll(v.Value, "\r\n", "\n")
	if v.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
		s = strings.TrimSuffix(s, "\n")
	}
	got := strings.Split(s, "\n")
	if len(got) != len(lines) {
		return false
	}
	for i := range got {
		if got[i] != lines[i] {
			return false
		}
	}
	return true
}

// mergeRuns canonicalises a text: adjacent runs with the same style and no
// unknown keys are one run; empty runs without unknown keys are dropped
// (the reader does the same for empty strings). Applied to both sides of a
// comparison, so "A"+"B" and "AB" are the same text.
func mergeRuns(paras []any) []any {
	for _, px := range paras {
		p, _ := px.(*OMap)
		if p == nil {
			continue
		}
		runs := getA(p, "runs")
		if runs == nil {
			continue
		}
		var out []any
		for _, rx := range runs {
			r, _ := rx.(*OMap)
			if r == nil {
				out = append(out, rx)
				continue
			}
			t, _ := getS(r, "text")
			plain := !hasExtra(r, knownRun)
			if t == "" && plain {
				continue
			}
			if n := len(out); n > 0 && plain {
				if prev, ok := out[n-1].(*OMap); ok && !hasExtra(prev, knownRun) && sameRunStyle(prev, r) {
					pt, _ := getS(prev, "text")
					merged := clone(prev).(*OMap)
					merged.Set("text", pt+t)
					out[n-1] = merged
					continue
				}
			}
			out = append(out, r)
		}
		if out == nil {
			out = []any{}
		}
		p.Set("runs", out)
	}
	return paras
}

func sameRunStyle(a, b *OMap) bool {
	for k := range knownRun {
		if k == "text" {
			continue
		}
		if !equal(get(a, k), get(b, k)) {
			return false
		}
	}
	return true
}

// textStr is yamlio.Str for a paragraph or run text inside a list. yaml.v3
// writes a multi-line string as a literal block, and a block that starts
// with an empty line (a run of only soft breaks, "\nHello") reads back
// without that line. Such strings are double-quoted instead (review F11);
// every other string keeps the importer's style.
func textStr(s string) *yaml.Node {
	n := yamlio.Str(s)
	if !strings.Contains(s, "\n") || n.Style == yaml.DoubleQuotedStyle {
		return n
	}
	data, err := yamlio.Encode(yamlio.Set(yamlio.Map(), "t", yamlio.Append(yamlio.Seq(), n)))
	if err == nil {
		if root, err := yamlio.Parse(data); err == nil {
			if v := yamlio.Get(root, "t"); v != nil && len(v.Content) == 1 && v.Content[0].Value == s {
				return n
			}
		}
	}
	n.Style = yaml.DoubleQuotedStyle
	return n
}
