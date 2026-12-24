package model

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"pliego/internal/i18n"
	"pliego/internal/yamlio"
)

// Document is one YAML file of a project, kept as a node tree.
type Document struct {
	Path    string // project-relative, "/" separators
	Root    *yaml.Node
	Data    []byte
	Rev     string
	Size    int64
	ModTime time.Time
	Err     *yamlio.Error // set when the file cannot be parsed
	Dirty   bool          // set by editors; Save writes dirty documents
}

// SpreadEntry is one spread of a project, listed or not.
type SpreadEntry struct {
	ID        string
	Listed    bool
	Index     int    // position in book.yaml spreads, -1 when unlisted
	Type      string // from the file, or implied by id/position
	FirstPage int    // number of the left page of a listed pages spread, else 0
	Doc       *Document
	Spread    *Spread // nil when the file is missing or cannot be parsed
	Problems  []Problem
}

// Project is a loaded project folder.
type Project struct {
	Dir      string
	ID       string
	BookDoc  *Document
	Book     *Book // nil when book.yaml cannot be parsed
	Layout   Layout
	Spreads  []*SpreadEntry // book order, then unlisted spreads by id
	Problems []Problem      // book-level problems (spread problems live in the entries)
}

// ErrNotProject is returned by Load when the folder has no book.yaml.
var ErrNotProject = errors.New("not a Pliego project (no book.yaml)")

// ReadDocument reads and parses one YAML file of a project.
func ReadDocument(dir, rel string) (*Document, error) {
	full := filepath.Join(dir, filepath.FromSlash(rel))
	st, err := os.Stat(full)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return nil, err
	}
	doc := &Document{Path: rel, Data: data, Rev: yamlio.Rev(data), Size: st.Size(), ModTime: st.ModTime()}
	root, perr := yamlio.Parse(data)
	if perr != nil {
		var ye *yamlio.Error
		if !errors.As(perr, &ye) {
			ye = &yamlio.Error{Message: perr.Error(), Line: 1, Column: 1}
		}
		doc.Err = ye
		return doc, nil
	}
	doc.Root = root
	return doc, nil
}

// Entry returns the spread entry with the given id.
func (p *Project) Entry(id string) *SpreadEntry {
	for _, e := range p.Spreads {
		if e.ID == id {
			return e
		}
	}
	return nil
}

// AllProblems returns book problems followed by spread problems in book order.
func (p *Project) AllProblems() []Problem {
	out := append([]Problem{}, p.Problems...)
	for _, e := range p.Spreads {
		out = append(out, e.Problems...)
	}
	return out
}

func yamlProblem(file, spread string, e *yamlio.Error) Problem {
	return Problemf(LevelError, CodeYAML, file, e.Line, spread, "", "YAML error: %s", e.Message)
}

// peekType returns the `type` value of a spread root, or "".
func peekType(root *yaml.Node) string {
	if root == nil {
		return ""
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "type" && root.Content[i+1].Kind == yaml.ScalarNode {
			t := root.Content[i+1].Value
			for _, st := range spreadTypes {
				if t == st {
					return t
				}
			}
		}
	}
	return ""
}

// impliedType guesses a spread's type from its id, then from its position.
func impliedType(b *Book, id string, index, count int) string {
	if t := ImpliedType(id); t != TypePages || index < 0 {
		return t
	}
	switch {
	case index == 0 && b.Cover != nil:
		return TypeCover
	case b.Endpapers.Front && ((b.Cover != nil && index == 1) || (b.Cover == nil && index == 0)):
		return TypeEndpaperFront
	case b.Endpapers.Back && index == count-1:
		return TypeEndpaperBack
	}
	return TypePages
}

// Load reads a project folder: book.yaml, then every spread file, normalized
// and validated at the YAML level (format §11; file checks are done by the
// caller). It fails only when book.yaml cannot be read; a YAML error in
// book.yaml leaves Book nil and BookDoc.Err set.
func Load(dir string) (*Project, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	p := &Project{Dir: abs, ID: filepath.Base(abs)}
	doc, err := ReadDocument(abs, "book.yaml")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNotProject
		}
		return nil, err
	}
	p.BookDoc = doc
	if doc.Err != nil {
		p.Problems = append(p.Problems, yamlProblem("book.yaml", "", doc.Err))
		return p, nil
	}
	book, probs := NormalizeBook(doc.Root, strings.TrimSuffix(p.ID, ".pliego"))
	p.Book = book
	p.Problems = append(p.Problems, probs...)
	bookLine := func(id string) int { return book.SpreadLines[id] }

	// Spread files on disk.
	onDisk := map[string]bool{}
	if ents, err := os.ReadDir(filepath.Join(abs, "spreads")); err == nil {
		for _, de := range ents {
			name := de.Name()
			if de.IsDir() || !strings.HasSuffix(name, ".yaml") || strings.HasPrefix(name, ".") {
				continue
			}
			id := strings.TrimSuffix(name, ".yaml")
			if !ValidID(id) {
				p.Problems = append(p.Problems, Problemf(LevelWarning, CodeUnlisted, "spreads/"+name, 0, "", "",
					"spreads/%s is ignored: %q is not a valid spread id", name, id))
				continue
			}
			onDisk[id] = true
		}
	}

	count := len(book.Spreads)
	for i, id := range book.Spreads {
		e := &SpreadEntry{ID: id, Listed: true, Index: i}
		if onDisk[id] {
			d, err := ReadDocument(abs, "spreads/"+id+".yaml")
			if err != nil {
				e.Problems = append(e.Problems, Problemf(LevelError, CodeMissingFile, "spreads/"+id+".yaml", 0, id, "",
					"cannot read spreads/%s.yaml: %v", id, err))
			}
			e.Doc = d
		} else {
			e.Problems = append(e.Problems, Problemf(LevelError, CodeMissingFile, "book.yaml", bookLine(id), id, "",
				"spread %q is listed in book.yaml but spreads/%s.yaml does not exist", id, id))
		}
		e.Type = impliedType(book, id, i, count)
		if e.Doc != nil {
			if t := peekType(e.Doc.Root); t != "" {
				e.Type = t
			}
		}
		p.Spreads = append(p.Spreads, e)
	}
	var unlisted []string
	for id := range onDisk {
		if _, ok := book.SpreadLines[id]; !ok {
			unlisted = append(unlisted, id)
		}
	}
	sort.Strings(unlisted)
	for _, id := range unlisted {
		e := &SpreadEntry{ID: id, Index: -1}
		d, err := ReadDocument(abs, "spreads/"+id+".yaml")
		if err == nil {
			e.Doc = d
		}
		e.Type = ImpliedType(id)
		if e.Doc != nil {
			if t := peekType(e.Doc.Root); t != "" {
				e.Type = t
			}
		}
		e.Problems = append(e.Problems, Problemf(LevelWarning, CodeUnlisted, "spreads/"+id+".yaml", 0, id, "",
			"spreads/%s.yaml is not listed in book.yaml `spreads`; it is shown after the last spread", id))
		p.Spreads = append(p.Spreads, e)
	}

	// Derived layout and book-level checks.
	var listedTypes []string
	for _, e := range p.Spreads {
		if e.Listed {
			listedTypes = append(listedTypes, e.Type)
		}
	}
	p.Layout = ComputeLayout(book, listedTypes)
	if p.Layout.SpineNote != "" {
		p.Problems = append(p.Problems, Problem{Level: LevelWarning, Code: CodePageCount, File: "book.yaml", Message: p.Layout.SpineNote, Msg: p.Layout.SpineNoteMsg})
	}
	p.Problems = append(p.Problems, checkPageCount(book, p.Layout.PageCount)...)
	p.Problems = append(p.Problems, checkOrder(book, p.Spreads)...)

	first := 1
	if book.PageNumbers != nil {
		first = book.PageNumbers.First
	}
	page := first
	origins := CoverOrigins(book, p.Layout)
	for _, e := range p.Spreads {
		if e.Listed && e.Type == TypePages {
			e.FirstPage = page
			page += 2
		}
		if e.Doc == nil {
			continue
		}
		if e.Doc.Err != nil {
			e.Problems = append(e.Problems, yamlProblem(e.Doc.Path, e.ID, e.Doc.Err))
			continue
		}
		s, probs := NormalizeSpread(e.Doc.Root, SpreadContext{
			ID: e.ID, File: e.Doc.Path, ImpliedType: e.Type, Book: book, Origins: origins,
		})
		e.Spread = s
		e.Problems = append(e.Problems, probs...)
	}
	return p, nil
}

func checkPageCount(b *Book, pages int) []Problem {
	pc := b.Product.PageCount
	off := (pc.Min != nil && pages < *pc.Min) || (pc.Max != nil && pages > *pc.Max)
	base := 0
	if pc.Min != nil {
		base = *pc.Min
	}
	if pc.Step > 0 && (pages-base)%pc.Step != 0 {
		off = true
	}
	if !off {
		return nil
	}
	var rng i18n.Msg
	switch {
	case pc.Min != nil && pc.Max != nil && pc.Step > 0:
		rng = i18n.M("%d to %d pages, in steps of %d", *pc.Min, *pc.Max, pc.Step)
	case pc.Min != nil && pc.Max != nil:
		rng = i18n.M("%d to %d pages", *pc.Min, *pc.Max)
	case pc.Min != nil && pc.Step > 0:
		rng = i18n.M("at least %d pages, in steps of %d", *pc.Min, pc.Step)
	case pc.Min != nil:
		rng = i18n.M("at least %d pages", *pc.Min)
	case pc.Max != nil && pc.Step > 0:
		rng = i18n.M("at most %d pages, in steps of %d", *pc.Max, pc.Step)
	case pc.Max != nil:
		rng = i18n.M("at most %d pages", *pc.Max)
	case pc.Step > 0:
		rng = i18n.M("a number of pages, in steps of %d", pc.Step)
	default:
		rng = i18n.M("a number of pages")
	}
	// Plain words; the range is what FotoLibro sold, not a print shop rule
	// (ADR-024, review UX-5).
	return []Problem{Problemf(LevelWarning, CodePageCount, "book.yaml", b.SpreadsLine, "", "",
		"The book has %d pages. FotoLibro sold this product with %s. "+
			"This is only a hint: Export for printing checks what your print shop needs.", pages, rng)}
}

// checkOrder applies the order rules of format §4.
func checkOrder(b *Book, entries []*SpreadEntry) []Problem {
	var out []Problem
	var listed []*SpreadEntry
	for _, e := range entries {
		if e.Listed {
			listed = append(listed, e)
		}
	}
	bad := func(e *SpreadEntry, en string, args ...any) {
		out = append(out, Problemf(LevelError, CodeOrder, "book.yaml", b.SpreadLines[e.ID], e.ID, "", en, args...))
	}
	expect := make([]string, len(listed))
	for i := range expect {
		expect[i] = TypePages
	}
	i0, i1 := 0, len(listed)
	if b.Cover != nil && i0 < i1 {
		expect[i0] = TypeCover
		i0++
	}
	if b.Endpapers.Front && i0 < i1 {
		expect[i0] = TypeEndpaperFront
		i0++
	}
	if b.Endpapers.Back && i1 > i0 {
		i1--
		expect[i1] = TypeEndpaperBack
	}
	for i, e := range listed {
		if e.Type == expect[i] {
			continue
		}
		switch expect[i] {
		case TypeCover:
			bad(e, "the first spread must be the cover (type: cover), but %q is %s", e.ID, e.Type)
		case TypeEndpaperFront:
			bad(e, "the front endpaper is enabled, so spread %d must be type endpaper-front, but %q is %s", i+1, e.ID, e.Type)
		case TypeEndpaperBack:
			bad(e, "the back endpaper is enabled, so the last spread must be type endpaper-back, but %q is %s", e.ID, e.Type)
		default:
			switch e.Type {
			case TypeCover:
				if b.Cover == nil {
					bad(e, "%q is a cover, but book.yaml has no cover block", e.ID)
				} else {
					bad(e, "%q is a cover; the cover must be the first spread", e.ID)
				}
			case TypeEndpaperFront, TypeEndpaperBack:
				front := e.Type == TypeEndpaperFront
				enabled := (front && b.Endpapers.Front) || (!front && b.Endpapers.Back)
				switch {
				case front && !enabled:
					bad(e, "%q is a front endpaper, but endpapers.front is false", e.ID)
				case !enabled:
					bad(e, "%q is a back endpaper, but endpapers.back is false", e.ID)
				case front:
					bad(e, "%q is the front endpaper but is not in its place", e.ID)
				default:
					bad(e, "%q is the back endpaper but is not in its place", e.ID)
				}
			default:
				bad(e, "%q has type %s where a pages spread is expected", e.ID, e.Type)
			}
		}
	}
	return out
}

// Save writes every dirty document back to its file (format §10): only when
// the content changed, atomically. Documents that could not be parsed are
// never written.
func Save(p *Project) error {
	return save(p, p.Dir, false)
}

// SaveTo writes every parsed document of p into another folder.
func SaveTo(p *Project, dir string) error {
	return save(p, dir, true)
}

func save(p *Project, dir string, all bool) error {
	docs := []*Document{p.BookDoc}
	for _, e := range p.Spreads {
		docs = append(docs, e.Doc)
	}
	for _, d := range docs {
		if d == nil || d.Root == nil || d.Err != nil || (!all && !d.Dirty) {
			continue
		}
		data, err := yamlio.Encode(d.Root)
		if err != nil {
			return fmt.Errorf("%s: %w", d.Path, err)
		}
		if _, err := yamlio.WriteAtomic(filepath.Join(dir, filepath.FromSlash(d.Path)), data); err != nil {
			return fmt.Errorf("%s: %w", d.Path, err)
		}
		if dir == p.Dir {
			d.Data, d.Rev, d.Dirty = data, yamlio.Rev(data), false
		}
	}
	return nil
}
