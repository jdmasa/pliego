package export

import (
	"encoding/json"
	"math"

	"pliego/internal/i18n"
	"pliego/internal/model"
)

// SettingsInput is ExportSettings as sent by the UI (docs/export.md §4);
// missing keys are filled from the preset.
type SettingsInput struct {
	Preset          string           `json:"preset"`
	Format          *string          `json:"format"`
	DPI             *int             `json:"dpi"`
	Mapping         *string          `json:"mapping"`
	CoverLayout     *string          `json:"cover_layout"`
	CoverHinges     *bool            `json:"cover_hinges"`
	Endpapers       *string          `json:"endpapers"`
	AddBlankSpreads *int             `json:"add_blank_spreads"`
	SpineMM         *float64         `json:"spine_mm"`
	EdgeTolerance   *float64         `json:"edge_tolerance"`
	Only            []string         `json:"only"`
	Book            *BookArea        `json:"book"`
	Product         *ProductGeometry `json:"product"`
}

// Settings is the normalized ExportSettings echoed in the plan.
type Settings struct {
	Preset          string           `json:"preset"`
	Format          string           `json:"format"`
	DPI             int              `json:"dpi"`
	Mapping         string           `json:"mapping"`
	CoverLayout     string           `json:"cover_layout"`
	CoverHinges     bool             `json:"cover_hinges"`
	Endpapers       string           `json:"endpapers"`
	AddBlankSpreads int              `json:"add_blank_spreads"`
	SpineMM         *float64         `json:"spine_mm"`
	EdgeTolerance   float64          `json:"edge_tolerance"`
	Only            []string         `json:"only"`
	Book            *BookArea        `json:"book"`
	Product         *ProductGeometry `json:"product"`
}

// SettingsError is a 400 bad_request.
type SettingsError struct {
	Msg string
	msg i18n.Msg
}

func (e *SettingsError) Error() string { return e.Msg }

// In writes the message in lang.
func (e *SettingsError) In(lang string) string {
	if e.msg.IsZero() {
		return e.Msg
	}
	return e.msg.In(lang)
}

// badSettings returns a SettingsError; en is an English format (catalog).
func badSettings(en string, args ...any) error {
	m := i18n.M(en, args...)
	return &SettingsError{Msg: m.String(), msg: m}
}

// DefaultEdgeTolerance is the growth touch tolerance in mm.
const DefaultEdgeTolerance = 0.5

// Normalize validates the input against its preset and fills the defaults.
func Normalize(t *PresetTable, in SettingsInput) (Settings, *Preset, error) {
	p := t.Find(in.Preset)
	if p == nil {
		return Settings{}, nil, badSettings("unknown preset %q", in.Preset)
	}
	s := Settings{
		Preset: p.ID, Format: p.Format, DPI: p.DPI, Mapping: p.Mapping, CoverLayout: p.CoverLayout,
		CoverHinges: p.CoverHinges, Endpapers: p.Endpapers, EdgeTolerance: DefaultEdgeTolerance,
	}
	if in.Format != nil {
		s.Format = *in.Format
	}
	if !contains(p.Formats, s.Format) {
		return s, p, badSettings("format %q is not offered by this preset (%v)", s.Format, p.Formats)
	}
	if in.DPI != nil {
		s.DPI = *in.DPI
	}
	if s.DPI < 72 || s.DPI > 1200 {
		return s, p, badSettings("dpi must be a whole number from 72 to 1200")
	}
	if in.CoverLayout != nil {
		s.CoverLayout = *in.CoverLayout
	}
	if !contains(p.CoverLayouts, s.CoverLayout) {
		return s, p, badSettings("cover_layout %q is not offered by this preset", s.CoverLayout)
	}
	if in.CoverHinges != nil {
		s.CoverHinges = *in.CoverHinges
	}
	if in.Endpapers != nil {
		s.Endpapers = *in.Endpapers
	}
	if !contains(p.EndpapersOptions, s.Endpapers) {
		return s, p, badSettings("endpapers %q is not offered by this preset", s.Endpapers)
	}
	if in.EdgeTolerance != nil {
		s.EdgeTolerance = *in.EdgeTolerance
	}
	if !(s.EdgeTolerance >= 0 && s.EdgeTolerance <= 5) {
		return s, p, badSettings("edge_tolerance must be 0..5 mm")
	}
	if in.Only != nil {
		if len(in.Only) > 10000 {
			return s, p, badSettings("only: too many ids")
		}
		s.Only = []string{}
		for _, id := range in.Only {
			if !model.ValidID(id) {
				return s, p, badSettings("only: %q is not a spread id", id)
			}
			s.Only = append(s.Only, id)
		}
	}
	if in.AddBlankSpreads != nil {
		s.AddBlankSpreads = *in.AddBlankSpreads
	}
	if p.Target == "book" {
		s.Mapping = ""
		if s.AddBlankSpreads != 0 {
			return s, p, badSettings("add_blank_spreads is only available for provider presets")
		}
		if in.SpineMM != nil {
			return s, p, badSettings("spine_mm is only available for provider presets")
		}
		if in.Product != nil {
			return s, p, badSettings("product is only available for provider presets")
		}
		b := *p.Book
		if in.Book != nil {
			b = *in.Book
			if b.Area != "bleed" && b.Area != "trim" {
				return s, p, badSettings("book.area must be bleed or trim")
			}
		}
		s.Book = &b
		return s, p, nil
	}
	if in.Book != nil {
		return s, p, badSettings("book is only available for book-size presets")
	}
	if in.Mapping != nil {
		s.Mapping = *in.Mapping
	}
	if !contains(p.Mappings, s.Mapping) {
		return s, p, badSettings("mapping %q is not offered by this preset", s.Mapping)
	}
	if s.AddBlankSpreads < 0 || s.AddBlankSpreads > 100 {
		return s, p, badSettings("add_blank_spreads must be 0..100")
	}
	if in.SpineMM != nil {
		v := *in.SpineMM
		if !(v >= 0 && v <= 200) {
			return s, p, badSettings("spine_mm must be 0..200")
		}
		v = r6(v)
		s.SpineMM = &v
	}
	g := clonePG(p.Product)
	if in.Product != nil {
		g = clonePG(in.Product)
		if err := g.Validate(); err != nil {
			return s, p, badSettings("%v", err)
		}
	}
	s.Product = g
	return s, p, nil
}

func clonePG(g *ProductGeometry) *ProductGeometry {
	c := *g
	if g.Cover.Logo != nil {
		l := *g.Cover.Logo
		c.Cover.Logo = &l
	}
	if g.Cover.Reference != nil {
		r := *g.Cover.Reference
		c.Cover.Reference = &r
	}
	return &c
}

// DecodeSettings decodes a JSON ExportSettings body.
func DecodeSettings(data []byte) (SettingsInput, error) {
	var in SettingsInput
	if err := json.Unmarshal(data, &in); err != nil {
		return in, badSettings("the export settings are not valid JSON: %v", err)
	}
	if in.SpineMM != nil && (math.IsNaN(*in.SpineMM) || math.IsInf(*in.SpineMM, 0)) {
		return in, badSettings("spine_mm must be a number")
	}
	return in, nil
}
