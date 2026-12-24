package pha

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"

	"golang.org/x/image/tiff"
	"golang.org/x/image/tiff/lzw"
)

// TIFFInfo describes the first IFD of a TIFF (the tags DecodeTIFF uses).
type TIFFInfo struct {
	Width, Height   int
	SamplesPerPixel int
	BitsPerSample   int
	Compression     int // 1 none, 5 LZW, 8/32946 Deflate, 32773 PackBits
	Photometric     int // 0 WhiteIsZero, 1 BlackIsZero, 2 RGB, 3 palette
	Planar          int
	Predictor       int
	ExtraSamples    []int // 1 associated (premultiplied) alpha, 2 unassociated
	RowsPerStrip    int
	StripOffsets    []int
	StripByteCounts []int
	Tiled           bool
}

// ParseTIFF reads the first IFD.
func ParseTIFF(buf []byte) (*TIFFInfo, error) {
	if len(buf) < 8 {
		return nil, errors.New("pha: TIFF too short")
	}
	var bo binary.ByteOrder
	switch string(buf[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return nil, errors.New("pha: not a TIFF")
	}
	off := int(bo.Uint32(buf[4:]))
	if off < 0 || off+2 > len(buf) {
		return nil, errors.New("pha: TIFF IFD offset out of range")
	}
	n := int(bo.Uint16(buf[off:]))
	if off+2+12*n > len(buf) {
		return nil, errors.New("pha: TIFF IFD truncated")
	}
	tags := map[int][]int{}
	for k := 0; k < n; k++ {
		e := buf[off+2+12*k:]
		tag, typ, cnt := int(bo.Uint16(e)), int(bo.Uint16(e[2:])), int(bo.Uint32(e[4:]))
		var sz int
		switch typ {
		case 3:
			sz = 2
		case 4:
			sz = 4
		default:
			continue
		}
		vo := off + 2 + 12*k + 8
		if sz*cnt > 4 {
			vo = int(bo.Uint32(buf[vo:]))
		}
		if cnt < 0 || vo < 0 || vo+sz*cnt > len(buf) {
			return nil, fmt.Errorf("pha: TIFF tag %d out of range", tag)
		}
		vals := make([]int, cnt)
		for i := range vals {
			if sz == 2 {
				vals[i] = int(bo.Uint16(buf[vo+2*i:]))
			} else {
				vals[i] = int(bo.Uint32(buf[vo+4*i:]))
			}
		}
		tags[tag] = vals
	}
	first := func(tag, def int) int {
		if v := tags[tag]; len(v) > 0 {
			return v[0]
		}
		return def
	}
	t := &TIFFInfo{
		Width: first(256, 0), Height: first(257, 0), SamplesPerPixel: first(277, 1), BitsPerSample: first(258, 1),
		Compression: first(259, 1), Photometric: first(262, -1), Planar: first(284, 1), Predictor: first(317, 1),
		ExtraSamples: tags[338], StripOffsets: tags[273], StripByteCounts: tags[279],
	}
	t.RowsPerStrip = first(278, t.Height)
	_, t.Tiled = tags[322]
	return t, nil
}

// DecodeTIFF decodes the TIFF variants FotoLibro writes (strips, 8-bit chunky,
// compression none / LZW / Deflate / PackBits, optional horizontal predictor)
// as pha_dump tiff_decode does, and falls back to golang.org/x/image/tiff for
// anything else. Result: *image.Gray for 1 sample (WhiteIsZero inverted),
// *image.NRGBA otherwise (2 = gray+alpha, 3 = RGB, 4 = RGBA; the alpha sample
// is taken as straight alpha, as pha_dump does).
func DecodeTIFF(buf []byte) (image.Image, error) {
	t, err := ParseTIFF(buf)
	if err != nil {
		return nil, err
	}
	px, err := tiffPixels(buf, t)
	if err != nil {
		if errors.Is(err, errTIFFVariant) {
			if t.Width <= 0 || t.Height <= 0 || t.Width > 1<<16 || t.Height > 1<<16 || t.Width*t.Height > MaxTIFFPixels {
				return nil, fmt.Errorf("pha: TIFF size %dx%d implausible", t.Width, t.Height)
			}
			return tiff.Decode(bytes.NewReader(buf))
		}
		return nil, err
	}
	w, h, spp := t.Width, t.Height, t.SamplesPerPixel
	if spp == 1 {
		g := image.NewGray(image.Rect(0, 0, w, h))
		copy(g.Pix, px)
		if t.Photometric == 0 {
			for i := range g.Pix {
				g.Pix[i] = 255 - g.Pix[i]
			}
		}
		return g, nil
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	n := w * h
	for i := 0; i < n; i++ {
		s := px[i*spp:]
		d := img.Pix[4*i:]
		switch spp {
		case 2:
			d[0], d[1], d[2], d[3] = s[0], s[0], s[0], s[1]
		case 3:
			d[0], d[1], d[2], d[3] = s[0], s[1], s[2], 255
		case 4:
			d[0], d[1], d[2], d[3] = s[0], s[1], s[2], s[3]
		}
	}
	return img, nil
}

// MaxTIFFPixels is the largest TIFF DecodeTIFF decodes natively (200 megapixels,
// far above any photo or FotoLibro render). Larger claims are refused before
// any pixel buffer is allocated.
const MaxTIFFPixels = 200_000_000

var errTIFFVariant = errors.New("pha: TIFF variant not handled natively")

func tiffPixels(buf []byte, t *TIFFInfo) ([]byte, error) {
	w, h, spp := t.Width, t.Height, t.SamplesPerPixel
	switch {
	case t.BitsPerSample != 8, t.Planar != 1, spp < 1, spp > 4, t.Tiled, t.Photometric == 3:
		return nil, errTIFFVariant
	}
	switch t.Compression {
	case 1, 5, 8, 32946, 32773:
	default:
		return nil, errTIFFVariant
	}
	if w <= 0 || h <= 0 || w > 1<<16 || h > 1<<16 || w*h > MaxTIFFPixels {
		return nil, fmt.Errorf("pha: TIFF size %dx%d implausible", w, h)
	}
	if len(t.StripOffsets) == 0 || len(t.StripOffsets) != len(t.StripByteCounts) {
		return nil, errTIFFVariant
	}
	rps := t.RowsPerStrip
	if rps <= 0 || rps > h {
		rps = h
	}
	rl := w * spp
	// The header is untrusted: the output grows with the data actually
	// decoded instead of being allocated up front from the claimed size.
	var out []byte
	for i, o := range t.StripOffsets {
		rows := rps
		if r := h - i*rps; r < rows {
			rows = r
		}
		if rows <= 0 {
			break
		}
		c := t.StripByteCounts[i]
		if o < 0 || c < 0 || o+c > len(buf) {
			return nil, fmt.Errorf("pha: TIFF strip %d out of range", i)
		}
		seg := buf[o : o+c]
		want := rows * rl
		var dec []byte
		var err error
		switch t.Compression {
		case 1:
			if len(seg) < want {
				return nil, fmt.Errorf("pha: TIFF strip %d has %d bytes, want %d", i, len(seg), want)
			}
			dec = seg
		case 32773:
			dec = PackBits(seg, want)
		case 8, 32946:
			dec, err = readAllLimit(zlibReader(seg), want)
		case 5:
			dec, err = readAllLimit(lzw.NewReader(bytes.NewReader(seg), lzw.MSB, 8), want)
		}
		if err != nil {
			return nil, fmt.Errorf("pha: TIFF strip %d: %w", i, err)
		}
		if len(dec) < want {
			return nil, fmt.Errorf("pha: TIFF strip %d decodes to %d bytes, want %d", i, len(dec), want)
		}
		out = append(out, dec[:want]...)
	}
	if len(out) < rl*h {
		return nil, fmt.Errorf("pha: TIFF pixel data short (%d of %d bytes)", len(out), rl*h)
	}
	if t.Predictor == 2 {
		for y := 0; y < h; y++ {
			r := out[y*rl : (y+1)*rl]
			for x := spp; x < rl; x++ {
				r[x] += r[x-spp]
			}
		}
	}
	return out, nil
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

func zlibReader(seg []byte) io.Reader {
	zr, err := zlib.NewReader(bytes.NewReader(seg))
	if err != nil {
		return errReader{err}
	}
	return zr
}

func readAllLimit(r io.Reader, want int) ([]byte, error) {
	// Grow with the data instead of trusting want: a tiny stream that claims
	// a huge strip must not allocate it.
	var buf bytes.Buffer
	_, err := io.CopyN(&buf, r, int64(want))
	if err == io.ErrUnexpectedEOF || err == io.EOF {
		return buf.Bytes(), nil
	}
	return buf.Bytes(), err
}

// PackBits decodes TIFF PackBits data until expected bytes are produced or
// the input ends.
func PackBits(src []byte, expected int) []byte {
	// One PackBits byte pair expands to at most 128 bytes.
	capHint := expected
	if m := 64*len(src) + 128; m < capHint {
		capHint = m
	}
	out := make([]byte, 0, capHint)
	i, n := 0, len(src)
	for i < n && len(out) < expected {
		c := int(src[i])
		i++
		switch {
		case c < 128:
			end := i + c + 1
			if end > n {
				end = n
			}
			out = append(out, src[i:end]...)
			i += c + 1
		case c > 128:
			if i < n {
				b := src[i]
				for k := 0; k < 257-c; k++ {
					out = append(out, b)
				}
			}
			i++
		}
	}
	return out
}
