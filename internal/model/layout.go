package model

import (
	"sort"

	"pliego/internal/i18n"
)

// Layout holds the book-wide derived values (format §4 "Derived, never stored").
type Layout struct {
	PageCount int
	// Spine is the spine width of a wrap cover, nil otherwise.
	Spine *float64
	// SpineNote explains a spine table fallback ("" when exact).
	SpineNote string
	// SpineNoteMsg is SpineNote, translatable.
	SpineNoteMsg i18n.Msg
}

// ComputeLayout derives the page count from the listed spread types (in book
// order) and the spine width.
func ComputeLayout(b *Book, listedTypes []string) Layout {
	l := Layout{}
	for _, t := range listedTypes {
		if t == TypePages {
			l.PageCount += 2
		}
	}
	if b.Cover != nil && b.Cover.Layout == "wrap" && b.Cover.Spine != nil {
		s, note := spineWidth(b.Cover.Spine, l.PageCount)
		l.Spine, l.SpineNote, l.SpineNoteMsg = &s, note.String(), note
	}
	return l
}

// SpineWidth returns the spine width for a page count. A missing table entry
// uses the nearest lower entry (or the smallest one) and returns a note.
func SpineWidth(s *Spine, pages int) (float64, string) {
	w, note := spineWidth(s, pages)
	return w, note.String()
}

func spineWidth(s *Spine, pages int) (float64, i18n.Msg) {
	switch {
	case s.Fixed != nil:
		return *s.Fixed, i18n.Msg{}
	case s.Table != nil:
		if w, ok := s.Table[pages]; ok {
			return w, i18n.Msg{}
		}
		keys := make([]int, 0, len(s.Table))
		for k := range s.Table {
			keys = append(keys, k)
		}
		if len(keys) == 0 {
			return 0, i18n.M("the spine table is empty")
		}
		sort.Ints(keys)
		use := keys[0]
		for _, k := range keys {
			if k <= pages {
				use = k
			}
		}
		return s.Table[use], i18n.M("the spine table has no entry for %d pages; using the entry for %d", pages, use)
	default:
		return round6(s.Base + s.PerPage*float64(pages)), i18n.Msg{}
	}
}

// CoverOrigins returns the panel origins of a wrap cover, or nil.
func CoverOrigins(b *Book, l Layout) map[string][2]float64 {
	if b.Cover == nil || b.Cover.Layout != "wrap" {
		return nil
	}
	cw := b.Cover.Width
	s := 0.0
	if l.Spine != nil {
		s = *l.Spine
	}
	return map[string][2]float64{
		"back":  {0, 0},
		"spine": {round6(cw), 0},
		"front": {round6(cw + s), 0},
	}
}
