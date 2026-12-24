//go:build !windows

package yamlio

import "os"

// Rename is os.Rename (the retry is needed on Windows only, see rename_windows.go).
func Rename(from, to string) error { return os.Rename(from, to) }
