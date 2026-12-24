package export

import (
	"math"
	"strings"

	"pliego/internal/model"
	"pliego/internal/yamlio"
)

// Box is [x, y, w, h] in mm.
type Box = [4]float64

// BBox is [x0, y0, x1, y1] in mm.
type BBox = [4]float64

// mapping is the result of mapping a source area onto a target canvas (§5.2).
type mapping struct {
	Mode           string // identity | scale | adapt | fill | fit
	K              float64
	V              Box
	GL, GR, GT, GB float64
	Grow           bool
}

// mapArea maps the source area a onto a wt × ht mm canvas with a mapping mode.
func mapArea(a Box, wt, ht float64, mode string) mapping {
	kx, ky := wt/a[2], ht/a[3]
	m := mapping{Mode: mode}
	switch mode {
	case "fill":
		m.K = math.Max(kx, ky)
	default:
		m.K = math.Min(kx, ky)
	}
	if mode == "auto" {
		m.Mode = "adapt"
		if math.Abs((wt/ht)/(a[2]/a[3])-1) <= 0.002 {
			m.Mode = "scale"
		}
	}
	m.Grow = m.Mode == "adapt"
	vw, vh := wt/m.K, ht/m.K
	m.V = Box{a[0] - (vw-a[2])/2, a[1] - (vh-a[3])/2, vw, vh}
	m.GL = (vw - a[2]) / 2
	m.GR = m.GL
	m.GT = (vh - a[3]) / 2
	m.GB = m.GT
	return m
}

// identityMapping is k = 1, V = A (book-size presets).
func identityMapping(a Box) mapping { return mapping{Mode: "identity", K: 1, V: a} }

// rotBBox is the axis-aligned bounding box of a w × h box centred on
// (cx, cy) and rotated by deg degrees.
func rotBBox(cx, cy, w, h, deg float64) BBox {
	t := deg * math.Pi / 180
	c, s := math.Abs(math.Cos(t)), math.Abs(math.Sin(t))
	hw := (w*c + h*s) / 2
	hh := (w*s + h*c) / 2
	return BBox{cx - hw, cy - hh, cx + hw, cy + hh}
}

// geom is the placement of an element in spread (or virtual) coordinates.
type geom struct {
	X, Y, W, H, Rot float64
}

func (g geom) bbox() BBox {
	return rotBBox(g.X+g.W/2, g.Y+g.H/2, g.W, g.H, g.Rot)
}

// contentBBox is the rotated bbox of the box minus padding [t, r, b, l].
func (g geom) contentBBox(pad [4]float64) BBox {
	cw := math.Max(0, g.W-pad[1]-pad[3])
	ch := math.Max(0, g.H-pad[0]-pad[2])
	// offset of the content centre from the box centre, in local coordinates
	ox, oy := (pad[3]-pad[1])/2, (pad[0]-pad[2])/2
	t := g.Rot * math.Pi / 180
	c, s := math.Cos(t), math.Sin(t)
	cx := g.X + g.W/2 + ox*c - oy*s
	cy := g.Y + g.H/2 + ox*s + oy*c
	return rotBBox(cx, cy, cw, ch, g.Rot)
}

func numOf(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint64:
		return float64(n), true
	}
	return 0, false
}

// elemGeom returns an element's absolute placement (x + _origin).
func elemGeom(el *model.Element) geom {
	if el.Raw != nil {
		g := geom{}
		g.X, _ = rawNum(el.Raw, "x")
		g.Y, _ = rawNum(el.Raw, "y")
		g.W, _ = rawNum(el.Raw, "w")
		g.H, _ = rawNum(el.Raw, "h")
		g.Rot, _ = rawNum(el.Raw, "rotation")
		g.X += el.Origin[0]
		g.Y += el.Origin[1]
		return g
	}
	return geom{el.X + el.Origin[0], el.Y + el.Origin[1], el.W, el.H, el.Rotation}
}

func rawNum(m *yamlio.OMap, k string) (float64, bool) {
	v, ok := m.Get(k)
	if !ok {
		return 0, false
	}
	return numOf(v)
}

// bakedFile returns the baked raster path and its bbox (relative to _origin)
// when the element is drawn from it (format §6.4).
func bakedFile(el *model.Element) (string, Box, bool) {
	if el.Raw != nil {
		v, ok := el.Raw.Get("baked")
		if !ok {
			return "", Box{}, false
		}
		m, ok := v.(*yamlio.OMap)
		if !ok {
			return "", Box{}, false
		}
		fv, _ := m.Get("file")
		f, _ := fv.(string)
		if f == "" {
			return "", Box{}, false
		}
		var bb Box
		if lv, ok := m.Get("bbox"); ok {
			if l, ok := lv.([]any); ok && len(l) == 4 {
				for i := range bb {
					bb[i], _ = numOf(l[i])
				}
			}
		}
		return f, bb, true
	}
	if el.Render == "baked" && el.Baked != nil && el.Baked.File != "" {
		return el.Baked.File, el.Baked.BBox, true
	}
	return "", Box{}, false
}

// isRightAngle reports whether a rotation is a multiple of 90° (±0.01°) and
// whether it is an odd multiple.
func isRightAngle(deg float64) (ok, odd bool) {
	q := math.Round(deg / 90)
	if math.Abs(deg-q*90) > 0.01 {
		return false, false
	}
	return true, int(math.Abs(q))%2 == 1
}

// growable reports whether an element may grow to new canvas edges (§5.2 rule 1, 2).
func growable(el *model.Element) bool {
	if el.Hidden || el.Raw != nil {
		return false
	}
	if _, _, baked := bakedFile(el); baked {
		return false
	}
	switch {
	case el.Type == "photo":
	case el.Type == "shape" && el.Shape == "rect":
	case el.Type == "image" && el.Fit == "fill":
	default:
		return false
	}
	ok, _ := isRightAngle(el.Rotation)
	return ok
}

// sides of a box.
const (
	sideLeft = iota
	sideTop
	sideRight
	sideBottom
)

// touches returns which outer trim edges [left, top, right, bottom] a source
// bbox reaches within tol (or beyond); trim is [0, 0, tw, th].
func touches(b BBox, tw, th, tol float64) [4]bool {
	return [4]bool{b[0] <= tol, b[1] <= tol, b[2] >= tw-tol, b[3] >= th-tol}
}

// growBBox moves the touching edges of a virtual bbox to the canvas edges of
// v (gaps g [left, top, right, bottom]; only sides allowed and with g > 0.01).
func growBBox(b BBox, touch, allowed [4]bool, g [4]float64, v Box) (BBox, bool) {
	out, grown := b, false
	if touch[sideLeft] && allowed[sideLeft] && g[sideLeft] > 0.01 {
		out[0] = math.Min(b[0]-g[sideLeft], v[0])
		grown = true
	}
	if touch[sideTop] && allowed[sideTop] && g[sideTop] > 0.01 {
		out[1] = math.Min(b[1]-g[sideTop], v[1])
		grown = true
	}
	if touch[sideRight] && allowed[sideRight] && g[sideRight] > 0.01 {
		out[2] = math.Max(b[2]+g[sideRight], v[0]+v[2])
		grown = true
	}
	if touch[sideBottom] && allowed[sideBottom] && g[sideBottom] > 0.01 {
		out[3] = math.Max(b[3]+g[sideBottom], v[1]+v[3])
		grown = true
	}
	return out, grown
}

// boxFromBBox rebuilds x, y, w, h from a grown bbox (rotation a multiple of 90°).
func boxFromBBox(b BBox, rot float64) (x, y, w, h float64) {
	_, odd := isRightAngle(rot)
	cx, cy := (b[0]+b[2])/2, (b[1]+b[3])/2
	w, h = b[2]-b[0], b[3]-b[1]
	if odd {
		w, h = h, w
	}
	return cx - w/2, cy - h/2, w, h
}

// placed returns a copy of el moved to absolute virtual coordinates: x, y,
// w, h replaced, _origin = [0, 0], baked.bbox made absolute and shifted by
// (dx, dy) from its source position. Every other key is unchanged.
func placed(el *model.Element, x, y, w, h, dx, dy float64) *model.Element {
	c := *el
	if el.Raw != nil {
		raw := yamlio.NewOMap()
		for _, k := range el.Raw.Keys() {
			v, _ := el.Raw.Get(k)
			raw.Set(k, v)
		}
		raw.Set("x", r6(x))
		raw.Set("y", r6(y))
		if bv, ok := el.Raw.Get("baked"); ok {
			if bm, ok := bv.(*yamlio.OMap); ok {
				nb := yamlio.NewOMap()
				for _, k := range bm.Keys() {
					v, _ := bm.Get(k)
					nb.Set(k, v)
				}
				if lv, ok := bm.Get("bbox"); ok {
					if l, ok := lv.([]any); ok && len(l) == 4 {
						bx, _ := numOf(l[0])
						by, _ := numOf(l[1])
						nb.Set("bbox", []any{r6(bx + el.Origin[0] + dx), r6(by + el.Origin[1] + dy), l[2], l[3]})
					}
				}
				raw.Set("baked", nb)
			}
		}
		c.Raw = raw
		c.Origin = [2]float64{0, 0}
		return &c
	}
	c.X, c.Y, c.W, c.H = r6(x), r6(y), r6(w), r6(h)
	if el.Baked != nil {
		b := *el.Baked
		b.BBox = Box{r6(b.BBox[0] + el.Origin[0] + dx), r6(b.BBox[1] + el.Origin[1] + dy), b.BBox[2], b.BBox[3]}
		c.Baked = &b
	}
	c.Origin = [2]float64{0, 0}
	return &c
}

// plainText returns the text of a text element (paragraphs joined by spaces).
func plainText(el *model.Element) string {
	var parts []string
	for _, p := range el.Text {
		var sb strings.Builder
		for _, r := range p.Runs {
			sb.WriteString(r.Text)
		}
		if s := strings.TrimSpace(strings.ReplaceAll(sb.String(), "\n", " ")); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " ")
}

func overlap1(a0, a1, b0, b1 float64) float64 {
	return math.Min(a1, b1) - math.Max(a0, b0)
}
