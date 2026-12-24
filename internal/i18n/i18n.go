// Package i18n translates the server messages that reach the screen
// (docs/i18n.md). The code keeps English format strings; the Catalan texts
// are in the embedded ca*.json catalogs, keyed by the exact English format.
//
// The browser sends X-Pliego-Lang: ca|en (EventSource and uploads send
// ?lang=). Without it the language is English, so the Go tests and the CLI
// stay in English.
package i18n

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Languages.
const (
	EN = "en"
	CA = "ca"
)

// Header is the request header that carries the interface language.
const Header = "X-Pliego-Lang"

// Normalize returns "ca" or "en" for an accepted value, else "".
func Normalize(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case CA:
		return CA
	case EN:
		return EN
	}
	return ""
}

// FromRequest is the language of a request: the X-Pliego-Lang header, else
// the lang query parameter, else English.
func FromRequest(r *http.Request) string {
	if r == nil {
		return EN
	}
	if l := Normalize(r.Header.Get(Header)); l != "" {
		return l
	}
	if l := Normalize(r.URL.Query().Get("lang")); l != "" {
		return l
	}
	return EN
}

type ctxKey struct{}

// WithLang returns a context that carries a language.
func WithLang(ctx context.Context, lang string) context.Context {
	return context.WithValue(ctx, ctxKey{}, lang)
}

// FromContext is the language WithLang stored (English if none).
func FromContext(ctx context.Context) string {
	if ctx != nil {
		if l, ok := ctx.Value(ctxKey{}).(string); ok && Normalize(l) != "" {
			return Normalize(l)
		}
	}
	return EN
}

//go:embed ca*.json
var catalogFiles embed.FS

var (
	loadOnce sync.Once
	catalog  map[string]string
	loadErr  error
)

// loadCatalog reads and merges every embedded ca*.json file.
func loadCatalog() (map[string]string, error) {
	out := map[string]string{}
	names, err := fs.Glob(catalogFiles, "ca*.json")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	for _, name := range names {
		data, err := catalogFiles.ReadFile(name)
		if err != nil {
			return nil, err
		}
		var m map[string]string
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		for k, v := range m {
			if old, ok := out[k]; ok && old != v {
				return nil, fmt.Errorf("%s: %q has two different translations", name, k)
			}
			out[k] = v
		}
	}
	return out, nil
}

func cat() map[string]string {
	loadOnce.Do(func() { catalog, loadErr = loadCatalog() })
	return catalog
}

// Catalog returns the merged Catalan catalog (for tests).
func Catalog() (map[string]string, error) {
	c := cat()
	return c, loadErr
}

// Has reports whether an English format has a Catalan entry.
func Has(en string) bool { _, ok := cat()[en]; return ok }

// T translates the English format en to lang and formats it with args (when
// given). A text with no Catalan entry stays English. Arguments that are
// Localizable (Msg, *Error, …) are translated too; in Catalan, float
// arguments are written with a decimal comma.
func T(lang, en string, args ...any) string {
	format := en
	ca := lang == CA
	if ca {
		if s, ok := cat()[en]; ok && s != "" {
			format = s
		}
	}
	if len(args) == 0 {
		return format
	}
	if strings.Contains(format, "%w") {
		format = strings.ReplaceAll(format, "%w", "%v")
	}
	return fmt.Sprintf(format, localArgs(lang, args)...)
}

func localArgs(lang string, args []any) []any {
	out := make([]any, len(args))
	for i, a := range args {
		switch v := a.(type) {
		case Localizable:
			out[i] = v.In(lang)
		case float64:
			if lang == CA {
				out[i] = commaFloat(v)
			} else {
				out[i] = v
			}
		case float32:
			if lang == CA {
				out[i] = commaFloat(v)
			} else {
				out[i] = v
			}
		default:
			out[i] = a
		}
	}
	return out
}

// commaFloat formats like a float64 but with a decimal comma.
type commaFloat float64

func (c commaFloat) Format(f fmt.State, verb rune) {
	s := fmt.Sprintf(fmt.FormatString(f, verb), float64(c))
	fmt.Fprint(f, strings.Replace(s, ".", ",", 1))
}

// Num writes x with digits decimals (−1: as few as needed), with a decimal
// comma in Catalan.
func Num(lang string, x float64, digits int) string {
	s := strconv.FormatFloat(x, 'f', digits, 64)
	if lang == CA {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s
}

// Localizable is a value that can be written in a language.
type Localizable interface {
	In(lang string) string
}

// Msg is a message kept as an English format and its arguments, to be
// written in the reader's language later (jobs, cached analyses, errors made
// deep in the code).
type Msg struct {
	Fmt  string
	Args []any
}

// M returns a message. Its format must have a catalog entry.
func M(en string, args ...any) Msg { return Msg{Fmt: en, Args: args} }

// Raw is a message that is never translated (a text from elsewhere).
func Raw(s string) Msg { return Msg{Fmt: "%s", Args: []any{s}} }

// IsZero reports an empty message.
func (m Msg) IsZero() bool { return m.Fmt == "" }

// In writes the message in lang.
func (m Msg) In(lang string) string {
	if m.Fmt == "" {
		return ""
	}
	return T(lang, m.Fmt, m.Args...)
}

// String writes the message in English.
func (m Msg) String() string { return m.In(EN) }

// Error is an error whose message can be translated. Error() is English.
type Error struct {
	Msg  Msg
	Wrap error // optional cause, for errors.Is/As
}

// Errorf returns an *Error. A %w verb is accepted (written like %v) and
// sets the wrapped cause.
func Errorf(en string, args ...any) error {
	e := &Error{Msg: Msg{Fmt: en, Args: args}} // Fmt keeps %w: it is the catalog key
	if strings.Contains(en, "%w") {
		for _, a := range args {
			if err, ok := a.(error); ok {
				e.Wrap = err
				break
			}
		}
	}
	return e
}

func (e *Error) Error() string         { return e.In(EN) }
func (e *Error) Unwrap() error         { return e.Wrap }
func (e *Error) In(lang string) string { return e.Msg.In(lang) }

// Localize writes an error in lang: the first Localizable error in its chain
// is translated; any other error keeps its (English) text.
func Localize(lang string, err error) string {
	if err == nil {
		return ""
	}
	if l, ok := err.(Localizable); ok {
		return l.In(lang)
	}
	var l Localizable
	if errors.As(err, &l) {
		if e, ok := l.(error); ok && e.Error() == err.Error() {
			return l.In(lang)
		}
	}
	return err.Error()
}

// LocalError wraps an error so that, as a format argument, it is written in
// the reader's language when it can be.
func LocalError(err error) Localizable { return errArg{err} }

type errArg struct{ err error }

func (a errArg) In(lang string) string { return Localize(lang, a.err) }
func (a errArg) Error() string         { return a.err.Error() }

// Reverse translates a text that was formatted in English from a catalog
// format (texts stored in English, such as import/report.yaml): an exact
// catalog key, or the longest format whose pattern matches the whole text.
// The pieces that filled the verbs are translated the same way (they may be
// catalog texts too) and put into the Catalan format. Anything else stays as
// it is.
func Reverse(lang, s string) string {
	if lang != CA || s == "" {
		return s
	}
	return reverse(s, 0)
}

func reverse(s string, depth int) string {
	c := cat()
	if t, ok := c[s]; ok {
		return t
	}
	if depth > 3 {
		return s
	}
	for _, p := range patterns() {
		m := p.re.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		args := m[1:]
		for i, a := range args {
			if p.verbs[i] == 's' || p.verbs[i] == 'v' {
				args[i] = reverse(a, depth+1)
			}
		}
		if out, ok := fill(p.ca, args); ok {
			return out
		}
	}
	return s
}

type pattern struct {
	re      *regexp.Regexp
	verbs   []rune
	ca      string
	literal int
}

var (
	patOnce sync.Once
	pats    []pattern
)

var fmtVerb = regexp.MustCompile(`%(\[\d+\])?[-+# 0]*(\d+)?(\.\d+)?([a-zA-Z%])`)

// patterns are the catalog formats with verbs, most specific first.
func patterns() []pattern {
	patOnce.Do(func() {
		for en, ca := range cat() {
			locs := fmtVerb.FindAllStringSubmatchIndex(en, -1)
			if len(locs) == 0 {
				continue
			}
			var b strings.Builder
			var verbs []rune
			b.WriteString("^")
			last, lit, ok := 0, 0, true
			for _, l := range locs {
				b.WriteString(regexp.QuoteMeta(en[last:l[0]]))
				lit += l[0] - last
				v := rune(en[l[8]])
				switch v {
				case '%':
					b.WriteString("%")
				case 'd':
					b.WriteString(`(-?\d+)`)
					verbs = append(verbs, v)
				case 's', 'v', 'q', 'f', 'g':
					b.WriteString(`(.+?)`)
					verbs = append(verbs, v)
				default:
					ok = false
				}
				if l[2] >= 0 { // explicit index in the English format: skip
					ok = false
				}
				last = l[1]
			}
			b.WriteString(regexp.QuoteMeta(en[last:]))
			lit += len(en) - last
			b.WriteString("$")
			if !ok || lit < 2 {
				continue
			}
			re, err := regexp.Compile(b.String())
			if err != nil {
				continue
			}
			pats = append(pats, pattern{re: re, verbs: verbs, ca: ca, literal: lit})
		}
		sort.Slice(pats, func(i, j int) bool {
			if pats[i].literal != pats[j].literal {
				return pats[i].literal > pats[j].literal
			}
			return pats[i].ca < pats[j].ca
		})
	})
	return pats
}

// fill puts already formatted pieces into the verbs of a format.
func fill(format string, args []string) (string, bool) {
	var b strings.Builder
	next := 0
	last := 0
	for _, l := range fmtVerb.FindAllStringSubmatchIndex(format, -1) {
		b.WriteString(format[last:l[0]])
		last = l[1]
		if format[l[8]] == '%' {
			b.WriteString("%")
			continue
		}
		i := next
		if l[2] >= 0 {
			n, err := strconv.Atoi(format[l[2]+1 : l[3]-1])
			if err != nil {
				return "", false
			}
			i = n - 1
		}
		if i < 0 || i >= len(args) {
			return "", false
		}
		a := args[i]
		if format[l[8]] == 'f' || format[l[8]] == 'g' {
			a = strings.Replace(a, ".", ",", 1)
		}
		b.WriteString(a)
		next = i + 1
	}
	b.WriteString(format[last:])
	return b.String(), true
}

// LocalText is a text that may be a catalog key (a preset name, a label),
// for use as a format argument: it is looked up in the reader's language.
func LocalText(s string) Localizable { return localText(s) }

type localText string

func (t localText) In(lang string) string { return T(lang, string(t)) }
func (t localText) String() string        { return string(t) }
