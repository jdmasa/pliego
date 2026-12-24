package geometry

import (
	"math"
	"testing"

	"pliego/internal/model"
)

// book20x15 is the geometry of testdata/projects/sample-20x15.
func book20x15() *model.Book {
	b := model.DefaultBook()
	b.Page = model.Page{Width: 201, Height: 147, Bleed: 3, Safe: 10}
	b.Cover = &model.Cover{Layout: "wrap", Width: 210, Height: 153, Bleed: 6, Safe: 10,
		Spine: &model.Spine{Base: 7, PerPage: 0.2}}
	b.Endpapers = model.Endpapers{Front: true, Back: true}
	b.Export.DPI = 300
	b.Export.Bleed = true
	b.Export.SinglePages = "spread"
	return b
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestPxRound(t *testing.T) {
	cases := []struct {
		mm, dpi float64
		want    int
	}{
		{25.4, 300, 300},
		{408, 300, 4819},    // 20x15 inner spread with bleed
		{153, 300, 1807},    // its height
		{443, 300, 5232},    // a 20x15 cover with bleed
		{0.0423333, 300, 0}, // 0.49999 px rounds down
		{0.0424, 300, 1},    // 0.5008 px rounds up
		{0, 300, 0},
	}
	for _, c := range cases {
		if got := PxRound(c.mm, c.dpi); got != c.want {
			t.Errorf("PxRound(%v, %v) = %d, want %d", c.mm, c.dpi, got, c.want)
		}
	}
}

func TestComputeLayoutPageCountAndSpine(t *testing.T) {
	b := book20x15()
	l := Compute(b, []string{model.TypeCover, model.TypeEndpaperFront, model.TypePages, model.TypePages, model.TypeEndpaperBack})
	if l.PageCount != 4 {
		t.Fatalf("PageCount = %d, want 4", l.PageCount)
	}
	if l.Spine == nil || !near(*l.Spine, 7.8) {
		t.Fatalf("Spine = %v, want 7.8", l.Spine)
	}
	if l.SpineNote != "" {
		t.Errorf("unexpected spine note %q", l.SpineNote)
	}
}

func TestSpineTableFallback(t *testing.T) {
	s := &model.Spine{Table: map[int]float64{20: 5, 40: 7, 60: 9}}
	if w, note := model.SpineWidth(s, 40); w != 7 || note != "" {
		t.Errorf("exact entry: %v %q", w, note)
	}
	if w, note := model.SpineWidth(s, 46); w != 7 || note == "" {
		t.Errorf("nearest lower entry: %v %q", w, note)
	}
	if w, note := model.SpineWidth(s, 4); w != 5 || note == "" {
		t.Errorf("below the smallest entry: %v %q", w, note)
	}
	fixed := 12.5
	if w, _ := model.SpineWidth(&model.Spine{Fixed: &fixed}, 100); w != 12.5 {
		t.Errorf("fixed spine: %v", w)
	}
}

func TestInfoWrapCover(t *testing.T) {
	b := book20x15()
	l := Compute(b, []string{model.TypeCover, model.TypePages, model.TypePages})
	in := Info(b, l, "cover", model.TypeCover, 0)
	if in.Label != "Cover" || in.File != "spreads/cover.yaml" {
		t.Errorf("label/file = %q %q", in.Label, in.File)
	}
	if !near(in.Trim[0], 427.8) || in.Trim[1] != 153 {
		t.Errorf("trim = %v, want [427.8 153]", in.Trim)
	}
	if want := [4]float64{-6, -6, 439.8, 165}; in.BleedBox != want {
		t.Errorf("bleed box = %v, want %v", in.BleedBox, want)
	}
	if len(in.Pages) != 3 || in.Pages[0].Role != "back-cover" || in.Pages[1].Role != "spine" || in.Pages[2].Role != "front-cover" {
		t.Fatalf("pages = %+v", in.Pages)
	}
	if !near(in.Pages[1].Rect[2], 7.8) || !near(in.Pages[2].Rect[0], 217.8) {
		t.Errorf("spine/front rects = %v %v", in.Pages[1].Rect, in.Pages[2].Rect)
	}
	if len(in.Folds) != 2 || !near(in.Folds[0], 210) || !near(in.Folds[1], 217.8) {
		t.Errorf("folds = %v", in.Folds)
	}
	if o := in.Origins["front"]; !near(o[0], 217.8) || o[1] != 0 {
		t.Errorf("front origin = %v", o)
	}
	// 439.8 × 165 mm at 300 dpi.
	if in.ExportPx != [2]int{PxRound(439.8, 300), PxRound(165, 300)} || in.ExportPx != [2]int{5194, 1949} {
		t.Errorf("export px = %v, want [5194 1949]", in.ExportPx)
	}
}

func TestInfoOnePieceAndMissingCover(t *testing.T) {
	b := book20x15()
	b.Cover = &model.Cover{Layout: "one-piece", Width: 300, Height: 200, Bleed: 4, Safe: 8}
	in := Info(b, Compute(b, nil), "cover", model.TypeCover, 0)
	if in.Trim != [2]float64{300, 200} || len(in.Pages) != 1 || in.Pages[0].Role != "one-piece-cover" || len(in.Folds) != 0 {
		t.Errorf("one-piece cover: %+v", in)
	}
	b.Cover = nil
	in = Info(b, Compute(b, nil), "cover", model.TypeCover, 0)
	if in.Trim != [2]float64{402, 147} || in.Bleed != 3 {
		t.Errorf("cover spread without a cover block: trim %v bleed %v", in.Trim, in.Bleed)
	}
}

func TestInfoInnerSpread(t *testing.T) {
	b := book20x15()
	l := Compute(b, []string{model.TypePages, model.TypePages})
	in := Info(b, l, "s02", model.TypePages, 3)
	if in.Label != "Pages 3-4" || in.Pages[0].Label != "Page 3" || *in.Pages[1].Number != 4 {
		t.Errorf("labels: %q %q %v", in.Label, in.Pages[0].Label, in.Pages[1].Number)
	}
	if in.Trim != [2]float64{402, 147} || len(in.Folds) != 1 || in.Folds[0] != 201 {
		t.Errorf("trim %v folds %v", in.Trim, in.Folds)
	}
	if in.ExportPx != [2]int{4819, 1807} {
		t.Errorf("export px = %v, want [4819 1807]", in.ExportPx)
	}
	b.Export.Bleed = false
	if got := Info(b, l, "s02", model.TypePages, 3).ExportPx; got != [2]int{PxRound(402, 300), PxRound(147, 300)} {
		t.Errorf("export px without bleed = %v", got)
	}
	un := Info(b, l, "x9", model.TypePages, 0)
	if un.Label != "Unlisted spread x9" || un.Pages[0].Number != nil {
		t.Errorf("unlisted: %q %v", un.Label, un.Pages[0].Number)
	}
}

func TestInfoEndpapers(t *testing.T) {
	b := book20x15()
	l := Compute(b, nil)
	front := Info(b, l, "endpaper-front", model.TypeEndpaperFront, 0)
	if front.Trim != [2]float64{201, 147} || front.Pages[0].Role != "endpaper-front" || front.Label != "Front endpaper" {
		t.Errorf("front endpaper: %+v", front)
	}
	// single_pages: spread exports the endpaper on a full sheet (two pages wide).
	if front.ExportPx != [2]int{PxRound(402+6, 300), PxRound(153, 300)} {
		t.Errorf("front endpaper export px = %v", front.ExportPx)
	}
	b.Export.SinglePages = "page"
	back := Info(b, l, "endpaper-back", model.TypeEndpaperBack, 0)
	if back.Label != "Back endpaper" || back.ExportPx != [2]int{PxRound(207, 300), PxRound(153, 300)} {
		t.Errorf("back endpaper (single page export): %q %v", back.Label, back.ExportPx)
	}
}

func TestOriginsOnlyForWrap(t *testing.T) {
	b := book20x15()
	if Origins(b, Compute(b, []string{model.TypePages})) == nil {
		t.Error("wrap cover must have origins")
	}
	b.Cover.Layout = "one-piece"
	if Origins(b, Compute(b, nil)) != nil {
		t.Error("one-piece cover must not have origins")
	}
}
