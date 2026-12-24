// Package pha decodes FotoPrix FotoLibro ".PhA" project files (Delphi
// TObjectStorage, signature "AB#3aZ10"). It is a faithful Go port of the
// reference decoder docs/kb/tools/pha_dump.py; the format is specified
// in docs/kb/file-format.md (sections 16 and 17 are the latest truth).
//
// The package is pure decoding: it has no dependency on the Pliego model.
//
// Typical use:
//
//	f, err := pha.Open(path)               // walks + decodes every record, then closes the file
//	book, err := f.Book(pha.ReleaseCurrent) // spreads -> pages + z-ordered elements
//	data, err := f.ReadBlob(img.Data)       // original photo bytes (re-opens read-only)
//	im, err := f.DecodeBitmap(layer.Bitmap) // cached render -> image.Image
//
// Files are only ever opened with os.Open (read-only) and are never held open
// after a call returns.
package pha

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"time"
)

// Magic is the 8-byte signature of a .PhA file.
const Magic = "AB#3aZ10"

// PreambleSize is the size of the file preamble; the first record header follows it.
const PreambleSize = 0x14

// HeaderSize is the size of a record header.
const HeaderSize = 16

// Class is a TObjectStorage class id.
type Class uint16

// Class ids (file-format.md section 4).
const (
	ClassNone           Class = 0
	ClassAlbum          Class = 1
	ClassSheet          Class = 2
	ClassPage           Class = 3
	ClassFrameBox       Class = 4
	ClassRTFBox         Class = 5
	ClassBarCodeBox     Class = 6
	ClassSheetList      Class = 7
	ClassPageList       Class = 8
	ClassLayerList      Class = 9
	ClassImageData      Class = 10
	ClassImageBox       Class = 11
	ClassFrame          Class = 12
	ClassFrameBoxMask   Class = 14
	ClassGradientBox    Class = 15
	ClassBrushBox       Class = 16
	ClassCalendarBox    Class = 18
	ClassLayerShadow    Class = 19
	ClassProductMaskBox Class = 20
)

var classNames = map[Class]string{
	0: "none", 1: "Album", 2: "Sheet", 3: "Page", 4: "FrameBox", 5: "RTFBox", 6: "BarCodeBox",
	7: "SheetList", 8: "PageList", 9: "LayerList", 10: "ImageData", 11: "ImageBox", 12: "Frame",
	14: "FrameBoxMask", 15: "GradientBox", 16: "BrushBox", 18: "CalendarBox", 19: "LayerShadow",
	20: "ProductMaskBox",
}

// String returns the class name ("FrameBox"), or "" for an unknown id.
func (c Class) String() string { return classNames[c] }

// IsList reports whether c is one of the id-list classes (7, 8, 9).
func (c Class) IsList() bool { return c == ClassSheetList || c == ClassPageList || c == ClassLayerList }

// IsLayer reports whether c is a layer class (4, 5, 6, 11, 15, 16, 18, 20).
func (c Class) IsLayer() bool {
	switch c {
	case ClassFrameBox, ClassRTFBox, ClassBarCodeBox, ClassImageBox, ClassGradientBox, ClassBrushBox,
		ClassCalendarBox, ClassProductMaskBox:
		return true
	}
	return false
}

// Record is one record header of the object chain.
type Record struct {
	Index   int    // position in the chain
	Offset  int64  // file offset of the 16-byte header
	ID      uint32 // ObjectNumber (0 = free extent)
	Release uint32 // ReleaseNumber
	Class   Class
	Version uint16
	Size    uint32 // bytes after the header (payload + padding)
}

// Body is the file offset of the payload.
func (r *Record) Body() int64 { return r.Offset + HeaderSize }

// End is the file offset just past the record.
func (r *Record) End() int64 { return r.Offset + HeaderSize + int64(r.Size) }

// Kind is "free" (id=rel=class=0), "tomb" (class 0), "live" (release 1) or "relN".
func (r *Record) Kind() string {
	switch {
	case r.ID == 0 && r.Release == 0 && r.Class == 0:
		return "free"
	case r.Class == 0:
		return "tomb"
	case r.Release == 1:
		return "live"
	}
	return "rel" + strconv.FormatUint(uint64(r.Release), 10)
}

// IsFree reports a free extent.
func (r *Record) IsFree() bool { return r.ID == 0 && r.Release == 0 && r.Class == 0 }

// IsTombstone reports a deletion marker (id != 0, class 0).
func (r *Record) IsTombstone() bool { return !r.IsFree() && r.Class == 0 }

// File is a decoded .PhA file. All non-free records (every release) are
// decoded by Open; the file itself is closed when Open returns. Blob bytes
// are read on demand with ReadBlob / BlobReader / DecodeBitmap, which re-open
// the file read-only for the duration of the call.
type File struct {
	Path        string
	Size        int64
	FileVersion uint32 // preamble +0x08
	Unk0C       uint32 // preamble +0x0C
	Unk10       uint32 // preamble +0x10 (FReleaseNumbersAssigned: the "current" release limit)
	Records     []Record
	Paged       bool   // every record ends on a 4096-byte boundary
	MaxRelease  uint32 // highest ReleaseNumber present
	Problems    []string

	objects map[int]*Object      // by record index (non-free, non-tombstone)
	byID    map[uint32][]*Record // non-free records per id, sorted by release (stable)
	idOrder []uint32             // ids in order of first appearance
	src     source
}

// source gives temporary read access to the file bytes.
type source interface {
	open() (io.ReaderAt, func() error, error)
}

type pathSource struct {
	path    string
	size    int64
	modTime time.Time
}

// ErrChanged is returned when the file changed on disk after Open.
var ErrChanged = errors.New("pha: file changed on disk since it was opened")

func (s pathSource) open() (io.ReaderAt, func() error, error) {
	f, err := os.Open(s.path)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	if st.Size() != s.size || !st.ModTime().Equal(s.modTime) {
		f.Close()
		return nil, nil, ErrChanged
	}
	return f, f.Close, nil
}

type readerAtSource struct{ r io.ReaderAt }

func (s readerAtSource) open() (io.ReaderAt, func() error, error) {
	return s.r, func() error { return nil }, nil
}

// Open reads and decodes the .PhA file at path (read-only). The file is
// closed before Open returns.
func Open(path string) (*File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	pf, err := parse(f, st.Size())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	pf.Path = path
	pf.src = pathSource{path: path, size: st.Size(), modTime: st.ModTime()}
	return pf, nil
}

// OpenReaderAt decodes a .PhA held in r (size bytes). r must stay readable
// for blob access.
func OpenReaderAt(r io.ReaderAt, size int64) (*File, error) {
	pf, err := parse(r, size)
	if err != nil {
		return nil, err
	}
	pf.src = readerAtSource{r}
	return pf, nil
}

// ErrNotPhA is returned when the signature is not "AB#3aZ10".
var ErrNotPhA = errors.New("not a FotoLibro .PhA file")

func parse(r io.ReaderAt, size int64) (*File, error) {
	if size < PreambleSize {
		return nil, errors.New("file too small")
	}
	var pre [PreambleSize]byte
	if _, err := r.ReadAt(pre[:], 0); err != nil {
		return nil, err
	}
	if string(pre[:8]) != Magic {
		return nil, fmt.Errorf("%w: bad magic %q (expected AB#3aZ10)", ErrNotPhA, pre[:8])
	}
	f := &File{
		Size:        size,
		FileVersion: binary.LittleEndian.Uint32(pre[8:]),
		Unk0C:       binary.LittleEndian.Uint32(pre[12:]),
		Unk10:       binary.LittleEndian.Uint32(pre[16:]),
		objects:     map[int]*Object{},
		byID:        map[uint32][]*Record{},
	}
	if err := f.walk(r); err != nil {
		return nil, err
	}
	for i := range f.Records {
		rec := &f.Records[i]
		if rec.IsFree() {
			continue
		}
		if _, ok := f.byID[rec.ID]; !ok {
			f.idOrder = append(f.idOrder, rec.ID)
		}
		f.byID[rec.ID] = append(f.byID[rec.ID], rec)
		if rec.Release > f.MaxRelease {
			f.MaxRelease = rec.Release
		}
	}
	for _, l := range f.byID {
		sort.SliceStable(l, func(i, j int) bool { return l[i].Release < l[j].Release })
	}
	// free records count for max_release too (they have release 0, so no effect)
	f.Paged = len(f.Records) > 0
	for i := range f.Records {
		if f.Records[i].End()%4096 != 0 {
			f.Paged = false
			break
		}
	}
	for i := range f.Records {
		rec := &f.Records[i]
		if rec.IsFree() || rec.IsTombstone() {
			continue
		}
		f.objects[i] = decodeObject(r, rec)
	}
	return f, nil
}

func (f *File) walk(r io.ReaderAt) error {
	off, n := int64(PreambleSize), f.Size
	var h [HeaderSize]byte
	for off+HeaderSize <= n {
		if _, err := r.ReadAt(h[:], off); err != nil {
			return err
		}
		rid := binary.LittleEndian.Uint32(h[0:])
		rel := binary.LittleEndian.Uint32(h[4:])
		cv := binary.LittleEndian.Uint32(h[8:])
		sz := binary.LittleEndian.Uint32(h[12:])
		if off+HeaderSize+int64(sz) > n {
			f.Problems = append(f.Problems, fmt.Sprintf("record at 0x%x size 0x%x runs past EOF 0x%x", off, sz, n))
			break
		}
		f.Records = append(f.Records, Record{Index: len(f.Records), Offset: off, ID: rid, Release: rel,
			Class: Class(cv & 0xFFFF), Version: uint16(cv >> 16), Size: sz})
		off += HeaderSize + int64(sz)
	}
	if off != n && len(f.Problems) == 0 {
		f.Problems = append(f.Problems, fmt.Sprintf("chain ends at 0x%x but file size is 0x%x", off, n))
	}
	return nil
}

// Object returns the decoded object of a record (nil for free extents and tombstones).
func (f *File) Object(r *Record) *Object {
	if r == nil {
		return nil
	}
	return f.objects[r.Index]
}

// Releases returns every non-free record with this object id, sorted by release.
func (f *File) Releases(id uint32) []*Record { return f.byID[id] }

// IDs returns all object ids (non-free) in order of first appearance in the file.
func (f *File) IDs() []uint32 { return append([]uint32(nil), f.idOrder...) }

// ------------------------------------------------------------------ releases

// ReleaseMode selects which copy of each object a view uses.
type ReleaseMode int

const (
	// Current: highest ReleaseNumber <= preamble +0x10 (all releases when it is 0).
	// This is what FotoLibro shows (file-format.md section 11).
	Current ReleaseMode = iota
	// Max: highest release present.
	Max
	// Base: release 1 only (the OLDEST copy).
	Base
	// Number: highest release <= N.
	Number
)

// Release is a release view selector.
type Release struct {
	Mode ReleaseMode
	N    uint32 // for Number
}

// Predefined release views.
var (
	ReleaseCurrent = Release{Mode: Current}
	ReleaseMax     = Release{Mode: Max}
	ReleaseBase    = Release{Mode: Base}
)

// ParseRelease parses "current", "max", "base" or a number.
func ParseRelease(s string) (Release, error) {
	switch s {
	case "", "current":
		return ReleaseCurrent, nil
	case "max":
		return ReleaseMax, nil
	case "base":
		return ReleaseBase, nil
	}
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return Release{}, fmt.Errorf("release must be current, base, max or a number, not %q", s)
	}
	return Release{Mode: Number, N: uint32(n)}, nil
}

func (r Release) String() string {
	switch r.Mode {
	case Max:
		return "max"
	case Base:
		return "base"
	case Number:
		return strconv.FormatUint(uint64(r.N), 10)
	}
	return "current"
}

// ReleaseLimit returns the release limit of a view (as pha_dump release_limit).
func (f *File) ReleaseLimit(r Release) uint32 {
	switch r.Mode {
	case Current:
		if f.Unk10 >= 1 {
			return f.Unk10
		}
		return f.MaxRelease
	case Max:
		return f.MaxRelease
	case Base:
		return 1
	}
	return r.N
}

// ViewLabel describes a view as pha_dump does ("current (highest release <= 17)").
func (f *File) ViewLabel(r Release) string {
	if r.Mode == Current {
		return fmt.Sprintf("current (highest release <= %d)", f.ReleaseLimit(r))
	}
	return r.String()
}

// Select returns the record of id used by the release view, or nil when the
// object is absent or deleted (tombstone) in that view.
func (f *File) Select(r Release, id uint32) *Record {
	lst := f.byID[id]
	if len(lst) == 0 {
		return nil
	}
	var rec *Record
	switch r.Mode {
	case Base:
		for _, x := range lst {
			if x.Release == 1 {
				rec = x
				break
			}
		}
	case Max:
		rec = lst[len(lst)-1]
	default:
		lim := f.ReleaseLimit(r)
		for _, x := range lst {
			if x.Release <= lim {
				rec = x
			}
		}
	}
	if rec == nil || rec.Class == 0 {
		return nil
	}
	return rec
}

// View is the set of objects visible in one release view.
type View struct {
	File    *File
	Release Release
	objs    map[uint32]*Object
	order   []uint32
}

// View builds the object view for a release selector.
func (f *File) View(r Release) *View {
	v := &View{File: f, Release: r, objs: map[uint32]*Object{}}
	for _, id := range f.idOrder {
		if rec := f.Select(r, id); rec != nil {
			v.objs[id] = f.objects[rec.Index]
			v.order = append(v.order, id)
		}
	}
	return v
}

// Get returns the object id in the view (nil if absent, deleted, or id 0).
func (v *View) Get(id uint32) *Object { return v.objs[id] }

// IDs returns the ids in the view in order of first appearance in the file.
func (v *View) IDs() []uint32 { return append([]uint32(nil), v.order...) }

// Objects returns the view's objects in order of first appearance.
func (v *View) Objects() []*Object {
	out := make([]*Object, 0, len(v.order))
	for _, id := range v.order {
		out = append(out, v.objs[id])
	}
	return out
}

// ------------------------------------------------------------------ blobs

// Blob locates bytes inside the file.
type Blob struct {
	Offset int64 // file offset of the first byte
	Length int64
}

// ReadBlob returns the bytes of b (re-opens the file read-only).
func (f *File) ReadBlob(b Blob) ([]byte, error) {
	if b.Length == 0 {
		return nil, nil
	}
	if b.Offset < 0 || b.Length < 0 || b.Offset+b.Length > f.Size {
		return nil, fmt.Errorf("pha: blob %d+%d outside the file", b.Offset, b.Length)
	}
	r, closeFn, err := f.src.open()
	if err != nil {
		return nil, err
	}
	defer closeFn()
	buf := make([]byte, b.Length)
	if _, err := r.ReadAt(buf, b.Offset); err != nil {
		return nil, err
	}
	return buf, nil
}

// BlobReader streams the bytes of b. The caller must Close it, which closes
// the underlying file.
func (f *File) BlobReader(b Blob) (io.ReadCloser, error) {
	if b.Offset < 0 || b.Length < 0 || b.Offset+b.Length > f.Size {
		return nil, fmt.Errorf("pha: blob %d+%d outside the file", b.Offset, b.Length)
	}
	r, closeFn, err := f.src.open()
	if err != nil {
		return nil, err
	}
	return &blobReader{io.NewSectionReader(r, b.Offset, b.Length), closeFn}, nil
}

// CopyBlob writes the bytes of b to w.
func (f *File) CopyBlob(w io.Writer, b Blob) (int64, error) {
	rc, err := f.BlobReader(b)
	if err != nil {
		return 0, err
	}
	defer rc.Close()
	return io.Copy(w, rc)
}

type blobReader struct {
	*io.SectionReader
	closeFn func() error
}

func (b *blobReader) Close() error { return b.closeFn() }

// RecordBytes returns the raw bytes of a record (header included).
func (f *File) RecordBytes(r *Record) ([]byte, error) {
	return f.ReadBlob(Blob{Offset: r.Offset, Length: HeaderSize + int64(r.Size)})
}
