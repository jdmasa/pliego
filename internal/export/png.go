package export

import (
	"bufio"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"io"
	"math"
)

// WritePNG writes an 8-bit RGB PNG (colour type 2, no interlace) with sRGB,
// gAMA, cHRM, pHYs and tEXt Software chunks before the image data. There is
// no iCCP chunk: PNG forbids it together with sRGB (docs/export.md §11).
func WritePNG(w io.Writer, m *RGB, o EncodeOptions) error {
	bw := bufio.NewWriterSize(w, 1<<20)
	if _, err := bw.Write([]byte("\x89PNG\r\n\x1a\n")); err != nil {
		return err
	}
	ihdr := binary.BigEndian.AppendUint32(nil, uint32(m.W))
	ihdr = binary.BigEndian.AppendUint32(ihdr, uint32(m.H))
	ihdr = append(ihdr, 8, 2, 0, 0, 0)
	writeChunk(bw, "IHDR", ihdr)
	writeChunk(bw, "sRGB", []byte{0})
	writeChunk(bw, "gAMA", binary.BigEndian.AppendUint32(nil, 45455))
	var chrm []byte
	for _, v := range []uint32{31270, 32900, 64000, 33000, 30000, 60000, 15000, 6000} {
		chrm = binary.BigEndian.AppendUint32(chrm, v)
	}
	writeChunk(bw, "cHRM", chrm)
	dpi := o.DPI
	if dpi == 0 {
		dpi = 300
	}
	ppm := uint32(math.Floor(float64(dpi)/0.0254 + 0.5))
	phys := binary.BigEndian.AppendUint32(nil, ppm)
	phys = binary.BigEndian.AppendUint32(phys, ppm)
	writeChunk(bw, "pHYs", append(phys, 1))
	sw := o.Software
	if sw == "" {
		sw = "Pliego"
	}
	writeChunk(bw, "tEXt", append([]byte("Software\x00"), sw...))

	iw := &idatWriter{w: bw, buf: make([]byte, 0, 1<<18)}
	zw, err := zlib.NewWriterLevel(iw, zlib.DefaultCompression)
	if err != nil {
		return err
	}
	if err := filterRows(zw, m); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	iw.flush()
	writeChunk(bw, "IEND", nil)
	if iw.err != nil {
		return iw.err
	}
	return bw.Flush()
}

func writeChunk(w io.Writer, typ string, data []byte) error {
	b := make([]byte, 0, len(data)+12)
	b = binary.BigEndian.AppendUint32(b, uint32(len(data)))
	b = append(b, typ...)
	b = append(b, data...)
	b = binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:]))
	_, err := w.Write(b)
	return err
}

// idatWriter splits the zlib stream into IDAT chunks.
type idatWriter struct {
	w   io.Writer
	buf []byte
	err error
}

func (iw *idatWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		room := cap(iw.buf) - len(iw.buf)
		k := min(room, len(p))
		iw.buf = append(iw.buf, p[:k]...)
		p = p[k:]
		if len(iw.buf) == cap(iw.buf) {
			iw.flush()
		}
	}
	return n, iw.err
}

func (iw *idatWriter) flush() {
	if len(iw.buf) == 0 || iw.err != nil {
		return
	}
	iw.err = writeChunk(iw.w, "IDAT", iw.buf)
	iw.buf = iw.buf[:0]
}

// filterRows writes every row with the adaptive filter of the PNG spec's
// recommendation (minimum sum of absolute differences), 3 bytes per pixel.
func filterRows(w io.Writer, m *RGB) error {
	const bpp = 3
	n := m.W * 3
	prev := make([]byte, n) // the row above the first row is zero
	var cand [5][]byte
	for i := range cand {
		cand[i] = make([]byte, n+1)
		cand[i][0] = byte(i)
	}
	for y := 0; y < m.H; y++ {
		cur := m.Pix[y*n : (y+1)*n]
		// 0 None
		copy(cand[0][1:], cur)
		// 1 Sub, 2 Up, 3 Average, 4 Paeth
		s, u, a, p := cand[1][1:], cand[2][1:], cand[3][1:], cand[4][1:]
		for i := 0; i < n; i++ {
			var left, upleft byte
			if i >= bpp {
				left, upleft = cur[i-bpp], prev[i-bpp]
			}
			up := prev[i]
			c := cur[i]
			s[i] = c - left
			u[i] = c - up
			a[i] = c - byte((int(left)+int(up))/2)
			p[i] = c - paeth(left, up, upleft)
		}
		best, bestSum := 0, math.MaxInt
		for f := 0; f < 5; f++ {
			sum := 0
			for _, v := range cand[f][1:] {
				if v < 128 {
					sum += int(v)
				} else {
					sum += 256 - int(v)
				}
				if sum >= bestSum {
					break
				}
			}
			if sum < bestSum {
				best, bestSum = f, sum
			}
		}
		if _, err := w.Write(cand[best]); err != nil {
			return err
		}
		prev = cur
	}
	return nil
}

func paeth(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	pa, pb, pc := abs(p-int(a)), abs(p-int(b)), abs(p-int(c))
	if pa <= pb && pa <= pc {
		return a
	}
	if pb <= pc {
		return b
	}
	return c
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
