package media

import (
	"errors"
	"image"
	"image/color"
	_ "image/gif"  // register decoder
	_ "image/jpeg" // register decoder
	_ "image/png"  // register decoder
	"io"
	"os"
	"sync"
	"time"

	_ "golang.org/x/image/bmp"  // register decoder
	_ "golang.org/x/image/tiff" // register decoder
	_ "golang.org/x/image/webp" // register decoder
)

// Info describes an image file.
type Info struct {
	Format        string
	Width         int // upright (EXIF orientation applied)
	Height        int
	RawWidth      int // as stored
	RawHeight     int
	Orientation   int
	ICC           bool
	Alpha         bool
	CMYK          bool
	Bytes         int64
	ModTime       time.Time
	Taken         string // EXIF shot date "2006-01-02T15:04:05" (camera local time), "" if none
	BrowserNative bool
	Decodable     bool // Go can decode it (derivatives are possible)
	Err           string
}

// ErrUnsupported is returned for formats Go cannot decode (HEIC, AVIF, unknown).
var ErrUnsupported = errors.New("unsupported image format")

type cacheKey struct {
	path  string
	size  int64
	mtime int64
}

var (
	probeMu    sync.Mutex
	probeCache = map[cacheKey]Info{}
)

// Probe inspects an image file. Results are cached by (path, size, mtime).
func Probe(path string) (Info, error) {
	st, err := os.Stat(path)
	if err != nil {
		return Info{}, err
	}
	key := cacheKey{path, st.Size(), st.ModTime().UnixNano()}
	probeMu.Lock()
	if in, ok := probeCache[key]; ok {
		probeMu.Unlock()
		return in, nil
	}
	probeMu.Unlock()
	in := probe(path, st)
	probeMu.Lock()
	if len(probeCache) > 20000 {
		probeCache = map[cacheKey]Info{}
	}
	probeCache[key] = in
	probeMu.Unlock()
	return in, nil
}

func probe(path string, st os.FileInfo) Info {
	in := Info{Format: FormatUnknown, Orientation: 1, Bytes: st.Size(), ModTime: st.ModTime()}
	f, err := os.Open(path)
	if err != nil {
		in.Err = err.Error()
		return in
	}
	defer f.Close()
	head := make([]byte, 32)
	n, _ := io.ReadFull(f, head)
	in.Format = Sniff(head[:n])
	switch in.Format {
	case FormatUnknown:
		in.Err = "not a recognised image format"
		return in
	case FormatHEIC, FormatAVIF:
		in.Err = in.Format + " files are stored but cannot be displayed in this version"
		return in
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		in.Err = err.Error()
		return in
	}
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		in.Err = "cannot read image header: " + err.Error()
		return in
	}
	in.Decodable = true
	in.RawWidth, in.RawHeight = cfg.Width, cfg.Height
	m := scanMeta(path, in.Format)
	in.Orientation = m.orientation
	in.Taken = m.taken
	in.ICC = len(m.icc) > 0
	in.Alpha = m.alpha || modelHasAlpha(cfg.ColorModel, in.Format)
	in.CMYK = m.cmyk || cfg.ColorModel == color.CMYKModel
	in.Width, in.Height = in.RawWidth, in.RawHeight
	if in.Orientation >= 5 {
		in.Width, in.Height = in.RawHeight, in.RawWidth
	}
	switch in.Format {
	case FormatJPEG:
		in.BrowserNative = !in.CMYK
	case FormatPNG, FormatGIF, FormatWebP:
		in.BrowserNative = true
	}
	return in
}

func modelHasAlpha(cm color.Model, format string) bool {
	switch format {
	case FormatJPEG, FormatGIF, FormatPNG, FormatWebP:
		// These are decided from the file's own chunks/flags.
		if format == FormatWebP && cm == color.NYCbCrAModel {
			return true
		}
		return false
	}
	switch cm {
	// x/image reports plain RGB TIFF/BMP as RGBAModel, so only non-premultiplied
	// and pure alpha models count; TIFF alpha comes from ExtraSamples.
	case color.NRGBAModel, color.NRGBA64Model, color.AlphaModel, color.Alpha16Model, color.NYCbCrAModel:
		return true
	}
	if p, ok := cm.(color.Palette); ok {
		for _, c := range p {
			if _, _, _, a := c.RGBA(); a < 0xffff {
				return true
			}
		}
	}
	return false
}

// ICCProfile returns the embedded ICC profile of an image file, or nil.
func ICCProfile(path, format string) []byte {
	return scanMeta(path, format).icc
}
