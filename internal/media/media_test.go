package media

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

const sample = "../../testdata/projects/sample-20x15"

func TestSniff(t *testing.T) {
	cases := map[string]string{
		"\xff\xd8\xff\xe0":             FormatJPEG,
		"\x89PNG\r\n\x1a\n":            FormatPNG,
		"GIF89a":                       FormatGIF,
		"RIFF\x00\x00\x00\x00WEBPVP8 ": FormatWebP,
		"II*\x00":                      FormatTIFF,
		"MM\x00*":                      FormatTIFF,
		"BM\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00": FormatBMP,
		"BM":                                 FormatUnknown, // too short for a BMP header
		"\x00\x00\x00\x1cftypheic":           FormatHEIC,
		"\x00\x00\x00\x1cftypavif":           FormatAVIF,
		"hello world, not an image at all..": FormatUnknown,
	}
	for head, want := range cases {
		if got := Sniff([]byte(head)); got != want {
			t.Errorf("Sniff(%q) = %q, want %q", head, got, want)
		}
	}
}

func TestProbeSampleImages(t *testing.T) {
	cases := []struct {
		path          string
		format        string
		w, h, orient  int
		browserNative bool
	}{
		{"images/beach-sunset.jpg", FormatJPEG, 1800, 1200, 1, true},
		{"images/city-grid.png", FormatPNG, 1600, 1200, 1, true},
		{"images/portrait-forest.jpg", FormatJPEG, 1200, 1800, 6, true}, // stored 1800×1200 with EXIF 6
		{"images/lowres-snapshot.jpg", FormatJPEG, 320, 240, 1, true},
		{"images/mountain.tif", FormatTIFF, 0, 0, 1, false},
	}
	for _, c := range cases {
		in, err := Probe(filepath.Join(sample, filepath.FromSlash(c.path)))
		if err != nil {
			t.Errorf("%s: %v", c.path, err)
			continue
		}
		if in.Format != c.format || in.Orientation != c.orient || in.BrowserNative != c.browserNative || !in.Decodable {
			t.Errorf("%s: %+v", c.path, in)
		}
		if c.w > 0 && (in.Width != c.w || in.Height != c.h) {
			t.Errorf("%s: %d×%d, want %d×%d (upright)", c.path, in.Width, in.Height, c.w, c.h)
		}
		if c.orient == 6 && (in.RawWidth != c.h || in.RawHeight != c.w) {
			t.Errorf("%s: raw %d×%d", c.path, in.RawWidth, in.RawHeight)
		}
	}
	if _, err := Probe(filepath.Join(sample, "images", "missing.jpg")); err == nil {
		t.Error("missing file probed")
	}
}

func TestRoundMaxAndCanServeOriginal(t *testing.T) {
	for in, want := range map[int]int{-5: 0, 0: 0, 1: 256, 256: 256, 257: 512, 3000: 4096, 99999: 4096} {
		if got := RoundMax(in); got != want {
			t.Errorf("RoundMax(%d) = %d, want %d", in, got, want)
		}
	}
	jpeg := Info{Format: FormatJPEG, Width: 800, Height: 600, Orientation: 1}
	if !CanServeOriginal(jpeg, 0) || !CanServeOriginal(jpeg, 1024) || CanServeOriginal(jpeg, 512) {
		t.Error("JPEG: original only when it fits max")
	}
	rot := jpeg
	rot.Orientation = 6
	cmyk := jpeg
	cmyk.CMYK = true
	tif := jpeg
	tif.Format = FormatTIFF
	for _, in := range []Info{rot, cmyk, tif} {
		if CanServeOriginal(in, 0) {
			t.Errorf("must be derived: %+v", in)
		}
	}
}

func TestOrient(t *testing.T) {
	// 2×1 image: red, blue. EXIF 6 (rotate 90° clockwise) gives 1×2: red on top.
	src := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	red, blue := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 255}
	src.SetNRGBA(0, 0, red)
	src.SetNRGBA(1, 0, blue)
	at := func(img *image.NRGBA, x, y int) color.NRGBA { return img.NRGBAAt(x, y) }
	o6 := Orient(src, 6)
	if o6.Rect.Dx() != 1 || o6.Rect.Dy() != 2 || at(o6, 0, 0) != red || at(o6, 0, 1) != blue {
		t.Errorf("orientation 6: %v", o6.Rect)
	}
	o8 := Orient(src, 8)
	if at(o8, 0, 0) != blue || at(o8, 0, 1) != red {
		t.Error("orientation 8")
	}
	o3 := Orient(src, 3)
	if at(o3, 0, 0) != blue || at(o3, 1, 0) != red {
		t.Error("orientation 3")
	}
	if Orient(src, 1) != src || Orient(src, 9) != src {
		t.Error("orientations 1 and invalid values return the input")
	}
}

func TestDeriveCachesInProject(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "images"), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 1000, 500))
	for i := range img.Pix {
		img.Pix[i] = byte(i)
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	src := filepath.Join(dir, "images", "a.png")
	os.WriteFile(src, buf.Bytes(), 0o644)
	in, err := Probe(src)
	if err != nil {
		t.Fatal(err)
	}
	d, err := Derive(dir, "images/a.png", src, in, 256)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := image.Decode(bytes.NewReader(d.Data))
	if err != nil {
		t.Fatal(err)
	}
	if b := got.Bounds(); b.Dx() != 256 || b.Dy() != 128 {
		t.Errorf("derived size = %v, want 256×128", b)
	}
	if d.Path == "" || filepath.Dir(d.Path) != filepath.Join(dir, ".cache", "display") {
		t.Errorf("cache path = %q", d.Path)
	}
	d2, err := Derive(dir, "images/a.png", src, in, 256)
	if err != nil || !bytes.Equal(d.Data, d2.Data) {
		t.Errorf("second Derive differs: %v", err)
	}
}
