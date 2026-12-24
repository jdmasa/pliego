package edit

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
)

func maskPNG(t *testing.T, w, h int, alpha bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			in := x >= w/4 && x < 3*w/4 && y >= h/4 && y < 3*h/4
			c := color.NRGBA{0, 0, 0, 255}
			if alpha {
				c = color.NRGBA{10, 200, 30, 0}
				if in {
					c.A = 255
				}
			} else if in {
				c = color.NRGBA{255, 255, 255, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestStoreMask(t *testing.T) {
	f := newFixture(t)
	sess := f.session("handwritten")
	res, err := f.m.StoreMask("handwritten", sess, "pliego-heart-64x32.png", bytes.NewReader(maskPNG(t, 64, 32, false)))
	if err != nil || !res.Created || res.Path != "assets/masks/pliego-heart-64x32.png" {
		t.Fatalf("store: %v %+v", err, res)
	}
	data := readFile(t, f.path("handwritten", "assets/masks/pliego-heart-64x32.png"))
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	g, ok := img.(*image.Gray)
	if !ok {
		t.Fatalf("stored mask is %T, want 8-bit grey", img)
	}
	if g.GrayAt(32, 16).Y != 255 || g.GrayAt(1, 1).Y != 0 {
		t.Errorf("grey values inside %d outside %d", g.GrayAt(32, 16).Y, g.GrayAt(1, 1).Y)
	}
	// Same name again: reused, never overwritten (even with other bytes).
	res, err = f.m.StoreMask("handwritten", sess, "pliego-heart-64x32.png", bytes.NewReader(maskPNG(t, 64, 32, true)))
	if err != nil || res.Created || res.Path != "assets/masks/pliego-heart-64x32.png" {
		t.Errorf("again: %v %+v", err, res)
	}
	if !bytes.Equal(readFile(t, f.path("handwritten", "assets/masks/pliego-heart-64x32.png")), data) {
		t.Errorf("existing mask overwritten")
	}
	// A mask with transparency uses its alpha.
	if _, err := f.m.StoreMask("handwritten", sess, "pliego-soft-oval-40x40.png", bytes.NewReader(maskPNG(t, 40, 40, true))); err != nil {
		t.Fatal(err)
	}
	img, _ = png.Decode(bytes.NewReader(readFile(t, f.path("handwritten", "assets/masks/pliego-soft-oval-40x40.png"))))
	if g := img.(*image.Gray); g.GrayAt(20, 20).Y != 255 || g.GrayAt(0, 0).Y != 0 {
		t.Errorf("alpha mask not used")
	}
	// Names: only pliego-<shape>-<W>x<H>.png, sizes 16..2048; never a path.
	for _, bad := range []string{"", "heart.png", "../pliego-heart-64x32.png", "pliego-heart-64x32.png/../../book.yaml",
		`..\pliego-heart-64x32.png`, "pliego-Heart-64x32.png", "pliego-heart-64x32.tif", "pliego-heart-4096x32.png",
		"pliego-heart-8x8.png", "pliego--64x32.png", "pliego-heart-64x32.png.png", "CON", "pliego-" + strings.Repeat("a", 80) + "-64x32.png"} {
		_, err := f.m.StoreMask("handwritten", sess, bad, bytes.NewReader(maskPNG(t, 64, 32, false)))
		asErr(t, err, 400, "bad_request")
	}
	// Size in the name must match the picture; only PNG.
	_, err = f.m.StoreMask("handwritten", sess, "pliego-star-32x32.png", bytes.NewReader(maskPNG(t, 64, 32, false)))
	asErr(t, err, 422, "damaged")
	_, err = f.m.StoreMask("handwritten", sess, "pliego-star-20x20.png", bytes.NewReader(testJPEG(t, 20, 20, 1)))
	asErr(t, err, 422, "damaged")
	// Too large.
	_, err = f.m.StoreMask("handwritten", sess, "pliego-star-20x20.png", bytes.NewReader(make([]byte, MaxMaskUpload+10)))
	asErr(t, err, 413, "too_large")
	if fileExists(f.path("handwritten", "assets/masks/pliego-star-20x20.png")) || fileExists(f.path("handwritten", "assets/masks/pliego-star-32x32.png")) {
		t.Errorf("a rejected mask was written")
	}
	// No temp files left.
	ents, _ := os.ReadDir(f.path("handwritten", "assets/masks"))
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("temp file left: %s", e.Name())
		}
	}
	// Without the session.
	_, err = f.m.StoreMask("handwritten", "", "pliego-star-20x20.png", bytes.NewReader(maskPNG(t, 20, 20, false)))
	asErr(t, err, 423, "locked")
	// Bad project.
	if _, err := f.m.StoreMask("../handwritten", sess, "pliego-star-20x20.png", bytes.NewReader(maskPNG(t, 20, 20, false))); err == nil {
		t.Errorf("bad project accepted")
	}
}

func TestStoreOverlay(t *testing.T) {
	f := newFixture(t)
	sess := f.session("handwritten")
	res, err := f.m.StoreOverlay("handwritten", sess, "pliego-polaroid-64x32.png", bytes.NewReader(maskPNG(t, 64, 32, true)))
	if err != nil || !res.Created || res.Path != "assets/overlays/pliego-polaroid-64x32.png" {
		t.Fatalf("store: %v %+v", err, res)
	}
	data := readFile(t, f.path("handwritten", "assets/overlays/pliego-polaroid-64x32.png"))
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	// Colour and transparency are kept (an overlay is RGBA, not a grey mask).
	if c := color.NRGBAModel.Convert(img.At(32, 16)).(color.NRGBA); c != (color.NRGBA{10, 200, 30, 255}) {
		t.Errorf("window pixel %v", c)
	}
	if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
		t.Errorf("outside pixel alpha %d, want 0", a)
	}
	// Stored again: reused, never overwritten.
	res, err = f.m.StoreOverlay("handwritten", sess, "pliego-polaroid-64x32.png", bytes.NewReader(maskPNG(t, 64, 32, false)))
	if err != nil || res.Created || !bytes.Equal(readFile(t, f.path("handwritten", "assets/overlays/pliego-polaroid-64x32.png")), data) {
		t.Fatalf("second store: %v %+v", err, res)
	}
	for _, bad := range []string{"../x-20x20.png", "pliego-polaroid.png", "frame-20x20.png", "pliego-polaroid-9999x20.png"} {
		if _, err := f.m.StoreOverlay("handwritten", sess, bad, bytes.NewReader(maskPNG(t, 20, 20, true))); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := f.m.StoreOverlay("handwritten", "", "pliego-polaroid-20x20.png", bytes.NewReader(maskPNG(t, 20, 20, true))); err == nil {
		t.Error("stored without the edit session")
	}
	if _, err := f.m.StoreOverlay("handwritten", sess, "pliego-polaroid-32x32.png", bytes.NewReader(maskPNG(t, 64, 32, true))); err == nil || !strings.Contains(err.Error(), "frame") {
		t.Errorf("size mismatch: %v", err)
	}
}
