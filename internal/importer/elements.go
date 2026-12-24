package importer

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"

	"pliego/internal/model"
	"pliego/internal/pha"
)

// planElements decides, for every element of every spread, what it becomes:
// imported (live, baked or placeholder) or dropped (with a reason).
func (im *imp) planElements() {
	for _, p := range im.spreads {
		for _, el := range p.sp.Elements {
			id := fmt.Sprintf("e%d", el.ID)
			if el.Layer == nil {
				im.dropped = append(im.dropped, ReportDropped{Pha: el.ID, Spread: p.id,
					Reason: rtext("the element is listed by the spread but missing from the file")})
				continue
			}
			l := el.Layer
			cls := el.Class.String()
			switch {
			case el.IsProviderArtefact():
				what := rtext("print-shop item (belongs to the print shop, not to the book)")
				switch {
				case el.Class == pha.ClassBarCodeBox:
					what = rtext("FotoPrix envelope barcode (belongs to the print shop, not to the book)")
				case l.Name == pha.NameLogo:
					what = rtext("FotoPrix logo (belongs to the print shop, not to the book)")
				case l.Name == pha.NameProductMask:
					what = rtext("product outline mask (belongs to the print shop, not to the book)")
				}
				im.dropped = append(im.dropped, ReportDropped{Pha: el.ID, Class: cls, Name: l.Name, Spread: p.id,
					Reason: what})
				continue
			case l.Name == pha.NameBack && skipElement(el):
				reason := rtext("empty spine-text placeholder (no text was typed)")
				if el.Text != nil && strings.TrimSpace(el.Text.PlainText) != "" {
					reason = rtext("FotoLibro's sample spine text “%s”, never replaced (it would print on the spine)", promptText(el))
				}
				im.dropped = append(im.dropped, ReportDropped{Pha: el.ID, Class: cls, Name: l.Name, Spread: p.id, Reason: reason})
				continue
			case isTemplatePrompt(el):
				im.dropped = append(im.dropped, ReportDropped{Pha: el.ID, Class: cls, Name: l.Name, Spread: p.id,
					Reason: rtext("FotoLibro's sample text “%s”, never replaced (it would print)", promptText(el))})
				continue
			case skipElement(el):
				im.dropped = append(im.dropped, ReportDropped{Pha: el.ID, Class: cls, Name: l.Name, Spread: p.id,
					Reason: rtext("deleted slot without content")})
				continue
			}
			ep := &elemPlan{el: el, sp: p, id: id, result: "live"}
			switch el.Class {
			case pha.ClassFrameBox:
				ep.typ = "photo"
				if l.FrameBox == nil || (l.FrameBox.FrameRef == 0 && el.IsEmpty()) {
					ep.result = "placeholder"
				}
			case pha.ClassRTFBox:
				ep.typ = "text"
				if l.RTFBox != nil {
					var markup string
					if l.RTFBox.Markup != nil {
						markup = pha.DecodeCP1252(l.RTFBox.Markup)
					}
					t := el.Text
					if t == nil {
						t = &pha.Text{}
					}
					ep.text = planText(t, markup)
					ep.fonts = ep.text.fonts()
				}
			case pha.ClassImageBox:
				ep.typ = "image"
				if el.Image == nil || el.Image.Data.Length == 0 {
					ep.typ = "x-pha-imagebox" // no picture to point src at
				}
			case pha.ClassGradientBox, pha.ClassBrushBox:
				ep.typ = "shape"
			default:
				ep.typ = "x-pha-" + strings.ToLower(nonEmpty(cls, fmt.Sprintf("class%d", el.Class)))
			}
			p.els = append(p.els, ep)
			im.objElement[el.ID] = id
			im.objSpread[el.ID] = p.id
		}
	}
}

func nonEmpty(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// rtext formats a report text: the English format en needs a Catalan catalog
// entry, so the API can show the report in Catalan (localize.go).
func rtext(en string, args ...any) string {
	if len(args) == 0 {
		return en
	}
	return fmt.Sprintf(en, args...)
}

// bake marks an element as drawn from FotoLibro's cached render (en: the
// reason, see rtext).
func (ep *elemPlan) bake(en string, args ...any) {
	reason := rtext(en, args...)
	if ep.result == "baked" {
		ep.reason += "; " + reason
		return
	}
	ep.result, ep.reason = "baked", reason
}

// buildElement builds the element node (stage "writing"; fonts are known).
func (im *imp) buildElement(ep *elemPlan) *yaml.Node {
	el, l, p := ep.el, ep.el.Layer, ep.sp
	box := LayerBox(l, im.u)
	bb := BBox(l, im.u)
	offX := im.u.mm(float64(p.offX))
	box.X -= offX
	bb[0] -= offX
	var on string
	var origin float64
	if p.typ == model.TypeCover && im.coverLayout == "wrap" {
		cw, sw := im.u.mm(float64(im.coverW)), im.u.mm(float64(im.spinePx))
		on, origin = Panel(box.X+box.W/2, cw, sw)
		// Spine titles: a quarter-turned element that crosses the spine (or
		// the reserved %BACK%) belongs to the spine even when its box centre
		// overhangs a panel (bookA 425, file-format.md §7.1).
		quarter := box.Rotation == 90 || box.Rotation == -90
		if sw > 0 && (l.Name == pha.NameBack || quarter && bb[0] < cw+sw && bb[0]+bb[2] > cw) {
			on, origin = "spine", cw
		}
		box.X -= origin
		bb[0] -= origin
	}
	if p.typ == model.TypeEndpaperFront || p.typ == model.TypeEndpaperBack {
		pw := im.u.mm(float64(im.pageW))
		if bb[0]+bb[2] <= 0 || bb[0] >= pw {
			ep.notes = append(ep.notes, rtext("lies outside the printed page of the endpaper"))
		}
	}

	// Decisions common to every layer.
	if l.Shadow != 0 {
		ep.bake("FotoLibro shadow settings are not understood yet (no sample)")
	}
	if l.RenderOperation != 0 {
		ep.bake("blend mode %d is not understood yet", l.RenderOperation)
	}

	m := ymap()
	yset(m, "type", ystr(ep.typ))
	yset(m, "id", ystr(ep.id))
	if l.Name == pha.NameBack {
		yset(m, "name", ystr("Spine text"))
	}
	if on != "" {
		yset(m, "on", ystr(on))
	}
	yset(m, "x", ymm(box.X))
	yset(m, "y", ymm(box.Y))
	yset(m, "w", ymm(box.W))
	yset(m, "h", ymm(box.H))
	if box.Rotation != 0 {
		yset(m, "rotation", ynum(box.Rotation, 3))
	}
	if op := Opacity(l.Transparency); op != 1 {
		yset(m, "opacity", ynum(op, 4))
	}

	switch ep.typ {
	case "photo":
		im.photoKeys(ep, m, box)
	case "text":
		im.textKeys(ep, m)
	case "image":
		im.imageKeys(ep, m)
	case "shape":
		im.shapeKeys(ep, m)
	default:
		ep.bake("this kind of FotoLibro element (%s) has no Pliego equivalent yet", el.Class.String())
	}

	if l.Flags&pha.FlagLocked != 0 || l.Flags&pha.FlagMovable == 0 {
		yset(m, "locked", ybool(true))
	}
	if l.Flags&pha.FlagVisible == 0 {
		yset(m, "hidden", ybool(true))
	}
	bakedFile := im.baked[el.ID]
	if ep.result == "baked" && bakedFile == "" {
		ep.result = "live"
		ep.notes = append(ep.notes, rtext("should be shown with FotoLibro's picture (%s), but the file has none; drawn live", ep.reason))
		ep.reason = ""
	}
	if ep.result == "baked" {
		yset(m, "render", ystr("baked"))
	}
	if bakedFile != "" {
		bk := yflowMap()
		yset(bk, "file", ystr(bakedFile))
		yset(bk, "bbox", yflowSeq(ymm(bb[0]), ymm(bb[1]), ymm(bb[2]), ymm(bb[3])))
		yset(m, "baked", bk)
	}
	link := yflowMap()
	yset(link, "id", yint(int64(el.ID)))
	yset(link, "class", ystr(el.Class.String()))
	yset(link, "v", yint(int64(el.Object.Version())))
	yset(m, "x-pha", link)
	return m
}

func (im *imp) photoKeys(ep *elemPlan, m *yaml.Node, box Box) {
	el, l := ep.el, ep.el.Layer
	fb := l.FrameBox
	if ep.result == "placeholder" || fb == nil {
		return
	}
	fo := im.images[fb.FrameRef]
	if el.Image == nil || fo == nil {
		ep.bake("the original photo is not stored in the file")
		return
	}
	yset(m, "src", ystr(fo.Rel))
	info := el.Image.Info
	// The orientation Pliego displays the file with (media.Probe: JPEG EXIF,
	// TIFF tag 274, PNG eXIf); the .PhA header probe only sees JPEG EXIF.
	ori := 1
	if fo.ExifOrient > 0 {
		ori = fo.ExifOrient
	} else if info.HasExifOrientation() && info.ExifOrientation > 0 {
		ori = info.ExifOrientation
	}
	iw, ih := OrientedSize(info.Width, info.Height, ori)
	crop, ok := TrimToCrop(fb.Trim, iw, ih, box.W, box.H)
	if !ok {
		ep.bake("the photo's crop could not be computed")
	} else {
		z := roundTo(crop.Zoom, 4)
		if z < 0.05 {
			z = 0.05
			ep.bake("the photo is zoomed out further than Pliego allows")
		}
		if z != 1 {
			yset(m, "zoom", ynum(z, 4))
		}
		fx, fy := roundTo(crop.Focus[0], 4), roundTo(crop.Focus[1], 4)
		if fx != 0.5 || fy != 0.5 {
			yset(m, "focus", yflowSeq(ynum(fx, 4), ynum(fy, 4)))
		}
	}
	if ori != 1 {
		ep.bake("the photo is stored rotated (EXIF orientation %d) and FotoLibro's crop of such photos is not verified yet", ori)
	}
	if fb.ImageFillFlag != 1 {
		ep.bake("photo fit mode %d is not understood yet", fb.ImageFillFlag)
	}
	if fb.FrameRotation != 0 || fb.FrameAutoRotate {
		ep.bake("the photo is turned inside its frame, which is not understood yet")
	}
	if fb.Border != 0 {
		ep.bake("FotoLibro frame borders are not understood yet")
	}
	if fb.Contrast != 0 || fb.Saturation != 0 || fb.Monocrome || fb.Negative {
		var what []string
		if fb.Contrast != 0 {
			what = append(what, "contrast")
		}
		if fb.Saturation != 0 {
			what = append(what, "saturation")
		}
		if fb.Monocrome {
			what = append(what, "black and white")
		}
		if fb.Negative {
			what = append(what, "negative")
		}
		ep.bake("the photo uses FotoLibro's %s setting, whose exact effect is not measured yet", strings.Join(what, ", "))
	}
	if r, g, b := Offsets(fb); r != 0 || g != 0 || b != 0 {
		a := yflowMap()
		yset(a, "red", ynum(r, 0))
		yset(a, "green", ynum(g, 0))
		yset(a, "blue", ynum(b, 0))
		yset(m, "adjust", a)
	}
	if fb.Mask != 0 {
		if mo := im.masks[fb.Mask]; mo != nil && el.Mask != nil {
			yset(m, "mask", ystr(mo.Rel))
			switch el.Mask.StreamInfo.Magic {
			case "TIFF", "PNG", "JPEG":
			default:
				ep.bake("the mask is in a format Pliego cannot draw yet (%s)", el.Mask.StreamInfo.Magic)
			}
		} else {
			ep.bake("the photo's mask is not stored in the file")
		}
	}
	if ok && crop.Outside {
		// The window reaches past the photo: FotoLibro paints the frame colour there.
		yset(m, "fill", yquoted(ColorRGB(l.AlphaColor)))
		ep.notes = append(ep.notes, rtext("zoomed out or moved past the photo's edge; the frame colour fills the gap"))
	}
	if lr := fb.LowResInfo; lr > 0 && lr < 3 {
		ep.notes = append(ep.notes, rtext("FotoLibro marked this photo as low resolution"))
	}
}

func (im *imp) textKeys(ep *elemPlan, m *yaml.Node) {
	l := ep.el.Layer
	rb := l.RTFBox
	if rb == nil || ep.text == nil {
		ep.bake("the text box could not be read")
		return
	}
	tp := ep.text
	tp.writeText(m)
	pad := [4]float64{im.u.mm(float64(rb.MarginTop)), im.u.mm(float64(rb.MarginRight)),
		im.u.mm(float64(rb.MarginBottom)), im.u.mm(float64(rb.MarginLeft))}
	if pad[0] == pad[1] && pad[1] == pad[2] && pad[2] == pad[3] {
		if pad[0] != 0 {
			yset(m, "padding", ymm(pad[0]))
		}
	} else {
		yset(m, "padding", yflowSeq(ymm(pad[0]), ymm(pad[1]), ymm(pad[2]), ymm(pad[3])))
	}
	if !rb.Transparent {
		yset(m, "fill", yquoted(ColorRGB(l.AlphaColor)))
	}
	for _, code := range tp.badAlign {
		ep.bake("paragraph alignment code %d is not understood yet", code)
		break
	}
	if len(tp.badColors) > 0 {
		ep.bake("the text colour “%s” is not understood yet", tp.badColors[0])
	}
	if len(tp.badPara) > 0 {
		ep.bake("the paragraph setting “%s” is not understood yet", tp.badPara[0])
	}
	if rb.Alignment != 0 {
		ep.bake("text box alignment %d is not understood yet", rb.Alignment)
	}
	if rb.UnkRotation != 0 {
		ep.bake("the text is rotated inside its box, which is not understood yet")
	}
	var missing []string
	for _, fk := range ep.fonts {
		if fk.MetricsOnly {
			continue
		}
		if st := im.fontStatus[fk.Family]; st != nil && st.Status == "missing" {
			missing = appendUnique(missing, fk.Family)
		}
	}
	if len(missing) > 0 {
		ep.bake("the font %s is not installed on this computer", quoteList(missing))
	}
}

func (im *imp) imageKeys(ep *elemPlan, m *yaml.Node) {
	el := ep.el
	if el.Image == nil || el.ImageObject == nil || im.clips[el.ImageObject.ID()] == nil {
		ep.bake("the picture is not stored in the file")
		return
	}
	yset(m, "src", ystr(im.clips[el.ImageObject.ID()].Rel))
	yset(m, "fit", ystr("stretch"))
	ep.bake("clipart placement is not verified yet (no FotoLibro sample uses cliparts)")
}

func (im *imp) shapeKeys(ep *elemPlan, m *yaml.Node) {
	l := ep.el.Layer
	if g := l.Gradient; g != nil && len(g.Stops) > 0 {
		stops := yflowSeq()
		for _, s := range g.Stops {
			yappend(stops, yflowSeq(ynum(float64(s.Position)/100, 4), yquoted(ColorRGB(s.AlphaColor))))
		}
		f := yflowMap()
		yset(f, "gradient", stops)
		yset(m, "fill", f)
	} else {
		yset(m, "fill", yquoted(ColorRGB(l.AlphaColor)))
	}
	ep.bake("gradients and brushes are not verified yet (no FotoLibro sample uses them)")
}

func appendUnique(s []string, v string) []string {
	for _, x := range s {
		if x == v {
			return s
		}
	}
	return append(s, v)
}

func quoteList(s []string) string {
	q := make([]string, len(s))
	for i, v := range s {
		q[i] = "“" + v + "”"
	}
	return strings.Join(q, ", ")
}

// promptText is a template prompt's text on one line, shortened for the report.
func promptText(el *pha.Element) string {
	if el.Text == nil {
		return ""
	}
	s := strings.Join(strings.Fields(el.Text.PlainText), " ")
	if r := []rune(s); len(r) > 60 {
		s = string(r[:57]) + "…"
	}
	return s
}
