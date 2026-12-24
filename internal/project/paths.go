// Package project scans the projects root, opens projects, confines paths
// and assembles everything the API and `pliego check` report.
package project

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"pliego/internal/model"
)

// Errors returned by path and id resolution.
var (
	ErrBadID     = errors.New("invalid project id")
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("path is outside the allowed area")
)

// ValidPID checks a project id: a folder name directly under the root that
// contains no / \ NUL ':' or "..", and does not start with ".".
func ValidPID(pid string) bool {
	if pid == "" || len(pid) > 255 || strings.HasPrefix(pid, ".") || strings.Contains(pid, "..") ||
		strings.ContainsAny(pid, "/\\\x00:") {
		return false
	}
	return model.ValidRelPath(pid) == nil
}

// Within reports whether path is base or inside it. Both must be clean,
// absolute and already resolved. Windows comparisons ignore case.
func Within(base, path string) bool {
	if runtime.GOOS == "windows" {
		base, path = strings.ToLower(base), strings.ToLower(path)
	}
	if path == base {
		return true
	}
	sep := string(filepath.Separator)
	if !strings.HasSuffix(base, sep) {
		base += sep
	}
	return strings.HasPrefix(path, base)
}

// Resolve turns a project-relative path into an absolute path, following
// symlinks, and fails with ErrForbidden if the result leaves the project
// and ErrNotFound if it does not exist (format §0.7, architecture §8).
func Resolve(projectDir, rel string) (string, error) {
	if err := model.ValidRelPath(rel); err != nil {
		return "", ErrForbidden
	}
	base, err := filepath.EvalSymlinks(projectDir)
	if err != nil {
		return "", ErrNotFound
	}
	base, err = filepath.Abs(base)
	if err != nil {
		return "", err
	}
	full := filepath.Join(base, filepath.FromSlash(rel))
	if !Within(base, full) {
		return "", ErrForbidden
	}
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", ErrNotFound
		}
		return "", ErrForbidden
	}
	real, err = filepath.Abs(real)
	if err != nil {
		return "", err
	}
	if !Within(base, real) {
		return "", ErrForbidden
	}
	return real, nil
}

// ResolveFile is Resolve for a regular file.
func ResolveFile(projectDir, rel string) (string, os.FileInfo, error) {
	p, err := Resolve(projectDir, rel)
	if err != nil {
		return "", nil, err
	}
	st, err := os.Stat(p)
	if err != nil {
		return "", nil, ErrNotFound
	}
	if !st.Mode().IsRegular() {
		return "", nil, ErrNotFound
	}
	return p, st, nil
}
