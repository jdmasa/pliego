// Package desktop opens the user's browser and makes launch tokens.
package desktop

import (
	"crypto/rand"
	"encoding/hex"
	"os/exec"
	"runtime"
)

// NewToken returns a random 256-bit token as 64 hex digits.
func NewToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// BrowserCommand returns the command that opens url in the default browser.
func BrowserCommand(url string) *exec.Cmd {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		return exec.Command("open", url)
	default:
		return exec.Command("xdg-open", url)
	}
}

// OpenBrowser opens url in the default browser without waiting for it.
func OpenBrowser(url string) error {
	cmd := BrowserCommand(url)
	if err := cmd.Start(); err != nil {
		if runtime.GOOS == "windows" {
			// Fallback: cmd /c start "" <url>
			return exec.Command("cmd", "/c", "start", "", url).Start()
		}
		return err
	}
	go cmd.Wait()
	return nil
}

// FolderCommand returns the command that shows a folder in the file manager.
func FolderCommand(path string) *exec.Cmd {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("explorer.exe", path)
	case "darwin":
		return exec.Command("open", path)
	default:
		return exec.Command("xdg-open", path)
	}
}

// OpenFolder opens a folder in the file manager without waiting for it.
// The exit code is ignored (explorer.exe returns 1 on success).
func OpenFolder(path string) error {
	cmd := FolderCommand(path)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
