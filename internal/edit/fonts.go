package edit

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"pliego/internal/fonts"
	"pliego/internal/model"
	"pliego/internal/yamlio"
)

// Fonts for the editor: the family list (GET /api/fonts), the faces of a
// family a book does not use yet (GET …/fonts?family=), and the copy policy
// applied on save (architecture §5.3).

// coreFonts are OS fonts referenced by name and never copied (the importer's list).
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

func within(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// shouldCopy: FotoPrix fonts and per-user installs travel with the book.
func shouldCopy(ref fonts.FaceRef, family string) bool {
	if isCoreFont(family) || ref.Path == "" {
		return false
	}
	if ref.Source == fonts.SourceFotoPrix {
		return true
	}
	if ref.Source != fonts.SourceSystem {
		return false
	}
	if w := os.Getenv("WINDIR"); w != "" && within(filepath.Join(w, "Fonts"), ref.Path) {
		return false
	}
	if home, err := os.UserHomeDir(); err == nil && within(home, ref.Path) {
		return true
	}
	return false
}

// usedFamilies lists the font families of the text elements of a spread.
func usedFamilies(s *OMap) []string {
	seen := map[string]bool{}
	var out []string
	add := func(o *OMap) {
		if f, ok := getS(o, "font"); ok && f != "" && !seen[strings.ToLower(f)] {
			seen[strings.ToLower(f)] = true
			out = append(out, f)
		}
	}
	for _, x := range getA(s, "elements") {
		e, _ := x.(*OMap)
		if e == nil {
			continue
		}
		if t, _ := getS(e, "type"); t != "text" {
			continue
		}
		for _, px := range getA(e, "text") {
			p, _ := px.(*OMap)
			if p == nil {
				continue
			}
			add(getM(p, "style"))
			for _, rx := range getA(p, "runs") {
				if r, ok := rx.(*OMap); ok {
					add(r)
				}
			}
		}
	}
	return out
}

func (m *Manager) resolver() *fonts.Resolver {
	if m.WS == nil {
		return nil
	}
	return m.WS.Fonts
}

// copyFonts copies the FotoPrix and per-user fonts a saved spread uses and
// the book does not carry yet. b.mu held. Skipped while the font index is
// still being built (the next save copies them).
func (m *Manager) copyFonts(b *bookState, in *OMap) []Note {
	r := m.resolver()
	if r == nil || r.Local == nil || !r.Local.Ready() {
		return nil
	}
	fams := usedFamilies(in)
	if len(fams) == 0 {
		return nil
	}
	uses := make([]fonts.Use, len(fams))
	for i, f := range fams {
		uses[i] = fonts.Use{Family: f}
	}
	res := r.Resolve(b.dir, b.pid, uses)
	var notes []Note
	for _, st := range res.Families {
		if st.Status != fonts.SourceFotoPrix && st.Status != fonts.SourceSystem {
			continue
		}
		var files []string
		seen := map[string]bool{}
		for _, ff := range res.Faces {
			if ff.Family != st.Family {
				continue
			}
			ref, ok := res.Ref(ff.ID)
			if !ok || !shouldCopy(ref, st.Family) || seen[ref.Path] {
				continue
			}
			seen[ref.Path] = true
			rel, err := copyFontFile(b.dir, ref.Path)
			if err != nil {
				m.Logger.Printf("edit: cannot copy font %s into %s: %v", ref.Path, b.dir, err)
				continue
			}
			files = append(files, rel)
			appendLicence(b.dir, st.Family, rel, ref.Path, ref.Source)
		}
		if len(files) > 0 {
			notes = append(notes, newNote("font_copied", "", st.Family, "The font %s was copied into the book's fonts folder.", st.Family))
		}
	}
	return notes
}

// copyFontFile copies a font into fonts/ under a free name (or finds the
// same bytes already there).
func copyFontFile(dir, src string) (string, error) {
	data, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	fdir := filepath.Join(dir, "fonts")
	if err := os.MkdirAll(fdir, 0o755); err != nil {
		return "", err
	}
	name := model.SafeFileName(filepath.Base(src), "font.ttf")
	for i := 1; i < 10000; i++ {
		n := model.NumberedName(name, i)
		p := filepath.Join(fdir, n)
		old, err := os.ReadFile(p)
		if err == nil {
			if bytes.Equal(old, data) {
				return "fonts/" + n, nil
			}
			continue
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		if _, err := yamlio.WriteAtomic(p, data); err != nil {
			return "", err
		}
		return "fonts/" + n, nil
	}
	return "", fmt.Errorf("no free name for %s", name)
}

const licencesHeader = "# Fonts in this project\n\n" +
	"These font files were copied from this computer so that the book\n" +
	"looks the same everywhere. **Check each font's licence before you share or publish this folder.**\n\n" +
	"| family | file | copied from |\n|---|---|---|\n"

func appendLicence(dir, family, rel, src, source string) {
	p := filepath.Join(dir, "fonts", "LICENSES.md")
	old, err := os.ReadFile(p)
	if err != nil {
		old = []byte(licencesHeader)
	}
	if bytes.Contains(old, []byte("`"+rel+"`")) {
		return
	}
	line := fmt.Sprintf("| %s | `%s` | %s (%s) |\n", family, rel, src, source)
	if len(old) > 0 && old[len(old)-1] != '\n' {
		old = append(old, '\n')
	}
	yamlio.WriteAtomic(p, append(old, line...))
}

// FontList is GET /api/fonts.
type FontList struct {
	Ready    bool                `json:"ready"`
	Families []fonts.FamilyEntry `json:"families"`
}

// Fonts lists the local families plus the embedded fallback.
func (m *Manager) Fonts() *FontList {
	out := &FontList{Families: []fonts.FamilyEntry{}}
	r := m.resolver()
	if r == nil || r.Local == nil {
		out.Ready = true
	} else {
		r.Local.Start()
		out.Ready = r.Local.Ready()
		if out.Ready {
			out.Families = append(out.Families, r.Local.Families()...)
		}
	}
	out.Families = append(out.Families, fonts.FallbackFamilyEntry())
	sortFamilies(out.Families)
	return out
}

func sortFamilies(f []fonts.FamilyEntry) {
	sort.SliceStable(f, func(i, j int) bool { return strings.ToLower(f[i].Family) < strings.ToLower(f[j].Family) })
}

// FamilyFaces is GET /api/projects/{pid}/fonts?family=NAME.
type FamilyFaces struct {
	Family     string           `json:"family"`
	Status     string           `json:"status"`
	Substitute string           `json:"substitute,omitempty"`
	Faces      []fonts.FontFace `json:"faces"`
}

// faceRefs remembers faces handed out by FamilyFacesOf so the font file
// handler can serve them (key: project folder + face id).
var faceRefs = struct {
	sync.Mutex
	m map[string]fonts.FaceRef
}{m: map[string]fonts.FaceRef{}}

// FamilyFacesOf resolves one family for a book.
func (m *Manager) FamilyFacesOf(pid, family string) (*FamilyFaces, error) {
	b, err := m.book(pid)
	if err != nil {
		return nil, err
	}
	family = strings.TrimSpace(family)
	if family == "" || len(family) > 200 {
		return nil, errf(http.StatusBadRequest, "bad_request", "family is required")
	}
	r := m.resolver()
	if r == nil {
		r = &fonts.Resolver{}
	}
	res := r.Resolve(b.dir, pid, []fonts.Use{{Family: family}})
	out := &FamilyFaces{Family: family, Faces: res.Faces}
	if len(res.Families) > 0 {
		out.Status, out.Substitute = res.Families[0].Status, res.Families[0].Substitute
	}
	faceRefs.Lock()
	if len(faceRefs.m) > 5000 {
		faceRefs.m = map[string]fonts.FaceRef{}
	}
	for _, f := range res.Faces {
		if ref, ok := res.Ref(f.ID); ok {
			faceRefs.m[folderKey(b.dir)+"\x00"+f.ID] = ref
		}
	}
	faceRefs.Unlock()
	return out, nil
}

// FaceRef returns a face handed out for a book by FamilyFacesOf.
func (m *Manager) FaceRef(pid, id string) (fonts.FaceRef, bool) {
	b, err := m.book(pid)
	if err != nil {
		return fonts.FaceRef{}, false
	}
	faceRefs.Lock()
	defer faceRefs.Unlock()
	ref, ok := faceRefs.m[folderKey(b.dir)+"\x00"+id]
	return ref, ok
}
