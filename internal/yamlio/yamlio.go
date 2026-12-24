// Package yamlio parses and writes Pliego YAML files.
//
// Files are kept as yaml.Node trees so that line numbers, comments and
// unknown keys survive (project-format.md §7.1, §10).
package yamlio

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Error is a YAML syntax or structure error with a 1-based position.
type Error struct {
	Message string
	Line    int
	Column  int
}

func (e *Error) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("line %d: %s", e.Line, e.Message)
	}
	return e.Message
}

var lineRe = regexp.MustCompile(`^yaml: line (\d+): (.*)$`)

// Rev returns the revision of a file: the first 16 hex digits of sha256(bytes).
func Rev(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:16]
}

// Parse parses one YAML document and returns its root mapping node.
// An empty document yields an empty mapping. The root must be a mapping.
// Anchors, aliases and custom tags are rejected (format §2).
func Parse(data []byte) (*yaml.Node, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, convertErr(err)
	}
	if err := singleDocument(data); err != nil {
		return nil, err
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Line: 1, Column: 1}, nil
	}
	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Line: 1, Column: 1}, nil
	}
	if root.Kind != yaml.MappingNode {
		return nil, &Error{Message: "the file must contain a mapping (key: value pairs)", Line: root.Line, Column: root.Column}
	}
	if err := checkSubset(root); err != nil {
		return nil, err
	}
	// Keep the head comment of the document on the root so a writer can restore it.
	if doc.HeadComment != "" && root.HeadComment == "" {
		root.HeadComment = doc.HeadComment
	}
	return root, nil
}

// singleDocument refuses a file holding more than one YAML document (a
// second "---" block, format §2). Pliego reads only the first, so a writer
// would silently drop the rest.
func singleDocument(data []byte) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var first yaml.Node
	if err := dec.Decode(&first); err != nil {
		return nil // empty file, or an error Unmarshal reported already
	}
	for {
		var next yaml.Node
		err := dec.Decode(&next)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return convertErr(err)
		}
		if len(next.Content) == 0 {
			continue
		}
		if c := next.Content[0]; c.Kind == yaml.ScalarNode && c.Tag == "!!null" && c.Value == "" {
			continue // a bare trailing "---"
		}
		line := next.Line
		if line <= 1 {
			line = next.Content[0].Line
		}
		return &Error{Message: "the file holds a second YAML document (after a line \"---\"); a Pliego file holds only one. Join the two parts or delete the second one",
			Line: line, Column: 1}
	}
}

func convertErr(err error) error {
	msg := err.Error()
	var te *yaml.TypeError
	if errors.As(err, &te) && len(te.Errors) > 0 {
		msg = te.Errors[0]
	}
	if m := lineRe.FindStringSubmatch(msg); m != nil {
		line, _ := strconv.Atoi(m[1])
		if parserProblems[m[2]] {
			line++
		}
		return &Error{Message: m[2], Line: line, Column: 1}
	}
	msg = strings.TrimPrefix(msg, "yaml: ")
	return &Error{Message: msg, Line: 1, Column: 1}
}

// parserProblems are the messages of yaml.v3 *parser* errors. For these,
// yaml.v3 reports the 0-based line of the mark (it adds 1 only for scanner
// errors), so "line 3" means the 4th line; when that 0-based line is 0 it
// prints no line at all, which convertErr maps to line 1 already. For an
// unclosed flow mapping the mark is the line where the mapping opens.
var parserProblems = map[string]bool{
	"did not find expected ',' or ']'":       true,
	"did not find expected ',' or '}'":       true,
	"did not find expected '-' indicator":    true,
	"did not find expected <document start>": true,
	"did not find expected <stream-start>":   true,
	"did not find expected key":              true,
	"did not find expected node content":     true,
	"found duplicate %TAG directive":         true,
	"found duplicate %YAML directive":        true,
	"found incompatible YAML document":       true,
	"found undefined tag handle":             true,
}

func checkSubset(n *yaml.Node) error {
	if n.Kind == yaml.AliasNode {
		return &Error{Message: "aliases (*name) are not allowed in Pliego files", Line: n.Line, Column: n.Column}
	}
	if n.Anchor != "" {
		return &Error{Message: "anchors (&name) are not allowed in Pliego files", Line: n.Line, Column: n.Column}
	}
	if n.Style&yaml.TaggedStyle != 0 && !strings.HasPrefix(n.Tag, "!!") {
		return &Error{Message: fmt.Sprintf("custom tag %q is not allowed in Pliego files", n.Tag), Line: n.Line, Column: n.Column}
	}
	for _, c := range n.Content {
		if err := checkSubset(c); err != nil {
			return err
		}
	}
	return nil
}

// ToAny converts a node to a JSON-ready value. Mappings become *OMap so key
// order is preserved, sequences []any, scalars string/int64/float64/bool/nil.
func ToAny(n *yaml.Node) any {
	if n == nil {
		return nil
	}
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil
		}
		return ToAny(n.Content[0])
	case yaml.MappingNode:
		m := NewOMap()
		for i := 0; i+1 < len(n.Content); i += 2 {
			m.Set(n.Content[i].Value, ToAny(n.Content[i+1]))
		}
		return m
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			out = append(out, ToAny(c))
		}
		return out
	case yaml.AliasNode:
		return ToAny(n.Alias)
	case yaml.ScalarNode:
		return ScalarValue(n)
	}
	return nil
}

// ScalarValue returns the typed value of a scalar node.
func ScalarValue(n *yaml.Node) any {
	switch n.ShortTag() {
	case "!!null":
		return nil
	case "!!bool":
		var b bool
		if n.Decode(&b) == nil {
			return b
		}
	case "!!int":
		var i int64
		if n.Decode(&i) == nil {
			return i
		}
		var f float64
		if n.Decode(&f) == nil {
			return f
		}
	case "!!float":
		var f float64
		if n.Decode(&f) == nil && !math.IsInf(f, 0) && !math.IsNaN(f) {
			return f
		}
		return n.Value
	}
	return n.Value
}

// Encode writes a root node back to YAML text: 2-space indent, LF, final newline.
func Encode(root *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	doc := &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{root}}
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	out := buf.Bytes()
	if !bytes.HasSuffix(out, []byte("\n")) {
		out = append(out, '\n')
	}
	return out, nil
}

// WriteAtomic writes data to path only if the content differs: temp file,
// fsync, rename. It reports whether the file was written.
func WriteAtomic(path string, data []byte) (bool, error) {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return false, nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	f, err := os.CreateTemp(dir, ".pliego-*.tmp")
	if err != nil {
		return false, err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		return false, err
	}
	if err := f.Sync(); err != nil {
		return false, err
	}
	if err := f.Close(); err != nil {
		return false, err
	}
	if err := Rename(tmp, path); err != nil {
		return false, err
	}
	ok = true
	return true, nil
}
