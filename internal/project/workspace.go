package project

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"pliego/internal/fonts"
	"pliego/internal/model"
)

// Workspace is the projects root: every immediate subfolder that contains
// book.yaml is a project.
type Workspace struct {
	Root  string // absolute, symlinks resolved
	Fonts *fonts.Resolver
	cache analysisCache
}

// NewWorkspace opens a projects root.
func NewWorkspace(root string, resolver *fonts.Resolver) (*Workspace, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(real)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, errors.New(root + " is not a folder")
	}
	return &Workspace{Root: real, Fonts: resolver}, nil
}

// ProjectDir returns the folder of a project id.
func (w *Workspace) ProjectDir(pid string) (string, error) {
	if !ValidPID(pid) {
		return "", ErrBadID
	}
	dir := filepath.Join(w.Root, pid)
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", ErrNotFound
	}
	if !Within(w.Root, real) || real == w.Root {
		return "", ErrForbidden
	}
	st, err := os.Stat(filepath.Join(real, "book.yaml"))
	if err != nil || !st.Mode().IsRegular() {
		return "", ErrNotFound
	}
	return real, nil
}

// Open analyses a project (cached until any of its files changes).
func (w *Workspace) Open(pid string) (*Analysis, error) {
	dir, err := w.ProjectDir(pid)
	if err != nil {
		return nil, err
	}
	return w.cache.get(dir, pid, w.Fonts)
}

// ListError is the error of a project whose book.yaml cannot be parsed.
type ListError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
}

// PageSize is the page size of a list entry.
type PageSize struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// ProblemCount counts errors and warnings.
type ProblemCount struct {
	Errors   int `json:"errors"`
	Warnings int `json:"warnings"`
}

// ListEntry is one project in GET /api/projects.
type ListEntry struct {
	ID          string        `json:"id"`
	Title       *string       `json:"title"`
	Product     *string       `json:"product"`
	Page        *PageSize     `json:"page"`
	PageCount   *int          `json:"page_count"`
	SpreadCount *int          `json:"spread_count"`
	Cover       *bool         `json:"cover"`
	Modified    *string       `json:"modified"`
	Problems    *ProblemCount `json:"problems"`
	Error       *ListError    `json:"error"`
	sortKey     string
}

// List returns every project under the root, sorted by title.
func (w *Workspace) List() []ListEntry {
	out := []ListEntry{}
	ents, err := os.ReadDir(w.Root)
	if err != nil {
		return out
	}
	for _, de := range ents {
		name := de.Name()
		if !ValidPID(name) {
			continue
		}
		if _, err := w.ProjectDir(name); err != nil {
			continue
		}
		a, err := w.Open(name)
		if err != nil {
			continue
		}
		e := ListEntry{ID: name, sortKey: strings.ToLower(name)}
		p := a.Project
		if p.Book == nil {
			de := p.BookDoc.Err
			e.Error = &ListError{Code: model.CodeYAML, Message: de.Message, File: "book.yaml", Line: de.Line, Column: de.Column}
			out = append(out, e)
			continue
		}
		b := p.Book
		e.Title, e.Product = &b.Title, b.Product.Name
		e.sortKey = strings.ToLower(b.Title)
		e.Page = &PageSize{b.Page.Width, b.Page.Height}
		pc, sc, cv := p.Layout.PageCount, len(b.Spreads), b.Cover != nil
		e.PageCount, e.SpreadCount, e.Cover = &pc, &sc, &cv
		mod := a.Modified.UTC().Format(time.RFC3339)
		e.Modified = &mod
		errs, warns := model.CountProblems(a.Problems)
		e.Problems = &ProblemCount{errs, warns}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].sortKey != out[j].sortKey {
			return out[i].sortKey < out[j].sortKey
		}
		return out[i].ID < out[j].ID
	})
	return out
}
