package importer

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"pliego/internal/model"
	"pliego/internal/pha"
	"pliego/internal/project"
	"pliego/internal/yamlio"
)

// loadText writes a text element through the canonical writer, loads it back
// with the model (as the app does) and returns its paragraphs.
func loadText(t *testing.T, tp *textPlan) ([]model.Paragraph, *yaml.Node) {
	t.Helper()
	el := ymap()
	yset(el, "type", ystr("text"))
	yset(el, "id", ystr("e1"))
	yset(el, "x", ynum(0, 0))
	yset(el, "y", ynum(0, 0))
	yset(el, "w", ynum(100, 0))
	yset(el, "h", ynum(50, 0))
	tp.writeText(el)
	root := ymap()
	yset(root, "type", ystr("pages"))
	yset(root, "elements", yappend(yseq(), el))
	data, err := yamlio.Encode(root)
	if err != nil {
		t.Fatal(err)
	}
	back, err := yamlio.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	sp, probs := model.NormalizeSpread(back, model.SpreadContext{ID: "s01", File: "spreads/s01.yaml", Book: model.DefaultBook()})
	for _, p := range probs {
		if p.Level == model.LevelError {
			t.Fatalf("%s\n%s", p.Message, data)
		}
	}
	if len(sp.Elements) != 1 {
		t.Fatalf("elements %d\n%s", len(sp.Elements), data)
	}
	return sp.Elements[0].Text, yget(el, "text")
}

func paraTexts(ps []model.Paragraph) []string {
	out := []string{}
	for _, p := range ps {
		var s string
		for _, r := range p.Runs {
			s += r.Text
		}
		out = append(out, s)
	}
	return out
}

// Every paragraph list survives writer + loader exactly (verifier F1/F2/F3:
// 2023 e776 lost its leading empty paragraph, 2023 e606/e894 and 2024 e595
// gained an empty one at the end).
func TestTextRoundTrip(t *testing.T) {
	box := TextStyle{Font: "Nexa Heavy", Size: 14, Color: "#000000"}
	cases := [][]string{
		{"", "2. Aniversari a Punta Umbría."},
		{"Escenes costumistes: ", "1. Migdiada a Banyoles."},
		{"A", "  ", "B"},
		{"A", ""},
		{"A", "", ""},
		{"", ""},
		{" A", "B"},
		{"A\tB", "C"},
		{"#x", "yes"},
		{"A", "B"},
		{"one paragraph "},
		{""},
	}
	for _, lines := range cases {
		tp := &textPlan{box: box, boxAlign: "left"}
		for _, l := range lines {
			p := tpara{align: "left"}
			if l != "" {
				p.runs = []trun{{text: l, st: box}}
			}
			tp.paras = append(tp.paras, p)
		}
		if !tp.simple() {
			t.Fatalf("%q should qualify for the simple form", lines)
		}
		ps, node := loadText(t, tp)
		if got := paraTexts(ps); strings.Join(got, "\x00") != strings.Join(lines, "\x00") || len(got) != len(lines) {
			t.Errorf("%q came back as %q (node style %v)", lines, got, node.Style)
		}
	}
	// Texts the literal block keeps stay in the readable simple form.
	tp := &textPlan{box: box, boxAlign: "left", paras: []tpara{{align: "left", runs: []trun{{"A", box}}}, {align: "left", runs: []trun{{"B", box}}}}}
	if _, n := loadText(t, tp); n.Kind != yaml.ScalarNode || n.Style != yaml.LiteralStyle {
		t.Errorf("A/B should be a literal block, got kind %v style %v", n.Kind, n.Style)
	}
}

// WPTools paragraph indents become format indents (2024 e557 "Amigues :)":
// IndentLeft 720 twips = 12.7 mm); settings Pliego cannot represent bake.
func TestParagraphIndent(t *testing.T) {
	mk := `<StandardFont wpcss="CharFont:'Arial';CharFontSize:1000;"/><stylesheet></stylesheet>` +
		`<cs nr=1 wpsty=[[CharFont:'Nexa Heavy';CharFontSize:1600;]]/>` +
		`<div cs=1 wpsty=[[Alignment:0;IndentLeft:720;]]><c nr=1/>Amigues :)</div>`
	tp := planText(pha.ParseWPTools(mk), mk)
	if tp.simple() || len(tp.badPara) != 0 || tp.paras[0].lay.left != 12.7 {
		t.Fatalf("plan %+v", tp)
	}
	ps, _ := loadText(t, tp)
	if len(ps) != 1 || ps[0].Indent.Left != 12.7 || paraTexts(ps)[0] != "Amigues :)" {
		t.Fatalf("paragraphs %+v", ps)
	}
	mk = `<StandardFont wpcss="CharFont:'Arial';CharFontSize:1000;"/>` +
		`<div wpsty=[[IndentFirst:-360;SpaceBefore:120;LineSpacing:240;ParID:7;]]>x</div>`
	tp = planText(pha.ParseWPTools(mk), mk)
	if len(tp.badPara) != 1 || tp.badPara[0] != "LineSpacing=240" || tp.paras[0].lay.first != -6.35 || tp.paras[0].lay.spaceBefore != 6 {
		t.Fatalf("plan %+v", tp)
	}
}

// Names from the .PhA (photo paths, titles) never panic, stay valid UTF-8 and
// are accepted by the project validator (verifier F1/F4/F5).
func TestSafeNames(t *testing.T) {
	long := "x." + strings.Repeat("b", 200)
	accents := "a" + strings.Repeat("é", 120) + ".jpg"
	for _, in := range []string{long, accents, "COM5.jpg", "LPT9.jpg", "CON.tar.jpg", "NUL .jpg", "com1", "aux.", "a\x00b.jpg",
		strings.Repeat("é", 200), "D:\\fotos\\" + long, string([]byte{0xff, 0xfe, 'a'}), "..", " . "} {
		name := originalName(in, ".jpg", "photo-1.jpg")
		if !utf8.ValidString(name) || len(name) > maxNameBytes+8 || model.ValidRelPath("images/"+name) != nil {
			t.Errorf("originalName(%q) = %q", in, name)
		}
		folder := FolderName(in)
		if !utf8.ValidString(folder) || !project.ValidPID(folder) {
			t.Errorf("FolderName(%q) = %q", in, folder)
		}
	}
	for in, want := range map[string]string{"COM5.jpg": "_COM5.jpg", "CON.tar.jpg": "_CON.tar.jpg", "IMG_0001.JPG": "IMG_0001.JPG", "D:\\fotos\\bookA.png": "bookA.png"} {
		if got := originalName(in, ".jpg", "f.jpg"); got != want && !(in == "D:\\fotos\\bookA.png" && got == "bookA.jpg") {
			t.Errorf("originalName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := FolderName("Con.Familia.2023"); got != "_Con.Familia.2023" {
		t.Errorf("FolderName(Con.Familia.2023) = %q", got)
	}
	if got := FolderName("Viaje." + strings.Repeat("x", 200)); len(got) > maxNameBytes || !project.ValidPID(got) {
		t.Errorf("long title folder %q", got)
	}
	if got := truncName(accents, 180); !utf8.ValidString(got) || !strings.HasSuffix(got, ".jpg") || len(got) > 180 {
		t.Errorf("truncName kept %q", got)
	}
}

// After the new project is in place, failing to delete the replaced one is
// not an import failure (verifier F8).
func TestMoveIntoPlaceLeftover(t *testing.T) {
	root := t.TempDir()
	dest := filepath.Join(root, "book")
	tmp := filepath.Join(root, tempPrefix+"x")
	for _, d := range []string{dest, tmp} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(tmp, "new.txt"), []byte("new"), 0o644)
	old := removeAll
	removeAll = func(string) error { return errors.New("file in use") }
	defer func() { removeAll = old }()
	left, err := moveIntoPlace(tmp, dest, true)
	if err != nil || left == "" || !strings.HasPrefix(filepath.Base(left), replacedPrefix) {
		t.Fatalf("leftover %q err %v", left, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "new.txt")); err != nil {
		t.Fatal("the new project must be in place")
	}
	removeAll = old
	cleanLeftovers(root)
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Fatal("the next import removes the leftover")
	}
	if _, err := moveIntoPlace(tmp, dest, false); !errors.Is(err, os.ErrExist) {
		t.Fatalf("without replace: %v", err)
	}
}

// TIFF originals with an Orientation tag are seen as rotated (verifier F9), so
// the bake rule for rotated photos applies as for JPEG EXIF.
func TestFileOrientationTIFF(t *testing.T) {
	// A 2x1 8-bit gray uncompressed TIFF with Orientation 6.
	var b []byte
	le := binary.LittleEndian
	b = append(b, 'I', 'I', 42, 0, 8, 0, 0, 0)
	tags := [][3]uint32{{256, 3, 2}, {257, 3, 1}, {258, 3, 8}, {259, 3, 1}, {262, 3, 1}, {273, 4, 0}, {274, 3, 6}, {277, 3, 1}, {278, 3, 1}, {279, 4, 2}}
	b = le.AppendUint16(b, uint16(len(tags)))
	dataOff := uint32(8 + 2 + 12*len(tags) + 4)
	for _, tg := range tags {
		v := tg[2]
		if tg[0] == 273 {
			v = dataOff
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
	b = append(b, 10, 200)
	p := filepath.Join(t.TempDir(), "rot.tif")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if o := fileOrientation(p); o != 6 {
		t.Fatalf("orientation %d, want 6", o)
	}
	if info := pha.ProbeImage(b); info.ExifOrientation != 0 {
		t.Logf("pha probe now sees TIFF orientation %d", info.ExifOrientation)
	}
}
