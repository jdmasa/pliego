package importer

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"pliego/internal/pha"
	"pliego/internal/yamlio"
)

// textPlan is a WPTools text converted to Pliego paragraphs and runs.
type textPlan struct {
	paras      []tpara
	box        TextStyle // box-level style (the most used run style)
	boxAlign   string
	badAlign   []int    // paragraph alignment codes that are not understood
	badColors  []string // colour values that could not be resolved
	badPara    []string // paragraph settings that are not understood ("LineSpacing=…")
	softBreaks bool
	plain      string
}

type tpara struct {
	align string
	runs  []trun
	style TextStyle // style of an empty paragraph (its height)
	lay   paraLayout
}

// paraLayout is the paragraph indent (mm) and spacing (pt) read from the
// WPTools paragraph style (twips: 1/1440 inch).
type paraLayout struct {
	left, right, first      float64 // mm
	spaceBefore, spaceAfter float64 // pt
}

func (l paraLayout) zero() bool { return l == paraLayout{} }

type trun struct {
	text string
	st   TextStyle
}

// fontKey is a family and face a text uses.
type fontKey struct {
	Family       string
	Bold, Italic bool
	MetricsOnly  bool // only an empty paragraph uses it (affects line height only)
}

var (
	reDivOpen = regexp.MustCompile(`(?s)<div([^>]*)>(.*?)</div>`)
	reDivCSN  = regexp.MustCompile(`\bcs=(\d+)`)
	reCNr     = regexp.MustCompile(`<c nr=(\d+)/>`)
)

// emptyParaStyles returns, per <div>, the WPTools character style that is in
// effect at its end: the div's cs=N, or the last <c nr=N/> inside it. The
// pha parser keeps only runs, so an empty paragraph's style (which sets its
// height) is read here.
func emptyParaStyles(t *pha.Text, markup string) []map[string]string {
	body := markup
	if _, after, ok := strings.Cut(markup, "</stylesheet>"); ok {
		body = after
	}
	var out []map[string]string
	for _, m := range reDivOpen.FindAllStringSubmatch(body, -1) {
		var st map[string]string
		if cs := reDivCSN.FindStringSubmatch(m[1]); cs != nil {
			n, _ := strconv.Atoi(cs[1])
			st = t.CharStyles[n]
		}
		if cs := reCNr.FindAllStringSubmatch(m[2], -1); len(cs) > 0 {
			n, _ := strconv.Atoi(cs[len(cs)-1][1])
			if s, ok := t.CharStyles[n]; ok {
				st = s
			}
		}
		out = append(out, st)
	}
	return out
}

// planText converts parsed WPTools markup.
func planText(t *pha.Text, markup string) *textPlan {
	tp := &textPlan{plain: t.PlainText}
	empties := emptyParaStyles(t, markup)
	counts := map[TextStyle]int{}
	var order []TextStyle
	alignCount := map[string]int{}
	var alignOrder []string
	for i, p := range t.Paragraphs {
		align, ok := Align(p.Alignment())
		if !ok {
			tp.badAlign = append(tp.badAlign, p.Alignment())
		}
		para := tpara{align: align}
		para.lay, tp.badPara = readParaLayout(p.Style, tp.badPara)
		for _, r := range p.Runs {
			st, ok := StyleFromRun(r.Effective)
			if !ok {
				tp.badColors = append(tp.badColors, r.Effective.Color)
			}
			if strings.Contains(r.Text, "\n") {
				tp.softBreaks = true
			}
			// Merge with the previous run when the style is the same.
			if n := len(para.runs); n > 0 && para.runs[n-1].st == st {
				para.runs[n-1].text += r.Text
			} else {
				para.runs = append(para.runs, trun{text: r.Text, st: st})
			}
			if strings.TrimSpace(r.Text) != "" {
				if counts[st] == 0 {
					order = append(order, st)
				}
				counts[st] += len([]rune(r.Text))
			}
		}
		if len(para.runs) == 0 {
			var raw map[string]string
			if i < len(empties) {
				raw = empties[i]
			}
			st, _ := StyleFromRun(pha.EffectiveStyle(t.StandardFont, raw))
			para.style = st
		}
		if len(para.runs) > 0 || len(t.Paragraphs) == 1 {
			if alignCount[align] == 0 {
				alignOrder = append(alignOrder, align)
			}
			alignCount[align]++
		}
		tp.paras = append(tp.paras, para)
	}
	// Box style: the style with the most characters (first wins a tie).
	best := -1
	for _, st := range order {
		if counts[st] > best {
			best, tp.box = counts[st], st
		}
	}
	if best < 0 {
		for _, p := range tp.paras {
			if len(p.runs) == 0 {
				tp.box = p.style
				break
			}
		}
	}
	tp.boxAlign = "left"
	best = -1
	for _, a := range alignOrder {
		if alignCount[a] > best {
			best, tp.boxAlign = alignCount[a], a
		}
	}
	return tp
}

// twipsMM converts WPTools twips (1/1440 inch) to mm.
const twipsMM = 25.4 / 1440

// readParaLayout reads the WPTools paragraph settings Pliego can represent
// (IndentLeft/Right/First, SpaceBefore/After) and lists the others, which make
// the importer use FotoLibro's picture of the text. Alignment is read by
// pha.Paragraph.Alignment; ParID is an internal id with no visible effect.
func readParaLayout(st map[string]string, bad []string) (paraLayout, []string) {
	var l paraLayout
	keys := make([]string, 0, len(st))
	for k := range st {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := st[k]
		n, err := strconv.Atoi(strings.TrimSpace(v))
		num := float64(n)
		switch {
		case k == "Alignment" || k == "ParID":
		case err != nil && (k == "IndentLeft" || k == "IndentRight" || k == "IndentFirst" || k == "SpaceBefore" || k == "SpaceAfter"):
			bad = append(bad, k+"="+v)
		case k == "IndentLeft":
			l.left = num * twipsMM
		case k == "IndentRight":
			l.right = num * twipsMM
		case k == "IndentFirst":
			l.first = num * twipsMM
		case k == "SpaceBefore":
			l.spaceBefore = num / 20
		case k == "SpaceAfter":
			l.spaceAfter = num / 20
		default:
			bad = append(bad, k+"="+v)
		}
	}
	return l, bad
}

// fonts lists the families and faces the text uses.
func (tp *textPlan) fonts() []fontKey {
	seen := map[fontKey]bool{}
	var out []fontKey
	add := func(st TextStyle, metricsOnly bool) {
		fam := st.Font
		if fam == "" {
			fam = tp.box.Font
		}
		if fam == "" {
			return
		}
		k := fontKey{Family: fam, Bold: st.Bold, Italic: st.Italic}
		if seen[k] {
			return
		}
		mk := k
		mk.MetricsOnly = true
		if metricsOnly {
			if seen[mk] {
				return
			}
			seen[mk] = true
			out = append(out, mk)
			return
		}
		seen[k] = true
		// Upgrade an earlier metrics-only entry.
		for i := range out {
			if out[i] == mk {
				out[i] = k
				return
			}
		}
		out = append(out, k)
	}
	for _, p := range tp.paras {
		for _, r := range p.runs {
			if strings.TrimSpace(r.text) != "" {
				add(r.st, false)
			}
		}
	}
	for _, p := range tp.paras {
		if len(p.runs) == 0 {
			add(p.style, true)
		}
	}
	return out
}

// styleKeys writes the keys of st that differ from base into m.
func styleKeys(m *yaml.Node, st, base TextStyle, full bool) {
	if st.Font != "" && (full || st.Font != base.Font) {
		yset(m, "font", ystr(st.Font))
	}
	if st.Size > 0 && (full || st.Size != base.Size) {
		yset(m, "size", ynum(st.Size, 2))
	}
	if st.Color != "" && (full && st.Color != "#000000" || !full && st.Color != base.Color) {
		yset(m, "color", yquoted(st.Color))
	}
	b := func(k string, v, bv bool) {
		if full && v || !full && v != bv {
			yset(m, k, ybool(v))
		}
	}
	b("bold", st.Bold, base.Bold)
	b("italic", st.Italic, base.Italic)
	b("underline", st.Underline, base.Underline)
	b("strike", st.Strike, base.Strike)
}

// simple reports whether the text fits the simple form (one style, one
// alignment, no line breaks inside paragraphs, no indents or spacing).
func (tp *textPlan) simple() bool {
	if tp.softBreaks {
		return false
	}
	for _, p := range tp.paras {
		if p.align != tp.boxAlign && len(p.runs) > 0 {
			return false
		}
		if !p.lay.zero() {
			return false
		}
		for _, r := range p.runs {
			if r.st != tp.box {
				return false
			}
		}
		if len(p.runs) == 0 && p.style != tp.box && !(p.style.Font == "" && p.style.Size == 0) {
			return false
		}
	}
	return true
}

// writeText adds text, the box style keys and align to an element node.
func (tp *textPlan) writeText(m *yaml.Node) {
	var text *yaml.Node
	if tp.simple() {
		lines := make([]string, len(tp.paras))
		for i, p := range tp.paras {
			for _, r := range p.runs {
				lines[i] += r.text
			}
		}
		if len(lines) == 1 {
			text = ystr(lines[0])
		} else if n := yliteral(strings.Join(lines, "\n") + "\n"); simpleRoundTrips(n, lines) {
			// A literal block: the trailing newline is part of the block
			// syntax, so "A\n" (paragraphs "A" and "") survives a reload.
			text = n
		}
		// Otherwise the YAML writer cannot keep these lines in a literal
		// block (a leading empty paragraph, a line ending in a space): use
		// the list form, one string per paragraph.
	}
	if text == nil {
		text = yseq()
		for _, p := range tp.paras {
			yappend(text, tp.paraNode(p))
		}
	}
	yset(m, "text", text)
	styleKeys(m, tp.box, TextStyle{}, true)
	if tp.boxAlign != "left" {
		yset(m, "align", ystr(tp.boxAlign))
	}
}

// simpleRoundTrips reports whether the simple-form scalar n, written by the
// canonical YAML writer and read back by the model (format §5.4: a literal or
// folded block loses its final newline, then splits at "\n"), gives exactly
// the paragraphs lines. yaml.v3 silently changes some literal blocks: it drops
// a leading empty line ("|2") and turns blocks with trailing spaces into
// double-quoted strings, which keep the final "\n" as an extra paragraph.
func simpleRoundTrips(n *yaml.Node, lines []string) bool {
	data, err := yamlio.Encode(yset(ymap(), "text", n))
	if err != nil {
		return false
	}
	root, err := yamlio.Parse(data)
	if err != nil {
		return false
	}
	v := yget(root, "text")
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

// layKeys writes a paragraph's indent and spacing.
func layKeys(m *yaml.Node, l paraLayout) {
	if l.left != 0 || l.right != 0 || l.first != 0 {
		in := yflowMap()
		if l.left != 0 {
			yset(in, "left", ymm(l.left))
		}
		if l.right != 0 {
			yset(in, "right", ymm(l.right))
		}
		if l.first != 0 {
			yset(in, "first", ymm(l.first))
		}
		yset(m, "indent", in)
	}
	if l.spaceBefore != 0 {
		yset(m, "space_before", ynum(l.spaceBefore, 2))
	}
	if l.spaceAfter != 0 {
		yset(m, "space_after", ynum(l.spaceAfter, 2))
	}
}

func (tp *textPlan) paraNode(p tpara) *yaml.Node {
	if len(p.runs) == 0 {
		// An empty paragraph only takes vertical space: its alignment does
		// not matter, its style sets its height.
		m := yflowMap()
		if p.style.Font != "" || p.style.Size > 0 {
			styleKeys(m, p.style, tp.box, false)
		}
		layKeys(m, p.lay)
		if len(m.Content) == 0 {
			return ystr("")
		}
		return m
	}
	same := p.align == tp.boxAlign && p.lay.zero()
	for _, r := range p.runs {
		if r.st != tp.box {
			same = false
		}
	}
	if same {
		var s string
		for _, r := range p.runs {
			s += r.text
		}
		return ystr(s)
	}
	m := ymap()
	if p.align != tp.boxAlign {
		yset(m, "align", ystr(p.align))
	}
	layKeys(m, p.lay)
	runs := yseq()
	for _, r := range p.runs {
		if r.st == tp.box {
			yappend(runs, ystr(r.text))
			continue
		}
		rm := yflowMap()
		yset(rm, "text", ystr(r.text))
		styleKeys(rm, r.st, tp.box, false)
		yappend(runs, rm)
	}
	yset(m, "runs", runs)
	return m
}
