// Package fonts reads font files, indexes local fonts and resolves the
// families a project uses (architecture §5).
package fonts

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf16"
)

// Font formats as reported by the API.
const (
	FmtTrueType   = "truetype"
	FmtOpenType   = "opentype"
	FmtCollection = "collection"
	FmtWOFF2      = "woff2"
)

// Metrics are font-unit metrics from head, OS/2, hhea and post (format §9.6).
type Metrics struct {
	UPEM               int `json:"upem"`
	WinAscent          int `json:"win_ascent"`
	WinDescent         int `json:"win_descent"`
	Ascender           int `json:"ascender"`
	Descender          int `json:"descender"`
	LineGap            int `json:"line_gap"`
	UnderlinePosition  int `json:"underline_position"`
	UnderlineThickness int `json:"underline_thickness"`
	StrikePosition     int `json:"strike_position"`
	StrikeThickness    int `json:"strike_thickness"`
}

// Face is one face of a font file.
type Face struct {
	Family    string  `json:"family"`    // typographic family (ID16) or legacy family (ID1)
	Legacy    string  `json:"legacy"`    // ID1
	Typo      string  `json:"typo"`      // ID16
	Subfamily string  `json:"subfamily"` // ID17 or ID2
	FullName  string  `json:"full"`      // ID4
	Weight    int     `json:"weight"`
	Italic    bool    `json:"italic"`
	Format    string  `json:"format"`
	CFF       bool    `json:"cff"`
	Index     int     `json:"index"`  // face index in a collection
	Offset    int64   `json:"offset"` // offset of the face's table directory
	Metrics   Metrics `json:"metrics"`
	Guessed   bool    `json:"guessed,omitempty"` // names guessed from the file name (WOFF2)
}

type tableRec struct {
	tag            string
	offset, length uint32
	checksum       uint32
}

// ParseFont reads every face of a TrueType/OpenType font, collection or WOFF2
// file. WOFF2 tables are Brotli-compressed, so their names are guessed from
// the file name.
func ParseFont(r io.ReaderAt, size int64, fileName string) ([]Face, error) {
	var hdr [12]byte
	if _, err := r.ReadAt(hdr[:], 0); err != nil {
		return nil, err
	}
	switch string(hdr[:4]) {
	case "ttcf":
		n := int(binary.BigEndian.Uint32(hdr[8:]))
		if n <= 0 || n > 256 {
			return nil, errors.New("bad font collection header")
		}
		offs := make([]byte, 4*n)
		if _, err := r.ReadAt(offs, 12); err != nil {
			return nil, err
		}
		var faces []Face
		for i := 0; i < n; i++ {
			off := int64(binary.BigEndian.Uint32(offs[4*i:]))
			f, err := parseFace(r, off)
			if err != nil {
				continue
			}
			f.Format, f.Index = FmtCollection, i
			faces = append(faces, f)
		}
		if len(faces) == 0 {
			return nil, errors.New("no readable face in collection")
		}
		return faces, nil
	case "wOF2":
		return []Face{guessFace(fileName)}, nil
	case "\x00\x01\x00\x00", "true", "OTTO":
		f, err := parseFace(r, 0)
		if err != nil {
			return nil, err
		}
		return []Face{f}, nil
	}
	return nil, errors.New("not a TrueType/OpenType font")
}

func readTables(r io.ReaderAt, off int64) (string, map[string]tableRec, error) {
	var hdr [12]byte
	if _, err := r.ReadAt(hdr[:], off); err != nil {
		return "", nil, err
	}
	version := string(hdr[:4])
	n := int(binary.BigEndian.Uint16(hdr[4:]))
	if n == 0 || n > 512 {
		return "", nil, errors.New("bad table directory")
	}
	recs := make([]byte, 16*n)
	if _, err := r.ReadAt(recs, off+12); err != nil {
		return "", nil, err
	}
	tables := map[string]tableRec{}
	for i := 0; i < n; i++ {
		e := recs[16*i:]
		tables[string(e[:4])] = tableRec{
			tag: string(e[:4]), checksum: binary.BigEndian.Uint32(e[4:]),
			offset: binary.BigEndian.Uint32(e[8:]), length: binary.BigEndian.Uint32(e[12:]),
		}
	}
	return version, tables, nil
}

func readTable(r io.ReaderAt, t tableRec, max uint32) []byte {
	n := t.length
	if max > 0 && n > max {
		n = max
	}
	buf := make([]byte, n)
	if _, err := r.ReadAt(buf, int64(t.offset)); err != nil && !errors.Is(err, io.EOF) {
		return nil
	}
	return buf
}

func u16(b []byte, i int) int {
	if i+2 > len(b) {
		return 0
	}
	return int(binary.BigEndian.Uint16(b[i:]))
}

func i16(b []byte, i int) int {
	if i+2 > len(b) {
		return 0
	}
	return int(int16(binary.BigEndian.Uint16(b[i:])))
}

func parseFace(r io.ReaderAt, off int64) (Face, error) {
	version, tables, err := readTables(r, off)
	if err != nil {
		return Face{}, err
	}
	f := Face{Format: FmtTrueType, Offset: off, Weight: 400}
	if version == "OTTO" {
		f.Format, f.CFF = FmtOpenType, true
	}
	if _, ok := tables["CFF "]; ok {
		f.CFF = true
	}
	head, ok := tables["head"]
	if !ok {
		return Face{}, errors.New("font has no head table")
	}
	hb := readTable(r, head, 64)
	f.Metrics.UPEM = u16(hb, 18)
	macStyle := u16(hb, 44)
	if f.Metrics.UPEM == 0 {
		f.Metrics.UPEM = 1000
	}
	if t, ok := tables["hhea"]; ok {
		b := readTable(r, t, 64)
		f.Metrics.Ascender, f.Metrics.Descender, f.Metrics.LineGap = i16(b, 4), i16(b, 6), i16(b, 8)
	}
	if t, ok := tables["post"]; ok {
		b := readTable(r, t, 32)
		f.Metrics.UnderlinePosition, f.Metrics.UnderlineThickness = i16(b, 8), i16(b, 10)
	}
	if t, ok := tables["OS/2"]; ok {
		b := readTable(r, t, 100)
		f.Weight = u16(b, 4)
		fsSel := u16(b, 62)
		f.Italic = fsSel&1 != 0 || fsSel&(1<<9) != 0
		f.Metrics.StrikeThickness, f.Metrics.StrikePosition = i16(b, 26), i16(b, 28)
		f.Metrics.WinAscent, f.Metrics.WinDescent = u16(b, 74), u16(b, 76)
	} else {
		if macStyle&1 != 0 {
			f.Weight = 700
		}
		f.Italic = macStyle&2 != 0
		f.Metrics.WinAscent, f.Metrics.WinDescent = f.Metrics.Ascender, -f.Metrics.Descender
		f.Metrics.StrikePosition = f.Metrics.UPEM * 22 / 100
		f.Metrics.StrikeThickness = f.Metrics.UPEM * 5 / 100
	}
	if f.Weight > 0 && f.Weight < 10 {
		f.Weight *= 100
	}
	if f.Weight <= 0 || f.Weight > 1000 {
		f.Weight = 400
	}
	if f.Metrics.WinAscent == 0 && f.Metrics.WinDescent == 0 {
		f.Metrics.WinAscent, f.Metrics.WinDescent = f.Metrics.Ascender, -f.Metrics.Descender
	}
	if t, ok := tables["name"]; ok {
		names := parseNames(readTable(r, t, 1<<20))
		f.Legacy, f.Typo, f.FullName = names[1], names[16], names[4]
		f.Subfamily = names[17]
		if f.Subfamily == "" {
			f.Subfamily = names[2]
		}
		f.Family = f.Typo
		if f.Family == "" {
			f.Family = f.Legacy
		}
	}
	if f.Family == "" {
		return Face{}, errors.New("font has no family name")
	}
	return f, nil
}

// parseNames returns the best string for each name ID (Windows English first).
func parseNames(b []byte) map[int]string {
	out := map[int]string{}
	score := map[int]int{}
	if len(b) < 6 {
		return out
	}
	count, strOff := u16(b, 2), u16(b, 4)
	for i := 0; i < count; i++ {
		rec := 6 + 12*i
		if rec+12 > len(b) {
			break
		}
		pid, eid, lid, nid := u16(b, rec), u16(b, rec+2), u16(b, rec+4), u16(b, rec+6)
		length, off := u16(b, rec+8), u16(b, rec+10)
		start := strOff + off
		if start+length > len(b) {
			continue
		}
		raw := b[start : start+length]
		var s string
		sc := 0
		switch {
		case pid == 3 && (eid == 1 || eid == 10 || eid == 0):
			s = utf16be(raw)
			sc = 2
			if lid == 0x0409 {
				sc = 4
			}
		case pid == 0:
			s = utf16be(raw)
			sc = 3
		case pid == 1 && eid == 0:
			s = latin1(raw)
			sc = 1
			if lid == 0 {
				sc = 2
			}
		default:
			continue
		}
		s = strings.TrimSpace(strings.TrimRight(s, "\x00"))
		if s == "" {
			continue
		}
		if sc > score[nid] {
			out[nid], score[nid] = s, sc
		}
	}
	return out
}

func utf16be(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.BigEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

func latin1(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

var styleWords = regexp.MustCompile(`(?i)[-_ ]?(regular|bold|italic|oblique|light|medium|semibold|black|heavy|thin)`)

// guessFace builds a face from a WOFF2 file name ("Roboto-BoldItalic.woff2").
func guessFace(fileName string) Face {
	stem := strings.TrimSuffix(filepath.Base(fileName), filepath.Ext(fileName))
	low := strings.ToLower(stem)
	f := Face{Format: FmtWOFF2, Weight: 400, Guessed: true}
	switch {
	case strings.Contains(low, "black") || strings.Contains(low, "heavy"):
		f.Weight = 900
	case strings.Contains(low, "semibold"):
		f.Weight = 600
	case strings.Contains(low, "bold"):
		f.Weight = 700
	case strings.Contains(low, "medium"):
		f.Weight = 500
	case strings.Contains(low, "light"):
		f.Weight = 300
	case strings.Contains(low, "thin"):
		f.Weight = 100
	}
	f.Italic = strings.Contains(low, "italic") || strings.Contains(low, "oblique")
	fam := strings.TrimSpace(styleWords.ReplaceAllString(stem, ""))
	fam = strings.NewReplacer("_", " ", "-", " ").Replace(fam)
	if fam == "" {
		fam = stem
	}
	f.Family, f.Legacy = fam, fam
	f.Metrics = Metrics{UPEM: 1000, WinAscent: 900, WinDescent: 250, Ascender: 900, Descender: -250,
		UnderlinePosition: -100, UnderlineThickness: 50, StrikePosition: 300, StrikeThickness: 50}
	return f
}

// matchLevel says how well a requested family matches a face: 1 = legacy
// family (ID1), 2 = typographic family (ID16), 3 = family + subfamily or full
// name; 0 = no match (architecture §5.2).
func (f *Face) matchLevel(family string) int {
	q := strings.ToLower(strings.TrimSpace(family))
	eq := func(s string) bool { return s != "" && strings.ToLower(s) == q }
	switch {
	case eq(f.Legacy):
		return 1
	case eq(f.Typo):
		return 2
	case f.Typo != "" && eq(f.Typo+" "+f.Subfamily), eq(f.FullName), eq(f.Legacy + " " + f.Subfamily):
		return 3
	}
	return 0
}

// ExtractFace builds a standalone sfnt from one face of a collection.
func ExtractFace(r io.ReaderAt, off int64) ([]byte, error) {
	version, tables, err := readTables(r, off)
	if err != nil {
		return nil, err
	}
	recs := make([]tableRec, 0, len(tables))
	for _, t := range tables {
		recs = append(recs, t)
	}
	// Sort by tag, as the table directory requires.
	for i := 1; i < len(recs); i++ {
		for j := i; j > 0 && recs[j].tag < recs[j-1].tag; j-- {
			recs[j], recs[j-1] = recs[j-1], recs[j]
		}
	}
	n := len(recs)
	es, sr := 0, 1
	for sr*2 <= n {
		sr *= 2
		es++
	}
	var out bytes.Buffer
	hdr := make([]byte, 12)
	copy(hdr, version)
	binary.BigEndian.PutUint16(hdr[4:], uint16(n))
	binary.BigEndian.PutUint16(hdr[6:], uint16(sr*16))
	binary.BigEndian.PutUint16(hdr[8:], uint16(es))
	binary.BigEndian.PutUint16(hdr[10:], uint16(n*16-sr*16))
	out.Write(hdr)
	dirLen := 12 + 16*n
	offset := uint32(dirLen)
	data := make([][]byte, n)
	dir := make([]byte, 16*n)
	for i, t := range recs {
		b := make([]byte, t.length)
		if _, err := r.ReadAt(b, int64(t.offset)); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("table %s: %w", t.tag, err)
		}
		data[i] = b
		e := dir[16*i:]
		copy(e, t.tag)
		binary.BigEndian.PutUint32(e[4:], t.checksum)
		binary.BigEndian.PutUint32(e[8:], offset)
		binary.BigEndian.PutUint32(e[12:], t.length)
		offset += (t.length + 3) &^ 3
	}
	out.Write(dir)
	for _, b := range data {
		out.Write(b)
		for pad := (4 - len(b)%4) % 4; pad > 0; pad-- {
			out.WriteByte(0)
		}
	}
	return out.Bytes(), nil
}
