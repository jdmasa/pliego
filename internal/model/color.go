package model

import (
	"strings"

	"pliego/internal/i18n"
)

// cssColors are the CSS colour names accepted on read (format §2).
var cssColors = map[string]string{
	"black": "#000000", "silver": "#c0c0c0", "gray": "#808080", "grey": "#808080",
	"white": "#ffffff", "maroon": "#800000", "red": "#ff0000", "purple": "#800080",
	"fuchsia": "#ff00ff", "magenta": "#ff00ff", "green": "#008000", "lime": "#00ff00",
	"olive": "#808000", "yellow": "#ffff00", "navy": "#000080", "blue": "#0000ff",
	"teal": "#008080", "aqua": "#00ffff", "cyan": "#00ffff", "orange": "#ffa500",
	"brown": "#a52a2a", "pink": "#ffc0cb", "gold": "#ffd700", "beige": "#f5f5dc",
	"ivory": "#fffff0", "khaki": "#f0e68c", "lightgray": "#d3d3d3", "lightgrey": "#d3d3d3",
	"darkgray": "#a9a9a9", "darkgrey": "#a9a9a9", "transparent": "#00000000",
}

func isHex(s string) bool {
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// ParseColor normalises a colour to "#rrggbbaa" (lowercase).
// Accepted: "#rgb", "#rgba", "#rrggbb", "#rrggbbaa" and CSS colour names.
func ParseColor(s string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(s))
	if named, ok := cssColors[t]; ok {
		t = named
	}
	if !strings.HasPrefix(t, "#") || !isHex(t[1:]) {
		return "", i18n.Errorf("%q is not a colour; write \"#rrggbb\" or \"#rrggbbaa\"", s)
	}
	h := t[1:]
	switch len(h) {
	case 3, 4:
		var b strings.Builder
		for _, c := range h {
			b.WriteRune(c)
			b.WriteRune(c)
		}
		h = b.String()
	}
	switch len(h) {
	case 6:
		return "#" + h + "ff", nil
	case 8:
		return "#" + h, nil
	}
	return "", i18n.Errorf("%q is not a colour; write \"#rrggbb\" or \"#rrggbbaa\"", s)
}

// MustColor parses a known-good colour literal.
func MustColor(s string) string {
	c, err := ParseColor(s)
	if err != nil {
		panic(err)
	}
	return c
}
