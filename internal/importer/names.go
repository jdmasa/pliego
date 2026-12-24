package importer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"pliego/internal/project"
)

// FolderName turns a book title into a project folder name that works on
// every OS and is a valid project id (no / \ : * ? " < > |, no control
// characters, no leading dot, no ".."). It returns "book" for an empty result.
func FolderName(title string) string {
	s := safeFileName(strings.TrimSpace(title), "book")
	s = strings.ReplaceAll(s, "..", "_")
	s = strings.TrimLeft(s, ".")
	if s == "" {
		s = "book"
	}
	// The same rule the project list uses (project.ValidPID): a folder it
	// rejects would be invisible in Pliego.
	if !project.ValidPID(s) {
		if project.ValidPID("_" + s) {
			return "_" + s
		}
		return "book"
	}
	return s
}

// TitleFromFile is the default book title for a .PhA file name.
func TitleFromFile(name string) string {
	base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// FreeName returns name, or "name-2", "name-3", … if a folder with that name
// already exists in root (case-insensitively on Windows).
func FreeName(root, name string) string {
	taken := map[string]bool{}
	if ents, err := os.ReadDir(root); err == nil {
		for _, e := range ents {
			taken[strings.ToLower(e.Name())] = true
		}
	}
	for i := 1; ; i++ {
		n := name
		if i > 1 {
			n = fmt.Sprintf("%s-%d", name, i)
		}
		if !taken[strings.ToLower(n)] {
			return n
		}
	}
}
