package pha

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestWPToolsStyles(t *testing.T) {
	// cs definition before the first div (bookA 434 pattern), div cs default, <c> switch,
	// entity, soft break, alignment, StandardFont base.
	m := "<!WPTools_Format V=610/>\r\n" +
		`<StandardFont wpcss="CharFont:'Arial';CharFontSize:1100;"/>` + "\r\n" +
		`<GlobalPageFormat wpcss="landscape:0;paperw:10828;paperh:1814;margr:0;"/>` + "\r\n" +
		"<numberstyles></numberstyles><stylesheet></stylesheet>\r\n" +
		"<cs nr=1 wpsty=[[CharFont:&#39;Komika Text&#39;;CharFontSize:4800;CharStyleMask:15;CharStyleON:1;CharColor:clBlack;]]/>" +
		"<div cs=1 wpsty=[[Alignment:1;]]><c nr=1/>VEURE&#10;M&#201;S</div>\r\n" +
		"<cs nr=2 wpsty=[[CharStyleMask:15;CharStyleON:14;CharColor:$000080FF;]]/>" +
		"<div wpsty=[[Alignment:2;]]>plain <c nr=2/>styled<br/>x<c nr=9/>back</div>"
	tx := ParseWPTools(m)
	if tx.Version != 610 || tx.PaperWTwips != 10828 || tx.PaperHTwips != 1814 || tx.StandardFont["CharFont"] != "Arial" {
		t.Fatalf("header %+v", tx)
	}
	if len(tx.Paragraphs) != 2 {
		t.Fatalf("paragraphs %+v", tx.Paragraphs)
	}
	p0 := tx.Paragraphs[0]
	if p0.Alignment() != 1 || len(p0.Runs) != 1 || p0.Runs[0].Text != "VEURE\nMÉS" {
		t.Errorf("p0 %+v", p0)
	}
	e := p0.Runs[0].Effective
	if e.Font != "Komika Text" || e.SizePt != 48 || !e.Bold || e.Italic || e.Color != "clBlack" {
		t.Errorf("p0 style %+v", e)
	}
	p1 := tx.Paragraphs[1]
	if p1.Alignment() != 2 || len(p1.Runs) != 5 {
		t.Fatalf("p1 runs %+v", p1.Runs)
	}
	if r := p1.Runs[0]; r.Style != nil || r.Effective.Font != "Arial" || r.Effective.SizePt != 11 || r.Effective.Bold {
		t.Errorf("plain run %+v", r)
	}
	if r := p1.Runs[1].Effective; r.Font != "Arial" || r.Bold || !r.Italic || !r.Underline || !r.Strikeout {
		t.Errorf("styled run %+v", r)
	}
	if rgb, ok := p1.Runs[1].Effective.RGB(); !ok || rgb != 0xFF8000 {
		t.Errorf("$000080FF -> %06X %v", rgb, ok)
	}
	if p1.Runs[2].Text != "\n" || p1.Runs[3].Text != "x" {
		t.Errorf("soft break %+v", p1.Runs)
	}
	if p1.Runs[4].Style != nil { // unknown <c nr=9/> falls back to the div style (none)
		t.Errorf("fallback style %+v", p1.Runs[4])
	}
	if tx.PlainText != "VEURE\nMÉS\nplain styled\nxback" {
		t.Errorf("plain %q", tx.PlainText)
	}
	if len(tx.Fonts) != 2 || tx.Fonts[0].Font != "Arial" || tx.Fonts[1].Font != "Komika Text" ||
		tx.Fonts[1].Variants[0] != "bold" {
		t.Errorf("fonts %+v", tx.Fonts)
	}
}

func TestDelphiColors(t *testing.T) {
	cases := map[string]uint32{"clRed": 0xFF0000, "clblack": 0, "clWindowText": 0, "clWhite": 0xFFFFFF,
		"clGray": 0x808080, "$00FF0000": 0x0000FF, "255": 0xFF0000, "#12AB34": 0x12AB34}
	for s, want := range cases {
		if got, ok := DelphiColorRGB(s); !ok || got != want {
			t.Errorf("%s: %06X %v, want %06X", s, got, ok, want)
		}
	}
	if _, ok := DelphiColorRGB("clNoSuchColour"); ok {
		t.Error("unknown colour accepted")
	}
}

func TestCP1252(t *testing.T) {
	if got := DecodeCP1252([]byte("selecci\xf3n \x80\x96\x81")); got != "selección €–�" {
		t.Errorf("%q", got)
	}
}

func TestPackBits(t *testing.T) {
	// literal run of 3, repeat run of 4, no-op 128
	got := PackBits([]byte{2, 'a', 'b', 'c', 0xFD, 'z', 128}, 100)
	if !bytes.Equal(got, []byte("abczzzz")) {
		t.Errorf("%q", got)
	}
}

func TestCompareJSONDetects(t *testing.T) {
	var a, b any
	json.Unmarshal([]byte(`{"x":[1,2,{"y":"s","bbox_mm":[1.0]}],"k":true}`), &a)
	json.Unmarshal([]byte(`{"x":[1,3,{"y":"t","bbox_mm":[1.005]}],"k":false,"extra":null}`), &b)
	var d []string
	compareJSON("", a, b, &d)
	if len(d) != 4 { // x[1], x[2].y, k, extra (bbox_mm within tolerance)
		t.Errorf("diffs %v", d)
	}
}
