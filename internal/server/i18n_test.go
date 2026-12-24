package server

import (
	"strings"
	"testing"

	"pliego/internal/i18n"
)

func errMessage(r resp) string {
	e, _ := r.json()["error"].(map[string]any)
	s, _ := e["message"].(string)
	return s
}

// API errors follow X-Pliego-Lang (or ?lang=); without it they stay English.
func TestErrorLanguage(t *testing.T) {
	s := newServer(t, testToken)
	en := get(t, s, "/api/projects/nope")
	ca := get(t, s, "/api/projects/nope", i18n.Header, "ca")
	q := get(t, s, "/api/projects/nope?lang=ca")
	if en.errCode() != "not_found" || ca.errCode() != "not_found" {
		t.Fatalf("codes %q %q (codes are never translated)", en.errCode(), ca.errCode())
	}
	if got := errMessage(en); got != `project "nope" not found` {
		t.Errorf("en: %q", got)
	}
	if got := errMessage(ca); got != `No s'ha trobat el llibre "nope"` {
		t.Errorf("ca: %q", got)
	}
	if errMessage(q) != errMessage(ca) {
		t.Errorf("?lang=ca: %q", errMessage(q))
	}
	if got := errMessage(get(t, s, "/api/nothing-here", i18n.Header, "ca")); !strings.HasPrefix(got, "aquest punt de l'API no existeix") {
		t.Errorf("ca 404: %q", got)
	}
}

// Starter layout names and placeholders are shown in the reader's language;
// the layout ids stay the same.
func TestStarterLayoutsLanguage(t *testing.T) {
	s, _ := libServer(t, ModeDesktop)
	names := func(hdr ...string) map[string]string {
		out := map[string]string{}
		for _, v := range get(t, s, "/api/library/layouts", hdr...).json()["layouts"].([]any) {
			l := v.(map[string]any)
			if l["starter"] == true {
				out[l["id"].(string)] = l["name"].(string)
			}
		}
		return out
	}
	en, ca := names(), names(i18n.Header, "ca")
	if len(en) == 0 || len(en) != len(ca) {
		t.Fatalf("starters en %d ca %d", len(en), len(ca))
	}
	if en["starter:grid-double"] != "Grid of six" || ca["starter:grid-double"] != "Quadrícula de sis" {
		t.Errorf("grid-double: %q / %q", en["starter:grid-double"], ca["starter:grid-double"])
	}
	for id, n := range ca {
		if n == en[id] {
			t.Errorf("%s has no Catalan name (%q)", id, n)
		}
	}
}

// The import result screen reads import/report.yaml (English on disk); the
// server translates its texts by matching the catalog formats.
func TestReportReverse(t *testing.T) {
	cases := map[string]string{
		"12 spreads (24 pages) were imported.":                            "S'han importat 12 dobles pàgines (24 pàgines).",
		"1 text was kept with their fonts, sizes, colours and alignment.": "1 text s'ha conservat amb el tipus de lletra, la mida, el color i l'alineació.",
		"Something Pliego never wrote.":                                   "Something Pliego never wrote.",
	}
	for en, want := range cases {
		if got := i18n.Reverse(i18n.CA, en); got != want {
			t.Errorf("%q → %q, want %q", en, got, want)
		}
		if got := i18n.Reverse(i18n.EN, en); got != en {
			t.Errorf("en changed: %q", got)
		}
	}
}
