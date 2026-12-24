package export

import (
	"archive/zip"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"pliego/internal/i18n"
	"pliego/internal/project"
)

func r3(x float64) float64 { return math.Round(x*1000) / 1000 }

func r3s(v ...float64) []float64 {
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = r3(x)
	}
	return out
}

type manifestFile struct {
	File      string    `yaml:"file"`
	Label     string    `yaml:"label"` // what the image is in the product (render target_label)
	Kind      string    `yaml:"kind"`
	SID       *string   `yaml:"sid"`
	SourceRev string    `yaml:"source_rev,omitempty"`
	Mode      string    `yaml:"mode"`
	K         float64   `yaml:"k"`
	Piece     string    `yaml:"piece"`
	Px        [2]int    `yaml:"px"`
	MM        []float64 `yaml:"mm"`
	CM        []float64 `yaml:"cm"`
	DPI       int       `yaml:"dpi"`
	// ActualMM is the size the pixels make at this dpi (cover pieces only: a piece
	// follows the cuts of the one cover image, so it can differ from mm by 1 px).
	ActualMM    []float64 `yaml:"actual_mm,omitempty"`
	ActualCM    []float64 `yaml:"actual_cm,omitempty"`
	CoverRectPx []int     `yaml:"cover_rect_px,omitempty"`
	CoverRectMM []float64 `yaml:"cover_rect_mm,omitempty"`
	Bytes       int64     `yaml:"bytes"`
	Sha256      string    `yaml:"sha256"`
}

type manifestItem struct {
	Code    string  `yaml:"code"`
	Level   string  `yaml:"level"`
	Source  string  `yaml:"source,omitempty"` // "browser" for the browser's findings
	Where   string  `yaml:"where"`
	Element *string `yaml:"element,omitempty"`
	Message string  `yaml:"message"`
}

type manifest struct {
	PliegoExport int               `yaml:"pliego_export"`
	Created      string            `yaml:"created"`
	App          map[string]string `yaml:"app"`
	Project      struct {
		ID      string `yaml:"id"`
		Title   string `yaml:"title"`
		BookRev string `yaml:"book_rev"`
	} `yaml:"project"`
	Preset struct {
		ID       string `yaml:"id"`
		Name     string `yaml:"name"`
		Provider string `yaml:"provider"`
	} `yaml:"preset"`
	Settings struct {
		Format          string         `yaml:"format"`
		DPI             int            `yaml:"dpi"`
		Mapping         string         `yaml:"mapping,omitempty"`
		CoverLayout     string         `yaml:"cover_layout"`
		CoverHinges     bool           `yaml:"cover_hinges"`
		Endpapers       string         `yaml:"endpapers"`
		AddBlankSpreads int            `yaml:"add_blank_spreads"`
		SpineMM         *float64       `yaml:"spine_mm"`
		EdgeTolerance   float64        `yaml:"edge_tolerance"`
		Only            []string       `yaml:"only,omitempty"`
		Book            *BookArea      `yaml:"book,omitempty"`
		Color           string         `yaml:"color"`
		PNG             map[string]any `yaml:"png"`
		JPEG            map[string]any `yaml:"jpeg"`
		TIFF            map[string]any `yaml:"tiff"`
	} `yaml:"settings"`
	Product *ProductGeometry `yaml:"product"`
	Book    struct {
		PageCount int       `yaml:"page_count"`
		PageMM    []float64 `yaml:"page_mm"`
		BleedMM   float64   `yaml:"bleed_mm"`
		CoverMM   *struct {
			Layout string    `yaml:"layout"`
			Panel  []float64 `yaml:"panel"`
			Spine  float64   `yaml:"spine"`
			Bleed  float64   `yaml:"bleed"`
		} `yaml:"cover_mm"`
	} `yaml:"book"`
	Target struct {
		PageCount int       `yaml:"page_count"`
		SpineMM   *float64  `yaml:"spine_mm"`
		InnerMM   []float64 `yaml:"inner_mm,omitempty"`
		InnerPx   []int     `yaml:"inner_px,omitempty"`
		CoverMM   []float64 `yaml:"cover_mm,omitempty"`
		CoverPx   []int     `yaml:"cover_px,omitempty"`
		Mode      string    `yaml:"mode"`
	} `yaml:"target"`
	Files     []manifestFile `yaml:"files"`
	Preflight []manifestItem `yaml:"preflight"`
}

// Manifest builds export.yaml (§10.2) from the plan and the written files.
func Manifest(plan *Plan, outputs map[int][]FileInfo, confirmed []PreflightItem, created time.Time, version string) ([]byte, error) {
	s := plan.Settings
	var m manifest
	m.PliegoExport = 1
	m.Created = created.Format(time.RFC3339)
	m.App = map[string]string{"name": "pliego", "version": version}
	m.Project.ID, m.Project.Title, m.Project.BookRev = plan.Project, plan.Title, plan.BookRev
	m.Preset.ID, m.Preset.Name, m.Preset.Provider = plan.Preset.ID, plan.Preset.Name, plan.Preset.Provider
	ms := &m.Settings
	ms.Format, ms.DPI, ms.Mapping, ms.CoverLayout, ms.CoverHinges = s.Format, s.DPI, s.Mapping, s.CoverLayout, s.CoverHinges
	ms.Endpapers, ms.AddBlankSpreads, ms.SpineMM, ms.EdgeTolerance = s.Endpapers, s.AddBlankSpreads, s.SpineMM, s.EdgeTolerance
	ms.Only, ms.Book, ms.Color = s.Only, s.Book, "sRGB"
	ms.PNG = map[string]any{"srgb_chunk": true}
	ms.JPEG = map[string]any{"quality": 100, "subsampling": "4:4:4"}
	ms.TIFF = map[string]any{"compression": "none"}
	m.Product = plan.Product
	b := plan.Book
	m.Book.PageCount, m.Book.PageMM, m.Book.BleedMM = b.PageCount, r3s(b.Page[0], b.Page[1]), b.Bleed
	if c := b.Cover; c != nil {
		m.Book.CoverMM = &struct {
			Layout string    `yaml:"layout"`
			Panel  []float64 `yaml:"panel"`
			Spine  float64   `yaml:"spine"`
			Bleed  float64   `yaml:"bleed"`
		}{c.Layout, r3s(c.Width, c.Height), r3(c.Spine), c.Bleed}
	}
	t := plan.Target
	m.Target.PageCount, m.Target.SpineMM, m.Target.Mode = t.PageCount, t.SpineMM, t.Mode
	if t.InnerMM != nil {
		m.Target.InnerMM = r3s(t.InnerMM[0], t.InnerMM[1])
		m.Target.InnerPx = []int{t.InnerPx[0], t.InnerPx[1]}
	}
	if t.CoverMM != nil {
		m.Target.CoverMM = r3s(t.CoverMM[0], t.CoverMM[1])
		m.Target.CoverPx = []int{t.CoverPx[0], t.CoverPx[1]}
	}
	m.Files = []manifestFile{}
	for _, r := range plan.Renders {
		infos := outputs[r.N]
		for i, o := range r.Outputs {
			if i >= len(infos) {
				return nil, fmt.Errorf("render %d: file %s was not written", r.N, o.File)
			}
			fi := infos[i]
			f := manifestFile{File: o.File, Label: r.TargetLabel, Kind: r.Kind, SID: r.SID, SourceRev: r.sourceRev, Mode: r.Mode,
				K: math.Round(r.K*1e6) / 1e6, Piece: o.Piece, Px: fi.Px, MM: r3s(o.MM[0], o.MM[1]),
				CM: r3s(o.MM[0]/10, o.MM[1]/10), DPI: s.DPI, Bytes: fi.Bytes, Sha256: fi.Sha256}
			if r.Kind == "cover" {
				f.CoverRectPx = []int{o.Rect[0], o.Rect[1], o.Rect[2], o.Rect[3]}
				f.CoverRectMM = r3s(o.MMRect[0], o.MMRect[1], o.MMRect[2], o.MMRect[3])
				if o.Piece != "whole" {
					aw, ah := float64(fi.Px[0])*25.4/float64(s.DPI), float64(fi.Px[1])*25.4/float64(s.DPI)
					f.ActualMM, f.ActualCM = r3s(aw, ah), r3s(aw/10, ah/10)
				}
			}
			m.Files = append(m.Files, f)
		}
	}
	m.Preflight = []manifestItem{}
	for _, it := range confirmed {
		src := ""
		if it.Source == "browser" {
			src = "browser"
		}
		m.Preflight = append(m.Preflight, manifestItem{it.Code, it.Level, src, it.Where, it.Element, it.Message})
	}
	var node yaml.Node
	if err := node.Encode(&m); err != nil {
		return nil, err
	}
	flowLeaves(&node)
	var sb strings.Builder
	enc := yaml.NewEncoder(&sb)
	enc.SetIndent(2)
	if err := enc.Encode(&node); err != nil {
		return nil, err
	}
	enc.Close()
	return []byte(sb.String()), nil
}

// flowLeaves writes sequences of scalars and small scalar maps in flow style.
func flowLeaves(n *yaml.Node) {
	for _, c := range n.Content {
		flowLeaves(c)
	}
	if n.Kind != yaml.SequenceNode && n.Kind != yaml.MappingNode {
		return
	}
	for _, c := range n.Content {
		if c.Kind != yaml.ScalarNode {
			return
		}
	}
	if n.Kind == yaml.MappingNode && len(n.Content) > 8 {
		return
	}
	n.Style = yaml.FlowStyle
}

// NameRe is the form of an export folder name (§9.1).
var NameRe = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[a-z0-9-]{1,60}(-[0-9]+)?$`)

// ErrNoExport is returned for a name that is not an export folder.
var ErrNoExport = errors.New("no such export")

// ExportDir returns the folder of a finished export (it must hold export.yaml).
func ExportDir(projectDir, name string) (string, error) {
	if !NameRe.MatchString(name) {
		return "", ErrNoExport
	}
	dir := filepath.Join(projectDir, ExportsDir, name)
	if !insideProject(projectDir, dir) {
		return "", ErrNoExport
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return "", ErrNoExport
	}
	if st, err := os.Lstat(filepath.Join(dir, "export.yaml")); err != nil || !st.Mode().IsRegular() {
		return "", ErrNoExport
	}
	return dir, nil
}

// ExportSummary is one finished export (§9.3).
type ExportSummary struct {
	Name       string `json:"name"`
	Created    string `json:"created"`
	Preset     string `json:"preset"`
	PresetName string `json:"preset_name"`
	Format     string `json:"format"`
	DPI        int    `json:"dpi"`
	Files      int    `json:"files"`
	Bytes      int64  `json:"bytes"`
	// What makes this export different from the others (dialog list).
	CoverLayout     string `json:"cover_layout"`
	CoverHinges     bool   `json:"cover_hinges"`
	Endpapers       string `json:"endpapers"`
	AddBlankSpreads int    `json:"add_blank_spreads"`
	Mapping         string `json:"mapping"`
	Mode            string `json:"mode"`
	PageCount       int    `json:"page_count"`
}

// DeleteExport removes a finished export folder. The folder is first renamed
// to a temp name, so a folder in use is never left half deleted; leftovers of a
// failed removal are temp folders that CleanStale removes later.
func DeleteExport(projectDir, name string) error {
	dir, err := ExportDir(projectDir, name)
	if err != nil {
		return err
	}
	trash := filepath.Join(projectDir, ExportsDir, tmpPrefix+"del-"+name)
	if err := os.Rename(dir, trash); err != nil {
		return i18n.Errorf("the folder is in use (close the files or the folder window first): %w", err)
	}
	return os.RemoveAll(trash)
}

// List returns the finished exports of a project, newest first.
func List(projectDir string) []ExportSummary {
	out := []ExportSummary{}
	ents, err := os.ReadDir(filepath.Join(projectDir, ExportsDir))
	if err != nil {
		return out
	}
	for _, de := range ents {
		dir, err := ExportDir(projectDir, de.Name())
		if err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, "export.yaml"))
		if err != nil {
			continue
		}
		var m struct {
			Created string `yaml:"created"`
			Preset  struct {
				ID   string `yaml:"id"`
				Name string `yaml:"name"`
			} `yaml:"preset"`
			Settings struct {
				Format          string `yaml:"format"`
				DPI             int    `yaml:"dpi"`
				CoverLayout     string `yaml:"cover_layout"`
				CoverHinges     bool   `yaml:"cover_hinges"`
				Endpapers       string `yaml:"endpapers"`
				AddBlankSpreads int    `yaml:"add_blank_spreads"`
				Mapping         string `yaml:"mapping"`
			} `yaml:"settings"`
			Target struct {
				PageCount int    `yaml:"page_count"`
				Mode      string `yaml:"mode"`
			} `yaml:"target"`
			Files []struct {
				Bytes int64 `yaml:"bytes"`
			} `yaml:"files"`
		}
		if yaml.Unmarshal(data, &m) != nil {
			continue
		}
		st := m.Settings
		s := ExportSummary{Name: de.Name(), Created: m.Created, Preset: m.Preset.ID, PresetName: m.Preset.Name,
			Format: st.Format, DPI: st.DPI, Files: len(m.Files), CoverLayout: st.CoverLayout, CoverHinges: st.CoverHinges,
			Endpapers: st.Endpapers, AddBlankSpreads: st.AddBlankSpreads, Mapping: st.Mapping,
			Mode: m.Target.Mode, PageCount: m.Target.PageCount}
		for _, f := range m.Files {
			s.Bytes += f.Bytes
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out
}

// WriteZip streams the files of an export folder (name order, export.yaml
// included): PNG and JPEG stored, everything else deflated (BestSpeed).
func WriteZip(w io.Writer, dir string) error {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var names []string
	for _, de := range ents {
		if de.Type().IsRegular() && !strings.HasPrefix(de.Name(), ".") {
			names = append(names, de.Name())
		}
	}
	sort.Strings(names)
	zw := zip.NewWriter(w)
	zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(out, flate.BestSpeed)
	})
	for _, name := range names {
		path := filepath.Join(dir, name)
		st, err := os.Stat(path)
		if err != nil {
			return err
		}
		h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: st.ModTime()}
		h.SetMode(0o644)
		switch strings.ToLower(filepath.Ext(name)) {
		case ".png", ".jpg", ".jpeg":
			h.Method = zip.Store
		}
		fw, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		_, err = io.Copy(fw, f)
		f.Close()
		if err != nil {
			return err
		}
	}
	return zw.Close()
}

// insideProject reports whether path (resolved through symlinks) is inside
// the project folder.
func insideProject(projectDir, path string) bool {
	base, err := filepath.EvalSymlinks(projectDir)
	if err != nil {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	return project.Within(base, real) && real != base
}
