package edit

// Downloaded fonts (docs/fonts.md): files go to <book>/fonts/ (never overwriting a file that is there) and each is
// recorded in fonts/LICENSES.md with appendLicence, like fonts copied from this computer (fonts.go).

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"

	"pliego/internal/yamlio"
)

// FontFile is one font file to store.
type FontFile struct {
	Name string
	Data []byte
}

// FontsStored is the answer of StoreFonts.
type FontsStored struct {
	Family string   `json:"family"`
	Files  []string `json:"files"`            // paths in the book, e.g. fonts/Lobster-Regular.ttf
	Added  int      `json:"added"`            // files written now (the others were already there)
	Source string   `json:"source,omitempty"` // where they came from (set by the server: Google Fonts, Font Squirrel)
}

var fontFileRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,80}\.(ttf|otf)$`)

// MaxFontFiles bounds one StoreFonts call.
const MaxFontFiles = 12

// CheckSession reports whether session may change book pid now (the same check every write makes). Used before
// slow work such as a download, so a request that would be refused does not start it.
func (m *Manager) CheckSession(pid, session string) error {
	b, err := m.book(pid)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return m.locks.check(b, session)
}

// StoreFonts writes downloaded font files into the book's fonts/ folder and records them in fonts/LICENSES.md
// ("<origin> (<licence>)" in the "copied from" column).
func (m *Manager) StoreFonts(pid, session, family, origin, licence string, files []FontFile) (*FontsStored, error) {
	b, err := m.book(pid)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 || len(files) > MaxFontFiles {
		return nil, errf(http.StatusBadRequest, "bad_request", "no font files to store")
	}
	for _, f := range files {
		if !fontFileRe.MatchString(f.Name) || len(f.Data) == 0 {
			return nil, errf(http.StatusBadRequest, "bad_request", "%q is not a font file name", f.Name)
		}
	}
	dir, err := safeDir(b.dir, "fonts")
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := m.locks.check(b, session); err != nil {
		return nil, err
	}
	res := &FontsStored{Family: family}
	for _, f := range files {
		rel := "fonts/" + f.Name
		res.Files = append(res.Files, rel)
		dst := filepath.Join(dir, f.Name)
		if st, err := os.Lstat(dst); err == nil {
			if !st.Mode().IsRegular() {
				return nil, errf(http.StatusConflict, "conflict", "%s exists and is not a file", rel)
			}
			continue // a font that is already there is kept as it is
		}
		if _, err := yamlio.WriteAtomic(dst, f.Data); err != nil {
			return nil, errf(http.StatusInternalServerError, "io", "could not write %s: %v", rel, err)
		}
		appendLicence(b.dir, family, rel, origin, licence)
		res.Added++
	}
	return res, nil
}
