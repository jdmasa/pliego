package export

import (
	"strings"
	"testing"
)

// Hofmann presets (docs/export.md §3.3, docs/kb/provider-hofmann.md):
// canvases with a 4.5 mm bleed on every side, no hinges, spine 5.0 + 0.089 × pages.
func TestHofmannPresetSizes(t *testing.T) {
	tab, err := Presets()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		id      string
		inner   [2]int
		spine   map[int]float64
		coverPx map[int][2]int
	}{
		{"hofmann-cuadrado-21x21", [2]int{5067, 2587},
			map[int]float64{24: 7.1, 50: 9.5, 160: 19.2},
			map[int][2]int{24: {5151, 2587}, 50: {5179, 2587}, 160: {5294, 2587}}},
		{"hofmann-apaisado-20x15", [2]int{4831, 1878},
			map[int]float64{24: 7.1, 50: 9.5, 160: 19.2},
			map[int][2]int{24: {4915, 1878}, 50: {4943, 1878}, 160: {5057, 1878}}},
	}
	for _, c := range cases {
		p := tab.Find(c.id)
		if p == nil {
			t.Fatalf("no preset %s", c.id)
		}
		g := p.Product
		if p.Provider != "Hofmann" || p.Format != "png" || strings.Join(p.Formats, ",") != "png,jpeg" ||
			g.Pages != (PageRange{24, 160, 2}) || g.Cover.Hinge != 0 || g.Cover.Bleed != 4.5 || g.Inner.Safety.Gutter != 0 ||
			!strings.Contains(p.Notes, "estimated") {
			t.Errorf("%s: preset %+v product %+v", c.id, p, g)
		}
		if *p.Derived.InnerPx != c.inner {
			t.Errorf("%s inner %v, want %v", c.id, *p.Derived.InnerPx, c.inner)
		}
		for pages, want := range c.spine {
			s := g.Cover.SpineFor(pages)
			if s != want {
				t.Errorf("%s spine(%d) = %v, want %v", c.id, pages, s, want)
			}
			px := [2]int{Px(g.Cover.Width(s), 300), Px(g.Cover.Height, 300)}
			if px != c.coverPx[pages] {
				t.Errorf("%s cover at %d pages %v, want %v", c.id, pages, px, c.coverPx[pages])
			}
		}
		if *p.Derived.CoverMinPx != c.coverPx[24] {
			t.Errorf("%s derived cover %v", c.id, *p.Derived.CoverMinPx)
		}
	}
	if w := tab.Find("hofmann-cuadrado-21x21").Product.Cover.Width(7.1); !near(w, 436.1, 1e-9) {
		t.Errorf("21x21 cover at 24 pages %v mm, want 436.1 (43.61 cm)", w)
	}
}

// 2024-like book (50 pages, cover trim 199 × 196 per panel) onto the 21x21.
func TestPlanHofmann21x21(t *testing.T) {
	a := testAnalysis(t, "export-pb19")
	for _, n := range []int{0, 55} {
		in := SettingsInput{Preset: "hofmann-cuadrado-21x21", CoverLayout: sp("three"), AddBlankSpreads: ip(n), Endpapers: sp("skip")}
		p := mustPlan(t, a, in)
		pt := 50 + 2*n
		spine := map[int]float64{50: 9.5, 160: 19.2}[pt]
		if p.Target.PageCount != pt || *p.Target.SpineMM != spine {
			t.Fatalf("target %+v", p.Target)
		}
		if len(items(p, "page_count_low"))+len(items(p, "page_count_high"))+len(items(p, "page_count_step")) != 0 {
			t.Errorf("%d pages: page count items", pt)
		}
		if len(items(p, "hinges_dropped")) != 0 || len(items(p, "cover_hinge")) != 0 {
			t.Error("no hinges: no hinge items")
		}
		cov := p.Renders[0]
		wantW := map[int]int{50: 5179, 160: 5294}[pt]
		if cov.Kind != "cover" || cov.Px != [2]int{wantW, 2587} {
			t.Fatalf("cover %s %v", cov.Kind, cov.Px)
		}
		if len(cov.Outputs) != 3 {
			t.Fatalf("outputs %+v", cov.Outputs)
		}
		sum := 0
		for i, o := range cov.Outputs {
			if o.Rect[0] != sum || o.Rect[3] != 2587 {
				t.Errorf("piece %d rect %v", i, o.Rect)
			}
			sum += o.Rect[2]
		}
		X := func(x float64) int { return int(x*float64(wantW)/cov.MM[0] + 0.5) }
		if sum != wantW || cov.Outputs[0].Rect[2] != X(214.5) || cov.Outputs[1].Rect[2] != X(214.5+spine)-X(214.5) {
			t.Errorf("pieces %+v (sum %d)", cov.Outputs, sum)
		}
		s01 := renderBySID(t, p, "s01")
		if s01.Px != [2]int{5067, 2587} || len(s01.Guides.Safety) != 4 || s01.Guides.Gutter != nil {
			t.Errorf("s01 %v guides %+v", s01.Px, s01.Guides)
		}
	}

	// Cover geometry: the source trim (196 mm high) fills the cut area (210 mm),
	// the 4.5 mm bleed lies outside it.
	p := mustPlan(t, a, SettingsInput{Preset: "hofmann-cuadrado-21x21", Endpapers: sp("skip")})
	cov := p.Renders[0]
	k := 210.0 / 196
	o := 4.5 / k
	if !near(cov.K, k, 1e-9) || !near(cov.Area[0], -o, 1e-6) || !near(cov.Area[1], -o, 1e-6) ||
		!near(cov.Area[2], 438.5/k, 1e-6) || !near(cov.Area[3], 219/k, 1e-6) {
		t.Errorf("cover k %v area %v", cov.K, cov.Area)
	}
	info := cov.Doc.Info
	if !near(info.Bleed, o, 1e-6) || !near(info.Trim[1], 196, 1e-6) || !near(info.Folds[0], 210/k, 1e-6) ||
		!near(info.Pages[1].Rect[2], 9.5/k, 1e-6) || !near(info.Trim[0], 429.5/k, 1e-6) {
		t.Errorf("cover info %+v", info)
	}
	// e450 (front title) keeps its offset from the front panel's centre:
	// source centre 199 + 29 + 27.9 + 71.05 = 326.95, panel centre 327.5.
	e450 := placementOf(t, cov, "e450")
	b := targetBBox(cov, e450.g.bbox())
	frontMid := (214.5 + 9.5 + 438.5 - 4.5) / 2
	if !near((b[0]+b[2])/2, frontMid+(326.95-327.5)*k, 0.01) || !near(b[1], 4.5+82.1*k, 0.01) {
		t.Errorf("e450 target bbox %v", b)
	}
	// e8 (spine text) is centred on the spine.
	e8 := placementOf(t, cov, "e8")
	b = targetBBox(cov, e8.g.bbox())
	if !near((b[0]+b[2])/2, 214.5+9.5/2+(-56+70.5-14.5)*k, 0.01) {
		t.Errorf("e8 target bbox %v", b)
	}
}

// bookA-like book (20 pages) onto the 20x15: 24 pages needed → 2 blank double pages.
func TestPlanHofmann20x15(t *testing.T) {
	a := testAnalysis(t, "export-fl20x15")
	p := mustPlan(t, a, SettingsInput{Preset: "hofmann-apaisado-20x15", Endpapers: sp("skip")})
	low := items(p, "page_count_low")
	if len(low) != 1 || low[0].FixLabel == nil || *low[0].FixLabel != "Add 2 blank double pages at the end" ||
		low[0].Fix["add_blank_spreads"] != 2 || !strings.Contains(low[0].Message, "needs at least 24") ||
		!strings.Contains(low[0].Message, "add pages in Hofmann") {
		t.Fatalf("page_count_low %+v", low)
	}
	p = mustPlan(t, a, SettingsInput{Preset: "hofmann-apaisado-20x15", Endpapers: sp("skip"), AddBlankSpreads: ip(2), CoverLayout: sp("three"), CoverHinges: bp(false)})
	if p.Target.PageCount != 24 || *p.Target.SpineMM != 7.1 || len(items(p, "page_count_low")) != 0 || p.Target.Mode != "adapt" {
		t.Fatalf("target %+v", p.Target)
	}
	if len(items(p, "hinges_dropped")) != 0 {
		t.Error("hinge 0: nothing is dropped")
	}
	cov := p.Renders[0]
	if cov.Px != [2]int{4915, 1878} || len(cov.Outputs) != 3 {
		t.Fatalf("cover %v %+v", cov.Px, cov.Outputs)
	}
	sum := 0
	for _, o := range cov.Outputs {
		if o.Rect[0] != sum {
			t.Errorf("piece %+v does not join", o)
		}
		sum += o.Rect[2]
	}
	if sum != 4915 {
		t.Errorf("pieces sum %d", sum)
	}
	files := []string{}
	for _, r := range p.Renders {
		for _, o := range r.Outputs {
			files = append(files, o.File)
		}
	}
	if got := strings.Join(files, " "); !strings.HasSuffix(got, "11_blank-1.png 12_blank-2.png") || !strings.HasPrefix(got, "00a_cover-back.png 00b_cover-spine.png 00c_cover-front.png 01_s01.png") {
		t.Errorf("files %s", got)
	}
	s01 := renderBySID(t, p, "s01")
	if s01.Px != [2]int{4831, 1878} {
		t.Errorf("s01 %v", s01.Px)
	}
	// Barcode keep-free zone: 25 × 10 mm, bottom 15 mm above the bottom cut,
	// right edge 10 mm from the spine. Nothing of this book is under it.
	if g := cov.Guides; g.Logo == nil || *g.Logo != (Box{169.5, 129.5, 25, 10}) || len(g.Hinges) != 0 || len(g.Cuts) != 2 {
		t.Errorf("guides %+v", cov.Guides)
	}
	if len(items(p, "logo_zone")) != 0 {
		t.Error("nothing is under the barcode")
	}
	// The same zone moved onto the spine photo e489 gives the finding.
	prod := *p.Settings.Product
	lg := *prod.Cover.Logo
	lg.Rect = [4]float64{200, 100, 25, 10}
	prod.Cover.Logo = &lg
	pz := mustPlan(t, a, SettingsInput{Preset: "hofmann-apaisado-20x15", Endpapers: sp("skip"), AddBlankSpreads: ip(2), Product: &prod})
	found := false
	for _, it := range items(pz, "logo_zone") {
		if it.Element != nil && *it.Element == "e489" && it.Level == LevelWarning &&
			strings.HasPrefix(it.Message, "Hofmann prints a barcode at the bottom right of the back cover") {
			found = true
		}
	}
	if !found {
		t.Errorf("logo_zone %+v", items(pz, "logo_zone"))
	}
	// e489 (spine photo reaching the source bleed at top and bottom) grows into
	// the cover bleed: it covers the canvas from top to bottom.
	e489 := placementOf(t, cov, "e489")
	b := targetBBox(cov, e489.g.bbox())
	if !e489.grown || b[1] > 0.001 || b[3] < 159-0.001 {
		t.Errorf("e489 grown %v target bbox %v", e489.grown, b)
	}
	// e172 (front title) stays centred on the front panel's cut part.
	k := 150.0 / 153
	e172 := targetBBox(cov, placementOf(t, cov, "e172").g.bbox())
	if !near((e172[0]+e172[2])/2, (204.5+7.1+416.1-4.5)/2+(325.5-326)*k, 0.01) {
		t.Errorf("e172 %v", e172)
	}
}

// Endpapers as single pages (docs/export.md §5.4, §13.6): 24 pages = 1 + 11
// double pages + 1; the images carry the 4.5 mm... of the book's own bleed on
// the outer edge, the top and the bottom, none at the glued edge.
func TestPlanHofmannSinglePages(t *testing.T) {
	a := testAnalysis(t, "export-fl20x15") // 10 double pages + front and back endpaper
	b := a.Project.Book
	pw, bl := b.Page.Width, b.Page.Bleed
	// The default of a Hofmann preset is "page": 2 + 20 = 22 pages, one blank double page makes 24.
	p := mustPlan(t, a, SettingsInput{Preset: "hofmann-apaisado-20x15", AddBlankSpreads: ip(1)})
	if p.Settings.Endpapers != "page" || p.Target.PageCount != 24 || len(items(p, "page_count_low")) != 0 {
		t.Fatalf("settings %q target %+v items %+v", p.Settings.Endpapers, p.Target, p.Preflight)
	}
	if len(items(p, "endpapers_single")) != 1 || *p.Target.SpineMM != 7.1 {
		t.Errorf("preflight %+v spine %v", p.Preflight, p.Target.SpineMM)
	}
	front, back := renderBySID(t, p, "endpaper-front"), renderBySID(t, p, "endpaper-back")
	// Hofmann's single page is half of its double page: 204.5 × 159 mm (R3).
	inner := *p.Target.InnerMM
	wantMM := [2]float64{inner[0] / 2, inner[1]}
	wantPx := [2]int{Px(wantMM[0], 300), Px(wantMM[1], 300)}
	if front.MM != wantMM || back.MM != wantMM || front.Px != wantPx || back.Px != wantPx || wantMM != [2]float64{204.5, 159} {
		t.Errorf("single page %v %v / %v %v, want %v %v", front.MM, front.Px, back.MM, back.Px, wantMM, wantPx)
	}
	// Mapped like the spreads; front page = right half: no bleed at x = 0.
	// Back page = left half: none at x = pw. The source width is pw + bl.
	s01 := renderBySID(t, p, "s01")
	if front.Mode != s01.Mode || back.Mode != s01.Mode || front.K != back.K {
		t.Errorf("modes %s %s %s k %v %v", front.Mode, back.Mode, s01.Mode, front.K, back.K)
	}
	if front.Area[0] != 0 || !near(front.Area[2], pw+bl, 1e-6) || !near(back.Area[0], -bl, 1e-6) || !near(back.Area[0]+back.Area[2], pw, 1e-6) {
		t.Errorf("areas %v %v", front.Area, back.Area)
	}
	if front.Outputs[0].File != "01_endpaper-front.png" || back.Outputs[0].File != "13_endpaper-back.png" ||
		front.TargetLabel != "First page (single)" || back.TargetLabel != "Last page (single)" {
		t.Errorf("files %q %q labels %q %q", front.Outputs[0].File, back.Outputs[0].File, front.TargetLabel, back.TargetLabel)
	}
	if s01.TargetLabel != "Double page 1 (pages 2-3)" {
		t.Errorf("s01 label %q", s01.TargetLabel)
	}
	// Left out: 20 pages, 2 blank double pages make 24 again.
	p = mustPlan(t, a, SettingsInput{Preset: "hofmann-apaisado-20x15", Endpapers: sp("skip"), AddBlankSpreads: ip(2)})
	if p.Target.PageCount != 24 || len(items(p, "endpapers_single")) != 0 {
		t.Errorf("skip: %+v", p.Target)
	}
}

// R3: a square 19×19 book on a landscape Hofmann product: the single pages are
// still half of the provider's double page, scaled by height like the spreads,
// with the horizontal gap on the outer edge only.
func TestPlanHofmannSinglePagesOtherSize(t *testing.T) {
	a := testAnalysis(t, "export-pb19")
	b := a.Project.Book
	pw, ph, bl := b.Page.Width, b.Page.Height, b.Page.Bleed
	p := mustPlan(t, a, SettingsInput{Preset: "hofmann-apaisado-20x15"})
	inner := *p.Target.InnerMM
	front, back, s01 := renderBySID(t, p, "endpaper-front"), renderBySID(t, p, "endpaper-back"), renderBySID(t, p, "s01")
	want := [2]float64{inner[0] / 2, inner[1]}
	if front.MM != want || back.MM != want || front.Px != [2]int{Px(want[0], 300), Px(want[1], 300)} {
		t.Fatalf("single page %v %v / %v, want %v", front.MM, front.Px, back.MM, want)
	}
	k := inner[1] / (ph + 2*bl) // the height decides, as for the spreads
	if front.Mode != s01.Mode || !near(front.K, k, 1e-9) || !near(back.K, k, 1e-9) || !near(s01.K, k, 1e-9) {
		t.Errorf("mode %s/%s k %v %v %v, want %v", front.Mode, s01.Mode, front.K, back.K, s01.K, k)
	}
	if front.Area[0] != 0 || !near(back.Area[0]+back.Area[2], pw, 1e-6) || !near(front.Area[2], want[0]/k, 1e-6) ||
		!near(front.Area[1], -bl, 1e-6) || !near(front.Area[3], ph+2*bl, 1e-6) {
		t.Errorf("areas %v %v", front.Area, back.Area)
	}
}

// R4: endpapers "page" with only one endpaper on: an odd page count that no
// blank double page can fix. A clear item instead of an endless step fix.
func TestPlanHofmannOneEndpaper(t *testing.T) {
	a := testAnalysis(t, "export-fl20x15")
	for _, e := range a.Project.Spreads {
		if e.ID == "endpaper-back" {
			e.Listed = false
		}
	}
	for blanks := 0; blanks <= 3; blanks++ {
		p := mustPlan(t, a, SettingsInput{Preset: "hofmann-apaisado-20x15", AddBlankSpreads: ip(blanks)})
		if p.Target.PageCount != 21+2*blanks || len(items(p, "endpapers_one_side")) != 1 {
			t.Fatalf("blanks %d: pages %d items %+v", blanks, p.Target.PageCount, p.Preflight)
		}
		for _, it := range items(p, "page_count_step") {
			if it.Fix != nil {
				t.Errorf("blanks %d: step fix offered %+v", blanks, it)
			}
		}
	}
	// Both on, or "skip": no such item.
	b := testAnalysis(t, "export-fl20x15")
	p := mustPlan(t, b, SettingsInput{Preset: "hofmann-apaisado-20x15", AddBlankSpreads: ip(1)})
	if len(items(p, "endpapers_one_side")) != 0 || len(items(p, "page_count_step")) != 0 {
		t.Errorf("both: %+v", p.Preflight)
	}
	p = mustPlan(t, a, SettingsInput{Preset: "hofmann-apaisado-20x15", Endpapers: sp("skip"), AddBlankSpreads: ip(2)})
	if len(items(p, "endpapers_one_side")) != 0 {
		t.Errorf("skip: %+v", p.Preflight)
	}
}

// R5: an unreadable back endpaper is reported, not rendered (it panicked).
func TestPlanUnreadableBackEndpaper(t *testing.T) {
	a := testAnalysis(t, "export-fl20x15")
	for _, e := range a.Project.Spreads {
		if e.ID == "endpaper-back" {
			e.Spread = nil
		}
	}
	for _, ep := range []string{"page", "inner"} {
		in := SettingsInput{Preset: "fotoprix-fotolibro-20x15", Endpapers: sp(ep)}
		if ep == "page" {
			in = SettingsInput{Preset: "hofmann-apaisado-20x15"}
		}
		p := mustPlan(t, a, in)
		if len(p.Preflight) == 0 {
			t.Fatalf("%s: no preflight", ep)
		}
		found := false
		for _, it := range p.Preflight {
			if it.SID != nil && *it.SID == "endpaper-back" && it.Level == LevelError {
				found = true
			}
		}
		for _, r := range p.Renders {
			if r.Doc.ID == "endpaper-back" {
				t.Errorf("%s: unreadable endpaper rendered", ep)
			}
		}
		if !found {
			t.Errorf("%s: no unreadable item %+v", ep, p.Preflight)
		}
	}
}
