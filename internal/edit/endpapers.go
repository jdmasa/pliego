package edit

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"pliego/internal/i18n"
	"pliego/internal/model"
	"pliego/internal/yamlio"
)

// Endpapers on or off (editor.md §9.4): the first and the last page of the
// book are single pages (type endpaper-front / endpaper-back, glued to the
// cover). Turning one on adds a blank spread file in the book's background
// colour (or takes back the newest copy from .cache/deleted, so "off" then
// "on" is an undo); turning one off moves its file to .cache/deleted, the
// same trash as a deleted double page. A page that holds something needs
// `discard: true`.

// EndpapersRequest is the body of POST …/endpapers. A nil member is left as it is.
type EndpapersRequest struct {
	Front   *bool `json:"front"`
	Back    *bool `json:"back"`
	Discard bool  `json:"discard"`
}

// EndpapersResult is a SpreadsChanged answer plus what changed.
type EndpapersResult struct {
	*SpreadsResult
	Endpapers model.Endpapers `json:"endpapers"`
	Removed   []string        `json:"removed,omitempty"`  // spread ids moved to .cache/deleted
	Restored  []string        `json:"restored,omitempty"` // spread ids taken back from there
}

// endpaperHasContent reports a visible element or a background other than white
// (the same rule as the export's endpapers_skipped finding).
func endpaperHasContent(sp *model.Spread) bool {
	if sp == nil {
		return false
	}
	for _, el := range sp.Elements {
		if !el.Hidden {
			return true
		}
	}
	fills := []*model.Fill{sp.Background.Fill}
	for _, p := range sp.Background.Parts {
		fills = append(fills, p.Fill)
	}
	for _, f := range fills {
		if f != nil && (f.Kind != "color" || !isWhite(f.Color)) {
			return true
		}
	}
	return false
}

// endpaperKeep: turning the page off must ask first (it has content, or its
// file is there but can't be read, so nobody knows what it holds).
func endpaperKeep(sp *model.Spread, file string) bool {
	if sp == nil {
		return fileExists(file)
	}
	return endpaperHasContent(sp)
}

// typeLineRe finds the top-level type of a spread file.
var typeLineRe = regexp.MustCompile(`(?m)^type:[ \t]*["']?([A-Za-z0-9_-]+)`)

func isWhite(c string) bool {
	switch len(c) {
	case 7:
		return strings.EqualFold(c, "#ffffff")
	case 9:
		return c[7:] == "00" || strings.EqualFold(c[:7], "#ffffff")
	}
	return c == ""
}

// newestTrash is the newest trash file of a spread id ("" = none).
func newestTrash(dir, id string) string { return newestTrashOf(dir, id, "") }

// newestTrashOf also takes a file of another id whose type is typ (an
// endpaper listed as sNN in book.yaml; typ "" = by id only).
func newestTrashOf(dir, id, typ string) string {
	tdir := filepath.Join(dir, filepath.FromSlash(deletedRel))
	ents, err := os.ReadDir(tdir)
	if err != nil {
		return ""
	}
	var names []string
	for _, de := range ents {
		mm := trashRe.FindStringSubmatch(de.Name())
		if mm == nil {
			continue
		}
		if mm[3] == id {
			names = append(names, de.Name())
		} else if typ != "" {
			if data, err := os.ReadFile(filepath.Join(tdir, de.Name())); err == nil {
				if t := typeLineRe.FindSubmatch(data); t != nil && string(t[1]) == typ {
					names = append(names, de.Name())
				}
			}
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return ""
	}
	return names[len(names)-1]
}

// SetEndpapers is POST /api/projects/{pid}/endpapers.
func (m *Manager) SetEndpapers(pid, ifMatch, session string, req EndpapersRequest) (*EndpapersResult, error) {
	if req.Front == nil && req.Back == nil {
		return nil, errf(http.StatusBadRequest, "bad_request", "give front, back or both")
	}
	b, p, err := m.opStart(pid, ifMatch, session)
	if err != nil {
		return nil, err
	}
	defer b.mu.Unlock()
	cur := p.Book.Endpapers
	ep := cur
	if req.Front != nil {
		ep.Front = *req.Front
	}
	if req.Back != nil {
		ep.Back = *req.Back
	}
	if ep.Front == cur.Front && ep.Back == cur.Back {
		return m.endpapersAnswer(pid, ep, nil, nil)
	}

	// The endpapers the book lists today (an id may differ from the type name).
	idOf := map[string]string{model.TypeEndpaperFront: model.TypeEndpaperFront, model.TypeEndpaperBack: model.TypeEndpaperBack}
	var list []string
	for _, id := range p.Book.Spreads {
		if t := typeOf(p, id); t == model.TypeEndpaperFront || t == model.TypeEndpaperBack {
			idOf[t] = id
		} else {
			list = append(list, id)
		}
	}
	at := 0
	if len(list) > 0 && typeOf(p, list[0]) == model.TypeCover {
		at = 1
	}
	type change struct {
		typ, id string
		word    i18n.Msg
		on      bool
	}
	var changes []change
	if cur.Front != ep.Front {
		changes = append(changes, change{model.TypeEndpaperFront, idOf[model.TypeEndpaperFront], i18n.M("first"), ep.Front})
	}
	if cur.Back != ep.Back {
		changes = append(changes, change{model.TypeEndpaperBack, idOf[model.TypeEndpaperBack], i18n.M("last"), ep.Back})
	}

	// Turning off a page with content asks first.
	for _, c := range changes {
		if e := p.Entry(c.id); !c.on && e != nil && !req.Discard && endpaperKeep(e.Spread, filepath.Join(b.dir, "spreads", c.id+".yaml")) {
			return nil, errf(http.StatusConflict, "has_content",
				"The %s page has photos, text or a colour. Turning it off moves it to the trash; turning it on again brings it back.", c.word).
				with("spread", c.id)
		}
	}

	var undo []func()
	rollback := func() {
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
	}
	var removed, restored, added []string
	for _, c := range changes {
		rel := "spreads/" + c.id + ".yaml"
		full := filepath.Join(b.dir, filepath.FromSlash(rel))
		if !c.on {
			if !fileExists(full) {
				continue
			}
			tdir := filepath.Join(b.dir, filepath.FromSlash(deletedRel))
			if err := os.MkdirAll(tdir, 0o755); err != nil {
				rollback()
				return nil, errf(http.StatusInternalServerError, "io", "cannot create the trash folder: %v", err)
			}
			ts := time.Now().Format("20060102-150405")
			name := ts + "-" + c.id + ".yaml"
			for i := 2; fileExists(filepath.Join(tdir, name)) && i < 1000; i++ {
				name = ts + "-" + strconv.Itoa(i) + "-" + c.id + ".yaml"
			}
			dst := filepath.Join(tdir, name)
			if err := yamlio.Rename(full, dst); err != nil {
				rollback()
				return nil, errf(http.StatusInternalServerError, "io", "could not move %s to the trash: %v", rel, err)
			}
			undo = append(undo, func() { yamlio.Rename(dst, full) })
			removed = append(removed, c.id)
			continue
		}
		if err := os.MkdirAll(filepath.Join(b.dir, "spreads"), 0o755); err != nil {
			rollback()
			return nil, errf(http.StatusInternalServerError, "io", "cannot create spreads/: %v", err)
		}
		switch name := newestTrashOf(b.dir, c.id, c.typ); {
		case fileExists(full): // an unlisted file of that name is used as it is
		case name != "":
			src := filepath.Join(b.dir, filepath.FromSlash(deletedRel), name)
			if err := yamlio.Rename(src, full); err != nil {
				rollback()
				return nil, errf(http.StatusInternalServerError, "io", "could not bring back %s: %v", rel, err)
			}
			undo = append(undo, func() { yamlio.Rename(full, src) })
			restored = append(restored, c.id)
		default:
			root := yamlio.Map()
			yamlio.Set(root, "type", yamlio.Str(c.typ))
			data, err := encodeNew(root)
			if err == nil {
				err = writeFile(full, data)
			}
			if err != nil {
				rollback()
				return nil, errf(http.StatusInternalServerError, "io", "could not write %s: %v", rel, err)
			}
			undo = append(undo, func() { os.Remove(full) })
		}
		added = append(added, c.id)
		if data, err := os.ReadFile(full); err == nil {
			b.record(rel, data)
		}
	}

	types := map[string]string{}
	if ep.Front {
		list = append(list[:at], append([]string{idOf[model.TypeEndpaperFront]}, list[at:]...)...)
		types[idOf[model.TypeEndpaperFront]] = model.TypeEndpaperFront
	}
	if ep.Back {
		list = append(list, idOf[model.TypeEndpaperBack])
		types[idOf[model.TypeEndpaperBack]] = model.TypeEndpaperBack
	}
	bookRev, err := m.writeBookListEP(b, p, list, types, &ep)
	if err != nil {
		rollback()
		return nil, err
	}
	m.hub.fileChanged(b, "book.yaml", "", &bookRev, "app", session)
	for _, id := range added {
		rel := "spreads/" + id + ".yaml"
		if data, err := os.ReadFile(filepath.Join(b.dir, filepath.FromSlash(rel))); err == nil {
			rev := yamlio.Rev(data)
			m.hub.fileChanged(b, rel, id, &rev, "app", session)
		}
	}
	for _, id := range removed {
		rel := "spreads/" + id + ".yaml"
		b.recordGone(rel)
		m.hub.fileChanged(b, rel, id, nil, "app", session)
	}
	return m.endpapersAnswer(pid, ep, removed, restored)
}

func (m *Manager) endpapersAnswer(pid string, ep model.Endpapers, removed, restored []string) (*EndpapersResult, error) {
	res, err := m.spreadsAnswer(pid)
	if err != nil {
		return nil, err
	}
	return &EndpapersResult{SpreadsResult: res, Endpapers: ep, Removed: removed, Restored: restored}, nil
}
