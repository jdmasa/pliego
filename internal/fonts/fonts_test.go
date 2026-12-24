package fonts

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/font/gofont/gobolditalic"
	"golang.org/x/image/font/gofont/goregular"
)

const sampleProject = "../../testdata/projects/sample-20x15"

func TestParseEmbeddedGoFonts(t *testing.T) {
	faces, err := ParseFont(bytes.NewReader(goregular.TTF), int64(len(goregular.TTF)), "")
	if err != nil || len(faces) != 1 {
		t.Fatalf("Go Regular: %v %v", faces, err)
	}
	f := faces[0]
	if f.Family != "Go" || f.Weight != 400 || f.Italic || f.Format != FmtTrueType || f.CFF {
		t.Errorf("Go Regular face = %+v", f)
	}
	m := f.Metrics
	if m.UPEM != 2048 || m.WinAscent <= 0 || m.WinDescent <= 0 || m.UnderlineThickness <= 0 || m.StrikeThickness <= 0 {
		t.Errorf("metrics = %+v", m)
	}
	faces, err = ParseFont(bytes.NewReader(gobolditalic.TTF), int64(len(gobolditalic.TTF)), "")
	if err != nil || len(faces) != 1 || faces[0].Weight < 600 || !faces[0].Italic { // Go Bold declares usWeightClass 600
		t.Errorf("Go Bold Italic = %+v %v", faces, err)
	}
	if len(fallbackFaces) != 4 {
		t.Errorf("embedded fallback faces = %d, want 4", len(fallbackFaces))
	}
}

func TestParseFontRejectsGarbage(t *testing.T) {
	for _, data := range [][]byte{nil, []byte("not a font"), make([]byte, 64), goregular.TTF[:40]} {
		if faces, err := ParseFont(bytes.NewReader(data), int64(len(data)), "x.ttf"); err == nil && len(faces) > 0 {
			t.Errorf("garbage %q parsed as %+v", data[:min(len(data), 10)], faces)
		}
	}
}

func TestGuessWOFF2(t *testing.T) {
	f := guessFace("fonts/Roboto_Slab-SemiBoldItalic.woff2")
	if f.Family != "Roboto Slab" || f.Weight != 600 || !f.Italic || !f.Guessed || f.Format != FmtWOFF2 {
		t.Errorf("guessFace = %+v", f)
	}
}

func TestMatchLevel(t *testing.T) {
	f := Face{Legacy: "Arial Black", Typo: "Arial", Subfamily: "Black", FullName: "Arial Black Regular"}
	cases := map[string]int{"arial black": 1, "Arial": 2, "ARIAL BLACK REGULAR": 3, "Arial Black Black": 3, "Helvetica": 0, "": 0}
	for q, want := range cases {
		if got := f.matchLevel(q); got != want {
			t.Errorf("matchLevel(%q) = %d, want %d", q, got, want)
		}
	}
}

func TestFaceIDStable(t *testing.T) {
	a := FaceID(SourceSystem, `C:\Windows\Fonts\arial.ttf`, 0)
	if len(a) != 12 || strings.Trim(a, "0123456789abcdef") != "" {
		t.Errorf("FaceID = %q", a)
	}
	if a != FaceID(SourceSystem, `C:\Windows\Fonts\arial.ttf`, 0) || a == FaceID(SourceSystem, `C:\Windows\Fonts\arial.ttf`, 1) ||
		a == FaceID(SourceProject, `C:\Windows\Fonts\arial.ttf`, 0) {
		t.Error("FaceID must be deterministic and depend on source, path and index")
	}
	if itoa(-12) != "-12" || itoa(0) != "0" || itoa(305) != "305" {
		t.Error("itoa")
	}
}

func TestProjectFontsAndResolve(t *testing.T) {
	refs := ProjectFaces(sampleProject)
	if len(refs) != 1 || refs[0].Face.Family != "Go Mono" || refs[0].Rel != "fonts/Go-Mono.ttf" || refs[0].Source != SourceProject {
		t.Fatalf("ProjectFaces = %+v", refs)
	}
	var r *Resolver // no local index: project fonts, then the fallback
	res := r.Resolve(sampleProject, "sample 20x15", []Use{
		{Family: "go mono", UsedBy: []string{"s01/e3"}},
		{Family: "Imaginary Display", UsedBy: []string{"cover/e4"}},
	})
	if len(res.Families) != 2 {
		t.Fatalf("families = %+v", res.Families)
	}
	if st := res.Families[0]; st.Status != SourceProject || st.UsedBy[0] != "s01/e3" {
		t.Errorf("Go Mono = %+v", st)
	}
	if st := res.Families[1]; st.Status != "missing" || st.Substitute != FallbackFamily {
		t.Errorf("Imaginary Display = %+v", st)
	}
	var proj, fb int
	for _, f := range res.Faces {
		switch f.Source {
		case SourceProject:
			proj++
			if f.File != "fonts/Go-Mono.ttf" || !strings.HasPrefix(f.URL, "/api/projects/sample%2020x15/fonts/") {
				t.Errorf("project face = %+v", f)
			}
		case SourceFallback:
			fb++
		}
		ref, ok := res.Ref(f.ID)
		if !ok {
			t.Errorf("Ref(%s) missing", f.ID)
			continue
		}
		data, ctype, err := Bytes(ref)
		if err != nil || len(data) < 1000 || ctype != "font/ttf" {
			t.Errorf("Bytes(%s) = %d bytes, %q, %v", f.ID, len(data), ctype, err)
		}
	}
	if proj != 1 || fb != 4 {
		t.Errorf("faces: %d project, %d fallback", proj, fb)
	}
	if _, ok := res.Ref("000000000000"); ok {
		t.Error("unknown face id resolved")
	}
}

func TestIsFontFile(t *testing.T) {
	for name, want := range map[string]bool{"a.ttf": true, "A.OTF": true, "b.ttc": true, "c.woff2": true, "d.txt": false, "ttf": false} {
		if got := IsFontFile(name); got != want {
			t.Errorf("IsFontFile(%q) = %v", name, got)
		}
	}
}

// systemFont returns a font file that exists on this machine, or "".
func systemFont(t *testing.T, names ...string) string {
	t.Helper()
	var dirs []string
	switch runtime.GOOS {
	case "windows":
		dirs = []string{filepath.Join(os.Getenv("WINDIR"), "Fonts")}
	case "darwin":
		dirs = []string{"/System/Library/Fonts", "/Library/Fonts", "/System/Library/Fonts/Supplemental"}
	default:
		dirs = []string{"/usr/share/fonts/truetype/dejavu", "/usr/share/fonts/TTF", "/usr/share/fonts/dejavu", "/usr/share/fonts/truetype/liberation"}
	}
	for _, d := range dirs {
		for _, n := range names {
			p := filepath.Join(d, n)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	return ""
}

func TestParseSystemTrueType(t *testing.T) {
	p := systemFont(t, "arial.ttf", "Arial.ttf", "DejaVuSans.ttf", "LiberationSans-Regular.ttf")
	if p == "" {
		t.Skip("no Arial, DejaVu Sans or Liberation Sans on this machine")
	}
	e, ok := ParseFileCached(p, SourceSystem)
	if !ok || len(e.Faces) != 1 {
		t.Fatalf("%s: %+v", p, e)
	}
	f := e.Faces[0]
	fam := strings.ToLower(f.Family)
	if !(fam == "arial" || fam == "dejavu sans" || fam == "liberation sans") || f.Weight != 400 || f.Italic {
		t.Errorf("%s face = %+v", p, f)
	}
	if f.Metrics.UPEM != 2048 && f.Metrics.UPEM != 1000 {
		t.Errorf("upem = %d", f.Metrics.UPEM)
	}
	if f.Metrics.WinAscent <= 0 || f.Metrics.WinDescent <= 0 {
		t.Errorf("metrics = %+v", f.Metrics)
	}
	// Served bytes are the file itself.
	data, ctype, err := Bytes(FaceRef{Source: SourceSystem, Path: p, Face: f})
	if err != nil || int64(len(data)) != e.Size || ctype != "font/ttf" {
		t.Errorf("Bytes = %d %q %v", len(data), ctype, err)
	}
}

func TestParseSystemCollection(t *testing.T) {
	p := systemFont(t, "cambria.ttc", "msgothic.ttc", "Helvetica.ttc", "Times.ttc")
	if p == "" {
		t.Skip("no .ttc collection found on this machine")
	}
	e, ok := ParseFileCached(p, SourceSystem)
	if !ok || len(e.Faces) < 2 {
		t.Fatalf("%s: %d faces", p, len(e.Faces))
	}
	for i, f := range e.Faces {
		if f.Format != FmtCollection || f.Index != i || f.Family == "" || f.Offset <= 0 {
			t.Errorf("face %d = %+v", i, f)
		}
	}
	// A face extracted from the collection is a standalone font that parses to the same names.
	data, _, err := Bytes(FaceRef{Source: SourceSystem, Path: p, Face: e.Faces[1]})
	if err != nil {
		t.Fatal(err)
	}
	faces, err := ParseFont(bytes.NewReader(data), int64(len(data)), "")
	if err != nil || len(faces) != 1 || faces[0].FullName != e.Faces[1].FullName || faces[0].Format == FmtCollection {
		t.Errorf("extracted face = %+v %v (want %q)", faces, err, e.Faces[1].FullName)
	}
}

func TestIndexLookupSystem(t *testing.T) {
	p := systemFont(t, "arial.ttf", "Arial.ttf", "DejaVuSans.ttf")
	if p == "" {
		t.Skip("no Arial or DejaVu Sans on this machine")
	}
	ix := NewIndex([]Dir{{Path: filepath.Dir(p), Source: SourceSystem}}, filepath.Join(t.TempDir(), "idx.json"))
	if !ix.Wait(2 * time.Minute) {
		t.Fatal("index not ready")
	}
	family := "Arial"
	if strings.HasPrefix(filepath.Base(p), "DejaVu") {
		family = "DejaVu Sans"
	}
	refs := ix.Lookup(strings.ToLower(family))
	if len(refs) == 0 {
		t.Fatalf("Lookup(%s) found nothing", family)
	}
	seen := map[[2]int]bool{}
	for _, r := range refs {
		k := [2]int{r.Face.Weight, map[bool]int{false: 0, true: 1}[r.Face.Italic]}
		if seen[k] {
			t.Errorf("duplicate weight/style in Lookup: %+v", r.Face)
		}
		seen[k] = true
	}
	if ix.Lookup("No Such Family 123") != nil {
		t.Error("unknown family found")
	}
}
