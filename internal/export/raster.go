package export

import (
	"errors"
	"fmt"
	"io"
	"time"

	"pliego/internal/export/jpeg444"
)

// RGB is a packed 8-bit sRGB image, 3 bytes per pixel, rows top to bottom.
type RGB struct {
	W, H int
	Pix  []byte
}

// NewRGB allocates a white image.
func NewRGB(w, h int) *RGB {
	m := &RGB{W: w, H: h, Pix: make([]byte, w*h*3)}
	for i := range m.Pix {
		m.Pix[i] = 255
	}
	return m
}

// Crop returns the columns [x0, x1) of m as a new image (full height).
func (m *RGB) Crop(x0, x1 int) *RGB {
	if x0 == 0 && x1 == m.W {
		return m
	}
	w := x1 - x0
	out := &RGB{W: w, H: m.H, Pix: make([]byte, w*m.H*3)}
	for y := 0; y < m.H; y++ {
		copy(out.Pix[y*w*3:(y+1)*w*3], m.Pix[(y*m.W+x0)*3:(y*m.W+x1)*3])
	}
	return out
}

// Formats.
const (
	FormatTIFF = "tiff"
	FormatPNG  = "png"
	FormatJPEG = "jpeg"
)

// Ext returns the file extension of a format.
func Ext(format string) string {
	switch format {
	case FormatTIFF:
		return ".tif"
	case FormatJPEG:
		return ".jpg"
	}
	return ".png"
}

// EncodeOptions are shared by every encoder.
type EncodeOptions struct {
	DPI      int
	Software string    // "Pliego <version>"
	Time     time.Time // TIFF DateTime
}

// Encode writes m in the given format with dpi metadata and sRGB declared.
func Encode(w io.Writer, m *RGB, format string, o EncodeOptions) error {
	if m.W < 1 || m.H < 1 || len(m.Pix) < m.W*m.H*3 {
		return errors.New("export: empty or short image")
	}
	switch format {
	case FormatTIFF:
		return WriteTIFF(w, m, o)
	case FormatPNG:
		return WritePNG(w, m, o)
	case FormatJPEG:
		return jpeg444.EncodeRGB(w, m.Pix, m.W, m.H, jpeg444.Options{Quality: 100, DPI: o.DPI, ICC: SRGBProfile()})
	}
	return fmt.Errorf("export: unknown format %q", format)
}
