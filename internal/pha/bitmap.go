package pha

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
)

// TIEBitmap container formats (8.1).
const (
	BitmapNone = 0
	BitmapTIFF = 1 // TImageEnIO stream (TIFF seen; PNG possible)
	BitmapJPEG = 3
	BitmapPNG  = 8
	BitmapRaw  = 10001 // ImageEn TIEBITMAPRAW
)

// BitmapFormatName returns pha_dump's name of a bitmap container format.
func BitmapFormatName(f uint32) string {
	switch f {
	case 0:
		return "none"
	case 1:
		return "ImageEnIO stream (TIFF/PNG)"
	case 3:
		return "JPEG"
	case 8:
		return "PNG"
	case 10001:
		return "TIEBITMAPRAW"
	}
	return "unknown"
}

// RawMagic is the signature of an ImageEn RAW bitmap.
const RawMagic = "TIEBITMAPRAW"

// RawHeaderSize is the offset of the pixel rows in a TIEBITMAPRAW payload.
const RawHeaderSize = 0x4B

// Bitmap is a serialized TIEBitmap (layer cached render, sheet thumbnail,
// brush). The pixels are not read by Open; use File.DecodeBitmap.
type Bitmap struct {
	Format uint32 // container format (0 none, 1 TIFF stream, 3 JPEG, 8 PNG, 10001 RAW)
	Size   int64  // payload bytes
	Offset int64  // file offset of the payload

	// RAW header (IsRaw): Width, Height, PixelFormat (5 = ie24RGB), UnkHdr
	// (bytes 0x1D..0x4A), HasAlpha (-1 unknown, else the stored byte),
	// AlphaAllOpaqueFlag (-1 unknown), LengthFormulaOK (HasLengthCheck).
	IsRaw              bool
	PixelFormat        int
	UnkHdr             []byte
	HasAlpha           int
	AlphaAllOpaqueFlag int
	HasLengthCheck     bool
	LengthFormulaOK    bool
	// Info: magic and dimensions for non-RAW payloads (TIFF/JPEG/PNG); for RAW
	// Info.Width/Height are the RAW dimensions and Info.Magic is "TIEBITMAPRAW".
	Info ImageInfo
}

// Empty reports a bitmap without payload.
func (b Bitmap) Empty() bool { return b.Size == 0 }

// Blob returns the payload location.
func (b Bitmap) Blob() Blob { return Blob{Offset: b.Offset, Length: b.Size} }

// Width returns the pixel width when known (0 otherwise).
func (b Bitmap) Width() int { return b.Info.Width }

// Height returns the pixel height when known (0 otherwise).
func (b Bitmap) Height() int { return b.Info.Height }

// Kind returns the sniffed payload kind: "TIEBITMAPRAW", "TIFF", "JPEG", "PNG", ... ("" if empty).
func (b Bitmap) Kind() string { return b.Info.Magic }

func readUpTo(r io.ReaderAt, off int64, n int) []byte {
	if n <= 0 {
		return nil
	}
	b := make([]byte, n)
	k, _ := r.ReadAt(b, off)
	return b[:k]
}

func readExact(r io.ReaderAt, off int64, n int) ([]byte, bool) {
	b := readUpTo(r, off, n)
	return b, len(b) == n
}

func bitmapInfo(r io.ReaderAt, format uint32, off, size int64) Bitmap {
	d := Bitmap{Format: format, Size: size, Offset: off, HasAlpha: -1, AlphaAllOpaqueFlag: -1}
	if size == 0 {
		return d
	}
	hn := size
	if hn > 0x60 {
		hn = 0x60
	}
	head := readUpTo(r, off, int(hn))
	if format == BitmapRaw && len(head) >= 12 && string(head[:12]) == RawMagic && size >= RawHeaderSize {
		w := binary.LittleEndian.Uint32(head[0x14:])
		h := binary.LittleEndian.Uint32(head[0x18:])
		pf := head[0x1C]
		d.IsRaw = true
		d.Info = ImageInfo{Magic: RawMagic, Width: int(w), Height: int(h), has: hasWidth | hasHeight}
		d.PixelFormat = int(pf)
		d.UnkHdr = append([]byte(nil), head[0x1D:0x4B]...)
		if pf == 5 && rawSizeOK(int(w), int(h)) {
			stride := (int64(w)*3 + 3) &^ 3
			pend := off + RawHeaderSize + stride*int64(h)
			if pend < off+size {
				ha := readUpTo(r, pend, 1)
				if len(ha) == 1 {
					d.HasAlpha = int(ha[0])
					if ha[0] == 1 {
						lastb := pend + 1 + ((int64(w)+3)&^3)*int64(h)
						if lastb < off+size {
							if x := readUpTo(r, lastb, 1); len(x) == 1 {
								d.AlphaAllOpaqueFlag = int(x[0])
							}
						}
					}
					exp := RawHeaderSize + stride*int64(h) + 1
					if ha[0] == 1 {
						exp += 1 + ((int64(w)+3)&^3)*int64(h)
					}
					d.HasLengthCheck = true
					d.LengthFormulaOK = exp == size
				}
			}
		}
		return d
	}
	d.Info = ImageInfo{Magic: Sniff(head)}
	if m := d.Info.Magic; m == "JPEG" || m == "PNG" || m == "TIFF" {
		d.Info = imageDims(r, off, size, m)
	}
	return d
}

// Sniff identifies a payload by its first bytes: "JPEG", "PNG", "TIFF",
// "TIEBITMAPRAW", "MASK@AB", "BMP?", else the hex of the first 8 bytes.
func Sniff(head []byte) string {
	switch {
	case bytes.HasPrefix(head, []byte{0xff, 0xd8, 0xff}):
		return "JPEG"
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")):
		return "PNG"
	case bytes.HasPrefix(head, []byte("II*\x00")) || bytes.HasPrefix(head, []byte("MM\x00*")):
		return "TIFF"
	case bytes.HasPrefix(head, []byte(RawMagic)):
		return "TIEBITMAPRAW"
	case bytes.HasPrefix(head, []byte(".mask@AB")):
		return "MASK@AB"
	case bytes.HasPrefix(head, []byte("BM")):
		return "BMP?"
	}
	if len(head) > 8 {
		head = head[:8]
	}
	return hex.EncodeToString(head)
}

// ImageInfo is the header information of an embedded image file (pha_dump
// image_dims): no pixels are decoded.
type ImageInfo struct {
	Magic               string // see Sniff; "" when there is no payload
	Width, Height       int
	PNGBitDepth         int
	PNGColorType        int
	JPEGSOF             string // "baseline" or "progressive"
	ExifOrientation     int
	ExifDateTime        string // DateTimeOriginal "YYYY:MM:DD HH:MM:SS"
	TIFFCompression     int
	TIFFSamplesPerPixel int
	has                 uint16
}

const (
	hasWidth = 1 << iota
	hasHeight
	hasPNG
	hasSOF
	hasExifOrient
	hasExifDT
	hasTIFFComp
	hasTIFFSPP
)

// HasSize reports whether Width and Height are known.
func (i ImageInfo) HasSize() bool { return i.has&(hasWidth|hasHeight) == hasWidth|hasHeight }

// HasExifOrientation reports whether an EXIF orientation tag was found.
func (i ImageInfo) HasExifOrientation() bool { return i.has&hasExifOrient != 0 }

// probeImage sniffs the payload and reads its dimensions.
func probeImage(r io.ReaderAt, off, size int64) ImageInfo {
	n := size
	if n > 16 {
		n = 16
	}
	magic := Sniff(readUpTo(r, off, int(n)))
	return imageDims(r, off, size, magic)
}

// ProbeImage returns the header information of an image file held in memory.
func ProbeImage(data []byte) ImageInfo {
	return probeImage(bytes.NewReader(data), 0, int64(len(data)))
}

type errDims struct{}

func imageDims(r io.ReaderAt, off, size int64, magic string) (info ImageInfo) {
	info.Magic = magic
	defer func() {
		if e := recover(); e != nil {
			if _, ok := e.(errDims); !ok {
				panic(e)
			}
			info = ImageInfo{Magic: magic}
		}
	}()
	get := func(o int64, n int) []byte {
		b, ok := readExact(r, o, n)
		if !ok {
			panic(errDims{})
		}
		return b
	}
	switch magic {
	case "PNG":
		b := get(off+16, 10)
		info.Width = int(binary.BigEndian.Uint32(b))
		info.Height = int(binary.BigEndian.Uint32(b[4:]))
		info.PNGBitDepth, info.PNGColorType = int(b[8]), int(b[9])
		info.has |= hasWidth | hasHeight | hasPNG
	case "JPEG":
		jpegInfo(r, off, size, &info, get)
	case "TIFF":
		var bo binary.ByteOrder = binary.LittleEndian
		if string(get(off, 2)) != "II" {
			bo = binary.BigEndian
		}
		ifd := int64(bo.Uint32(get(off+4, 4)))
		if ifd+2 > size {
			return
		}
		n := int64(bo.Uint16(get(off+ifd, 2)))
		if ifd+2+12*n > size {
			return
		}
		for k := int64(0); k < n; k++ {
			e := get(off+ifd+2+12*k, 12)
			tag, typ := bo.Uint16(e), bo.Uint16(e[2:])
			var v int
			if typ == 3 {
				v = int(bo.Uint16(e[8:]))
			} else {
				v = int(bo.Uint32(e[8:]))
			}
			switch tag {
			case 256:
				info.Width, info.has = v, info.has|hasWidth
			case 257:
				info.Height, info.has = v, info.has|hasHeight
			case 259:
				info.TIFFCompression, info.has = v, info.has|hasTIFFComp
			case 277:
				info.TIFFSamplesPerPixel, info.has = v, info.has|hasTIFFSPP
			}
		}
	}
	return
}

func jpegInfo(r io.ReaderAt, off, size int64, info *ImageInfo, get func(int64, int) []byte) {
	i, end := off+2, off+size
	for i+4 <= end && get(i, 1)[0] == 0xFF {
		m := get(i+1, 1)[0]
		if m == 0xFF {
			i++
			continue
		}
		ln := int64(binary.BigEndian.Uint16(get(i+2, 2)))
		if m == 0xE1 {
			if b, ok := readExact(r, i+4, 6); ok && string(b) == "Exif\x00\x00" {
				exifInfo(readUpTo(r, i+10, int(ln-8)), info)
			}
		}
		if m == 0xC0 || m == 0xC1 || m == 0xC2 {
			b := get(i+4, 5)
			info.Height = int(binary.BigEndian.Uint16(b[1:]))
			info.Width = int(binary.BigEndian.Uint16(b[3:]))
			info.has |= hasWidth | hasHeight | hasSOF
			if m == 0xC2 {
				info.JPEGSOF = "progressive"
			} else {
				info.JPEGSOF = "baseline"
			}
			break
		}
		if m == 0xDA {
			break
		}
		i += 2 + ln
	}
}

// exifInfo reads orientation and DateTimeOriginal from a TIFF-structured EXIF
// block (errors keep what was found so far, as pha_dump).
func exifInfo(t []byte, info *ImageInfo) {
	defer func() { recover() }()
	if len(t) < 8 {
		return
	}
	var bo binary.ByteOrder = binary.BigEndian
	if string(t[:2]) == "II" {
		bo = binary.LittleEndian
	}
	type ent struct {
		tag, typ uint16
		cnt      uint32
		val      []byte
	}
	ents := func(o int) []ent {
		k := int(bo.Uint16(t[o:]))
		out := make([]ent, 0, k)
		for j := 0; j < k; j++ {
			p := o + 2 + 12*j
			e := t[p : p+12]
			out = append(out, ent{bo.Uint16(e), bo.Uint16(e[2:]), bo.Uint32(e[4:]), e[8:12]})
		}
		return out
	}
	for _, e := range ents(int(bo.Uint32(t[4:]))) {
		if e.tag == 0x112 {
			info.ExifOrientation = int(bo.Uint16(e.val))
			info.has |= hasExifOrient
		} else if e.tag == 0x8769 {
			for _, e2 := range ents(int(bo.Uint32(e.val))) {
				if e2.tag == 0x9003 {
					o := int(bo.Uint32(e2.val))
					end := o + int(e2.cnt)
					if end > len(t) {
						end = len(t)
					}
					s := t[o:end]
					s = bytes.TrimRight(s, "\x00")
					rs := make([]rune, len(s))
					for k, c := range s {
						rs[k] = rune(c) // latin1
					}
					info.ExifDateTime = string(rs)
					info.has |= hasExifDT
				}
			}
		}
	}
}

// ----------------------------------------------------------------------------- pixels

// DecodeBitmap decodes a cached render / thumbnail / brush to an image
// (re-opens the file read-only). RAW and TIFF payloads give *image.NRGBA
// (or *image.Gray for 1-sample TIFFs); JPEG/PNG use the standard decoders.
func (f *File) DecodeBitmap(b Bitmap) (image.Image, error) {
	if b.Empty() {
		return nil, errors.New("pha: empty bitmap")
	}
	data, err := f.ReadBlob(b.Blob())
	if err != nil {
		return nil, err
	}
	return DecodeImageBytes(data)
}

// DecodeImageBytes decodes a TIEBITMAPRAW, TIFF, JPEG or PNG payload.
func DecodeImageBytes(data []byte) (image.Image, error) {
	switch Sniff(data) {
	case "TIEBITMAPRAW":
		return DecodeRaw(data, false)
	case "TIFF":
		return DecodeTIFF(data)
	case "JPEG":
		return jpeg.Decode(bytes.NewReader(data))
	case "PNG":
		return png.Decode(bytes.NewReader(data))
	}
	return nil, fmt.Errorf("pha: unknown image payload %s", Sniff(data))
}

// RawHeader is the header of a TIEBITMAPRAW payload.
type RawHeader struct {
	Width, Height int
	PixelFormat   int
	HasAlpha      bool
}

// ParseRawHeader reads the header of a TIEBITMAPRAW payload.
func ParseRawHeader(data []byte) (RawHeader, error) {
	if len(data) < RawHeaderSize || string(data[:12]) != RawMagic {
		return RawHeader{}, errors.New("pha: not a TIEBITMAPRAW payload")
	}
	h := RawHeader{Width: int(binary.LittleEndian.Uint32(data[0x14:])),
		Height: int(binary.LittleEndian.Uint32(data[0x18:])), PixelFormat: int(data[0x1C])}
	// The header values are untrusted: only plausible sizes (as DecodeRaw
	// accepts) locate the alpha flag, computed in int64 so it cannot overflow.
	if h.PixelFormat == 5 && rawSizeOK(h.Width, h.Height) {
		pend := int64(RawHeaderSize) + (int64(h.Width)*3+3)&^3*int64(h.Height)
		if pend < int64(len(data)) {
			h.HasAlpha = data[pend] == 1
		}
	}
	return h, nil
}

// DecodeRaw decodes a TIEBITMAPRAW payload (pixel format 5 = 24-bit BGR,
// top-down, stride (3w+3)&^3, then u8 hasAlpha and, when 1, an 8-bit alpha
// plane with stride (w+3)&^3). The alpha plane is used (straight alpha) unless
// ignoreAlpha is set or every alpha value is 255, exactly as pha_dump raw_rows.
// Text renders are black RGB with the glyphs in the alpha plane.
func DecodeRaw(data []byte, ignoreAlpha bool) (*image.NRGBA, error) {
	h, err := ParseRawHeader(data)
	if err != nil {
		return nil, err
	}
	if h.PixelFormat != 5 {
		return nil, fmt.Errorf("pha: TIEBITMAPRAW pixel format %d not decoded", h.PixelFormat)
	}
	w, ht := h.Width, h.Height
	if w <= 0 || ht <= 0 || w > 1<<16 || ht > 1<<16 {
		return nil, fmt.Errorf("pha: TIEBITMAPRAW size %dx%d implausible", w, ht)
	}
	stride := (w*3 + 3) &^ 3
	pix := RawHeaderSize
	if pix+stride*ht > len(data) {
		return nil, errors.New("pha: TIEBITMAPRAW pixel data truncated")
	}
	astride := (w + 3) &^ 3
	abase := pix + stride*ht + 1
	useAlpha := h.HasAlpha && !ignoreAlpha
	if useAlpha && abase+astride*(ht-1)+w > len(data) {
		return nil, errors.New("pha: TIEBITMAPRAW alpha plane truncated")
	}
	if useAlpha {
		opaque := true
		for y := 0; y < ht && opaque; y++ {
			row := data[abase+y*astride : abase+y*astride+w]
			for _, a := range row {
				if a != 255 {
					opaque = false
					break
				}
			}
		}
		if opaque {
			useAlpha = false
		}
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, ht))
	for y := 0; y < ht; y++ {
		src := data[pix+y*stride:]
		dst := img.Pix[y*img.Stride:]
		var arow []byte
		if useAlpha {
			arow = data[abase+y*astride:]
		}
		for x := 0; x < w; x++ {
			dst[4*x] = src[3*x+2]
			dst[4*x+1] = src[3*x+1]
			dst[4*x+2] = src[3*x]
			if useAlpha {
				dst[4*x+3] = arow[x]
			} else {
				dst[4*x+3] = 255
			}
		}
	}
	return img, nil
}

// rawSizeOK reports a plausible TIEBITMAPRAW size (DecodeRaw's limits).
func rawSizeOK(w, h int) bool { return w > 0 && h > 0 && w <= 1<<16 && h <= 1<<16 }
