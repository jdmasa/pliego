package model

import (
	"regexp"
	"strings"

	"pliego/internal/i18n"
)

var idRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)

// ValidID reports whether s is a valid spread or element id.
func ValidID(s string) bool { return idRe.MatchString(s) }

var winReserved = map[string]bool{
	"con": true, "prn": true, "aux": true, "nul": true,
	"com1": true, "com2": true, "com3": true, "com4": true, "com5": true, "com6": true, "com7": true, "com8": true, "com9": true,
	"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true, "lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
}

// ValidRelPath checks a project-relative path as written in YAML or received
// in a URL: "/" separators, no absolute paths, drive letters, ".." segments,
// backslashes, NUL, empty segments or Windows device names.
func ValidRelPath(p string) error {
	switch {
	case p == "":
		return i18n.Errorf("empty path")
	case strings.ContainsRune(p, 0):
		return i18n.Errorf("path contains a NUL character")
	case strings.Contains(p, `\`):
		return i18n.Errorf("use / as the path separator, not \\")
	case strings.HasPrefix(p, "/"):
		return i18n.Errorf("absolute paths are not allowed; paths are relative to the project folder")
	case strings.Contains(p, ":"):
		return i18n.Errorf("drive letters and ':' are not allowed in paths")
	}
	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case "":
			return i18n.Errorf("empty path segment")
		case ".", "..":
			return i18n.Errorf("'.' and '..' segments are not allowed; the path must stay inside the project")
		}
		base := strings.ToLower(seg)
		if i := strings.IndexByte(base, '.'); i >= 0 {
			base = base[:i]
		}
		if winReserved[strings.TrimRight(base, " ")] {
			return i18n.Errorf("reserved device name in path")
		}
		if strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".") {
			return i18n.Errorf("path segments must not end with a space or a dot")
		}
	}
	return nil
}
