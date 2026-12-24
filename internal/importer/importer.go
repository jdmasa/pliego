// Package importer turns a FotoPrix FotoLibro ".PhA" book into a Pliego
// project folder (project-format.md §1, §4, §5, §6.4, §8): original photos
// byte for byte, live and editable elements where the meaning of every field
// is confirmed, FotoLibro's own cached renders as baked fallbacks for the
// rest, and full provenance under import/.
//
// The .PhA is decoded by pliego/internal/pha and is only ever opened
// read-only. Output is written to a temporary sibling folder and renamed
// into place at the end, so a failed or cancelled import leaves nothing
// behind.
package importer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"pliego/internal/fonts"
	"pliego/internal/i18n"
	"pliego/internal/pha"
)

// Version is the importer version recorded in import/report.yaml.
const Version = "0.2.0"

// SpecRev names the revision of docs/kb/file-format.md the mapping
// implements (that spec is still being revised).
const SpecRev = "file-format.md 2026-12-15 (§16 status table, §17 differential tests)"

// Stage is a step of an import, reported through Options.Progress.
type Stage string

// Import stages, in order.
const (
	StageReading Stage = "reading" // open and decode the .PhA, hash it
	StagePhotos  Stage = "photos"  // copy the original photos and masks
	StageSpreads Stage = "spreads" // map spreads, extract cached renders and thumbnails
	StageFonts   Stage = "fonts"   // resolve and copy fonts
	StageWriting Stage = "writing" // write YAML, provenance and report; check the result
)

// Stages lists the stages in order.
var Stages = []Stage{StageReading, StagePhotos, StageSpreads, StageFonts, StageWriting}

// FontLookup returns the local faces of a family (system and FotoPrix
// folders), best match first; nil when the family is not installed.
type FontLookup func(family string) []fonts.FaceRef

// Options configures an import.
type Options struct {
	// Release selects which copy of each object to import (default: current,
	// the highest release <= preamble +0x10, which is what FotoLibro shows).
	Release pha.Release
	// Title is the book title (default: the file name without extension).
	Title string
	// SourceName is the file name recorded in the report (default: base of src).
	SourceName string
	// SourcePath is the original path recorded in the report ("" = not
	// recorded, e.g. for browser uploads).
	SourcePath string
	// Replace allows replacing an existing destination folder.
	Replace bool
	// Progress receives stage updates (may be nil). It must be cheap.
	Progress func(stage Stage, done, total int)
	// Fonts looks up local fonts (nil = none installed).
	Fonts FontLookup
	// Resolver is used for the final `pliego check` of the new project (may be nil).
	Resolver *fonts.Resolver
	// DBPaths are FotoLibro.db candidates (nil = DefaultDBPaths()).
	DBPaths []string
	// Now gives the import time (default time.Now).
	Now func() time.Time
	// Workers is the number of parallel render encoders (default: CPUs, max 4).
	Workers int
}

// Error is an import failure with a stable code and a message meant for
// people who do not use command lines.
type Error struct {
	Code    string   // not_pha, not_photobook, locked, damaged, exists, canceled, io
	Message string   // English
	Msg     i18n.Msg // Message as an English format, for the screen language (zero: Message as it is)
	Err     error
}

func (e *Error) Error() string { return e.Message }
func (e *Error) Unwrap() error { return e.Err }

// In writes the message in lang (docs/i18n.md).
func (e *Error) In(lang string) string {
	if e.Msg.IsZero() {
		return e.Message
	}
	return e.Msg.In(lang)
}

// Error codes.
const (
	CodeNotPhA       = "not_pha"
	CodeNotPhotobook = "not_photobook"
	CodeLocked       = "locked"
	CodeDamaged      = "damaged"
	CodeExists       = "exists"
	CodeCanceled     = "canceled"
	CodeIO           = "io"
)

// newErr returns an error whose message is the English format en (it needs
// a Catalan catalog entry, internal/i18n).
func newErr(code string, err error, en string, args ...any) *Error {
	m := i18n.M(en, args...)
	return &Error{Code: code, Message: m.String(), Msg: m, Err: err}
}

// rawErr is an error whose message is err's own text (not translated).
func rawErr(code string, err error) *Error {
	return &Error{Code: code, Message: err.Error(), Err: err}
}

// ErrorCode returns the code of an import error ("" for other errors).
func ErrorCode(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Result is a finished import.
type Result struct {
	Dir    string  // the project folder
	Report *Report // what import/report.yaml says
	// Leftover is set when the replaced project could not be deleted
	// completely (a file was open in another program): the hidden folder
	// that remains. It is removed by a later import into the same root.
	Leftover string
}

// isLocked reports a Windows sharing/lock violation (the file is open in
// another program, typically FotoLibro).
func isLocked(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		// ERROR_SHARING_VIOLATION (32), ERROR_LOCK_VIOLATION (33)
		return runtime.GOOS == "windows" && (errno == 32 || errno == 33)
	}
	return false
}

func lockedErr(name string, err error) *Error {
	return newErr(CodeLocked, err, "“%s” is in use by another program. If FotoLibro has this book open, close FotoLibro and try again.", name)
}

// Import converts the .PhA at src into a new project folder dest.
func Import(ctx context.Context, src, dest string, opt Options) (res *Result, err error) {
	// A bug or a hostile file must never take the server down: a panic
	// becomes a failed import (the temporary folder is removed by the
	// deferred cleanup below, which runs first).
	defer func() {
		if p := recover(); p != nil {
			res, err = nil, panicErr(opt.SourceName, p)
		}
	}()
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.SourceName == "" {
		opt.SourceName = filepath.Base(src)
	}
	if opt.Title == "" {
		opt.Title = strings.TrimSuffix(opt.SourceName, filepath.Ext(opt.SourceName))
	}
	if opt.Workers <= 0 {
		opt.Workers = runtime.NumCPU()
		if opt.Workers > 4 {
			opt.Workers = 4
		}
	}
	if opt.DBPaths == nil {
		opt.DBPaths = DefaultDBPaths()
	}
	dest, err = filepath.Abs(dest)
	if err != nil {
		return nil, rawErr(CodeIO, err)
	}
	if _, err := os.Stat(dest); err == nil && !opt.Replace {
		return nil, newErr(CodeExists, os.ErrExist, "A project folder “%s” already exists.", filepath.Base(dest))
	}
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return nil, newErr(CodeIO, err, "Cannot create the projects folder: %v", err)
	}

	im := &imp{ctx: ctx, opt: opt, src: src}
	im.progress(StageReading, 0, 1)

	// Open read-only: pha.Open uses os.Open and closes the file before returning.
	if fh, err := os.Open(src); err != nil {
		if isLocked(err) {
			return nil, lockedErr(opt.SourceName, err)
		}
		return nil, newErr(CodeIO, err, "“%s” cannot be read: %v", opt.SourceName, err)
	} else {
		fh.Close()
	}
	f, err := pha.Open(src)
	if err != nil {
		switch {
		case errors.Is(err, pha.ErrNotPhA):
			return nil, newErr(CodeNotPhA, err, "“%s” is not a FotoLibro book. Choose a .PhA file saved by FotoPrix FotoLibro.", opt.SourceName)
		case isLocked(err):
			return nil, lockedErr(opt.SourceName, err)
		}
		return nil, newErr(CodeDamaged, err, "“%s” looks damaged and cannot be read (%v). If you have a backup copy of this book, try that one.", opt.SourceName, err)
	}
	im.f = f
	if err := im.plan(); err != nil {
		return nil, err
	}
	if err := im.hashSource(); err != nil {
		return nil, err
	}

	cleanLeftovers(parent)
	tmp, err := os.MkdirTemp(parent, tempPrefix)
	if err != nil {
		return nil, newErr(CodeIO, err, "Cannot write in the projects folder: %v", err)
	}
	im.dir = tmp
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(tmp)
		}
	}()
	if err := im.run(); err != nil {
		if ctx.Err() != nil {
			return nil, newErr(CodeCanceled, ctx.Err(), "The import was cancelled.")
		}
		var ie *Error
		if errors.As(err, &ie) {
			return nil, err
		}
		if errors.Is(err, pha.ErrChanged) {
			return nil, newErr(CodeIO, err, "“%s” changed while it was being imported. Close FotoLibro and try again.", opt.SourceName)
		}
		if isLocked(err) {
			return nil, lockedErr(opt.SourceName, err)
		}
		return nil, newErr(CodeIO, err, "The import failed: %v", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, newErr(CodeCanceled, err, "The import was cancelled.")
	}
	leftover, err := moveIntoPlace(tmp, dest, opt.Replace)
	if err != nil {
		return nil, newErr(CodeIO, err, "Cannot move the new project into place: %v", err)
	}
	ok = true
	im.progress(StageWriting, 1, 1)
	return &Result{Dir: dest, Report: im.rep, Leftover: leftover}, nil
}

// moveIntoPlace renames tmp to dest. With replace, an existing dest is first
// renamed aside and deleted only after the new folder is in place. Once the
// new folder is in place the import has succeeded: a failure to delete the
// old one (a file open in another program) only leaves a hidden folder
// behind, returned as leftover, never an error.
func moveIntoPlace(tmp, dest string, replace bool) (leftover string, err error) {
	if _, err := os.Stat(dest); err == nil {
		if !replace {
			return "", os.ErrExist
		}
		old := filepath.Join(filepath.Dir(dest), replacedPrefix+randHex(6))
		if err := os.Rename(dest, old); err != nil {
			return "", err
		}
		if err := os.Rename(tmp, dest); err != nil {
			os.Rename(old, dest) // put the old project back
			return "", err
		}
		if removeAll(old) != nil {
			return old, nil
		}
		return "", nil
	}
	return "", os.Rename(tmp, dest)
}

// Hidden working folders the importer creates in the projects root.
const (
	replacedPrefix = ".pliego-replaced-"
	tempPrefix     = ".pliego-import-"
)

// removeAll is os.RemoveAll (a variable so tests can make it fail).
var removeAll = os.RemoveAll

// cleanLeftovers removes replaced projects and temporary folders an earlier
// import could not delete (a replaced folder at once, a temporary folder
// after a day, in case another import is still writing it). Best effort.
func cleanLeftovers(root string) {
	ents, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		switch n := e.Name(); {
		case strings.HasPrefix(n, replacedPrefix):
			os.RemoveAll(filepath.Join(root, n))
		case strings.HasPrefix(n, tempPrefix):
			if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > 24*time.Hour {
				os.RemoveAll(filepath.Join(root, n))
			}
		}
	}
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (im *imp) progress(s Stage, done, total int) {
	if im.opt.Progress != nil {
		im.opt.Progress(s, done, total)
	}
}

func (im *imp) canceled() error { return im.ctx.Err() }

// hashSource computes the sha256 of the .PhA (stage "reading").
func (im *imp) hashSource() error {
	fh, err := os.Open(im.src)
	if err != nil {
		if isLocked(err) {
			return lockedErr(im.opt.SourceName, err)
		}
		return rawErr(CodeIO, err)
	}
	defer fh.Close()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	var done int64
	total := im.f.Size
	for {
		if err := im.canceled(); err != nil {
			return newErr(CodeCanceled, err, "The import was cancelled.")
		}
		n, err := fh.Read(buf)
		if n > 0 {
			h.Write(buf[:n])
			done += int64(n)
			im.progress(StageReading, int(done>>20), int(total>>20)+1)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return rawErr(CodeIO, err)
		}
	}
	im.sourceSHA = hex.EncodeToString(h.Sum(nil))
	return nil
}

// panicErr turns a recovered panic into an import error.
func panicErr(name string, p any) *Error {
	err := fmt.Errorf("internal error: %v\n%s", p, debug.Stack())
	return newErr(CodeDamaged, err, "“%s” could not be imported: Pliego hit an internal error while reading it (%v). If you have a backup copy of this book, try that one.", name, p)
}
