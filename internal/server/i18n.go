package server

import (
	"pliego/internal/edit"
	"pliego/internal/geometry"
	"pliego/internal/i18n"
	"pliego/internal/model"
	"pliego/internal/yamlio"
)

// localize returns v with the texts the editor shows (problems, spread
// labels and errors, save notes) in lang (docs/i18n.md). It handles the
// answers and event payloads of the edit API; anything else is returned
// as it is. v itself is never changed.
func localize(lang string, v any) any {
	if lang == i18n.EN || v == nil {
		return v
	}
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = localize(lang, e)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(x))
		for i, e := range x {
			out[i], _ = localize(lang, e).(map[string]any)
		}
		return out
	case []model.Problem:
		return model.Localize(lang, x)
	case geometry.SpreadInfo:
		return x.In(lang)
	case *geometry.SpreadInfo:
		if x == nil {
			return x
		}
		c := x.In(lang)
		return &c
	case []geometry.SpreadInfo:
		return geometry.Localize(lang, x)
	case []edit.Note:
		out := make([]edit.Note, len(x))
		for i, n := range x {
			out[i] = n.In(lang)
		}
		return out
	case *edit.SpreadResult:
		if x == nil {
			return x
		}
		c := *x.In(lang)
		c.Info = localize(lang, c.Info)
		return &c
	case *edit.BookResult:
		if x == nil {
			return x
		}
		c := *x
		c.Problems = model.Localize(lang, x.Problems)
		c.Spreads = localize(lang, x.Spreads)
		return &c
	case *edit.SpreadsResult:
		return localizeSpreads(lang, x)
	case *edit.EndpapersResult:
		if x == nil {
			return x
		}
		c := *x
		c.SpreadsResult = localizeSpreads(lang, x.SpreadsResult)
		return &c
	}
	return v
}

func localizeSpreads(lang string, x *edit.SpreadsResult) *edit.SpreadsResult {
	if x == nil {
		return x
	}
	c := *x
	c.Spreads = localize(lang, x.Spreads)
	c.Problems = model.Localize(lang, x.Problems)
	if x.Docs != nil {
		c.Docs, _ = localize(lang, x.Docs).([]map[string]any)
	}
	return &c
}

// in returns the import status with its error and report in lang.
func (st JobStatus) in(lang string) JobStatus {
	if lang == i18n.EN {
		return st
	}
	if st.Error != nil {
		e := *st.Error
		switch {
		case e.err != nil:
			e.Message = i18n.Localize(lang, e.err)
		default:
			e.Message = i18n.Reverse(lang, e.Message)
		}
		st.Error = &e
	}
	if st.Report != nil {
		st.Report = localizeReport(lang, st.Report)
	}
	return st
}

// localizeReport translates the texts of import/report.yaml (read as YAML
// values) that the import result screen shows: summary messages, check
// messages, removed items' reasons, notes and spread labels. The file itself
// stays English; rep is not changed.
func localizeReport(lang string, rep any) any {
	return reportWalk(lang, rep, false)
}

var reportTextKeys = map[string]bool{"messages": true, "message": true, "reason": true, "warnings": true, "label": true}

func reportWalk(lang string, v any, text bool) any {
	switch x := v.(type) {
	case *yamlio.OMap:
		c := yamlio.NewOMap()
		for _, k := range x.Keys() {
			e, _ := x.Get(k)
			c.Set(k, reportWalk(lang, e, reportTextKeys[k]))
		}
		return c
	case map[string]any:
		c := make(map[string]any, len(x))
		for k, e := range x {
			c[k] = reportWalk(lang, e, reportTextKeys[k])
		}
		return c
	case []any:
		c := make([]any, len(x))
		for i, e := range x {
			c[i] = reportWalk(lang, e, text)
		}
		return c
	case string:
		if text {
			return i18n.Reverse(lang, x)
		}
	}
	return v
}
