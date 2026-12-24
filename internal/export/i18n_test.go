package export

import (
	"strings"
	"testing"

	"pliego/internal/i18n"
)

// Preflight findings and labels are built in English (plan hash, export.yaml)
// and given in Catalan by Plan.In; decimals get a decimal comma.
func TestPreflightCatalan(t *testing.T) {
	a := testAnalysis(t, "export-fl20x15")
	p := mustPlan(t, a, SettingsInput{Preset: "fotoprix-fotolibro-20x15", AddBlankSpreads: ip(3)})
	ca := p.In(i18n.CA)
	if p.In(i18n.EN) != p || ca.PlanHash != p.PlanHash {
		t.Fatal("English must be the plan itself; the hash must not change")
	}
	find := func(pl *Plan, code string) *PreflightItem {
		for i := range pl.Preflight {
			if pl.Preflight[i].Code == code && pl.Preflight[i].Element != nil && *pl.Preflight[i].Element == "e176" {
				return &pl.Preflight[i]
			}
		}
		t.Fatalf("no %s", code)
		return nil
	}
	en, cat := find(p, "low_resolution"), find(ca, "low_resolution")
	if en.Message != "A photo on Pages 1-2 is only 71 dpi at this size. It will look blurry when printed." {
		t.Errorf("en: %q", en.Message)
	}
	if cat.Message != "Una foto (Pàgines 1-2) només té 71 ppp a aquesta mida. Es veurà borrosa en imprimir-la." || cat.Where != "Pàgines 1-2" {
		t.Errorf("ca: %q / %q", cat.Message, cat.Where)
	}
	for _, it := range ca.Preflight {
		if it.Code == "cover_relayout" {
			if want := "El llom fa 1,00 cm"; !strings.Contains(it.Message, want) {
				t.Errorf("cover_relayout without decimal comma: %q", it.Message)
			}
		}
	}
	if p.Preflight[0].Message == ca.Preflight[0].Message {
		t.Errorf("first item not translated: %q", ca.Preflight[0].Message)
	}
}
