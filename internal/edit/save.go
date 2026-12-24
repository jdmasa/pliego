package edit

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"pliego/internal/model"
	"pliego/internal/yamlio"
)

// SpreadResult is the SpreadSaved answer (editor.md §3.3).
type SpreadResult struct {
	ID       string          `json:"id"`
	Rev      string          `json:"rev"`
	Changed  bool            `json:"changed"`
	Info     any             `json:"info"`
	Spread   any             `json:"spread"`
	Problems []model.Problem `json:"problems"`
	Notes    []Note          `json:"notes"`
}

// BookResult is the BookSaved answer.
type BookResult struct {
	Rev      string          `json:"rev"`
	Changed  bool            `json:"changed"`
	Book     any             `json:"book"`
	Geometry map[string]any  `json:"geometry"`
	Spreads  any             `json:"spreads"`
	Problems []model.Problem `json:"problems"`
}

// writeHook, when set (tests), replaces yamlio.WriteAtomic.
var writeHook func(path string, data []byte) error

func writeFile(path string, data []byte) error {
	if writeHook != nil {
		return writeHook(path, data)
	}
	_, err := yamlio.WriteAtomic(path, data)
	return err
}

// decodeInput reads {"<member>": object} and returns the canonical object
// without derived keys.
func decodeInput(body []byte, member string) (*OMap, error) {
	v, err := decodeOrdered(body)
	if err != nil {
		return nil, errf(http.StatusBadRequest, "bad_request", "the body is not valid JSON: %v", err)
	}
	o, ok := v.(*OMap)
	if !ok {
		return nil, errf(http.StatusBadRequest, "bad_request", "the body must be {%q: …}", member)
	}
	in, ok := get(o, member).(*OMap)
	if !ok {
		return nil, errf(http.StatusBadRequest, "bad_request", "the body must be {%q: …}", member)
	}
	return canonicalSpreadish(stripDerived(in).(*OMap)), nil
}

// canonicalSpreadish canonicalises a spread or book object, merging runs of
// text elements.
func canonicalSpreadish(o *OMap) *OMap {
	c := canonical(o).(*OMap)
	for _, x := range getA(c, "elements") {
		if e, ok := x.(*OMap); ok {
			if t, _ := getS(e, "type"); t == "text" {
				if paras := getA(e, "text"); paras != nil {
					e.Set("text", mergeRuns(paras))
				}
			}
		}
	}
	return c
}

// generic canonical form of a model value.
func canonicalOf(v any) (*OMap, error) {
	g, err := toGeneric(v)
	if err != nil {
		return nil, err
	}
	o, ok := stripDerived(g).(*OMap)
	if !ok {
		return nil, errors.New("not an object")
	}
	return canonicalSpreadish(o), nil
}

func conflict(current any, rev *string) *Error {
	return errf(http.StatusConflict, "conflict", "the file was changed since it was read").
		with("current_rev", rev).with("current", current)
}

// SaveSpread is PUT /api/projects/{pid}/spreads/{sid} (editor.md §4.1).
func (m *Manager) SaveSpread(pid, sid, ifMatch, session string, body []byte) (*SpreadResult, error) {
	if !model.ValidID(sid) {
		return nil, errf(http.StatusBadRequest, "bad_request", "invalid spread id %q", sid)
	}
	b, err := m.book(pid)
	if err != nil {
		return nil, err
	}
	ifMatch = CleanRev(ifMatch)
	if ifMatch == "" {
		return nil, errf(http.StatusPreconditionRequired, "precondition_required", "If-Match with the spread's rev is required")
	}
	in, err := decodeInput(body, "spread")
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := m.locks.check(b, session); err != nil {
		return nil, err
	}
	rel := "spreads/" + sid + ".yaml"
	p, err := model.Load(b.dir)
	if err != nil {
		return nil, errf(http.StatusInternalServerError, "io", "cannot read the book: %v", err)
	}
	if p.Book == nil {
		return nil, yamlErr("book.yaml", p.BookDoc.Err)
	}
	e := p.Entry(sid)
	if e != nil && e.Doc == nil {
		if _, err := os.Stat(filepath.Join(b.dir, filepath.FromSlash(rel))); err == nil || !errors.Is(err, fs.ErrNotExist) {
			// The file is there but could not be read: another program
			// (antivirus, cloud sync, an editor) holds it for a moment. Not a
			// conflict: the client tries again (code io).
			return nil, errf(http.StatusServiceUnavailable, "io", "%s could not be read just now (another program may have it open)", rel)
		}
	}
	if e == nil || e.Doc == nil {
		return nil, conflict(nil, nil)
	}
	if e.Doc.Rev != ifMatch {
		cur, _ := m.spreadDoc(pid, sid)
		rev := e.Doc.Rev
		return nil, conflict(cur, &rev)
	}
	if e.Doc.Err != nil {
		return nil, yamlErr(rel, e.Doc.Err)
	}
	origins := model.CoverOrigins(p.Book, p.Layout)
	old, err := canonicalOf(e.Spread)
	if err != nil {
		return nil, errf(http.StatusInternalServerError, "internal", "%v", err)
	}
	oldByID := map[string]*OMap{}
	for _, x := range getA(old, "elements") {
		if oe, ok := x.(*OMap); ok {
			if id, ok := getS(oe, "id"); ok {
				oldByID[id] = oe
			}
		}
	}
	if probs := validateSpread(in, e.Type, p.Book, oldByID); len(probs) > 0 {
		return nil, invalid(probs)
	}
	if probs := extUnchanged(old, in); len(probs) > 0 {
		return nil, invalid(probs)
	}
	res := &SpreadResult{ID: sid, Notes: []Note{}}
	if equal(old, in) {
		return m.spreadAnswer(res, pid, sid, e.Doc.Rev, false)
	}
	if miss := dropCheck(old, in); len(miss) > 0 {
		return nil, errf(http.StatusUnprocessableEntity, "would_drop_data",
			"the input lacks data that is in the file (unknown or x- keys)").with("missing", miss)
	}
	res.Notes = append(res.Notes, bakedCheck(old, in, origins)...)

	ap := &applier{c: newCompactor(p.Book)}
	root := e.Doc.Root
	ap.applySpread(root, old, in)
	refreshSpreadHead(root, spreadHeadFor(p, sid))
	data, err := yamlio.Encode(root)
	if err != nil {
		return nil, errf(http.StatusInternalServerError, "internal", "cannot write the spread: %v", err)
	}
	ctx := model.SpreadContext{ID: sid, File: rel, ImpliedType: e.Type, Book: p.Book, Origins: origins}
	if err := checkSpreadBytes(data, ctx, in); err != nil {
		m.Logger.Printf("edit: save check failed for %s/%s: %v", pid, rel, err)
		return nil, errf(http.StatusInternalServerError, "internal", "save check failed: %v", err)
	}
	if err := writeFile(filepath.Join(b.dir, filepath.FromSlash(rel)), data); err != nil {
		return nil, errf(http.StatusInternalServerError, "io", "could not write %s: %v", rel, err)
	}
	b.record(rel, data)
	rev := yamlio.Rev(data)
	m.hub.fileChanged(b, rel, sid, &rev, "app", session)
	if len(ap.idsWritten) > 0 {
		res.Notes = append(res.Notes, newNote("ids_written", "", "", "items without an id got one: %s", strings.Join(ap.idsWritten, ", ")))
	}
	res.Notes = append(res.Notes, m.copyFonts(b, in)...)
	return m.spreadAnswer(res, pid, sid, rev, true)
}

func invalid(probs []InputProblem) *Error {
	return errf(http.StatusUnprocessableEntity, "invalid", "the input breaks a format rule: %s", probs[0].Message).
		with("problems", probs)
}

// extUnchanged: an x- item may only change its geometry keys (§4.5).
func extUnchanged(old, in *OMap) []InputProblem {
	var out []InputProblem
	ix := elementIndex(getA(in, "elements"))
	for i, x := range getA(old, "elements") {
		oe, ok := x.(*OMap)
		if !ok {
			continue
		}
		typ, _ := getS(oe, "type")
		if isCore(typ) {
			if _, ok := getS(oe, "id"); !ok {
				continue
			}
			ix.match(oe, i)
			continue
		}
		ne := ix.match(oe, i)
		if ne == nil {
			continue
		}
		var eid *string
		if id, ok := getS(oe, "id"); ok {
			eid = &id
		}
		for _, k := range unionKeys(oe, ne) {
			if extEditable[k] || !has(ne, k) {
				continue
			}
			if !has(oe, k) || !equal(get(oe, k), get(ne, k)) {
				out = append(out, InputProblem{Path: k, Element: eid, Message: fmt.Sprintf("%s of an extension item can't be changed", k)})
			}
		}
	}
	return out
}

// checkSpreadBytes reads the bytes back and compares with what was meant
// (format §10 "reads its output back").
func checkSpreadBytes(data []byte, ctx model.SpreadContext, want *OMap) error {
	root, err := yamlio.Parse(data)
	if err != nil {
		return fmt.Errorf("the written YAML does not parse: %v", err)
	}
	s, _ := model.NormalizeSpread(root, ctx)
	got, err := canonicalOf(s)
	if err != nil {
		return err
	}
	if !equal(got, want) {
		return fmt.Errorf("read back differs: %s", diffHint(got, want))
	}
	return nil
}

// diffHint names the first differing path.
func diffHint(a, b any) string {
	var walk func(a, b any, path string) string
	walk = func(a, b any, path string) string {
		am, aok := a.(*OMap)
		bm, bok := b.(*OMap)
		if aok && bok {
			for _, k := range unionKeys(am, bm) {
				if !equal(get(am, k), get(bm, k)) || has(am, k) != has(bm, k) {
					return walk(get(am, k), get(bm, k), path+"."+k)
				}
			}
			return path
		}
		aa, aok := a.([]any)
		ba, bok := b.([]any)
		if aok && bok && len(aa) == len(ba) {
			for i := range aa {
				if !equal(aa[i], ba[i]) {
					return walk(aa[i], ba[i], fmt.Sprintf("%s[%d]", path, i))
				}
			}
		}
		return fmt.Sprintf("%s: got %s, want %s", path, keyString(a), keyString(b))
	}
	return walk(a, b, "")
}

func (m *Manager) spreadAnswer(res *SpreadResult, pid, sid, rev string, changed bool) (*SpreadResult, error) {
	res.Rev, res.Changed = rev, changed
	doc, err := m.spreadDoc(pid, sid)
	if err != nil {
		return nil, err
	}
	if doc != nil {
		res.Info, res.Spread = doc["info"], doc["spread"]
		res.Problems, _ = doc["problems"].([]model.Problem)
		if r, _ := doc["rev"].(string); r != "" {
			res.Rev = r
		}
	}
	if res.Problems == nil {
		res.Problems = []model.Problem{}
	}
	return res, nil
}

// SaveBook is PUT /api/projects/{pid}/book.
func (m *Manager) SaveBook(pid, ifMatch, session string, body []byte) (*BookResult, error) {
	b, err := m.book(pid)
	if err != nil {
		return nil, err
	}
	ifMatch = CleanRev(ifMatch)
	if ifMatch == "" {
		return nil, errf(http.StatusPreconditionRequired, "precondition_required", "If-Match with the book's rev is required")
	}
	in, err := decodeInput(body, "book")
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := m.locks.check(b, session); err != nil {
		return nil, err
	}
	p, err := model.Load(b.dir)
	if err != nil {
		return nil, errf(http.StatusInternalServerError, "io", "cannot read the book: %v", err)
	}
	if p.BookDoc.Rev != ifMatch {
		rev := p.BookDoc.Rev
		var cur any
		if p.Book != nil {
			cur = map[string]any{"rev": rev, "book": p.Book}
		}
		return nil, conflict(cur, &rev)
	}
	if p.Book == nil {
		return nil, yamlErr("book.yaml", p.BookDoc.Err)
	}
	old, err := canonicalOf(p.Book)
	if err != nil {
		return nil, errf(http.StatusInternalServerError, "internal", "%v", err)
	}
	if probs := validateBook(in, old); len(probs) > 0 {
		return nil, invalid(probs)
	}
	if equal(old, in) {
		return m.bookAnswer(pid, p.BookDoc.Rev, false)
	}
	var miss []Missing
	d := &dropper{}
	d.unknownKeys(old, in, set(bookKeysList...), "")
	for k, known := range map[string]map[string]bool{"product": set("name", "page_count"), "page": set("width", "height", "bleed", "safe"),
		"cover": set("layout", "width", "height", "bleed", "safe", "spine"), "endpapers": set("front", "back"),
		"page_numbers": set("style", "format", "position", "offset", "first", "font", "size", "color"),
		"defaults":     set("font", "size", "color", "background"), "export": set("format", "dpi", "bleed", "single_pages", "jpeg_quality")} {
		d.unknownKeys(getM(old, k), getM(in, k), known, k+".")
	}
	d.unknownKeys(getM(getM(old, "product"), "page_count"), getM(getM(in, "product"), "page_count"), set("min", "max", "step"), "product.page_count.")
	miss = d.out
	if len(miss) > 0 {
		return nil, errf(http.StatusUnprocessableEntity, "would_drop_data",
			"the input lacks data that is in the file (unknown or x- keys)").with("missing", miss)
	}
	folder := strings.TrimSuffix(filepath.Base(b.dir), ".pliego")
	ap := &applier{c: newCompactor(p.Book)}
	root := p.BookDoc.Root
	ap.applyBook(root, old, in, folder)
	data, err := yamlio.Encode(root)
	if err != nil {
		return nil, errf(http.StatusInternalServerError, "internal", "cannot write book.yaml: %v", err)
	}
	if err := checkBookBytes(data, folder, in); err != nil {
		m.Logger.Printf("edit: save check failed for %s/book.yaml: %v", pid, err)
		return nil, errf(http.StatusInternalServerError, "internal", "save check failed: %v", err)
	}
	if err := writeFile(filepath.Join(b.dir, "book.yaml"), data); err != nil {
		return nil, errf(http.StatusInternalServerError, "io", "could not write book.yaml: %v", err)
	}
	b.record("book.yaml", data)
	rev := yamlio.Rev(data)
	m.hub.fileChanged(b, "book.yaml", "", &rev, "app", session)
	return m.bookAnswer(pid, rev, true)
}

var bookKeysList = []string{"pliego", "requires", "title", "language", "product", "page", "cover", "endpapers", "spreads", "page_numbers", "defaults", "export"}

func checkBookBytes(data []byte, folder string, want *OMap) error {
	root, err := yamlio.Parse(data)
	if err != nil {
		return fmt.Errorf("the written YAML does not parse: %v", err)
	}
	bk, _ := model.NormalizeBook(root, folder)
	got, err := canonicalOf(bk)
	if err != nil {
		return err
	}
	if !equal(got, want) {
		return fmt.Errorf("read back differs: %s", diffHint(got, want))
	}
	return nil
}

func (m *Manager) bookAnswer(pid, rev string, changed bool) (*BookResult, error) {
	a, err := m.WS.Open(pid)
	if err != nil {
		return nil, projectError(err, pid)
	}
	p := a.Project
	if p.Book == nil {
		return nil, yamlErr("book.yaml", p.BookDoc.Err)
	}
	return &BookResult{Rev: p.BookDoc.Rev, Changed: changed, Book: p.Book, Geometry: geometryOf(p),
		Spreads: infosOrEmpty(a.Infos), Problems: a.Problems}, nil
}

// encodeNew writes a new file node (head comment + keys).
func encodeNew(root *yaml.Node) ([]byte, error) { return yamlio.Encode(root) }

// fileExists reports whether a path exists.
func fileExists(p string) bool { _, err := os.Lstat(p); return err == nil }
