package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

// exifBlock builds a little-endian TIFF block: IFD0 with DateTime (optional) and an Exif sub-IFD with
// DateTimeOriginal (optional).
func exifBlock(dateTime, original string) []byte {
	le := binary.LittleEndian
	var b bytes.Buffer
	b.WriteString("II*\x00")
	binary.Write(&b, le, uint32(8))
	// IFD0 at 8: 2 entries (12 bytes each) + next-IFD 0 → 2+24+4 = 30 → ends at 38.
	// Exif IFD at 38: 1 entry → 2+12+4 = 18 → ends at 56. Strings at 56 and 76.
	entry := func(tag, typ uint16, count, val uint32) {
		binary.Write(&b, le, tag)
		binary.Write(&b, le, typ)
		binary.Write(&b, le, count)
		binary.Write(&b, le, val)
	}
	binary.Write(&b, le, uint16(2))
	entry(0x0132, 2, 20, 56)
	entry(0x8769, 4, 1, 38)
	binary.Write(&b, le, uint32(0))
	binary.Write(&b, le, uint16(1))
	entry(0x9003, 2, 20, 76)
	binary.Write(&b, le, uint32(0))
	pad := func(s string) {
		b.WriteString((s + "\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00")[:20])
	}
	pad(dateTime)
	pad(original)
	return b.Bytes()
}

func TestShotDate(t *testing.T) {
	cases := []struct{ dt, orig, want string }{
		{"2024:05:01 10:00:00", "2023:08:15 18:42:07", "2023-08-15T18:42:07"},
		{"2024:05:01 10:00:00", "0000:00:00 00:00:00", "2024-05-01T10:00:00"}, // unset original → DateTime
		{"", "", ""},
	}
	for _, c := range cases {
		if got := readTIFF(bytes.NewReader(exifBlock(c.dt, c.orig)), 0).shotDate(); got != c.want {
			t.Errorf("dt=%q orig=%q: got %q, want %q", c.dt, c.orig, got, c.want)
		}
	}

	// Through Probe: a JPEG with an APP1 Exif segment.
	var img bytes.Buffer
	jpeg.Encode(&img, image.NewGray(image.Rect(0, 0, 8, 8)), nil)
	exif := append([]byte("Exif\x00\x00"), exifBlock("2024:05:01 10:00:00", "2023:08:15 18:42:07")...)
	seg := []byte{0xFF, 0xE1, byte((len(exif) + 2) >> 8), byte(len(exif) + 2)}
	data := append(append(append([]byte{}, img.Bytes()[:2]...), append(seg, exif...)...), img.Bytes()[2:]...)
	p := filepath.Join(t.TempDir(), "shot.jpg")
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := Probe(p)
	if err != nil || in.Taken != "2023-08-15T18:42:07" {
		t.Fatalf("Probe: taken=%q err=%v (%s)", in.Taken, err, in.Err)
	}
}
