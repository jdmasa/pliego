// Command exportcheck verifies a finished print export folder (export.md §10,
// §11) independently of the code that wrote it: it re-reads export.yaml,
// re-hashes every file, parses the PNG / JPEG / TIFF containers byte by byte
// (dpi, sRGB, compression, chroma sampling), decodes every image, checks the
// pixel size against round_half_up(mm · dpi / 25.4), joins a three-image
// cover and compares it with a one-image cover, and checks a downloaded ZIP.
//
//	go run ./internal/devtools/exportcheck [-zip FILE] [-cover ONE_IMAGE_COVER] [-thumbs DIR] [-thumbw 1600] EXPORT_DIR
//
// Exit code 0 = every check passed, 1 = a check failed, 2 = cannot run.
package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/image/draw"
	"golang.org/x/image/tiff"
	"gopkg.in/yaml.v3"
)

type fileEntry struct {
	File        string    `yaml:"file"`
	Kind        string    `yaml:"kind"`
	Piece       string    `yaml:"piece"`
	Px          []int     `yaml:"px"`
	Mm          []float64 `yaml:"mm"`
	Cm          []float64 `yaml:"cm"`
	Dpi         int       `yaml:"dpi"`
	CoverRectPx []int     `yaml:"cover_rect_px"`
	Bytes       int64     `yaml:"bytes"`
	Sha256      string    `yaml:"sha256"`
}

type manifest struct {
	Version  int `yaml:"pliego_export"`
	Settings struct {
		Format string `yaml:"format"`
		Dpi    int    `yaml:"dpi"`
	} `yaml:"settings"`
	Target struct {
		PageCount int       `yaml:"page_count"`
		InnerMm   []float64 `yaml:"inner_mm"`
		InnerPx   []int     `yaml:"inner_px"`
		CoverMm   []float64 `yaml:"cover_mm"`
		CoverPx   []int     `yaml:"cover_px"`
	} `yaml:"target"`
	Files     []fileEntry      `yaml:"files"`
	Preflight []map[string]any `yaml:"preflight"`
}

var failures int

func fail(format string, a ...any) {
	failures++
	fmt.Printf("FAIL  "+format+"\n", a...)
}

func ok(format string, a ...any) { fmt.Printf("ok    "+format+"\n", a...) }

func pxOf(mm float64, dpi int) int { return int(math.Floor(mm*float64(dpi)/25.4 + 0.5)) }

func main() {
	zipPath := flag.String("zip", "", "downloaded ZIP of this export to check")
	coverPath := flag.String("cover", "", "one-image cover (PNG/TIFF) to compare with the joined three-image cover")
	thumbs := flag.String("thumbs", "", "write scaled-down PNG copies into this folder")
	thumbW := flag.Int("thumbw", 1600, "width of the scaled-down copies")
	band := flag.String("band", "", "FILE,Y,RAW: compare rows Y… of FILE with raw RGBA rows rendered by the browser (composited over white like the server)")
	ref := flag.String("ref", "", "another export of the same book: compare each image with the same-named file there (any format) and print the differences")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: exportcheck [-zip FILE] [-cover FILE] [-thumbs DIR] EXPORT_DIR")
		os.Exit(2)
	}
	dir := flag.Arg(0)
	raw, err := os.ReadFile(filepath.Join(dir, "export.yaml"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	var m manifest
	if err := yaml.Unmarshal(raw, &m); err != nil {
		fmt.Fprintln(os.Stderr, "export.yaml:", err)
		os.Exit(2)
	}
	if m.Version != 1 {
		fail("export.yaml: pliego_export = %d", m.Version)
	}
	fmt.Printf("%s: %d files, %s %d dpi, target %d pages\n", dir, len(m.Files), m.Settings.Format, m.Settings.Dpi, m.Target.PageCount)
	if m.Target.InnerMm != nil && (pxOf(m.Target.InnerMm[0], m.Settings.Dpi) != m.Target.InnerPx[0] || pxOf(m.Target.InnerMm[1], m.Settings.Dpi) != m.Target.InnerPx[1]) {
		fail("target.inner_px %v != round(%v mm)", m.Target.InnerPx, m.Target.InnerMm)
	}
	if m.Target.CoverMm != nil && (pxOf(m.Target.CoverMm[0], m.Settings.Dpi) != m.Target.CoverPx[0] || pxOf(m.Target.CoverMm[1], m.Settings.Dpi) != m.Target.CoverPx[1]) {
		fail("target.cover_px %v != round(%v mm)", m.Target.CoverPx, m.Target.CoverMm)
	}

	// Files on disk = files in export.yaml + export.yaml; no temp leftovers next to the folder.
	ents, _ := os.ReadDir(dir)
	listed := map[string]bool{"export.yaml": true}
	for _, f := range m.Files {
		listed[f.File] = true
	}
	for _, e := range ents {
		if !listed[e.Name()] {
			fail("unlisted file in the folder: %s", e.Name())
		}
	}
	if tmps, _ := filepath.Glob(filepath.Join(filepath.Dir(dir), ".tmp-*")); len(tmps) > 0 {
		fail("temp folders left in exports/: %v", tmps)
	}
	if !sort.SliceIsSorted(m.Files, func(i, j int) bool { return m.Files[i].File < m.Files[j].File }) {
		fail("files are not in name order")
	}

	ext := map[string]string{"png": ".png", "jpeg": ".jpg", "tiff": ".tif"}[m.Settings.Format]
	pieces := map[string]image.Image{}
	for _, f := range m.Files {
		path := filepath.Join(dir, f.File)
		data, err := os.ReadFile(path)
		if err != nil {
			fail("%s: %v", f.File, err)
			continue
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != f.Sha256 {
			fail("%s: sha256 differs from export.yaml", f.File)
		}
		if int64(len(data)) != f.Bytes {
			fail("%s: %d bytes, export.yaml says %d", f.File, len(data), f.Bytes)
		}
		if !strings.HasSuffix(f.File, ext) {
			fail("%s: extension is not %s", f.File, ext)
		}
		if f.Dpi != m.Settings.Dpi {
			fail("%s: dpi %d", f.File, f.Dpi)
		}
		// Size rule: whole renders px = round(mm·dpi/25.4); pieces are cut at rounded positions.
		if len(f.Px) != 2 || len(f.Mm) != 2 {
			fail("%s: px/mm missing", f.File)
			continue
		}
		if f.Piece == "whole" && (pxOf(f.Mm[0], f.Dpi) != f.Px[0] || pxOf(f.Mm[1], f.Dpi) != f.Px[1]) {
			fail("%s: px %v != round(%v mm · %d / 25.4)", f.File, f.Px, f.Mm, f.Dpi)
		}
		if f.Piece != "whole" && pxOf(f.Mm[1], f.Dpi) != f.Px[1] {
			fail("%s: piece height %d != round(%v mm)", f.File, f.Px[1], f.Mm[1])
		}
		if f.Piece != "whole" && math.Abs(float64(f.Px[0])-f.Mm[0]*float64(f.Dpi)/25.4) > 1.01 {
			fail("%s: piece width %d px vs %.3f mm", f.File, f.Px[0], f.Mm[0])
		}
		if len(f.Cm) == 2 && (math.Abs(f.Cm[0]-f.Mm[0]/10) > 0.0006 || math.Abs(f.Cm[1]-f.Mm[1]/10) > 0.0006) {
			fail("%s: cm %v vs mm %v", f.File, f.Cm, f.Mm)
		}
		var meta string
		var img image.Image
		switch m.Settings.Format {
		case "png":
			meta, err = checkPNG(data, m.Settings.Dpi)
			if err == nil {
				img, err = png.Decode(bytes.NewReader(data))
			}
		case "jpeg":
			meta, err = checkJPEG(data, m.Settings.Dpi)
			if err == nil {
				img, err = jpeg.Decode(bytes.NewReader(data))
				if err == nil {
					if yc, isY := img.(*image.YCbCr); !isY || yc.SubsampleRatio != image.YCbCrSubsampleRatio444 {
						err = errors.New("decoded image is not YCbCr 4:4:4")
					}
				}
			}
		case "tiff":
			meta, err = checkTIFF(data, m.Settings.Dpi)
			if err == nil {
				img, err = tiff.Decode(bytes.NewReader(data))
			}
		}
		if err != nil {
			fail("%s: %v", f.File, err)
			continue
		}
		b := img.Bounds()
		if b.Dx() != f.Px[0] || b.Dy() != f.Px[1] {
			fail("%s: decoded %d × %d, export.yaml %v", f.File, b.Dx(), b.Dy(), f.Px)
			continue
		}
		ok("%-24s %5d × %-5d %7.2f × %6.2f mm  %s", f.File, b.Dx(), b.Dy(), f.Mm[0], f.Mm[1], meta)
		if f.Kind == "cover" && f.Piece != "whole" {
			pieces[f.Piece] = img
			if len(f.CoverRectPx) != 4 || f.CoverRectPx[2] != f.Px[0] {
				fail("%s: cover_rect_px %v", f.File, f.CoverRectPx)
			}
		}
		if *ref != "" {
			compareRef(img, f, *ref)
		}
		if *thumbs != "" {
			if err := writeThumb(img, filepath.Join(*thumbs, strings.TrimSuffix(f.File, filepath.Ext(f.File))+".png"), *thumbW); err != nil {
				fail("thumb %s: %v", f.File, err)
			}
		}
	}

	if *band != "" {
		compareBand(dir, *band)
	}
	if len(pieces) == 3 && *coverPath != "" {
		comparePieces(m, pieces, *coverPath)
	}
	if *zipPath != "" {
		checkZip(*zipPath, dir, m)
	}
	if failures > 0 {
		fmt.Printf("%d check(s) FAILED\n", failures)
		os.Exit(1)
	}
	fmt.Println("ALL OK")
}

// ---------------------------------------------------------------- PNG

func checkPNG(d []byte, dpi int) (string, error) {
	if !bytes.HasPrefix(d, []byte("\x89PNG\r\n\x1a\n")) {
		return "", errors.New("not a PNG")
	}
	p := 8
	seen := map[string]int{}
	order := []string{}
	var ppm uint32
	for p+8 <= len(d) {
		n := int(binary.BigEndian.Uint32(d[p:]))
		t := string(d[p+4 : p+8])
		if p+12+n > len(d) {
			return "", fmt.Errorf("chunk %s truncated", t)
		}
		body := d[p+8 : p+8+n]
		if crc32.ChecksumIEEE(d[p+4:p+8+n]) != binary.BigEndian.Uint32(d[p+8+n:]) {
			return "", fmt.Errorf("bad CRC in %s", t)
		}
		if seen[t] == 0 {
			order = append(order, t)
		}
		seen[t]++
		switch t {
		case "IHDR":
			if body[8] != 8 || body[9] != 2 || body[12] != 0 {
				return "", fmt.Errorf("IHDR depth %d type %d interlace %d (want 8, 2, 0)", body[8], body[9], body[12])
			}
		case "pHYs":
			x, y := binary.BigEndian.Uint32(body), binary.BigEndian.Uint32(body[4:])
			if x != y || body[8] != 1 {
				return "", fmt.Errorf("pHYs %d/%d unit %d", x, y, body[8])
			}
			ppm = x
		case "sRGB":
			if body[0] != 0 {
				return "", fmt.Errorf("sRGB intent %d", body[0])
			}
		case "gAMA":
			if binary.BigEndian.Uint32(body) != 45455 {
				return "", errors.New("gAMA is not 45455")
			}
		}
		p += 12 + n
		if t == "IEND" {
			break
		}
	}
	want := uint32(math.Floor(float64(dpi)/0.0254 + 0.5))
	if ppm != want {
		return "", fmt.Errorf("pHYs %d px/m, want %d (%d dpi)", ppm, want, dpi)
	}
	for _, c := range []string{"sRGB", "gAMA", "cHRM", "pHYs"} {
		if seen[c] == 0 {
			return "", fmt.Errorf("no %s chunk", c)
		}
	}
	if seen["iCCP"] > 0 {
		return "", errors.New("iCCP present together with sRGB")
	}
	idat := -1
	for i, t := range order {
		if t == "IDAT" {
			idat = i
		}
	}
	for i, t := range order {
		if (t == "sRGB" || t == "pHYs" || t == "gAMA" || t == "cHRM") && i > idat {
			return "", fmt.Errorf("%s after IDAT", t)
		}
	}
	return fmt.Sprintf("PNG rgb8, pHYs %d (=%d dpi), sRGB+gAMA+cHRM, no iCCP", ppm, dpi), nil
}

// ---------------------------------------------------------------- JPEG

func checkJPEG(d []byte, dpi int) (string, error) {
	if len(d) < 4 || d[0] != 0xFF || d[1] != 0xD8 {
		return "", errors.New("not a JPEG")
	}
	p := 2
	var jfif, icc, sof, dqt bool
	for p+4 <= len(d) {
		if d[p] != 0xFF {
			return "", fmt.Errorf("marker expected at %d", p)
		}
		mk := d[p+1]
		n := int(binary.BigEndian.Uint16(d[p+2:]))
		seg := d[p+4 : p+2+n]
		switch mk {
		case 0xE0:
			if !bytes.HasPrefix(seg, []byte("JFIF\x00")) {
				return "", errors.New("APP0 is not JFIF")
			}
			unit, x, y := seg[7], binary.BigEndian.Uint16(seg[8:]), binary.BigEndian.Uint16(seg[10:])
			if unit != 1 || int(x) != dpi || int(y) != dpi {
				return "", fmt.Errorf("JFIF density unit %d %d×%d, want 1 %d", unit, x, y, dpi)
			}
			jfif = true
		case 0xE2:
			if bytes.HasPrefix(seg, []byte("ICC_PROFILE\x00")) {
				prof := seg[14:]
				if len(prof) < 132 || string(prof[36:40]) != "acsp" || int(binary.BigEndian.Uint32(prof)) != len(prof) {
					return "", errors.New("bad ICC profile in APP2")
				}
				icc = true
			}
		case 0xDB:
			q := seg
			for len(q) > 0 {
				prec := q[0] >> 4
				size := 64
				if prec == 1 {
					size = 128
				}
				for _, v := range q[1 : 1+size] {
					if v != 1 && !(prec == 1 && v == 0) {
						return "", errors.New("a quantisation value is not 1 (quality < 100)")
					}
				}
				q = q[1+size:]
			}
			dqt = true
		case 0xC0, 0xC1, 0xC2:
			if mk != 0xC0 {
				return "", fmt.Errorf("SOF%d, want baseline SOF0", mk-0xC0)
			}
			if seg[5] != 3 {
				return "", fmt.Errorf("%d components", seg[5])
			}
			for i := 0; i < 3; i++ {
				if seg[6+3*i+1] != 0x11 {
					return "", fmt.Errorf("component %d sampling 0x%02x (want 0x11, 4:4:4)", i, seg[6+3*i+1])
				}
			}
			sof = true
		}
		if mk == 0xDA {
			break
		}
		p += 2 + n
	}
	if !jfif || !icc || !sof || !dqt {
		return "", fmt.Errorf("missing segment: JFIF %v ICC %v SOF0 %v DQT %v", jfif, icc, sof, dqt)
	}
	if !bytes.HasSuffix(d, []byte{0xFF, 0xD9}) {
		return "", errors.New("no EOI")
	}
	return fmt.Sprintf("JPEG baseline q100 (DQT all 1), 4:4:4, JFIF %d dpi, ICC sRGB", dpi), nil
}

// ---------------------------------------------------------------- TIFF

func checkTIFF(d []byte, dpi int) (string, error) {
	if !bytes.HasPrefix(d, []byte("II*\x00")) {
		return "", errors.New("not a little-endian TIFF")
	}
	le := binary.LittleEndian
	off := int(le.Uint32(d[4:]))
	n := int(le.Uint16(d[off:]))
	tags := map[uint16][]uint32{}
	prev := uint16(0)
	typeSize := map[uint16]int{1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 7: 1}
	for i := 0; i < n; i++ {
		e := d[off+2+12*i:]
		tag, typ, cnt := le.Uint16(e), le.Uint16(e[2:]), int(le.Uint32(e[4:]))
		if tag <= prev {
			return "", fmt.Errorf("tags not ascending at %d", tag)
		}
		prev = tag
		sz := typeSize[typ] * cnt
		var vb []byte
		if sz <= 4 {
			vb = e[8:12]
		} else {
			vo := int(le.Uint32(e[8:]))
			vb = d[vo : vo+sz]
		}
		var vals []uint32
		switch typ {
		case 3:
			for j := 0; j < cnt; j++ {
				vals = append(vals, uint32(le.Uint16(vb[2*j:])))
			}
		case 4:
			for j := 0; j < cnt; j++ {
				vals = append(vals, le.Uint32(vb[4*j:]))
			}
		case 5:
			vals = []uint32{le.Uint32(vb), le.Uint32(vb[4:])}
		case 7:
			vals = []uint32{uint32(cnt)}
			if tag == 34675 && (len(vb) < 40 || string(vb[36:40]) != "acsp") {
				return "", errors.New("tag 34675 is not an ICC profile")
			}
		}
		tags[tag] = vals
	}
	want := func(tag uint16, v ...uint32) error {
		got := tags[tag]
		if len(got) != len(v) {
			return fmt.Errorf("tag %d = %v, want %v", tag, got, v)
		}
		for i := range v {
			if got[i] != v[i] {
				return fmt.Errorf("tag %d = %v, want %v", tag, got, v)
			}
		}
		return nil
	}
	for _, err := range []error{
		want(258, 8, 8, 8), want(259, 1), want(262, 2), want(277, 3), want(284, 1), want(274, 1),
		want(282, uint32(dpi), 1), want(283, uint32(dpi), 1), want(296, 2),
	} {
		if err != nil {
			return "", err
		}
	}
	if tags[34675] == nil {
		return "", errors.New("no ICC profile tag 34675")
	}
	w, h := tags[256][0], tags[257][0]
	var total uint32
	for _, c := range tags[279] {
		total += c
	}
	if total != w*h*3 {
		return "", fmt.Errorf("strips hold %d bytes, want %d", total, w*h*3)
	}
	return fmt.Sprintf("TIFF II uncompressed RGB 8-8-8, %d/1 dpi inch, ICC %d bytes", dpi, tags[34675][0]), nil
}

// ---------------------------------------------------------------- cover pieces, ZIP, thumbs

func comparePieces(m manifest, pieces map[string]image.Image, coverPath string) {
	data, err := os.ReadFile(coverPath)
	if err != nil {
		fail("cover %s: %v", coverPath, err)
		return
	}
	one, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		fail("cover %s: %v", coverPath, err)
		return
	}
	ob := one.Bounds()
	x := 0
	var diff, total int
	for _, name := range []string{"back", "spine", "front"} {
		p := pieces[name]
		pb := p.Bounds()
		var off int
		for _, f := range m.Files {
			if f.Kind == "cover" && f.Piece == name {
				off = f.CoverRectPx[0]
			}
		}
		if off != x {
			fmt.Printf("note  %s starts at %d px (hinges dropped?)\n", name, off)
		}
		for yy := 0; yy < pb.Dy(); yy++ {
			for xx := 0; xx < pb.Dx(); xx++ {
				total++
				if !sameRGB(p.At(pb.Min.X+xx, pb.Min.Y+yy), one.At(ob.Min.X+off+xx, ob.Min.Y+yy)) {
					diff++
				}
			}
		}
		x = off + pb.Dx()
	}
	if x != ob.Dx() {
		fmt.Printf("note  joined width %d vs one-image %d\n", x, ob.Dx())
	}
	if diff > 0 {
		fail("three-image cover differs from the one-image cover in %d of %d pixels", diff, total)
	} else {
		ok("three cover pieces side by side == one-image cover (%d px compared, joined width %d of %d)", total, x, ob.Dx())
	}
}

func sameRGB(a, b color.Color) bool {
	r1, g1, b1, _ := a.RGBA()
	r2, g2, b2, _ := b.RGBA()
	return r1>>8 == r2>>8 && g1>>8 == g2>>8 && b1>>8 == b2>>8
}

func checkZip(path, dir string, m manifest) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		fail("zip: %v", err)
		return
	}
	defer zr.Close()
	want := []string{}
	for _, f := range m.Files {
		want = append(want, f.File)
	}
	want = append(want, "export.yaml")
	got := []string{}
	for _, zf := range zr.File {
		got = append(got, zf.Name)
		rc, err := zf.Open()
		if err != nil {
			fail("zip %s: %v", zf.Name, err)
			continue
		}
		zdata, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			fail("zip %s: %v", zf.Name, err)
			continue
		}
		disk, err := os.ReadFile(filepath.Join(dir, zf.Name))
		if err != nil || !bytes.Equal(disk, zdata) {
			fail("zip %s differs from the folder", zf.Name)
		}
		ext := strings.ToLower(filepath.Ext(zf.Name))
		wantMethod := zip.Deflate
		if ext == ".png" || ext == ".jpg" {
			wantMethod = zip.Store
		}
		if zf.Method != wantMethod {
			fail("zip %s: method %d, want %d", zf.Name, zf.Method, wantMethod)
		}
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		fail("zip entries %v, want %v", got, want)
		return
	}
	ok("ZIP %s: %d entries equal to the folder (PNG/JPEG stored, others deflated)", filepath.Base(path), len(got))
}

func writeThumb(img image.Image, path string, w int) error {
	b := img.Bounds()
	if b.Dx() < w {
		w = b.Dx()
	}
	h := int(math.Round(float64(b.Dy()) * float64(w) / float64(b.Dx())))
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, dst)
}

// compareRef decodes the same-named file of another export (any extension) and
// prints the per-channel max and mean difference; a cover piece is compared with
// its rect of a one-image cover when the other export has no such piece.
func compareRef(img image.Image, f fileEntry, refDir string) {
	base := strings.TrimSuffix(f.File, filepath.Ext(f.File))
	var other image.Image
	xoff := 0
	for _, e := range []string{".png", ".tif", ".jpg"} {
		if data, err := os.ReadFile(filepath.Join(refDir, base+e)); err == nil {
			other, _, _ = image.Decode(bytes.NewReader(data))
			break
		}
	}
	if other == nil && f.Kind == "cover" && len(f.CoverRectPx) == 4 {
		for _, e := range []string{".png", ".tif", ".jpg"} {
			if data, err := os.ReadFile(filepath.Join(refDir, "00_cover"+e)); err == nil {
				other, _, _ = image.Decode(bytes.NewReader(data))
				xoff = f.CoverRectPx[0]
				break
			}
		}
	}
	if other == nil {
		fmt.Printf("note  %s: nothing to compare in %s\n", f.File, refDir)
		return
	}
	b, ob := img.Bounds(), other.Bounds()
	if ob.Dy() != b.Dy() || ob.Dx() < xoff+b.Dx() {
		fail("%s: size %v vs reference %v", f.File, b.Size(), ob.Size())
		return
	}
	var maxd uint32
	var sum float64
	var big int
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			r1, g1, b1, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			r2, g2, b2, _ := other.At(ob.Min.X+xoff+x, ob.Min.Y+y).RGBA()
			for _, d := range []uint32{absd(r1>>8, r2>>8), absd(g1>>8, g2>>8), absd(b1>>8, b2>>8)} {
				sum += float64(d)
				if d > maxd {
					maxd = d
				}
				if d > 8 {
					big++
				}
			}
		}
	}
	n := float64(b.Dx() * b.Dy() * 3)
	fmt.Printf("diff  %-24s vs reference (x+%d): max %d, mean %.3f, %.4f %% of samples > 8\n", f.File, xoff, maxd, sum/n, 100*float64(big)/n)
}

func absd(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}

// compareBand checks that rows of an exported file equal raw RGBA rows the
// browser rendered for the same plan render (export.md §12.8, §13.5).
func compareBand(dir, spec string) {
	parts := strings.Split(spec, ",")
	if len(parts) != 3 {
		fail("-band wants FILE,Y,RAW")
		return
	}
	var y0 int
	fmt.Sscan(parts[1], &y0)
	data, err := os.ReadFile(filepath.Join(dir, parts[0]))
	if err != nil {
		fail("band: %v", err)
		return
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		fail("band: %v", err)
		return
	}
	raw, err := os.ReadFile(parts[2])
	if err != nil {
		fail("band: %v", err)
		return
	}
	b := img.Bounds()
	w := b.Dx()
	rows := len(raw) / (4 * w)
	if rows == 0 || len(raw)%(4*w) != 0 || y0+rows > b.Dy() {
		fail("band: %d raw bytes do not fit rows of %d px from y %d", len(raw), w, y0)
		return
	}
	var maxd uint32
	var diff int
	for y := 0; y < rows; y++ {
		for x := 0; x < w; x++ {
			p := raw[4*(y*w+x):]
			a := uint32(p[3])
			r1, g1, b1, _ := img.At(b.Min.X+x, b.Min.Y+y0+y).RGBA()
			for i, c := range []uint32{r1 >> 8, g1 >> 8, b1 >> 8} {
				want := (uint32(p[i])*a + 255*(255-a) + 127) / 255
				if d := absd(c, want); d > 0 {
					diff++
					if d > maxd {
						maxd = d
					}
				}
			}
		}
	}
	if diff > 0 {
		fail("band %s rows %d…%d: %d samples differ from the browser render (max %d)", parts[0], y0, y0+rows, diff, maxd)
		return
	}
	ok("band %s rows %d…%d (%d × %d px) == the browser's renderBand of the same plan render", parts[0], y0, y0+rows, w, rows)
}
