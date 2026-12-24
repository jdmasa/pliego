package edit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"pliego/internal/model"
	"pliego/internal/yamlio"
)

// Double pages (editor.md §9): add, delete (to .cache/deleted/), restore and
// reorder. These operations write book.yaml (and create or move spread
// files); the head comments of other spread files are left alone (§4.7).

// AddRequest is the body of POST …/spreads (one of three forms).
type AddRequest struct {
	After   *string         `json:"after"`
	Count   int             `json:"count"`
	Restore string          `json:"restore"`
	ID      string          `json:"id"`
	Spread  json.RawMessage `json:"spread"`
	// Comments are the extra head comment lines of the deleted file (from the
	// delete answer), written back when the trash copy is gone (review data-F2).
	Comments []string `json:"comments,omitempty"`
}

// Deleted is the "deleted" member of a delete answer.
type Deleted struct {
	ID    string         `json:"id"`
	After *string        `json:"after"`
	Index int            `json:"index"`
	Trash *string        `json:"trash"`
	Doc   map[string]any `json:"doc"`
	// Comments are the head comment lines of the file other than the app's
	// position line ("# Imported from FotoLibro (sheet 27).").
	Comments []string `json:"comments,omitempty"`
}

// SpreadsResult is the SpreadsChanged answer.
type SpreadsResult struct {
	BookRev     string           `json:"book_rev"`
	BookSpreads []string         `json:"book_spreads"`
	Spreads     any              `json:"spreads"`
	Geometry    map[string]any   `json:"geometry"`
	Problems    []model.Problem  `json:"problems"`
	Created     []string         `json:"created,omitempty"`
	Docs        []map[string]any `json:"docs,omitempty"`
	Deleted     *Deleted         `json:"deleted,omitempty"`
}

// MaxAddCount is the most double pages one call adds.
const MaxAddCount = 50

const deletedRel = ".cache/deleted"

var (
	sidNumRe = regexp.MustCompile(`^s(\d{1,6})$`)
	trashRe  = regexp.MustCompile(`^(\d{8}-\d{6})(-\d+)?-([A-Za-z0-9_-]{1,40})\.yaml$`)
)

// opStart takes the write mutex, checks the session and the book rev and
// loads the project. The caller must unlock b.mu.
func (m *Manager) opStart(pid, ifMatch, session string) (*bookState, *model.Project, error) {
	b, err := m.book(pid)
	if err != nil {
		return nil, nil, err
	}
	ifMatch = CleanRev(ifMatch)
	if ifMatch == "" {
		return nil, nil, errf(http.StatusPreconditionRequired, "precondition_required", "If-Match with the book's rev is required")
	}
	b.mu.Lock()
	if err := m.locks.check(b, session); err != nil {
		b.mu.Unlock()
		return nil, nil, err
	}
	p, err := model.Load(b.dir)
	if err != nil {
		b.mu.Unlock()
		return nil, nil, errf(http.StatusInternalServerError, "io", "cannot read the book: %v", err)
	}
	if p.BookDoc.Rev != ifMatch {
		rev := p.BookDoc.Rev
		var cur any
		if p.Book != nil {
			cur = map[string]any{"rev": rev, "book": p.Book}
		}
		b.mu.Unlock()
		return nil, nil, conflict(cur, &rev)
	}
	if p.Book == nil {
		b.mu.Unlock()
		return nil, nil, yamlErr("book.yaml", p.BookDoc.Err)
	}
	return b, p, nil
}

func typeOf(p *model.Project, id string) string {
	if e := p.Entry(id); e != nil {
		return e.Type
	}
	return model.ImpliedType(id)
}

func pagesCount(p *model.Project, list []string) int {
	n := 0
	for _, id := range list {
		if typeOf(p, id) == model.TypePages {
			n++
		}
	}
	return n
}

// nextFreeNumber is the next sNN number: higher than every sNN in the book,
// in spreads/ and in the trash.
func nextFreeNumber(p *model.Project, dir string) int {
	max := 0
	see := func(id string) {
		if mm := sidNumRe.FindStringSubmatch(id); mm != nil {
			if n, err := strconv.Atoi(mm[1]); err == nil && n > max {
				max = n
			}
		}
	}
	for _, id := range p.Book.Spreads {
		see(id)
	}
	if ents, err := os.ReadDir(filepath.Join(dir, "spreads")); err == nil {
		for _, de := range ents {
			see(strings.TrimSuffix(de.Name(), ".yaml"))
		}
	}
	if ents, err := os.ReadDir(filepath.Join(dir, filepath.FromSlash(deletedRel))); err == nil {
		for _, de := range ents {
			if mm := trashRe.FindStringSubmatch(de.Name()); mm != nil {
				see(mm[3])
			}
		}
	}
	return max + 1
}

func sidFor(n int) string { return fmt.Sprintf("s%02d", n) }

// insertIndex returns where new double pages go in the book list.
func insertIndex(p *model.Project, after *string) (int, error) {
	list := p.Book.Spreads
	if after == nil {
		last := -1
		for i, id := range list {
			if typeOf(p, id) == model.TypePages {
				last = i
			}
		}
		if last >= 0 {
			return last + 1, nil
		}
		for i, id := range list {
			if typeOf(p, id) == model.TypeEndpaperBack {
				return i, nil
			}
		}
		return len(list), nil
	}
	idx := -1
	for i, id := range list {
		if id == *after {
			idx = i
		}
	}
	if idx < 0 {
		return 0, errf(http.StatusUnprocessableEntity, "invalid", "%q is not a double page of this book", *after).
			with("problems", []InputProblem{{Path: "after", Message: "unknown spread"}})
	}
	switch typeOf(p, *after) {
	case model.TypePages:
		return idx + 1, nil
	case model.TypeCover, model.TypeEndpaperFront:
		// The first double page: after the cover and the front endpaper.
		pos := idx + 1
		for pos < len(list) {
			t := typeOf(p, list[pos])
			if t != model.TypeCover && t != model.TypeEndpaperFront {
				break
			}
			pos++
		}
		return pos, nil
	}
	return 0, errf(http.StatusUnprocessableEntity, "invalid", "double pages cannot be added after the back endpaper").
		with("problems", []InputProblem{{Path: "after", Message: "not after the back endpaper"}})
}

// firstPageNumber is the number of the first left page (page_numbers.first).
func firstPageNumber(b *model.Book) int {
	if b.PageNumbers != nil {
		return b.PageNumbers.First
	}
	return 1
}

// writeBookList writes book.yaml with a new spreads list, reusing the item
// nodes (and their comments) of the ids that stay, and refreshing the
// "# pages a-b" comments. b.mu held.
func (m *Manager) writeBookList(b *bookState, p *model.Project, list []string, types map[string]string) (string, error) {
	return m.writeBookListEP(b, p, list, types, nil)
}

// writeBookListEP is writeBookList that can also change `endpapers` (ep != nil).
func (m *Manager) writeBookListEP(b *bookState, p *model.Project, list []string, types map[string]string, ep *model.Endpapers) (string, error) {
	root := p.BookDoc.Root
	if ep != nil {
		var pairs []pair
		if !(ep.Front && ep.Back) { // both on is the default: leave the key out
			fm := yamlio.FlowMap()
			yamlio.Set(fm, "front", yamlio.Bool(ep.Front))
			yamlio.Set(fm, "back", yamlio.Bool(ep.Back))
			pairs = []pair{{"endpapers", fm}}
		}
		replaceGroup(root, []string{"endpapers"}, pairs, rankOf(bookOrder))
	}
	seq := yamlio.Get(root, "spreads")
	if seq == nil || seq.Kind != yaml.SequenceNode {
		return "", errf(http.StatusInternalServerError, "internal", "book.yaml has no spreads list")
	}
	nodes := map[string]*yaml.Node{}
	for _, it := range seq.Content {
		if it.Kind == yaml.ScalarNode {
			if _, dup := nodes[it.Value]; !dup {
				nodes[it.Value] = it
			}
		}
	}
	content := make([]*yaml.Node, 0, len(list))
	for _, id := range list {
		n := nodes[id]
		if n == nil {
			n = yamlio.Str(id)
		} else {
			delete(nodes, id)
		}
		content = append(content, n)
	}
	seq.Content = content
	all := map[string]string{}
	for _, e := range p.Spreads {
		all[e.ID] = e.Type
	}
	for k, v := range types {
		all[k] = v
	}
	refreshBookComments(root, all, firstPageNumber(p.Book))
	data, err := yamlio.Encode(root)
	if err != nil {
		return "", errf(http.StatusInternalServerError, "internal", "cannot write book.yaml: %v", err)
	}
	// Read-back check: the list is what was meant and nothing else changed.
	folder := strings.TrimSuffix(filepath.Base(b.dir), ".pliego")
	wb := p.Book
	if ep != nil {
		c := *p.Book
		c.Endpapers = *ep
		wb = &c
	}
	want, err := canonicalOf(wb)
	if err != nil {
		return "", errf(http.StatusInternalServerError, "internal", "%v", err)
	}
	lv := make([]any, len(list))
	for i, id := range list {
		lv[i] = id
	}
	want.Set("spreads", lv)
	if err := checkBookBytes(data, folder, want); err != nil {
		m.Logger.Printf("edit: save check failed for %s/book.yaml: %v", b.pid, err)
		return "", errf(http.StatusInternalServerError, "internal", "save check failed: %v", err)
	}
	if err := writeFile(filepath.Join(b.dir, "book.yaml"), data); err != nil {
		return "", errf(http.StatusInternalServerError, "io", "could not write book.yaml: %v", err)
	}
	b.record("book.yaml", data)
	return yamlio.Rev(data), nil
}

// newSpreadRoot is the node of a new, empty double page file.
func newSpreadRoot(head string) *yaml.Node {
	root := yamlio.Map()
	root.HeadComment = head
	yamlio.Set(root, "type", yamlio.Str(model.TypePages))
	return root
}

// pagesHeadAt is the head comment of a pages spread at position idx of list.
func pagesHeadAt(p *model.Project, list []string, types map[string]string, idx int) string {
	page := firstPageNumber(p.Book)
	for i := 0; i < idx; i++ {
		t := types[list[i]]
		if t == "" {
			t = typeOf(p, list[i])
		}
		if t == model.TypePages {
			page += 2
		}
	}
	return pagesHead(page, p.Book.Page.Width)
}

// AddSpreads is POST /api/projects/{pid}/spreads (editor.md §9.1, §9.2).
func (m *Manager) AddSpreads(pid, ifMatch, session string, req AddRequest) (*SpreadsResult, error) {
	modes := 0
	if req.Count != 0 {
		modes++
	}
	if req.Restore != "" {
		modes++
	}
	if req.ID != "" || len(req.Spread) > 0 {
		modes++
	}
	if modes != 1 {
		return nil, errf(http.StatusBadRequest, "bad_request", "give exactly one of count, restore or id + spread")
	}
	if req.Count != 0 && (req.Count < 1 || req.Count > MaxAddCount) {
		return nil, errf(http.StatusUnprocessableEntity, "invalid", "count must be between 1 and %d", MaxAddCount).
			with("problems", []InputProblem{{Path: "count", Message: "1 to 50"}})
	}
	b, p, err := m.opStart(pid, ifMatch, session)
	if err != nil {
		return nil, err
	}
	defer b.mu.Unlock()
	pos, err := insertIndex(p, req.After)
	if err != nil {
		return nil, err
	}
	list := p.Book.Spreads
	n := 1
	if req.Count > 0 {
		n = req.Count
	}
	if pagesCount(p, list)+n > MaxSpreads {
		return nil, errf(http.StatusUnprocessableEntity, "invalid", "Pliego can't add more double pages (the most is %d)", MaxSpreads).
			with("problems", []InputProblem{{Path: "count", Message: "too many double pages"}})
	}
	var ids []string
	switch {
	case req.Count > 0:
		first := nextFreeNumber(p, b.dir)
		for i := 0; i < n; i++ {
			ids = append(ids, sidFor(first+i))
		}
	case req.Restore != "":
		mm := trashRe.FindStringSubmatch(req.Restore)
		if mm == nil {
			return nil, errf(http.StatusBadRequest, "bad_request", "invalid trash name %q", req.Restore)
		}
		ids = []string{mm[3]}
	default:
		if !model.ValidID(req.ID) {
			return nil, errf(http.StatusBadRequest, "bad_request", "invalid spread id %q", req.ID)
		}
		ids = []string{req.ID}
	}
	for _, id := range ids {
		taken := p.Entry(id) != nil || fileExists(filepath.Join(b.dir, "spreads", id+".yaml"))
		if model.ImpliedType(id) != model.TypePages {
			taken = true
		}
		if taken {
			return nil, errf(http.StatusConflict, "exists", "a double page %q already exists", id).with("id", id)
		}
	}
	newList := make([]string, 0, len(list)+len(ids))
	newList = append(newList, list[:pos]...)
	newList = append(newList, ids...)
	newList = append(newList, list[pos:]...)
	types := map[string]string{}
	for _, id := range ids {
		types[id] = model.TypePages
	}

	// Create the spread files, undoing on failure.
	var created []string // project-relative paths
	undo := func() {
		for _, rel := range created {
			os.Remove(filepath.Join(b.dir, filepath.FromSlash(rel)))
		}
	}
	if err := os.MkdirAll(filepath.Join(b.dir, "spreads"), 0o755); err != nil {
		return nil, errf(http.StatusInternalServerError, "io", "cannot create spreads/: %v", err)
	}
	switch {
	case req.Count > 0:
		for i, id := range ids {
			root := newSpreadRoot(pagesHeadAt(p, newList, types, pos+i))
			data, err := encodeNew(root)
			if err == nil {
				err = writeFile(filepath.Join(b.dir, "spreads", id+".yaml"), data)
			}
			if err != nil {
				undo()
				return nil, errf(http.StatusInternalServerError, "io", "could not write spreads/%s.yaml: %v", id, err)
			}
			created = append(created, "spreads/"+id+".yaml")
			b.record("spreads/"+id+".yaml", data)
		}
	case req.Restore != "":
		src := filepath.Join(b.dir, filepath.FromSlash(deletedRel), req.Restore)
		if !fileExists(src) {
			return nil, errf(http.StatusNotFound, "not_found", "the deleted double page %q is no longer in the trash", req.Restore)
		}
		rel := "spreads/" + ids[0] + ".yaml"
		if err := yamlio.Rename(src, filepath.Join(b.dir, filepath.FromSlash(rel))); err != nil {
			return nil, errf(http.StatusInternalServerError, "io", "could not restore %s: %v", rel, err)
		}
		undo = func() { yamlio.Rename(filepath.Join(b.dir, filepath.FromSlash(rel)), src) }
		data, _ := os.ReadFile(filepath.Join(b.dir, filepath.FromSlash(rel)))
		b.record(rel, data)
	default:
		data, err := m.newSpreadBytes(p, ids[0], req.Spread, pagesHeadAt(p, newList, types, pos)+extraHead(req.Comments))
		if err != nil {
			return nil, err
		}
		rel := "spreads/" + ids[0] + ".yaml"
		if err := writeFile(filepath.Join(b.dir, filepath.FromSlash(rel)), data); err != nil {
			return nil, errf(http.StatusInternalServerError, "io", "could not write %s: %v", rel, err)
		}
		created = append(created, rel)
		b.record(rel, data)
	}
	bookRev, err := m.writeBookList(b, p, newList, types)
	if err != nil {
		undo()
		return nil, err
	}
	m.hub.fileChanged(b, "book.yaml", "", &bookRev, "app", session)
	for _, id := range ids {
		rel := "spreads/" + id + ".yaml"
		if data, err := os.ReadFile(filepath.Join(b.dir, filepath.FromSlash(rel))); err == nil {
			rev := yamlio.Rev(data)
			m.hub.fileChanged(b, rel, id, &rev, "app", session)
		}
	}
	res, err := m.spreadsAnswer(pid)
	if err != nil {
		return nil, err
	}
	res.Created = ids
	res.Docs = []map[string]any{}
	for _, id := range ids {
		if doc, err := m.spreadDoc(pid, id); err == nil && doc != nil {
			res.Docs = append(res.Docs, doc)
		}
	}
	return res, nil
}

// newSpreadBytes writes a double page from a client document (restore
// without the trash file) with the canonical writer.
func (m *Manager) newSpreadBytes(p *model.Project, id string, raw json.RawMessage, head string) ([]byte, error) {
	v, err := decodeOrdered(raw)
	if err != nil {
		return nil, errf(http.StatusBadRequest, "bad_request", "spread is not valid JSON: %v", err)
	}
	o, ok := v.(*OMap)
	if !ok {
		return nil, errf(http.StatusBadRequest, "bad_request", "spread must be an object")
	}
	in := canonicalSpreadish(stripDerived(o).(*OMap))
	if probs := validateSpread(in, model.TypePages, p.Book, map[string]*OMap{}); len(probs) > 0 {
		return nil, invalid(probs)
	}
	root := newSpreadRoot(head)
	rel := "spreads/" + id + ".yaml"
	ctx := model.SpreadContext{ID: id, File: rel, ImpliedType: model.TypePages, Book: p.Book}
	s0, _ := model.NormalizeSpread(root, ctx)
	old, err := canonicalOf(s0)
	if err != nil {
		return nil, errf(http.StatusInternalServerError, "internal", "%v", err)
	}
	ap := &applier{c: newCompactor(p.Book)}
	ap.applySpread(root, old, in)
	data, err := yamlio.Encode(root)
	if err != nil {
		return nil, errf(http.StatusInternalServerError, "internal", "cannot write the spread: %v", err)
	}
	if err := checkSpreadBytes(data, ctx, in); err != nil {
		m.Logger.Printf("edit: save check failed for restored %s: %v", rel, err)
		return nil, errf(http.StatusInternalServerError, "internal", "save check failed: %v", err)
	}
	return data, nil
}

// DeleteSpread is DELETE /api/projects/{pid}/spreads/{sid}?rev= (editor.md §9.2).
func (m *Manager) DeleteSpread(pid, sid, ifMatch, spreadRev, session string) (*SpreadsResult, error) {
	if !model.ValidID(sid) {
		return nil, errf(http.StatusBadRequest, "bad_request", "invalid spread id %q", sid)
	}
	spreadRev = CleanRev(spreadRev)
	if spreadRev == "" {
		return nil, errf(http.StatusPreconditionRequired, "precondition_required", "rev (the spread's rev) is required")
	}
	b, p, err := m.opStart(pid, ifMatch, session)
	if err != nil {
		return nil, err
	}
	defer b.mu.Unlock()
	list := p.Book.Spreads
	idx := -1
	for i, id := range list {
		if id == sid {
			idx = i
		}
	}
	e := p.Entry(sid)
	if idx < 0 || e == nil {
		return nil, errf(http.StatusNotFound, "not_found", "double page %q not found", sid)
	}
	if e.Type != model.TypePages {
		return nil, ErrNotPages
	}
	if pagesCount(p, list) <= 1 {
		return nil, ErrLastSpread
	}
	rel := "spreads/" + sid + ".yaml"
	if e.Doc != nil && e.Doc.Rev != spreadRev {
		cur, _ := m.spreadDoc(pid, sid)
		rev := e.Doc.Rev
		return nil, conflict(cur, &rev)
	}
	del := &Deleted{ID: sid, Index: idx}
	if idx > 0 {
		a := list[idx-1]
		del.After = &a
	}
	if e.Doc != nil && e.Doc.Err == nil {
		del.Doc, _ = m.spreadDoc(pid, sid)
	}
	if data, err := os.ReadFile(filepath.Join(b.dir, filepath.FromSlash(rel))); err == nil {
		del.Comments = headComments(data)
	}
	newList := append(append([]string{}, list[:idx]...), list[idx+1:]...)
	undo := func() {}
	if e.Doc != nil {
		tdir := filepath.Join(b.dir, filepath.FromSlash(deletedRel))
		if err := os.MkdirAll(tdir, 0o755); err != nil {
			return nil, errf(http.StatusInternalServerError, "io", "cannot create the trash folder: %v", err)
		}
		ts := time.Now().Format("20060102-150405")
		name := ""
		for i := 1; i < 1000; i++ {
			n := ts + "-" + sid + ".yaml"
			if i > 1 {
				n = fmt.Sprintf("%s-%d-%s.yaml", ts, i, sid)
			}
			if !fileExists(filepath.Join(tdir, n)) {
				name = n
				break
			}
		}
		if name == "" {
			return nil, errf(http.StatusInternalServerError, "io", "no free name in the trash folder")
		}
		src, dst := filepath.Join(b.dir, filepath.FromSlash(rel)), filepath.Join(tdir, name)
		if err := yamlio.Rename(src, dst); err != nil {
			return nil, errf(http.StatusInternalServerError, "io", "could not move %s to the trash: %v", rel, err)
		}
		undo = func() { yamlio.Rename(dst, src) }
		del.Trash = &name
	}
	bookRev, err := m.writeBookList(b, p, newList, nil)
	if err != nil {
		undo()
		return nil, err
	}
	b.recordGone(rel)
	m.hub.fileChanged(b, "book.yaml", "", &bookRev, "app", session)
	m.hub.fileChanged(b, rel, sid, nil, "app", session)
	res, err := m.spreadsAnswer(pid)
	if err != nil {
		return nil, err
	}
	res.Deleted = del
	return res, nil
}

// Reorder is POST /api/projects/{pid}/spreads/reorder (editor.md §9.3).
func (m *Manager) Reorder(pid, ifMatch, session string, order []string) (*SpreadsResult, error) {
	b, p, err := m.opStart(pid, ifMatch, session)
	if err != nil {
		return nil, err
	}
	defer b.mu.Unlock()
	list := p.Book.Spreads
	if len(order) != len(list) {
		return nil, errf(http.StatusUnprocessableEntity, "invalid", "order must list every spread of the book once").
			with("problems", []InputProblem{{Path: "order", Message: "not the book's spreads"}})
	}
	count := map[string]int{}
	for _, id := range list {
		count[id]++
	}
	for _, id := range order {
		count[id]--
	}
	for _, c := range count {
		if c != 0 {
			return nil, errf(http.StatusUnprocessableEntity, "invalid", "order must list every spread of the book once").
				with("problems", []InputProblem{{Path: "order", Message: "not the book's spreads"}})
		}
	}
	same := true
	for i := range list {
		if list[i] != order[i] {
			same = false
			if typeOf(p, list[i]) != model.TypePages || typeOf(p, order[i]) != model.TypePages {
				return nil, ErrNotPages
			}
		}
	}
	if !same {
		bookRev, err := m.writeBookList(b, p, order, nil)
		if err != nil {
			return nil, err
		}
		m.hub.fileChanged(b, "book.yaml", "", &bookRev, "app", session)
	}
	return m.spreadsAnswer(pid)
}

// spreadsAnswer builds a SpreadsChanged answer from a fresh analysis.
func (m *Manager) spreadsAnswer(pid string) (*SpreadsResult, error) {
	a, err := m.WS.Open(pid)
	if err != nil {
		return nil, projectError(err, pid)
	}
	p := a.Project
	if p.Book == nil {
		return nil, yamlErr("book.yaml", p.BookDoc.Err)
	}
	probs := a.Problems
	if probs == nil {
		probs = []model.Problem{}
	}
	return &SpreadsResult{BookRev: p.BookDoc.Rev, BookSpreads: p.Book.Spreads, Spreads: infosOrEmpty(a.Infos),
		Geometry: geometryOf(p), Problems: probs}, nil
}

// headComments returns the comment lines at the top of a spread file, except
// the app's position line (it is regenerated for the new place).
func headComments(data []byte) []string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		t := strings.TrimRight(line, " \t")
		if t == "" {
			continue
		}
		if !strings.HasPrefix(t, "#") {
			break
		}
		if spreadHeadPages.MatchString(t) || spreadHeadCover.MatchString(t) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// extraHead turns comment lines from a client back into head comment lines
// ("" when there are none). Only plain one-line comments are taken.
func extraHead(lines []string) string {
	var b strings.Builder
	for i, l := range lines {
		if i >= 20 {
			break
		}
		if !strings.HasPrefix(l, "#") || strings.ContainsAny(l, "\r\n") || len(l) > 500 {
			continue
		}
		b.WriteString("\n" + l)
	}
	return b.String()
}
