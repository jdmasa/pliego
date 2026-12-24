package project

import (
	"os"
	"os/exec"
	"runtime"
)

// linkDir makes link point to the folder target: a symlink, or on Windows
// without symlink rights a directory junction (which needs no privilege).
func linkDir(target, link string) error {
	err := os.Symlink(target, link)
	if err == nil || runtime.GOOS != "windows" {
		return err
	}
	if out, jerr := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); jerr != nil {
		return &os.LinkError{Op: "mklink /J: " + string(out), Old: target, New: link, Err: jerr}
	}
	return nil
}
