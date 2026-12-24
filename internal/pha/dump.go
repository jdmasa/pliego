package pha

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
)

// OMap is an insertion-ordered JSON object (used to mirror pha_dump's output).
type OMap struct {
	keys []string
	vals map[string]any
}

// NewOMap returns an empty ordered map.
func NewOMap() *OMap { return &OMap{vals: map[string]any{}} }

// Set sets k (keeping its position when it already exists, like a Python dict).
func (m *OMap) Set(k string, v any) *OMap {
	if _, ok := m.vals[k]; !ok {
		m.keys = append(m.keys, k)
	}
	m.vals[k] = v
	return m
}

// Get returns the value of k.
func (m *OMap) Get(k string) (any, bool) { v, ok := m.vals[k]; return v, ok }

// MarshalJSON implements json.Marshaler.
func (m *OMap) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range m.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		b.Write(kb)
		b.WriteByte(':')
		vb, err := marshalNoEscape(m.vals[k])
		if err != nil {
			return nil, err
		}
		b.Write(vb)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func marshalNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// round mirrors Python round(x, n) closely enough for output (half away from zero).
func round(x float64, n int) float64 {
	p := math.Pow(10, float64(n))
	return math.Round(x*p) / p
}

func mmOf(px float64, ppi int) any {
	if ppi == 0 {
		return nil
	}
	return round(px*25.4/float64(ppi), 2)
}

// FieldJSON converts a decoded field value to pha_dump's JSON representation.
func FieldJSON(v any) any {
	switch x := v.(type) {
	case Color:
		return x.String()
	case Bool:
		return int(x)
	case Blob:
		return NewOMap().Set("offset", x.Offset).Set("length", x.Length)
	case Rect:
		return []int32{x[0], x[1], x[2], x[3]}
	case Point:
		return []int32{x[0], x[1]}
	case Font:
		return NewOMap().Set("FontVersion", x.FontVersion).Set("Charset", x.Charset).
			Set("Color", fmt.Sprintf("0x%08X", x.Color)).Set("Size", x.Size).Set("Name", x.Name).
			Set("Orientation", x.Orientation).Set("Pitch", x.Pitch).Set("Style", x.Style)
	case Bitmap:
		return bitmapJSON(x)
	case []uint32:
		if x == nil {
			return []uint32{}
		}
		return x
	case []GradientStop:
		out := []any{}
		for _, s := range x {
			out = append(out, NewOMap().Set("Position", s.Position).Set("AlphaColor", s.AlphaColor.String()))
		}
		return out
	}
	return v
}

func imageInfoInto(m *OMap, i ImageInfo, prefix string) {
	if i.has&hasExifOrient != 0 {
		m.Set(prefix+"exif_orientation", i.ExifOrientation)
	}
	if i.has&hasExifDT != 0 {
		m.Set(prefix+"exif_datetime", i.ExifDateTime)
	}
	if i.has&hasWidth != 0 {
		m.Set(prefix+"width", i.Width)
	}
	if i.has&hasHeight != 0 {
		m.Set(prefix+"height", i.Height)
	}
	if i.has&hasPNG != 0 {
		m.Set(prefix+"png_bitdepth", i.PNGBitDepth).Set(prefix+"png_colortype", i.PNGColorType)
	}
	if i.has&hasSOF != 0 {
		m.Set(prefix+"jpeg_sof", i.JPEGSOF)
	}
	if i.has&hasTIFFComp != 0 {
		m.Set(prefix+"tiff_compression", i.TIFFCompression)
	}
	if i.has&hasTIFFSPP != 0 {
		m.Set(prefix+"tiff_spp", i.TIFFSamplesPerPixel)
	}
}

func bitmapJSON(b Bitmap) *OMap {
	m := NewOMap().Set("fmt", b.Format).Set("fmt_name", BitmapFormatName(b.Format)).Set("size", b.Size).
		Set("offset", b.Offset)
	if b.Size == 0 {
		return m
	}
	if b.IsRaw {
		m.Set("width", b.Info.Width).Set("height", b.Info.Height).Set("pixel_format", b.PixelFormat).
			Set("unk_hdr_0x1D_0x4A", hex.EncodeToString(b.UnkHdr))
		if b.HasAlpha >= 0 {
			m.Set("has_alpha", b.HasAlpha)
		}
		if b.AlphaAllOpaqueFlag >= 0 {
			m.Set("alpha_all_opaque_flag", b.AlphaAllOpaqueFlag)
		}
		if b.HasLengthCheck {
			m.Set("length_formula_ok", b.LengthFormulaOK)
		}
		return m
	}
	m.Set("magic", b.Info.Magic)
	imageInfoInto(m, b.Info, "")
	return m
}

// cleanFields returns the object's fields as pha_dump's decode() dict minus _consumed.
func cleanFields(o *Object, m *OMap) {
	for _, f := range o.Fields {
		m.Set(f.Name, FieldJSON(f.Value))
	}
	if o.DecodeError != "" {
		m.Set("decode_error", o.DecodeError)
	}
	if o.TailNonZero > 0 {
		m.Set("unk_tail_hex", o.TailHex).Set("unk_tail_nonzero_len", o.TailNonZero)
	}
}

// DumpOptions controls PagesJSON.
type DumpOptions struct {
	NoMarkup bool // omit the raw WPTools markup
}

// PagesJSON builds the same JSON model as `pha_dump.py pages` for a release view.
func (f *File) PagesJSON(r Release, opt DumpOptions) *OMap {
	b := f.Book(r)
	v := b.View
	ppi := b.PixelsPerInch()
	layout := "packed"
	if f.Paged {
		layout = "paged"
	}
	res := NewOMap()
	res.Set("file", f.Path)
	res.Set("preamble", NewOMap().Set("magic", Magic).Set("FileVersion", f.FileVersion).Set("unk_0x0C", f.Unk0C).
		Set("unk_0x10", f.Unk10).Set("layout", layout))
	res.Set("release_view", f.ViewLabel(r))
	res.Set("max_release_present", f.MaxRelease)
	if b.AlbumObject != nil {
		a := NewOMap().Set("id", b.AlbumObject.ID()).Set("offset", b.AlbumObject.Record.Offset).
			Set("version", b.AlbumObject.Version())
		cleanFields(b.AlbumObject, a)
		res.Set("album", a)
	} else {
		res.Set("album", nil)
	}
	res.Set("units", NewOMap().Set("pixels_per_inch", ppi).Set("px_per_mm", round(float64(ppi)/25.4, 4)).
		Set("note", "all geometry is in sheet pixels at PixelsPerInch; 254 dpi = 0.1 mm per px"))
	spreads := []any{}
	usedBy := map[uint32][]uint32{}
	for _, sp := range b.Spreads {
		if sp.Object == nil {
			spreads = append(spreads, NewOMap().Set("index", sp.Index).Set("id", sp.ID).Set("error", "missing"))
			continue
		}
		so := sp.Object
		m := NewOMap().Set("index", sp.Index).Set("id", sp.ID).Set("offset", so.Record.Offset).Set("version", so.Version())
		cleanFields(so, m)
		m.Set("size_mm", []any{mmOf(float64(so.Fields.Int("Width")), ppi), mmOf(float64(so.Fields.Int("Height")), ppi)})
		pages := []any{}
		for _, pr := range sp.Pages {
			if pr.Object == nil {
				pages = append(pages, NewOMap().Set("id", pr.ID).Set("error", "missing"))
				continue
			}
			pm := NewOMap().Set("id", pr.ID).Set("offset", pr.Object.Record.Offset).Set("version", pr.Object.Version())
			cleanFields(pr.Object, pm)
			fs := pr.Object.Fields
			if fs.Has("Category") {
				if n := CategoryName(fs.I32("Category")); n != "" {
					pm.Set("category_name", n)
				} else {
					pm.Set("category_name", nil)
				}
			} else {
				pm.Set("category_name", nil)
			}
			rm := []any{}
			for _, k := range []string{"Left", "Top", "Right", "Bottom"} {
				rm = append(rm, mmOf(float64(fs.Int(k)), ppi))
			}
			pm.Set("rect_mm", rm)
			pages = append(pages, pm)
		}
		m.Set("pages", pages)
		els := []any{}
		for _, el := range sp.Elements {
			if el.Object == nil {
				els = append(els, NewOMap().Set("id", el.ID).Set("z", el.Z).Set("error", "missing"))
				continue
			}
			els = append(els, elementJSON(f, v, el, ppi, usedBy, opt))
		}
		m.Set("elements", els)
		spreads = append(spreads, m)
	}
	res.Set("spreads", spreads)
	emb := []any{}
	for _, o := range b.ImageDataObjects() {
		d := o.ImageData
		e := NewOMap().Set("id", o.ID()).Set("offset", o.Record.Offset).Set("FileType", o.Fields.Int("FileType"))
		if o.Fields.Has("Data") {
			e.Set("data_offset", d.Data.Offset).Set("data_length", d.Data.Length)
		} else {
			e.Set("data_offset", nil).Set("data_length", nil)
		}
		e.Set("magic", magicOrEmpty(d.Data, d.Info))
		ub := usedBy[o.ID()]
		if ub == nil {
			ub = []uint32{}
		}
		e.Set("used_by", ub)
		if d.Data.Length > 0 {
			imageInfoInto(e, d.Info, "")
		}
		emb = append(emb, e)
	}
	res.Set("embedded_files", emb)
	unref := []any{}
	for _, o := range b.Unreferenced {
		unref = append(unref, NewOMap().Set("id", o.ID()).Set("class", classOrNil(o.Class())))
	}
	missing := b.Missing
	if missing == nil {
		missing = []uint32{}
	}
	res.Set("summary", NewOMap().Set("spreads", b.NumSheets).Set("pages", b.NumPages).Set("elements", b.NumElements).
		Set("missing_refs", missing).Set("unreferenced_objects", unref))
	multi := NewOMap()
	for _, id := range f.idOrder {
		l := f.byID[id]
		if len(l) < 2 {
			continue
		}
		var lst []any
		for _, rec := range l {
			lst = append(lst, NewOMap().Set("release", rec.Release).Set("class", classOrNil(rec.Class)).Set("offset", rec.Offset))
		}
		multi.Set(strconv.FormatUint(uint64(id), 10), lst)
	}
	res.Set("multi_release_ids", multi)
	probs := f.Problems
	if probs == nil {
		probs = []string{}
	}
	res.Set("problems", probs)
	return res
}

func classOrNil(c Class) any {
	if s := c.String(); s != "" {
		return s
	}
	return nil
}

func magicOrEmpty(b Blob, i ImageInfo) string {
	if b.Length == 0 {
		return ""
	}
	return i.Magic
}

func elementJSON(f *File, v *View, el *Element, ppi int, usedBy map[uint32][]uint32, opt DumpOptions) *OMap {
	o := el.Object
	fs := o.Fields
	m := NewOMap().Set("id", el.ID).Set("z", el.Z).Set("offset", o.Record.Offset).Set("class", int(o.Class())).
		Set("class_name", classOrNil(o.Class())).Set("version", o.Version())
	cleanFields(o, m)
	if fs.Has("Flags") {
		fl := fs.U32("Flags")
		m.Set("Flags_hex", "0x"+upperHex(fl)).Set("Flags_names", FlagNames(fl))
	}
	L, T, R, B := fs.Int("Left"), fs.Int("Top"), fs.Int("Right"), fs.Int("Bottom")
	w, h := R-L, B-T
	if fs.Has("Width") {
		w = fs.Int("Width")
	}
	if fs.Has("Height") {
		h = fs.Int("Height")
	}
	cx, cy := float64(L+R)/2, float64(T+B)/2
	geo := NewOMap().Set("bbox_px", []int64{L, T, R, B}).Set("center_px", []float64{cx, cy}).
		Set("size_px", []int64{w, h}).Set("rotation_deg", fs.Int("Rotation")).
		Set("bbox_mm", []any{mmOf(float64(L), ppi), mmOf(float64(T), ppi), mmOf(float64(R), ppi), mmOf(float64(B), ppi)}).
		Set("center_mm", []any{mmOf(cx, ppi), mmOf(cy, ppi)}).
		Set("size_mm", []any{mmOf(float64(w), ppi), mmOf(float64(h), ppi)})
	if fs.Str("Name") == NameProductMask {
		geo.Set("note", "product mask: Width/Height is the bitmap size, not the frame size; "+
			"the bitmap is stretched to the bbox")
	}
	m.Set("geometry", geo)
	if o.Class() == ClassFrameBox {
		frameRef := fs.U32("FrameRef")
		if frameRef != 0 {
			usedBy[frameRef] = append(usedBy[frameRef], el.ID)
		}
		fr := v.Get(frameRef)
		if frameRef != 0 && fr != nil && fr.Class() == ClassImageData {
			d := fr.ImageData
			img := NewOMap().Set("id", fr.ID()).Set("FileType", fr.Fields.Int("FileType"))
			if fr.Fields.Has("Data") {
				img.Set("data_offset", d.Data.Offset).Set("data_length", d.Data.Length)
			} else {
				img.Set("data_offset", nil).Set("data_length", nil)
			}
			img.Set("magic", magicOrEmpty(d.Data, d.Info))
			if d.Data.Length > 0 {
				imageInfoInto(img, d.Info, "")
			}
			m.Set("original_image", img)
			trim := fs.Rect("Trim")
			var vis any
			iw, ih := 0, 0
			if d.Data.Length > 0 {
				iw, ih = d.Info.Width, d.Info.Height
				if d.Info.has&hasWidth == 0 {
					iw = 0
				}
				if d.Info.has&hasHeight == 0 {
					ih = 0
				}
			}
			if x0, y0, x1, y1, ok := VisibleWindow(trim, iw, ih, int(w), int(h)); ok {
				vis = []float64{round(x0, 1), round(y0, 1), round(x1, 1), round(y1, 1)}
			}
			var trimJSON any
			if fs.Has("Trim") {
				trimJSON = FieldJSON(trim)
			}
			var iff any
			if fs.Has("ImageFillFlag") {
				iff = fs.Int("ImageFillFlag")
			}
			m.Set("crop", NewOMap().Set("Trim", trimJSON).Set("ImageFillFlag", iff).Set("visible_src_window", vis).
				Set("note", "visible window = centred cover-fit of frame aspect inside Trim "+
					"(inclusive R/B) or the whole image when Trim is all zero; "+
					"EXIF orientation not applied"))
		} else if frameRef != 0 {
			m.Set("original_image", NewOMap().Set("id", frameRef).Set("error", "missing or not ImageData"))
		}
		if mid := fs.U32("Mask"); mid != 0 {
			if mo := v.Get(mid); mo != nil {
				mm := NewOMap().Set("id", mid).Set("offset", mo.Record.Offset).Set("version", mo.Version())
				cleanFields(mo, mm)
				if st, ok := mo.Fields.Get("Stream"); ok {
					if sb, ok := st.(Blob); ok && sb.Length > 0 && mo.Mask != nil {
						mm.Set("stream_magic", mo.Mask.StreamInfo.Magic)
						imageInfoInto(mm, mo.Mask.StreamInfo, "stream_")
					}
				}
				mm.Set("note", "Stream = the library mask file byte for byte (bookA 483: Mascara07H.tif, "+
					"FileType 1 = grayscale TIFF, white = visible), stretched to the frame "+
					"Width x Height. The cached layer Bitmap already has the mask applied.")
				m.Set("mask_object", mm)
			} else {
				m.Set("mask_object", NewOMap().Set("id", mid).Set("error", "missing"))
			}
		}
	}
	if o.Class() == ClassRTFBox && o.Layer != nil && o.Layer.RTFBox != nil && o.Layer.RTFBox.Data.Length > 0 {
		markup := DecodeCP1252(o.Layer.RTFBox.Markup)
		t := TextJSON(ParseWPTools(markup))
		if !opt.NoMarkup {
			t.Set("markup", markup)
		}
		m.Set("text", t)
	}
	if o.Class() == ClassImageBox {
		if id := fs.U32("Image"); id != 0 {
			usedBy[id] = append(usedBy[id], el.ID)
		}
	}
	if sid := fs.U32("Shadow"); sid != 0 {
		if so := v.Get(sid); so != nil {
			sm := NewOMap().Set("id", sid)
			cleanFields(so, sm)
			m.Set("shadow_object", sm)
		} else {
			m.Set("shadow_object", NewOMap().Set("id", sid).Set("error", "missing"))
		}
	}
	return m
}

func styleJSON(s map[string]string) any {
	if s == nil {
		return nil
	}
	m := NewOMap()
	keys := make([]string, 0, len(s))
	for k := range s {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		m.Set(k, s[k])
	}
	return m
}

// RunStyleJSON mirrors pha_dump's 'effective' dict.
func RunStyleJSON(e RunStyle) *OMap {
	m := NewOMap()
	if e.Font != "" {
		m.Set("font", e.Font)
	}
	if e.HasSize {
		m.Set("size_pt", e.SizePt)
	}
	if e.Color != "" {
		m.Set("color", e.Color)
	}
	m.Set("bold", e.Bold).Set("italic", e.Italic).Set("underline", e.Underline).Set("strikeout", e.Strikeout)
	return m
}

// TextJSON mirrors pha_dump parse_wptools output (without 'markup').
func TextJSON(t *Text) *OMap {
	m := NewOMap()
	if t.HasVersion {
		m.Set("wptools_version", t.Version)
	} else {
		m.Set("wptools_version", nil)
	}
	if t.PageFormat != nil {
		m.Set("page_format", styleJSON(t.PageFormat))
		if t.HasPaperW {
			m.Set("paperw_twips", t.PaperWTwips)
		}
		if t.HasPaperH {
			m.Set("paperh_twips", t.PaperHTwips)
		}
	}
	if t.StandardFont != nil {
		m.Set("standard_font", styleJSON(t.StandardFont))
	}
	cs := NewOMap()
	nums := make([]int, 0, len(t.CharStyles))
	for n := range t.CharStyles {
		nums = append(nums, n)
	}
	sort.Ints(nums)
	for _, n := range nums {
		cs.Set(strconv.Itoa(n), styleJSON(t.CharStyles[n]))
	}
	m.Set("char_styles", cs)
	paras := []any{}
	for _, p := range t.Paragraphs {
		runs := []any{}
		for _, r := range p.Runs {
			runs = append(runs, NewOMap().Set("text", r.Text).Set("style", styleJSON(r.Style)).
				Set("effective", RunStyleJSON(r.Effective)))
		}
		paras = append(paras, NewOMap().Set("style", styleJSON(p.Style)).Set("runs", runs))
	}
	m.Set("paragraphs", paras)
	m.Set("plain_text", t.PlainText)
	fonts := []any{}
	for _, fu := range t.Fonts {
		fonts = append(fonts, NewOMap().Set("font", fu.Font).Set("sizes_pt", fu.SizesPt).Set("variants", fu.Variants))
	}
	m.Set("fonts", fonts)
	return m
}

// WritePagesJSON writes PagesJSON indented (like pha_dump, keys in pha_dump order).
func (f *File) WritePagesJSON(w interface{ Write([]byte) (int, error) }, r Release, opt DumpOptions) error {
	raw, err := marshalNoEscape(f.PagesJSON(r, opt))
	if err != nil {
		return err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", " "); err != nil {
		return err
	}
	out.WriteByte('\n')
	_, err = w.Write(out.Bytes())
	return err
}
