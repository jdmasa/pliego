package pha

import (
	"math"
	"sort"
)

// Book is the object tree of one release view: Album -> SheetList ->
// spreads (pages + z-ordered elements), as pha_dump build_tree / pages.
type Book struct {
	File    *File
	Release Release
	View    *View

	AlbumObject *Object // nil when there is no Album
	Album       *Album
	RootList    uint32 // SheetList id (Album.Sheets, or the first SheetList in the view)
	HasRoot     bool

	Spreads []*Spread // SheetList order (missing sheets included with Sheet == nil)

	NumSheets   int      // sheets present
	NumPages    int      // page ids listed by present sheets
	NumElements int      // layer ids listed by present sheets
	Missing     []uint32 // referenced ids absent from the view (sorted, unique)
	// Unreferenced lists view objects that nothing reachable references (sorted by id).
	Unreferenced []*Object
}

// Spread is one Sheet (physical spread).
type Spread struct {
	Index    int
	ID       uint32
	Object   *Object // nil when missing
	Sheet    *Sheet  // nil when missing
	Pages    []*PageRef
	Elements []*Element // LayerList order: first = bottom
}

// PageRef is one Page of a spread.
type PageRef struct {
	ID     uint32
	Object *Object // nil when missing
	Page   *Page   // nil when missing
}

// Element is one layer of a spread with its references resolved in the view.
type Element struct {
	ID     uint32
	Z      int     // index in the LayerList (0 = bottom)
	Object *Object // nil when missing
	Class  Class
	Layer  *Layer // nil when missing

	// Image is the ImageData referenced by FrameBox.FrameRef or ImageBox.Image
	// (nil when 0, missing, or not an ImageData).
	Image       *ImageData
	ImageObject *Object
	// Mask is the FrameBoxMask referenced by FrameBox.Mask.
	Mask       *FrameBoxMask
	MaskObject *Object
	// Shadow is the LayerShadow referenced by Layer.Shadow.
	Shadow       *LayerShadow
	ShadowObject *Object
	// Text is the parsed WPTools markup of an RTFBox (nil when empty).
	Text *Text
}

// IsEmpty reports an element without content: InvalidContent set and no
// image/text/render (empty placeholder frames, deleted reserved slots such as
// a removed %LOGO%). Importers skip these (file-format.md section 17).
func (e *Element) IsEmpty() bool {
	if e.Layer == nil {
		return true
	}
	l := e.Layer
	if l.Flags&FlagInvalidContent == 0 {
		return false
	}
	switch {
	case l.FrameBox != nil && l.FrameBox.FrameRef != 0:
		return false
	case l.ImageBox != nil && l.ImageBox.Image != 0:
		return false
	case l.RTFBox != nil && l.RTFBox.Data.Length > 0:
		return false
	}
	return true
}

// IsProviderArtefact reports %ENVELOPENUMBER% barcodes (any BarCodeBox),
// %LOGO% and %PRODUCTMASK%: dropped on import.
func (e *Element) IsProviderArtefact() bool {
	if e.Class == ClassBarCodeBox {
		return true
	}
	if e.Layer == nil {
		return false
	}
	switch e.Layer.Name {
	case NameEnvelopeNumber, NameLogo, NameProductMask:
		return true
	}
	return false
}

// Book builds the tree for a release view.
func (f *File) Book(r Release) *Book {
	v := f.View(r)
	b := &Book{File: f, Release: r, View: v}
	for _, o := range v.Objects() {
		if o.Class() == ClassAlbum {
			b.AlbumObject, b.Album = o, o.Album
			break
		}
	}
	seen := map[uint32]bool{}
	missing := map[uint32]bool{}
	ref := func(id uint32) *Object {
		if id != 0 {
			seen[id] = true
			if v.Get(id) == nil {
				missing[id] = true
			}
		}
		return v.Get(id)
	}
	if b.Album != nil {
		seen[b.AlbumObject.ID()] = true
		if b.Album.Sheets != 0 && v.Get(b.Album.Sheets) != nil {
			b.RootList, b.HasRoot = b.Album.Sheets, true
		}
	}
	if !b.HasRoot {
		for _, o := range v.Objects() {
			if o.Class() == ClassSheetList {
				b.RootList, b.HasRoot = o.ID(), true
				break
			}
		}
	}
	var rootItems []uint32
	if b.HasRoot {
		if rl := ref(b.RootList); rl != nil {
			rootItems = rl.List
		}
	}
	for si, sid := range rootItems {
		sp := &Spread{Index: si, ID: sid}
		b.Spreads = append(b.Spreads, sp)
		so := ref(sid)
		if so == nil {
			continue
		}
		sp.Object, sp.Sheet = so, so.Sheet
		if sp.Sheet == nil { // not a Sheet record: counted, but has no pages/layers
			b.NumSheets++
			continue
		}
		var pageIDs, layerIDs []uint32
		if pl := ref(sp.Sheet.Pages); pl != nil {
			pageIDs = pl.List
		}
		if ll := ref(sp.Sheet.Layers); ll != nil {
			layerIDs = ll.List
		}
		for _, pid := range pageIDs {
			pr := &PageRef{ID: pid}
			if po := ref(pid); po != nil {
				pr.Object, pr.Page = po, po.Page
			}
			sp.Pages = append(sp.Pages, pr)
		}
		for z, eid := range layerIDs {
			el := &Element{ID: eid, Z: z}
			eo := ref(eid)
			if eo != nil {
				el.Object, el.Class, el.Layer = eo, eo.Class(), eo.Layer
				fs := eo.Fields
				for _, k := range []string{"FrameRef", "Mask", "Shadow", "Image"} {
					if id := fs.U32(k); id != 0 {
						ref(id)
					}
				}
				if l := el.Layer; l != nil {
					imgRef := uint32(0)
					if l.FrameBox != nil {
						imgRef = l.FrameBox.FrameRef
						if mo := v.Get(l.FrameBox.Mask); l.FrameBox.Mask != 0 && mo != nil {
							el.MaskObject, el.Mask = mo, mo.Mask
						}
					} else if l.ImageBox != nil {
						imgRef = l.ImageBox.Image
					}
					if io := v.Get(imgRef); imgRef != 0 && io != nil && io.ImageData != nil {
						el.ImageObject, el.Image = io, io.ImageData
					}
					if so := v.Get(l.Shadow); l.Shadow != 0 && so != nil {
						el.ShadowObject, el.Shadow = so, so.Shadow
					}
					if l.RTFBox != nil {
						el.Text = l.RTFBox.Text()
					}
				}
			}
			sp.Elements = append(sp.Elements, el)
		}
		b.NumSheets++
		b.NumPages += len(pageIDs)
		b.NumElements += len(layerIDs)
	}
	for id := range missing {
		b.Missing = append(b.Missing, id)
	}
	sort.Slice(b.Missing, func(i, j int) bool { return b.Missing[i] < b.Missing[j] })
	for _, o := range v.Objects() {
		if !seen[o.ID()] {
			b.Unreferenced = append(b.Unreferenced, o)
		}
	}
	sort.Slice(b.Unreferenced, func(i, j int) bool { return b.Unreferenced[i].ID() < b.Unreferenced[j].ID() })
	return b
}

// PixelsPerInch returns Album.PixelsPerInch, or 254 when absent/zero.
func (b *Book) PixelsPerInch() int {
	if b.Album != nil && b.Album.PixelsPerInch != 0 {
		return int(b.Album.PixelsPerInch)
	}
	return 254
}

// ImageDataObjects returns every ImageData in the view, sorted by id.
func (b *Book) ImageDataObjects() []*Object {
	var out []*Object
	for _, o := range b.View.Objects() {
		if o.Class() == ClassImageData {
			out = append(out, o)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

// VisibleWindow returns the source-pixel window a photo frame shows
// (file-format.md 7.6, section 17): the centred cover-fit of the frame aspect
// (frameW/frameH) inside the Trim window (R/B inclusive), or inside the whole
// image (0,0,srcW-1,srcH-1) when Trim is all zero. The window may extend past
// the image (pan / zoom-out). ok is false when a size is zero or Trim is empty.
func VisibleWindow(trim Rect, srcW, srcH, frameW, frameH int) (x0, y0, x1, y1 float64, ok bool) {
	if srcW == 0 || srcH == 0 || frameW == 0 || frameH == 0 {
		return 0, 0, 0, 0, false
	}
	L, T, R, B := float64(trim[0]), float64(trim[1]), float64(trim[2]), float64(trim[3])
	if trim.IsZero() {
		L, T, R, B = 0, 0, float64(srcW-1), float64(srcH-1)
	}
	cw, ch := R-L+1, B-T+1
	if cw <= 0 || ch <= 0 {
		return 0, 0, 0, 0, false
	}
	fa := float64(frameW) / float64(frameH)
	var vw, vh float64
	if cw/ch > fa {
		vh, vw = ch, ch*fa
	} else {
		vw, vh = cw, cw/fa
	}
	cx, cy := L+cw/2, T+ch/2
	return cx - vw/2, cy - vh/2, cx + vw/2, cy + vh/2, true
}

// MM converts sheet px to millimetres at ppi (pha_dump mm_of without rounding).
func MM(px float64, ppi int) float64 {
	if ppi == 0 {
		return math.NaN()
	}
	return px * 25.4 / float64(ppi)
}
