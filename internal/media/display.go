package media

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"sync"

	xdraw "golang.org/x/image/draw"

	"pliego/internal/pha"
)

// DisplaySizes are the allowed `max` values besides 0 (full size).
var DisplaySizes = []int{256, 512, 1024, 2048, 4096}

// RoundMax rounds a requested longest side up to one of DisplaySizes.
// 0 stays 0 (full size); values above 4096 become 4096.
func RoundMax(n int) int {
	if n <= 0 {
		return 0
	}
	for _, s := range DisplaySizes {
		if n <= s {
			return s
		}
	}
	return DisplaySizes[len(DisplaySizes)-1]
}

// CanServeOriginal reports whether the original bytes are browser-decodable,
// upright and within max (architecture §4.1 display).
func CanServeOriginal(in Info, max int) bool {
	switch in.Format {
	case FormatJPEG, FormatPNG, FormatGIF, FormatWebP:
	default:
		return false
	}
	if in.Orientation != 1 || in.CMYK {
		return false
	}
	return max == 0 || max >= in.Width && max >= in.Height
}

// Derivative is an encoded display derivative.
type Derivative struct {
	Data        []byte
	ContentType string
	Path        string // cache file, "" when it could not be cached
}

var (
	lockMu sync.Mutex
	locks  = map[string]*sync.Mutex{}
)

func keyLock(k string) *sync.Mutex {
	lockMu.Lock()
	defer lockMu.Unlock()
	l, ok := locks[k]
	if !ok {
		l = &sync.Mutex{}
		locks[k] = l
	}
	return l
}

// Derive returns an upright derivative of src (project-relative rel) whose
// longest side is at most max (0 = full size). It is cached in
// <projectDir>/.cache/display/ and regenerated when the source changes.
func Derive(projectDir, rel, src string, in Info, max int) (*Derivative, error) {
	return DeriveOpts(projectDir, rel, src, in, max, false)
}

// DeriveOpts is Derive with a lossless option: lossless derivatives are
// always PNG (print export, docs/export.md §12.3) and cached under their own
// name ("-L").
func DeriveOpts(projectDir, rel, src string, in Info, max int, lossless bool) (*Derivative, error) {
	if !in.Decodable {
		return nil, ErrUnsupported
	}
	usePNG := in.Alpha || max == 0 || lossless
	ext, ctype := ".jpg", "image/jpeg"
	if usePNG {
		ext, ctype = ".png", "image/png"
	}
	sum := sha1.Sum([]byte(rel))
	suffix := ""
	if lossless {
		suffix = "-L"
	}
	name := fmt.Sprintf("%s-%d-%d%s%s", hex.EncodeToString(sum[:]), in.Bytes, max, suffix, ext)
	cacheDir := filepath.Join(projectDir, ".cache", "display")
	cachePath := filepath.Join(cacheDir, name)

	l := keyLock(cachePath)
	l.Lock()
	defer l.Unlock()

	if st, err := os.Stat(cachePath); err == nil && !st.ModTime().Before(in.ModTime) {
		if data, err := os.ReadFile(cachePath); err == nil {
			return &Derivative{Data: data, ContentType: ctype, Path: cachePath}, nil
		}
	}

	var img image.Image
	var err error
	if in.Format == FormatTIFF {
		// pha.DecodeTIFF handles ImageEn's RGBA PackBits TIFFs (FotoLibro
		// renders kept under import/baked/), which golang.org/x/image/tiff
		// decodes with a lost alpha and wrong strip ends; it falls back to
		// x/image for other TIFF layouts.
		data, rerr := os.ReadFile(src)
		if rerr != nil {
			return nil, rerr
		}
		img, err = pha.DecodeTIFF(data)
	} else {
		f, oerr := os.Open(src)
		if oerr != nil {
			return nil, oerr
		}
		img, _, err = image.Decode(f)
		f.Close()
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	img = render(img, in.Orientation, max)

	var buf bytes.Buffer
	if usePNG {
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(&buf, img); err != nil {
			return nil, err
		}
	} else {
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
			return nil, err
		}
	}
	data := buf.Bytes()
	if icc := ICCProfile(src, in.Format); isRGBProfile(icc) {
		if usePNG {
			data = insertPNGICC(data, icc)
		} else {
			data = insertJPEGICC(data, icc)
		}
	}
	d := &Derivative{Data: data, ContentType: ctype}
	if err := os.MkdirAll(cacheDir, 0o755); err == nil {
		tmp := cachePath + ".tmp"
		if os.WriteFile(tmp, data, 0o644) == nil && os.Rename(tmp, cachePath) == nil {
			d.Path = cachePath
		} else {
			os.Remove(tmp)
		}
	}
	return d, nil
}

// render scales img so its upright longest side is at most max (never
// enlarging), then applies the EXIF orientation.
func render(img image.Image, orientation, max int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	tw, th := w, h
	if max > 0 && (w > max || h > max) {
		if w >= h {
			tw, th = max, maxInt(1, int(float64(h)*float64(max)/float64(w)+0.5))
		} else {
			tw, th = maxInt(1, int(float64(w)*float64(max)/float64(h)+0.5)), max
		}
	}
	var dst *image.NRGBA
	if tw != w || th != h {
		dst = image.NewNRGBA(image.Rect(0, 0, tw, th))
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	} else {
		dst = image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	}
	return Orient(dst, orientation)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// Orient applies an EXIF orientation (1-8) and returns an upright image.
func Orient(src *image.NRGBA, o int) *image.NRGBA {
	if o <= 1 || o > 8 {
		return src
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch o {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			si := src.PixOffset(x+src.Rect.Min.X, y+src.Rect.Min.Y)
			di := dst.PixOffset(dx, dy)
			copy(dst.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return dst
}

// isRGBProfile reports whether an ICC profile describes an RGB colour space,
// so it can be copied into an RGB derivative.
func isRGBProfile(icc []byte) bool {
	return len(icc) >= 20 && string(icc[16:20]) == "RGB "
}

// insertPNGICC inserts an iCCP chunk after IHDR.
func insertPNGICC(data, icc []byte) []byte {
	const ihdrEnd = 8 + 8 + 13 + 4
	if len(data) < ihdrEnd {
		return data
	}
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(icc)
	zw.Close()
	body := append([]byte("ICC Profile\x00\x00"), z.Bytes()...)
	chunk := make([]byte, 0, len(body)+12)
	chunk = binary.BigEndian.AppendUint32(chunk, uint32(len(body)))
	chunk = append(chunk, "iCCP"...)
	chunk = append(chunk, body...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	out := make([]byte, 0, len(data)+len(chunk))
	out = append(out, data[:ihdrEnd]...)
	out = append(out, chunk...)
	return append(out, data[ihdrEnd:]...)
}

// insertJPEGICC inserts APP2 ICC_PROFILE segments after SOI.
func insertJPEGICC(data, icc []byte) []byte {
	if len(data) < 2 {
		return data
	}
	const maxChunk = 65519
	count := (len(icc) + maxChunk - 1) / maxChunk
	if count > 255 {
		return data
	}
	out := make([]byte, 0, len(data)+len(icc)+count*18)
	out = append(out, data[:2]...)
	for i := 0; i < count; i++ {
		part := icc[i*maxChunk : min((i+1)*maxChunk, len(icc))]
		out = append(out, 0xFF, 0xE2)
		out = binary.BigEndian.AppendUint16(out, uint16(2+14+len(part)))
		out = append(out, "ICC_PROFILE\x00"...)
		out = append(out, byte(i+1), byte(count))
		out = append(out, part...)
	}
	return append(out, data[2:]...)
}
