package importer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"pliego/internal/model"
	"pliego/internal/pha"
	"pliego/internal/project"
	"pliego/internal/yamlio"
)

func (im *imp) init() {
	im.images = map[uint32]*fileOut{}
	im.masks = map[uint32]*fileOut{}
	im.clips = map[uint32]*fileOut{}
	im.bySHA = map[string]*fileOut{}
	im.usedNames = map[string]bool{}
	im.baked = map[uint32]string{}
	im.thumbs = map[uint32]string{}
	im.objSpread = map[uint32]string{}
	im.objElement = map[uint32]string{}
	im.fontUses = map[string]*fontUse{}
	im.fontStatus = map[string]*ReportFont{}
}

// run performs the stages after planning, writing into im.dir.
func (im *imp) run() error {
	im.init()
	im.planElements()
	for _, d := range []string{"spreads", "images", "import"} {
		if err := os.MkdirAll(filepath.Join(im.dir, d), 0o755); err != nil {
			return err
		}
	}

	// Photos, masks, cliparts: original bytes.
	if err := im.copyPhotos(); err != nil {
		return err
	}

	// Cached renders and thumbnails.
	var jobs []bitmapJob
	for _, p := range im.spreads {
		if th := p.sp.Sheet.Thumbnail; !th.Empty() {
			out := new(string)
			jobs = append(jobs, bitmapJob{id: p.sp.ID, bm: th, rel: "import/thumbs/" + p.id, out: out})
		}
		for _, ep := range p.els {
			if bm := ep.el.Layer.Bitmap; !bm.Empty() {
				jobs = append(jobs, bitmapJob{id: ep.el.ID, bm: bm, rel: "import/baked/" + ep.id, out: new(string)})
			}
		}
	}
	if err := im.extractBitmaps(jobs); err != nil {
		return err
	}
	for _, j := range jobs {
		if strings.HasPrefix(j.rel, "import/thumbs/") {
			im.thumbs[j.id] = *j.out
		} else {
			im.baked[j.id] = *j.out
		}
	}

	// Fonts.
	if err := im.resolveFonts(); err != nil {
		return err
	}

	// YAML.
	im.progress(StageWriting, 0, 4)
	for _, p := range im.spreads {
		if err := im.canceled(); err != nil {
			return err
		}
		if err := im.writeSpread(p); err != nil {
			return err
		}
	}
	if err := im.writeBook(); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(im.dir, ".gitignore"), []byte(".cache/\nexports/\n"), 0o644); err != nil {
		return err
	}
	im.progress(StageWriting, 1, 4)
	if err := im.writeObjects(); err != nil {
		return err
	}
	im.progress(StageWriting, 2, 4)
	im.buildReport()
	// Check the new project like `pliego check` does.
	if a, err := project.Analyze(im.dir, filepath.Base(im.dir), im.opt.Resolver); err == nil {
		for _, pr := range a.Problems {
			switch pr.Level {
			case model.LevelError:
				im.rep.Check.Errors++
				im.rep.Warnings = append(im.rep.Warnings, "check: "+pr.File+": "+pr.Message)
				im.rep.Check.Items = append(im.rep.Check.Items, ReportCheckItem{Level: pr.Level, Spread: pr.Spread, Element: pr.Element, Message: pr.Message})
			case model.LevelWarning:
				im.rep.Check.Warnings++
				im.rep.Check.Items = append(im.rep.Check.Items, ReportCheckItem{Level: pr.Level, Spread: pr.Spread, Element: pr.Element, Message: pr.Message})
			default:
				im.rep.Check.Notes++
			}
		}
	} else {
		im.rep.Warnings = append(im.rep.Warnings, "the new project could not be checked: "+err.Error())
	}
	im.progress(StageWriting, 3, 4)
	return im.writeReport()
}

// writeSpread writes spreads/<id>.yaml.
func (im *imp) writeSpread(p *spreadPlan) error {
	root := ymap()
	head := p.label
	switch p.typ {
	case model.TypeCover:
		if im.coverLayout == "wrap" {
			head = fmt.Sprintf("Cover: back %s + spine %s + front %s mm", fmtNum(im.u.mm(float64(im.coverW)), 3),
				fmtNum(im.u.mm(float64(im.spinePx)), 3), fmtNum(im.u.mm(float64(im.coverW)), 3))
		}
	case model.TypePages:
		pw := fmtNum(im.u.mm(float64(im.pageW)), 3)
		head = fmt.Sprintf("%s. Left page x 0..%s, right page x %s..%s, fold at %s.", p.label, pw, pw,
			fmtNum(2*im.u.mm(float64(im.pageW)), 3), pw)
	}
	root.HeadComment = head + "\nImported from FotoLibro (sheet " + fmt.Sprint(p.sp.ID) + ")."
	yset(root, "type", ystr(p.typ))
	if bg := ColorRGB(p.sp.Sheet.AlphaColor); bg != "#ffffff" {
		yset(root, "background", yquoted(bg))
	}
	if len(p.els) > 0 {
		els := yseq()
		for _, ep := range p.els {
			ep.node = im.buildElement(ep)
			yappend(els, ep.node)
		}
		yset(root, "elements", els)
	}
	link := yflowMap()
	yset(link, "id", yint(int64(p.sp.ID)))
	yset(link, "class", ystr("Sheet"))
	yset(link, "v", yint(int64(p.sp.Object.Version())))
	yset(root, "x-pha", link)
	return im.writeYAML("spreads/"+p.id+".yaml", root)
}

func (im *imp) writeYAML(rel string, root *yaml.Node) error {
	data, err := yamlio.Encode(root)
	if err != nil {
		return err
	}
	_, err = yamlio.WriteAtomic(filepath.Join(im.dir, filepath.FromSlash(rel)), data)
	return err
}

// spine returns the book.yaml spine node and a description for the report.
func (im *imp) spine() (*yaml.Node, string) {
	k := im.u.mm(1)
	actual := ymm(im.u.mm(float64(im.spinePx)))
	if im.product == nil || len(im.product.Backsizes) == 0 {
		return actual, "fixed (no spine table for this product)"
	}
	r, ok := SpineFromBacksizes(im.product.Backsizes, im.pageCount(), int(im.spinePx))
	if !ok || !r.MatchesActual {
		return actual, "fixed (the product's spine table does not match this book)"
	}
	if r.Linear {
		m := yflowMap()
		yset(m, "base", ymm(r.BasePx*k))
		yset(m, "per_page", ynum(r.PerPagePx*k, 4))
		return m, fmt.Sprintf("%s mm + %s mm per page (from %s)", fmtNum(r.BasePx*k, 3), fmtNum(r.PerPagePx*k, 4), im.product.From)
	}
	t := yflowMap()
	pages := sortedInts(r.Table)
	for _, n := range pages {
		yset(t, fmt.Sprint(n), ymm(float64(r.Table[n])*k))
	}
	m := yflowMap()
	yset(m, "table", t)
	return m, "table by page count (from " + im.product.From + ")"
}

func sortedInts(m map[int]int) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// writeBook writes book.yaml.
func (im *imp) writeBook() error {
	al := im.book.Album
	root := ymap()
	root.HeadComment = "Pliego photobook. Lengths in millimetres. Hand edits are welcome; run `pliego check .` afterwards.\n" +
		"Imported from the FotoLibro book " + im.opt.SourceName + " (details in import/report.yaml)."
	yset(root, "pliego", yquoted(model.FormatVersion))
	yset(root, "title", ystr(im.opt.Title))
	prod := ymap()
	if im.product != nil && im.product.FullName() != "" {
		yset(prod, "name", ystr(im.product.FullName()))
	}
	if al.NumberOfPagesMax > 0 {
		pc := yflowMap()
		yset(pc, "min", yint(int64(al.NumberOfPagesMin)))
		yset(pc, "max", yint(int64(al.NumberOfPagesMax)))
		step := al.NumberOfPagesMul
		if step <= 0 {
			step = 2
		}
		yset(pc, "step", yint(int64(step)))
		yset(prod, "page_count", pc)
	}
	if len(prod.Content) > 0 {
		yset(root, "product", prod)
	}
	page := ymap()
	yset(page, "width", ymm(im.u.mm(float64(im.pageW))))
	yset(page, "height", ymm(im.u.mm(float64(im.pageH))))
	if b := im.u.mm(float64(im.pageBleed)); b != 3 {
		yset(page, "bleed", ymm(b))
	}
	if im.hasPageSafe {
		if s := im.u.mm(float64(im.pageSafe)); s != 10 {
			yset(page, "safe", ymm(s))
		}
	}
	yset(root, "page", page)
	var spineDesc string
	if im.cover {
		c := ymap()
		if im.coverLayout != "wrap" {
			yset(c, "layout", ystr(im.coverLayout))
		}
		yset(c, "width", ymm(im.u.mm(float64(im.coverW))))
		yset(c, "height", ymm(im.u.mm(float64(im.coverH))))
		if b := im.u.mm(float64(im.coverBleed)); b != 6 {
			yset(c, "bleed", ymm(b))
		}
		if im.hasCoverSafe {
			if s := im.u.mm(float64(im.coverSafe)); s != 10 {
				yset(c, "safe", ymm(s))
			}
		}
		if im.coverLayout == "wrap" {
			var sp *yaml.Node
			sp, spineDesc = im.spine()
			yset(c, "spine", sp)
		}
		yset(root, "cover", c)
	} else {
		yset(root, "cover", ystr("none"))
	}
	if !im.endFront || !im.endBack {
		e := yflowMap()
		yset(e, "front", ybool(im.endFront))
		yset(e, "back", ybool(im.endBack))
		yset(root, "endpapers", e)
	}
	list := yseq()
	for _, p := range im.spreads {
		n := ystr(p.id)
		if p.typ == model.TypePages {
			ycomment(n, strings.ToLower(p.label[:1])+p.label[1:])
		}
		yappend(list, n)
	}
	yset(root, "spreads", list)
	for _, p := range im.spreads {
		for _, pr := range p.sp.Pages {
			if pr.Page != nil && pr.Page.PageNumberPosition != 0 {
				im.warnf("Page numbers are switched on in FotoLibro (position %d, format %q), but their style is not understood yet; they were not imported. Turn them on in Pliego if you want them.",
					pr.Page.PageNumberPosition, pr.Page.PageNumberFormat)
				goto donePN
			}
		}
	}
donePN:
	x := yflowMap()
	yset(x, "product_id", yint(int64(al.ID)))
	yset(x, "cover_id", yint(int64(al.CoverID)))
	yset(x, "release", ystr(im.opt.Release.String()))
	yset(x, "release_limit", yint(int64(im.f.ReleaseLimit(im.opt.Release))))
	yset(x, "source", ystr(im.opt.SourceName))
	yset(x, "source_sha256", ystr(im.sourceSHA))
	yset(root, "x-pha", x)
	im.spineDesc = spineDesc
	return im.writeYAML("book.yaml", root)
}

// buildReport assembles the report from everything that was decided.
func (im *imp) buildReport() {
	f := im.f
	r := &Report{PliegoImport: 1, Title: im.opt.Title}
	r.Source = ReportSource{Name: im.opt.SourceName, Path: im.opt.SourcePath, Bytes: f.Size, SHA256: im.sourceSHA}
	r.Imported = im.opt.Now().UTC().Format(time.RFC3339)
	r.Importer = ReportImporter{Version: Version, SpecRev: SpecRev}
	layout := "packed"
	if f.Paged {
		layout = "paged"
	}
	r.Container = ReportContainer{Magic: pha.Magic, FileVersion: f.FileVersion, Unk0C: f.Unk0C, Unk10: f.Unk10,
		Layout: layout, Records: len(f.Records), MaxRelease: f.MaxRelease, Problems: f.Problems}
	r.Release = ReportRelease{Mode: im.opt.Release.String(), Limit: f.ReleaseLimit(im.opt.Release), View: f.ViewLabel(im.opt.Release)}
	al := im.book.Album
	r.Product = ReportProduct{ID: int(al.ID), CoverID: int(al.CoverID), From: "file", Spine: im.spineDesc}
	if im.product != nil {
		r.Product.Name, r.Product.From = im.product.FullName(), im.product.From
	}
	if im.productWarn != "" {
		im.warnings = append(im.warnings, im.productWarn)
	}
	r.Summary.Spreads, r.Summary.Pages = len(im.spreads), im.pageCount()
	for _, p := range im.spreads {
		r.Spreads = append(r.Spreads, ReportSpread{ID: p.id, Type: p.typ, Label: p.label, Pha: p.sp.ID,
			Elements: len(p.els), Thumb: im.thumbs[p.sp.ID]})
		for _, ep := range p.els {
			r.Elements = append(r.Elements, ReportElement{Spread: p.id, Element: ep.id, Pha: ep.el.ID,
				Class: ep.el.Class.String(), Type: ep.typ, Result: ep.result, Reason: ep.reason, Notes: ep.notes})
		}
	}
	files := func(table map[uint32]*fileOut) []ReportFile {
		seen := map[*fileOut]bool{}
		var out []ReportFile
		// Deterministic order: by first use.
		for _, p := range im.spreads {
			for _, ep := range p.els {
				for id, fo := range table {
					_ = id
					if seen[fo] || len(fo.UsedBy) == 0 || fo.UsedBy[0] != p.id+"/"+ep.id {
						continue
					}
					seen[fo] = true
					out = append(out, ReportFile{File: fo.Rel, Pha: fo.Objects, Original: fo.Original, Bytes: fo.Bytes,
						SHA256: fo.SHA256, Identical: fo.Identical, UsedBy: fo.UsedBy})
				}
			}
		}
		return out
	}
	r.Photos, r.Masks, r.Cliparts = files(im.images), files(im.masks), files(im.clips)
	if r.Photos == nil {
		r.Photos = []ReportFile{}
	}
	for _, fam := range im.fontOrder {
		r.Fonts = append(r.Fonts, *im.fontStatus[fam])
	}
	if r.Fonts == nil {
		r.Fonts = []ReportFont{}
	}
	if r.Elements == nil {
		r.Elements = []ReportElement{}
	}
	// What else was not imported.
	r.Dropped = append(r.Dropped, im.dropped...)
	free, tomb, other := 0, 0, 0
	view := im.book.View
	for i := range f.Records {
		rec := &f.Records[i]
		switch {
		case rec.IsFree():
			free++
		case rec.IsTombstone():
			tomb++
		default:
			if o := view.Get(rec.ID); o == nil || o.Record != rec {
				other++
			}
		}
	}
	if other > 0 {
		r.Dropped = append(r.Dropped, ReportDropped{What: "older or newer copies of objects (edit history)", Count: other,
			Reason: "only the release FotoLibro shows (" + f.ViewLabel(im.opt.Release) + ") is imported"})
	}
	if tomb > 0 {
		r.Dropped = append(r.Dropped, ReportDropped{What: "deletion markers", Count: tomb, Reason: "objects deleted in FotoLibro"})
	}
	if free > 0 {
		r.Dropped = append(r.Dropped, ReportDropped{What: "free space in the file", Count: free, Reason: "stale data FotoLibro no longer uses"})
	}
	if n := len(im.book.Unreferenced); n > 0 {
		var ids []string
		for _, o := range im.book.Unreferenced {
			ids = append(ids, fmt.Sprintf("%d (%s)", o.ID(), o.Class()))
		}
		r.Dropped = append(r.Dropped, ReportDropped{What: "objects no spread uses: " + strings.Join(ids, ", "), Count: n,
			Reason: "not part of the book; their fields are kept in import/pha-objects.yaml"})
	}
	if r.Dropped == nil {
		r.Dropped = []ReportDropped{}
	}
	r.Warnings = append(r.Warnings, im.warnings...)
	r.summarize()
	im.rep = r
}
