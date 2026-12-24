package export

import (
	"fmt"
	"unicode/utf8"

	"pliego/internal/model"
)

// Browser findings sent with POST /api/projects/{pid}/exports (export.md §8,
// §9.2): the items only the browser can compute (fonts that did not load,
// text that does not fit) are recorded in export.yaml next to the server's,
// and the browser may withdraw the box-based server items it measured on the
// drawn pixels (an element whose box crosses a cut or a hinge while nothing
// visible does).

// BrowserFindings is the optional `browser` object of the create request.
type BrowserFindings struct {
	Items     []PreflightItem `json:"items"`
	Dismissed []ItemRef       `json:"dismissed"`
}

// ItemRef names a server item: (code, render, element).
type ItemRef struct {
	Code    string `json:"code"`
	Render  *int   `json:"render"`
	Element string `json:"element"`
}

// Limits of the browser findings.
const (
	maxBrowserItems = 1000
	maxMessageRunes = 600
)

// browserCodes are the codes the browser may report.
var browserCodes = map[string]bool{"font_load_failed": true, "text_overflow": true}

// dismissible are the server codes the browser may withdraw after measuring
// the drawn pixels: only "Good to know" items, so a dismissal can never turn
// an export that needs confirmation into one that does not.
var dismissible = map[string]bool{"split_by_cut": true, "cover_hinge": true}

// MergeBrowser returns the items to record (the plan's items minus the valid
// dismissals, then the browser's items) and whether any browser item is a
// warning. It rejects malformed findings.
func MergeBrowser(plan *Plan, b *BrowserFindings) ([]PreflightItem, bool, error) {
	out := make([]PreflightItem, 0, len(plan.Preflight))
	if b == nil {
		return append(out, plan.Preflight...), false, nil
	}
	if len(b.Items) > maxBrowserItems || len(b.Dismissed) > maxBrowserItems {
		return nil, false, badSettings("too many browser findings")
	}
	drop := map[string]bool{}
	key := func(code string, render *int, element string) string {
		r := -1
		if render != nil {
			r = *render
		}
		return fmt.Sprintf("%s|%d|%s", code, r, element)
	}
	for _, d := range b.Dismissed {
		if !dismissible[d.Code] || d.Render == nil || !model.ValidID(d.Element) {
			return nil, false, badSettings("browser findings: %q cannot be withdrawn", d.Code)
		}
		drop[key(d.Code, d.Render, d.Element)] = true
	}
	for _, it := range plan.Preflight {
		el := ""
		if it.Element != nil {
			el = *it.Element
		}
		if dismissible[it.Code] && drop[key(it.Code, it.Render, el)] {
			continue
		}
		out = append(out, it)
	}
	warn := false
	for _, it := range b.Items {
		if !browserCodes[it.Code] {
			return nil, false, badSettings("browser findings: unknown code %q", it.Code)
		}
		if it.Level != LevelWarning && it.Level != LevelInfo {
			return nil, false, badSettings("browser findings: level must be warning or info")
		}
		if it.Message == "" || utf8.RuneCountInString(it.Message) > maxMessageRunes || utf8.RuneCountInString(it.Where) > 200 {
			return nil, false, badSettings("browser findings: message or place too long")
		}
		if it.Element != nil && !model.ValidID(*it.Element) {
			return nil, false, badSettings("browser findings: bad element id")
		}
		if it.Render != nil && (*it.Render < 0 || *it.Render >= len(plan.Renders)) {
			return nil, false, badSettings("browser findings: render %d is not in the plan", *it.Render)
		}
		rec := PreflightItem{Code: it.Code, Level: it.Level, Source: "browser", Render: it.Render, Element: it.Element,
			Where: it.Where, Message: it.Message}
		if it.Level == LevelWarning {
			warn = true
		}
		out = append(out, rec)
	}
	return out, warn, nil
}
