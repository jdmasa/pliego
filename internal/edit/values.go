package edit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"pliego/internal/yamlio"
)

// The save pipeline works on generic JSON values: *OMap (objects, key order
// kept so unknown keys stay in order), []any, string, float64/json.Number,
// bool and nil. Both sides of a comparison (the file normalized by the model
// and the client's input) are brought to this form.

// OMap is the ordered map of yamlio.
type OMap = yamlio.OMap

// decodeOrdered parses JSON keeping object key order. Numbers stay
// json.Number until canonicalised.
func decodeOrdered(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after the JSON value")
	}
	return v, nil
}

// MaxJSONDepth is the deepest nesting of objects and arrays the editor
// accepts. Real spreads nest fewer than 10 levels; the limit keeps a hostile
// body from overflowing the stack, a fatal error recover() cannot catch.
const MaxJSONDepth = 64

func decodeValue(dec *json.Decoder, depth int) (any, error) {
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch x := t.(type) {
	case json.Delim:
		if depth >= MaxJSONDepth {
			return nil, fmt.Errorf("the JSON nests deeper than %d levels", MaxJSONDepth)
		}
		switch x {
		case '{':
			m := yamlio.NewOMap()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, ok := kt.(string)
				if !ok {
					return nil, errors.New("object key is not a string")
				}
				v, err := decodeValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				m.Set(k, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return m, nil
		case '[':
			out := []any{}
			for dec.More() {
				v, err := decodeValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				out = append(out, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return out, nil
		}
		return nil, fmt.Errorf("unexpected %v", x)
	default:
		return t, nil
	}
}

// toGeneric marshals v (a model value) and decodes it in order.
func toGeneric(v any) (any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return decodeOrdered(data)
}

// stripDerived removes every key starting with "_" at any depth (editor.md
// §4.2), in place, and returns v.
func stripDerived(v any) any {
	switch x := v.(type) {
	case *OMap:
		out := yamlio.NewOMap()
		for _, k := range x.Keys() {
			if strings.HasPrefix(k, "_") {
				continue
			}
			c, _ := x.Get(k)
			out.Set(k, stripDerived(c))
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, c := range x {
			out[i] = stripDerived(c)
		}
		return out
	}
	return v
}

// num converts a JSON or YAML number to float64.
func num(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil && !math.IsInf(f, 0) && !math.IsNaN(f)
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	}
	return 0, false
}

func get(m *OMap, k string) any { v, _ := m.Get(k); return v }

func has(m *OMap, k string) bool { _, ok := m.Get(k); return ok }

func getS(m *OMap, k string) (string, bool) { s, ok := get(m, k).(string); return s, ok }

func getF(m *OMap, k string) float64 { f, _ := num(get(m, k)); return f }

func getB(m *OMap, k string) bool { b, _ := get(m, k).(bool); return b }

func getM(m *OMap, k string) *OMap { o, _ := get(m, k).(*OMap); return o }

func getA(m *OMap, k string) []any { a, _ := get(m, k).([]any); return a }

// strPtr returns the string value of a key, or nil for null/missing.
func strPtr(m *OMap, k string) *string {
	if s, ok := getS(m, k); ok {
		return &s
	}
	return nil
}

// equal is deep equality of canonical generic values; object key order is
// ignored, array order matters.
func equal(a, b any) bool {
	switch x := a.(type) {
	case *OMap:
		y, ok := b.(*OMap)
		if !ok || x.Len() != y.Len() {
			return false
		}
		for _, k := range x.Keys() {
			yv, ok := y.Get(k)
			if !ok {
				return false
			}
			xv, _ := x.Get(k)
			if !equal(xv, yv) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !equal(x[i], y[i]) {
				return false
			}
		}
		return true
	case nil:
		return b == nil
	}
	if fa, ok := num(a); ok {
		fb, ok := num(b)
		return ok && fa == fb
	}
	return a == b
}

// clone copies a generic value deeply.
func clone(v any) any {
	switch x := v.(type) {
	case *OMap:
		out := yamlio.NewOMap()
		for _, k := range x.Keys() {
			c, _ := x.Get(k)
			out.Set(k, clone(c))
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, c := range x {
			out[i] = clone(c)
		}
		return out
	}
	return v
}

// keyString is a stable text form of a canonical value (multiset keys).
func keyString(v any) string {
	data, _ := json.Marshal(sortedCopy(v))
	return string(data)
}

func sortedCopy(v any) any {
	switch x := v.(type) {
	case *OMap:
		m := map[string]any{}
		for _, k := range x.Keys() {
			c, _ := x.Get(k)
			m[k] = sortedCopy(c)
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, c := range x {
			out[i] = sortedCopy(c)
		}
		return out
	}
	if f, ok := num(v); ok {
		return f
	}
	return v
}

// plainNumber turns a json.Number into int64 when it is integral, else
// float64 (used for values written as they are: unknown and x- keys).
func plainNumber(n json.Number) any {
	if i, err := strconv.ParseInt(string(n), 10, 64); err == nil {
		return i
	}
	f, _ := n.Float64()
	return f
}
