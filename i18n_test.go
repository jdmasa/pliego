package pliego

// Checks of the interface translations (docs/i18n.md): every text the web UI wraps in t() / tn() has a
// Catalan entry, the dictionaries are valid, and each translation keeps the same {placeholders}.

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const jsLit = "('(?:[^'\\\\\\n]|\\\\.)*'|\"(?:[^\"\\\\\\n]|\\\\.)*\"|`[^`$]*`)"

var (
	reT  = regexp.MustCompile(`(?:^|[^\w.$])t\(\s*` + jsLit)
	reTn = regexp.MustCompile(`(?:^|[^\w.$])tn\([^,()]+(?:\([^()]*\))?[^,()]*,\s*` + jsLit + `\s*,\s*` + jsLit)
	rePh = regexp.MustCompile(`\{(\w+)\}`)
)

// jsUnquote turns a JS string literal into its value (the escapes the UI code uses).
func jsUnquote(lit string) string {
	body := lit[1 : len(lit)-1]
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c != '\\' || i+1 >= len(body) {
			b.WriteByte(c)
			continue
		}
		i++
		switch body[i] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'u':
			if i+4 < len(body) {
				if v, err := strconv.ParseUint(body[i+1:i+5], 16, 32); err == nil {
					b.WriteRune(rune(v))
					i += 4
					continue
				}
			}
			b.WriteByte('u')
		default:
			b.WriteByte(body[i])
		}
	}
	return b.String()
}

func loadDict(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := strings.TrimSpace(string(raw))
	s = strings.TrimPrefix(s, "export default")
	s = strings.TrimSuffix(strings.TrimSpace(s), ";")
	m := map[string]string{}
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("%s: not `export default {strict JSON};`: %v", path, err)
	}
	return m
}

func placeholders(s string) string {
	var out []string
	for _, m := range rePh.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

func TestCatalanDictionaryComplete(t *testing.T) {
	dict := map[string]string{}
	files, _ := filepath.Glob("web/js/i18n/ca-*.js")
	if len(files) == 0 {
		t.Fatal("no web/js/i18n/ca-*.js dictionaries")
	}
	for _, f := range files {
		for k, v := range loadDict(t, f) {
			if strings.TrimSpace(v) == "" {
				t.Errorf("%s: empty translation for %q", f, k)
			}
			if placeholders(k) != placeholders(v) {
				t.Errorf("%s: placeholders differ: %q → %q", f, k, v)
			}
			dict[k] = v
		}
	}
	missing := map[string][]string{}
	err := filepath.WalkDir("web/js", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".js") || strings.Contains(filepath.ToSlash(p), "/i18n") {
			return err
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		var lits []string
		for _, m := range reT.FindAllStringSubmatch(string(src), -1) {
			lits = append(lits, m[1])
		}
		for _, m := range reTn.FindAllStringSubmatch(string(src), -1) {
			lits = append(lits, m[1], m[2])
		}
		for _, lit := range lits {
			if en := jsUnquote(lit); dict[en] == "" {
				missing[filepath.ToSlash(p)] = append(missing[filepath.ToSlash(p)], en)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for f, list := range missing {
		t.Errorf("%s: %d text(s) with no Catalan entry, e.g. %q", f, len(list), list[0])
		for _, s := range list {
			t.Logf("  %s: %q", f, s)
		}
	}
}
