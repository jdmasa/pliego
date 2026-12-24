package model

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Limits for file and folder names Pliego creates (importer, photo uploads).
// The extension of a long name is kept only when it is short (a "." followed
// by 200 characters is part of the stem, not an extension).
const (
	MaxNameBytes = 180
	MaxExtBytes  = 16
)

var badNameChars = strings.NewReplacer("<", "_", ">", "_", ":", "_", "\"", "_", "/", "_", "\\", "_", "|", "_", "?", "_", "*", "_")

// SafeFileName makes a portable file name (format §8.1): no path separators,
// reserved characters or control characters, no trailing dots or spaces,
// valid UTF-8, at most MaxNameBytes bytes (cut at a character boundary), and
// accepted by ValidRelPath (Windows device names such as CON, COM1-9 or
// LPT1-9, judged before the first dot, get a "_" prefix).
func SafeFileName(name, fallback string) string {
	name = strings.ToValidUTF8(name, "_")
	name = badNameChars.Replace(name)
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimRight(name, ". ")
	name = strings.TrimLeft(name, " ")
	if name == "" || name == "." || name == ".." {
		name = fallback
	}
	name = TruncName(name, MaxNameBytes)
	return ValidName(name, fallback)
}

// ValidName prefixes "_" when ValidRelPath would reject name, and falls back
// when even that does not help.
func ValidName(name, fallback string) string {
	if ValidRelPath(name) == nil {
		return name
	}
	if ValidRelPath("_"+name) == nil {
		return "_" + name
	}
	return fallback
}

// TruncName shortens name to at most max bytes, keeping a short extension
// and never splitting a UTF-8 sequence.
func TruncName(name string, max int) string {
	if len(name) <= max {
		return name
	}
	ext := filepath.Ext(name)
	if len(ext) > MaxExtBytes || len(ext) >= len(name) {
		ext = ""
	}
	stem := name[:len(name)-len(ext)]
	n := max - len(ext)
	for n > 0 && !utf8.RuneStart(stem[n]) {
		n--
	}
	stem = strings.TrimRight(stem[:n], ". ")
	if stem == "" {
		stem = "_"
	}
	return stem + ext
}

// NumberedName is the i-th candidate for a free file name: name itself for
// i = 1, then "stem (2).ext", "stem (3).ext", … (format §1 "Images").
func NumberedName(name string, i int) string {
	if i <= 1 {
		return name
	}
	ext := filepath.Ext(name)
	return fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), i, ext)
}
