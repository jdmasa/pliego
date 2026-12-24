package library

import "sync"

// The starter layouts: simple designs of our own, all in fractions so they work in every format. Their
// ids start with "starter:" (never a valid user id), so they cannot be renamed or deleted.

func ph(x, y, w, h float64) Item { return Item{Type: "photo", X: x, Y: y, W: w, H: h, Fit: "fill"} }

// tx is a text box; en (its placeholder) is a catalog key: the server shows it in the reader's language.
func tx(x, y, w, h float64, en string, size float64, bold bool, align string) Item {
	return Item{Type: "text", X: x, Y: y, W: w, H: h, Text: &Text{
		Placeholder: en, Size: size, Bold: bold, Align: align, VAlign: "middle", Padding: []float64{0, 0, 0, 0},
	}}
}

var (
	starterOnce sync.Once
	starterList []Layout
)

// mk is a starter layout; en (its name) is a catalog key: the server shows it in the reader's language.
func mk(id, en, kind string, items ...Item) Layout {
	w, h := 400.0, 150.0
	switch kind {
	case KindSingle, KindCover:
		w = 200
	}
	return Layout{ID: StarterPref + id, Name: en, Kind: kind, DesignedFor: Size{w, h}, Items: items, Starter: true}
}

// Starters returns a copy of the embedded starter layouts.
func Starters() []Layout {
	starterOnce.Do(func() {
		const m = 0.04 // margin
		// Double pages (the spread is 2:1 of two 4:3 pages, so x fractions are halved).
		pg := func(left bool, x, y, w, h float64) Item { // x, y, w, h as fractions of ONE page
			ox := 0.0
			if !left {
				ox = 0.5
			}
			return ph(ox+x/2, y, w/2, h)
		}
		starterList = []Layout{
			mk("full-double", "One photo over the double page", KindDouble, ph(0, 0, 1, 1)),
			mk("two-double", "Two photos side by side", KindDouble, pg(true, m, 0.08, 1-2*m, 0.84), pg(false, m, 0.08, 1-2*m, 0.84)),
			mk("grid-double", "Grid of six", KindDouble,
				ph(.04, .08, .28, .39), ph(.36, .08, .28, .39), ph(.68, .08, .28, .39),
				ph(.04, .53, .28, .39), ph(.36, .53, .28, .39), ph(.68, .53, .28, .39)),
			mk("big-small-double", "One big and two small", KindDouble,
				pg(true, m, .06, .92, .88), pg(false, m, .06, .92, .43), pg(false, m, .51, .92, .43)),
			mk("title-photo-double", "Title and photo", KindDouble,
				tx(.05, .06, .9, .16, "Title", 36, true, "center"), ph(.05, .27, .9, .67)),
			mk("caption-double", "Centred photo with caption", KindDouble,
				ph(.22, .1, .56, .66), tx(.22, .8, .56, .1, "Caption", 14, false, "center")),

			mk("full-single", "One photo over the page", KindSingle, ph(0, 0, 1, 1)),
			mk("two-single", "Two photos, one above the other", KindSingle, ph(m, .04, 1-2*m, .44), ph(m, .52, 1-2*m, .44)),
			mk("grid-single", "Grid of four", KindSingle,
				ph(.06, .05, .42, .43), ph(.52, .05, .42, .43), ph(.06, .52, .42, .43), ph(.52, .52, .42, .43)),
			mk("big-small-single", "One big and two small", KindSingle,
				ph(m, .04, 1-2*m, .6), ph(m, .68, .44, .28), ph(.52, .68, .44, .28)),
			mk("title-photo-single", "Title and photo", KindSingle,
				tx(.08, .05, .84, .14, "Title", 30, true, "center"), ph(.06, .23, .88, .71)),
			mk("caption-single", "Centred photo with caption", KindSingle,
				ph(.14, .1, .72, .66), tx(.14, .8, .72, .1, "Caption", 14, false, "center")),

			mk("cover-full", "Cover: photo with title", KindCover,
				ph(0, 0, 1, 1), tx(.1, .72, .8, .18, "Title", 40, true, "center")),
			mk("cover-framed", "Cover: framed photo and title", KindCover,
				tx(.1, .06, .8, .14, "Title", 34, true, "center"), ph(.12, .24, .76, .62),
				tx(.1, .88, .8, .07, "Subtitle", 16, false, "center")),
		}
	})
	out := make([]Layout, len(starterList))
	for i, l := range starterList {
		l.Items = append([]Item(nil), l.Items...)
		for j := range l.Items {
			if t := l.Items[j].Text; t != nil {
				c := *t
				c.Padding = append([]float64(nil), t.Padding...)
				l.Items[j].Text = &c
			}
		}
		out[i] = l
	}
	return out
}
