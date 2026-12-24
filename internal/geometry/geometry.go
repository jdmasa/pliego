// Package geometry derives page count, spine width, trim and bleed boxes,
// page rectangles, folds, labels and export pixel sizes (format §3, §4, §9.7).
package geometry

import (
	"fmt"
	"math"

	"pliego/internal/i18n"
	"pliego/internal/model"
)

// Layout is the book-wide derived layout.
type Layout = model.Layout

// Compute derives the page count and the spine width.
func Compute(b *model.Book, listedTypes []string) Layout { return model.ComputeLayout(b, listedTypes) }

// Page is one page or panel of a spread.
type Page struct {
	Role   string     `json:"role"`
	Label  string     `json:"label"`
	Number *int       `json:"number"`
	Rect   [4]float64 `json:"rect"`
	Safe   float64    `json:"safe"`
}

// SpreadError is the error of a spread file that cannot be used.
type SpreadError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Line    *int   `json:"line"`
	Column  *int   `json:"column"`
	msg     i18n.Msg
}

// SpreadInfo is the derived geometry of one spread (architecture §4.1).
type SpreadInfo struct {
	ID       string                `json:"id"`
	File     string                `json:"file"`
	Type     string                `json:"type"`
	Label    string                `json:"label"`
	Rev      *string               `json:"rev"`
	Error    *SpreadError          `json:"error"`
	Trim     [2]float64            `json:"trim"`
	Bleed    float64               `json:"bleed"`
	BleedBox [4]float64            `json:"bleed_box"`
	Pages    []Page                `json:"pages"`
	Folds    []float64             `json:"folds"`
	Origins  map[string][2]float64 `json:"origins,omitempty"`
	ExportPx [2]int                `json:"export_px"`
}

// PxRound converts mm to pixels at dpi, rounding half up (format §9.7).
func PxRound(mm, dpi float64) int {
	return int(math.Floor(mm*dpi/25.4 + 0.5))
}

func r6(x float64) float64 { return model.Round6(x) }

// Origins returns the panel origins of a wrap cover, or nil.
func Origins(b *model.Book, l Layout) map[string][2]float64 {
	return model.CoverOrigins(b, l)
}

// Info computes the SpreadInfo of a spread. firstPage is the number of the
// left page of a listed pages spread (0 for unlisted or other types).
func Info(b *model.Book, l Layout, id, typ string, firstPage int) SpreadInfo {
	in := SpreadInfo{ID: id, File: "spreads/" + id + ".yaml", Type: typ, Folds: []float64{}}
	pw, ph, pb := b.Page.Width, b.Page.Height, b.Page.Bleed
	switch typ {
	case model.TypeCover:
		c := b.Cover
		if c == nil {
			// No cover block: show the spread as a one-piece sheet of two pages.
			c = &model.Cover{Layout: "one-piece", Width: 2 * pw, Height: ph, Bleed: pb, Safe: b.Page.Safe}
		}
		in.Label = "Cover"
		in.Bleed = c.Bleed
		if c.Layout == "wrap" {
			s := 0.0
			if l.Spine != nil {
				s = *l.Spine
			}
			cw, ch := c.Width, c.Height
			in.Trim = [2]float64{r6(2*cw + s), ch}
			in.Pages = []Page{
				{Role: "back-cover", Label: "Back cover", Rect: [4]float64{0, 0, cw, ch}, Safe: c.Safe},
				{Role: "spine", Label: "Spine", Rect: [4]float64{r6(cw), 0, r6(s), ch}, Safe: 0},
				{Role: "front-cover", Label: "Front cover", Rect: [4]float64{r6(cw + s), 0, cw, ch}, Safe: c.Safe},
			}
			in.Folds = []float64{r6(cw), r6(cw + s)}
			in.Origins = Origins(b, l)
		} else {
			in.Trim = [2]float64{c.Width, c.Height}
			in.Pages = []Page{{Role: "one-piece-cover", Label: "Cover", Rect: [4]float64{0, 0, c.Width, c.Height}, Safe: c.Safe}}
		}
	case model.TypeEndpaperFront, model.TypeEndpaperBack:
		in.Trim = [2]float64{pw, ph}
		in.Bleed = pb
		role, label := "endpaper-front", "Front endpaper"
		if typ == model.TypeEndpaperBack {
			role, label = "endpaper-back", "Back endpaper"
		}
		in.Label = label
		in.Pages = []Page{{Role: role, Label: label, Rect: [4]float64{0, 0, pw, ph}, Safe: b.Page.Safe}}
	default:
		in.Trim = [2]float64{r6(2 * pw), ph}
		in.Bleed = pb
		left := Page{Role: "inner", Label: "Left page", Rect: [4]float64{0, 0, pw, ph}, Safe: b.Page.Safe}
		right := Page{Role: "inner", Label: "Right page", Rect: [4]float64{pw, 0, pw, ph}, Safe: b.Page.Safe}
		if firstPage > 0 {
			ln, rn := firstPage, firstPage+1
			left.Number, right.Number = &ln, &rn
			left.Label, right.Label = fmt.Sprintf("Page %d", ln), fmt.Sprintf("Page %d", rn)
			in.Label = fmt.Sprintf("Pages %d-%d", ln, rn)
		} else {
			in.Label = "Unlisted spread " + id
		}
		in.Pages = []Page{left, right}
		in.Folds = []float64{pw}
	}
	bl := in.Bleed
	in.BleedBox = [4]float64{-bl, -bl, r6(in.Trim[0] + 2*bl), r6(in.Trim[1] + 2*bl)}

	// Export pixel size over the exported area (format §9.7, §6.3).
	w, h := in.Trim[0], in.Trim[1]
	if (typ == model.TypeEndpaperFront || typ == model.TypeEndpaperBack) && b.Export.SinglePages == "spread" {
		w = 2 * pw
	}
	if b.Export.Bleed {
		w += 2 * bl
		h += 2 * bl
	}
	in.ExportPx = [2]int{PxRound(w, b.Export.DPI), PxRound(h, b.Export.DPI)}
	return in
}
