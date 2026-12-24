package yamlio

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

const sample = "../../testdata/projects/sample-20x15"

func sampleFiles(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(sample, "spreads", "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no sample spreads: %v", err)
	}
	return append([]string{filepath.Join(sample, "book.yaml")}, files...)
}

func encode(t *testing.T, data []byte) []byte {
	t.Helper()
	n, err := Parse(data)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	out, err := Encode(n)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	return out
}

// The writer's output is a fixed point: writing it again changes nothing,
// and the data it carries is unchanged.
func TestEncodeRoundTripIsStable(t *testing.T) {
	for _, f := range sampleFiles(t) {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		once := encode(t, data)
		twice := encode(t, once)
		if !bytes.Equal(once, twice) {
			t.Errorf("%s: second write differs from the first:\n%s\n---\n%s", f, once, twice)
		}
		a, _ := Parse(data)
		b, _ := Parse(once)
		ja, _ := json.Marshal(ToAny(a))
		jb, _ := json.Marshal(ToAny(b))
		if !bytes.Equal(ja, jb) {
			t.Errorf("%s: data changed by the writer:\n%s\n%s", f, ja, jb)
		}
	}
}

func TestEncodeFormatting(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(sample, "book.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	out := encode(t, bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n")))
	s := string(out)
	if strings.Contains(s, "\r") {
		t.Error("output must use LF line ends")
	}
	if !strings.HasSuffix(s, "\n") || strings.HasSuffix(s, "\n\n") {
		t.Error("output must end with exactly one newline")
	}
	if !strings.HasPrefix(s, "# Pliego sample project.") {
		t.Errorf("the top-of-file comment must be kept:\n%s", s)
	}
	if !strings.Contains(s, "\n  width: 201\n") {
		t.Errorf("block maps must use a 2-space indent:\n%s", s)
	}
	if !strings.Contains(s, "spine: {base: 7, per_page: 0.2}") || !strings.Contains(s, "page_count: {min: 4, max: 60, step: 2}") {
		t.Errorf("flow-style maps must stay flow style:\n%s", s)
	}
	if !strings.Contains(s, `pliego: "1.0"`) || !strings.Contains(s, `color: "#555555"`) {
		t.Errorf("quoted scalars must stay quoted:\n%s", s)
	}
	if !strings.Contains(s, "- s01 # pages 1-2") {
		t.Errorf("line comments must be kept:\n%s", s)
	}
	// Key order is kept, unknown/x- keys included.
	order := []string{"pliego:", "title:", "language:", "product:", "page:", "cover:", "endpapers:", "spreads:",
		"page_numbers:", "defaults:", "export:", "x-sample:"}
	last := -1
	for _, k := range order {
		i := strings.Index(s, "\n"+k)
		if i < 0 && strings.HasPrefix(s, k) {
			i = 0
		}
		if i <= last {
			t.Errorf("key %s out of order or missing", k)
		}
		last = i
	}
}

// Changing one value of a written file changes exactly one line.
func TestEncodeOneEditOneLine(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(sample, "spreads", "s01.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	before := encode(t, data)
	root, _ := Parse(before)
	// elements[1].rotation: -4 → 7.5
	var elements *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "elements" {
			elements = root.Content[i+1]
		}
	}
	if elements == nil || len(elements.Content) < 2 {
		t.Fatal("no elements")
	}
	el := elements.Content[1]
	found := false
	for i := 0; i+1 < len(el.Content); i += 2 {
		if el.Content[i].Value == "rotation" {
			el.Content[i+1].Value, el.Content[i+1].Tag = "7.5", "!!float"
			found = true
		}
	}
	if !found {
		t.Fatal("no rotation key")
	}
	after, err := Encode(root)
	if err != nil {
		t.Fatal(err)
	}
	a, b := strings.Split(string(before), "\n"), strings.Split(string(after), "\n")
	if len(a) != len(b) {
		t.Fatalf("line count changed: %d → %d", len(a), len(b))
	}
	var diff []string
	for i := range a {
		if a[i] != b[i] {
			diff = append(diff, a[i]+" → "+b[i])
		}
	}
	if len(diff) != 1 || !strings.Contains(diff[0], "rotation: 7.5") {
		t.Errorf("expected one changed line, got %q", diff)
	}
}

func TestParseErrors(t *testing.T) {
	cases := []struct {
		src, want string
		line      int
	}{
		{"a: 1\nb: {c: 1\n", "did not find expected ',' or '}'", 2},
		{"# c\n\nx:\n  y: [1, 2\nz: 3\n", "did not find expected ',' or ']'", 4},
		{"a:\n  b: 1\n c: 2\n", "did not find expected key", 3},
		{"a: {b: 1\n", "did not find expected", 2}, // mark at end of input
		{"- 1\n- 2\n", "must contain a mapping", 1},
		{"a: &x 1\nb: *x\n", "anchors", 1},
		{"a: 1\nb: !custom 2\n", "custom tag", 2},
		{"a: 1\n\tb: 2\n", "", 2},
		{"a: 1\n---\nb: 2\n", "second YAML document", 2},
		{"---\na: 1\n---\n- x\n", "second YAML document", 3},
	}
	for _, c := range cases {
		_, err := Parse([]byte(c.src))
		var ye *Error
		if !errors.As(err, &ye) {
			t.Errorf("%q: err = %v, want *Error", c.src, err)
			continue
		}
		if !strings.Contains(ye.Message, c.want) || ye.Line != c.line {
			t.Errorf("%q: got line %d %q, want line %d containing %q", c.src, ye.Line, ye.Message, c.line, c.want)
		}
		if !strings.Contains(ye.Error(), "line ") {
			t.Errorf("Error() should mention the line: %q", ye.Error())
		}
	}
}

func TestParseEmptyAndBOM(t *testing.T) {
	for _, src := range []string{"", "# only a comment\n", "~\n", "null\n", "---\n", "---\n---\n"} {
		n, err := Parse([]byte(src))
		if err != nil || n.Kind != yaml.MappingNode || len(n.Content) != 0 {
			t.Errorf("%q: got %v, %v; want an empty mapping", src, n, err)
		}
	}
	n, err := Parse([]byte("\xef\xbb\xbfa: 1\n"))
	if err != nil || len(n.Content) != 2 || n.Content[0].Value != "a" {
		t.Errorf("BOM: %v %v", n, err)
	}
}

func TestToAnyTypesAndOrder(t *testing.T) {
	n, err := Parse([]byte("z: 1\na: 2.5\nm: {y: true, b: null}\nl: [x, \"1\", 0x10]\ns: \"yes\"\nbig: 1e400\n"))
	if err != nil {
		t.Fatal(err)
	}
	v := ToAny(n).(*OMap)
	if got := strings.Join(v.Keys(), ","); got != "z,a,m,l,s,big" {
		t.Errorf("key order = %s", got)
	}
	if x, _ := v.Get("z"); x != int64(1) {
		t.Errorf("z = %#v", x)
	}
	if x, _ := v.Get("a"); x != 2.5 {
		t.Errorf("a = %#v", x)
	}
	if x, _ := v.Get("s"); x != "yes" {
		t.Errorf(`quoted "yes" must stay a string: %#v`, x)
	}
	if x, _ := v.Get("big"); x != "1e400" {
		t.Errorf("an infinite float stays text: %#v", x)
	}
	l, _ := v.Get("l")
	if ll := l.([]any); ll[0] != "x" || ll[1] != "1" || ll[2] != int64(16) {
		t.Errorf("l = %#v", ll)
	}
	b, _ := json.Marshal(v)
	if string(b) != `{"z":1,"a":2.5,"m":{"y":true,"b":null},"l":["x","1",16],"s":"yes","big":"1e400"}` {
		t.Errorf("JSON = %s", b)
	}
}

func TestOMap(t *testing.T) {
	var nilMap *OMap
	if nilMap.Len() != 0 || nilMap.Keys() != nil {
		t.Error("nil OMap must be empty")
	}
	if _, ok := nilMap.Get("a"); ok {
		t.Error("nil OMap Get")
	}
	m := NewOMap()
	m.Set("b", 1)
	m.Set("a", 2)
	m.Set("b", 3) // replacing keeps the position
	if strings.Join(m.Keys(), ",") != "b,a" {
		t.Errorf("keys = %v", m.Keys())
	}
	out, err := m.AppendTo([]byte(`{"x":0}`))
	if err != nil || string(out) != `{"x":0,"b":3,"a":2}` {
		t.Errorf("AppendTo = %s, %v", out, err)
	}
	out, _ = m.AppendTo([]byte(`{}`))
	if string(out) != `{"b":3,"a":2}` {
		t.Errorf("AppendTo empty object = %s", out)
	}
	out, _ = NewOMap().AppendTo([]byte(`{"x":0}`))
	if string(out) != `{"x":0}` {
		t.Errorf("AppendTo with nothing to add = %s", out)
	}
}

func TestRev(t *testing.T) {
	if r := Rev([]byte("abc")); len(r) != 16 || r != "ba7816bf8f01cfea" {
		t.Errorf("Rev = %q", r)
	}
}

func TestWriteAtomic(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "f.yaml")
	wrote, err := WriteAtomic(p, []byte("a: 1\n"))
	if err != nil || !wrote {
		t.Fatalf("first write: %v %v", wrote, err)
	}
	st1, _ := os.Stat(p)
	time.Sleep(20 * time.Millisecond)
	wrote, err = WriteAtomic(p, []byte("a: 1\n"))
	if err != nil || wrote {
		t.Errorf("same content must not be rewritten: %v %v", wrote, err)
	}
	st2, _ := os.Stat(p)
	if !st1.ModTime().Equal(st2.ModTime()) {
		t.Error("mtime changed although the content did not")
	}
	wrote, err = WriteAtomic(p, []byte("a: 2\n"))
	if err != nil || !wrote {
		t.Errorf("changed content: %v %v", wrote, err)
	}
	if b, _ := os.ReadFile(p); string(b) != "a: 2\n" {
		t.Errorf("content = %q", b)
	}
	ents, _ := os.ReadDir(filepath.Dir(p))
	if len(ents) != 1 {
		t.Errorf("temporary files left behind: %v", ents)
	}
}
