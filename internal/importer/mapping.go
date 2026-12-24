package importer

import (
	"fmt"
	"math"

	"pliego/internal/model"
	"pliego/internal/pha"
)

// Pure .PhA → Pliego conversions (project-format.md §3, §5.2, §8.1;
// file-format.md §16-17). Everything here is unit-tested in mapping_test.go.

// units converts sheet pixels to millimetres at the album's pixels per inch.
// At 254 ppi one pixel is exactly 0.1 mm.
type units struct{ ppi int }

func (u units) mm(px float64) float64 {
	if u.ppi == 254 {
		return px / 10 // exact in decimal
	}
	return px * 25.4 / float64(u.ppi)
}

// Box is an element's Pliego geometry in spread mm: the unrotated box
// (x, y = top-left, w, h) and the clockwise rotation about its centre.
type Box struct {
	X, Y, W, H, Rotation float64
}

// LayerBox converts a layer's axis-aligned bbox + unrotated Width/Height +
// counter-clockwise Rotation to Pliego's unrotated box and clockwise rotation
// (format §3): centre = bbox centre, w,h = Width,Height, rotation = −Rotation.
// FotoLibro's "30° clockwise" is stored as 330 and becomes rotation 30.
func LayerBox(l *pha.Layer, u units) Box {
	cx, cy := l.Center()
	pw, ph := l.Size()
	w, h := u.mm(float64(pw)), u.mm(float64(ph))
	return Box{
		X: u.mm(cx) - w/2, Y: u.mm(cy) - h/2, W: w, H: h,
		Rotation: RotationFromPhA(l.Rotation),
	}
}

// RotationFromPhA maps .PhA degrees (counter-clockwise on screen) to Pliego
// degrees (clockwise), normalised to (−180, 180].
func RotationFromPhA(r int32) float64 {
	return model.NormalizeRotation(-float64(r))
}

// RotationToPhA is the inverse of RotationFromPhA, in [0, 360).
func RotationToPhA(rot float64) int32 {
	r := math.Mod(-rot, 360)
	if r < 0 {
		r += 360
	}
	return int32(math.Round(r)) % 360
}

// BBox returns the layer's axis-aligned bbox in mm as [x, y, w, h].
func BBox(l *pha.Layer, u units) [4]float64 {
	return [4]float64{u.mm(float64(l.Left)), u.mm(float64(l.Top)),
		u.mm(float64(l.Right - l.Left)), u.mm(float64(l.Bottom - l.Top))}
}

// Opacity converts Transparency (0..255, 255 = opaque) to 0..1 with 4
// decimals; round(opacity·255) gives the byte back.
func Opacity(t int32) float64 {
	if t < 0 {
		t = 0
	}
	if t > 255 {
		t = 255
	}
	return roundTo(float64(t)/255, 4)
}

// Crop is a Pliego photo crop (format §5.2, fit: fill).
type Crop struct {
	Zoom  float64
	Focus [2]float64
	// Outside reports a visible window that reaches past the picture's
	// edges (a FotoLibro zoom-out / pan beyond the photo).
	Outside bool
}

// TrimToCrop converts a FrameBox Trim to zoom + focus, losslessly. FotoLibro
// shows the centred cover-fit of the frame aspect (frameW/frameH) inside the
// Trim window (R/B inclusive; all zero = the whole picture), which is
// pha.VisibleWindow. Pliego shows the window (bw/zoom × bh/zoom) centred on
// (fx·IW, fy·IH), where bw×bh is the largest window of the frame aspect
// centred in the picture. iw, ih are the picture's displayed size.
func TrimToCrop(trim pha.Rect, iw, ih int, frameW, frameH float64) (Crop, bool) {
	if iw <= 0 || ih <= 0 || frameW <= 0 || frameH <= 0 {
		return Crop{Zoom: 1, Focus: [2]float64{0.5, 0.5}}, false
	}
	// VisibleWindow wants integer frame sizes only for the aspect ratio; scale
	// to keep 0.001 mm precision.
	fw, fh := int(math.Round(frameW*1000)), int(math.Round(frameH*1000))
	x0, y0, x1, y1, ok := pha.VisibleWindow(trim, iw, ih, fw, fh)
	if !ok {
		return Crop{Zoom: 1, Focus: [2]float64{0.5, 0.5}}, false
	}
	a := float64(fw) / float64(fh)
	bw := float64(iw)
	if float64(iw)/float64(ih) > a {
		bw = float64(ih) * a
	}
	c := Crop{
		Zoom:  bw / (x1 - x0),
		Focus: [2]float64{(x0 + x1) / 2 / float64(iw), (y0 + y1) / 2 / float64(ih)},
	}
	const eps = 0.5
	c.Outside = x0 < -eps || y0 < -eps || x1 > float64(iw)+eps || y1 > float64(ih)+eps
	return c, true
}

// CropWindow is Pliego's visible window in picture px for a fill crop
// (format §5.2): the inverse check of TrimToCrop.
func CropWindow(iw, ih int, frameW, frameH, zoom float64, focus [2]float64) (x0, y0, x1, y1 float64) {
	a := frameW / frameH
	var bw, bh float64
	if float64(iw)/float64(ih) > a {
		bw, bh = float64(ih)*a, float64(ih)
	} else {
		bw, bh = float64(iw), float64(iw)/a
	}
	vw, vh := bw/zoom, bh/zoom
	cx, cy := focus[0]*float64(iw), focus[1]*float64(ih)
	return cx - vw/2, cy - vh/2, cx + vw/2, cy + vh/2
}

// OrientedSize returns the displayed size of a picture after its EXIF
// orientation (5..8 swap width and height).
func OrientedSize(w, h, orientation int) (int, int) {
	if orientation >= 5 && orientation <= 8 {
		return h, w
	}
	return w, h
}

// HexRGB formats 0xRRGGBB as "#rrggbb".
func HexRGB(rgb uint32) string {
	return fmt.Sprintf("#%06x", rgb&0xFFFFFF)
}

// ColorRGB returns the RGB part of a .PhA AlphaColor (0xAARRGGBB) as
// "#rrggbb". The alpha byte is not used: FotoLibro shows 0x00FFFFFF and
// 0xFFFFFFFF sheets alike as white, and rewrites 0x00 to 0xFF when it
// upgrades a record (test-plan.md §8 round 3), so it carries no opacity.
func ColorRGB(c pha.Color) string {
	return HexRGB(uint32(c) & 0xFFFFFF)
}

// Offsets maps FrameBox Red/Green/Blue (additive per-channel offsets in 8-bit
// levels, out = clamp(in + v, 0, 255), confirmed by T11a) to adjust.red/
// green/blue, which have exactly that meaning (format §9.5 step 0).
func Offsets(fb *pha.FrameBoxPart) (r, g, b float64) {
	clamp := func(v int32) float64 { return math.Max(-255, math.Min(255, float64(v))) }
	return clamp(fb.Red), clamp(fb.Green), clamp(fb.Blue)
}

// TextStyle is a resolved Pliego character style.
type TextStyle struct {
	Font                            string
	Size                            float64 // pt; 0 = not given
	Color                           string  // "#rrggbb"
	Bold, Italic, Underline, Strike bool
}

// StyleFromRun converts a WPTools effective run style: CharFont, CharFontSize
// (1/100 pt), CharStyleON & CharStyleMask (Delphi TFontStyles: 1 bold,
// 2 italic, 4 underline, 8 strikeout) and CharColor (Delphi colour names or
// numbers). ok is false when the colour could not be resolved (black is used).
func StyleFromRun(e pha.RunStyle) (TextStyle, bool) {
	s := TextStyle{Font: e.Font, Bold: e.Bold, Italic: e.Italic, Underline: e.Underline, Strike: e.Strikeout}
	if e.HasSize {
		s.Size = roundTo(e.SizePt, 2)
	}
	rgb, ok := e.RGB()
	s.Color = HexRGB(rgb)
	return s, ok
}

// Align maps a WPTools paragraph Alignment code (0/absent left, 1 centre,
// 2 right). ok is false for other codes (justify is not calibrated).
func Align(code int) (string, bool) {
	switch code {
	case 0:
		return "left", true
	case 1:
		return "center", true
	case 2:
		return "right", true
	}
	return "left", false
}

// Panel picks the wrap-cover panel that contains x (spread mm): back, spine
// or front (format §3, ADR-006), and returns its origin x.
func Panel(x, coverW, spine float64) (string, float64) {
	switch {
	case x < coverW:
		return "back", 0
	case x < coverW+spine:
		return "spine", coverW
	}
	return "front", coverW + spine
}
