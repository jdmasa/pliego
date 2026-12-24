package edit

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"pliego/internal/model"
	"pliego/internal/project"
	"pliego/internal/yamlio"
)

// copyTree copies a folder. yamlOnly copies only book.yaml and spreads/*.yaml
// (real books: their photos are never copied).
func copyTree(t *testing.T, src, dst string, yamlOnly bool) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, de fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		rs := filepath.ToSlash(rel)
		if de.IsDir() {
			if rs == ".cache" || rs == "exports" || (yamlOnly && rs != "." && rs != "spreads") {
				return fs.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if yamlOnly && rs != "book.yaml" && !(strings.HasPrefix(rs, "spreads/") && strings.HasSuffix(rs, ".yaml")) {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func newTestManager(t *testing.T, root string) *Manager {
	t.Helper()
	ws, err := project.NewWorkspace(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(ws, log.New(io.Discard, "", 0))
	m.Heartbeat = 50 * time.Millisecond
	m.StaleAfter = 300 * time.Millisecond
	m.Grace = 200 * time.Millisecond
	m.TakeoverWait = 300 * time.Millisecond
	m.PollEvery = 20 * time.Millisecond
	m.MediaEvery = 40 * time.Millisecond
	t.Cleanup(m.Close)
	return m
}

const testClient = "0123456789abcdef0123456789abcdef"

func acquire(t *testing.T, m *Manager, pid string) string {
	t.Helper()
	res, err := m.Acquire(pid, testClient, "Test", false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Mode != "edit" || res.Session == nil {
		t.Fatalf("acquire %s: %+v", pid, res)
	}
	return *res.Session
}

// getSpread returns the rev and the JSON of the GET spread "spread" member.
func getSpread(t *testing.T, m *Manager, pid, sid string) (string, map[string]any) {
	t.Helper()
	doc, err := m.spreadDoc(pid, sid)
	if err != nil || doc == nil {
		t.Fatalf("spreadDoc %s/%s: %v", pid, sid, err)
	}
	data, err := json.Marshal(doc["spread"])
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return doc["rev"].(string), v
}

func body(member string, v any) []byte {
	data, err := json.Marshal(map[string]any{member: v})
	if err != nil {
		panic(err)
	}
	return data
}

func readFile(t *testing.T, p string) []byte {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// elementByID finds an element of a decoded spread.
func elementByID(t *testing.T, s map[string]any, id string) map[string]any {
	t.Helper()
	for _, x := range s["elements"].([]any) {
		e := x.(map[string]any)
		if e["id"] == id {
			return e
		}
	}
	t.Fatalf("no element %s", id)
	return nil
}

// lineDiff returns the removed and added lines between two texts (a simple
// multiset diff, enough to check minimal edits).
func lineDiff(a, b []byte) (removed, added []string) {
	count := map[string]int{}
	for _, l := range strings.Split(string(a), "\n") {
		count[l]++
	}
	for _, l := range strings.Split(string(b), "\n") {
		if count[l] > 0 {
			count[l]--
			continue
		}
		added = append(added, l)
	}
	count2 := map[string]int{}
	for _, l := range strings.Split(string(b), "\n") {
		count2[l]++
	}
	for _, l := range strings.Split(string(a), "\n") {
		if count2[l] > 0 {
			count2[l]--
			continue
		}
		removed = append(removed, l)
	}
	return
}

// textGolden checks every text element of a book folder (read-only).
func textGolden(t *testing.T, dir string) int {
	t.Helper()
	p, err := model.Load(dir)
	if err != nil || p.Book == nil {
		t.Fatalf("load %s: %v", dir, err)
	}
	c := newCompactor(p.Book)
	n := 0
	for _, e := range p.Spreads {
		if e.Spread == nil || e.Doc == nil || e.Doc.Root == nil {
			continue
		}
		seq := yamlio.Get(e.Doc.Root, "elements")
		if seq == nil {
			continue
		}
		var items []*yaml.Node
		for _, it := range seq.Content {
			if it.Kind == yaml.MappingNode {
				items = append(items, it)
			}
		}
		g, err := canonicalOf(e.Spread)
		if err != nil {
			t.Fatal(err)
		}
		for i, x := range getA(g, "elements") {
			el := x.(*OMap)
			if typ, _ := getS(el, "type"); typ != "text" || i >= len(items) {
				continue
			}
			want := yamlio.Map()
			inGroup := map[string]bool{}
			for _, k := range textGroupKeys {
				inGroup[k] = true
			}
			node := items[i]
			for j := 0; j+1 < len(node.Content); j += 2 {
				if inGroup[node.Content[j].Value] {
					want.Content = append(want.Content, node.Content[j], node.Content[j+1])
				}
			}
			got := yamlio.Map()
			for _, pr := range c.textPairs(getA(el, "text")) {
				yamlio.Set(got, pr.key, pr.val)
			}
			wb, _ := yamlio.Encode(want)
			gb, _ := yamlio.Encode(got)
			if string(wb) != string(gb) {
				id, _ := getS(el, "id")
				t.Errorf("%s %s %s:\nfile:\n%s\ncompacted:\n%s", filepath.Base(dir), e.ID, id, wb, gb)
			}
			n++
		}
	}
	return n
}

func spreadIDs(t *testing.T, dir string) []string {
	t.Helper()
	p, err := model.Load(dir)
	if err != nil || p.Book == nil {
		t.Fatalf("load %s: %v", dir, err)
	}
	var out []string
	for _, e := range p.Spreads {
		if e.Doc != nil && e.Doc.Err == nil {
			out = append(out, e.ID)
		}
	}
	return out
}
