package pha

import "io"

// Album is the class-1 document header (file-format.md 5.1). Fields absent in
// the record's version are zero; Object.Fields has the exact decoded set.
type Album struct {
	ID                                                   int32 // DB Products.ID
	HorzSizeMM, VertSizeMM                               int32 // HORZSIZE, VERTSIZE: trimmed page size in mm
	PixelsPerInch, PixelsPerInchY                        int32
	Width, Height                                        int32 // page size in px
	NumberOfPages                                        int32
	PageNumberFirst, PageNumberLast                      int32
	NumberOfPagesMin, NumberOfPagesMax, NumberOfPagesMul int32
	CoverID                                              int32 // DB Covers.ID
	BackSize                                             int32 // spine width in px
	StyleID, RequestImageEnhancement                     int32
	ColorID, CanvasFrameID, FoldID, PaperSize            int32
	PaperSurface, OptionA                                int32
	Sheets                                               uint32 // SheetList id
}

// Sheet is a class-2 spread (5.3).
type Sheet struct {
	Width, Height       int32
	PixelsPerInch       int32 // v14 only
	PixelFormat         int32
	AlphaColor          Color // spread background (ARGB) [confirmed T02]
	BleedLeft, BleedTop int32
	BleedRight          int32
	BleedBottom         int32
	Rotation            int32
	QuantityRequested   int32
	ImageFillFlag       int32
	PrintAspectRatioPAR int32
	Thumbnail           Bitmap // 160-px RAW render by FotoLibro
	Flags               uint32
	Pages, Layers       uint32 // PageList / LayerList ids
}

// Page categories (5.4).
const (
	CategoryOnePieceCover = 0
	CategoryFrontCover    = 1
	CategoryBackCover     = 2
	CategoryFirstSingle   = 3
	CategoryInner         = 4
	CategoryLastSingle    = 5
)

// CategoryName returns pha_dump's description of a page category ("" if unknown).
func CategoryName(c int32) string {
	switch c {
	case 1:
		return "front cover"
	case 2:
		return "back cover"
	case 3:
		return "first single page (front endpaper side)"
	case 4:
		return "inner page"
	case 5:
		return "last single page (back endpaper side)"
	case 0:
		return "one-piece cover"
	}
	return ""
}

// Page is a class-3 page rectangle inside a sheet (5.4).
type Page struct {
	Number                                           int32 // -1 back cover, -2 front cover, -3/-4 single pages, 1..N
	Left, Top, Right, Bottom                         int32 // sheet px
	MarginLeft, MarginTop, MarginRight, MarginBottom int32 // v8 only
	Rotation                                         int32
	PageNumberPosition, PageNumberAlignment          int32 // 0 = none
	PageNumberFormat                                 string
	Font                                             *Font
	Category                                         int32
	Flags                                            uint32
}

// Layer flag bits (7.5).
const (
	FlagInvalidContent = 0x01
	FlagLocked         = 0x02
	FlagSelectable     = 0x04
	FlagMovable        = 0x08
	FlagResizable      = 0x10
	FlagVisible        = 0x20
	FlagBackground     = 0x40
	FlagStayOnTop      = 0x80
	FlagStayOnBottom   = 0x200
)

var flagBits = []struct {
	bit  uint32
	name string
}{{0x01, "InvalidContent"}, {0x02, "Locked"}, {0x04, "Selectable"}, {0x08, "Movable"},
	{0x10, "Resizable"}, {0x20, "Visible"}, {0x40, "Background"}, {0x80, "StayOnTop"},
	{0x200, "StayOnBottom"}}

// FlagNames names the set layer flag bits as pha_dump does; bits outside
// 0x2FF are reported together as "unk_bits_0x..." (e.g. 0x100 on the
// puzzle's %PRODUCTMASK%).
func FlagNames(v uint32) []string {
	out := []string{}
	for _, b := range flagBits {
		if v&b.bit != 0 {
			out = append(out, b.name)
		}
	}
	if v&^0x2FF != 0 {
		out = append(out, "unk_bits_0x"+upperHex(v&^0x2FF))
	}
	return out
}

func upperHex(v uint32) string {
	const d = "0123456789ABCDEF"
	if v == 0 {
		return "0"
	}
	var b []byte
	for v > 0 {
		b = append([]byte{d[v&15]}, b...)
		v >>= 4
	}
	return string(b)
}

// Reserved layer names (section 10).
const (
	NameBack           = "%BACK%"
	NameLogo           = "%LOGO%"
	NameEnvelopeNumber = "%ENVELOPENUMBER%"
	NameProductMask    = "%PRODUCTMASK%"
)

// Layer is the common part of every layer class (5.5) plus the class-specific part.
type Layer struct {
	Name                     string // photo: original file path; or a reserved %NAME%
	Left, Top, Right, Bottom int32  // axis-aligned bbox in sheet px
	Width, Height            int32  // unrotated size (v7+); bbox size for v5
	HasSize                  bool   // Width/Height were stored (v7+)
	Rotation                 int32  // degrees COUNTER-clockwise about the bbox centre (330 = 30 deg clockwise)
	AlphaColor               Color
	Transparency             int32 // 0..255, 255 = opaque; applied at compositing
	RenderOperation          int32
	Bitmap                   Bitmap // cached render at bbox size (baked fallback)
	Flags                    uint32
	Shadow                   uint32 // LayerShadow id (v9+)
	Modified                 bool

	FrameBox      *FrameBoxPart // class 4
	RTFBox        *RTFBoxPart   // class 5
	BarCode       *BarCodePart  // class 6
	ImageBox      *ImageBoxPart // class 11
	Gradient      *GradientPart // class 15 (v13+, code-only layout)
	Brush         *Bitmap       // class 16
	BitmapMargins *Rect         // class 20
}

// Center returns the bbox centre in sheet px.
func (l *Layer) Center() (x, y float64) {
	return float64(l.Left+l.Right) / 2, float64(l.Top+l.Bottom) / 2
}

// Size returns the unrotated size (Width/Height, or the bbox size when not stored).
func (l *Layer) Size() (w, h int32) {
	if l.HasSize {
		return l.Width, l.Height
	}
	return l.Right - l.Left, l.Bottom - l.Top
}

// Has reports whether all bits of flag are set.
func (l *Layer) Has(flag uint32) bool { return l.Flags&flag == flag }

// FrameBoxPart is the photo-frame part (5.6).
type FrameBoxPart struct {
	FrameRef                uint32 // ImageData id (0 = empty placeholder)
	Mask                    uint32 // FrameBoxMask id
	Border                  int32
	Trim                    Rect // zero = automatic cover-fit of the whole source; else window in source px (R/B inclusive)
	FrameAutoRotate         bool
	FrameRotation           int32
	ImageFillFlag           int32
	Red, Green, Blue        int32 // additive per-channel offsets: out = clamp(in+v, 0, 255) [confirmed T11a]
	Contrast, Saturation    int32 // scale uncalibrated
	Monocrome, Negative     bool  // uncalibrated
	RequestImageEnhancement int32 // v10+
	LowResInfo              int32
	TrimInfo                bool
}

// RTFBoxPart is the text-box part (5.7).
type RTFBoxPart struct {
	MarginLeft, MarginTop, MarginRight, MarginBottom int32 // px
	Alignment                                        int32
	Data                                             Blob   // WPTools markup location
	Markup                                           []byte // raw markup bytes (cp1252), read by Open
	UnkRotation                                      int32
	Transparent                                      bool  // true = no background; false = filled with Layer.AlphaColor
	PageCount                                        int32 // v9+
}

// Text parses the markup (nil when there is none).
func (p *RTFBoxPart) Text() *Text {
	if p == nil || len(p.Markup) == 0 {
		return nil
	}
	return ParseWPTools(DecodeCP1252(p.Markup))
}

// BarCodePart is the barcode part (5.8): %ENVELOPENUMBER%, dropped on import.
type BarCodePart struct {
	Angle           int32
	AlphaBackground Color
	BandWidth       int32
	Barcode         int16
	Checksum        bool
	AlphaColorBar   Color
	LineWidth       int32
	Ratio           float64
	Slope           int16
	Space           Point
	Transparent     bool
	Value           string
}

// ImageBoxPart is the image-layer part (5.9).
type ImageBoxPart struct {
	Image uint32 // ImageData id (0 = none, e.g. deleted %LOGO%)
}

// GradientStop is one gradient stop (code-only layout).
type GradientStop struct {
	Position   int32
	AlphaColor Color
}

// GradientPart is the GradientBox part (code-only layout, no sample).
type GradientPart struct {
	Stops     []GradientStop
	Direction int32
}

// ImageData file types (ImageEn TIOFileType).
const (
	FileTypeTIFF = 1
	FileTypeJPEG = 3
	FileTypePNG  = 8
)

// ImageData (class 10) embeds an ORIGINAL image file byte for byte.
type ImageData struct {
	FileType int32 // 1 TIFF, 3 JPEG, 8 PNG
	Data     Blob
	Info     ImageInfo // sniffed magic and dimensions (no pixels decoded)
}

// Ext returns a file extension for the embedded file (".jpg", ".png", ".tif",
// by magic first, then FileType; ".bin" if unknown).
func (d *ImageData) Ext() string {
	switch d.Info.Magic {
	case "JPEG":
		return ".jpg"
	case "PNG":
		return ".png"
	case "TIFF":
		return ".tif"
	}
	switch d.FileType {
	case FileTypeJPEG:
		return ".jpg"
	case FileTypePNG:
		return ".png"
	case FileTypeTIFF:
		return ".tif"
	}
	return ".bin"
}

// Frame (class 12, code-only layout).
type Frame struct {
	FileName      string
	FileType      int32
	Stream        uint32
	Width, Height int32
}

// FrameBoxMask (class 14): the library mask file byte for byte (grayscale TIFF
// in the one sample; white = visible), stretched to the frame Width x Height.
type FrameBoxMask struct {
	Name       string // library path of the mask
	FileType   int32  // 1 = TIFF
	Stream     Blob
	StreamInfo ImageInfo
}

// LayerShadow (class 19, code-only layout).
type LayerShadow struct {
	AlphaColor   Color
	Angle        int32
	Distance     int32
	Radius       int32
	Transparency int32
	Visible      bool
}

func (o *Object) buildTyped(r io.ReaderAt) {
	fs := o.Fields
	c := o.Record.Class
	switch {
	case c == ClassAlbum:
		o.Album = &Album{
			ID: fs.I32("ID"), HorzSizeMM: fs.I32("HORZSIZE"), VertSizeMM: fs.I32("VERTSIZE"),
			PixelsPerInch: fs.I32("PixelsPerInch"), PixelsPerInchY: fs.I32("PixelsPerInchY"),
			Width: fs.I32("Width"), Height: fs.I32("Height"), NumberOfPages: fs.I32("NumberOfPages"),
			PageNumberFirst: fs.I32("PageNumberFirst"), PageNumberLast: fs.I32("PageNumberLast"),
			NumberOfPagesMin: fs.I32("NumberOfPagesMin"), NumberOfPagesMax: fs.I32("NumberOfPagesMax"),
			NumberOfPagesMul: fs.I32("NumberOfPagesMul"), CoverID: fs.I32("CoverID"), BackSize: fs.I32("BackSize"),
			StyleID: fs.I32("StyleID"), RequestImageEnhancement: fs.I32("RequestImageEnhancement"),
			ColorID: fs.I32("ColorID"), CanvasFrameID: fs.I32("CanvasFrameID"), FoldID: fs.I32("FoldID"),
			PaperSize: fs.I32("PaperSize"), PaperSurface: fs.I32("PaperSurface"), OptionA: fs.I32("OptionA"),
			Sheets: fs.U32("Sheets"),
		}
	case c == ClassSheet:
		o.Sheet = &Sheet{
			Width: fs.I32("Width"), Height: fs.I32("Height"), PixelsPerInch: fs.I32("PixelsPerInch"),
			PixelFormat: fs.I32("PixelFormat"), AlphaColor: Color(fs.U32("AlphaColor")),
			BleedLeft: fs.I32("BleedLeft"), BleedTop: fs.I32("BleedTop"), BleedRight: fs.I32("BleedRight"),
			BleedBottom: fs.I32("BleedBottom"), Rotation: fs.I32("Rotation"),
			QuantityRequested: fs.I32("QuantityRequested"), ImageFillFlag: fs.I32("ImageFillFlag"),
			PrintAspectRatioPAR: fs.I32("PrintAspectRatioPAR"), Thumbnail: fs.Bitmap("Thumbnail"),
			Flags: fs.U32("Flags"), Pages: fs.U32("Pages"), Layers: fs.U32("Layers"),
		}
	case c == ClassPage:
		p := &Page{
			Number: fs.I32("Number"), Left: fs.I32("Left"), Top: fs.I32("Top"), Right: fs.I32("Right"),
			Bottom: fs.I32("Bottom"), MarginLeft: fs.I32("MarginLeft"), MarginTop: fs.I32("MarginTop"),
			MarginRight: fs.I32("MarginRight"), MarginBottom: fs.I32("MarginBottom"), Rotation: fs.I32("Rotation"),
			PageNumberPosition: fs.I32("PageNumberPosition"), PageNumberAlignment: fs.I32("PageNumberAlignment"),
			PageNumberFormat: fs.Str("PageNumberFormat"), Category: fs.I32("Category"), Flags: fs.U32("Flags"),
		}
		if v, ok := fs.Get("Font"); ok {
			f := v.(Font)
			p.Font = &f
		}
		o.Page = p
	case c.IsList():
		if v, ok := fs.Get("Items"); ok {
			o.List = v.([]uint32)
		}
	case c.IsLayer():
		l := &Layer{
			Name: fs.Str("Name"), Left: fs.I32("Left"), Top: fs.I32("Top"), Right: fs.I32("Right"),
			Bottom: fs.I32("Bottom"), Width: fs.I32("Width"), Height: fs.I32("Height"), HasSize: fs.Has("Width"),
			Rotation: fs.I32("Rotation"), AlphaColor: Color(fs.U32("AlphaColor")),
			Transparency: fs.I32("Transparency"), RenderOperation: fs.I32("RenderOperation"),
			Bitmap: fs.Bitmap("Bitmap"), Flags: fs.U32("Flags"), Shadow: fs.U32("Shadow"),
			Modified: fs.Bool("Modified"),
		}
		switch c {
		case ClassFrameBox:
			l.FrameBox = &FrameBoxPart{
				FrameRef: fs.U32("FrameRef"), Mask: fs.U32("Mask"), Border: fs.I32("Border"), Trim: fs.Rect("Trim"),
				FrameAutoRotate: fs.Bool("FrameAutoRotate"), FrameRotation: fs.I32("FrameRotation"),
				ImageFillFlag: fs.I32("ImageFillFlag"), Red: fs.I32("Red"), Green: fs.I32("Green"),
				Blue: fs.I32("Blue"), Contrast: fs.I32("Contrast"), Saturation: fs.I32("Saturation"),
				Monocrome: fs.Bool("Monocrome"), Negative: fs.Bool("Negative"),
				RequestImageEnhancement: fs.I32("RequestImageEnhancement"), LowResInfo: fs.I32("LowResInfo"),
				TrimInfo: fs.Bool("TrimInfo"),
			}
		case ClassRTFBox:
			p := &RTFBoxPart{
				MarginLeft: fs.I32("MarginLeft"), MarginTop: fs.I32("MarginTop"), MarginRight: fs.I32("MarginRight"),
				MarginBottom: fs.I32("MarginBottom"), Alignment: fs.I32("Alignment"), Data: fs.Blob("Data"),
				UnkRotation: fs.I32("unk_rotation"), Transparent: fs.Bool("Transparent"), PageCount: fs.I32("PageCount"),
			}
			if p.Data.Length > 0 && p.Data.Length <= 64<<20 {
				b := make([]byte, p.Data.Length)
				if k, _ := r.ReadAt(b, p.Data.Offset); int64(k) == p.Data.Length {
					p.Markup = b
				}
			}
			l.RTFBox = p
		case ClassBarCodeBox:
			bc := &BarCodePart{
				Angle: fs.I32("Angle"), AlphaBackground: Color(fs.U32("AlphaBackground")), BandWidth: fs.I32("BandWidth"),
				Barcode: int16(fs.Int("Barcode")), Checksum: fs.Bool("Checksum"),
				AlphaColorBar: Color(fs.U32("AlphaColorBar")), LineWidth: fs.I32("LineWidth"),
				Slope: int16(fs.Int("Slope")), Transparent: fs.Bool("Transparent"), Value: fs.Str("Value"),
			}
			if v, ok := fs.Get("Ratio"); ok {
				bc.Ratio = v.(float64)
			}
			if v, ok := fs.Get("Space"); ok {
				bc.Space = v.(Point)
			}
			l.BarCode = bc
		case ClassImageBox:
			l.ImageBox = &ImageBoxPart{Image: fs.U32("Image")}
		case ClassGradientBox:
			if v, ok := fs.Get("Stops"); ok {
				l.Gradient = &GradientPart{Stops: v.([]GradientStop), Direction: fs.I32("Direction")}
			}
		case ClassBrushBox:
			if fs.Has("Brush") {
				b := fs.Bitmap("Brush")
				l.Brush = &b
			}
		case ClassProductMaskBox:
			if fs.Has("BitmapMargins") {
				m := fs.Rect("BitmapMargins")
				l.BitmapMargins = &m
			}
		}
		o.Layer = l
	case c == ClassImageData:
		d := &ImageData{FileType: fs.I32("FileType"), Data: fs.Blob("Data")}
		if d.Data.Length > 0 {
			d.Info = probeImage(r, d.Data.Offset, d.Data.Length)
		}
		o.ImageData = d
	case c == ClassFrame:
		o.Frame = &Frame{FileName: fs.Str("FileName"), FileType: fs.I32("FileType"), Stream: fs.U32("Stream"),
			Width: fs.I32("Width"), Height: fs.I32("Height")}
	case c == ClassFrameBoxMask:
		m := &FrameBoxMask{Name: fs.Str("Name"), FileType: fs.I32("FileType"), Stream: fs.Blob("Stream")}
		if m.Stream.Length > 0 {
			m.StreamInfo = probeImage(r, m.Stream.Offset, m.Stream.Length)
		}
		o.Mask = m
	case c == ClassLayerShadow:
		o.Shadow = &LayerShadow{AlphaColor: Color(fs.U32("AlphaColor")), Angle: fs.I32("Angle"),
			Distance: fs.I32("Distance"), Radius: fs.I32("Radius"), Transparency: fs.I32("Transparency"),
			Visible: fs.Bool("Visible")}
	}
}
