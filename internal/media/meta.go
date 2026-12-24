// Package media probes image files (format, upright size, EXIF orientation,
// ICC profile, alpha) and makes upright, browser-decodable derivatives.
package media

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"io"
	"os"
	"sort"
	"strings"
	"time"
)

// Formats.
const (
	FormatJPEG    = "jpeg"
	FormatPNG     = "png"
	FormatGIF     = "gif"
	FormatWebP    = "webp"
	FormatTIFF    = "tiff"
	FormatBMP     = "bmp"
	FormatHEIC    = "heic"
	FormatAVIF    = "avif"
	FormatUnknown = "unknown"
)

// Sniff detects an image format from the first bytes of a file.
func Sniff(head []byte) string {
	switch {
	case len(head) >= 3 && head[0] == 0xFF && head[1] == 0xD8 && head[2] == 0xFF:
		return FormatJPEG
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")):
		return FormatPNG
	case bytes.HasPrefix(head, []byte("GIF87a")), bytes.HasPrefix(head, []byte("GIF89a")):
		return FormatGIF
	case len(head) >= 12 && string(head[0:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		return FormatWebP
	case bytes.HasPrefix(head, []byte("II*\x00")), bytes.HasPrefix(head, []byte("MM\x00*")):
		return FormatTIFF
	case bytes.HasPrefix(head, []byte("BM")) && len(head) >= 14:
		return FormatBMP
	case len(head) >= 12 && string(head[4:8]) == "ftyp":
		brand := string(head[8:12])
		switch brand {
		case "avif", "avis":
			return FormatAVIF
		case "heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1":
			return FormatHEIC
		}
	}
	return FormatUnknown
}

// meta is what a metadata scan finds besides the pixel size.
type meta struct {
	orientation int
	icc         []byte
	alpha       bool
	cmyk        bool
	taken       string // EXIF shot date, "2006-01-02T15:04:05" or ""
}

// scanMeta reads orientation, ICC profile, alpha and CMYK flags.
func scanMeta(path, format string) meta {
	m := meta{orientation: 1}
	f, err := os.Open(path)
	if err != nil {
		return m
	}
	defer f.Close()
	switch format {
	case FormatJPEG:
		scanJPEG(f, &m)
	case FormatPNG:
		scanPNG(f, &m)
	case FormatWebP:
		scanWebP(f, &m)
	case FormatTIFF:
		t := readTIFF(f, 0)
		m.orientation = t.orientation
		m.taken = t.shotDate()
		m.icc = t.icc
		m.alpha = t.extraSamples
		m.cmyk = t.photometric == 5
	case FormatGIF:
		scanGIF(f, &m)
	}
	if m.orientation < 1 || m.orientation > 8 {
		m.orientation = 1
	}
	return m
}

func scanJPEG(r io.Reader, m *meta) {
	br := bufio.NewReader(r)
	var soi [2]byte
	if _, err := io.ReadFull(br, soi[:]); err != nil {
		return
	}
	icc := map[int][]byte{}
	for {
		b, err := br.ReadByte()
		if err != nil {
			break
		}
		if b != 0xFF {
			continue
		}
		marker, err := br.ReadByte()
		for err == nil && marker == 0xFF {
			marker, err = br.ReadByte()
		}
		if err != nil {
			break
		}
		if marker == 0xD8 || (marker >= 0xD0 && marker <= 0xD7) || marker == 0x01 {
			continue
		}
		if marker == 0xD9 || marker == 0xDA { // EOI, SOS: no more metadata
			break
		}
		var lb [2]byte
		if _, err := io.ReadFull(br, lb[:]); err != nil {
			break
		}
		n := int(binary.BigEndian.Uint16(lb[:])) - 2
		if n < 0 {
			break
		}
		seg := make([]byte, n)
		if _, err := io.ReadFull(br, seg); err != nil {
			break
		}
		switch {
		case marker == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")):
			t := readTIFF(bytes.NewReader(seg[6:]), 0)
			m.orientation = t.orientation
			m.taken = t.shotDate()
		case marker == 0xE2 && bytes.HasPrefix(seg, []byte("ICC_PROFILE\x00")) && len(seg) > 14:
			icc[int(seg[12])] = seg[14:]
		case marker == 0xC0 || marker == 0xC1 || marker == 0xC2:
			if len(seg) >= 6 && seg[5] == 4 {
				m.cmyk = true
			}
		}
	}
	if len(icc) > 0 {
		keys := make([]int, 0, len(icc))
		for k := range icc {
			keys = append(keys, k)
		}
		sort.Ints(keys)
		for _, k := range keys {
			m.icc = append(m.icc, icc[k]...)
		}
	}
}

func scanPNG(r io.Reader, m *meta) {
	br := bufio.NewReader(r)
	if _, err := br.Discard(8); err != nil {
		return
	}
	for {
		var hdr [8]byte
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			return
		}
		n := int(binary.BigEndian.Uint32(hdr[:4]))
		typ := string(hdr[4:8])
		if typ == "IDAT" || typ == "IEND" || n < 0 || n > 64<<20 {
			return
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(br, data); err != nil {
			return
		}
		br.Discard(4) // CRC
		switch typ {
		case "IHDR":
			if len(data) >= 10 && (data[9] == 4 || data[9] == 6) {
				m.alpha = true
			}
		case "tRNS":
			m.alpha = true
		case "iCCP":
			if i := bytes.IndexByte(data, 0); i >= 0 && i+2 <= len(data) {
				if zr, err := zlib.NewReader(bytes.NewReader(data[i+2:])); err == nil {
					m.icc, _ = io.ReadAll(io.LimitReader(zr, 16<<20))
				}
			}
		case "eXIf":
			t := readTIFF(bytes.NewReader(data), 0)
			m.orientation = t.orientation
			m.taken = t.shotDate()
		}
	}
}

func scanWebP(r io.Reader, m *meta) {
	br := bufio.NewReader(r)
	if _, err := br.Discard(12); err != nil {
		return
	}
	for {
		var hdr [8]byte
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			return
		}
		typ := string(hdr[:4])
		n := int(binary.LittleEndian.Uint32(hdr[4:]))
		if n < 0 || n > 64<<20 {
			return
		}
		pad := n & 1
		switch typ {
		case "VP8X", "ICCP", "EXIF", "VP8L", "ALPH":
			data := make([]byte, n)
			if _, err := io.ReadFull(br, data); err != nil {
				return
			}
			br.Discard(pad)
			switch typ {
			case "VP8X":
				if len(data) > 0 && data[0]&0x10 != 0 {
					m.alpha = true
				}
			case "ALPH":
				m.alpha = true
			case "VP8L":
				if len(data) >= 5 && data[4]&0x10 != 0 {
					m.alpha = true
				}
			case "ICCP":
				m.icc = data
			case "EXIF":
				d := bytes.TrimPrefix(data, []byte("Exif\x00\x00"))
				t := readTIFF(bytes.NewReader(d), 0)
				m.orientation = t.orientation
			}
		default:
			if _, err := br.Discard(n + pad); err != nil {
				return
			}
		}
	}
}

func scanGIF(r io.Reader, m *meta) {
	data, _ := io.ReadAll(io.LimitReader(r, 4<<20))
	for i := 0; i+4 < len(data); i++ {
		if data[i] == 0x21 && data[i+1] == 0xF9 && data[i+2] == 0x04 && data[i+3]&1 != 0 {
			m.alpha = true
			return
		}
	}
}

// tiffInfo holds the IFD0 tags Pliego cares about.
type tiffInfo struct {
	orientation  int
	icc          []byte
	extraSamples bool
	photometric  int
	taken        string // DateTimeOriginal (or DateTimeDigitized), "2006-01-02T15:04:05", "" if none
	dateTime     string // IFD0 DateTime, same form
}

// shotDate is the best "when was it shot" the EXIF block gives ("" if none).
func (t tiffInfo) shotDate() string {
	if t.taken != "" {
		return t.taken
	}
	return t.dateTime
}

// exifDate reads an ASCII EXIF date "2006:01:02 15:04:05" as "2006-01-02T15:04:05" (camera local time,
// no zone). Empty when missing or malformed (cameras write "0000:00:00 00:00:00" when unset).
func exifDate(r io.ReaderAt, base int64, bo binary.ByteOrder, typ uint16, count uint32, val []byte) string {
	if typ != 2 || count < 19 || count > 64 {
		return ""
	}
	buf := make([]byte, count)
	if _, err := r.ReadAt(buf, base+int64(bo.Uint32(val))); err != nil {
		return ""
	}
	s := strings.TrimRight(string(buf), "\x00 ")
	tm, err := time.Parse("2006:01:02 15:04:05", s[:min(len(s), 19)])
	if err != nil || tm.Year() < 1900 {
		return ""
	}
	return tm.Format("2006-01-02T15:04:05")
}

// readExifTaken reads DateTimeOriginal (else DateTimeDigitized) from the Exif sub-IFD at off.
func readExifTaken(r io.ReaderAt, base int64, bo binary.ByteOrder, off int64) string {
	var cnt [2]byte
	if off <= 0 {
		return ""
	}
	if _, err := r.ReadAt(cnt[:], base+off); err != nil {
		return ""
	}
	n := int(bo.Uint16(cnt[:]))
	if n > 1000 {
		return ""
	}
	ents := make([]byte, 12*n)
	if _, err := r.ReadAt(ents, base+off+2); err != nil {
		return ""
	}
	digitized := ""
	for i := 0; i < n; i++ {
		e := ents[12*i : 12*i+12]
		switch bo.Uint16(e[0:]) {
		case 0x9003:
			if d := exifDate(r, base, bo, bo.Uint16(e[2:]), bo.Uint32(e[4:]), e[8:]); d != "" {
				return d
			}
		case 0x9004:
			digitized = exifDate(r, base, bo, bo.Uint16(e[2:]), bo.Uint32(e[4:]), e[8:])
		}
	}
	return digitized
}

// readTIFF reads IFD0 of a TIFF structure (a TIFF file or an EXIF block).
func readTIFF(r io.ReaderAt, base int64) tiffInfo {
	t := tiffInfo{orientation: 1, photometric: -1}
	var hdr [8]byte
	if _, err := r.ReadAt(hdr[:], base); err != nil {
		return t
	}
	var bo binary.ByteOrder
	switch string(hdr[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return t
	}
	ifd := int64(bo.Uint32(hdr[4:]))
	var cnt [2]byte
	if _, err := r.ReadAt(cnt[:], base+ifd); err != nil {
		return t
	}
	n := int(bo.Uint16(cnt[:]))
	if n > 1000 {
		return t
	}
	ents := make([]byte, 12*n)
	if _, err := r.ReadAt(ents, base+ifd+2); err != nil {
		return t
	}
	for i := 0; i < n; i++ {
		e := ents[12*i : 12*i+12]
		tag := bo.Uint16(e[0:])
		typ := bo.Uint16(e[2:])
		count := bo.Uint32(e[4:])
		short := func() int {
			if typ == 3 {
				return int(bo.Uint16(e[8:]))
			}
			return int(bo.Uint32(e[8:]))
		}
		switch tag {
		case 0x0112:
			t.orientation = short()
		case 262:
			t.photometric = short()
		case 338:
			t.extraSamples = count > 0
		case 0x0132: // DateTime (when the file was last changed by the camera or an editor)
			if t.dateTime == "" {
				t.dateTime = exifDate(r, base, bo, typ, count, e[8:])
			}
		case 0x8769: // Exif sub-IFD: DateTimeOriginal (when the photo was shot)
			t.taken = readExifTaken(r, base, bo, int64(bo.Uint32(e[8:])))
		case 34675:
			if count > 0 && count < 32<<20 {
				buf := make([]byte, count)
				var err error
				if count <= 4 {
					copy(buf, e[8:8+count])
				} else {
					_, err = r.ReadAt(buf, base+int64(bo.Uint32(e[8:])))
				}
				if err == nil {
					t.icc = buf
				}
			}
		}
	}
	return t
}
