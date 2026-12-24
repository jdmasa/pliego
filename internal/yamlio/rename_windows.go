package yamlio

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// renameRetries are the pauses between rename attempts. On Windows a file
// cannot be replaced while another program (antivirus, indexer, cloud sync,
// a viewer) holds it open without FILE_SHARE_DELETE; that usually lasts a
// few milliseconds (review F9).
var renameRetries = []time.Duration{10, 20, 40, 80, 150, 250} // ms

// Rename is os.Rename that tries again for about half a second while the
// target (or the source) is held open by another program.
func Rename(from, to string) error {
	err := os.Rename(from, to)
	for _, d := range renameRetries {
		if err == nil || !transient(err) {
			return err
		}
		time.Sleep(d * time.Millisecond)
		err = os.Rename(from, to)
	}
	return err
}

func transient(err error) bool {
	var en syscall.Errno
	if !errors.As(err, &en) {
		return false
	}
	switch en {
	case 5, 32, 33: // ERROR_ACCESS_DENIED, ERROR_SHARING_VIOLATION, ERROR_LOCK_VIOLATION
		return true
	}
	return false
}
