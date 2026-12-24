package edit

import (
	"gopkg.in/yaml.v3"

	"pliego/internal/yamlio"
)

// Applying edits to the parsed node tree (editor.md §4.5): every key group
// whose canonical value is unchanged keeps its nodes (and so its exact text
// and comments); a changed group gets new canonical pairs at the place of its
// first existing key; a missing group is inserted before the first existing
// key that follows it in canonical order.

type applier struct {
	c          *compactor
	idsWritten []string
}

// rankFunc orders YAML keys canonically; unknown keys come after all known.
type rankFunc func(key string) int

func rankOf(order []string) rankFunc {
	idx := map[string]int{}
	for i, k := range order {
		idx[k] = i
	}
	return func(k string) int {
		if i, ok := idx[k]; ok {
			return i
		}
		return 1 << 20
	}
}

// replaceGroup replaces the pairs of the YAML keys `keys` in mapping m with
// pairs, keeping key nodes and value comments where the key stays.
func replaceGroup(m *yaml.Node, keys []string, pairs []pair, rank rankFunc) bool {
	inGroup := map[string]bool{}
	for _, k := range keys {
		inGroup[k] = true
	}
	oldKey := map[string]*yaml.Node{}
	oldVal := map[string]*yaml.Node{}
	first := -1
	var kept []*yaml.Node
	for i := 0; i+1 < len(m.Content); i += 2 {
		k := m.Content[i]
		if inGroup[k.Value] {
			if first < 0 {
				first = len(kept)
			}
			oldKey[k.Value], oldVal[k.Value] = k, m.Content[i+1]
			continue
		}
		kept = append(kept, k, m.Content[i+1])
	}
	if first < 0 && len(pairs) == 0 {
		return false
	}
	var ins []*yaml.Node
	for _, p := range pairs {
		kn := oldKey[p.key]
		if kn == nil {
			kn = &yaml.Node{Kind: yaml.ScalarNode, Value: p.key}
		}
		v := p.val
		if ov := oldVal[p.key]; ov != nil {
			carry(ov, v)
		}
		ins = append(ins, kn, v)
	}
	pos := first
	if pos < 0 {
		pos = len(kept)
		r := rank(keys[0])
		for i := 0; i+1 < len(kept); i += 2 {
			if rank(kept[i].Value) > r {
				pos = i
				break
			}
		}
	}
	out := make([]*yaml.Node, 0, len(kept)+len(ins))
	out = append(out, kept[:pos]...)
	out = append(out, ins...)
	out = append(out, kept[pos:]...)
	m.Content = out
	return true
}

// carry gives a replacement value the comments and the flow/block style of
// the value it replaces.
func carry(old, nw *yaml.Node) {
	if nw.LineComment == "" {
		nw.LineComment = old.LineComment
	}
	if nw.HeadComment == "" {
		nw.HeadComment = old.HeadComment
	}
	if nw.FootComment == "" {
		nw.FootComment = old.FootComment
	}
	if (old.Kind == yaml.MappingNode || old.Kind == yaml.SequenceNode) && old.Kind == nw.Kind {
		nw.Style = (nw.Style &^ yaml.FlowStyle) | (old.Style & yaml.FlowStyle)
	}
}

var spreadRootOrder = []string{"type", "id", "label", "background", "page_numbers", "elements"}

// applySpread edits root (the parsed spread file) from old to new.
func (a *applier) applySpread(root *yaml.Node, old, new *OMap) {
	rank := rankOf(spreadRootOrder)
	for _, k := range []string{"type", "label", "background", "page_numbers"} {
		if equal(get(old, k), get(new, k)) {
			continue
		}
		replaceGroup(root, []string{k}, a.c.spreadPairs(new, k), rank)
	}
	for _, k := range unionKeys(old, new) {
		if knownSpread[k] || equal(get(old, k), get(new, k)) && has(old, k) == has(new, k) {
			continue
		}
		replaceGroup(root, []string{k}, a.c.spreadPairs(new, k), rank)
	}
	a.applyElements(root, old, new, rank)
}

func unionKeys(a, b *OMap) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range []*OMap{b, a} {
		for _, k := range m.Keys() {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return out
}

// applyElements rebuilds the elements sequence in input order, reusing the
// item node of every element that existed.
func (a *applier) applyElements(root *yaml.Node, old, new *OMap, rank rankFunc) {
	seq := yamlio.Get(root, "elements")
	var items, others []*yaml.Node
	if seq != nil && seq.Kind == yaml.SequenceNode {
		for _, it := range seq.Content {
			if it.Kind == yaml.MappingNode {
				items = append(items, it)
			} else {
				others = append(others, it)
			}
		}
	}
	oldEls := getA(old, "elements")
	nodeOf := map[*OMap]*yaml.Node{}
	for i, x := range oldEls {
		if oe, ok := x.(*OMap); ok && i < len(items) {
			nodeOf[oe] = items[i]
		}
	}
	// Index the old elements as the input refers to them.
	oldIx := elementIndex(oldEls)
	newEls := getA(new, "elements")
	var noIDNew []*OMap
	var content []*yaml.Node
	usedNoID := 0
	for _, x := range newEls {
		ne, ok := x.(*OMap)
		if !ok {
			continue
		}
		var oe *OMap
		if id, ok := getS(ne, "id"); ok {
			oe = oldIx.byID[id]
		} else if usedNoID < len(oldIx.noID) {
			oe = oldIx.noID[usedNoID]
			usedNoID++
		} else {
			noIDNew = append(noIDNew, ne)
		}
		if node := nodeOf[oe]; oe != nil && node != nil {
			a.applyElement(node, oe, ne)
			content = append(content, node)
			continue
		}
		content = append(content, a.c.newElementNode(ne))
	}
	content = append(content, others...)
	if equal(oldEls, newEls) && seq != nil {
		// Same elements: only fix ids written (applyElement on each).
		for i, x := range oldEls {
			if oe, ok := x.(*OMap); ok && i < len(items) {
				a.fixID(items[i], oe)
			}
		}
		return
	}
	if len(content) == 0 {
		replaceGroup(root, []string{"elements"}, nil, rank)
		return
	}
	if seq == nil || seq.Kind != yaml.SequenceNode {
		ns := yamlio.Seq()
		ns.Content = content
		replaceGroup(root, []string{"elements"}, []pair{{"elements", ns}}, rank)
		return
	}
	seq.Content = content
}

// fixID writes the normalized id of an item that had no valid id on disk.
func (a *applier) fixID(node *yaml.Node, ne *OMap) {
	id, ok := getS(ne, "id")
	if !ok {
		return
	}
	cur := yamlio.Get(node, "id")
	if cur != nil && cur.Kind == yaml.ScalarNode && cur.Value == id {
		return
	}
	typ, _ := getS(ne, "type")
	replaceGroup(node, []string{"id"}, []pair{{"id", yamlio.Str(id)}}, rankOf(elementKeyOrder(typ)))
	a.idsWritten = append(a.idsWritten, id)
}

// applyElement edits one reused item node from oe to ne.
func (a *applier) applyElement(node *yaml.Node, oe, ne *OMap) {
	typ, _ := getS(ne, "type")
	if !isCore(typ) {
		rank := rankOf(elementKeyOrder(""))
		for _, k := range unionKeys(oe, ne) {
			if extEditable[k] && !(equal(get(oe, k), get(ne, k)) && has(oe, k) == has(ne, k)) {
				replaceGroup(node, []string{k}, extPairs(ne, k), rank)
			}
		}
		a.fixID(node, ne)
		return
	}
	rank := rankOf(elementKeyOrder(typ))
	for _, g := range elementGroups(typ) {
		if g == "id" || equal(get(oe, g), get(ne, g)) {
			continue
		}
		replaceGroup(node, groupYAMLKeys(g), a.c.elementPairs(ne, typ, g), rank)
	}
	known := knownElement(typ)
	for _, k := range unionKeys(oe, ne) {
		if known[k] || (equal(get(oe, k), get(ne, k)) && has(oe, k) == has(ne, k)) {
			continue
		}
		var pairs []pair
		if v, ok := ne.Get(k); ok {
			pairs = []pair{{k, generic(v)}}
		}
		replaceGroup(node, []string{k}, pairs, rank)
	}
	a.fixID(node, ne)
}

// ------------------------------------------------------------------ book

var bookOrder = []string{"pliego", "requires", "title", "language", "product", "page", "cover", "endpapers", "spreads", "page_numbers", "defaults", "export"}

// applyBook edits book.yaml's root from old to new (only the editable keys
// can differ, validateBook made sure).
func (a *applier) applyBook(root *yaml.Node, old, new *OMap, folderTitle string) {
	rank := rankOf(bookOrder)
	for _, k := range unionKeys(old, new) {
		if equal(get(old, k), get(new, k)) && has(old, k) == has(new, k) {
			continue
		}
		replaceGroup(root, []string{k}, a.c.bookPairs(new, k, folderTitle), rank)
	}
}

// bookPairs compacts one book key (format §4 defaults omitted).
func (c *compactor) bookPairs(b *OMap, key, folderTitle string) []pair {
	v, ok := b.Get(key)
	if !ok {
		return nil
	}
	one := func(n *yaml.Node) []pair { return []pair{{key, n}} }
	switch key {
	case "title":
		s, _ := v.(string)
		return one(yamlio.Str(s))
	case "language":
		if s, _ := v.(string); s != "en" {
			return one(yamlio.Str(s))
		}
		return nil
	case "product":
		p, _ := v.(*OMap)
		if p == nil {
			return nil
		}
		m := yamlio.Map()
		if s, ok := getS(p, "name"); ok {
			yamlio.Set(m, "name", yamlio.Str(s))
		}
		if pc := getM(p, "page_count"); pc != nil {
			fm := yamlio.FlowMap()
			for _, k := range []string{"min", "max"} {
				if f, ok := num(get(pc, k)); ok {
					yamlio.Set(fm, k, yamlio.Int(int64(f)))
				}
			}
			if f, ok := num(get(pc, "step")); ok && f != 2 {
				yamlio.Set(fm, "step", yamlio.Int(int64(f)))
			}
			addExtra(fm, pc, set("min", "max", "step"))
			if len(fm.Content) > 0 {
				yamlio.Set(m, "page_count", fm)
			}
		}
		addExtra(m, p, set("name", "page_count"))
		if len(m.Content) == 0 {
			return nil
		}
		return one(m)
	case "page_numbers":
		p, _ := v.(*OMap)
		if p == nil {
			return nil
		}
		m := yamlio.FlowMap()
		st, _ := getS(p, "style")
		yamlio.Set(m, "style", yamlio.Str(st))
		if s, _ := getS(p, "format"); s != "%1" {
			yamlio.Set(m, "format", yamlio.Quoted(s))
		}
		if s, _ := getS(p, "position"); s != "bottom-outside" {
			yamlio.Set(m, "position", yamlio.Str(s))
		}
		if f := getF(p, "offset"); f != 6 {
			yamlio.Set(m, "offset", yamlio.MM(f))
		}
		if f := getF(p, "first"); f != 1 {
			yamlio.Set(m, "first", yamlio.Int(int64(f)))
		}
		if s, _ := getS(p, "font"); s != c.font {
			yamlio.Set(m, "font", yamlio.Str(s))
		}
		if f := getF(p, "size"); f != 9 {
			yamlio.Set(m, "size", yamlio.Num(f, 2))
		}
		if s, _ := getS(p, "color"); s != c.color {
			yamlio.Set(m, "color", colourNode(s))
		}
		addExtra(m, p, set("style", "format", "position", "offset", "first", "font", "size", "color"))
		return one(m)
	case "defaults":
		d, _ := v.(*OMap)
		if d == nil {
			return nil
		}
		m := yamlio.Map()
		if s, _ := getS(d, "font"); s != "Arial" {
			yamlio.Set(m, "font", yamlio.Str(s))
		}
		if f := getF(d, "size"); f != 12 {
			yamlio.Set(m, "size", yamlio.Num(f, 2))
		}
		if s, _ := getS(d, "color"); s != "#000000ff" {
			yamlio.Set(m, "color", colourNode(s))
		}
		if s, _ := getS(d, "background"); s != "#ffffffff" {
			yamlio.Set(m, "background", colourNode(s))
		}
		addExtra(m, d, set("font", "size", "color", "background"))
		if len(m.Content) == 0 {
			return nil
		}
		return one(m)
	case "export":
		e, _ := v.(*OMap)
		if e == nil {
			return nil
		}
		m := yamlio.Map()
		if s, _ := getS(e, "format"); s != "tiff" {
			yamlio.Set(m, "format", yamlio.Str(s))
		}
		if f := getF(e, "dpi"); f != 300 {
			yamlio.Set(m, "dpi", yamlio.Num(f, 3))
		}
		if !getB(e, "bleed") {
			yamlio.Set(m, "bleed", yamlio.Bool(false))
		}
		if s, _ := getS(e, "single_pages"); s != "spread" {
			yamlio.Set(m, "single_pages", yamlio.Str(s))
		}
		if f := getF(e, "jpeg_quality"); f != 100 {
			yamlio.Set(m, "jpeg_quality", yamlio.Int(int64(f)))
		}
		addExtra(m, e, set("format", "dpi", "bleed", "single_pages", "jpeg_quality"))
		if len(m.Content) == 0 {
			return nil
		}
		return one(m)
	}
	return one(generic(v))
}
