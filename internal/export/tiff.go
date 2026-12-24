package export

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"sort"
)

// TIFF types.
const (
	tiffASCII     = 2
	tiffShort     = 3
	tiffLong      = 4
	tiffRational  = 5
	tiffUndefined = 7
)

type tiffEntry struct {
	tag, typ uint16
	count    uint32
	data     []byte // little-endian value bytes
}

func tiffShorts(v ...uint16) []byte {
	b := make([]byte, 0, 2*len(v))
	for _, x := range v {
		b = binary.LittleEndian.AppendUint16(b, x)
	}
	return b
}

func tiffLongs(v ...uint32) []byte {
	b := make([]byte, 0, 4*len(v))
	for _, x := range v {
		b = binary.LittleEndian.AppendUint32(b, x)
	}
	return b
}

// WriteTIFF writes a baseline little-endian, uncompressed RGB 8-8-8 TIFF with
// resolution tags (dpi, inch), Software, DateTime and the sRGB ICC profile
// (docs/export.md §11).
func WriteTIFF(w io.Writer, m *RGB, o EncodeOptions) error {
	rowBytes := m.W * 3
	total := uint64(rowBytes) * uint64(m.H)
	if total >= 1<<32-1<<20 {
		return errors.New("export: image too large for a classic TIFF")
	}
	rps := (1 << 20) / rowBytes
	if rps < 1 {
		rps = 1
	}
	if rps > m.H {
		rps = m.H
	}
	nStrips := (m.H + rps - 1) / rps
	dpi := uint32(o.DPI)
	if dpi == 0 {
		dpi = 300
	}
	sw := o.Software
	if sw == "" {
		sw = "Pliego"
	}
	dt := o.Time.Format("2006:01:02 15:04:05")

	entries := []*tiffEntry{
		{254, tiffLong, 1, tiffLongs(0)},
		{256, tiffLong, 1, tiffLongs(uint32(m.W))},
		{257, tiffLong, 1, tiffLongs(uint32(m.H))},
		{258, tiffShort, 3, tiffShorts(8, 8, 8)},
		{259, tiffShort, 1, tiffShorts(1)},
		{262, tiffShort, 1, tiffShorts(2)},
		{273, tiffLong, uint32(nStrips), nil}, // filled below
		{274, tiffShort, 1, tiffShorts(1)},
		{277, tiffShort, 1, tiffShorts(3)},
		{278, tiffLong, 1, tiffLongs(uint32(rps))},
		{279, tiffLong, uint32(nStrips), nil},
		{282, tiffRational, 1, tiffLongs(dpi, 1)},
		{283, tiffRational, 1, tiffLongs(dpi, 1)},
		{284, tiffShort, 1, tiffShorts(1)},
		{296, tiffShort, 1, tiffShorts(2)},
		{305, tiffASCII, uint32(len(sw) + 1), append([]byte(sw), 0)},
		{306, tiffASCII, 20, append([]byte(dt), 0)},
		{34675, tiffUndefined, uint32(len(SRGBProfile())), SRGBProfile()},
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].tag < entries[j].tag })
	counts := make([]uint32, nStrips)
	for i := range counts {
		rows := min(rps, m.H-i*rps)
		counts[i] = uint32(rows * rowBytes)
	}
	entries[10].data = tiffLongs(counts...) // 279 (sorted index)
	if entries[10].tag != 279 || entries[6].tag != 273 {
		return errors.New("export: TIFF tag table out of order")
	}
	entries[6].data = make([]byte, 4*nStrips) // size known now; values set below

	// Layout: header (8), IFD, out-of-line values (word aligned), pixel data.
	ifdLen := 2 + 12*len(entries) + 4
	off := 8 + ifdLen
	valueOff := make([]int, len(entries))
	for i, e := range entries {
		if len(e.data) > 4 {
			off += off & 1
			valueOff[i] = off
			off += len(e.data)
		}
	}
	off += off & 1
	pixOff := off
	offs := make([]uint32, nStrips)
	for i := range offs {
		offs[i] = uint32(pixOff + i*rps*rowBytes)
	}
	entries[6].data = tiffLongs(offs...)
	if uint64(pixOff)+total >= 1<<32 {
		return errors.New("export: image too large for a classic TIFF")
	}

	bw := bufio.NewWriterSize(w, 1<<20)
	head := []byte{'I', 'I', 42, 0, 8, 0, 0, 0}
	head = binary.LittleEndian.AppendUint16(head, uint16(len(entries)))
	for i, e := range entries {
		head = binary.LittleEndian.AppendUint16(head, e.tag)
		head = binary.LittleEndian.AppendUint16(head, e.typ)
		head = binary.LittleEndian.AppendUint32(head, e.count)
		if len(e.data) > 4 {
			head = binary.LittleEndian.AppendUint32(head, uint32(valueOff[i]))
		} else {
			v := make([]byte, 4)
			copy(v, e.data)
			head = append(head, v...)
		}
	}
	head = binary.LittleEndian.AppendUint32(head, 0) // no next IFD
	for i, e := range entries {
		if len(e.data) > 4 {
			for len(head) < valueOff[i] {
				head = append(head, 0)
			}
			head = append(head, e.data...)
		}
	}
	for len(head) < pixOff {
		head = append(head, 0)
	}
	if _, err := bw.Write(head); err != nil {
		return err
	}
	if _, err := bw.Write(m.Pix[:total]); err != nil {
		return err
	}
	return bw.Flush()
}
