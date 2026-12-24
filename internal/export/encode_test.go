package export

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand"
	"testing"
	"time"

	"golang.org/x/image/tiff"
)

func randomRGB(w, h int, seed int64) *RGB {
	r := rand.New(rand.NewSource(seed))
	m := &RGB{W: w, H: h, Pix: make([]byte, w*h*3)}
	r.Read(m.Pix)
	return m
}

func gradientRGB(w, h int) *RGB {
	m := &RGB{W: w, H: h, Pix: make([]byte, w*h*3)}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 3
			m.Pix[i] = byte(x * 255 / max(1, w-1))
			m.Pix[i+1] = byte(y * 255 / max(1, h-1))
			m.Pix[i+2] = byte((x + y) % 256)
		}
	}
	return m
}

func samePixels(t *testing.T, m *RGB, img image.Image) {
	t.Helper()
	b := img.Bounds()
	if b.Dx() != m.W || b.Dy() != m.H {
		t.Fatalf("size %v, want %dx%d", b, m.W, m.H)
	}
	for y := 0; y < m.H; y++ {
		for x := 0; x < m.W; x++ {
			r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			i := (y*m.W + x) * 3
			if byte(r>>8) != m.Pix[i] || byte(g>>8) != m.Pix[i+1] || byte(bl>>8) != m.Pix[i+2] || a != 0xffff {
				t.Fatalf("pixel %d,%d = %d,%d,%d,%d want %v", x, y, r>>8, g>>8, bl>>8, a>>8, m.Pix[i:i+3])
			}
		}
	}
}

var testOpts = EncodeOptions{DPI: 300, Software: "Pliego test", Time: time.Date(2026, 12, 16, 18, 30, 5, 0, time.UTC)}

func TestICCProfile(t *testing.T) {
	p := SRGBProfile()
	be := binary.BigEndian
	if string(p[36:40]) != "acsp" {
		t.Fatal("no acsp signature")
	}
	if int(be.Uint32(p)) != len(p) {
		t.Fatalf("size field %d, len %d", be.Uint32(p), len(p))
	}
	if be.Uint32(p[8:]) != 0x02100000 || string(p[12:16]) != "mntr" || string(p[16:20]) != "RGB " || string(p[20:24]) != "XYZ " {
		t.Fatal("bad header fields")
	}
	n := int(be.Uint32(p[128:]))
	tags := map[string][]byte{}
	for i := 0; i < n; i++ {
		e := p[132+12*i:]
		off, size := be.Uint32(e[4:]), be.Uint32(e[8:])
		if off%4 != 0 || int(off+size) > len(p) {
			t.Fatalf("tag %s at %d+%d", e[:4], off, size)
		}
		tags[string(e[:4])] = p[off : off+size]
	}
	for _, s := range []string{"desc", "cprt", "wtpt", "rXYZ", "gXYZ", "bXYZ", "rTRC", "gTRC", "bTRC"} {
		if tags[s] == nil {
			t.Fatalf("missing tag %s", s)
		}
	}
	checkXYZ := func(sig string, want [3]float64) {
		d := tags[sig]
		if string(d[:4]) != "XYZ " {
			t.Fatalf("%s type %q", sig, d[:4])
		}
		for i := 0; i < 3; i++ {
			v := float64(int32(be.Uint32(d[8+4*i:]))) / 65536
			if math.Abs(v-want[i]) > 1e-4 {
				t.Errorf("%s[%d] = %v want %v", sig, i, v, want[i])
			}
		}
	}
	checkXYZ("wtpt", iccWhite)
	checkXYZ("rXYZ", iccRed)
	checkXYZ("gXYZ", iccGreen)
	checkXYZ("bXYZ", iccBlue)
	c := tags["rTRC"]
	if string(c[:4]) != "curv" || be.Uint32(c[8:]) != iccCurvePoints {
		t.Fatal("bad curve")
	}
	last := -1
	for i := 0; i < iccCurvePoints; i++ {
		v := int(be.Uint16(c[12+2*i:]))
		if v < last {
			t.Fatalf("curve not monotonic at %d", i)
		}
		last = v
	}
	if be.Uint16(c[12:]) != 0 || be.Uint16(c[12+2*(iccCurvePoints-1):]) != 65535 {
		t.Fatal("curve endpoints")
	}
	if !bytes.Equal(tags["gTRC"], c) || !bytes.Equal(tags["bTRC"], c) {
		t.Fatal("g/b TRC differ")
	}
}

type ifdEntry struct {
	typ   uint16
	count uint32
	val   []byte
}

func walkTIFF(t *testing.T, data []byte) map[uint16]ifdEntry {
	t.Helper()
	le := binary.LittleEndian
	if string(data[:4]) != "II*\x00" {
		t.Fatalf("header %q", data[:4])
	}
	off := le.Uint32(data[4:])
	n := int(le.Uint16(data[off:]))
	out := map[uint16]ifdEntry{}
	prev := -1
	sizes := map[uint16]int{2: 1, 3: 2, 4: 4, 5: 8, 7: 1}
	for i := 0; i < n; i++ {
		e := data[int(off)+2+12*i:]
		tag, typ, cnt := le.Uint16(e), le.Uint16(e[2:]), le.Uint32(e[4:])
		if int(tag) <= prev {
			t.Fatalf("tags not ascending at %d", tag)
		}
		prev = int(tag)
		size := sizes[typ] * int(cnt)
		var v []byte
		if size <= 4 {
			v = e[8 : 8+size]
		} else {
			o := le.Uint32(e[8:])
			v = data[o : int(o)+size]
		}
		out[tag] = ifdEntry{typ, cnt, v}
	}
	if le.Uint32(data[int(off)+2+12*n:]) != 0 {
		t.Fatal("next IFD not 0")
	}
	return out
}

func TestTIFF(t *testing.T) {
	le := binary.LittleEndian
	for _, m := range []*RGB{randomRGB(37, 23, 1), gradientRGB(5020, 7), gradientRGB(700, 900)} {
		var buf bytes.Buffer
		if err := Encode(&buf, m, FormatTIFF, testOpts); err != nil {
			t.Fatal(err)
		}
		data := buf.Bytes()
		tags := walkTIFF(t, data)
		short := func(tag uint16, want ...uint16) {
			e, ok := tags[tag]
			if !ok || e.typ != tiffShort || int(e.count) != len(want) {
				t.Fatalf("tag %d: %+v", tag, e)
			}
			for i, w := range want {
				if le.Uint16(e.val[2*i:]) != w {
					t.Fatalf("tag %d[%d] = %d want %d", tag, i, le.Uint16(e.val[2*i:]), w)
				}
			}
		}
		long := func(tag uint16, want uint32) {
			e, ok := tags[tag]
			if !ok || e.typ != tiffLong || e.count != 1 || le.Uint32(e.val) != want {
				t.Fatalf("tag %d: %+v want %d", tag, e, want)
			}
		}
		long(254, 0)
		long(256, uint32(m.W))
		long(257, uint32(m.H))
		short(258, 8, 8, 8)
		short(259, 1)
		short(262, 2)
		short(274, 1)
		short(277, 3)
		short(284, 1)
		short(296, 2)
		rps := max(1, (1<<20)/(m.W*3))
		long(278, uint32(min(rps, m.H)))
		for _, tag := range []uint16{282, 283} {
			e := tags[tag]
			if e.typ != tiffRational || le.Uint32(e.val) != 300 || le.Uint32(e.val[4:]) != 1 {
				t.Fatalf("resolution tag %d: %+v", tag, e)
			}
		}
		if e := tags[305]; e.typ != tiffASCII || string(e.val) != "Pliego test\x00" {
			t.Fatalf("software %q", e.val)
		}
		if e := tags[306]; e.typ != tiffASCII || string(e.val) != "2026:12:16 18:30:05\x00" {
			t.Fatalf("datetime %q", e.val)
		}
		if e := tags[34675]; e.typ != tiffUndefined || !bytes.Equal(e.val, SRGBProfile()) {
			t.Fatal("ICC tag differs from the profile")
		}
		offs, cnts := tags[273], tags[279]
		if offs.count != cnts.count || offs.typ != tiffLong || cnts.typ != tiffLong {
			t.Fatal("strip tags")
		}
		next := le.Uint32(offs.val)
		var sum uint32
		for i := 0; i < int(offs.count); i++ {
			o, c := le.Uint32(offs.val[4*i:]), le.Uint32(cnts.val[4*i:])
			if o != next {
				t.Fatalf("strip %d at %d, want %d", i, o, next)
			}
			next += c
			sum += c
		}
		if int(sum) != m.W*m.H*3 || int(next) != len(data) {
			t.Fatalf("strips cover %d bytes, end %d, file %d", sum, next, len(data))
		}
		img, err := tiff.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		samePixels(t, m, img)
	}
}

func TestPNG(t *testing.T) {
	be := binary.BigEndian
	for _, c := range []struct {
		m   *RGB
		dpi int
		ppm uint32
	}{{randomRGB(37, 23, 2), 300, 11811}, {gradientRGB(5020, 7), 600, 23622}, {gradientRGB(300, 400), 300, 11811}} {
		var buf bytes.Buffer
		o := testOpts
		o.DPI = c.dpi
		if err := Encode(&buf, c.m, FormatPNG, o); err != nil {
			t.Fatal(err)
		}
		data := buf.Bytes()
		if string(data[:8]) != "\x89PNG\r\n\x1a\n" {
			t.Fatal("signature")
		}
		var order []string
		chunks := map[string][]byte{}
		for p := 8; p < len(data); {
			n := int(be.Uint32(data[p:]))
			typ := string(data[p+4 : p+8])
			body := data[p+8 : p+8+n]
			if crc32.ChecksumIEEE(data[p+4:p+8+n]) != be.Uint32(data[p+8+n:]) {
				t.Fatalf("bad CRC in %s", typ)
			}
			if len(order) == 0 || order[len(order)-1] != typ {
				order = append(order, typ)
			}
			if _, ok := chunks[typ]; !ok {
				chunks[typ] = body
			}
			p += 12 + n
		}
		want := []string{"IHDR", "sRGB", "gAMA", "cHRM", "pHYs", "tEXt", "IDAT", "IEND"}
		if len(order) != len(want) {
			t.Fatalf("chunk order %v", order)
		}
		for i := range want {
			if order[i] != want[i] {
				t.Fatalf("chunk order %v", order)
			}
		}
		if _, ok := chunks["iCCP"]; ok {
			t.Fatal("iCCP present")
		}
		ih := chunks["IHDR"]
		if ih[8] != 8 || ih[9] != 2 || ih[12] != 0 {
			t.Fatalf("IHDR %v", ih)
		}
		if chunks["sRGB"][0] != 0 || be.Uint32(chunks["gAMA"]) != 45455 {
			t.Fatal("sRGB/gAMA")
		}
		ph := chunks["pHYs"]
		if be.Uint32(ph) != c.ppm || be.Uint32(ph[4:]) != c.ppm || ph[8] != 1 {
			t.Fatalf("pHYs %v", ph)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		samePixels(t, c.m, img)
	}
}

func TestJPEG444(t *testing.T) {
	be := binary.BigEndian
	for _, m := range []*RGB{randomRGB(37, 23, 3), gradientRGB(5020, 7), gradientRGB(301, 203)} {
		var buf bytes.Buffer
		if err := Encode(&buf, m, FormatJPEG, testOpts); err != nil {
			t.Fatal(err)
		}
		data := buf.Bytes()
		if data[0] != 0xff || data[1] != 0xd8 {
			t.Fatal("no SOI")
		}
		var markers []byte
		var sawSOF, sawAPP0, sawAPP2 bool
		dqt := 0
		for p := 2; p < len(data); {
			if data[p] != 0xff {
				t.Fatalf("marker expected at %d", p)
			}
			mk := data[p+1]
			markers = append(markers, mk)
			n := int(be.Uint16(data[p+2:]))
			seg := data[p+4 : p+2+n]
			switch mk {
			case 0xe0:
				sawAPP0 = true
				if string(seg[:5]) != "JFIF\x00" || seg[5] != 1 || seg[6] != 1 || seg[7] != 1 ||
					be.Uint16(seg[8:]) != 300 || be.Uint16(seg[10:]) != 300 || seg[12] != 0 || seg[13] != 0 {
					t.Fatalf("APP0 %v", seg)
				}
			case 0xe2:
				sawAPP2 = true
				if string(seg[:12]) != "ICC_PROFILE\x00" || seg[12] != 1 || seg[13] != 1 || !bytes.Equal(seg[14:], SRGBProfile()) {
					t.Fatal("APP2 profile")
				}
			case 0xdb:
				for q := 0; q < len(seg); q += 65 {
					dqt++
					if seg[q]>>4 != 0 {
						t.Fatal("16-bit DQT")
					}
					for _, v := range seg[q+1 : q+65] {
						if v != 1 {
							t.Fatalf("DQT value %d", v)
						}
					}
				}
			case 0xc0:
				sawSOF = true
				if seg[5] != 3 {
					t.Fatal("components")
				}
				for i := 0; i < 3; i++ {
					if seg[6+3*i+1] != 0x11 {
						t.Fatalf("component %d sampling %#x", i, seg[6+3*i+1])
					}
				}
			}
			if mk == 0xda {
				break
			}
			p += 2 + n
		}
		if !sawSOF || !sawAPP0 || !sawAPP2 || dqt != 2 || markers[0] != 0xe0 {
			t.Fatalf("markers %x", markers)
		}
		if data[len(data)-2] != 0xff || data[len(data)-1] != 0xd9 {
			t.Fatal("no EOI")
		}
		img, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		yc, ok := img.(*image.YCbCr)
		if !ok || yc.SubsampleRatio != image.YCbCrSubsampleRatio444 {
			t.Fatalf("decoded %T %v", img, yc.SubsampleRatio)
		}
		maxErr, sum := 0, 0
		for y := 0; y < m.H; y++ {
			for x := 0; x < m.W; x++ {
				r, g, b, _ := img.At(x, y).RGBA()
				i := (y*m.W + x) * 3
				for k, v := range []uint32{r >> 8, g >> 8, b >> 8} {
					d := abs(int(v) - int(m.Pix[i+k]))
					maxErr = max(maxErr, d)
					sum += d
				}
			}
		}
		mean := float64(sum) / float64(m.W*m.H*3)
		if maxErr > 4 || mean > 0.6 {
			t.Fatalf("%dx%d: max error %d, mean %.3f", m.W, m.H, maxErr, mean)
		}
	}
}
