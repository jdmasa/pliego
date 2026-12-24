package export

import (
	"math"
	"regexp"
	"strings"

	"pliego/internal/i18n"
)

// Interface language of the export messages (docs/i18n.md). The plan is
// built in English — its hash, export.yaml and the file names never depend
// on the language — and Plan.In / PresetTable.In give the translated copy the
// API returns.

// phrase is "a photo", "a picture", "a coloured shape" or the text “…”, as
// a message argument.
type phrase struct {
	kind string // picture | photo | shape | text | other
	text string
	cap  bool
}

// Cap returns the phrase with a capital first letter.
func (p phrase) Cap() phrase { p.cap = true; return p }

func (p phrase) In(lang string) string {
	var s string
	switch p.kind {
	case "picture":
		s = i18n.T(lang, "a picture")
	case "photo":
		s = i18n.T(lang, "a photo")
	case "shape":
		s = i18n.T(lang, "a coloured shape")
	case "text":
		s = i18n.T(lang, "the text “%s”", p.text)
	default:
		s = i18n.T(lang, "an element")
	}
	if p.cap {
		s = capFirst(s)
	}
	return s
}

func (p phrase) String() string { return p.In(i18n.EN) }

// label is a render label or a preflight place ("Pages 3-4", "Cover (back)").
type label string

func (l label) In(lang string) string { return localLabel(lang, string(l)) }

// mmArg is a length in mm with at most 2 decimals (decimal comma in Catalan).
type mmArg float64

func (v mmArg) In(lang string) string {
	return i18n.Num(lang, math.Round(float64(v)*100)/100, -1)
}

// andList joins words with commas and "and".
type andList []any

func (l andList) In(lang string) string {
	s := make([]string, len(l))
	for i, x := range l {
		switch v := x.(type) {
		case i18n.Localizable:
			s[i] = v.In(lang)
		case string:
			s[i] = v
		}
	}
	switch len(s) {
	case 0:
		return ""
	case 1:
		return s[0]
	}
	return i18n.T(lang, "%s and %s", strings.Join(s[:len(s)-1], ", "), s[len(s)-1])
}

var (
	rePages       = regexp.MustCompile(`^Pages (\d+)-(\d+)$`)
	reDoublePage  = regexp.MustCompile(`^Double page (\d+) \(pages (\d+)-(\d+)\)$`)
	reBlankDouble = regexp.MustCompile(`^Blank double page (\d+)$`)
	reUnlisted    = regexp.MustCompile(`^Unlisted spread (.+)$`)
	reSpread      = regexp.MustCompile(`^Spread (.+)$`)
	reZone        = regexp.MustCompile(`^(.+) \((back|spine|front|whole)\)$`)
)

// localLabel translates the labels the plan and geometry make.
func localLabel(lang, s string) string {
	if lang != i18n.CA || s == "" {
		return s
	}
	switch s {
	case "Cover":
		return i18n.T(lang, "Cover")
	case "Front endpaper":
		return i18n.T(lang, "Front endpaper")
	case "Back endpaper":
		return i18n.T(lang, "Back endpaper")
	case "First page (single)":
		return i18n.T(lang, "First page (single)")
	case "Last page (single)":
		return i18n.T(lang, "Last page (single)")
	case "Fonts":
		return i18n.T(lang, "Fonts")
	case "Pages":
		return i18n.T(lang, "Pages")
	case "Endpapers":
		return i18n.T(lang, "Endpapers")
	}
	if m := rePages.FindStringSubmatch(s); m != nil {
		return i18n.T(lang, "Pages %s-%s", m[1], m[2])
	}
	if m := reDoublePage.FindStringSubmatch(s); m != nil {
		return i18n.T(lang, "Double page %s (pages %s-%s)", m[1], m[2], m[3])
	}
	if m := reBlankDouble.FindStringSubmatch(s); m != nil {
		return i18n.T(lang, "Blank double page %s", m[1])
	}
	if m := reUnlisted.FindStringSubmatch(s); m != nil {
		return i18n.T(lang, "Unlisted spread %s", m[1])
	}
	if m := reSpread.FindStringSubmatch(s); m != nil {
		return i18n.T(lang, "Spread %s", m[1])
	}
	if m := reZone.FindStringSubmatch(s); m != nil {
		return i18n.T(lang, "%s (%s)", localLabel(lang, m[1]), zoneWord(m[2]).In(lang))
	}
	return s
}

// zoneWord names a cover zone.
func zoneWord(z string) i18n.Msg {
	switch z {
	case "back":
		return i18n.M("back cover")
	case "spine":
		return i18n.M("spine")
	case "front":
		return i18n.M("front cover")
	}
	return i18n.M("whole cover")
}

// In returns the item with its texts in lang.
func (it PreflightItem) In(lang string) PreflightItem {
	if lang != i18n.CA || it.Source == "browser" {
		return it
	}
	if !it.msg.IsZero() {
		it.Message = it.msg.In(lang)
	}
	if !it.fixLabel.IsZero() {
		s := it.fixLabel.In(lang)
		it.FixLabel = &s
	}
	it.Where = localLabel(lang, it.Where)
	return it
}

// In returns a copy of the plan with the texts the dialog shows in lang
// (preflight items, render labels, preset name). The plan hash is unchanged:
// it covers the English plan.
func (p *Plan) In(lang string) *Plan {
	if p == nil || lang != i18n.CA {
		return p
	}
	c := *p
	c.Preflight = make([]PreflightItem, len(p.Preflight))
	for i, it := range p.Preflight {
		c.Preflight[i] = it.In(lang)
	}
	c.Renders = make([]*Render, len(p.Renders))
	for i, r := range p.Renders {
		rc := *r
		rc.Label = localLabel(lang, r.Label)
		rc.TargetLabel = localLabel(lang, r.TargetLabel)
		c.Renders[i] = &rc
	}
	c.Preset.Name = i18n.T(lang, p.Preset.Name) // presets.yaml names are catalog keys
	return &c
}

// In returns a copy of the table with the preset names and notes in lang.
// The English name and notes of presets.yaml are the catalog keys
// (internal/i18n/ca_export.json); product names stay as the provider writes them.
func (t *PresetTable) In(lang string) *PresetTable {
	if t == nil || lang != i18n.CA {
		return t
	}
	c := *t
	c.Presets = make([]*Preset, len(t.Presets))
	for i, p := range t.Presets {
		pc := *p
		pc.Name = i18n.T(lang, p.Name)
		pc.Notes = i18n.T(lang, p.Notes)
		c.Presets[i] = &pc
	}
	return &c
}

// In returns the status with its error in lang.
func (s JobStatus) In(lang string) JobStatus {
	if s.Error != nil && lang == i18n.CA && !s.Error.msg.IsZero() {
		s.Error = &JobError{Code: s.Error.Code, Message: s.Error.msg.In(lang)}
	}
	return s
}

// itemMsg is the message of a preflight item as an i18n.Msg.
func itemMsg(it PreflightItem) i18n.Msg {
	if !it.msg.IsZero() {
		return it.msg
	}
	return i18n.Raw(it.Message)
}

// stateWord names a job state.
func stateWord(state string) i18n.Msg {
	switch state {
	case StateFailed:
		return i18n.M("failed")
	case StateCanceled:
		return i18n.M("canceled")
	case StateDone:
		return i18n.M("done")
	}
	return i18n.Raw(state)
}

// asLabel is label(s), for scopes where a variable is called label.
func asLabel(s string) label { return label(s) }
