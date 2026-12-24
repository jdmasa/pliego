package export

import (
	"math"
	"path/filepath"
	"strings"
	"testing"

	"pliego/internal/project"
)

func testAnalysis(t *testing.T, name string) *project.Analysis {
	t.Helper()
	dir := filepath.Join("..", "..", "testdata", "export", name)
	a, err := project.Analyze(dir, name, nil)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func mustPlan(t *testing.T, a *project.Analysis, in SettingsInput) *Plan {
	t.Helper()
	tab, err := Presets()
	if err != nil {
		t.Fatal(err)
	}
	p, err := BuildPlan(a, a.Project.ID, tab, in)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func ip(v int) *int               { return &v }
func sp(v string) *string         { return &v }
func bp(v bool) *bool             { return &v }
func fp(v float64) *float64       { return &v }
func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

func renderBySID(t *testing.T, p *Plan, sid string) *Render {
	t.Helper()
	for _, r := range p.Renders {
		if r.Doc.ID == sid {
			return r
		}
	}
	t.Fatalf("no render %s", sid)
	return nil
}

func placementOf(t *testing.T, r *Render, eid string) placement {
	t.Helper()
	for _, pl := range r.place {
		if pl.src.ID == eid {
			return pl
		}
	}
	t.Fatalf("no element %s in %s", eid, r.Doc.ID)
	return placement{}
}

// targetBBox is an element's bbox in target mm.
func targetBBox(r *Render, b BBox) BBox {
	k, vx, vy := r.K, r.Area[0], r.Area[1]
	return BBox{k * (b[0] - vx), k * (b[1] - vy), k * (b[2] - vx), k * (b[3] - vy)}
}

func items(p *Plan, code string) []PreflightItem {
	var out []PreflightItem
	for _, it := range p.Preflight {
		if it.Code == code {
			out = append(out, it)
		}
	}
	return out
}

func checkBBox(t *testing.T, what string, got BBox, want ...float64) {
	t.Helper()
	for i, w := range want {
		if !math.IsNaN(w) && !near(got[i], w, 0.011) {
			t.Errorf("%s: bbox %v, want %v", what, got, want)
			return
		}
	}
}

var nan = math.NaN()

// §7.1: bookA geometry onto FotoPrix Fotolibro 20x15.
func TestPlanFotolibro(t *testing.T) {
	a := testAnalysis(t, "export-fl20x15")
	p := mustPlan(t, a, SettingsInput{Preset: "fotoprix-fotolibro-20x15", AddBlankSpreads: ip(3)})
	if p.Target.PageCount != 26 || *p.Target.SpineMM != 10 || p.Target.Mode != "scale" {
		t.Fatalf("target %+v", p.Target)
	}
	if p.Totals.Renders != 14 || p.Totals.Files != 14 || p.Totals.Pixels != 117893204 || p.Totals.Rows != 24843 || p.Totals.EstimatedBytes != 353679612 {
		t.Errorf("totals %+v", p.Totals)
	}
	want := []string{"00_cover.png", "01_s01.png", "02_s02.png", "03_s03.png", "04_s04.png", "05_s05.png", "06_s06.png",
		"07_s07.png", "08_s08.png", "09_s09.png", "10_s10.png", "11_blank-1.png", "12_blank-2.png", "13_blank-3.png"}
	for i, r := range p.Renders {
		if r.N != i || r.Outputs[0].File != want[i] {
			t.Errorf("render %d: n %d file %s, want %s", i, r.N, r.Outputs[0].File, want[i])
		}
	}
	s01 := renderBySID(t, p, "s01")
	if s01.Px != [2]int{4724, 1772} || !near(s01.K, 400.0/408, 1e-9) || s01.Area != (Box{-3, -3, 408, 153}) {
		t.Errorf("s01 %v k %v area %v", s01.Px, s01.K, s01.Area)
	}
	checkBBox(t, "e176", targetBBox(s01, placementOf(t, s01, "e176").g.bbox()), 18.04, 17.94, 167.84, 130.29)
	checkBBox(t, "e428", targetBBox(s01, placementOf(t, s01, "e428").g.bbox()), 225.59, 56.57, 377.35, 90.20)
	s08 := renderBySID(t, p, "s08")
	checkBBox(t, "e452", targetBBox(s08, placementOf(t, s08, "e452").g.bbox()), -23.43, nan, 400.0, nan)

	cov := p.Renders[0]
	if cov.Px != [2]int{5020, 1807} || cov.Mode != "panels" || cov.K != 1 || cov.Area != (Box{0, 0, 425, 153}) {
		t.Fatalf("cover %v %s %v %v", cov.Px, cov.Mode, cov.K, cov.Area)
	}
	e489 := placementOf(t, cov, "e489")
	if e489.zone != "spine" || !near(e489.g.X, 202.4, 1e-9) || !near(e489.g.X+e489.g.W, 223.1, 1e-9) || e489.grown {
		t.Errorf("e489 %+v", e489)
	}
	e425 := placementOf(t, cov, "e425")
	checkBBox(t, "e425", e425.g.bbox(), 204.8, nan, 236.8, nan)
	if !near(e425.g.X, 122.8, 1e-9) || e425.el.Origin != [2]float64{0, 0} || e425.el.X != 122.8 {
		t.Errorf("e425 x %v el %v %v", e425.g.X, e425.el.X, e425.el.Origin)
	}
	e172 := placementOf(t, cov, "e172")
	checkBBox(t, "e172", e172.g.bbox(), 225.25, nan, 416.25, nan)
	info := cov.Doc.Info
	if info.Trim != [2]float64{425, 153} || info.Bleed != 0 || info.Folds[0] != 207.5 || info.Folds[1] != 217.5 ||
		info.Pages[1].Rect != (Box{207.5, 0, 10, 153}) || info.BleedBox != (Box{0, 0, 425, 153}) {
		t.Errorf("cover info %+v", info)
	}
	if g := cov.Guides; g.Logo == nil || *g.Logo != (Box{93, 138, 21, 7}) || g.Hinges[0] != [2]float64{189.5, 18} || g.Hinges[1] != [2]float64{217.5, 18} {
		t.Errorf("guides %+v", cov.Guides)
	}
	if len(items(p, "logo_zone")) != 0 {
		t.Error("nothing is under the logo")
	}
	hinge := items(p, "cover_hinge")
	found := false
	for _, it := range hinge {
		if *it.Element == "e425" {
			found = true
		}
	}
	if !found {
		t.Errorf("cover_hinge for e425 missing: %v", hinge)
	}
	low := items(p, "low_resolution")
	if len(low) == 0 || *low[0].Element != "e176" || low[0].Value != 71 || low[0].Where != "Pages 1-2" {
		t.Errorf("low_resolution %+v", low)
	}
	if g := items(p, "crosses_gutter"); len(g) != 1 || *g[0].Element != "e452" {
		t.Errorf("crosses_gutter %+v", g)
	}
	for _, code := range []string{"endpapers_skipped", "mapping_used", "cover_relayout", "missing_font"} {
		if len(items(p, code)) == 0 {
			t.Errorf("no %s", code)
		}
	}
	if len(items(p, "page_count_low")) != 0 || len(items(p, "split_by_cut")) != 0 {
		t.Error("unexpected page_count_low or split_by_cut")
	}
	if it := items(p, "cover_relayout"); len(it) != 1 || it[0].Message != "The cover is rearranged for the new size: back cover, spine and front cover each keep their content. The spine is 1.00 cm (for 26 pages)." {
		t.Errorf("cover_relayout %+v", it)
	}
	// Blank pages: background colour, no elements, no page numbers.
	bl := p.Renders[13]
	if bl.Kind != "blank" || bl.SID != nil || bl.Doc.ID != "blank-3" || len(bl.Doc.Spread.Elements) != 0 ||
		bl.Doc.Spread.Background.Fill.Color != "#ffffffff" || bl.Doc.Info.Pages[0].Number != nil {
		t.Errorf("blank %+v", bl.Doc)
	}
	// Inner guides.
	if g := s01.Guides; len(g.Safety) != 4 || g.Gutter == nil || *g.Gutter != (Box{195, 0, 10, 150}) {
		t.Errorf("inner guides %+v", s01.Guides)
	}

	// Without the fix: page_count_low with its one-click fix.
	p0 := mustPlan(t, a, SettingsInput{Preset: "fotoprix-fotolibro-20x15"})
	low0 := items(p0, "page_count_low")
	if len(low0) != 1 || low0[0].Fix["add_blank_spreads"] != 3 || *low0[0].FixLabel != "Add 3 blank double pages at the end" {
		t.Errorf("page_count_low %+v", low0)
	}
	if p0.Target.PageCount != 20 || p0.Renders[0].Px != [2]int{5017, 1807} {
		t.Errorf("20 pages: %d %v", p0.Target.PageCount, p0.Renders[0].Px)
	}
	if p0.PlanHash == p.PlanHash {
		t.Error("plan hash does not depend on the settings")
	}
	if again := mustPlan(t, a, SettingsInput{Preset: "fotoprix-fotolibro-20x15", AddBlankSpreads: ip(3)}); again.PlanHash != p.PlanHash {
		t.Error("plan hash is not stable")
	}

	// Three-image cover, with and without hinges (§6).
	p3 := mustPlan(t, a, SettingsInput{Preset: "fotoprix-fotolibro-20x15", AddBlankSpreads: ip(3), CoverLayout: sp("three")})
	o := p3.Renders[0].Outputs
	if len(o) != 3 || o[0].File != "00a_cover-back.png" || o[1].File != "00b_cover-spine.png" || o[2].File != "00c_cover-front.png" ||
		o[0].Rect != [4]int{0, 0, 2451, 1807} || o[1].Rect != [4]int{2451, 0, 118, 1807} || o[2].Rect != [4]int{2569, 0, 2451, 1807} {
		t.Errorf("three-image outputs %+v", o)
	}
	if o[0].MM != [2]float64{207.5, 153} || o[1].MM != [2]float64{10, 153} {
		t.Errorf("piece mm %v %v", o[0].MM, o[1].MM)
	}
	split := items(p3, "split_by_cut")
	ids := map[string]bool{}
	for _, it := range split {
		ids[*it.Element] = true
	}
	if !ids["e489"] || !ids["e425"] || len(split) != 2 {
		t.Errorf("split_by_cut %+v", split)
	}
	for _, it := range split {
		if !strings.Contains(it.Message, "reaches over the spine into the back and front covers. It is split between 00a_cover-back.png, 00b_cover-spine.png and 00c_cover-front.png") {
			t.Errorf("split_by_cut message %q", it.Message)
		}
	}
	if msg := low0[0].Message; !strings.Contains(msg, "needs at least 26. Add 3 blank double pages at the end (in the background colour)") {
		t.Errorf("page_count_low message %q", msg)
	}
	pn := mustPlan(t, a, SettingsInput{Preset: "fotoprix-fotolibro-20x15", AddBlankSpreads: ip(3), CoverLayout: sp("three"), CoverHinges: bp(false)})
	o = pn.Renders[0].Outputs
	if o[0].Rect != [4]int{0, 0, 2238, 1807} || o[1].Rect != [4]int{2451, 0, 118, 1807} || o[2].Rect != [4]int{2782, 0, 2238, 1807} {
		t.Errorf("no-hinge outputs %+v", o)
	}
	hd := items(pn, "hinges_dropped")
	var infoSeen, warnSeen bool
	for _, it := range hd {
		if it.Level == LevelInfo && it.Message == "The 1.8 cm strips next to the spine are left out of the three images." {
			infoSeen = true
		}
		if it.Level == LevelWarning {
			warnSeen = true
		}
	}
	if !infoSeen || !warnSeen {
		t.Errorf("hinges_dropped %+v", hd)
	}

	// Endpapers as double pages.
	pe := mustPlan(t, a, SettingsInput{Preset: "fotoprix-fotolibro-20x15", AddBlankSpreads: ip(3), Endpapers: sp("inner")})
	if pe.Target.PageCount != 30 || pe.Renders[1].Kind != "endpaper-front" || pe.Renders[len(pe.Renders)-1].Kind != "endpaper-back" ||
		pe.Renders[len(pe.Renders)-2].Kind != "blank" || len(items(pe, "endpapers_as_pages")) != 1 || len(items(pe, "endpapers_skipped")) != 0 {
		t.Errorf("inner endpapers: %d renders, pages %d", len(pe.Renders), pe.Target.PageCount)
	}
	ef := pe.Renders[1]
	if ef.Px != [2]int{4724, 1772} || ef.Doc.Info.BleedBox != (Box{-3, -3, 207, 153}) {
		t.Errorf("front endpaper %v %v", ef.Px, ef.Doc.Info.BleedBox)
	}

	// only: numbering stays that of the full export.
	po := mustPlan(t, a, SettingsInput{Preset: "fotoprix-fotolibro-20x15", AddBlankSpreads: ip(3), Only: []string{"s08", "blank-2"}})
	if len(po.Renders) != 2 || po.Renders[0].N != 0 || po.Renders[0].Outputs[0].File != "08_s08.png" || po.Renders[1].Outputs[0].File != "12_blank-2.png" {
		t.Errorf("only: %+v", po.Renders)
	}
}

// §7.2: 2024 geometry onto FotoPrix ProBook 21x21.
func TestPlanProBook(t *testing.T) {
	a := testAnalysis(t, "export-pb19")
	p := mustPlan(t, a, SettingsInput{Preset: "fotoprix-probook-21x21"})
	if p.Target.PageCount != 50 || *p.Target.SpineMM != 29.8 || p.Target.Mode != "adapt" || len(p.Renders) != 26 {
		t.Fatalf("target %+v renders %d", p.Target, len(p.Renders))
	}
	s01 := renderBySID(t, p, "s01")
	if s01.Px != [2]int{4961, 2386} || !near(s01.K, 1.030612, 1e-6) || !near(s01.Area[0], -13.762, 1e-3) || !near(s01.Area[2], 407.525, 1e-3) || s01.Area[3] != 196 {
		t.Errorf("s01 %v k %v area %v", s01.Px, s01.K, s01.Area)
	}
	checkBBox(t, "e511", targetBBox(s01, placementOf(t, s01, "e511").g.bbox()), 30.67, 19.89, 202.17, 148.51)
	checkBBox(t, "e512", targetBBox(s01, placementOf(t, s01, "e512").g.bbox()), 247.10, 19.89, 368.71, 182.11)
	checkBBox(t, "e514", targetBBox(s01, placementOf(t, s01, "e514").g.bbox()), 30.67, 155.62, 202.17, 182.11)
	s12 := renderBySID(t, p, "s12")
	e645 := placementOf(t, s12, "e645")
	if e645.grown {
		t.Error("text grew")
	}
	checkBBox(t, "e645", targetBBox(s12, e645.g.bbox()), 244.32, nan, 408.91, nan)
	// Growth: a full-bleed photo and a photo ending at the trim edge.
	e600 := placementOf(t, renderBySID(t, p, "s02"), "e600")
	if !e600.grown || !near(e600.el.X, -13.762376, 1e-6) || !near(e600.el.W, 407.524752, 1e-6) || e600.el.Y != -3 || e600.el.H != 196 {
		t.Errorf("e600 %+v", e600.el)
	}
	e610 := placementOf(t, renderBySID(t, p, "s03"), "e610")
	if !e610.grown || !near(e610.el.X, -13.762376, 1e-6) || !near(e610.el.W, 203.762376, 1e-6) {
		t.Errorf("e610 x %v w %v", e610.el.X, e610.el.W)
	}
	if g := items(p, "grown"); len(g) != 2 {
		t.Errorf("grown %+v", g)
	}
	// The mapped doc carries the grown element; the source is untouched.
	s02 := renderBySID(t, p, "s02")
	if s02.Doc.Spread.Elements[0].W != r6(407.524752) || a.Project.Entry("s02").Spread.Elements[0].W != 386 {
		t.Error("mapped doc vs source")
	}
	if s02.Doc.Info.BleedBox != s02.Area {
		t.Errorf("bleed_box %v area %v", s02.Doc.Info.BleedBox, s02.Area)
	}

	cov := p.Renders[0]
	if cov.Px != [2]int{5513, 2463} || !near(cov.K, 1.063776, 1e-6) || !near(cov.Area[2], 438.814, 1e-3) {
		t.Fatalf("cover %v %v %v", cov.Px, cov.K, cov.Area)
	}
	checkBBox(t, "e450", targetBBox(cov, placementOf(t, cov, "e450").g.bbox()), 281.38, 87.34, 432.55, 116.48)
	b8 := targetBBox(cov, placementOf(t, cov, "e8").g.bbox())
	if !near((b8[0]+b8[2])/2, 233.40, 0.011) {
		t.Errorf("e8 centre %v", (b8[0]+b8[2])/2)
	}
	checkBBox(t, "e8", b8, 230.21, nan, 236.59, nan)
	p3 := mustPlan(t, a, SettingsInput{Preset: "fotoprix-probook-21x21", CoverLayout: sp("three")})
	o := p3.Renders[0].Outputs
	if o[0].Rect[2] != 2581 || o[1].Rect[0] != 2581 || o[1].Rect[2] != 351 || o[2].Rect[0] != 2932 || o[2].Rect[2] != 2581 {
		t.Errorf("cuts %+v", o)
	}
	pn := mustPlan(t, a, SettingsInput{Preset: "fotoprix-probook-21x21", CoverLayout: sp("three"), CoverHinges: bp(false)})
	o = pn.Renders[0].Outputs
	if o[0].Rect[2] != 2368 || o[2].Rect[0] != 3145 || o[2].Rect[0]+o[2].Rect[2] != 5513 {
		t.Errorf("no-hinge cuts %+v", o)
	}
	if len(items(p, "endpapers_skipped")) != 1 {
		t.Error("endpapers_skipped missing")
	}
	pi := mustPlan(t, a, SettingsInput{Preset: "fotoprix-probook-21x21", Endpapers: sp("inner")})
	if pi.Target.PageCount != 54 || len(items(pi, "page_count_high")) != 0 {
		t.Errorf("inner endpapers: %d pages", pi.Target.PageCount)
	}
	pf := mustPlan(t, a, SettingsInput{Preset: "fotoprix-probook-21x21", Mapping: sp("fill")})
	if r := renderBySID(t, pf, "s01"); !near(r.K, 1.088083, 1e-6) || r.Mode != "fill" {
		t.Errorf("fill k %v", r.K)
	}
	pt := mustPlan(t, a, SettingsInput{Preset: "fotoprix-probook-21x21", Mapping: sp("fit")})
	if r := renderBySID(t, pt, "s02"); placementOf(t, r, "e600").grown || r.Mode != "fit" {
		t.Error("fit must not grow")
	}
	p600 := mustPlan(t, a, SettingsInput{Preset: "fotoprix-probook-21x21", DPI: ip(600)})
	if p600.Renders[0].Px != [2]int{11027, 4925} || len(items(p600, "too_large")) != 0 {
		t.Errorf("600 dpi cover %v", p600.Renders[0].Px)
	}
	p1200 := mustPlan(t, a, SettingsInput{Preset: "fotoprix-probook-21x21", DPI: ip(1200)})
	if len(items(p1200, "too_large")) == 0 {
		t.Error("1200 dpi cover is over 100 Mpx: too_large expected")
	}
	ps := mustPlan(t, a, SettingsInput{Preset: "fotoprix-probook-21x21", SpineMM: fp(31)})
	if ps.Renders[0].MM[0] != 468 {
		t.Errorf("fixed spine: %v", ps.Renders[0].MM)
	}
}

// §3.4: book-size presets on the bookA geometry.
func TestPlanGeneric(t *testing.T) {
	a := testAnalysis(t, "export-fl20x15")
	p := mustPlan(t, a, SettingsInput{Preset: "generic-bleed"})
	if p.Renders[0].Px != [2]int{5232, 1949} || renderBySID(t, p, "s01").Px != [2]int{4819, 1807} || p.Renders[0].Outputs[0].File != "00_cover.tif" {
		t.Errorf("bleed: cover %v", p.Renders[0].Px)
	}
	if p.Renders[1].Kind != "endpaper-front" || p.Renders[1].Px != [2]int{4819, 1807} || p.Renders[1].Doc.Info.BleedBox != (Box{-3, -3, 207, 153}) {
		t.Errorf("sheet endpaper %+v", p.Renders[1].Doc.Info)
	}
	if len(p.Renders) != 13 || p.Renders[12].Kind != "endpaper-back" || p.Renders[12].Outputs[0].File != "12_endpaper-back.tif" {
		t.Errorf("renders %d", len(p.Renders))
	}
	pt := mustPlan(t, a, SettingsInput{Preset: "generic-trim"})
	if pt.Renders[0].Px != [2]int{5091, 1807} || renderBySID(t, pt, "s01").Px != [2]int{4748, 1736} {
		t.Errorf("trim: cover %v", pt.Renders[0].Px)
	}
	pp := mustPlan(t, a, SettingsInput{Preset: "generic-pages"})
	r := renderBySID(t, pp, "s01")
	if r.Kind != "page" || len(r.Outputs) != 2 || r.Outputs[0].File != "02_s01-left.tif" || r.Outputs[1].File != "02_s01-right.tif" ||
		r.Outputs[0].Rect[2] != 2445 || r.Outputs[1].Rect[2] != 2445 || r.Outputs[1].Rect[0]+r.Outputs[1].Rect[2] != r.Px[0] {
		t.Errorf("single pages %+v", r.Outputs)
	}
	c := pp.Renders[0]
	if len(c.Outputs) != 3 || c.Outputs[0].Rect[2] != Px(216, 300) || c.Outputs[0].File != "00a_cover-back.tif" {
		t.Errorf("generic three-image cover %+v", c.Outputs)
	}
	if pp.Renders[1].Px != [2]int{2445, 1807} {
		t.Errorf("page endpaper %v", pp.Renders[1].Px)
	}
	for _, it := range p.Preflight {
		if it.Code == "page_count_low" || it.Code == "mapping_used" {
			t.Errorf("product item on a book preset: %s", it.Code)
		}
	}
}

func TestSettingsValidation(t *testing.T) {
	a := testAnalysis(t, "export-fl20x15")
	tab, _ := Presets()
	bad := []SettingsInput{
		{Preset: "nope"},
		{Preset: "fotoprix-fotolibro-20x15", Format: sp("tiff")},
		{Preset: "generic-bleed", DPI: ip(50)},
		{Preset: "generic-bleed", DPI: ip(1201)},
		{Preset: "generic-bleed", AddBlankSpreads: ip(1)},
		{Preset: "fotoprix-fotolibro-20x15", AddBlankSpreads: ip(101)},
		{Preset: "fotoprix-fotolibro-20x15", Mapping: sp("stretch")},
		{Preset: "fotoprix-fotolibro-20x15", Endpapers: sp("sheet")},
		{Preset: "fotoprix-fotolibro-20x15", CoverLayout: sp("two")},
		{Preset: "fotoprix-fotolibro-20x15", SpineMM: fp(-1)},
		{Preset: "fotoprix-fotolibro-20x15", EdgeTolerance: fp(6)},
		{Preset: "fotoprix-fotolibro-20x15", Only: []string{"../x"}},
		{Preset: "fotoprix-fotolibro-20x15", Product: &ProductGeometry{}},
		{Preset: "generic-bleed", Book: &BookArea{Area: "none"}},
	}
	for i, in := range bad {
		if _, err := BuildPlan(a, "x", tab, in); err == nil {
			t.Errorf("case %d accepted: %+v", i, in)
		} else if _, ok := err.(*SettingsError); !ok {
			t.Errorf("case %d: %T %v", i, err, err)
		}
	}
	g := *tab.Find("fotoprix-fotolibro-20x15").Product
	g.Inner.Width, g.Inner.Height = 300, 200
	p, err := BuildPlan(a, "x", tab, SettingsInput{Preset: "fotoprix-fotolibro-20x15", Product: &g})
	if err != nil || p.Renders[1].MM != [2]float64{300, 200} || p.Renders[1].Mode != "adapt" {
		t.Errorf("edited product: %v", err)
	}
	if tab.Find("fotoprix-fotolibro-20x15").Product.Inner.Width != 400 {
		t.Error("the preset was modified")
	}
}

func TestPresets(t *testing.T) {
	tab, err := Presets()
	if err != nil {
		t.Fatal(err)
	}
	if len(tab.Presets) != 7 {
		t.Fatalf("%d presets", len(tab.Presets))
	}
	if s := tab.Suggest("Fotolibro Plus 20x15"); s.ID != "fotoprix-fotolibro-20x15" {
		t.Errorf("suggest %s", s.ID)
	}
	if s := tab.Suggest("probook 19x19"); s.ID != "fotoprix-probook-21x21" {
		t.Errorf("suggest %s", s.ID)
	}
	if s := tab.Suggest("Something else"); s.ID != "generic-bleed" {
		t.Errorf("suggest %s", s.ID)
	}
	fl := tab.Find("fotoprix-fotolibro-20x15")
	d := fl.Derived
	if *d.InnerPx != [2]int{4724, 1772} || *d.SpineMinMM != 10 || *d.SpineMaxMM != 15 || *d.CoverMinPx != [2]int{5020, 1807} || *d.ReferencePx != [2]int{5728, 2280} {
		t.Errorf("fotolibro derived %+v", d)
	}
	pb := tab.Find("fotoprix-probook-21x21")
	c := pb.Product.Cover
	if c.SpineFor(40) != 25 || c.SpineFor(50) != 29.8 || c.SpineFor(60) != 34.5 || Px(c.Width(29.8), 300) != 5513 || *pb.Derived.ReferencePx != [2]int{6360, 2864} {
		t.Errorf("probook spine %v %v %v", c.SpineFor(40), c.SpineFor(50), c.SpineFor(60))
	}
	if fl.Product.Cover.SpineFor(20) != 9.8 || Px(fl.Product.Cover.Width(15), 300) != 5079 {
		t.Error("fotolibro spine")
	}
	for _, p := range tab.Presets {
		if p.Target == "product" && contains(p.Formats, "tiff") {
			t.Errorf("%s offers TIFF (FotoPrix accepts PNG and JPEG only)", p.ID)
		}
	}
	bad := []string{
		"version: 2\npresets: []",
		"version: 1\npresets: []",
		"version: 1\npresets:\n  - {id: A, name: x, target: book, book: {area: bleed}, formats: [png], format: png, dpi: 300, cover_layouts: [one], cover_layout: one, endpapers_options: [sheet], endpapers: sheet}",
		"version: 1\npresets:\n  - {id: a, name: x, target: book, book: {area: bleed}, formats: [gif], format: gif, dpi: 300, cover_layouts: [one], cover_layout: one, endpapers_options: [sheet], endpapers: sheet}",
		"version: 1\npresets:\n  - {id: a, name: x, target: book, book: {area: bleed}, formats: [png], format: jpeg, dpi: 300, cover_layouts: [one], cover_layout: one, endpapers_options: [sheet], endpapers: sheet}",
	}
	for i, y := range bad {
		if _, err := ParsePresets([]byte(y)); err == nil {
			t.Errorf("bad table %d accepted", i)
		}
	}
}
