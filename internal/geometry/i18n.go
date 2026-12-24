package geometry

import (
	"regexp"

	"pliego/internal/i18n"
)

// NewSpreadError returns a SpreadError whose message is the English format
// en (with a Catalan catalog entry, internal/i18n).
func NewSpreadError(code, en string, args ...any) *SpreadError {
	m := i18n.M(en, args...)
	return &SpreadError{Code: code, Message: m.String(), msg: m}
}

var (
	rePage     = regexp.MustCompile(`^Page (\d+)$`)
	rePages    = regexp.MustCompile(`^Pages (\d+)-(\d+)$`)
	reUnlisted = regexp.MustCompile(`^Unlisted spread (.+)$`)
)

// Label writes a label made by Info ("Cover", "Pages 3-4", …) in lang.
func Label(lang, s string) string {
	if lang != i18n.CA {
		return s
	}
	switch s {
	case "Cover":
		return i18n.T(lang, "Cover")
	case "Back cover":
		return i18n.T(lang, "Back cover")
	case "Spine":
		return i18n.T(lang, "Spine")
	case "Front cover":
		return i18n.T(lang, "Front cover")
	case "Front endpaper":
		return i18n.T(lang, "Front endpaper")
	case "Back endpaper":
		return i18n.T(lang, "Back endpaper")
	case "Left page":
		return i18n.T(lang, "Left page")
	case "Right page":
		return i18n.T(lang, "Right page")
	}
	if m := rePage.FindStringSubmatch(s); m != nil {
		return i18n.T(lang, "Page %s", m[1])
	}
	if m := rePages.FindStringSubmatch(s); m != nil {
		return i18n.T(lang, "Pages %s-%s", m[1], m[2])
	}
	if m := reUnlisted.FindStringSubmatch(s); m != nil {
		return i18n.T(lang, "Unlisted spread %s", m[1])
	}
	return s
}

// In returns a copy of the info with its labels and error in lang.
func (in SpreadInfo) In(lang string) SpreadInfo {
	if lang != i18n.CA {
		return in
	}
	in.Label = Label(lang, in.Label)
	if in.Pages != nil {
		ps := make([]Page, len(in.Pages))
		for i, p := range in.Pages {
			p.Label = Label(lang, p.Label)
			ps[i] = p
		}
		in.Pages = ps
	}
	if in.Error != nil && !in.Error.msg.IsZero() {
		e := *in.Error
		e.Message = e.msg.In(lang)
		in.Error = &e
	}
	return in
}

// Localize returns a copy of infos in lang (infos itself in English).
func Localize(lang string, infos []SpreadInfo) []SpreadInfo {
	if lang != i18n.CA || infos == nil {
		return infos
	}
	out := make([]SpreadInfo, len(infos))
	for i, in := range infos {
		out[i] = in.In(lang)
	}
	return out
}
