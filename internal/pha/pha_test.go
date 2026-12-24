package pha

import (
	"bytes"
	"crypto/sha256"
	"image"
	"os"
	"path/filepath"
	"testing"
)

// Calibration files come from ../samples next to the repository (override: PLIEGO_PHA_SAMPLES);
// the tests skip when they are absent. Expected values: test-plan.md section 8.

func samplesDir(t *testing.T) string {
	t.Helper()
	d := os.Getenv("PLIEGO_PHA_SAMPLES")
	if d == "" {
		d = "../../../samples" // a samples folder next to the repository
	}
	if _, err := os.Stat(d); err != nil {
		t.Skipf("samples folder %s not found", d)
	}
	return d
}

func openSample(t *testing.T, name string) *File {
	t.Helper()
	p := filepath.Join(samplesDir(t), name)
	if _, err := os.Stat(p); err != nil {
		t.Skipf("%s not found", p)
	}
	f, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Problems) != 0 {
		t.Errorf("%s: integrity problems %v", name, f.Problems)
	}
	for i := range f.Records {
		if o := f.objects[i]; o != nil {
			if o.DecodeError != "" {
				t.Errorf("%s: record %d (id %d): %s", name, i, o.ID(), o.DecodeError)
			}
			if o.TailNonZero != 0 {
				t.Errorf("%s: record %d (id %d %s): %d undecoded non-zero bytes", name, i, o.ID(), o.Class(), o.TailNonZero)
			}
		}
	}
	return f
}

// element finds a layer by id in the current view.
func element(t *testing.T, b *Book, id uint32) (*Spread, *Element) {
	t.Helper()
	for _, sp := range b.Spreads {
		for _, el := range sp.Elements {
			if el.ID == id {
				return sp, el
			}
		}
	}
	t.Fatalf("element %d not found", id)
	return nil, nil
}

func TestT00Empty(t *testing.T) {
	f := openSample(t, "T00_empty.PhA")
	if !f.Paged || f.Unk0C != 1 || f.Unk10 != 1 || f.FileVersion != 14 {
		t.Errorf("preamble: paged=%v 0x0C=%d 0x10=%d v=%d", f.Paged, f.Unk0C, f.Unk10, f.FileVersion)
	}
	if f.MaxRelease != 1 {
		t.Errorf("max release %d, want 1", f.MaxRelease)
	}
	b := f.Book(ReleaseCurrent)
	if b.Album == nil || b.Album.ID != 7 || b.Album.Width != 1900 || b.Album.PixelsPerInch != 254 {
		t.Fatalf("album %+v", b.Album)
	}
	if len(b.Spreads) != 13 || b.NumPages != 24 || len(b.Missing) != 0 || len(b.Unreferenced) != 0 {
		t.Errorf("tree: %d spreads %d pages missing %v unref %d", len(b.Spreads), b.NumPages, b.Missing, len(b.Unreferenced))
	}
	if c := b.Spreads[0].Sheet.AlphaColor; c != 0xFF000000 {
		t.Errorf("cover AlphaColor %s, want 0xFF000000", c)
	}
	// every inner spread holds one empty full-spread placeholder FrameBox (flags 0x3D)
	for _, sp := range b.Spreads[2 : len(b.Spreads)-1] {
		if len(sp.Elements) != 1 || sp.Elements[0].Class != ClassFrameBox || sp.Elements[0].Layer.Flags != 0x3D ||
			!sp.Elements[0].IsEmpty() {
			t.Errorf("spread %d: elements %v", sp.Index, sp.Elements)
		}
	}
	// T00b (opened and closed) decodes identically
	g := openSample(t, "T00b_reopen.PhA")
	var a, c bytes.Buffer
	f.WritePagesJSON(&a, ReleaseCurrent, DumpOptions{})
	g.Path = f.Path
	g.WritePagesJSON(&c, ReleaseCurrent, DumpOptions{})
	if !bytes.Equal(a.Bytes(), c.Bytes()) {
		t.Error("T00b decodes differently from T00")
	}
}

func TestT01Photo(t *testing.T) {
	f := openSample(t, "T01_photo.PhA")
	b := f.Book(ReleaseCurrent)
	_, el := element(t, b, 174)
	fb := el.Layer.FrameBox
	if fb == nil || fb.FrameRef != 448 || !fb.Trim.IsZero() || fb.LowResInfo != 4 {
		t.Fatalf("FrameBox %+v", fb)
	}
	if el.Layer.Flags != 0x3C || el.IsEmpty() {
		t.Errorf("flags 0x%X", el.Layer.Flags)
	}
	if el.Image == nil || el.Image.FileType != FileTypePNG || el.Image.Info.Width != 3000 || el.Image.Info.Height != 2000 {
		t.Fatalf("image %+v", el.Image)
	}
	want, err := os.ReadFile(filepath.Join(samplesDir(t), "assets", "calib_grid.png"))
	if err != nil {
		t.Skip(err)
	}
	got, err := f.ReadBlob(el.Image.Data)
	if err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(got) != sha256.Sum256(want) {
		t.Error("ImageData 448 differs from calib_grid.png")
	}
	var buf bytes.Buffer
	if _, err := f.CopyBlob(&buf, el.Image.Data); err != nil || !bytes.Equal(buf.Bytes(), want) {
		t.Errorf("CopyBlob: %v", err)
	}
	// automatic cover-fit of a 3000x2000 source into 3860x1960: rows ~238..1762
	x0, y0, x1, y1, ok := VisibleWindow(fb.Trim, 3000, 2000, 3860, 1960)
	if !ok || x0 != 0 || x1 != 3000 || int(y0) != 238 || int(y1) != 1761 {
		t.Errorf("visible window %v %v %v %v", x0, y0, x1, y1)
	}
	// cached render: PackBits RGB TIFF 3860x1960
	bm := el.Layer.Bitmap
	if bm.Format != BitmapTIFF || bm.Info.Magic != "TIFF" || bm.Info.TIFFCompression != 32773 || bm.Width() != 3860 {
		t.Errorf("render %+v", bm)
	}
}

// T17's RAW render is pixel-identical to T01's PackBits TIFF render (test-plan Round 3):
// a strong check of both bitmap decoders.
func TestRenderDecodersAgree(t *testing.T) {
	f1 := openSample(t, "T01_photo.PhA")
	f17 := openSample(t, "T17_opacity.PhA")
	_, e1 := element(t, f1.Book(ReleaseCurrent), 174)
	_, e17 := element(t, f17.Book(ReleaseCurrent), 174)
	if e17.Layer.Transparency != 128 {
		t.Errorf("T17 Transparency %d, want 128", e17.Layer.Transparency)
	}
	if e1.Layer.Transparency != 255 {
		t.Errorf("T01 Transparency %d, want 255", e1.Layer.Transparency)
	}
	if !e17.Layer.Bitmap.IsRaw {
		t.Fatalf("T17 render is not RAW: %+v", e17.Layer.Bitmap)
	}
	i1, err := f1.DecodeBitmap(e1.Layer.Bitmap)
	if err != nil {
		t.Fatal(err)
	}
	i17, err := f17.DecodeBitmap(e17.Layer.Bitmap)
	if err != nil {
		t.Fatal(err)
	}
	a, b := i1.(*image.NRGBA), i17.(*image.NRGBA)
	if a.Rect != b.Rect || !bytes.Equal(a.Pix, b.Pix) {
		t.Fatalf("renders differ: %v vs %v", a.Rect, b.Rect)
	}
	// calib_grid TL corner is red (255,0,0) but the cover-fit crops rows; the left
	// magenta border (4 px) is visible at x=0 in the middle row
	c := a.NRGBAAt(1, a.Rect.Dy()/2)
	if c.R < 200 || c.G > 60 || c.B < 200 || c.A != 255 {
		t.Errorf("left border pixel %v, want magenta", c)
	}
}

func TestT02NoBlack(t *testing.T) {
	f := openSample(t, "T02_noblack.PhA")
	b := f.Book(ReleaseCurrent)
	if c := b.Spreads[0].Sheet.AlphaColor; c != 0xFFFEFEFE {
		t.Errorf("cover AlphaColor %s, want 0xFFFEFEFE", c)
	}
	_, logo := element(t, b, 9)
	if logo.Layer.Name != NameLogo || logo.Layer.ImageBox == nil || logo.Layer.ImageBox.Image != 0 ||
		logo.Layer.Flags&FlagInvalidContent == 0 || !logo.Layer.Bitmap.Empty() {
		t.Errorf("%%LOGO%%: %+v", logo.Layer)
	}
	if !logo.IsEmpty() || !logo.IsProviderArtefact() {
		t.Error("%LOGO% should be empty and a provider artefact")
	}
}

func TestT03Rotation(t *testing.T) {
	f := openSample(t, "T03_rot30.PhA")
	_, el := element(t, f.Book(ReleaseCurrent), 174)
	l := el.Layer
	if l.Rotation != 330 {
		t.Errorf("Rotation %d, want 330", l.Rotation)
	}
	if l.Left != -261 || l.Top != -863 || l.Right != 4062 || l.Bottom != 2764 {
		t.Errorf("bbox %d,%d,%d,%d", l.Left, l.Top, l.Right, l.Bottom)
	}
	if l.Width != 3861 || l.Height != 1959 {
		t.Errorf("size %dx%d", l.Width, l.Height)
	}
	if cx, cy := l.Center(); cx != 1900.5 || cy != 950.5 {
		t.Errorf("centre %v,%v", cx, cy)
	}
	// RGBA TIFF render 4323x3627 with transparent corners
	img, err := f.DecodeBitmap(l.Bitmap)
	if err != nil {
		t.Fatal(err)
	}
	n := img.(*image.NRGBA)
	if n.Rect.Dx() != 4323 || n.Rect.Dy() != 3627 {
		t.Fatalf("render %v", n.Rect)
	}
	if a := n.NRGBAAt(2, 2).A; a != 0 {
		t.Errorf("corner alpha %d, want 0", a)
	}
	if a := n.NRGBAAt(2161, 1813).A; a != 255 {
		t.Errorf("centre alpha %d, want 255", a)
	}
	// the top vertex of a photo turned 30 deg clockwise sits at x ~ 1959*sin30 = 979
	top := -1
	for x := 0; x < n.Rect.Dx(); x++ {
		if n.NRGBAAt(x, 1).A > 128 {
			top = x
			break
		}
	}
	if top < 900 || top > 1060 {
		t.Errorf("top vertex at x=%d, want ~979", top)
	}
}

func TestT04aZoom(t *testing.T) {
	f := openSample(t, "T04a_zoom.PhA")
	_, el := element(t, f.Book(ReleaseCurrent), 174)
	if tr := el.Layer.FrameBox.Trim; tr != (Rect{147, 147, 2852, 1852}) {
		t.Errorf("Trim %v", tr)
	}
	if el.Layer.FrameBox.LowResInfo != 3 {
		t.Errorf("LowResInfo %d, want 3", el.Layer.FrameBox.LowResInfo)
	}
}

func TestT11aBright(t *testing.T) {
	f := openSample(t, "T11a_bright.PhA")
	_, el := element(t, f.Book(ReleaseCurrent), 174)
	fb := el.Layer.FrameBox
	if fb.Red != 56 || fb.Green != 56 || fb.Blue != 56 || fb.Contrast != 0 || fb.Saturation != 0 {
		t.Errorf("adjustments %+v", fb)
	}
}

func TestH4TwoSaves(t *testing.T) {
	f := openSample(t, "H4_twosaves.PhA")
	if f.MaxRelease != 1 || f.Unk10 != 1 {
		t.Errorf("releases: max %d, 0x10 %d", f.MaxRelease, f.Unk10)
	}
	_, el := element(t, f.Book(ReleaseCurrent), 174)
	l := el.Layer
	if l.Left != 392 || l.Top != 100 || l.Right != 4252 || l.Bottom != 2060 {
		t.Errorf("bbox %d,%d,%d,%d", l.Left, l.Top, l.Right, l.Bottom)
	}
	free := 0
	for i := range f.Records {
		if f.Records[i].IsFree() {
			free++
		}
	}
	if free == 0 {
		t.Error("expected free extents after two saves")
	}
}

func TestT05Text(t *testing.T) {
	f := openSample(t, "T05_text.PhA")
	b := f.Book(ReleaseCurrent)
	sp, el := element(t, b, 448)
	if sp.Index != 2 && sp.Index != 1 {
		t.Logf("RTFBox 448 on spread %d", sp.Index)
	}
	if last := sp.Elements[len(sp.Elements)-1]; last.ID != 448 {
		t.Errorf("448 is not on top (z order %v)", sp.Elements)
	}
	l := el.Layer
	if el.Class != ClassRTFBox || l.Width != 600 || l.Height != 800 || l.Left != -30 || l.Top != -30 {
		t.Errorf("box %+v", l)
	}
	r := l.RTFBox
	if r.MarginLeft != 60 || r.MarginTop != 60 || r.MarginRight != 60 || r.MarginBottom != 60 || !r.Transparent {
		t.Errorf("RTFBox part %+v", r)
	}
	if l.AlphaColor != 0xFFFFFFFF {
		t.Errorf("AlphaColor %s", l.AlphaColor)
	}
	tx := el.Text
	if tx == nil || tx.Version != 610 || tx.PlainText != "Hola" {
		t.Fatalf("text %+v", tx)
	}
	var run *Run
	for pi := range tx.Paragraphs {
		for ri := range tx.Paragraphs[pi].Runs {
			if tx.Paragraphs[pi].Runs[ri].Text == "Hola" {
				run = &tx.Paragraphs[pi].Runs[ri]
			}
		}
	}
	if run == nil {
		t.Fatalf("no 'Hola' run: %+v", tx.Paragraphs)
	}
	e := run.Effective
	if e.Font != "Arial" || e.SizePt != 10 || !e.Italic || e.Bold || e.Underline || e.Strikeout || e.Color != "clRed" {
		t.Errorf("effective style %+v", e)
	}
	if rgb, ok := e.RGB(); !ok || rgb != 0xFF0000 {
		t.Errorf("RGB %06X %v", rgb, ok)
	}
	if len(tx.Fonts) != 1 || tx.Fonts[0].Font != "Arial" || tx.Fonts[0].Variants[0] != "italic" {
		t.Errorf("fonts %+v", tx.Fonts)
	}
	// text render: RAW with the glyphs in the alpha plane (or TIFF); decodes at box size
	img, err := f.DecodeBitmap(l.Bitmap)
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 600 || img.Bounds().Dy() != 800 {
		t.Errorf("render %v", img.Bounds())
	}
	// some red, partly opaque glyph pixel exists
	found := false
	n, ok := img.(*image.NRGBA)
	if ok {
		for i := 0; i < len(n.Pix); i += 4 {
			if n.Pix[i+3] > 200 && n.Pix[i] > 200 && n.Pix[i+1] < 60 {
				found = true
				break
			}
		}
	}
	if !found {
		t.Error("no red glyph pixel in the text render")
	}
}

func TestThumbnails(t *testing.T) {
	f := openSample(t, "T01_photo.PhA")
	b := f.Book(ReleaseCurrent)
	for _, sp := range b.Spreads {
		th := sp.Sheet.Thumbnail
		if !th.IsRaw || th.Width() != 160 || th.HasAlpha != 0 || !th.LengthFormulaOK {
			t.Errorf("spread %d thumbnail %+v", sp.Index, th)
			continue
		}
		img, err := f.DecodeBitmap(th)
		if err != nil {
			t.Fatal(err)
		}
		if img.Bounds().Dx() != 160 {
			t.Errorf("thumbnail %v", img.Bounds())
		}
	}
}

func TestReleaseSelection(t *testing.T) {
	// synthetic file: id 5 rel 1 (SheetList), rel 2 (SheetList), rel 3 tombstone; preamble 0x10 = 2
	var buf bytes.Buffer
	buf.WriteString(Magic)
	le := func(v uint32) { buf.Write([]byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)}) }
	le(14)
	le(1)
	le(2)
	rec := func(id, rel uint32, cls Class, items ...uint32) {
		le(id)
		le(rel)
		le(uint32(cls))
		if cls == 0 {
			le(0)
			return
		}
		le(uint32(4 + 4*len(items)))
		le(uint32(len(items)))
		for _, it := range items {
			le(it)
		}
	}
	rec(5, 1, ClassSheetList, 1)
	rec(5, 2, ClassSheetList, 1, 2)
	rec(5, 3, 0)
	rec(0, 0, 0) // free extent, size 0
	f, err := OpenReaderAt(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Problems) != 0 || f.Paged || f.MaxRelease != 3 {
		t.Fatalf("problems %v paged %v max %d", f.Problems, f.Paged, f.MaxRelease)
	}
	cases := []struct {
		r    Release
		want int // item count, -1 = deleted
	}{{ReleaseCurrent, 2}, {ReleaseBase, 1}, {ReleaseMax, -1}, {Release{Mode: Number, N: 1}, 1}, {Release{Mode: Number, N: 3}, -1}}
	for _, c := range cases {
		o := f.View(c.r).Get(5)
		switch {
		case c.want < 0 && o != nil:
			t.Errorf("%s: want deleted, got %v", c.r, o.List)
		case c.want >= 0 && (o == nil || len(o.List) != c.want):
			t.Errorf("%s: want %d items, got %v", c.r, c.want, o)
		}
	}
	if r, err := ParseRelease("7"); err != nil || r.Mode != Number || r.N != 7 {
		t.Error("ParseRelease 7")
	}
	if _, err := ParseRelease("x"); err == nil {
		t.Error("ParseRelease x should fail")
	}
	if got := f.ViewLabel(ReleaseCurrent); got != "current (highest release <= 2)" {
		t.Error(got)
	}
	if _, err := OpenReaderAt(bytes.NewReader([]byte("AB#24kfd............")), 20); err == nil {
		t.Error("bad magic accepted")
	}
}

func TestFlagNames(t *testing.T) {
	got := FlagNames(0x3D)
	want := []string{"InvalidContent", "Selectable", "Movable", "Resizable", "Visible"}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%v", got)
		}
	}
	if g := FlagNames(0x1A2); len(g) != 4 || g[3] != "unk_bits_0x100" { // HAB %PRODUCTMASK%
		t.Errorf("%v", g)
	}
	if g := FlagNames(0x1000); len(g) != 1 || g[0] != "unk_bits_0x1000" {
		t.Errorf("%v", g)
	}
}
