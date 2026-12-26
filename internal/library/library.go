// Package library is Pliego's user library (docs/layouts.md): layouts saved from the editor, kept as one YAML
// file each in <dir>/layouts/, independent of any book, plus the embedded starter layouts.
//
// A layout keeps only structure: photo frames and text boxes with fractions of the page, never photos,
// text or files of a book.
package library

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"pliego/internal/i18n"
)

// Limits.
const (
	MaxName     = 60
	MaxItems    = 40
	MaxFileSize = 64 << 10
	MaxLayouts  = 500
	MaxText     = 200
	StarterPref = "starter:"
)

// Layout kinds.
const (
	KindDouble = "double"
	KindSingle = "single"
	KindCover  = "cover"
)

// Layout is one saved layout. X, Y, W, H of the items are fractions of the area (0..1 is the area; the
// bleed is a little outside).
type Layout struct {
	ID          string  `json:"id" yaml:"-"`
	Name        string  `json:"name" yaml:"name"`
	Kind        string  `json:"kind" yaml:"kind"`
	DesignedFor Size    `json:"designed_for" yaml:"designed_for"`
	Items       []Item  `json:"items" yaml:"items"`
	Starter     bool    `json:"starter,omitempty" yaml:"-"`
	Saved       *string `json:"saved,omitempty" yaml:"-"`
}

// Size is the area the layout was drawn for, in mm. Borders, shadows, padding and font sizes scale with
// the height ratio.
type Size struct {
	Width  float64 `json:"width" yaml:"width"`
	Height float64 `json:"height" yaml:"height"`
}

// Item is a photo frame or a text box.
type Item struct {
	Type       string   `json:"type" yaml:"type"` // photo | text
	X          float64  `json:"x" yaml:"x"`
	Y          float64  `json:"y" yaml:"y"`
	W          float64  `json:"w" yaml:"w"`
	H          float64  `json:"h" yaml:"h"`
	Rotation   float64  `json:"rotation,omitempty" yaml:"rotation,omitempty"`
	Opacity    *float64 `json:"opacity,omitempty" yaml:"opacity,omitempty"`
	Locked     bool     `json:"locked,omitempty" yaml:"locked,omitempty"`
	Border     *Border  `json:"border,omitempty" yaml:"border,omitempty"`
	Shadow     *Shadow  `json:"shadow,omitempty" yaml:"shadow,omitempty"`
	Fit        string   `json:"fit,omitempty" yaml:"fit,omitempty"`                 // photo: fill | contain
	Fill       string   `json:"fill,omitempty" yaml:"fill,omitempty"`               // photo: colour behind the picture
	Mask       string   `json:"mask,omitempty" yaml:"mask,omitempty"`               // photo: a built-in mask, "builtin:<id>" (docs/masks.md)
	MaskInvert bool     `json:"mask_invert,omitempty" yaml:"mask_invert,omitempty"` // photo: invert the mask
	Frame      string   `json:"frame,omitempty" yaml:"frame,omitempty"`             // photo: a built-in frame, "builtin:<id>" (docs/masks.md)
	Caption    *Caption `json:"caption,omitempty" yaml:"caption,omitempty"`         // photo with a frame: the caption's style, no text
	Text       *Text    `json:"text,omitempty" yaml:"text,omitempty"`
}

// Caption is the style of a frame's caption; the text is never kept.
type Caption struct {
	Font  string  `json:"font,omitempty" yaml:"font,omitempty"` // "" = the default caption font
	Size  float64 `json:"size" yaml:"size"`                     // pt, for DesignedFor.Height
	Color string  `json:"color,omitempty" yaml:"color,omitempty"`
	Align string  `json:"align,omitempty" yaml:"align,omitempty"` // left | center | right ("" = center)
}

// Border is a ring inside the box edge (mm).
type Border struct {
	Width float64 `json:"width" yaml:"width"`
	Color string  `json:"color" yaml:"color"`
}

// Shadow is a drop shadow (mm).
type Shadow struct {
	X     float64 `json:"x" yaml:"x"`
	Y     float64 `json:"y" yaml:"y"`
	Blur  float64 `json:"blur" yaml:"blur"`
	Color string  `json:"color" yaml:"color"`
}

// Text is the style of a text box and its placeholder.
type Text struct {
	Placeholder   string    `json:"placeholder" yaml:"placeholder"`
	Font          string    `json:"font,omitempty" yaml:"font,omitempty"` // "" = the book's default font
	Size          float64   `json:"size" yaml:"size"`                     // pt, for DesignedFor.Height
	Color         string    `json:"color,omitempty" yaml:"color,omitempty"`
	Bold          bool      `json:"bold,omitempty" yaml:"bold,omitempty"`
	Italic        bool      `json:"italic,omitempty" yaml:"italic,omitempty"`
	Underline     bool      `json:"underline,omitempty" yaml:"underline,omitempty"`
	Strike        bool      `json:"strike,omitempty" yaml:"strike,omitempty"`
	Highlight     string    `json:"highlight,omitempty" yaml:"highlight,omitempty"`
	LetterSpacing float64   `json:"letter_spacing,omitempty" yaml:"letter_spacing,omitempty"`
	Align         string    `json:"align,omitempty" yaml:"align,omitempty"`
	VAlign        string    `json:"valign,omitempty" yaml:"valign,omitempty"`
	LineHeight    float64   `json:"line_height,omitempty" yaml:"line_height,omitempty"` // 0 = normal
	Padding       []float64 `json:"padding,omitempty" yaml:"padding,omitempty"`         // [top, right, bottom, left] mm
	Background    string    `json:"background,omitempty" yaml:"background,omitempty"`
}

// InvalidError is a rejected layout or name.
type InvalidError struct {
	Field, Message string
	msg            i18n.Msg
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

// Errors.
var (
	ErrNotFound = errors.New("layout not found")
	ErrExists   = errors.New("a layout with that name already exists")
	ErrReadOnly = errors.New("starter layouts cannot be changed")
	ErrFull     = errors.New("the layout library is full")
)

var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}([0-9a-fA-F]{2})?$`)

// maskRe is a layout mask: one of the editor's built-in masks, by id (docs/masks.md, docs/layouts.md).
var maskRe = regexp.MustCompile(`^builtin:[a-z0-9]+(-[a-z0-9]+){0,5}$`)

func checkColor(field, c string, optional bool) error {
	if c == "" && optional {
		return nil
	}
	if !colorRe.MatchString(c) {
		return invalid(field, "%s must be a colour like #1a2b3c.", field)
	}
	return nil
}

func finite(v float64) bool { return v == v && v < 1e9 && v > -1e9 }

func inRange(v, lo, hi float64) bool { return finite(v) && v >= lo && v <= hi }

// cleanText drops control characters and trims.
func cleanText(s string, max int) (string, bool) {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' {
			return -1
		}
		return r
	}, s))
	return s, utf8.RuneCountInString(s) <= max
}

// CleanName trims a layout name and checks it (1..MaxName characters, no control characters).
func CleanName(s string) (string, error) {
	t, ok := cleanText(strings.ReplaceAll(s, "\n", " "), MaxName)
	if t == "" {
		return "", invalid("name", "Give the layout a name.")
	}
	if !ok {
		return "", invalid("name", "The name is too long (at most %d characters).", MaxName)
	}
	return t, nil
}

// Validate checks (and normalises) a layout before it is stored.
func (l *Layout) Validate() error {
	n, err := CleanName(l.Name)
	if err != nil {
		return err
	}
	l.Name = n
	switch l.Kind {
	case KindDouble, KindSingle, KindCover:
	default:
		return invalid("kind", "kind must be double, single or cover.")
	}
	if !inRange(l.DesignedFor.Width, 10, 5000) || !inRange(l.DesignedFor.Height, 10, 5000) {
		return invalid("designed_for", "designed_for must be a size in mm (10 to 5000).")
	}
	if len(l.Items) == 0 {
		return invalid("items", "A layout needs at least one photo frame or text box.")
	}
	if len(l.Items) > MaxItems {
		return invalid("items", "Too many items (at most %d).", MaxItems)
	}
	for i := range l.Items {
		if err := l.Items[i].validate(); err != nil {
			var ie *InvalidError
			if errors.As(err, &ie) {
				return invalid(fmt.Sprintf("items[%d].%s", i, ie.Field), "Item %d: %s", i+1, ie)
			}
			return err
		}
	}
	return nil
}

func (it *Item) validate() error {
	if it.Type != "photo" && it.Type != "text" {
		return invalid("type", "type must be photo or text.")
	}
	if it.Type == "text" && (it.Mask != "" || it.MaskInvert) {
		return invalid("mask", "a text box has no mask.")
	}
	if it.Type == "text" && (it.Frame != "" || it.Caption != nil) {
		return invalid("frame", "a text box has no frame.")
	}
	if !inRange(it.X, -0.5, 1.5) || !inRange(it.Y, -0.5, 1.5) || !inRange(it.W, 0.001, 2) || !inRange(it.H, 0.001, 2) {
		return invalid("geometry", "x, y, w, h must be fractions of the page (-0.5 to 1.5, w and h above 0).")
	}
	if !inRange(it.Rotation, -360, 360) {
		return invalid("rotation", "rotation must be between -360 and 360 degrees.")
	}
	if it.Opacity != nil && !inRange(*it.Opacity, 0, 1) {
		return invalid("opacity", "opacity must be between 0 and 1.")
	}
	if b := it.Border; b != nil {
		if !inRange(b.Width, 0, 200) {
			return invalid("border", "border width must be 0 to 200 mm.")
		}
		if err := checkColor("border.color", b.Color, false); err != nil {
			return err
		}
	}
	if s := it.Shadow; s != nil {
		if !inRange(s.X, -200, 200) || !inRange(s.Y, -200, 200) || !inRange(s.Blur, 0, 200) {
			return invalid("shadow", "shadow values must be within 200 mm.")
		}
		if err := checkColor("shadow.color", s.Color, false); err != nil {
			return err
		}
	}
	if it.Type == "photo" {
		if it.Text != nil {
			return invalid("text", "a photo frame has no text.")
		}
		if it.Fit != "" && it.Fit != "fill" && it.Fit != "contain" {
			return invalid("fit", "fit must be fill or contain.")
		}
		if it.Mask != "" && !maskRe.MatchString(it.Mask) {
			return invalid("mask", "mask must be a built-in mask like builtin:heart.")
		}
		if it.MaskInvert && it.Mask == "" {
			it.MaskInvert = false
		}
		if it.Frame != "" && !maskRe.MatchString(it.Frame) {
			return invalid("frame", "frame must be a built-in frame like builtin:polaroid.")
		}
		if it.Frame == "" {
			it.Caption = nil // the caption lives on the frame
		}
		if c := it.Caption; c != nil {
			if f, ok := cleanText(c.Font, 100); !ok {
				return invalid("caption", "font name is too long.")
			} else {
				c.Font = f
			}
			if !inRange(c.Size, 1, 400) {
				return invalid("caption", "caption size must be 1 to 400 pt.")
			}
			if err := checkColor("caption.color", c.Color, true); err != nil {
				return err
			}
			switch c.Align {
			case "", "left", "center", "right":
			default:
				return invalid("caption", "caption align must be left, center or right.")
			}
		}
		return checkColor("fill", it.Fill, true)
	}
	t := it.Text
	if t == nil {
		return invalid("text", "a text box needs its text style.")
	}
	p, ok := cleanText(t.Placeholder, MaxText)
	if !ok {
		return invalid("placeholder", "placeholder text is too long.")
	}
	if p == "" {
		p = "Your text"
	}
	t.Placeholder = p
	if f, ok := cleanText(t.Font, 100); !ok {
		return invalid("font", "font name is too long.")
	} else {
		t.Font = f
	}
	if !inRange(t.Size, 1, 1000) || !inRange(t.LetterSpacing, -50, 50) || !inRange(t.LineHeight, 0, 10) {
		return invalid("size", "text size, letter spacing or line height out of range.")
	}
	for _, c := range []struct{ f, v string }{{"color", t.Color}, {"highlight", t.Highlight}, {"background", t.Background}} {
		if err := checkColor(c.f, c.v, true); err != nil {
			return err
		}
	}
	switch t.Align {
	case "", "left", "center", "right", "justify":
	default:
		return invalid("align", "align must be left, center, right or justify.")
	}
	switch t.VAlign {
	case "", "top", "middle", "bottom":
	default:
		return invalid("valign", "valign must be top, middle or bottom.")
	}
	if n := len(t.Padding); n != 0 && n != 4 {
		return invalid("padding", "padding needs four values.")
	}
	for _, v := range t.Padding {
		if !inRange(v, 0, 500) {
			return invalid("padding", "padding out of range.")
		}
	}
	return nil
}

// Store is a library folder. Layouts live in <dir>/layouts/<id>.yaml.
type Store struct {
	dir string
	mu  sync.Mutex
}

// DefaultDir is os.UserConfigDir()/pliego/library ("" when there is no config dir).
func DefaultDir() string {
	d, err := os.UserConfigDir()
	if err != nil || d == "" {
		return ""
	}
	return filepath.Join(d, "pliego", "library")
}

// Resolve picks the library folder: the explicit value, else $PLIEGO_LIBRARY, else DefaultDir.
func Resolve(explicit string) string {
	if explicit != "" {
		return explicit
	}
	if v := os.Getenv("PLIEGO_LIBRARY"); v != "" {
		return v
	}
	return DefaultDir()
}

// Open returns the store of a folder (created on first save). An empty dir gives a store with the starter
// layouts only.
func Open(dir string) *Store { return &Store{dir: dir} }

// Dir is the library folder.
func (s *Store) Dir() string { return s.dir }

func (s *Store) layoutsDir() string { return filepath.Join(s.dir, "layouts") }

// FileName turns a name into a safe file stem: letters, digits, '-' and '_' only; never empty, no dots,
// no separators, no Windows reserved names, at most 60 bytes.
func FileName(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.TrimSpace(name) {
		switch {
		case r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)), r == '_':
			b.WriteRune(r)
			dash = false
		case r > 127 && unicode.IsLetter(r):
			b.WriteRune(unicode.ToLower(r))
			dash = false
		default:
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	for len(out) > 60 {
		_, n := utf8.DecodeLastRuneInString(out)
		out = out[:len(out)-n]
	}
	out = strings.Trim(out, "-")
	if out == "" {
		out = "layout"
	}
	switch strings.ToLower(out) {
	case "con", "prn", "aux", "nul", "com1", "com2", "com3", "com4", "com5", "com6", "com7", "com8", "com9",
		"lpt1", "lpt2", "lpt3", "lpt4", "lpt5", "lpt6", "lpt7", "lpt8", "lpt9":
		out += "-layout"
	}
	return out
}

var idRe = regexp.MustCompile(`^[\p{L}\p{N}_-]{1,64}$`)

func validID(id string) bool { return idRe.MatchString(id) }

func (s *Store) path(id string) string { return filepath.Join(s.layoutsDir(), id+".yaml") }

func (s *Store) read(id string) (*Layout, error) {
	if !validID(id) || s.dir == "" {
		return nil, ErrNotFound
	}
	p := s.path(id)
	st, err := os.Stat(p)
	if err != nil {
		return nil, ErrNotFound
	}
	if st.Size() > MaxFileSize || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("layout %s: not a usable file", id)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var l Layout
	if err := yaml.Unmarshal(data, &l); err != nil {
		return nil, fmt.Errorf("layout %s: %w", id, err)
	}
	if err := l.Validate(); err != nil {
		return nil, fmt.Errorf("layout %s: %w", id, err)
	}
	l.ID = id
	t := st.ModTime().UTC().Format(time.RFC3339)
	l.Saved = &t
	return &l, nil
}

// List returns the user's layouts by name and then the starter layouts. Unreadable files are skipped and
// named in the second result.
func (s *Store) List() ([]Layout, []string) {
	out := Starters()
	var bad []string
	if s.dir == "" {
		return out, nil
	}
	ents, err := os.ReadDir(s.layoutsDir())
	if err != nil {
		return out, nil
	}
	var user []Layout
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".yaml") {
			continue
		}
		l, err := s.read(strings.TrimSuffix(n, ".yaml"))
		if err != nil {
			bad = append(bad, n)
			continue
		}
		user = append(user, *l)
	}
	sort.Slice(user, func(i, j int) bool {
		return strings.ToLower(user[i].Name) < strings.ToLower(user[j].Name)
	})
	return append(user, out...), bad
}

func (s *Store) nameTaken(name, except string) bool {
	ls, _ := s.List()
	for _, l := range ls {
		if l.ID != except && strings.EqualFold(l.Name, name) {
			return true
		}
	}
	return false
}

func marshal(l *Layout) ([]byte, error) {
	data, err := yaml.Marshal(l)
	if err != nil {
		return nil, err
	}
	hdr := "# Pliego layout (docs/layouts.md). x, y, w, h are fractions of the page; no photos, no book text.\n"
	data = append([]byte(hdr), data...)
	if len(data) > MaxFileSize {
		return nil, invalid("items", "The layout is too large.")
	}
	return data, nil
}

// Create validates and stores a new layout. The name must be new (case-insensitive); the file name is made
// from it and never overwrites an existing file.
func (s *Store) Create(l Layout) (*Layout, error) {
	if s.dir == "" {
		return nil, errors.New("there is no folder for the layout library on this computer")
	}
	l.ID, l.Starter, l.Saved = "", false, nil
	if err := l.Validate(); err != nil {
		return nil, err
	}
	data, err := marshal(&l)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nameTaken(l.Name, "") {
		return nil, ErrExists
	}
	if ls, _ := s.List(); len(ls) >= MaxLayouts+len(Starters()) {
		return nil, ErrFull
	}
	if err := os.MkdirAll(s.layoutsDir(), 0o755); err != nil {
		return nil, err
	}
	stem := FileName(l.Name)
	for i := 1; i < 1000; i++ {
		id := stem
		if i > 1 {
			id = fmt.Sprintf("%s-%d", stem, i)
		}
		f, err := os.OpenFile(s.path(id), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		_, werr := f.Write(data)
		cerr := f.Close()
		if werr != nil || cerr != nil {
			os.Remove(s.path(id))
			return nil, errors.Join(werr, cerr)
		}
		return s.read(id)
	}
	return nil, ErrExists
}

// Rename changes the display name (the file keeps its name).
func (s *Store) Rename(id, name string) (*Layout, error) {
	if strings.HasPrefix(id, StarterPref) {
		return nil, ErrReadOnly
	}
	n, err := CleanName(name)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.read(id)
	if err != nil {
		return nil, err
	}
	if s.nameTaken(n, id) {
		return nil, ErrExists
	}
	l.Name = n
	data, err := marshal(l)
	if err != nil {
		return nil, err
	}
	tmp := s.path(id) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, s.path(id)); err != nil {
		os.Remove(tmp)
		return nil, err
	}
	return s.read(id)
}

// Delete moves a layout to <dir>/layouts/.trash (so a deletion can be undone by hand).
func (s *Store) Delete(id string) error {
	if strings.HasPrefix(id, StarterPref) {
		return ErrReadOnly
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.read(id); err != nil {
		return err
	}
	tr := filepath.Join(s.layoutsDir(), ".trash")
	if err := os.MkdirAll(tr, 0o755); err != nil {
		return err
	}
	return os.Rename(s.path(id), filepath.Join(tr, fmt.Sprintf("%s-%d.yaml", id, time.Now().UnixNano())))
}
