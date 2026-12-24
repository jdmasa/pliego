package i18n

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestCatalogParses(t *testing.T) {
	c, err := Catalog()
	if err != nil {
		t.Fatal(err)
	}
	if len(c) == 0 {
		t.Fatal("empty catalog")
	}
	for k, v := range c {
		if strings.TrimSpace(v) == "" {
			t.Errorf("%q: empty translation", k)
		}
	}
}

var verbRE = regexp.MustCompile(`%(\[\d+\])?[-+# 0]*(\d+|\*)?(\.(\d+|\*)?)?[a-zA-Z%]`)

// verbs lists the fmt verbs of a format, without explicit argument indexes.
func verbs(s string) []string {
	var out []string
	for _, m := range verbRE.FindAllString(s, -1) {
		if m == "%%" {
			continue
		}
		out = append(out, regexp.MustCompile(`\[\d+\]`).ReplaceAllString(m, ""))
	}
	sort.Strings(out)
	return out
}

func TestCatalogKeepsVerbs(t *testing.T) {
	c, _ := Catalog()
	for k, v := range c {
		a, b := verbs(k), verbs(v)
		if strings.Join(a, " ") != strings.Join(b, " ") {
			t.Errorf("%q â†’ %q: verbs %v â‰  %v", k, v, a, b)
		}
		if strings.Contains(v, "[") && regexp.MustCompile(`%\[\d+\]`).MatchString(v) {
			// Explicit indexes must cover every verb, or fmt counts on from the last one.
			if n := len(regexp.MustCompile(`%\[\d+\]`).FindAllString(v, -1)); n != len(b) {
				t.Errorf("%q: use explicit indexes on every verb or on none", v)
			}
		}
	}
}

// TestEveryTextHasEntry scans the repository: every string literal passed as
// the English text of a translating call has a Catalan entry. A translating
// call is i18n.T (2nd argument), i18n.M / i18n.Errorf (1st), or any function
// or method whose string parameter is named "en" (by convention, docs/i18n.md).
func TestEveryTextHasEntry(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	type file struct {
		pkg string
		f   *ast.File
	}
	var files []file
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "web", "bin", "testdata", "node_modules", ".git", "devtools", "pha":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		files = append(files, file{f.Name.Name, f})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	type key struct{ pkg, name string }
	idx := map[key]int{{"i18n", "T"}: 1, {"i18n", "M"}: 0, {"i18n", "Errorf"}: 0}
	for _, fl := range files {
		for _, d := range fl.f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Type.Params == nil {
				continue
			}
			i := 0
			for _, p := range fd.Type.Params.List {
				n := len(p.Names)
				if n == 0 {
					n = 1
				}
				for j := 0; j < n; j++ {
					if j < len(p.Names) && p.Names[j].Name == "en" {
						if id, ok := p.Type.(*ast.Ident); ok && id.Name == "string" {
							idx[key{fl.pkg, fd.Name.Name}] = i
						}
					}
					i++
				}
			}
		}
	}
	c, _ := Catalog()
	checked, missing := 0, 0
	for _, fl := range files {
		imports := map[string]bool{}
		for _, im := range fl.f.Imports {
			p, _ := strconv.Unquote(im.Path.Value)
			name := p[strings.LastIndex(p, "/")+1:]
			if im.Name != nil {
				name = im.Name.Name
			}
			imports[name] = true
		}
		ast.Inspect(fl.f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			at, found := -1, false
			switch fn := call.Fun.(type) {
			case *ast.Ident:
				at, found = idx[key{fl.pkg, fn.Name}]
			case *ast.SelectorExpr:
				x, isIdent := fn.X.(*ast.Ident)
				if isIdent && imports[x.Name] {
					at, found = idx[key{x.Name, fn.Sel.Name}] // pkg.F
				} else {
					at, found = idx[key{fl.pkg, fn.Sel.Name}]
				}
			}
			if !found || at >= len(call.Args) {
				return true
			}
			s, ok := literal(call.Args[at])
			if !ok {
				return true
			}
			checked++
			if _, ok := c[s]; !ok {
				missing++
				t.Errorf("%s: no Catalan entry for %q", fset.Position(call.Pos()), s)
			}
			return true
		})
	}
	t.Logf("%d texts checked, %d catalog entries", checked, len(c))
	if checked == 0 {
		t.Fatal("no translating call found")
	}
}

// literal evaluates a string literal or a + of string literals.
func literal(e ast.Expr) (string, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(v.Value)
		return s, err == nil
	case *ast.BinaryExpr:
		if v.Op != token.ADD {
			return "", false
		}
		a, ok1 := literal(v.X)
		b, ok2 := literal(v.Y)
		return a + b, ok1 && ok2
	case *ast.ParenExpr:
		return literal(v.X)
	}
	return "", false
}

func TestFromRequest(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/app", nil)
	if l := FromRequest(r); l != EN {
		t.Fatalf("default %q", l)
	}
	r.Header.Set(Header, "ca")
	if l := FromRequest(r); l != CA {
		t.Fatalf("header %q", l)
	}
	r = httptest.NewRequest("GET", "/api/events?lang=ca", nil)
	if l := FromRequest(r); l != CA {
		t.Fatalf("query %q", l)
	}
	r.Header.Set(Header, "xx")
	if l := FromRequest(r); l != CA {
		t.Fatalf("bad header should fall back to the query: %q", l)
	}
}

func TestTAndNum(t *testing.T) {
	catalog = map[string]string{"%.1f cm wide": "%.1f cm d'amplada", "x %s": "y %s"}
	loadOnce.Do(func() {})
	defer func() { loadOnce = sync.Once{}; catalog = nil }()
	if got := T(CA, "%.1f cm wide", 20.5); got != "20,5 cm d'amplada" {
		t.Errorf("ca: %q", got)
	}
	if got := T(EN, "%.1f cm wide", 20.5); got != "20.5 cm wide" {
		t.Errorf("en: %q", got)
	}
	if got := T(CA, "not in the catalog %d", 3); got != "not in the catalog 3" {
		t.Errorf("fallback: %q", got)
	}
	if got := Num(CA, 3.25, 2); got != "3,25" {
		t.Errorf("Num: %q", got)
	}
	inner := Errorf("x %s", "a")
	if got := T(CA, "x %s", inner); got != "y y a" {
		t.Errorf("nested: %q", got)
	}
	base := os.ErrNotExist
	e := Errorf("x %w", base)
	if !errors.Is(e, base) || e.Error() != "x "+base.Error() || Localize(CA, e) != "x "+base.Error() {
		t.Errorf("wrap: %v / %q", e, Localize(CA, e))
	}
}
