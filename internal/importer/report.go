package importer

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"pliego/internal/model"
	"pliego/internal/yamlio"
)

// Report is import/report.yaml: what was mapped, baked and dropped, plus a
// plain-language summary that both the CLI and the web UI show.
type Report struct {
	PliegoImport int             `yaml:"pliego_import" json:"pliego_import"`
	Title        string          `yaml:"title" json:"title"`
	Source       ReportSource    `yaml:"source" json:"source"`
	Imported     string          `yaml:"imported" json:"imported"`
	Importer     ReportImporter  `yaml:"importer" json:"importer"`
	Container    ReportContainer `yaml:"container" json:"container"`
	Release      ReportRelease   `yaml:"release" json:"release"`
	Product      ReportProduct   `yaml:"product" json:"product"`
	Summary      ReportSummary   `yaml:"summary" json:"summary"`
	Spreads      []ReportSpread  `yaml:"spreads" json:"spreads"`
	Photos       []ReportFile    `yaml:"photos" json:"photos"`
	Masks        []ReportFile    `yaml:"masks,omitempty" json:"masks,omitempty"`
	Cliparts     []ReportFile    `yaml:"cliparts,omitempty" json:"cliparts,omitempty"`
	Fonts        []ReportFont    `yaml:"fonts" json:"fonts"`
	Elements     []ReportElement `yaml:"elements" json:"elements"`
	Dropped      []ReportDropped `yaml:"dropped" json:"dropped"`
	Warnings     []string        `yaml:"warnings,omitempty" json:"warnings,omitempty"`
	Check        ReportCheck     `yaml:"check" json:"check"`
}

// ReportSource is the imported file.
type ReportSource struct {
	Name   string `yaml:"name" json:"name"`
	Path   string `yaml:"path,omitempty" json:"path,omitempty"`
	Bytes  int64  `yaml:"bytes" json:"bytes"`
	SHA256 string `yaml:"sha256" json:"sha256"`
}

// ReportImporter identifies the importer.
type ReportImporter struct {
	Version string `yaml:"version" json:"version"`
	SpecRev string `yaml:"spec_rev" json:"spec_rev"`
}

// ReportContainer describes the .PhA container.
type ReportContainer struct {
	Magic       string   `yaml:"magic" json:"magic"`
	FileVersion uint32   `yaml:"file_version" json:"file_version"`
	Unk0C       uint32   `yaml:"unk_0x0C" json:"unk_0x0C"`
	Unk10       uint32   `yaml:"unk_0x10" json:"unk_0x10"`
	Layout      string   `yaml:"layout" json:"layout"`
	Records     int      `yaml:"records" json:"records"`
	MaxRelease  uint32   `yaml:"max_release" json:"max_release"`
	Problems    []string `yaml:"problems,omitempty" json:"problems,omitempty"`
}

// ReportRelease is the release view that was imported.
type ReportRelease struct {
	Mode  string `yaml:"mode" json:"mode"`
	Limit uint32 `yaml:"limit" json:"limit"`
	View  string `yaml:"view" json:"view"`
}

// ReportProduct is the FotoLibro product.
type ReportProduct struct {
	ID      int    `yaml:"id" json:"id"`
	Name    string `yaml:"name,omitempty" json:"name,omitempty"`
	CoverID int    `yaml:"cover_id" json:"cover_id"`
	From    string `yaml:"from" json:"from"`
	Spine   string `yaml:"spine" json:"spine"`
}

// ReportSummary counts what was imported, in plain words too.
type ReportSummary struct {
	Spreads         int            `yaml:"spreads" json:"spreads"`
	Pages           int            `yaml:"pages" json:"pages"`
	Elements        map[string]int `yaml:"elements" json:"elements"`
	Photos          int            `yaml:"photos" json:"photos"`
	PhotoFiles      int            `yaml:"photo_files" json:"photo_files"`
	PhotosIdentical bool           `yaml:"photos_identical" json:"photos_identical"`
	Texts           int            `yaml:"texts" json:"texts"`
	Placeholders    int            `yaml:"placeholders" json:"placeholders"`
	Live            int            `yaml:"live" json:"live"`
	Baked           int            `yaml:"baked" json:"baked"`
	Dropped         int            `yaml:"dropped" json:"dropped"`
	MissingFonts    []string       `yaml:"missing_fonts" json:"missing_fonts"`
	Messages        []string       `yaml:"messages" json:"messages"`
}

// ReportSpread is one spread.
type ReportSpread struct {
	ID       string `yaml:"id" json:"id"`
	Type     string `yaml:"type" json:"type"`
	Label    string `yaml:"label" json:"label"`
	Pha      uint32 `yaml:"pha" json:"pha"`
	Elements int    `yaml:"elements" json:"elements"`
	Thumb    string `yaml:"thumb,omitempty" json:"thumb,omitempty"`
}

// ReportFile is an original file (photo, mask, clipart) kept byte for byte.
type ReportFile struct {
	File      string   `yaml:"file" json:"file"`
	Pha       []uint32 `yaml:"pha" json:"pha"`
	Original  string   `yaml:"original,omitempty" json:"original,omitempty"`
	Bytes     int64    `yaml:"bytes" json:"bytes"`
	SHA256    string   `yaml:"sha256" json:"sha256"`
	Identical bool     `yaml:"identical" json:"identical"`
	UsedBy    []string `yaml:"used_by" json:"used_by"`
}

// ReportFont is one font family.
type ReportFont struct {
	Family   string   `yaml:"family" json:"family"`
	Variants []string `yaml:"variants" json:"variants"`
	Status   string   `yaml:"status" json:"status"` // copied | system | missing
	Source   string   `yaml:"source,omitempty" json:"source,omitempty"`
	Files    []string `yaml:"files,omitempty" json:"files,omitempty"`
	Note     string   `yaml:"note,omitempty" json:"note,omitempty"`
	UsedBy   []string `yaml:"used_by" json:"used_by"`
}

// ReportElement is the decision for one imported element.
type ReportElement struct {
	Spread  string   `yaml:"spread" json:"spread"`
	Element string   `yaml:"element" json:"element"`
	Pha     uint32   `yaml:"pha" json:"pha"`
	Class   string   `yaml:"class" json:"class"`
	Type    string   `yaml:"type" json:"type"`
	Result  string   `yaml:"result" json:"result"` // live | baked | placeholder
	Reason  string   `yaml:"reason,omitempty" json:"reason,omitempty"`
	Notes   []string `yaml:"notes,omitempty" json:"notes,omitempty"`
}

// ReportDropped is something that was not imported, and why.
type ReportDropped struct {
	Pha    uint32 `yaml:"pha,omitempty" json:"pha,omitempty"`
	Class  string `yaml:"class,omitempty" json:"class,omitempty"`
	Name   string `yaml:"name,omitempty" json:"name,omitempty"`
	Spread string `yaml:"spread,omitempty" json:"spread,omitempty"`
	What   string `yaml:"what,omitempty" json:"what,omitempty"`
	Count  int    `yaml:"count,omitempty" json:"count,omitempty"`
	Reason string `yaml:"reason" json:"reason"`
}

// ReportCheck is the result of `pliego check` on the new project.
type ReportCheck struct {
	Errors   int `yaml:"errors" json:"errors"`
	Warnings int `yaml:"warnings" json:"warnings"`
	Notes    int `yaml:"notes" json:"notes"`
	// Items lists the errors and warnings in plain language, so the result
	// screen can show what the project card will flag.
	Items []ReportCheckItem `yaml:"items,omitempty" json:"items,omitempty"`
}

// ReportCheckItem is one error or warning of the check.
type ReportCheckItem struct {
	Level   string `yaml:"level" json:"level"`
	Spread  string `yaml:"spread,omitempty" json:"spread,omitempty"`
	Element string `yaml:"element,omitempty" json:"element,omitempty"`
	Message string `yaml:"message" json:"message"`
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// summarize fills the counts and the plain-language messages.
func (r *Report) summarize() {
	s := &r.Summary
	s.Elements = map[string]int{}
	s.MissingFonts = []string{}
	for _, e := range r.Elements {
		kind := e.Type
		if e.Result == "placeholder" {
			kind = "placeholder"
		}
		if strings.HasPrefix(kind, "x-") {
			kind = "other"
		}
		s.Elements[kind]++
		switch {
		case e.Result == "placeholder":
			s.Placeholders++
		case e.Result == "baked":
			s.Baked++
		default:
			s.Live++
		}
		if e.Type == "photo" && e.Result != "placeholder" {
			s.Photos++
		}
		if e.Type == "text" {
			s.Texts++
		}
	}
	s.PhotoFiles = len(r.Photos)
	s.PhotosIdentical = true
	for _, p := range append(append(append([]ReportFile{}, r.Photos...), r.Masks...), r.Cliparts...) {
		if !p.Identical {
			s.PhotosIdentical = false
		}
	}
	for _, d := range r.Dropped {
		if d.Pha != 0 {
			s.Dropped++
		}
	}
	for _, f := range r.Fonts {
		if f.Status == "missing" {
			s.MissingFonts = append(s.MissingFonts, f.Family)
		}
	}

	var m []string
	m = append(m, fmt.Sprintf("%s (%s) were imported.", plural(s.Spreads, "spread", "spreads"), plural(s.Pages, "page", "pages")))
	if s.PhotoFiles > 0 {
		// The count matches the "photos" tile (photos placed in the book);
		// the number of files follows when a photo is used more than once.
		photos := plural(s.Photos, "photo", "photos")
		if s.Photos > s.PhotoFiles {
			photos += " (" + plural(s.PhotoFiles, "file", "different files") + ")"
		}
		switch {
		case !s.PhotosIdentical:
			m = append(m, "Some photos could not be kept byte for byte; see the photo list.")
		case s.Photos == 1:
			m = append(m, "The photo was kept exactly as the original file (checked byte for byte).")
		default:
			m = append(m, fmt.Sprintf("All %s were kept exactly as the original files (checked byte for byte).", photos))
		}
	}
	if s.Texts > 0 {
		m = append(m, fmt.Sprintf("%s kept with their fonts, sizes, colours and alignment.", plural(s.Texts, "text was", "texts were")))
	}
	if len(r.Masks) > 0 {
		m = append(m, fmt.Sprintf("%s kept unchanged.", plural(len(r.Masks), "photo mask was", "photo masks were")))
	}
	if s.Placeholders > 0 {
		m = append(m, fmt.Sprintf("%s imported as empty photo frames.", plural(s.Placeholders, "empty photo slot was", "empty photo slots were")))
	}
	if s.Baked == 0 {
		m = append(m, "Pliego draws every item itself; none needed FotoLibro's picture.")
	} else {
		m = append(m, fmt.Sprintf("%s shown with FotoLibro's own picture of it, because Pliego cannot draw it exactly yet. It looks the same as in FotoLibro.", plural(s.Baked, "item is", "items are")))
	}
	logo, codes := 0, 0
	for _, d := range r.Dropped {
		switch {
		case d.Class == "BarCodeBox":
			codes++
		case d.Name == "%LOGO%":
			logo++
		}
	}
	if logo+codes > 0 {
		var parts []string
		if logo > 0 {
			parts = append(parts, "the FotoPrix logo")
		}
		if codes > 0 {
			parts = append(parts, plural(codes, "envelope barcode", "envelope barcodes"))
		}
		m = append(m, "Removed "+strings.Join(parts, " and ")+": they belong to the print shop, not to your book.")
	}
	if len(s.MissingFonts) > 0 {
		m = append(m, "Missing fonts: "+strings.Join(s.MissingFonts, ", ")+". Texts in these fonts show FotoLibro's picture of the text until the font is installed.")
	}
	s.Messages = m
}

// writeReport writes import/report.yaml through the canonical writer.
func (im *imp) writeReport() error {
	var n yaml.Node
	if err := n.Encode(im.rep); err != nil {
		return err
	}
	root := &n
	if root.Kind == yaml.DocumentNode && len(root.Content) == 1 {
		root = root.Content[0]
	}
	root.HeadComment = "Import report written by the Pliego importer: what was mapped, shown with FotoLibro's picture\n" +
		"(render: baked) or dropped, and why. The web UI and `pliego import` both read this file."
	flowItems(root)
	data, err := yamlio.Encode(root)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(im.dir, "import", "report.yaml"), data, 0o644)
}

// flowItems writes list items of the long lists, and small maps, in flow style.
func flowItems(root *yaml.Node) {
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i].Value, root.Content[i+1]
		switch k {
		case "elements", "dropped", "spreads", "photos", "masks", "cliparts", "fonts":
			if v.Kind == yaml.SequenceNode {
				for _, it := range v.Content {
					setFlow(it)
				}
			}
		case "source", "importer", "release", "check":
			v.Style = yaml.FlowStyle
		case "summary":
			for j := 0; j+1 < len(v.Content); j += 2 {
				if v.Content[j].Value == "elements" || v.Content[j].Value == "missing_fonts" {
					v.Content[j+1].Style = yaml.FlowStyle
				}
			}
		}
	}
}

func setFlow(n *yaml.Node) {
	n.Style = yaml.FlowStyle
	for _, c := range n.Content {
		setFlow(c)
	}
}

// ReadReport reads a project's import/report.yaml as a generic value
// (ordered maps), for the API.
func ReadReport(projectDir string) (any, error) {
	data, err := os.ReadFile(filepath.Join(projectDir, "import", "report.yaml"))
	if err != nil {
		return nil, err
	}
	root, err := yamlio.Parse(data)
	if err != nil {
		return nil, err
	}
	return yamlio.ToAny(root), nil
}

func sortedKeys(m map[string]int) []string {
	k := make([]string, 0, len(m))
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return k
}

// Text renders the report summary for the command line, in the same words
// as the web UI.
func (r *Report) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Imported “%s” from %s", r.Title, r.Source.Name)
	if r.Product.Name != "" {
		fmt.Fprintf(&b, " (%s)", r.Product.Name)
	}
	b.WriteString("\n\n")
	for _, m := range r.Summary.Messages {
		b.WriteString("  • " + m + "\n")
	}
	var kinds []string
	for _, k := range sortedKeys(r.Summary.Elements) {
		kinds = append(kinds, fmt.Sprintf("%s %d", k, r.Summary.Elements[k]))
	}
	fmt.Fprintf(&b, "\nElements: %s\n", strings.Join(kinds, ", "))
	var baked []string
	for _, e := range r.Elements {
		if e.Result == "baked" {
			baked = append(baked, fmt.Sprintf("    %s/%s (%s): %s", e.Spread, e.Element, e.Type, e.Reason))
		}
	}
	if len(baked) > 0 {
		b.WriteString("Shown with FotoLibro's picture:\n" + strings.Join(baked, "\n") + "\n")
	}
	var dropped []string
	for _, d := range r.Dropped {
		if d.Pha != 0 {
			name := d.Name
			if name == "" {
				name = d.Class
			}
			dropped = append(dropped, fmt.Sprintf("    %s %d on %s: %s", name, d.Pha, d.Spread, d.Reason))
		}
	}
	if len(dropped) > 0 {
		b.WriteString("Removed:\n" + strings.Join(dropped, "\n") + "\n")
	}
	for _, w := range r.Warnings {
		b.WriteString("Note: " + w + "\n")
	}
	fmt.Fprintf(&b, "Check: %d errors, %d warnings\n", r.Check.Errors, r.Check.Warnings)
	for _, it := range r.Check.Items {
		if it.Level == model.LevelWarning {
			fmt.Fprintf(&b, "    %s/%s: %s\n", it.Spread, it.Element, it.Message)
		}
	}
	return b.String()
}
