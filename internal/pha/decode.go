package pha

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"strings"
)

// ----------------------------------------------------------------------------- schemas
// Field orders from FotoLibro.exe (work\exe\record_orders.txt), copied verbatim from
// pha_dump.py. Each schema is keyed by the lowest object Version that uses it; the
// reader picks the highest key <= Version (or the lowest key when none is <=).
// Types: i32 u32 color i16 bool f64 str bytes rect point bitmap ref flags font

var schemaAlbum = map[int]string{
	5: "ID HORZSIZE VERTSIZE PixelsPerInch PixelsPerInchY Width Height NumberOfPages unk_bool:bool " +
		"PageNumberFirst PageNumberLast NumberOfPagesMin NumberOfPagesMax NumberOfPagesMul " +
		"unk_a unk_b unk_c unk_d unk_e Sheets:ref",
	6: "ID HORZSIZE VERTSIZE PixelsPerInch PixelsPerInchY Width Height NumberOfPages unk_bool:bool " +
		"PageNumberFirst PageNumberLast NumberOfPagesMin NumberOfPagesMax NumberOfPagesMul " +
		"unk_a unk_b unk_c unk_d unk_e CoverID BackSize Sheets:ref",
	7: "ID HORZSIZE VERTSIZE PixelsPerInch PixelsPerInchY Width Height NumberOfPages PageNumberFirst " +
		"PageNumberLast NumberOfPagesMin NumberOfPagesMax NumberOfPagesMul CoverID BackSize Sheets:ref",
	8: "ID HORZSIZE VERTSIZE PixelsPerInch PixelsPerInchY Width Height NumberOfPages PageNumberFirst " +
		"PageNumberLast NumberOfPagesMin NumberOfPagesMax NumberOfPagesMul CoverID BackSize StyleID Sheets:ref",
	10: "ID HORZSIZE VERTSIZE PixelsPerInch PixelsPerInchY Width Height NumberOfPages PageNumberFirst " +
		"PageNumberLast NumberOfPagesMin NumberOfPagesMax NumberOfPagesMul CoverID BackSize StyleID " +
		"RequestImageEnhancement Sheets:ref",
	11: "ID HORZSIZE VERTSIZE PixelsPerInch PixelsPerInchY Width Height PageNumberFirst PageNumberLast " +
		"NumberOfPagesMin NumberOfPagesMax NumberOfPagesMul StyleID RequestImageEnhancement BackSize CoverID " +
		"ColorID CanvasFrameID PaperSurface NumberOfPages Sheets:ref",
	12: "ID HORZSIZE VERTSIZE PixelsPerInch PixelsPerInchY Width Height PageNumberFirst PageNumberLast " +
		"NumberOfPagesMin NumberOfPagesMax NumberOfPagesMul StyleID RequestImageEnhancement BackSize CoverID " +
		"ColorID CanvasFrameID FoldID PaperSurface NumberOfPages Sheets:ref",
	13: "ID HORZSIZE VERTSIZE PixelsPerInch PixelsPerInchY Width Height PageNumberFirst PageNumberLast " +
		"NumberOfPagesMin NumberOfPagesMax NumberOfPagesMul StyleID RequestImageEnhancement BackSize CoverID " +
		"ColorID CanvasFrameID FoldID PaperSize PaperSurface NumberOfPages Sheets:ref",
	14: "ID HORZSIZE VERTSIZE PixelsPerInch PixelsPerInchY Width Height PageNumberFirst PageNumberLast " +
		"NumberOfPagesMin NumberOfPagesMax NumberOfPagesMul StyleID RequestImageEnhancement BackSize PaperSize " +
		"CoverID ColorID CanvasFrameID FoldID OptionA PaperSurface NumberOfPages Sheets:ref",
}

var schemaSheet = map[int]string{
	5: "Width Height AlphaColor:color BleedLeft Thumbnail:bitmap Flags:u32 Pages:ref Layers:ref",
	6: "Width Height AlphaColor:color unk_i32 BleedLeft BleedTop BleedRight BleedBottom Thumbnail:bitmap " +
		"Flags:u32 Pages:ref Layers:ref",
	7: "Width Height AlphaColor:color unk_i32 BleedLeft BleedTop BleedRight BleedBottom Rotation " +
		"Thumbnail:bitmap Flags:u32 Pages:ref Layers:ref",
	8: "Width Height PixelFormat AlphaColor:color BleedLeft BleedTop BleedRight BleedBottom Rotation " +
		"Thumbnail:bitmap Flags:u32 Pages:ref Layers:ref",
	10: "Width Height PixelFormat AlphaColor:color BleedLeft BleedTop BleedRight BleedBottom Rotation " +
		"QuantityRequested ImageFillFlag PrintAspectRatioPAR Thumbnail:bitmap Flags:u32 Pages:ref Layers:ref",
	14: "Width Height PixelsPerInch PixelFormat AlphaColor:color BleedLeft BleedTop BleedRight BleedBottom " +
		"Rotation QuantityRequested ImageFillFlag PrintAspectRatioPAR Thumbnail:bitmap Flags:u32 Pages:ref " +
		"Layers:ref",
}

var schemaPage = map[int]string{
	5: "Number Left Top Right Bottom Category Flags:u32",
	7: "Number Left Top Right Bottom Rotation PageNumberPosition PageNumberAlignment PageNumberFormat:str " +
		"Font:font Category Flags:u32",
	8: "Number Left Top Right Bottom MarginLeft MarginTop MarginRight MarginBottom Rotation " +
		"PageNumberPosition PageNumberAlignment PageNumberFormat:str Font:font Category Flags:u32",
}

var schemaLayer = map[int]string{
	5: "Name:str Left Top Right Bottom Rotation AlphaColor:color Transparency RenderOperation Bitmap:bitmap " +
		"Flags:flags Modified:bool",
	7: "Name:str Left Top Right Bottom Width Height Rotation AlphaColor:color Transparency RenderOperation " +
		"Bitmap:bitmap Flags:flags Modified:bool",
	9: "Name:str Left Top Right Bottom Width Height Rotation AlphaColor:color Transparency RenderOperation " +
		"Bitmap:bitmap Flags:flags Shadow:ref Modified:bool",
}

var schemaSubclass = map[Class]map[int]string{
	4: {5: "FrameRef:ref Mask:ref Border Trim:rect FrameAutoRotate:bool FrameRotation ImageFillFlag Red Green " +
		"Blue Contrast Saturation Monocrome:bool Negative:bool LowResInfo TrimInfo:bool",
		10: "FrameRef:ref Mask:ref Border Trim:rect FrameAutoRotate:bool FrameRotation ImageFillFlag Red Green " +
			"Blue Contrast Saturation Monocrome:bool Negative:bool RequestImageEnhancement LowResInfo " +
			"TrimInfo:bool"},
	5: {5: "MarginLeft MarginTop MarginRight MarginBottom Alignment Data:bytes unk_rotation Transparent:bool",
		9: "MarginLeft MarginTop MarginRight MarginBottom Alignment Data:bytes unk_rotation Transparent:bool " +
			"PageCount"},
	6: {5: "Angle AlphaBackground:color BandWidth Barcode:i16 Checksum:bool AlphaColorBar:color LineWidth " +
		"Ratio:f64 Slope:i16 Space:point Transparent:bool Value:str"},
	11: {5: "Image:ref"},
	16: {5: "Brush:bitmap"},
	18: {5: ""},
	20: {5: "BitmapMargins:rect"},
}

var schemaOther = map[Class]map[int]string{
	10: {0: "FileType Data:bytes"},
	12: {0: "FileName:str FileType Stream:ref Width Height"},
	14: {0: "Name:str FileType Stream:bytes"},
	19: {0: "AlphaColor:color Angle Distance Radius Transparency Visible:bool"},
}

type fieldSpec struct{ name, typ string }

var schemaCache = map[string][]fieldSpec{}

func parseSchema(s string) []fieldSpec {
	if fs, ok := schemaCache[s]; ok {
		return fs
	}
	var out []fieldSpec
	for _, tok := range strings.Fields(s) {
		name, typ, _ := strings.Cut(tok, ":")
		if typ == "" {
			typ = "i32"
		}
		out = append(out, fieldSpec{name, typ})
	}
	schemaCache[s] = out
	return out
}

func init() {
	// warm the cache so concurrent Opens only read it
	for _, m := range []map[int]string{schemaAlbum, schemaSheet, schemaPage, schemaLayer} {
		for _, s := range m {
			parseSchema(s)
		}
	}
	for _, mm := range []map[Class]map[int]string{schemaSubclass, schemaOther} {
		for _, m := range mm {
			for _, s := range m {
				parseSchema(s)
			}
		}
	}
}

func pick(schemas map[int]string, ver int) string {
	best, bestOK, minK := 0, false, math.MaxInt
	for k := range schemas {
		if k <= ver && (!bestOK || k > best) {
			best, bestOK = k, true
		}
		if k < minK {
			minK = k
		}
	}
	if bestOK {
		return schemas[best]
	}
	return schemas[minK]
}

// ----------------------------------------------------------------------------- values

// Color is a 32-bit colour value as stored (Delphi TColor / TAlphaColor,
// ARGB for AlphaColor fields). It prints as "0xAARRGGBB".
type Color uint32

func (c Color) String() string { return fmt.Sprintf("0x%08X", uint32(c)) }

// Bool is a 1-byte Delphi Boolean, kept as the raw byte.
type Bool uint8

// Rect is a Delphi TRect: Left, Top, Right, Bottom.
type Rect [4]int32

// Point is a Delphi TPoint.
type Point [2]int32

// IsZero reports an all-zero rect.
func (r Rect) IsZero() bool { return r == Rect{} }

// Font is a serialized TFont (Page records).
type Font struct {
	FontVersion, Charset int32
	Color                uint32
	Size                 int32 // points
	Name                 string
	Orientation, Pitch   int32
	Style                int32
}

// Field is one decoded field. Value is one of: int32, uint32 (u32/ref/flags),
// Color, int16, Bool, float64, string, Blob ("bytes"), Rect, Point, Font,
// Bitmap, []uint32 (list Items).
type Field struct {
	Name  string
	Value any
}

// Fields is an ordered list of decoded fields, in file order.
type Fields []Field

// Get returns a field value.
func (fs Fields) Get(name string) (any, bool) {
	for _, f := range fs {
		if f.Name == name {
			return f.Value, true
		}
	}
	return nil, false
}

// Has reports whether a field was decoded.
func (fs Fields) Has(name string) bool { _, ok := fs.Get(name); return ok }

// Int returns an integer field as int64 (0 if absent).
func (fs Fields) Int(name string) int64 {
	v, _ := fs.Get(name)
	switch x := v.(type) {
	case int32:
		return int64(x)
	case uint32:
		return int64(x)
	case Color:
		return int64(x)
	case int16:
		return int64(x)
	case Bool:
		return int64(x)
	}
	return 0
}

// I32 returns an integer field as int32.
func (fs Fields) I32(name string) int32 { return int32(fs.Int(name)) }

// U32 returns an integer field as uint32.
func (fs Fields) U32(name string) uint32 { return uint32(fs.Int(name)) }

// Bool returns a boolean field (non-zero byte).
func (fs Fields) Bool(name string) bool { return fs.Int(name) != 0 }

// Str returns a string field.
func (fs Fields) Str(name string) string { v, _ := fs.Get(name); s, _ := v.(string); return s }

// Rect returns a rect field.
func (fs Fields) Rect(name string) Rect { v, _ := fs.Get(name); r, _ := v.(Rect); return r }

// Blob returns a "bytes" field.
func (fs Fields) Blob(name string) Blob { v, _ := fs.Get(name); b, _ := v.(Blob); return b }

// Bitmap returns a bitmap field.
func (fs Fields) Bitmap(name string) Bitmap { v, _ := fs.Get(name); b, _ := v.(Bitmap); return b }

func (fs *Fields) set(name string, v any) {
	for i := range *fs {
		if (*fs)[i].Name == name {
			(*fs)[i].Value = v
			return
		}
	}
	*fs = append(*fs, Field{name, v})
}

// ----------------------------------------------------------------------------- reader

type shortError struct{ msg string }

func (e *shortError) Error() string { return e.msg }

func short(format string, a ...any) error { return &shortError{fmt.Sprintf(format, a...)} }

// recReader is a bounded little-endian reader over [start,end) of an io.ReaderAt.
// Blobs are skipped without being read.
type recReader struct {
	r      io.ReaderAt
	p, end int64
	buf    []byte
	bufOff int64
	ioErr  error
}

func (rd *recReader) need(n int64) error {
	if n < 0 || rd.p+n > rd.end {
		return short("read of %d bytes at 0x%x passes end 0x%x", n, rd.p, rd.end)
	}
	return nil
}

// window returns n bytes at p without advancing (n bytes must be within end).
func (rd *recReader) window(p, n int64) ([]byte, error) {
	if p >= rd.bufOff && p+n <= rd.bufOff+int64(len(rd.buf)) {
		return rd.buf[p-rd.bufOff : p-rd.bufOff+n], nil
	}
	m := n
	if m < 8192 {
		m = 8192
	}
	if p+m > rd.end {
		m = rd.end - p
	}
	b := make([]byte, m)
	k, err := rd.r.ReadAt(b, p)
	if int64(k) < n {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		rd.ioErr = err
		return nil, short("I/O error at 0x%x: %v", p, err)
	}
	rd.buf, rd.bufOff = b[:k], p
	return rd.buf[:n], nil
}

func (rd *recReader) bytes(n int64) ([]byte, error) {
	if err := rd.need(n); err != nil {
		return nil, err
	}
	b, err := rd.window(rd.p, n)
	if err != nil {
		return nil, err
	}
	rd.p += n
	return b, nil
}

func (rd *recReader) i32() (int32, error) {
	b, err := rd.bytes(4)
	if err != nil {
		return 0, err
	}
	return int32(binary.LittleEndian.Uint32(b)), nil
}

func (rd *recReader) u32() (uint32, error) {
	b, err := rd.bytes(4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(b), nil
}

func (rd *recReader) blob() (Blob, error) {
	n, err := rd.i32()
	if err != nil {
		return Blob{}, err
	}
	if n < 0 {
		return Blob{}, short("negative length %d at 0x%x", n, rd.p-4)
	}
	if err := rd.need(int64(n)); err != nil {
		return Blob{}, err
	}
	off := rd.p
	rd.p += int64(n)
	return Blob{Offset: off, Length: int64(n)}, nil
}

func (rd *recReader) str() (string, error) {
	b, err := rd.blob()
	if err != nil {
		return "", err
	}
	if b.Length > 1<<20 {
		return "", short("string too long (%d) at 0x%x", b.Length, b.Offset-4)
	}
	raw, err := rd.window(b.Offset, b.Length)
	if err != nil {
		return "", err
	}
	return DecodeCP1252(raw), nil
}

func (rd *recReader) read(typ string) (any, error) {
	switch typ {
	case "i32":
		return rd.i32()
	case "u32", "ref", "flags":
		return rd.u32()
	case "color":
		v, err := rd.u32()
		return Color(v), err
	case "i16":
		b, err := rd.bytes(2)
		if err != nil {
			return nil, err
		}
		return int16(binary.LittleEndian.Uint16(b)), nil
	case "bool":
		b, err := rd.bytes(1)
		if err != nil {
			return nil, err
		}
		return Bool(b[0]), nil
	case "f64":
		b, err := rd.bytes(8)
		if err != nil {
			return nil, err
		}
		return math.Float64frombits(binary.LittleEndian.Uint64(b)), nil
	case "str":
		return rd.str()
	case "bytes":
		return rd.blob()
	case "rect":
		b, err := rd.bytes(16)
		if err != nil {
			return nil, err
		}
		var r Rect
		for i := range r {
			r[i] = int32(binary.LittleEndian.Uint32(b[4*i:]))
		}
		return r, nil
	case "point":
		b, err := rd.bytes(8)
		if err != nil {
			return nil, err
		}
		return Point{int32(binary.LittleEndian.Uint32(b)), int32(binary.LittleEndian.Uint32(b[4:]))}, nil
	case "font":
		b, err := rd.bytes(16)
		if err != nil {
			return nil, err
		}
		var f Font
		f.FontVersion = int32(binary.LittleEndian.Uint32(b))
		f.Charset = int32(binary.LittleEndian.Uint32(b[4:]))
		f.Color = binary.LittleEndian.Uint32(b[8:])
		f.Size = int32(binary.LittleEndian.Uint32(b[12:]))
		if f.Name, err = rd.str(); err != nil {
			return nil, err
		}
		b, err = rd.bytes(12)
		if err != nil {
			return nil, err
		}
		f.Orientation = int32(binary.LittleEndian.Uint32(b))
		f.Pitch = int32(binary.LittleEndian.Uint32(b[4:]))
		f.Style = int32(binary.LittleEndian.Uint32(b[8:]))
		return f, nil
	case "bitmap":
		fmtv, err := rd.u32()
		if err != nil {
			return nil, err
		}
		size, err := rd.i32()
		if err != nil {
			return nil, err
		}
		if size < 0 {
			return nil, short("negative bitmap size at 0x%x", rd.p-4)
		}
		if err := rd.need(int64(size)); err != nil {
			return nil, err
		}
		off := rd.p
		rd.p += int64(size)
		return bitmapInfo(rd.r, fmtv, off, int64(size)), nil
	}
	panic("pha: unknown field type " + typ)
}

func (rd *recReader) schema(spec string, out *Fields) error {
	for _, fs := range parseSchema(spec) {
		v, err := rd.read(fs.typ)
		if err != nil {
			return err
		}
		*out = append(*out, Field{fs.name, v})
	}
	return nil
}

// ----------------------------------------------------------------------------- objects

// Object is one decoded record. Fields holds every decoded field in file
// order (names as in file-format.md / pha_dump.py, unk_* included); exactly
// one of the typed pointers is set according to the class (none for unknown
// classes or when decoding failed before the typed fields).
type Object struct {
	Record      *Record
	Fields      Fields
	DecodeError string // non-empty when the record could not be fully decoded
	Consumed    int64  // payload bytes consumed by the decoded fields
	// TailNonZero is the length of the leftover bytes (within the first 64 KiB
	// after the decoded fields) up to the last non-zero byte; TailHex is the hex
	// of its first 128 bytes. Both are zero/empty when the leftover is all zero.
	TailNonZero int
	TailHex     string
	// TailOffset/TailLength locate all leftover bytes after the decoded fields.
	TailOffset, TailLength int64

	Album     *Album
	Sheet     *Sheet
	Page      *Page
	List      []uint32 // SheetList/PageList/LayerList items
	Layer     *Layer
	ImageData *ImageData
	Frame     *Frame
	Mask      *FrameBoxMask
	Shadow    *LayerShadow
}

// ID is the object number.
func (o *Object) ID() uint32 { return o.Record.ID }

// Class is the class id.
func (o *Object) Class() Class { return o.Record.Class }

// Version is the record's serialization version.
func (o *Object) Version() uint16 { return o.Record.Version }

func decodeObject(r io.ReaderAt, rec *Record) *Object {
	o := &Object{Record: rec}
	rd := &recReader{r: r, p: rec.Body(), end: rec.End()}
	err := decodeFields(rd, rec, o)
	if err != nil {
		o.DecodeError = err.Error()
	}
	o.Consumed = rd.p - rec.Body()
	left := rec.End() - rd.p
	o.TailOffset, o.TailLength = rd.p, left
	if left > 0 {
		n := left
		if n > 65536 {
			n = 65536
		}
		win := make([]byte, n)
		if k, _ := r.ReadAt(win, rd.p); int64(k) == n {
			nz := len(win)
			for nz > 0 && win[nz-1] == 0 {
				nz--
			}
			if nz > 0 {
				o.TailNonZero = nz
				m := nz
				if m > 128 {
					m = 128
				}
				o.TailHex = hex.EncodeToString(win[:m])
			}
		}
	}
	o.buildTyped(r)
	return o
}

func decodeFields(rd *recReader, rec *Record, o *Object) error {
	c, v := rec.Class, int(rec.Version)
	switch {
	case c == ClassAlbum:
		return rd.schema(pick(schemaAlbum, v), &o.Fields)
	case c == ClassSheet:
		return rd.schema(pick(schemaSheet, v), &o.Fields)
	case c == ClassPage:
		return rd.schema(pick(schemaPage, v), &o.Fields)
	case c.IsList():
		cnt, err := rd.u32()
		if err != nil {
			return err
		}
		if int64(cnt) > (int64(rec.Size)-4)/4 {
			return short("list count %d too large", cnt)
		}
		b, err := rd.bytes(4 * int64(cnt))
		if err != nil {
			return err
		}
		items := make([]uint32, cnt)
		for i := range items {
			items[i] = binary.LittleEndian.Uint32(b[4*i:])
		}
		o.Fields = append(o.Fields, Field{"Count", cnt}, Field{"Items", items})
		return nil
	case c.IsLayer():
		if err := rd.schema(pick(schemaLayer, v), &o.Fields); err != nil {
			return err
		}
		if sub, ok := schemaSubclass[c]; ok {
			return rd.schema(pick(sub, v), &o.Fields)
		}
		if c == ClassGradientBox && v >= 13 {
			// TGradientBox, current writer (code only, no sample): Count, (Position, AlphaColor)*, Direction
			cnt, err := rd.i32()
			if err != nil {
				return err
			}
			if cnt < 0 || cnt > 1000 {
				return short("gradient count %d implausible", cnt)
			}
			o.Fields = append(o.Fields, Field{"Count", cnt})
			stops := make([]GradientStop, 0, cnt)
			for i := int32(0); i < cnt; i++ {
				pos, err := rd.i32()
				if err != nil {
					return err
				}
				col, err := rd.u32()
				if err != nil {
					return err
				}
				stops = append(stops, GradientStop{Position: pos, AlphaColor: Color(col)})
			}
			o.Fields = append(o.Fields, Field{"Stops", stops})
			dir, err := rd.i32()
			if err != nil {
				return err
			}
			o.Fields = append(o.Fields, Field{"Direction", dir})
			return nil
		}
		n := rd.end - rd.p
		if n > 256 {
			n = 256
		}
		if n > 0 {
			b, err := rd.window(rd.p, n)
			if err != nil {
				return err
			}
			o.Fields = append(o.Fields, Field{"unk_subclass_hex", hex.EncodeToString(b)})
		} else {
			o.Fields = append(o.Fields, Field{"unk_subclass_hex", ""})
		}
		rd.p = rd.end
		return nil
	default:
		if sch, ok := schemaOther[c]; ok {
			return rd.schema(pick(sch, v), &o.Fields)
		}
		n := rd.end - rd.p
		if n > 256 {
			n = 256
		}
		s := ""
		if n > 0 {
			b, err := rd.window(rd.p, n)
			if err != nil {
				return err
			}
			s = hex.EncodeToString(b)
		}
		o.Fields = append(o.Fields, Field{"unk_payload_hex", s})
		rd.p = rd.end
		return nil
	}
}
