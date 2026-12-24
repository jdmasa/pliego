package export

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"pliego/internal/project"
)

// copyProject copies a testdata project into a temporary folder.
func copyProject(t *testing.T, name string) string {
	t.Helper()
	src := filepath.Join("..", "..", "testdata", "export", name)
	dst := filepath.Join(t.TempDir(), name)
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		out := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(out, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func planFor(t *testing.T, dir string, in SettingsInput) *Plan {
	t.Helper()
	a, err := project.Analyze(dir, filepath.Base(dir), nil)
	if err != nil {
		t.Fatal(err)
	}
	return mustPlan(t, a, in)
}

// renderRGBA is a deterministic test "rendering" of a render: a gradient with
// a few half-transparent pixels.
func renderRGBA(r *Render) []byte {
	w, h := r.Px[0], r.Px[1]
	b := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 4
			b[i], b[i+1], b[i+2], b[i+3] = byte(x*7+r.N), byte(y*3), byte(x+y), 255
			if (x+y)%97 == 0 {
				b[i+3] = 128
			}
		}
	}
	return b
}

// sendRender PUTs a render in bands of h rows, then calls Done.
func sendRender(t *testing.T, j *Job, r *Render, band int) []FileInfo {
	t.Helper()
	data := renderRGBA(r)
	row := r.Px[0] * 4
	for y := 0; y < r.Px[1]; y += band {
		h := min(band, r.Px[1]-y)
		chunk := data[y*row : (y+h)*row]
		if err := j.PutRows(r.N, y, h, bytes.NewReader(chunk), int64(len(chunk))); err != nil {
			t.Fatalf("render %d rows %d+%d: %v", r.N, y, h, err)
		}
	}
	out, err := j.Done(r.N)
	if err != nil {
		t.Fatalf("done %d: %v", r.N, err)
	}
	return out
}

func apiCode(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func decodePNG(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestJobLifecycle(t *testing.T) {
	dir := copyProject(t, "export-fl20x15")
	plan := planFor(t, dir, SettingsInput{Preset: "fotoprix-fotolibro-20x15", DPI: ip(72), AddBlankSpreads: ip(3), Only: []string{"cover", "s01", "blank-1"}})
	m := NewManager("0.1.0", true)
	clock := time.Date(2026, 12, 16, 18, 30, 5, 0, time.Local)
	m.Now = func() time.Time { return clock }
	j, err := m.Create("fl", plan, plan.Preflight)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create("fl", plan, nil); apiCode(err) != "busy" {
		t.Fatalf("second job for the project: %v", err)
	}
	tmp := filepath.Join(dir, "exports", ".tmp-"+j.ID())
	if st, err := os.Stat(tmp); err != nil || !st.IsDir() {
		t.Fatal("no temp folder")
	}
	r0 := plan.Renders[0]
	// Order, size and repeat rules.
	full := renderRGBA(r0)
	row := r0.Px[0] * 4
	if err := j.PutRows(0, 10, 10, bytes.NewReader(full[10*row:20*row]), int64(10*row)); apiCode(err) != "out_of_order" {
		t.Fatalf("out of order: %v", err)
	}
	if err := j.PutRows(0, 0, 10, bytes.NewReader(full[:10*row-1]), int64(10*row-1)); apiCode(err) != "wrong_size" {
		t.Fatalf("wrong size: %v", err)
	}
	if err := j.PutRows(0, 0, 10, bytes.NewReader(full[:10*row-1]), -1); apiCode(err) != "wrong_size" {
		t.Fatalf("short body: %v", err)
	}
	if err := j.PutRows(0, 0, 2049, bytes.NewReader(nil), 0); apiCode(err) != "bad_request" {
		t.Fatalf("too many rows: %v", err)
	}
	if err := j.PutRows(1, 0, 10, bytes.NewReader(nil), 0); apiCode(err) != "wrong_size" && apiCode(err) != "out_of_order" {
		t.Fatalf("next render first: %v", err)
	}
	if _, err := j.Done(0); apiCode(err) != "out_of_order" {
		t.Fatalf("done too early: %v", err)
	}
	if err := j.PutRows(0, 0, 10, bytes.NewReader(full[:10*row]), int64(10*row)); err != nil {
		t.Fatal(err)
	}
	if err := j.PutRows(0, 0, 10, bytes.NewReader(full[:10*row]), int64(10*row)); err != nil {
		t.Fatalf("repeat must be ignored: %v", err)
	}
	if st := j.Status(); st.Current == nil || st.Current.NextY != 10 || st.RowsDone != 10 || st.State != StateRendering {
		t.Fatalf("status %+v", st)
	}
	for y := 10; y < r0.Px[1]; y += 37 {
		h := min(37, r0.Px[1]-y)
		if err := j.PutRows(0, y, h, bytes.NewReader(full[y*row:(y+h)*row]), int64(h*row)); err != nil {
			t.Fatal(err)
		}
	}
	out0, err := j.Done(0)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := j.Done(0)
	if len(again) != 1 || again[0] != out0[0] {
		t.Fatal("repeated done")
	}
	for _, r := range plan.Renders[1:] {
		sendRender(t, j, r, 100)
	}
	st, err := j.Finish()
	if err != nil {
		t.Fatal(err)
	}
	if st.State != StateDone || st.Folder == nil || *st.Folder != "20261216-183005-fotoprix-fotolibro-20x15" || st.Path == nil || st.Progress != 1 || len(st.Files) != 3 {
		t.Fatalf("finished %+v", st)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatal("temp folder left behind")
	}
	final := filepath.Join(dir, "exports", *st.Folder)
	// Files: pixels composited over white, sha256 and sizes as reported.
	for i, fi := range st.Files {
		data, err := os.ReadFile(filepath.Join(final, fi.File))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != fi.Sha256 || int64(len(data)) != fi.Bytes {
			t.Errorf("%s: hash or size differ", fi.File)
		}
		r := plan.Renders[i]
		img := decodePNG(t, filepath.Join(final, fi.File))
		src := renderRGBA(r)
		for _, p := range [][2]int{{0, 0}, {5, 3}, {96, 1}, {r.Px[0] - 1, r.Px[1] - 1}} {
			x, y := p[0], p[1]
			k := (y*r.Px[0] + x) * 4
			cr, cg, cb, _ := img.At(x, y).RGBA()
			a := uint32(src[k+3])
			want := func(c byte) uint32 { return (uint32(c)*a + 255*(255-a) + 127) / 255 }
			if cr>>8 != want(src[k]) || cg>>8 != want(src[k+1]) || cb>>8 != want(src[k+2]) {
				t.Errorf("%s pixel %v: %d %d %d", fi.File, p, cr>>8, cg>>8, cb>>8)
			}
		}
	}
	// export.yaml.
	data, err := os.ReadFile(filepath.Join(final, "export.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var man struct {
		PliegoExport int `yaml:"pliego_export"`
		Preset       struct{ ID string }
		Settings     struct {
			Format string
			DPI    int
			Color  string
			JPEG   map[string]any `yaml:"jpeg"`
		}
		Target struct {
			PageCount int    `yaml:"page_count"`
			CoverPx   []int  `yaml:"cover_px"`
			Mode      string `yaml:"mode"`
		}
		Files []struct {
			File        string
			Kind        string
			Px          []int
			MM          []float64
			CM          []float64
			DPI         int
			CoverRectPx []int `yaml:"cover_rect_px"`
			Bytes       int64
			Sha256      string
		}
		Preflight []struct{ Code, Level string }
	}
	if err := yaml.Unmarshal(data, &man); err != nil {
		t.Fatal(err)
	}
	if man.PliegoExport != 1 || man.Preset.ID != "fotoprix-fotolibro-20x15" || man.Settings.Format != "png" || man.Settings.DPI != 72 ||
		man.Settings.Color != "sRGB" || man.Settings.JPEG["subsampling"] != "4:4:4" || man.Target.PageCount != 26 || man.Target.Mode != "scale" {
		t.Errorf("manifest head %+v", man)
	}
	if len(man.Files) != 3 || man.Files[0].File != "00_cover.png" || man.Files[0].Kind != "cover" || len(man.Files[0].CoverRectPx) != 4 ||
		man.Files[1].File != "01_s01.png" || man.Files[1].CoverRectPx != nil || man.Files[1].CM[0] != 40 || man.Files[1].CM[1] != 15 ||
		man.Files[2].File != "11_blank-1.png" || man.Files[1].DPI != 72 {
		t.Errorf("manifest files %+v", man.Files)
	}
	for i, f := range man.Files {
		if f.Sha256 != st.Files[i].Sha256 || f.Bytes != st.Files[i].Bytes || f.Px[0] != st.Files[i].Px[0] {
			t.Errorf("manifest %s differs from the status", f.File)
		}
	}
	if len(man.Preflight) != len(plan.Preflight) {
		t.Errorf("manifest preflight %d items, plan %d", len(man.Preflight), len(plan.Preflight))
	}
	if !strings.Contains(string(data), "px: [") {
		t.Error("small lists should be in flow style")
	}
	// List and ZIP.
	l := List(dir)
	if len(l) != 1 || l[0].Name != *st.Folder || l[0].Files != 3 || l[0].Format != "png" || l[0].DPI != 72 {
		t.Errorf("list %+v", l)
	}
	ed, err := ExportDir(dir, *st.Folder)
	if err != nil {
		t.Fatal(err)
	}
	var zb bytes.Buffer
	if err := WriteZip(&zb, ed); err != nil {
		t.Fatal(err)
	}
	checkZip(t, zb.Bytes(), final, []string{"00_cover.png", "01_s01.png", "11_blank-1.png", "export.yaml"})
	for _, bad := range []string{"..", "../x", ".tmp-" + j.ID(), "20261216-183005-Foo", "20261216-183005-fotoprix-fotolibro-20x15/../.."} {
		if _, err := ExportDir(dir, bad); err == nil {
			t.Errorf("ExportDir accepted %q", bad)
		}
	}
	// A new job for the project is possible now; a finished job is only forgotten on cancel.
	if st := j.Cancel(); st.State != StateDone {
		t.Errorf("cancel of a finished job: %s", st.State)
	}
	if _, ok := m.Get(j.ID()); ok {
		t.Error("finished job not forgotten")
	}
	if _, err := os.Stat(filepath.Join(final, "00_cover.png")); err != nil {
		t.Error("files of a finished job were deleted")
	}
	// Second export in the same second gets a -2 suffix.
	j2, err := m.Create("fl", plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range plan.Renders {
		sendRender(t, j2, r, 2048)
	}
	st2, err := j2.Finish()
	if err != nil || *st2.Folder != "20261216-183005-fotoprix-fotolibro-20x15-2" {
		t.Fatalf("second folder: %v %+v", err, st2)
	}
}

func checkZip(t *testing.T, data []byte, dir string, names []string) {
	t.Helper()
	zr, err := zipReader(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) != len(names) {
		t.Fatalf("zip has %d files", len(zr.File))
	}
	for i, f := range zr.File {
		if f.Name != names[i] {
			t.Errorf("zip entry %d = %s want %s", i, f.Name, names[i])
		}
		wantMethod := uint16(8)
		if strings.HasSuffix(f.Name, ".png") {
			wantMethod = 0
		}
		if f.Method != wantMethod {
			t.Errorf("%s method %d", f.Name, f.Method)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(rc)
		rc.Close()
		want, _ := os.ReadFile(filepath.Join(dir, f.Name))
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs in the zip", f.Name)
		}
	}
}

func TestJobThreePiecesJoinExactly(t *testing.T) {
	dir := copyProject(t, "export-pb19")
	one := planFor(t, dir, SettingsInput{Preset: "fotoprix-probook-21x21", DPI: ip(100), Only: []string{"cover"}})
	three := planFor(t, dir, SettingsInput{Preset: "fotoprix-probook-21x21", DPI: ip(100), Only: []string{"cover"}, CoverLayout: sp("three")})
	m := NewManager("0.1.0", false)
	run := func(p *Plan) string {
		j, err := m.Create("pb", p, nil)
		if err != nil {
			t.Fatal(err)
		}
		sendRender(t, j, p.Renders[0], 300)
		st, err := j.Finish()
		if err != nil {
			t.Fatal(err)
		}
		if st.Path != nil {
			t.Error("path reported in server mode")
		}
		return filepath.Join(dir, "exports", *st.Folder)
	}
	d1 := run(one)
	time.Sleep(10 * time.Millisecond)
	d3 := run(three)
	whole := decodePNG(t, filepath.Join(d1, "00_cover.png"))
	x := 0
	for _, name := range []string{"00a_cover-back.png", "00b_cover-spine.png", "00c_cover-front.png"} {
		piece := decodePNG(t, filepath.Join(d3, name))
		b := piece.Bounds()
		if b.Dy() != whole.Bounds().Dy() {
			t.Fatalf("%s height %d", name, b.Dy())
		}
		for yy := 0; yy < b.Dy(); yy++ {
			for xx := 0; xx < b.Dx(); xx++ {
				if piece.At(xx, yy) != whole.At(x+xx, yy) {
					t.Fatalf("%s differs at %d,%d", name, xx, yy)
				}
			}
		}
		x += b.Dx()
	}
	if x != whole.Bounds().Dx() {
		t.Fatalf("pieces are %d px wide, the cover %d", x, whole.Bounds().Dx())
	}
}

func TestJobCancelAndAbandon(t *testing.T) {
	dir := copyProject(t, "export-fl20x15")
	plan := planFor(t, dir, SettingsInput{Preset: "fotoprix-fotolibro-20x15", DPI: ip(72), Only: []string{"s01"}})
	m := NewManager("0.1.0", true)
	now := time.Now()
	m.Now = func() time.Time { return now }
	j, err := m.Create("fl", plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(dir, "exports", ".tmp-"+j.ID())
	r := plan.Renders[0]
	row := r.Px[0] * 4
	if err := j.PutRows(0, 0, 5, bytes.NewReader(make([]byte, 5*row)), int64(5*row)); err != nil {
		t.Fatal(err)
	}
	st := j.Cancel()
	if st.State != StateCanceled {
		t.Fatalf("state %s", st.State)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatal("temp folder not removed on cancel")
	}
	if err := j.PutRows(0, 5, 5, bytes.NewReader(make([]byte, 5*row)), int64(5*row)); apiCode(err) != "gone" {
		t.Fatalf("rows after cancel: %v", err)
	}
	if _, err := j.Finish(); apiCode(err) != "gone" {
		t.Fatalf("finish after cancel: %v", err)
	}
	// A stale temp folder is removed when the next job starts.
	os.MkdirAll(filepath.Join(dir, "exports", ".tmp-0123"), 0o755)
	j2, err := m.Create("fl", plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "exports", ".tmp-0123")); !os.IsNotExist(err) {
		t.Error("stale temp folder kept")
	}
	// Abandoned after 10 minutes without a request.
	now = now.Add(AbandonAfter + time.Second)
	m.Sweep()
	st2 := j2.Status()
	if st2.State != StateFailed || st2.Error == nil || st2.Error.Code != "abandoned" {
		t.Fatalf("abandoned: %+v", st2)
	}
	if _, err := os.Stat(filepath.Join(dir, "exports", ".tmp-"+j2.ID())); !os.IsNotExist(err) {
		t.Error("temp folder of an abandoned job kept")
	}
	// Forgotten an hour later.
	now = now.Add(ForgetAfter + time.Second)
	m.Sweep()
	if _, ok := m.Get(j2.ID()); ok {
		t.Error("old job not forgotten")
	}
	// Server-wide limit: 2 active jobs.
	p2 := planFor(t, copyProject(t, "export-pb19"), SettingsInput{Preset: "generic-bleed", DPI: ip(72)})
	p3 := planFor(t, copyProject(t, "export-fl20x15"), SettingsInput{Preset: "generic-bleed", DPI: ip(72)})
	if _, err := m.Create("a", p2, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create("b", p3, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create("c", plan, nil); apiCode(err) != "busy" {
		t.Fatalf("third job: %v", err)
	}
}

func TestCompositeRows(t *testing.T) {
	src := []byte{10, 20, 30, 255, 0, 0, 0, 0, 200, 100, 0, 128}
	dst := make([]byte, 9)
	compositeRows(dst, src)
	want := []byte{10, 20, 30, 255, 255, 255, byte((200*128 + 255*127 + 127) / 255), byte((100*128 + 255*127 + 127) / 255), byte((255*127 + 127) / 255)}
	if !bytes.Equal(dst, want) {
		t.Fatalf("%v want %v", dst, want)
	}
}

func zipReader(data []byte) (*zip.Reader, error) {
	return zip.NewReader(bytes.NewReader(data), int64(len(data)))
}
