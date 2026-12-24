package importer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"pliego/internal/fonts"
	"pliego/internal/model"
	"pliego/internal/pha"
	"pliego/internal/project"
	"pliego/internal/yamlio"
)

// samplesDir holds the calibration .PhA files (../samples next to the repository; override
// with PLIEGO_PHA_SAMPLES). Tests skip when it is absent.
func samplesDir(t *testing.T) string {
	t.Helper()
	d := os.Getenv("PLIEGO_PHA_SAMPLES")
	if d == "" {
		d = "../../../samples" // a samples folder next to the repository
	}
	if _, err := os.Stat(filepath.Join(d, "T01_photo.PhA")); err != nil {
		t.Skipf("calibration samples not found in %s (set PLIEGO_PHA_SAMPLES)", d)
	}
	return d
}

// anyFont pretends every family is an installed system font, so texts import live.
func anyFont(family string) []fonts.FaceRef {
	return []fonts.FaceRef{
		{Source: fonts.SourceSystem, Face: fonts.Face{Family: family, Weight: 400}},
		{Source: fonts.SourceSystem, Face: fonts.Face{Family: family, Weight: 700}},
		{Source: fonts.SourceSystem, Face: fonts.Face{Family: family, Weight: 400, Italic: true}},
		{Source: fonts.SourceSystem, Face: fonts.Face{Family: family, Weight: 700, Italic: true}},
	}
}

func testOptions() Options {
	return Options{Fonts: anyFont, DBPaths: []string{}, Now: func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }}
}

type imported struct {
	dir string
	res *Result
	p   *model.Project
}

func importSample(t *testing.T, name string, opt Options) imported {
	t.Helper()
	src := filepath.Join(samplesDir(t), name+".PhA")
	dir := filepath.Join(t.TempDir(), name)
	res, err := Import(context.Background(), src, dir, opt)
	if err != nil {
		t.Fatalf("import %s: %v", name, err)
	}
	p, err := model.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, err := project.Analyze(dir, name, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, pr := range a.Problems {
		if pr.Level == model.LevelError {
			t.Errorf("%s: check error %s:%d %s", name, pr.File, pr.Line, pr.Message)
		}
	}
	if res.Report.Check.Errors != 0 || !res.Report.Summary.PhotosIdentical {
		t.Errorf("%s: report check %+v identical %v", name, res.Report.Check, res.Report.Summary.PhotosIdentical)
	}
	return imported{dir, res, p}
}

func (im imported) element(t *testing.T, sid, eid string) *model.Element {
	t.Helper()
	e := im.p.Entry(sid)
	if e == nil || e.Spread == nil {
		t.Fatalf("spread %s missing", sid)
	}
	for _, el := range e.Spread.Elements {
		if el.ID == eid {
			return el
		}
	}
	t.Fatalf("%s/%s missing", sid, eid)
	return nil
}

func TestImportT01(t *testing.T) {
	im := importSample(t, "T01_photo", testOptions())
	b := im.p.Book
	if b.Page.Width != 190 || b.Page.Height != 190 || b.Cover == nil || b.Cover.Width != 199 || b.Cover.Height != 196 || b.Cover.Bleed != 6 {
		t.Fatalf("book geometry: page %+v cover %+v", b.Page, b.Cover)
	}
	if got := strings.Join(b.Spreads, ","); got != "cover,endpaper-front,s01,s02,s03,s04,s05,s06,s07,s08,s09,s10,endpaper-back" {
		t.Fatalf("spreads %s", got)
	}
	if w, _ := model.SpineWidth(b.Cover.Spine, im.p.Layout.PageCount); w != 17 {
		t.Fatalf("spine %v mm, want 17 (BackSize 170 px)", w)
	}
	el := im.element(t, "s01", "e174")
	if el.Type != "photo" || el.Src == nil || *el.Src != "images/calib_grid.png" || el.Zoom != 1 || el.Focus != [2]float64{0.5, 0.5} {
		t.Fatalf("photo %+v", el)
	}
	if el.X != -3 || el.Y != -3 || el.W != 386 || el.H != 196 || el.Rotation != 0 || el.Opacity != 1 {
		t.Fatalf("geometry %v %v %v %v", el.X, el.Y, el.W, el.H)
	}
	if el.Baked == nil || el.Baked.File != "import/baked/e174.tif" || el.Render != "live" {
		t.Fatalf("baked %+v render %s", el.Baked, el.Render)
	}
	// The photo is the original file, byte for byte (ImageData 448).
	f, _ := pha.Open(filepath.Join(samplesDir(t), "T01_photo.PhA"))
	o := f.View(pha.ReleaseCurrent).Get(448)
	want, _ := f.ReadBlob(o.ImageData.Data)
	got, _ := os.ReadFile(filepath.Join(im.dir, "images", "calib_grid.png"))
	if !bytes.Equal(want, got) {
		t.Fatal("images/calib_grid.png differs from the ImageData bytes")
	}
	if ref, err := os.ReadFile(filepath.Join(samplesDir(t), "assets", "calib_grid.png")); err == nil && !bytes.Equal(ref, got) {
		t.Fatal("images/calib_grid.png differs from samples/assets/calib_grid.png")
	}
	sum := sha256.Sum256(got)
	if ph := im.res.Report.Photos; len(ph) != 1 || ph[0].SHA256 != hex.EncodeToString(sum[:]) || !ph[0].Identical {
		t.Fatalf("report photos %+v", ph)
	}
	// Placeholders, dropped provider artefacts, the cover background.
	if el := im.element(t, "s02", "e175"); el.Type != "photo" || el.Src != nil {
		t.Fatalf("placeholder %+v", el)
	}
	// Dropped: the logo, 2 barcodes and the two FotoLibro sample texts that were
	// never typed over (flag InvalidContent): the spine prompt and the endpaper prompt.
	if im.res.Report.Summary.Placeholders != 13 || im.res.Report.Summary.Dropped != 5 {
		t.Fatalf("summary %+v", im.res.Report.Summary)
	}
	cover := im.p.Entry("cover").Spread
	if cover.Background.Fill.Color != "#000000ff" {
		t.Fatalf("cover background %+v", cover.Background.Fill)
	}
	prompts := map[uint32]string{}
	for _, d := range im.res.Report.Dropped {
		prompts[d.Pha] = d.Reason
	}
	if !strings.Contains(prompts[8], "Inserte el texto del lomo aquí") || !strings.Contains(prompts[173], "Título / Nombre / Empresa") {
		t.Fatalf("template prompts must be dropped with their text: %q / %q", prompts[8], prompts[173])
	}
	for _, sid := range []string{"cover", "endpaper-front"} {
		for _, e := range im.p.Entry(sid).Spread.Elements {
			if e.Type == "text" {
				t.Fatalf("%s: unexpected text %s", sid, e.ID)
			}
		}
	}
	// Provenance files.
	for _, p := range []string{"import/report.yaml", "import/pha-objects.yaml", "import/thumbs/s01.png", ".gitignore"} {
		if _, err := os.Stat(filepath.Join(im.dir, p)); err != nil {
			t.Errorf("missing %s", p)
		}
	}
	objs, _ := os.ReadFile(filepath.Join(im.dir, "import", "pha-objects.yaml"))
	root, err := yamlio.Parse(objs)
	if err != nil {
		t.Fatal(err)
	}
	o174 := yget(yget(root, "objects"), "174")
	if o174 == nil || yget(o174, "element").Value != "e174" || yget(yget(o174, "raw"), "Flags").Value != "0x0000003C" {
		t.Fatal("pha-objects.yaml entry for 174")
	}
	if fr := yget(yget(o174, "raw"), "FrameRef"); fr == nil || fr.Value != "448" {
		t.Fatal("FrameRef in pha-objects")
	}
}

func TestImportT02Background(t *testing.T) {
	im := importSample(t, "T02_noblack", testOptions())
	if c := im.p.Entry("cover").Spread.Background.Fill.Color; c != "#fefefeff" {
		t.Fatalf("cover background %s", c)
	}
	found := false
	for _, d := range im.res.Report.Dropped {
		if d.Name == "%LOGO%" && d.Pha == 9 {
			found = true
		}
	}
	if !found {
		t.Fatal("the deleted %LOGO% must be listed as dropped")
	}
}

func TestImportT03Rotation(t *testing.T) {
	im := importSample(t, "T03_rot30", testOptions())
	el := im.element(t, "s01", "e174")
	if el.Rotation != 30 || el.X != -3 || el.Y != -2.9 || el.W != 386.1 || el.H != 195.9 {
		t.Fatalf("T03: rot %v box %v %v %v %v", el.Rotation, el.X, el.Y, el.W, el.H)
	}
	if el.Baked == nil || el.Baked.BBox != [4]float64{-26.1, -86.3, 432.3, 362.7} {
		t.Fatalf("baked bbox %+v", el.Baked)
	}
}

func TestImportT04aZoom(t *testing.T) {
	im := importSample(t, "T04a_zoom", testOptions())
	el := im.element(t, "s01", "e174")
	if el.Zoom != 1.1086 || el.Focus != [2]float64{0.5, 0.5} || el.FillColor != nil {
		t.Fatalf("T04a: zoom %v focus %v fill %v", el.Zoom, el.Focus, el.FillColor)
	}
}

func TestImportT05Text(t *testing.T) {
	im := importSample(t, "T05_text", testOptions())
	el := im.element(t, "s01", "e448")
	if el.Type != "text" || el.X != -3 || el.Y != -3 || el.W != 60 || el.H != 80 || el.Padding != [4]float64{6, 6, 6, 6} {
		t.Fatalf("box %+v", el)
	}
	if el.FillColor != nil || el.Render != "live" {
		t.Fatalf("Transparent box has no fill; render %s", el.Render)
	}
	r := el.Text[0].Runs[0]
	if r.Text != "Hola" || r.Font != "Arial" || r.Size != 10 || !r.Italic || r.Bold || r.Color != "#ff0000ff" {
		t.Fatalf("run %+v", r)
	}
	// It is the top element of the spread (appended last).
	els := im.p.Entry("s01").Spread.Elements
	if els[len(els)-1].ID != "e448" {
		t.Fatal("z-order: the new text box must be on top")
	}
	// Without the font, the text is shown with FotoLibro's render.
	opt := testOptions()
	opt.Fonts = func(string) []fonts.FaceRef { return nil }
	im2 := importSample(t, "T05_text", opt)
	el2 := im2.element(t, "s01", "e448")
	if el2.Render != "baked" || el2.Baked == nil {
		t.Fatalf("missing font: render %s", el2.Render)
	}
	if len(im2.res.Report.Summary.MissingFonts) == 0 {
		t.Fatal("missing fonts must be reported")
	}
}

func TestImportT11aOffsets(t *testing.T) {
	im := importSample(t, "T11a_bright", testOptions())
	el := im.element(t, "s01", "e174")
	if el.Adjust.Red != 56 || el.Adjust.Green != 56 || el.Adjust.Blue != 56 || el.Render != "live" {
		t.Fatalf("adjust %+v render %s", el.Adjust, el.Render)
	}
}

func TestImportT17Opacity(t *testing.T) {
	im := importSample(t, "T17_opacity", testOptions())
	el := im.element(t, "s01", "e174")
	if el.Opacity != 0.502 || el.Baked == nil || !strings.HasSuffix(el.Baked.File, ".png") {
		t.Fatalf("opacity %v baked %+v", el.Opacity, el.Baked)
	}
}

// The same import twice gives byte-identical project folders (apart from
// the import time and the source path in report.yaml).
func TestImportDeterministic(t *testing.T) {
	a := importSample(t, "T05_text", testOptions())
	b := importSample(t, "T05_text", testOptions())
	files := func(dir string) map[string][]byte {
		m := map[string][]byte{}
		filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
			if err == nil && !fi.IsDir() && !strings.Contains(p, ".cache") {
				rel, _ := filepath.Rel(dir, p)
				m[filepath.ToSlash(rel)], _ = os.ReadFile(p)
			}
			return nil
		})
		return m
	}
	fa, fb := files(a.dir), files(b.dir)
	if len(fa) != len(fb) {
		t.Fatalf("%d vs %d files", len(fa), len(fb))
	}
	for k, v := range fa {
		if !bytes.Equal(v, fb[k]) {
			t.Errorf("%s differs", k)
		}
	}
}

func TestImportErrors(t *testing.T) {
	dir := t.TempDir()
	// Not a .PhA.
	bad := filepath.Join(dir, "notes.PhA")
	os.WriteFile(bad, []byte("hello, this is not a FotoLibro file"), 0o644)
	_, err := Import(context.Background(), bad, filepath.Join(dir, "out"), testOptions())
	if ErrorCode(err) != CodeNotPhA || !strings.Contains(err.Error(), "not a FotoLibro book") {
		t.Fatalf("not a PhA: %v", err)
	}
	// Damaged: a valid signature and nothing else.
	dam := filepath.Join(dir, "damaged.PhA")
	os.WriteFile(dam, append([]byte(pha.Magic), make([]byte, 40)...), 0o644)
	_, err = Import(context.Background(), dam, filepath.Join(dir, "out"), testOptions())
	if c := ErrorCode(err); c != CodeDamaged {
		t.Fatalf("damaged: %v (%s)", err, c)
	}
	src := filepath.Join(samplesDir(t), "T02_noblack.PhA")
	// Existing destination without Replace.
	os.Mkdir(filepath.Join(dir, "taken"), 0o755)
	_, err = Import(context.Background(), src, filepath.Join(dir, "taken"), testOptions())
	if ErrorCode(err) != CodeExists {
		t.Fatalf("exists: %v", err)
	}
	// Replace keeps nothing of the old folder.
	os.WriteFile(filepath.Join(dir, "taken", "old.txt"), []byte("x"), 0o644)
	opt := testOptions()
	opt.Replace = true
	if _, err := Import(context.Background(), src, filepath.Join(dir, "taken"), opt); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "taken", "old.txt")); err == nil {
		t.Fatal("replace must remove the old project")
	}
	// Cancelled: no folder and no temporary leftovers.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Import(ctx, src, filepath.Join(dir, "cancelled"), testOptions())
	if ErrorCode(err) != CodeCanceled {
		t.Fatalf("cancel: %v", err)
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".pliego") || e.Name() == "cancelled" {
			t.Fatalf("leftover %s", e.Name())
		}
	}
}

// report.yaml is valid YAML that round-trips into the Report struct.
func TestReportYAML(t *testing.T) {
	im := importSample(t, "T11a_bright", testOptions())
	data, err := os.ReadFile(filepath.Join(im.dir, "import", "report.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var r Report
	if err := yaml.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	if r.Summary.Spreads != 13 || r.Summary.Photos != 1 || r.Release.Mode != "current" || r.Source.SHA256 == "" || len(r.Summary.Messages) == 0 {
		t.Fatalf("report %+v", r.Summary)
	}
	if !strings.Contains(im.res.Report.Text(), "13 spreads (20 pages)") {
		t.Fatal(im.res.Report.Text())
	}
}
