package model

import "testing"

// A problem keeps its English Message (CLI, tests); In gives the Catalan.
func TestProblemLanguage(t *testing.T) {
	p := Problemf(LevelError, CodeInvalidValue, "book.yaml", 3, "", "", "unknown key %q (kept as is)", "colr")
	if p.Message != `unknown key "colr" (kept as is)` {
		t.Errorf("en: %q", p.Message)
	}
	if got := p.In("ca").Message; got != `clau desconeguda "colr" (es conserva tal com és)` {
		t.Errorf("ca: %q", got)
	}
	if ps := Localize("en", []Problem{p}); ps[0].Message != p.Message {
		t.Error("English changed")
	}
}
