package newbook

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"pliego/internal/i18n"
	"pliego/internal/importer"
	"pliego/internal/model"
	"pliego/internal/project"
	"pliego/internal/yamlio"
)

// Request is the body of POST /api/projects.
type Request struct {
	Title  string  `json:"title"`
	Format string  `json:"format"`
	Pages  int     `json:"pages"`
	Width  float64 `json:"width"`  // custom size only: page width, mm
	Height float64 `json:"height"` // custom size only: page height, mm
	// Endpapers: the first and last page are single pages. nil = what the format uses.
	Endpapers *bool `json:"endpapers"`
}

// Result says what was created.
type Result struct {
	Project string `json:"project"` // pid = folder name under the root
	Title   string `json:"title"`
	Format  string `json:"format"`
	Pages   int    `json:"pages"`
}

// InvalidError is a request the user can fix; Field names the input.
type InvalidError struct {
	Field   string
	Message string
	msg     i18n.Msg
}

func (e *InvalidError) Error() string { return e.Message }

// In writes the message in lang.
func (e *InvalidError) In(lang string) string {
	if e.msg.IsZero() {
		return e.Message
	}
	return e.msg.In(lang)
}

// invalid returns an InvalidError; en is an English format (catalog).
func invalid(field, en string, a ...any) error {
	m := i18n.M(en, a...)
	return &InvalidError{Field: field, Message: m.String(), msg: m}
}

// CleanTitle trims a title and checks it: 1 to MaxTitle characters, no
// control characters.
func CleanTitle(s string) (string, error) {
	t := strings.TrimSpace(s)
	if t == "" {
		return "", invalid("title", "Give the photobook a title.")
	}
	if !utf8.ValidString(t) {
		return "", invalid("title", "The title contains characters that cannot be used.")
	}
	if utf8.RuneCountInString(t) > MaxTitle {
		return "", invalid("title", "The title is too long (at most %d characters).", MaxTitle)
	}
	for _, r := range t {
		if unicode.IsControl(r) {
			return "", invalid("title", "The title cannot contain line breaks or tabs.")
		}
	}
	return t, nil
}

// Resolve validates a request and returns the clean title, the format to
// build and the page count.
func Resolve(req Request) (string, Format, int, error) {
	title, err := CleanTitle(req.Title)
	if err != nil {
		return "", Format{}, 0, err
	}
	f, ok := Find(req.Format)
	if !ok {
		return "", Format{}, 0, invalid("format", "Choose a size for the photobook.")
	}
	if f.Custom {
		for _, v := range []struct {
			field string
			mm    float64
		}{{"width", req.Width}, {"height", req.Height}} {
			if !(v.mm >= MinCustomMM && v.mm <= MaxCustomMM) { // also rejects NaN
				return "", Format{}, 0, invalid(v.field, "The page %s must be between %d and %d cm.", fieldWord(v.field), MinCustomMM/10, MaxCustomMM/10)
			}
		}
		f = CustomFormat(req.Width, req.Height)
	}
	if req.Endpapers != nil {
		f.Endpaper = *req.Endpapers
	}
	n := req.Pages
	if !f.Pages.Allowed(n) {
		step := f.Pages.Step
		if step < 2 {
			step = 2
		}
		if step == 2 {
			return "", Format{}, 0, invalid("pages", "Choose between %d and %d pages (an even number).", f.Pages.Min, f.Pages.Max)
		}
		return "", Format{}, 0, invalid("pages", "Choose between %d and %d pages, in steps of %d.", f.Pages.Min, f.Pages.Max, step)
	}
	return title, f, n, nil
}

// Create validates req and writes a new project folder under root. The folder
// name comes from the title (importer.FolderName); a taken name gets "-2",
// "-3", …: nothing is ever overwritten. book.yaml is written last, so a
// half-written folder never appears as a project, and it is removed on error.
func Create(root string, req Request) (*Result, error) {
	title, f, n, err := Resolve(req)
	if err != nil {
		return nil, err
	}
	base := importer.FolderName(title)
	var dir, pid string
	for attempt := 0; ; attempt++ {
		if attempt >= 50 {
			return nil, errors.New("could not find a free folder name")
		}
		pid = importer.FreeName(root, base)
		if !project.ValidPID(pid) {
			return nil, invalid("title", "This title cannot be used as a folder name.")
		}
		dir = filepath.Join(root, pid)
		if !project.Within(root, dir) || dir == root {
			return nil, invalid("title", "This title cannot be used as a folder name.")
		}
		err := os.Mkdir(dir, 0o755)
		if err == nil {
			break
		}
		if errors.Is(err, fs.ErrExist) {
			continue // taken meanwhile: try the next free name
		}
		return nil, i18n.Errorf("cannot create the project folder: %w", err)
	}
	if err := write(dir, title, f, n); err != nil {
		os.RemoveAll(dir) // only the folder made above
		return nil, err
	}
	// The same check as `pliego check`: a new book has no errors.
	p, err := model.Load(dir)
	if err == nil {
		if errs, _ := model.CountProblems(p.AllProblems()); errs > 0 {
			err = i18n.Errorf("the new book does not pass its check: %s", firstError(p.AllProblems()))
		}
	}
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	return &Result{Project: pid, Title: title, Format: f.ID, Pages: n}, nil
}

func firstError(ps []model.Problem) i18n.Msg {
	for _, p := range ps {
		if p.Level == model.LevelError {
			return i18n.M("%s: %s", p.File, problemText(p))
		}
	}
	return i18n.Msg{}
}

// SpreadIDs is the book order of a new book with n pages.
func SpreadIDs(f Format, n int) []string {
	var ids []string
	if f.Cover != nil {
		ids = append(ids, model.TypeCover)
	}
	if f.Endpaper {
		ids = append(ids, model.TypeEndpaperFront)
	}
	doubles := n / 2
	if f.Endpaper && f.EndpaperPages && doubles > 1 {
		doubles-- // the provider counts both single pages: 24 pages = 1 + 11 double pages + 1
	}
	for i := 1; i <= doubles; i++ {
		ids = append(ids, fmt.Sprintf("s%02d", i))
	}
	if f.Endpaper {
		ids = append(ids, model.TypeEndpaperBack)
	}
	return ids
}

func write(dir, title string, f Format, n int) error {
	if err := os.Mkdir(filepath.Join(dir, "spreads"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(".cache/\nexports/\n"), 0o644); err != nil {
		return err
	}
	ids := SpreadIDs(f, n)
	page := 1
	for _, id := range ids {
		root := yamlio.Map()
		typ := model.TypePages
		switch id {
		case model.TypeCover, model.TypeEndpaperFront, model.TypeEndpaperBack:
			typ = id
		}
		switch typ {
		case model.TypeCover:
			s := f.Cover.Base + f.Cover.PerPage*float64(n)
			root.HeadComment = fmt.Sprintf("Cover: back %s + spine %s + front %s mm", yamlio.FmtNum(f.Cover.Width, 3),
				yamlio.FmtNum(s, 3), yamlio.FmtNum(f.Cover.Width, 3))
		case model.TypePages:
			pw := yamlio.FmtNum(f.Page.Width, 3)
			root.HeadComment = fmt.Sprintf("Pages %d-%d. Left page x 0..%s, right page x %s..%s, fold at %s.",
				page, page+1, pw, pw, yamlio.FmtNum(2*f.Page.Width, 3), pw)
			page += 2
		}
		yamlio.Set(root, "type", yamlio.Str(typ))
		if err := writeYAML(filepath.Join(dir, "spreads", id+".yaml"), root); err != nil {
			return err
		}
	}
	return writeYAML(filepath.Join(dir, "book.yaml"), bookNode(title, f, ids))
}

func bookNode(title string, f Format, ids []string) *yaml.Node {
	root := yamlio.Map()
	head := "Pliego photobook. Lengths in millimetres. Hand edits are welcome; run `pliego check .` afterwards.\n"
	if f.Custom {
		head += "Created in Pliego with a custom size."
	} else {
		head += "Created in Pliego for " + f.Name + "."
	}
	root.HeadComment = head
	yamlio.Set(root, "pliego", yamlio.Quoted(model.FormatVersion))
	yamlio.Set(root, "title", yamlio.Str(title))
	if f.Product != "" {
		prod := yamlio.Map()
		yamlio.Set(prod, "name", yamlio.Str(f.Product))
		if !(f.Endpaper && f.EndpaperPages) {
			// (When the provider counts the two single pages, the book's own page
			// count is 2 lower than its range, so the range is left out.)
			pc := yamlio.FlowMap()
			yamlio.Set(pc, "min", yamlio.Int(int64(f.Pages.Min)))
			yamlio.Set(pc, "max", yamlio.Int(int64(f.Pages.Max)))
			yamlio.Set(pc, "step", yamlio.Int(int64(f.Pages.Step)))
			yamlio.Set(prod, "page_count", pc)
		}
		yamlio.Set(root, "product", prod)
	}
	page := yamlio.Map()
	yamlio.Set(page, "width", yamlio.MM(f.Page.Width))
	yamlio.Set(page, "height", yamlio.MM(f.Page.Height))
	if f.Page.Bleed != 3 {
		yamlio.Set(page, "bleed", yamlio.MM(f.Page.Bleed))
	}
	yamlio.Set(root, "page", page)
	if c := f.Cover; c != nil {
		cn := yamlio.Map()
		yamlio.Set(cn, "width", yamlio.MM(c.Width))
		yamlio.Set(cn, "height", yamlio.MM(c.Height))
		if c.Bleed != 6 {
			yamlio.Set(cn, "bleed", yamlio.MM(c.Bleed))
		}
		sp := yamlio.FlowMap()
		yamlio.Set(sp, "base", yamlio.Num(c.Base, 4))
		yamlio.Set(sp, "per_page", yamlio.Num(c.PerPage, 4))
		yamlio.Set(cn, "spine", sp)
		yamlio.Set(root, "cover", cn)
	} else {
		yamlio.Set(root, "cover", yamlio.Str("none"))
	}
	if !f.Endpaper {
		e := yamlio.FlowMap()
		yamlio.Set(e, "front", yamlio.Bool(false))
		yamlio.Set(e, "back", yamlio.Bool(false))
		yamlio.Set(root, "endpapers", e)
	}
	list := yamlio.Seq()
	pn := 1
	for _, id := range ids {
		n := yamlio.Str(id)
		if isPagesID(id) {
			n.LineComment = fmt.Sprintf("pages %d-%d", pn, pn+1)
			pn += 2
		}
		yamlio.Append(list, n)
	}
	yamlio.Set(root, "spreads", list)
	def := yamlio.Map()
	yamlio.Set(def, "background", yamlio.Quoted("#ffffff"))
	yamlio.Set(root, "defaults", def)
	return root
}

func writeYAML(path string, root *yaml.Node) error {
	data, err := yamlio.Encode(root)
	if err != nil {
		return err
	}
	_, err = yamlio.WriteAtomic(path, data)
	return err
}

// isPagesID reports whether id is an inner double page id ("s01").
func isPagesID(id string) bool {
	return len(id) > 1 && id[0] == 's' && strings.Trim(id[1:], "0123456789") == ""
}

// fieldWord names a size input ("width", "height") in messages.
func fieldWord(field string) i18n.Msg {
	switch field {
	case "width":
		return i18n.M("width")
	case "height":
		return i18n.M("height")
	}
	return i18n.Raw(field)
}

// problemText is a problem's message, in the reader's language when it can be.
type problemText model.Problem

func (p problemText) In(lang string) string { return model.Problem(p).In(lang).Message }
