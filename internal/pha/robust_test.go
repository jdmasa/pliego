package pha

import (
	"bytes"
	"encoding/binary"
	"runtime"
	"testing"
)

func rawHeader(w, h uint32) []byte {
	b := make([]byte, RawHeaderSize+16)
	copy(b, RawMagic)
	binary.LittleEndian.PutUint32(b[0x14:], w)
	binary.LittleEndian.PutUint32(b[0x18:], h)
	b[0x1C] = 5
	return b
}

// Hostile TIEBITMAPRAW sizes must not overflow into a negative index
// (verifier F2: w = h = 0xFFFFFFFF panicked inside an import worker).
func TestRawHeaderOverflow(t *testing.T) {
	sizes := []uint32{0, 1, 3, 0x7FFF, 0x10000, 0x10001, 0x7FFFFFFF, 0x80000000, 0xFFFFFFFF}
	for _, w := range sizes {
		for _, h := range sizes {
			data := rawHeader(w, h)
			func() {
				defer func() {
					if p := recover(); p != nil {
						t.Errorf("%dx%d: panic %v", w, h, p)
					}
				}()
				ParseRawHeader(data)
				DecodeRaw(data, false)
				DecodeImageBytes(data)
				bitmapInfo(bytes.NewReader(data), BitmapRaw, 0, int64(len(data)))
			}()
		}
	}
}

// A tiny TIFF claiming a huge strip must fail without allocating the claimed
// size (verifier F6: 216 bytes claiming 8192x8192 RGBA allocated 512 MB).
func TestTIFFClaimedSizeNotAllocated(t *testing.T) {
	mk := func(w, h, comp uint32) []byte {
		le := binary.LittleEndian
		b := []byte{'I', 'I', 42, 0, 8, 0, 0, 0}
		tags := [][3]uint32{{256, 4, w}, {257, 4, h}, {258, 3, 8}, {259, 3, comp}, {262, 3, 2}, {273, 4, 0}, {277, 3, 4}, {278, 4, h}, {279, 4, 4}}
		b = le.AppendUint16(b, uint16(len(tags)))
		data := uint32(8 + 2 + 12*len(tags) + 4)
		for _, tg := range tags {
			v := tg[2]
			if tg[0] == 273 {
				v = data
			}
			b = le.AppendUint16(b, uint16(tg[0]))
			b = le.AppendUint16(b, uint16(tg[1]))
			b = le.AppendUint32(b, 1)
			if tg[1] == 3 {
				b = le.AppendUint16(b, uint16(v))
				b = le.AppendUint16(b, 0)
			} else {
				b = le.AppendUint32(b, v)
			}
		}
		b = le.AppendUint32(b, 0)
		return append(b, 0x81, 0, 0x81, 0) // PackBits: two runs of 128 zero bytes
	}
	for _, comp := range []uint32{1, 5, 8, 32773} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if _, err := DecodeTIFF(mk(8192, 8192, comp)); err == nil {
			t.Errorf("compression %d: a 8192x8192 claim with 4 bytes of data must fail", comp)
		}
		runtime.ReadMemStats(&after)
		if d := after.TotalAlloc - before.TotalAlloc; d > 16<<20 {
			t.Errorf("compression %d: allocated %d MB for a %d-byte file", comp, d>>20, len(mk(1, 1, comp)))
		}
	}
	if _, err := DecodeTIFF(mk(65536, 65536, 32773)); err == nil {
		t.Error("a 4-gigapixel claim must be refused")
	}
	if got := PackBits([]byte{0x81, 7}, 1<<30); len(got) != 128 || cap(got) > 1<<10 {
		t.Errorf("PackBits len %d cap %d", len(got), cap(got))
	}
}
