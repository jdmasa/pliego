// Command gensample writes the SYNTHETIC images, masks, cliparts, baked
// raster and font of testdata/projects/sample-20x15. Nothing is copied from
// real photos: every picture is a gradient, grid or shape with a label.
//
//	go run ./internal/devtools/gensample [-out testdata/projects/sample-20x15]
//
// The output is deterministic, so re-running it does not change the files.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/tiff"
)

var out = flag.String("out", filepath.Join("testdata", "projects", "sample-20x15"), "project folder")

func main() {
	flag.Parse()
	write("images/beach-sunset.jpg", jpegBytes(sunset(1800, 1200, "SAMPLE 1  sunset gradient  1800x1200"), 88))
	write("images/city-grid.png", pngBytes(cityGrid(1600, 1200, "SAMPLE 2  city grid  1600x1200 PNG")))
	write("images/portrait-forest.jpg", exifRotated(forest(1200, 1800, "SAMPLE 3  portrait (EXIF 6)  1200x1800"), 6))
	write("images/lowres-snapshot.jpg", jpegBytes(checker(320, 240, 20, "SAMPLE 4  320x240"), 85))
	write("images/unused-extra.jpg", jpegBytes(sunset(800, 600, "SAMPLE 5  unused"), 80))
	write("images/mountain.tif", tiffBytes(mountain(1800, 1350, "SAMPLE 6  TIFF deflate  1800x1350")))
	write("assets/cliparts/balloons.png", pngBytes(balloons(600, 800)))
	write("assets/cliparts/star.png", pngBytes(star(512)))
	write("assets/masks/oval-vignette.png", pngBytes(ovalMask(1500, 1000)))
	write("assets/backgrounds/paper-cream.jpg", jpegBytes(paper(1200, 900), 85))
	write("assets/backgrounds/dots.png", pngBytes(dots(200)))
	write("import/baked/e900.png", pngBytes(calendar(760, 520)))
	write("import/thumbs/cover.png", pngBytes(sunset(320, 116, "thumb")))
	write("fonts/Go-Mono.ttf", gomono.TTF)
}

func write(rel string, data []byte) {
	p := filepath.Join(*out, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		log.Fatal(err)
	}
	if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, data) {
		return
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("wrote %s (%d bytes)\n", rel, len(data))
}

// ------------------------------------------------------------------ encoding

func jpegBytes(img image.Image, q int) []byte {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: q}); err != nil {
		log.Fatal(err)
	}
	return b.Bytes()
}

func pngBytes(img image.Image) []byte {
	var b bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&b, img); err != nil {
		log.Fatal(err)
	}
	return b.Bytes()
}

func tiffBytes(img image.Image) []byte {
	var b bytes.Buffer
	if err := tiff.Encode(&b, img, &tiff.Options{Compression: tiff.Deflate, Predictor: true}); err != nil {
		log.Fatal(err)
	}
	return b.Bytes()
}

// exifRotated stores an upright picture rotated so that EXIF orientation o
// turns it upright again (6 = rotate 90° clockwise to display).
func exifRotated(upright *image.NRGBA, o int) []byte {
	b := upright.Bounds()
	w, h := b.Dx(), b.Dy()
	raw := image.NewNRGBA(image.Rect(0, 0, h, w))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			// Display = raw rotated 90° CW, so raw = display rotated 90° CCW.
			raw.Set(y, w-1-x, upright.At(x, y))
		}
	}
	data := jpegBytes(raw, 88)
	var t bytes.Buffer
	t.WriteString("II*\x00")
	binary.Write(&t, binary.LittleEndian, uint32(8))
	binary.Write(&t, binary.LittleEndian, uint16(1))
	binary.Write(&t, binary.LittleEndian, uint16(0x0112))
	binary.Write(&t, binary.LittleEndian, uint16(3))
	binary.Write(&t, binary.LittleEndian, uint32(1))
	binary.Write(&t, binary.LittleEndian, uint16(o))
	binary.Write(&t, binary.LittleEndian, uint16(0))
	binary.Write(&t, binary.LittleEndian, uint32(0))
	seg := append([]byte("Exif\x00\x00"), t.Bytes()...)
	app1 := []byte{0xFF, 0xE1, byte((len(seg) + 2) >> 8), byte(len(seg) + 2)}
	res := append([]byte{}, data[:2]...)
	res = append(res, app1...)
	res = append(res, seg...)
	return append(res, data[2:]...)
}

// ------------------------------------------------------------------ drawing

func lerp(a, b uint8, t float64) uint8 { return uint8(float64(a) + (float64(b)-float64(a))*t + 0.5) }

func mix(a, b color.NRGBA, t float64) color.NRGBA {
	t = math.Max(0, math.Min(1, t))
	return color.NRGBA{lerp(a.R, b.R, t), lerp(a.G, b.G, t), lerp(a.B, b.B, t), lerp(a.A, b.A, t)}
}

func vgradient(img *image.NRGBA, top, bottom color.NRGBA) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		c := mix(top, bottom, float64(y)/float64(b.Dy()-1))
		for x := b.Min.X; x < b.Max.X; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
}

func grid(img *image.NRGBA, step int, c color.NRGBA) {
	b := img.Bounds()
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			if x%step == 0 || y%step == 0 {
				img.SetNRGBA(x, y, mix(img.NRGBAAt(x, y), c, float64(c.A)/255))
			}
		}
	}
}

func disc(img *image.NRGBA, cx, cy, r float64, c color.NRGBA) {
	for y := int(cy - r - 1); y <= int(cy+r+1); y++ {
		for x := int(cx - r - 1); x <= int(cx+r+1); x++ {
			if !(image.Point{x, y}.In(img.Bounds())) {
				continue
			}
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			a := math.Max(0, math.Min(1, r-d+0.5))
			if a <= 0 {
				continue
			}
			src := c
			src.A = uint8(float64(c.A) * a)
			blend(img, x, y, src)
		}
	}
}

func rect(img *image.NRGBA, r image.Rectangle, c color.NRGBA) {
	r = r.Intersect(img.Bounds())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			blend(img, x, y, c)
		}
	}
}

func blend(img *image.NRGBA, x, y int, src color.NRGBA) {
	dst := img.NRGBAAt(x, y)
	sa := float64(src.A) / 255
	da := float64(dst.A) / 255
	oa := sa + da*(1-sa)
	if oa == 0 {
		img.SetNRGBA(x, y, color.NRGBA{})
		return
	}
	ch := func(s, d uint8) uint8 {
		return uint8((float64(s)*sa+float64(d)*da*(1-sa))/oa + 0.5)
	}
	img.SetNRGBA(x, y, color.NRGBA{ch(src.R, dst.R), ch(src.G, dst.G), ch(src.B, dst.B), uint8(oa*255 + 0.5)})
}

var faceCache = map[float64]font.Face{}

func face(size float64) font.Face {
	if f, ok := faceCache[size]; ok {
		return f
	}
	ft, err := opentype.Parse(gobold.TTF)
	if err != nil {
		log.Fatal(err)
	}
	f, err := opentype.NewFace(ft, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		log.Fatal(err)
	}
	faceCache[size] = f
	return f
}

// label draws white text with a dark outline, centred at (cx, cy).
func label(img *image.NRGBA, text string, cx, cy int, size float64) {
	f := face(size)
	w := font.MeasureString(f, text).Ceil()
	m := f.Metrics()
	x := cx - w/2
	y := cy + (m.Ascent.Ceil()-m.Descent.Ceil())/2
	for _, o := range [][2]int{{-2, 0}, {2, 0}, {0, -2}, {0, 2}, {-2, -2}, {2, 2}, {-2, 2}, {2, -2}} {
		d := &font.Drawer{Dst: img, Src: image.NewUniform(color.NRGBA{20, 20, 30, 220}), Face: f,
			Dot: fixed.P(x+o[0], y+o[1])}
		d.DrawString(text)
	}
	d := &font.Drawer{Dst: img, Src: image.NewUniform(color.White), Face: f, Dot: fixed.P(x, y)}
	d.DrawString(text)
}

// cornerMarks draws coloured corner squares so crops and turns are visible.
func cornerMarks(img *image.NRGBA, s int) {
	b := img.Bounds()
	rect(img, image.Rect(0, 0, s, s), color.NRGBA{230, 40, 40, 255})                          // top-left red
	rect(img, image.Rect(b.Dx()-s, 0, b.Dx(), s), color.NRGBA{40, 180, 60, 255})              // top-right green
	rect(img, image.Rect(0, b.Dy()-s, s, b.Dy()), color.NRGBA{40, 90, 230, 255})              // bottom-left blue
	rect(img, image.Rect(b.Dx()-s, b.Dy()-s, b.Dx(), b.Dy()), color.NRGBA{240, 200, 30, 255}) // bottom-right yellow
}

func sunset(w, h int, text string) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	vgradient(img, color.NRGBA{255, 140, 60, 255}, color.NRGBA{90, 40, 120, 255})
	disc(img, float64(w)*0.5, float64(h)*0.62, float64(h)*0.18, color.NRGBA{255, 230, 120, 255})
	rect(img, image.Rect(0, h*7/10, w, h), color.NRGBA{30, 60, 110, 230})
	grid(img, maxi(w/12, 8), color.NRGBA{255, 255, 255, 60})
	cornerMarks(img, maxi(w/24, 6))
	label(img, text, w/2, h/5, float64(maxi(h/18, 10)))
	return img
}

func cityGrid(w, h int, text string) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	vgradient(img, color.NRGBA{170, 210, 240, 255}, color.NRGBA{235, 240, 250, 255})
	palette := []color.NRGBA{{60, 70, 90, 255}, {90, 100, 130, 255}, {120, 90, 80, 255}, {70, 110, 100, 255}}
	x := 0
	for i := 0; x < w; i++ {
		bw := 80 + (i*37)%90
		bh := h/3 + (i*113)%(h/2)
		rect(img, image.Rect(x, h-bh, x+bw-6, h), palette[i%len(palette)])
		for wy := h - bh + 20; wy < h-20; wy += 36 {
			for wx := x + 12; wx < x+bw-22; wx += 28 {
				rect(img, image.Rect(wx, wy, wx+14, wy+20), color.NRGBA{250, 230, 150, 255})
			}
		}
		x += bw
	}
	cornerMarks(img, w/24)
	label(img, text, w/2, h/8, float64(h/18))
	return img
}

func forest(w, h int, text string) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	vgradient(img, color.NRGBA{200, 230, 210, 255}, color.NRGBA{30, 90, 50, 255})
	for i := 0; i < 9; i++ {
		cx := float64(w) * (0.08 + 0.11*float64(i))
		for k := 0; k < 5; k++ {
			disc(img, cx, float64(h)*(0.35+0.1*float64(k)), float64(w)*0.07, color.NRGBA{20, uint8(100 + 15*k), 40, 220})
		}
		rect(img, image.Rect(int(cx)-10, h*8/10, int(cx)+10, h), color.NRGBA{90, 60, 30, 255})
	}
	cornerMarks(img, w/16)
	label(img, "UP", w/2, h/12, float64(h/14))
	label(img, text, w/2, h/2, float64(w/22))
	return img
}

func checker(w, h, s int, text string) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBA{235, 235, 235, 255}
			if (x/s+y/s)%2 == 0 {
				c = color.NRGBA{120, 160, 200, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	cornerMarks(img, 16)
	label(img, text, w/2, h/2, 22)
	return img
}

func mountain(w, h int, text string) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	vgradient(img, color.NRGBA{120, 170, 230, 255}, color.NRGBA{230, 240, 255, 255})
	for x := 0; x < w; x++ {
		fx := float64(x) / float64(w)
		peak := 0.35 + 0.18*math.Abs(math.Sin(fx*7.3)) + 0.08*math.Sin(fx*23)
		top := int(float64(h) * peak)
		for y := top; y < h; y++ {
			t := float64(y-top) / float64(h-top)
			c := mix(color.NRGBA{110, 110, 125, 255}, color.NRGBA{60, 90, 60, 255}, t)
			if y < top+int(float64(h)*0.05) {
				c = color.NRGBA{250, 250, 255, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	grid(img, w/10, color.NRGBA{255, 255, 255, 50})
	cornerMarks(img, w/30)
	label(img, text, w/2, h/8, float64(h/20))
	return img
}

func balloons(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	type b struct {
		x, y, r float64
		c       color.NRGBA
	}
	bs := []b{
		{0.32, 0.28, 0.2, color.NRGBA{230, 60, 70, 255}},
		{0.66, 0.24, 0.18, color.NRGBA{60, 140, 230, 255}},
		{0.5, 0.45, 0.19, color.NRGBA{250, 190, 40, 255}},
	}
	for _, bl := range bs {
		cx, cy, r := bl.x*float64(w), bl.y*float64(h), bl.r*float64(w)
		// strings
		for t := 0.0; t < 1; t += 0.002 {
			x := cx + (float64(w)*0.5-cx)*t + 8*math.Sin(t*12)
			y := cy + r + (float64(h)*0.95-cy-r)*t
			disc(img, x, y, 1.6, color.NRGBA{80, 80, 80, 255})
		}
		disc(img, cx, cy, r, bl.c)
		disc(img, cx-r*0.35, cy-r*0.35, r*0.18, color.NRGBA{255, 255, 255, 120})
	}
	return img
}

func star(s int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, s, s))
	c := float64(s) / 2
	ro, ri := c*0.95, c*0.4
	var pts [][2]float64
	for i := 0; i < 10; i++ {
		r := ro
		if i%2 == 1 {
			r = ri
		}
		a := -math.Pi/2 + float64(i)*math.Pi/5
		pts = append(pts, [2]float64{c + r*math.Cos(a), c + r*math.Sin(a)})
	}
	for y := 0; y < s; y++ {
		for x := 0; x < s; x++ {
			cov := 0
			for sy := 0; sy < 4; sy++ {
				for sx := 0; sx < 4; sx++ {
					if inPoly(pts, float64(x)+(float64(sx)+0.5)/4, float64(y)+(float64(sy)+0.5)/4) {
						cov++
					}
				}
			}
			if cov > 0 {
				t := float64(y) / float64(s)
				col := mix(color.NRGBA{255, 220, 60, 255}, color.NRGBA{240, 120, 20, 255}, t)
				col.A = uint8(255 * cov / 16)
				img.SetNRGBA(x, y, col)
			}
		}
	}
	return img
}

func inPoly(p [][2]float64, x, y float64) bool {
	in := false
	for i, j := 0, len(p)-1; i < len(p); j, i = i, i+1 {
		if (p[i][1] > y) != (p[j][1] > y) && x < (p[j][0]-p[i][0])*(y-p[i][1])/(p[j][1]-p[i][1])+p[i][0] {
			in = !in
		}
	}
	return in
}

func ovalMask(w, h int) *image.Gray {
	img := image.NewGray(image.Rect(0, 0, w, h))
	cx, cy := float64(w)/2, float64(h)/2
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := (float64(x)-cx)/(cx*0.92), (float64(y)-cy)/(cy*0.92)
			d := math.Sqrt(dx*dx + dy*dy)
			v := 1 - math.Max(0, math.Min(1, (d-0.75)/0.25))
			img.SetGray(x, y, color.Gray{uint8(255*v + 0.5)})
		}
	}
	return img
}

func paper(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	seed := uint32(12345)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			seed = seed*1664525 + 1013904223
			n := int(seed>>24)%14 - 7
			img.SetNRGBA(x, y, color.NRGBA{uint8(244 + n/2), uint8(233 + n/2), uint8(212 + n), 255})
		}
	}
	return img
}

func dots(s int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, s, s))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.NRGBA{214, 180, 140, 255}), image.Point{}, draw.Src)
	disc(img, float64(s)/4, float64(s)/4, float64(s)/10, color.NRGBA{170, 130, 90, 255})
	disc(img, float64(s)*3/4, float64(s)*3/4, float64(s)/10, color.NRGBA{170, 130, 90, 255})
	return img
}

func calendar(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	rect(img, img.Bounds(), color.NRGBA{255, 255, 255, 235})
	rect(img, image.Rect(0, 0, w, h/6), color.NRGBA{192, 57, 43, 255})
	label(img, "BAKED  x-pha-calendar", w/2, h/12, float64(h/14))
	cw, ch := w/7, (h-h/6)/5
	for r := 0; r < 5; r++ {
		for c := 0; c < 7; c++ {
			x0, y0 := c*cw, h/6+r*ch
			rect(img, image.Rect(x0, y0, x0+cw, y0+1), color.NRGBA{180, 180, 180, 255})
			rect(img, image.Rect(x0, y0, x0+1, y0+ch), color.NRGBA{180, 180, 180, 255})
			if n := r*7 + c + 1; n <= 31 {
				label(img, fmt.Sprint(n), x0+cw/2, y0+ch/2, float64(ch/3))
			}
		}
	}
	return img
}

func maxi(a, b int) int {
	if a > b {
		return a
	}
	return b
}
