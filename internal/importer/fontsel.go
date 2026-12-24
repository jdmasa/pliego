package importer

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"pliego/internal/fonts"
)

// fontUse collects how a family is used by the imported texts.
type fontUse struct {
	family      string
	variants    map[string]bool
	usedBy      []string
	metricsOnly bool
}

// coreFonts are OS fonts that are referenced by name and never copied
// (architecture §5.3).
var coreFonts = []string{"arial", "times new roman", "verdana", "tahoma", "courier new", "georgia",
	"trebuchet ms", "comic sans ms", "wingdings", "calibri", "segoe", "cambria", "consolas", "impact",
	"lucida", "palatino linotype", "symbol", "webdings", "ms sans serif", "ms serif"}

func isCoreFont(family string) bool {
	f := strings.ToLower(family)
	for _, c := range coreFonts {
		if f == c || strings.HasPrefix(f, c+" ") || (c == "segoe" && strings.HasPrefix(f, "segoe")) {
			return true
		}
	}
	return false
}

func variantName(bold, italic bool) string {
	switch {
	case bold && italic:
		return "bold italic"
	case bold:
		return "bold"
	case italic:
		return "italic"
	}
	return "regular"
}

// shouldCopy decides whether a local font goes into the project's fonts/
// folder: FotoPrix fonts and user-installed fonts are copied, OS core fonts
// and fonts in the system folder are referenced by name.
func shouldCopy(ref fonts.FaceRef, family string) bool {
	if isCoreFont(family) || ref.Path == "" {
		return false
	}
	if ref.Source == fonts.SourceFotoPrix {
		return true
	}
	if w := os.Getenv("WINDIR"); w != "" && within(filepath.Join(w, "Fonts"), ref.Path) {
		return false
	}
	if home, err := os.UserHomeDir(); err == nil && within(home, ref.Path) {
		return true // per-user install (e.g. %LOCALAPPDATA%\Microsoft\Windows\Fonts)
	}
	return false
}

func within(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// resolveFonts records every family and face the texts use, copies the
// fonts that must travel with the project and lists missing families
// (stage "fonts"). Downloading fonts is a later milestone.
func (im *imp) resolveFonts() error {
	for _, p := range im.spreads {
		for _, ep := range p.els {
			for _, fk := range ep.fonts {
				u := im.fontUses[fk.Family]
				if u == nil {
					u = &fontUse{family: fk.Family, variants: map[string]bool{}, metricsOnly: true}
					im.fontUses[fk.Family] = u
					im.fontOrder = append(im.fontOrder, fk.Family)
				}
				u.variants[variantName(fk.Bold, fk.Italic)] = true
				if !fk.MetricsOnly {
					u.metricsOnly = false
				}
				ref := p.id + "/" + ep.id
				if len(u.usedBy) == 0 || u.usedBy[len(u.usedBy)-1] != ref {
					u.usedBy = append(u.usedBy, ref)
				}
			}
		}
	}
	total := len(im.fontOrder)
	im.progress(StageFonts, 0, total)
	var licences []string
	for i, fam := range im.fontOrder {
		if err := im.canceled(); err != nil {
			return err
		}
		u := im.fontUses[fam]
		rf := &ReportFont{Family: fam, UsedBy: u.usedBy}
		for v := range u.variants {
			rf.Variants = append(rf.Variants, v)
		}
		sort.Strings(rf.Variants)
		if u.metricsOnly {
			rf.Note = "only used by empty lines"
		}
		var refs []fonts.FaceRef
		if im.opt.Fonts != nil {
			refs = im.opt.Fonts(fam)
		}
		switch {
		case len(refs) == 0:
			rf.Status = "missing"
		case shouldCopy(refs[0], fam):
			rf.Status, rf.Source = "copied", refs[0].Source
			seen := map[string]bool{}
			for _, r := range refs {
				if seen[r.Path] {
					continue
				}
				seen[r.Path] = true
				rel, err := im.copyFont(r.Path)
				if err != nil {
					return fmt.Errorf("copying font %s: %w", r.Path, err)
				}
				rf.Files = append(rf.Files, rel)
				licences = append(licences, fmt.Sprintf("| %s | `%s` | %s (%s) |", fam, rel, r.Path, r.Source))
			}
		default:
			rf.Status, rf.Source = "system", refs[0].Source
		}
		if len(refs) > 0 {
			for v := range u.variants {
				bold, italic := strings.Contains(v, "bold"), strings.Contains(v, "italic")
				if !hasFace(refs, bold, italic) {
					rf.Note = strings.TrimPrefix(rf.Note+"; ", "; ") + "no " + v + " face installed: it is imitated"
				}
			}
		}
		im.fontStatus[fam] = rf
		im.progress(StageFonts, i+1, total)
	}
	if len(licences) > 0 {
		var b strings.Builder
		b.WriteString("# Fonts in this project\n\n")
		b.WriteString("Written by the Pliego importer. These font files were copied from this computer so that the book\n")
		b.WriteString("looks the same everywhere. **Check each font's licence before you share or publish this folder.**\n\n")
		b.WriteString("| family | file | copied from |\n|---|---|---|\n")
		for _, l := range licences {
			b.WriteString(l + "\n")
		}
		if err := os.WriteFile(filepath.Join(im.dir, "fonts", "LICENSES.md"), []byte(b.String()), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// hasFace reports whether a real face exists for a requested style: bold
// needs a face of weight 600 or more; regular takes any upright face (the
// only face of "Nexa Heavy" is weight 800, and that is what FotoLibro shows);
// italic needs an italic face. Anything else is imitated by the renderer.
func hasFace(refs []fonts.FaceRef, bold, italic bool) bool {
	for _, r := range refs {
		if r.Face.Italic == italic && (!bold || r.Face.Weight >= 600) {
			return true
		}
	}
	return false
}

// copyFont copies a font file into fonts/ (byte for byte, deduplicated).
func (im *imp) copyFont(src string) (string, error) {
	data, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Join(im.dir, "fonts"), 0o755); err != nil {
		return "", err
	}
	rel := im.uniqueRel("fonts", safeFileName(filepath.Base(src), "font.ttf"))
	return rel, os.WriteFile(filepath.Join(im.dir, filepath.FromSlash(rel)), data, 0o644)
}
