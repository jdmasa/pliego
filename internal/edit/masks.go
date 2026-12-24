package edit

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"pliego/internal/yamlio"
)

// Built-in masks (docs/masks.md): the editor draws one of its own mask shapes
// at the frame's aspect and sends it as a PNG. The server stores it in the
// book as an 8-bit greyscale PNG (white = visible, format §5.2 `mask`) under
// assets/masks/<name>, re-encoded from the decoded pixels so only a plain
// grey image is ever written. Names are stable ("pliego-heart-1024x683.png")
// and a name that is already in the book is reused, never overwritten, so the
// path the editor computes is always the path that ends up in the YAML.

// MaskStored is the answer of POST …/masks.
type MaskStored struct {
	Path    string `json:"path"`
	Created bool   `json:"created"`
}

// Mask upload limits.
const (
	MaxMaskUpload = 4 << 20
	MaxMaskSide   = 2048
	MinMaskSide   = 16
)

// maskNameRe is the only file name a built-in mask may have: pliego-<id>-<W>x<H>.png.
var maskNameRe = regexp.MustCompile(`^pliego-[a-z0-9]+(?:-[a-z0-9]+){0,5}-([0-9]{2,4})x([0-9]{2,4})\.png$`)

// maskSize returns the pixel size a mask name declares, or ok=false.
func maskSize(name string) (w, h int, ok bool) {
	if len(name) > 80 {
		return 0, 0, false
	}
	m := maskNameRe.FindStringSubmatch(name)
	if m == nil {
		return 0, 0, false
	}
	w, _ = strconv.Atoi(m[1])
	h, _ = strconv.Atoi(m[2])
	if w < MinMaskSide || h < MinMaskSide || w > MaxMaskSide || h > MaxMaskSide {
		return 0, 0, false
	}
	return w, h, true
}

// greyMask turns a decoded mask into 8-bit grey: alpha when the image has any
// transparency, otherwise luminance (the renderer's rule, format §5.2).
func greyMask(src image.Image) *image.Gray {
	b := src.Bounds()
	out := image.NewGray(image.Rect(0, 0, b.Dx(), b.Dy()))
	useAlpha := false
	for y := b.Min.Y; y < b.Max.Y && !useAlpha; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := src.At(x, y).RGBA(); a < 0xffff {
				useAlpha = true
				break
			}
		}
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
			v := c.A
			if !useAlpha {
				v = uint8((2126*int(c.R) + 7152*int(c.G) + 722*int(c.B) + 5000) / 10000)
			}
			out.Pix[(y-b.Min.Y)*out.Stride+(x-b.Min.X)] = v
		}
	}
	return out
}

// StoreMask is POST /api/projects/{pid}/masks?name=… with a PNG body.
func (m *Manager) StoreMask(pid, session, name string, r io.Reader) (*MaskStored, error) {
	return m.storeBuiltin(pid, session, name, r, false)
}

// StoreOverlay is POST /api/projects/{pid}/overlays?name=… with a PNG body: a
// built-in frame (polaroid, docs/masks.md), stored as an RGBA PNG under
// assets/overlays/<name> with the same naming, reuse and never-overwrite rules
// as masks.
func (m *Manager) StoreOverlay(pid, session, name string, r io.Reader) (*MaskStored, error) {
	return m.storeBuiltin(pid, session, name, r, true)
}

// storeBuiltin stores a built-in mask (grey) or frame overlay (RGBA).
func (m *Manager) storeBuiltin(pid, session, name string, r io.Reader, overlay bool) (*MaskStored, error) {
	b, err := m.book(pid)
	if err != nil {
		return nil, err
	}
	w, h, ok := maskSize(name)
	if !ok {
		if overlay {
			return nil, errf(http.StatusBadRequest, "bad_request", "%q is not a built-in frame name (pliego-<frame>-<W>x<H>.png, %d to %d px)", name, MinMaskSide, MaxMaskSide)
		}
		return nil, errf(http.StatusBadRequest, "bad_request", "%q is not a built-in mask name (pliego-<shape>-<W>x<H>.png, %d to %d px)", name, MinMaskSide, MaxMaskSide)
	}
	sub := "assets/masks"
	if overlay {
		sub = "assets/overlays"
	}
	tooBig := func() error {
		if overlay {
			return errf(http.StatusRequestEntityTooLarge, "too_large", "the frame is larger than %s", sizeText(MaxMaskUpload)).with("limit", MaxMaskUpload)
		}
		return errf(http.StatusRequestEntityTooLarge, "too_large", "the mask is larger than %s", sizeText(MaxMaskUpload)).with("limit", MaxMaskUpload)
	}
	b.mu.Lock()
	err = m.locks.check(b, session)
	b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	rel := sub + "/" + name
	data, err := io.ReadAll(io.LimitReader(r, MaxMaskUpload+1))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return nil, tooBig()
		}
		return nil, errf(http.StatusBadRequest, "bad_request", "the upload was interrupted: %v", err)
	}
	if len(data) > MaxMaskUpload {
		return nil, tooBig()
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		if overlay {
			return nil, errf(http.StatusUnprocessableEntity, "damaged", "the frame is not a PNG image")
		}
		return nil, errf(http.StatusUnprocessableEntity, "damaged", "the mask is not a PNG image")
	}
	if cfg.Width != w || cfg.Height != h {
		if overlay {
			return nil, errf(http.StatusUnprocessableEntity, "damaged", "the frame is %d x %d px but its name says %d x %d", cfg.Width, cfg.Height, w, h)
		}
		return nil, errf(http.StatusUnprocessableEntity, "damaged", "the mask is %d x %d px but its name says %d x %d", cfg.Width, cfg.Height, w, h)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		if overlay {
			return nil, errf(http.StatusUnprocessableEntity, "damaged", "the frame could not be read: %v", err)
		}
		return nil, errf(http.StatusUnprocessableEntity, "damaged", "the mask could not be read: %v", err)
	}
	// Re-encode from the decoded pixels: only a plain grey (mask) or RGBA (frame) image is ever written.
	var clean image.Image = greyMask(img)
	if overlay {
		nr := image.NewNRGBA(image.Rect(0, 0, cfg.Width, cfg.Height))
		draw.Draw(nr, nr.Rect, img, img.Bounds().Min, draw.Src)
		clean = nr
	}
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&buf, clean); err != nil {
		return nil, errf(http.StatusInternalServerError, "io", "cannot encode the image: %v", err)
	}
	dir, err := safeDir(b.dir, sub)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := m.locks.check(b, session); err != nil {
		return nil, err
	}
	dst := filepath.Join(dir, name)
	if st, err := os.Lstat(dst); err == nil {
		if !st.Mode().IsRegular() {
			return nil, errf(http.StatusConflict, "conflict", "%s exists and is not a file", rel)
		}
		return &MaskStored{Path: rel, Created: false}, nil
	}
	f, err := os.CreateTemp(dir, ".upload-*.tmp")
	if err != nil {
		return nil, errf(http.StatusInternalServerError, "io", "cannot create a temporary file: %v", err)
	}
	tmp := f.Name()
	_, werr := f.Write(buf.Bytes())
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = yamlio.Rename(tmp, dst)
	}
	if werr != nil {
		os.Remove(tmp)
		return nil, errf(http.StatusInternalServerError, "io", "could not write %s: %v", rel, werr)
	}
	return &MaskStored{Path: rel, Created: true}, nil
}
