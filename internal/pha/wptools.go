package pha

import (
	"html"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Text is parsed WPTools 6 markup (RTFBox.Data, file-format.md section 9),
// a port of pha_dump parse_wptools.
type Text struct {
	Version      int // <!WPTools_Format V=610/> (0 = absent)
	HasVersion   bool
	PageFormat   map[string]string // GlobalPageFormat wpcss (nil = absent); paperw/paperh are unreliable
	PaperWTwips  int
	PaperHTwips  int
	HasPaperW    bool
	HasPaperH    bool
	StandardFont map[string]string // nil = absent
	CharStyles   map[int]map[string]string
	Paragraphs   []Paragraph
	PlainText    string // paragraphs joined by "\n"; soft breaks are "\n" inside a paragraph
	Fonts        []FontUse
}

// Paragraph is one <div>.
type Paragraph struct {
	Style map[string]string // div wpsty (e.g. Alignment)
	Runs  []Run
}

// Alignment returns the paragraph alignment code: 0 left (absent), 1 centre, 2 right, other = unknown (justify?).
func (p Paragraph) Alignment() int {
	n, _ := wpInt(p.Style["Alignment"])
	return n
}

// Run is a span of text with one character style.
type Run struct {
	Text      string            // entities decoded; "\n" = soft line break (<br/> or &#10;)
	Style     map[string]string // the raw <cs> style in effect (nil = none: StandardFont only)
	Effective RunStyle
}

// RunStyle is StandardFont overlaid with the run's character style.
type RunStyle struct {
	Font      string  // CharFont ("" = not given)
	SizePt    float64 // CharFontSize/100
	HasSize   bool
	Color     string // CharColor as written (clRed, clWindowText, $00BBGGRR, 255, ...) ("" = not given)
	Bold      bool
	Italic    bool
	Underline bool
	Strikeout bool
}

// RGB resolves Color to 0xRRGGBB (black when no colour is given).
func (s RunStyle) RGB() (uint32, bool) {
	if s.Color == "" {
		return 0, true
	}
	return DelphiColorRGB(s.Color)
}

// FontUse summarises one font family used by non-blank runs.
type FontUse struct {
	Font     string
	SizesPt  []float64
	Variants []string // "regular", "bold", "italic", "bold italic"
}

var (
	reWPSty      = regexp.MustCompile(`(\w+):((?:&#39;|')?[^;\]]*?(?:&#39;|')?);`)
	reVersion    = regexp.MustCompile(`^<!WPTools_Format V=(\d+)/>`)
	reGlobalPF   = regexp.MustCompile(`<GlobalPageFormat wpcss="([^"]*)"`)
	reStdFont    = regexp.MustCompile(`<StandardFont wpcss="([^"]*)"`)
	reCSDef      = regexp.MustCompile(`<cs nr=(\d+) wpsty=\[\[(.*?)\]\]/>`)
	reDiv        = regexp.MustCompile(`(?s)<div([^>]*)>(.*?)</div>`)
	reDivSty     = regexp.MustCompile(`wpsty=\[\[(.*?)\]\]`)
	reDivCS      = regexp.MustCompile(`\bcs=(\d+)`)
	reInlineTags = regexp.MustCompile(`<cs nr=(\d+) wpsty=\[\[(.*?)\]\]/>|<c nr=(\d+)/>|<br/>|<[^>]+>`)
)

// ParseWPStyle parses a "Key:value;Key:'value';" style string (entities decoded, quotes stripped).
func ParseWPStyle(s string) map[string]string {
	d := map[string]string{}
	for _, m := range reWPSty.FindAllStringSubmatch(s, -1) {
		d[m[1]] = strings.Trim(html.UnescapeString(m[2]), "'")
	}
	return d
}

// wpInt mirrors pha_dump _int: optional leading '-' signs then ASCII digits.
func wpInt(s string) (int, bool) {
	s = strings.TrimSpace(s)
	t := strings.TrimLeft(s, "-")
	if t == "" {
		return 0, false
	}
	for _, c := range t {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}

// Char style bits (Delphi TFontStyles): 1 bold, 2 italic [confirmed], 4 underline, 8 strikeout.
const (
	StyleBold      = 1
	StyleItalic    = 2
	StyleUnderline = 4
	StyleStrikeout = 8
)

// EffectiveStyle merges StandardFont (base) with a character style (pha_dump effective_style).
func EffectiveStyle(base, st map[string]string) RunStyle {
	e := map[string]string{}
	for k, v := range base {
		e[k] = v
	}
	for k, v := range st {
		e[k] = v
	}
	var out RunStyle
	out.Font = e["CharFont"]
	if sz, ok := wpInt(e["CharFontSize"]); ok {
		out.SizePt, out.HasSize = float64(sz)/100, true
	}
	out.Color = e["CharColor"]
	on, ok := wpInt(e["CharStyleON"])
	if !ok {
		on = 0
	}
	bits := on
	if mask, ok := wpInt(e["CharStyleMask"]); ok {
		bits = on & mask
	}
	out.Bold = bits&StyleBold != 0
	out.Italic = bits&StyleItalic != 0
	out.Underline = bits&StyleUnderline != 0
	out.Strikeout = bits&StyleStrikeout != 0
	return out
}

func variant(e RunStyle) string {
	var p []string
	if e.Bold {
		p = append(p, "bold")
	}
	if e.Italic {
		p = append(p, "italic")
	}
	if len(p) == 0 {
		return "regular"
	}
	return strings.Join(p, " ")
}

// ParseWPTools parses WPTools markup (already decoded from cp1252).
//
// Run style resolution: all <cs nr=N wpsty=[[...]]/> definitions are collected
// first (document order, first wins, so definitions placed before the first
// <div> are known); inside a <div> the current style starts as the div's cs=N
// and <c nr=N/> switches it; a <cs> inside a div redefines N.
func ParseWPTools(text string) *Text {
	res := &Text{CharStyles: map[int]map[string]string{}}
	if m := reVersion.FindStringSubmatch(text); m != nil {
		res.Version, _ = strconv.Atoi(m[1])
		res.HasVersion = true
	}
	if m := reGlobalPF.FindStringSubmatch(text); m != nil {
		gp := map[string]string{}
		for _, kv := range strings.Split(m[1], ";") {
			if k, v, ok := strings.Cut(kv, ":"); ok {
				gp[k] = v
			}
		}
		res.PageFormat = gp
		if v, ok := gp["paperw"]; ok && isDigits(strings.TrimLeft(v, "-")) {
			res.PaperWTwips, _ = strconv.Atoi(v)
			res.HasPaperW = true
		}
		if v, ok := gp["paperh"]; ok && isDigits(strings.TrimLeft(v, "-")) {
			res.PaperHTwips, _ = strconv.Atoi(v)
			res.HasPaperH = true
		}
	}
	if m := reStdFont.FindStringSubmatch(text); m != nil {
		res.StandardFont = ParseWPStyle(m[1] + ";")
	}
	std := res.StandardFont
	body := text
	if _, after, ok := strings.Cut(text, "</stylesheet>"); ok {
		body = after
	}
	styles := res.CharStyles
	for _, sm := range reCSDef.FindAllStringSubmatch(text, -1) {
		n, _ := strconv.Atoi(sm[1])
		if _, ok := styles[n]; !ok {
			styles[n] = ParseWPStyle(sm[2])
		}
	}
	type fontAcc struct {
		sizes map[float64]bool
		vars  map[string]bool
	}
	fonts := map[string]*fontAcc{}
	var plain []string
	for _, pm := range reDiv.FindAllStringSubmatch(body, -1) {
		attrs, inner := pm[1], pm[2]
		para := Paragraph{Style: map[string]string{}}
		if s := reDivSty.FindStringSubmatch(attrs); s != nil {
			para.Style = ParseWPStyle(s[1])
		}
		var divStyle map[string]string
		if cs := reDivCS.FindStringSubmatch(attrs); cs != nil {
			n, _ := strconv.Atoi(cs[1])
			divStyle = styles[n]
		}
		cur := divStyle
		pos := 0
		for _, tm := range reInlineTags.FindAllStringSubmatchIndex(inner, -1) {
			if txt := inner[pos:tm[0]]; txt != "" {
				para.Runs = append(para.Runs, Run{Text: html.UnescapeString(txt), Style: cur})
			}
			pos = tm[1]
			switch {
			case tm[2] >= 0:
				n, _ := strconv.Atoi(inner[tm[2]:tm[3]])
				styles[n] = ParseWPStyle(inner[tm[4]:tm[5]])
			case tm[6] >= 0:
				n, _ := strconv.Atoi(inner[tm[6]:tm[7]])
				if s, ok := styles[n]; ok {
					cur = s
				} else {
					cur = divStyle
				}
			case inner[tm[0]:tm[1]] == "<br/>":
				para.Runs = append(para.Runs, Run{Text: "\n", Style: cur})
			}
		}
		if txt := inner[pos:]; txt != "" {
			para.Runs = append(para.Runs, Run{Text: html.UnescapeString(txt), Style: cur})
		}
		var sb strings.Builder
		for i := range para.Runs {
			r := &para.Runs[i]
			r.Effective = EffectiveStyle(std, r.Style)
			sb.WriteString(r.Text)
			if f := r.Effective.Font; f != "" && strings.TrimSpace(r.Text) != "" {
				a := fonts[f]
				if a == nil {
					a = &fontAcc{map[float64]bool{}, map[string]bool{}}
					fonts[f] = a
				}
				if r.Effective.HasSize {
					a.sizes[r.Effective.SizePt] = true
				}
				a.vars[variant(r.Effective)] = true
			}
		}
		plain = append(plain, sb.String())
		res.Paragraphs = append(res.Paragraphs, para)
	}
	res.PlainText = strings.Join(plain, "\n")
	names := make([]string, 0, len(fonts))
	for f := range fonts {
		names = append(names, f)
	}
	sort.Strings(names)
	for _, f := range names {
		u := FontUse{Font: f, SizesPt: []float64{}, Variants: []string{}}
		for s := range fonts[f].sizes {
			u.SizesPt = append(u.SizesPt, s)
		}
		for v := range fonts[f].vars {
			u.Variants = append(u.Variants, v)
		}
		sort.Float64s(u.SizesPt)
		sort.Strings(u.Variants)
		res.Fonts = append(res.Fonts, u)
	}
	return res
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// ----------------------------------------------------------------------------- cp1252

var cp1252High = [32]rune{
	0x20AC, 0xFFFD, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0xFFFD, 0x017D, 0xFFFD,
	0xFFFD, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0xFFFD, 0x017E, 0x0178,
}

// DecodeCP1252 decodes Windows-1252 bytes (undefined bytes become U+FFFD, as
// Python's 'replace' error handler).
func DecodeCP1252(b []byte) string {
	ascii := true
	for _, c := range b {
		if c >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return string(b)
	}
	buf := make([]byte, 0, len(b)+len(b)/4)
	for _, c := range b {
		var r rune
		switch {
		case c < 0x80:
			buf = append(buf, c)
			continue
		case c < 0xA0:
			r = cp1252High[c-0x80]
		default:
			r = rune(c)
		}
		buf = utf8.AppendRune(buf, r)
	}
	return string(buf)
}

// ----------------------------------------------------------------------------- colours

// delphiColors maps Delphi colour constants to 0xRRGGBB. System colours use the
// default Windows 10/11 values.
var delphiColors = map[string]uint32{
	"clblack": 0x000000, "clmaroon": 0x800000, "clgreen": 0x008000, "clolive": 0x808000,
	"clnavy": 0x000080, "clpurple": 0x800080, "clteal": 0x008080, "clgray": 0x808080,
	"clgrey": 0x808080, "clsilver": 0xC0C0C0, "clred": 0xFF0000, "cllime": 0x00FF00,
	"clyellow": 0xFFFF00, "clblue": 0x0000FF, "clfuchsia": 0xFF00FF, "claqua": 0x00FFFF,
	"clwhite": 0xFFFFFF, "clltgray": 0xC0C0C0, "cldkgray": 0x808080, "clltgrey": 0xC0C0C0,
	"cldkgrey": 0x808080, "clmoneygreen": 0xC0DCC0, "clskyblue": 0xA6CAF0, "clcream": 0xFFFBF0,
	"clmedgray": 0xA0A0A4, "clmedgrey": 0xA0A0A4,
	// system colours (Windows defaults)
	"clwindowtext": 0x000000, "clwindow": 0xFFFFFF, "clbtnface": 0xF0F0F0, "clbtntext": 0x000000,
	"clbtnshadow": 0xA0A0A0, "clbtnhighlight": 0xFFFFFF, "clhighlight": 0x0078D7, "clhighlighttext": 0xFFFFFF,
	"clgraytext": 0x6D6D6D, "clcaptiontext": 0x000000, "clmenu": 0xF0F0F0, "clmenutext": 0x000000,
	"clinfobk": 0xFFFFE1, "clinfotext": 0x000000, "clwindowframe": 0x646464, "clscrollbar": 0xC8C8C8,
	"clbackground": 0x000000, "clactivecaption": 0x99B4D1, "clinactivecaption": 0xBFCDDB,
	"clinactivecaptiontext": 0x000000, "clactiveborder": 0xB4B4B4, "clinactiveborder": 0xF4F7FC,
	"clappworkspace": 0xABABAB, "cl3ddkshadow": 0x696969, "cl3dlight": 0xE3E3E3,
	"clhotlight": 0x0066CC, "clgradientactivecaption": 0xB9D1EA, "clgradientinactivecaption": 0xD7E4F2,
	"clmenuhighlight": 0x3399FF, "clmenubar": 0xF0F0F0,
	"clnone": 0x000000, "cldefault": 0x000000,
}

// DelphiColorRGB resolves a WPTools/Delphi colour value to 0xRRGGBB:
// colour names (clRed, clWindowText, ... case-insensitive), "$00BBGGRR" Delphi
// hex TColor, a decimal TColor (BGR), or "#RRGGBB". ok is false when unknown.
func DelphiColorRGB(s string) (rgb uint32, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	if v, found := delphiColors[strings.ToLower(s)]; found {
		return v, true
	}
	bgr := func(v uint64) uint32 {
		return uint32(v&0xFF)<<16 | uint32(v>>8&0xFF)<<8 | uint32(v>>16&0xFF)
	}
	switch {
	case strings.HasPrefix(s, "#") && len(s) == 7:
		v, err := strconv.ParseUint(s[1:], 16, 32)
		if err == nil {
			return uint32(v), true
		}
	case strings.HasPrefix(s, "$"):
		v, err := strconv.ParseUint(s[1:], 16, 32)
		if err == nil && v>>24 == 0 {
			return bgr(v), true
		}
	default:
		v, err := strconv.ParseInt(s, 10, 64)
		if err == nil && v >= 0 && v <= 0xFFFFFF {
			return bgr(uint64(v)), true
		}
	}
	return 0, false
}
