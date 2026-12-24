package fonts

import (
	"sort"
	"strings"
)

// FaceStyle is one face of a family in a family list.
type FaceStyle struct {
	Weight int    `json:"weight"`
	Style  string `json:"style"`
}

// FamilyEntry is one family of GET /api/fonts (editor.md §3.3).
type FamilyEntry struct {
	Family string      `json:"family"`
	Source string      `json:"source"`
	Faces  []FaceStyle `json:"faces"`
}

// Ready reports, without waiting, whether the index is built.
func (ix *Index) Ready() bool {
	if ix == nil {
		return false
	}
	select {
	case <-ix.ready:
		return true
	default:
		return false
	}
}

// Families lists the indexed families (system first, then FotoPrix for a
// family the system does not have), sorted case-insensitively.
func (ix *Index) Families() []FamilyEntry {
	if ix == nil {
		return nil
	}
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	var refs []FaceRef
	for _, fe := range ix.files {
		for _, f := range fe.Faces {
			refs = append(refs, FaceRef{Source: fe.Source, Path: fe.Path, Face: f})
		}
	}
	return FamiliesOf(refs, []string{SourceSystem, SourceFotoPrix})
}

// FamiliesOf groups faces by family. A family found in an earlier source
// hides the same family of later sources.
func FamiliesOf(refs []FaceRef, sources []string) []FamilyEntry {
	byKey := map[string]*FamilyEntry{}
	seenFace := map[string]bool{}
	for _, src := range sources {
		for _, r := range refs {
			if r.Source != src || r.Face.Family == "" {
				continue
			}
			k := strings.ToLower(r.Face.Family)
			e := byKey[k]
			if e == nil {
				e = &FamilyEntry{Family: r.Face.Family, Source: src, Faces: []FaceStyle{}}
				byKey[k] = e
			}
			if e.Source != src {
				continue
			}
			st := FaceStyle{Weight: r.Face.Weight, Style: "normal"}
			if r.Face.Italic {
				st.Style = "italic"
			}
			fk := k + "\x00" + st.Style + "\x00" + itoa(st.Weight)
			if seenFace[fk] {
				continue
			}
			seenFace[fk] = true
			e.Faces = append(e.Faces, st)
		}
	}
	out := make([]FamilyEntry, 0, len(byKey))
	for _, e := range byKey {
		sort.Slice(e.Faces, func(i, j int) bool {
			if e.Faces[i].Weight != e.Faces[j].Weight {
				return e.Faces[i].Weight < e.Faces[j].Weight
			}
			return e.Faces[i].Style < e.Faces[j].Style
		})
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Family), strings.ToLower(out[j].Family)
		if a != b {
			return a < b
		}
		return out[i].Family < out[j].Family
	})
	return out
}

// FallbackFamilyEntry is the embedded fallback family.
func FallbackFamilyEntry() FamilyEntry {
	e := FamilyEntry{Family: FallbackFamily, Source: SourceFallback, Faces: []FaceStyle{}}
	for _, r := range fallbackFaces {
		st := FaceStyle{Weight: r.Face.Weight, Style: "normal"}
		if r.Face.Italic {
			st.Style = "italic"
		}
		e.Faces = append(e.Faces, st)
	}
	return e
}
