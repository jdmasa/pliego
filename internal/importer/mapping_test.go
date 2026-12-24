package importer

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"pliego/internal/pha"
)

func near(a, b, eps float64) bool { return math.Abs(a-b) <= eps }

// .PhA Rotation is counter-clockwise; Pliego rotation is clockwise. The
// FotoLibro dial "30" (30° clockwise on screen, test T03) is stored as 330.
func TestRotationSign(t *testing.T) {
	cases := []struct {
		pha  int32
		want float64
	}{{0, 0}, {330, 30}, {30, -30}, {90, -90}, {270, 90}, {180, 180}, {5, -5}, {355, 5}}
	for _, c := range cases {
		if got := RotationFromPhA(c.pha); got != c.want {
			t.Errorf("RotationFromPhA(%d) = %v, want %v", c.pha, got, c.want)
		}
		if back := RotationToPhA(c.want); back != c.pha%360 {
			t.Errorf("RotationToPhA(%v) = %d, want %d", c.want, back, c.pha)
		}
	}
}

// T03: bbox (-261,-863,4062,2764), unrotated 3861x1959, Rotation 330.
func TestLayerBoxT03(t *testing.T) {
	l := &pha.Layer{Left: -261, Top: -863, Right: 4062, Bottom: 2764, Width: 3861, Height: 1959, HasSize: true, Rotation: 330}
	b := LayerBox(l, units{254})
	if !near(b.X, -3, 1e-9) || !near(b.Y, -2.9, 1e-9) || b.W != 386.1 || b.H != 195.9 || b.Rotation != 30 {
		t.Fatalf("box = %+v", b)
	}
	bb := BBox(l, units{254})
	if bb != [4]float64{-26.1, -86.3, 432.3, 362.7} {
		t.Fatalf("bbox = %v", bb)
	}
	// The rotated box's bounding box is the stored bbox (cos/sin formula, ±1 px).
	r := 30 * math.Pi / 180
	bw := b.W*math.Cos(r) + b.H*math.Sin(r)
	bh := b.W*math.Sin(r) + b.H*math.Cos(r)
	if !near(bw, bb[2], 0.15) || !near(bh, bb[3], 0.15) {
		t.Fatalf("rotated bbox %.2f x %.2f vs stored %v", bw, bh, bb)
	}
}

func TestOpacity(t *testing.T) {
	if Opacity(255) != 1 || Opacity(128) != 0.502 || Opacity(0) != 0 || Opacity(300) != 1 {
		t.Fatal("opacity mapping")
	}
	for v := int32(0); v <= 255; v++ {
		if back := int32(math.Round(Opacity(v) * 255)); back != v {
			t.Fatalf("Transparency %d -> %v -> %d", v, Opacity(v), back)
		}
	}
}

// Trim -> zoom/focus is lossless: Pliego's window equals FotoLibro's
// centred cover-fit of the frame aspect inside the Trim window.
func TestTrimToCropRoundTrip(t *testing.T) {
	cases := []struct {
		trim   pha.Rect
		iw, ih int
		fw, fh float64
	}{
		{pha.Rect{}, 3000, 2000, 386, 196},                     // T01: automatic cover-fit
		{pha.Rect{147, 147, 2852, 1852}, 3000, 2000, 386, 196}, // T04a
		{pha.Rect{286, 0, 4285, 2999}, 4608, 3000, 152.8, 114.6},
		{pha.Rect{-696, -879, 2731, 3447}, 2036, 2569, 154.7, 116},  // bookA 182: zoomed out
		{pha.Rect{-579, -434, 5699, 4274}, 5120, 3840, 178.7, 127},  // bookA 487
		{pha.Rect{100, 50, 900, 1200}, 1000, 1500, 50, 120},         // portrait frame
		{pha.Rect{0, 0, 419, 467}, 420, 468, 152.8, 114.6},          // bookA 176 style
		{pha.Rect{-200, 300, 1800, 1300}, 2000, 1500, 100.3, 100.7}, // pan off the left edge
	}
	for _, c := range cases {
		crop, ok := TrimToCrop(c.trim, c.iw, c.ih, c.fw, c.fh)
		if !ok {
			t.Fatalf("%v: not ok", c.trim)
		}
		fw, fh := int(math.Round(c.fw*1000)), int(math.Round(c.fh*1000))
		x0, y0, x1, y1, _ := pha.VisibleWindow(c.trim, c.iw, c.ih, fw, fh)
		// Exact parameters reproduce the window exactly.
		a0, b0, a1, b1 := CropWindow(c.iw, c.ih, c.fw, c.fh, crop.Zoom, crop.Focus)
		for _, d := range [][2]float64{{a0, x0}, {b0, y0}, {a1, x1}, {b1, y1}} {
			if !near(d[0], d[1], 1e-6) {
				t.Fatalf("%v: window %v,%v,%v,%v vs FotoLibro %v,%v,%v,%v", c.trim, a0, b0, a1, b1, x0, y0, x1, y1)
			}
		}
		// The written values (4 decimals) stay within half a source pixel.
		z := roundTo(crop.Zoom, 4)
		f := [2]float64{roundTo(crop.Focus[0], 4), roundTo(crop.Focus[1], 4)}
		a0, b0, a1, b1 = CropWindow(c.iw, c.ih, c.fw, c.fh, z, f)
		for _, d := range [][2]float64{{a0, x0}, {b0, y0}, {a1, x1}, {b1, y1}} {
			if !near(d[0], d[1], 0.5) {
				t.Fatalf("%v: rounded window off by more than 0.5 px: %v vs %v", c.trim, d[0], d[1])
			}
		}
	}
	// Zero Trim = zoom 1, focus centre, exactly.
	c, _ := TrimToCrop(pha.Rect{}, 3000, 2000, 386, 196)
	if c.Zoom != 1 || c.Focus != [2]float64{0.5, 0.5} || c.Outside {
		t.Fatalf("zero trim = %+v", c)
	}
	// T04a: zoom = 3000/2706, centred.
	c, _ = TrimToCrop(pha.Rect{147, 147, 2852, 1852}, 3000, 2000, 386, 196)
	if !near(c.Zoom, 3000.0/2706, 1e-9) || !near(c.Focus[0], 0.5, 1e-12) || !near(c.Focus[1], 0.5, 1e-12) {
		t.Fatalf("T04a = %+v", c)
	}
	// bookA 182 reaches past the photo's sides.
	c, _ = TrimToCrop(pha.Rect{-696, -879, 2731, 3447}, 2036, 2569, 154.7, 116)
	if !c.Outside || c.Zoom >= 1 {
		t.Fatalf("bookA 182 = %+v", c)
	}
}

func TestOrientedSize(t *testing.T) {
	if w, h := OrientedSize(4000, 3000, 6); w != 3000 || h != 4000 {
		t.Fatal("orientation 6 swaps")
	}
	if w, h := OrientedSize(4000, 3000, 3); w != 4000 || h != 3000 {
		t.Fatal("orientation 3 keeps")
	}
}

func TestColors(t *testing.T) {
	cases := map[string]string{
		"clRed": "#ff0000", "clBlack": "#000000", "clWindowText": "#000000", "clWhite": "#ffffff",
		"clGray": "#808080", "$000000FF": "#ff0000", "$00FF0000": "#0000ff", "255": "#ff0000", "": "#000000",
	}
	for in, want := range cases {
		st, ok := StyleFromRun(pha.RunStyle{Color: in})
		if !ok || st.Color != want {
			t.Errorf("colour %q = %q (ok %v), want %q", in, st.Color, ok, want)
		}
	}
	if _, ok := StyleFromRun(pha.RunStyle{Color: "clNoSuchColour"}); ok {
		t.Error("an unknown colour name must be reported")
	}
	if ColorRGB(pha.Color(0x00FFFFFF)) != "#ffffff" || ColorRGB(pha.Color(0xFFFEFEFE)) != "#fefefe" || ColorRGB(pha.Color(0xFF000000)) != "#000000" {
		t.Error("AlphaColor RGB")
	}
	if HexRGB(0xc0392b) != "#c0392b" {
		t.Error("HexRGB")
	}
}

// CharStyleON & CharStyleMask are Delphi TFontStyles: 1 bold, 2 italic, 4 underline, 8 strikeout.
func TestStyleBits(t *testing.T) {
	cases := []struct {
		on, mask                           string
		bold, italic, underline, strikeout bool
	}{
		{"1", "15", true, false, false, false},
		{"2", "15", false, true, false, false}, // T05: italic
		{"3", "15", true, true, false, false},
		{"4", "15", false, false, true, false},
		{"8", "15", false, false, false, true},
		{"15", "1", true, false, false, false}, // the mask limits the bits
		{"0", "15", false, false, false, false},
	}
	for _, c := range cases {
		e := pha.EffectiveStyle(map[string]string{"CharFont": "Arial", "CharFontSize": "1000"},
			map[string]string{"CharStyleON": c.on, "CharStyleMask": c.mask, "CharColor": "clRed"})
		st, _ := StyleFromRun(e)
		if st.Bold != c.bold || st.Italic != c.italic || st.Underline != c.underline || st.Strike != c.strikeout {
			t.Errorf("ON %s MASK %s = %+v", c.on, c.mask, st)
		}
		if st.Font != "Arial" || st.Size != 10 || st.Color != "#ff0000" {
			t.Errorf("font/size/colour = %+v", st)
		}
	}
}

func TestOffsets(t *testing.T) {
	r, g, b := Offsets(&pha.FrameBoxPart{Red: 56, Green: 56, Blue: 56})
	if r != 56 || g != 56 || b != 56 {
		t.Fatal("T11a offsets")
	}
	r, g, b = Offsets(&pha.FrameBoxPart{Red: 300, Green: -300, Blue: -10})
	if r != 255 || g != -255 || b != -10 {
		t.Fatal("offsets are clamped to ±255")
	}
}

func TestAlignAndPanel(t *testing.T) {
	for code, want := range map[int]string{0: "left", 1: "center", 2: "right"} {
		if a, ok := Align(code); !ok || a != want {
			t.Errorf("Align(%d) = %s", code, a)
		}
	}
	if _, ok := Align(3); ok {
		t.Error("justify is not calibrated")
	}
	if p, o := Panel(100, 210, 11); p != "back" || o != 0 {
		t.Error("back")
	}
	if p, o := Panel(215, 210, 11); p != "spine" || o != 210 {
		t.Error("spine")
	}
	if p, o := Panel(300, 210, 11); p != "front" || o != 221 {
		t.Error("front")
	}
}

func TestSpineFromBacksizes(t *testing.T) {
	r, ok := SpineFromBacksizes(map[int]int{20: 110, 40: 150, 60: 190}, 20, 110)
	if !ok || !r.Linear || r.BasePx != 70 || r.PerPagePx != 2 || !r.MatchesActual {
		t.Fatalf("FotoLibro Plus = %+v", r)
	}
	r, _ = SpineFromBacksizes(map[int]int{20: 170, 30: 210, 40: 250, 50: 290, 60: 330}, 50, 290)
	if !r.Linear || r.BasePx != 90 || r.PerPagePx != 4 || !r.MatchesActual {
		t.Fatalf("ProBook = %+v", r)
	}
	r, _ = SpineFromBacksizes(map[int]int{20: 110, 40: 160, 60: 190}, 40, 160)
	if r.Linear || !r.MatchesActual {
		t.Fatalf("table = %+v", r)
	}
	r, _ = SpineFromBacksizes(map[int]int{20: 110, 40: 150}, 20, 120)
	if r.MatchesActual {
		t.Fatal("a rule that does not give the file's spine must not be used")
	}
}

func TestNames(t *testing.T) {
	cases := map[string]string{"bookA": "bookA", "Summer: 66 days?": "Summer_ 66 days_", "..hidden": "_hidden", "CON": "_CON", "  ": "book", "a/b\\c": "a_b_c"}
	for in, want := range cases {
		if got := FolderName(in); got != want {
			t.Errorf("FolderName(%q) = %q, want %q", in, got, want)
		}
	}
	if TitleFromFile(`D:\x\BookC.PhA`) != "BookC" {
		t.Error("TitleFromFile")
	}
	if baseName(`D:\Datos\fotos_bookA\04_COLOR.jpg`) != "04_COLOR.jpg" || baseName("/a/b.png") != "b.png" {
		t.Error("baseName")
	}
	if withExt("IMG.JPG", ".jpg") != "IMG.JPG" || withExt("a.jpeg", ".jpg") != "a.jpeg" || withExt("x.png", ".jpg") != "x.jpg" || withExt("x", ".tif") != "x.tif" {
		t.Error("withExt")
	}
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "bookA"), 0o755)
	os.Mkdir(filepath.Join(dir, "bookA-2"), 0o755)
	if FreeName(dir, "bookA") != "bookA-3" || FreeName(dir, "new") != "new" {
		t.Error("FreeName")
	}
}

func TestTextPlan(t *testing.T) {
	// One style, one alignment: simple form.
	mk := `<!WPTools_Format V=610/><StandardFont wpcss="CharFont:'Arial';CharFontSize:1100;"/><stylesheet></stylesheet>` +
		`<cs nr=1 wpsty=[[CharFont:'Komika Text';CharFontSize:4800;CharStyleMask:15;CharStyleON:1;CharColor:clBlack;]]/>` +
		`<div cs=1><c nr=1/>A L&#39;BOOKA LI AGRADA...</div>`
	tp := planText(pha.ParseWPTools(mk), mk)
	if !tp.simple() || tp.box.Font != "Komika Text" || tp.box.Size != 48 || !tp.box.Bold || tp.boxAlign != "left" {
		t.Fatalf("simple: %+v", tp)
	}
	n := ymap()
	tp.writeText(n)
	if v := yget(n, "text"); v == nil || v.Value != "A L'BOOKA LI AGRADA..." {
		t.Fatalf("text node: %+v", v)
	}
	// An empty Arial 8 paragraph before a centred title: rich form, and the
	// empty paragraph keeps its own style (it sets its height).
	mk = `<StandardFont wpcss="CharFont:'Arial';CharFontSize:800;"/><stylesheet></stylesheet>` +
		`<cs nr=1 wpsty=[[CharFont:'Komika Text';CharFontSize:3600;CharStyleMask:15;CharStyleON:1;]]/>` +
		`<div></div><div cs=1 wpsty=[[Alignment:1;]]><c nr=1/>L&#39;BOOKA HOLIDAYS</div>`
	tp = planText(pha.ParseWPTools(mk), mk)
	if tp.simple() || tp.boxAlign != "center" || tp.paras[0].style.Font != "Arial" || tp.paras[0].style.Size != 8 {
		t.Fatalf("rich: %+v", tp)
	}
	fk := tp.fonts()
	if len(fk) != 2 || fk[0].Family != "Komika Text" || !fk[0].Bold || fk[1].Family != "Arial" || !fk[1].MetricsOnly {
		t.Fatalf("fonts: %+v", fk)
	}
	// Soft break and unknown alignment code.
	mk = `<StandardFont wpcss="CharFont:'Arial';CharFontSize:1000;"/><div wpsty=[[Alignment:3;]]>a&#10;b</div>`
	tp = planText(pha.ParseWPTools(mk), mk)
	if tp.simple() || !tp.softBreaks || len(tp.badAlign) != 1 {
		t.Fatalf("soft break: %+v", tp)
	}
}

func TestParseColumns(t *testing.T) {
	cols, pk := parseColumns(`CREATE TABLE "Products" (
"ID" INTEGER PRIMARY KEY,
"Name" VARCHAR (250) ,
"HORZSIZE" INTEGER)`)
	if len(cols) != 3 || cols[0] != "ID" || cols[1] != "Name" || cols[2] != "HORZSIZE" || pk != 0 {
		t.Fatalf("cols %v pk %d", cols, pk)
	}
}

// FotoLibro.db, when installed: products 7 and 38 and their spine tables.
func TestFotoLibroDB(t *testing.T) {
	var path string
	for _, p := range DefaultDBPaths() {
		if _, err := os.Stat(p); err == nil {
			path = p
			break
		}
	}
	if path == "" {
		t.Skip("FotoLibro.db not installed")
	}
	p, err := productFromDB(path, 38, 7)
	if err != nil || p == nil {
		t.Fatalf("product 38: %v %v", p, err)
	}
	if p.FullName() != "Fotolibro Plus 20x15, Tapa Acolchada" || p.Backsizes[20] != 110 || p.Backsizes[60] != 190 {
		t.Fatalf("product 38 = %+v", p)
	}
	p, _ = productFromDB(path, 7, 33)
	if p == nil || p.Name != "ProBook 19x19" || p.Backsizes[50] != 290 {
		t.Fatalf("product 7 = %+v", p)
	}
}
