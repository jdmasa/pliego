package pha

// Test helpers shared by the public tests and the real-book tests (kept out of the repo).

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
)

func compareJSON(path string, got, want any, diffs *[]string) {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			*diffs = append(*diffs, fmt.Sprintf("%s: got %T, want object", path, got))
			return
		}
		keys := map[string]bool{}
		for k := range w {
			keys[k] = true
		}
		for k := range g {
			keys[k] = true
		}
		ks := make([]string, 0, len(keys))
		for k := range keys {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		for _, k := range ks {
			if path == "" && k == "file" {
				continue
			}
			gv, gok := g[k]
			wv, wok := w[k]
			switch {
			case !gok:
				*diffs = append(*diffs, fmt.Sprintf("%s.%s: missing (want %s)", path, k, short80(wv)))
			case !wok:
				*diffs = append(*diffs, fmt.Sprintf("%s.%s: extra (got %s)", path, k, short80(gv)))
			default:
				compareJSON(path+"."+k, gv, wv, diffs)
			}
		}
	case []any:
		g, ok := got.([]any)
		if !ok {
			*diffs = append(*diffs, fmt.Sprintf("%s: got %s, want array", path, short80(got)))
			return
		}
		if len(g) != len(w) {
			*diffs = append(*diffs, fmt.Sprintf("%s: got %d items, want %d", path, len(g), len(w)))
		}
		for i := 0; i < len(g) && i < len(w); i++ {
			compareJSON(fmt.Sprintf("%s[%d]", path, i), g[i], w[i], diffs)
		}
	case float64:
		g, ok := got.(float64)
		if !ok || math.Abs(g-w) > numTol(path) {
			*diffs = append(*diffs, fmt.Sprintf("%s: got %s, want %v", path, short80(got), w))
		}
	default:
		if fmt.Sprint(got) != fmt.Sprint(want) {
			*diffs = append(*diffs, fmt.Sprintf("%s: got %s, want %s", path, short80(got), short80(want)))
		}
	}
}

func short80(v any) string {
	b, _ := json.Marshal(v)
	s := string(b)
	if len(s) > 80 {
		s = s[:80] + "..."
	}
	return s
}

func numTol(path string) float64 {
	switch {
	case strings.Contains(path, "visible_src_window"):
		return 0.1001 // round(x, 1): half-even vs half-away
	case strings.Contains(path, "_mm"):
		return 0.0101
	case strings.Contains(path, "px_per_mm"):
		return 0.00011
	}
	return 1e-9
}
