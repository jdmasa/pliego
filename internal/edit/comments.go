package edit

import (
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"pliego/internal/model"
	"pliego/internal/yamlio"
)

// Derived position comments (editor.md §4.7, ADR-003): refreshed when their
// file is written.

var (
	bookPagesComment = regexp.MustCompile(`^#\s*pages \d+-\d+$`)
	spreadHeadPages  = regexp.MustCompile(`^# Pages \d+-\d+\. Left page x 0\.\.[0-9.]+, right page x [0-9.]+\.\.[0-9.]+, fold at [0-9.]+\.$`)
	spreadHeadCover  = regexp.MustCompile(`^# Cover: back [0-9.]+ \+ spine [0-9.]+ \+ front [0-9.]+ mm$`)
)

func short(f float64) string { return yamlio.FmtNum(f, 3) }

// pagesHead is the head comment line of a pages spread.
func pagesHead(first int, pw float64) string {
	return fmt.Sprintf("# Pages %d-%d. Left page x 0..%s, right page x %s..%s, fold at %s.",
		first, first+1, short(pw), short(pw), short(2*pw), short(pw))
}

// coverHead is the head comment line of a wrap cover.
func coverHead(cw, spine float64) string {
	return fmt.Sprintf("# Cover: back %s + spine %s + front %s mm", short(cw), short(spine), short(cw))
}

// refreshSpreadHead regenerates the first head comment line of a spread file
// when it is the app's position line. want is the line for the spread's
// current place ("" = leave it).
func refreshSpreadHead(root *yaml.Node, want string) {
	if want == "" {
		return
	}
	// The parser keeps a top comment on the root, or on the first key when no
	// blank line separates them.
	targets := []*yaml.Node{root}
	if len(root.Content) > 0 {
		targets = append(targets, root.Content[0])
	}
	for _, n := range targets {
		if n.HeadComment == "" {
			continue
		}
		lines := strings.Split(n.HeadComment, "\n")
		first := strings.TrimRight(lines[0], " \t\r")
		if spreadHeadPages.MatchString(first) || spreadHeadCover.MatchString(first) {
			lines[0] = want
			n.HeadComment = strings.Join(lines, "\n")
		}
		return
	}
}

// spreadHeadFor returns the position line for a spread entry of a loaded
// project ("" when none applies).
func spreadHeadFor(p *model.Project, sid string) string {
	e := p.Entry(sid)
	if e == nil || p.Book == nil {
		return ""
	}
	switch e.Type {
	case model.TypePages:
		if e.Listed && e.FirstPage > 0 {
			return pagesHead(e.FirstPage, p.Book.Page.Width)
		}
	case model.TypeCover:
		if p.Book.Cover != nil && p.Book.Cover.Layout == "wrap" && p.Layout.Spine != nil {
			return coverHead(p.Book.Cover.Width, *p.Layout.Spine)
		}
	}
	return ""
}

// refreshBookComments sets "# pages a-b" on the spreads: items of book.yaml
// for every pages spread in order (types: id → spread type), leaving other
// comments alone.
func refreshBookComments(root *yaml.Node, types map[string]string, first int) {
	seq := yamlio.Get(root, "spreads")
	if seq == nil || seq.Kind != yaml.SequenceNode {
		return
	}
	page := first
	for _, it := range seq.Content {
		if it.Kind != yaml.ScalarNode {
			continue
		}
		t := types[it.Value]
		if t == "" {
			t = model.ImpliedType(it.Value)
		}
		c := strings.TrimSpace(it.LineComment)
		if t != model.TypePages {
			if bookPagesComment.MatchString(c) {
				it.LineComment = ""
			}
			continue
		}
		if c == "" || bookPagesComment.MatchString(c) {
			it.LineComment = fmt.Sprintf("# pages %d-%d", page, page+1)
		}
		page += 2
	}
}
