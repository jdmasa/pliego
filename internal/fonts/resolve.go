package fonts

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gobolditalic"
	"golang.org/x/image/font/gofont/goitalic"
	"golang.org/x/image/font/gofont/goregular"
)

// FallbackFamily is the embedded fallback family.
const FallbackFamily = "Go"

// substitutes are metric-compatible replacements tried before the fallback.
var substitutes = map[string][]string{
	"arial":           {"Liberation Sans", "Arimo"},
	"helvetica":       {"Liberation Sans", "Arimo", "Arial"},
	"times new roman": {"Liberation Serif", "Tinos"},
	"times":           {"Liberation Serif", "Tinos", "Times New Roman"},
	"courier new":     {"Liberation Mono", "Cousine"},
	"courier":         {"Liberation Mono", "Cousine", "Courier New"},
	"verdana":         {"DejaVu Sans"},
	"tahoma":          {"DejaVu Sans"},
}

var fallbackFaces []FaceRef

func init() {
	for i, b := range [][]byte{goregular.TTF, gobold.TTF, goitalic.TTF, gobolditalic.TTF} {
		faces, err := ParseFont(bytes.NewReader(b), int64(len(b)), "")
		if err != nil || len(faces) == 0 {
			continue
		}
		f := faces[0]
		fallbackFaces = append(fallbackFaces, FaceRef{
			Source: SourceFallback, Path: "", Rel: []string{"goregular", "gobold", "goitalic", "gobolditalic"}[i],
			Face: f, data: b,
		})
	}
}

// FontFace is one face as reported by the API (architecture §4.1 FontFace).
type FontFace struct {
	ID      string  `json:"id"`
	Family  string  `json:"family"`
	Weight  int     `json:"weight"`
	Style   string  `json:"style"`
	Source  string  `json:"source"`
	File    string  `json:"file,omitempty"`
	Format  string  `json:"format"`
	URL     string  `json:"url"`
	Metrics Metrics `json:"metrics"`
}

// FamilyStatus is the resolution of one family the project uses.
type FamilyStatus struct {
	Family     string   `json:"family"`
	Status     string   `json:"status"`
	Substitute string   `json:"substitute,omitempty"`
	UsedBy     []string `json:"used_by"`
}

// Use is a family and the elements ("sid/eid") that use it.
type Use struct {
	Family string
	UsedBy []string
}

// Resolution is the result of resolving a project's families.
type Resolution struct {
	Faces    []FontFace     `json:"faces"`
	Families []FamilyStatus `json:"families"`
	byID     map[string]FaceRef
}

// Ref returns the face behind an id listed in Faces.
func (r *Resolution) Ref(id string) (FaceRef, bool) {
	f, ok := r.byID[id]
	return f, ok
}

// Resolver resolves families: project fonts, then local fonts, then
// substitutes or the embedded fallback (architecture §5.1).
type Resolver struct {
	Local *Index
	// Wait is how long a resolution waits for the local index.
	Wait time.Duration
}

// FaceID is the stable id of a face: sha256(source + path + index)[:12].
func FaceID(source, path string, index int) string {
	sum := sha256.Sum256([]byte(source + "\x00" + path + "\x00" + itoa(index)))
	return hex.EncodeToString(sum[:])[:6*2]
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	neg := i < 0
	if neg {
		i = -i
	}
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}

// ProjectFaces indexes every font file in <projectDir>/fonts.
func ProjectFaces(projectDir string) []FaceRef {
	var out []FaceRef
	root := filepath.Join(projectDir, "fonts")
	filepath.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if de.IsDir() {
			if p != root && strings.HasPrefix(de.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		if !IsFontFile(p) || de.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		e, ok := ParseFileCached(p, SourceProject)
		if !ok {
			return nil
		}
		rel, err := filepath.Rel(projectDir, p)
		if err != nil {
			return nil
		}
		for _, f := range e.Faces {
			out = append(out, FaceRef{Source: SourceProject, Path: p, Rel: filepath.ToSlash(rel), Face: f})
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Rel < out[j].Rel })
	return out
}

func (r *Resolver) local(family string) []FaceRef {
	if r == nil || r.Local == nil {
		return nil
	}
	wait := r.Wait
	if wait == 0 {
		wait = 30 * time.Second
	}
	r.Local.Wait(wait)
	return r.Local.Lookup(family)
}

// Resolve resolves the given families for a project. pid is used for URLs.
func (r *Resolver) Resolve(projectDir, pid string, uses []Use) *Resolution {
	res := &Resolution{Faces: []FontFace{}, Families: []FamilyStatus{}, byID: map[string]FaceRef{}}
	project := ProjectFaces(projectDir)
	type listed struct{ id, family string }
	seen := map[listed]bool{}
	add := func(family string, refs []FaceRef) {
		for _, ref := range refs {
			path := ref.Path
			if ref.Source == SourceProject || ref.Source == SourceFallback {
				path = ref.Rel
			}
			id := FaceID(ref.Source, path, ref.Face.Index)
			if seen[listed{id, family}] {
				continue
			}
			seen[listed{id, family}] = true
			res.byID[id] = ref
			ff := FontFace{
				ID: id, Family: family, Weight: ref.Face.Weight, Style: "normal", Source: ref.Source,
				Format: ref.Face.Format, URL: "/api/projects/" + escapePath(pid) + "/fonts/" + id, Metrics: ref.Face.Metrics,
			}
			if ref.Face.Italic {
				ff.Style = "italic"
			}
			if ref.Source == SourceProject {
				ff.File = ref.Rel
			}
			res.Faces = append(res.Faces, ff)
		}
	}
	needFallback := false
	for _, u := range uses {
		st := FamilyStatus{Family: u.Family, UsedBy: u.UsedBy}
		if st.UsedBy == nil {
			st.UsedBy = []string{}
		}
		if m := bestMatches(project, u.Family); len(m) > 0 {
			st.Status = SourceProject
			add(u.Family, m)
		} else if m := r.local(u.Family); len(m) > 0 {
			st.Status = m[0].Source
			add(u.Family, m)
		} else {
			st.Status = "missing"
			for _, s := range substitutes[strings.ToLower(u.Family)] {
				if m := bestMatches(project, s); len(m) > 0 {
					st.Substitute = s
					add(s, m)
					break
				}
				if m := r.local(s); len(m) > 0 {
					st.Substitute = s
					add(s, m)
					break
				}
			}
			if st.Substitute == "" {
				st.Substitute = FallbackFamily
				needFallback = true
			}
		}
		res.Families = append(res.Families, st)
	}
	if needFallback {
		add(FallbackFamily, fallbackFaces)
	}
	return res
}

// escapePath escapes a path segment for a URL.
func escapePath(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0 {
			b.WriteByte(c)
		} else {
			b.WriteString("%" + strings.ToUpper(hex.EncodeToString([]byte{c})))
		}
	}
	return b.String()
}

// Bytes returns the bytes of a face: the file, the extracted face of a
// collection, or the embedded fallback, plus its Content-Type.
func Bytes(ref FaceRef) ([]byte, string, error) {
	ctype := "font/ttf"
	if ref.Face.CFF {
		ctype = "font/otf"
	}
	if ref.Face.Format == FmtWOFF2 {
		ctype = "font/woff2"
	}
	if ref.data != nil {
		return ref.data, ctype, nil
	}
	if ref.Face.Format == FmtCollection {
		f, err := os.Open(ref.Path)
		if err != nil {
			return nil, "", err
		}
		defer f.Close()
		b, err := ExtractFace(f, ref.Face.Offset)
		return b, ctype, err
	}
	b, err := os.ReadFile(ref.Path)
	return b, ctype, err
}
