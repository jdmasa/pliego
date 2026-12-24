package model

import (
	"encoding/json"

	"pliego/internal/i18n"
)

// Problem levels.
const (
	LevelError   = "error"
	LevelWarning = "warning"
	LevelInfo    = "info"
)

// Problem codes (architecture §4.1). CodeInvalidValue and CodeUnsupported
// cover schema violations that have no more specific code.
const (
	CodeYAML               = "yaml_error"
	CodeUnknownKey         = "unknown_key"
	CodeMissingFile        = "missing_file"
	CodeMissingFont        = "missing_font"
	CodeUnquotedColor      = "unquoted_color"
	CodeOrder              = "order"
	CodeUnlisted           = "unlisted_spread"
	CodePageCount          = "page_count"
	CodeLowResolution      = "low_resolution"
	CodeBakedMissing       = "baked_missing"
	CodeBorderWithMask     = "border_with_mask"
	CodeUnsupported        = "unsupported_format"
	CodeUnusedImage        = "unused_image"
	CodeInvalidValue       = "invalid_value"
	CodeUnsupportedFeature = "unsupported_feature"
)

// Problem is one validation finding.
type Problem struct {
	Level   string
	Code    string
	File    string
	Line    int
	Spread  string
	Element string
	Message string // English
	// Msg is Message as an English format and its arguments, so the server
	// can write it in the reader's language (Localize). Zero: Message is
	// shown as it is.
	Msg i18n.Msg
}

// In returns the problem with its message in lang.
func (p Problem) In(lang string) Problem {
	if lang != i18n.EN && !p.Msg.IsZero() {
		p.Message = p.Msg.In(lang)
	}
	return p
}

// Localize returns a copy of ps with the messages in lang (ps itself when
// lang is English). nil stays nil.
func Localize(lang string, ps []Problem) []Problem {
	if lang == i18n.EN || ps == nil {
		return ps
	}
	out := make([]Problem, len(ps))
	for i, p := range ps {
		out[i] = p.In(lang)
	}
	return out
}

// Problemf returns a problem whose message is the English format en (it
// needs a Catalan catalog entry, internal/i18n).
func Problemf(level, code, file string, line int, spread, element string, en string, args ...any) Problem {
	m := i18n.M(en, args...)
	return Problem{Level: level, Code: code, File: file, Line: line, Spread: spread, Element: element,
		Message: m.String(), Msg: m}
}

// MarshalJSON writes empty strings and line 0 as null.
func (p Problem) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Level   string  `json:"level"`
		Code    string  `json:"code"`
		File    *string `json:"file"`
		Line    *int    `json:"line"`
		Spread  *string `json:"spread"`
		Element *string `json:"element"`
		Message string  `json:"message"`
	}{p.Level, p.Code, strPtr(p.File), intPtr(p.Line), strPtr(p.Spread), strPtr(p.Element), p.Message})
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func intPtr(i int) *int {
	if i == 0 {
		return nil
	}
	return &i
}

// CountProblems returns the number of errors and warnings.
func CountProblems(ps []Problem) (errs, warns int) {
	for _, p := range ps {
		switch p.Level {
		case LevelError:
			errs++
		case LevelWarning:
			warns++
		}
	}
	return
}
