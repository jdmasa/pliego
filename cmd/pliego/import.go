package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"pliego/internal/fonts"
	"pliego/internal/importer"
	"pliego/internal/pha"
	"pliego/internal/project"
)

const importUsage = `usage: pliego import [--release current|max|base|N] [--force] [--title TITLE] [--root DIR] [--quiet] FILE.PhA [OUT_DIR]

Imports a FotoLibro book into a new Pliego project folder.
OUT_DIR defaults to <projects root>/<file name>; the projects root is --root,
else $PLIEGO_ROOT, else a "projects" folder next to pliego.exe (or one or two
levels up when it holds a .pliego-root file), else <home>/Pliego. An existing OUT_DIR is only replaced with --force.
The same import is available in the web UI ("Import FotoLibro book").
`

// runImport implements `pliego import`.
func runImport(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("import", flag.ContinueOnError)
	fl.SetOutput(stderr)
	fl.Usage = func() { fmt.Fprint(stderr, importUsage) }
	release := fl.String("release", "current", "release view: current, max, base or a number")
	force := fl.Bool("force", false, "replace OUT_DIR if it exists")
	title := fl.String("title", "", "book title (default: the file name)")
	root := fl.String("root", "", "projects root for the default OUT_DIR")
	quiet := fl.Bool("quiet", false, "no progress output")
	var pos []string
	for {
		if err := fl.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if fl.NArg() == 0 {
			break
		}
		pos, args = append(pos, fl.Arg(0)), fl.Args()[1:]
	}
	if len(pos) < 1 || len(pos) > 2 {
		fmt.Fprint(stderr, importUsage)
		return 2
	}
	rel, err := pha.ParseRelease(*release)
	if err != nil {
		fmt.Fprintf(stderr, "pliego import: %v\n", err)
		return 2
	}
	src, err := filepath.Abs(pos[0])
	if err != nil {
		fmt.Fprintln(stderr, "pliego import:", err)
		return 2
	}
	t := *title
	if t == "" {
		t = importer.TitleFromFile(src)
	}
	var dest string
	if len(pos) == 2 {
		dest = pos[1]
		// The project list only shows folders that are valid project ids.
		if base := filepath.Base(filepath.Clean(dest)); !project.ValidPID(base) {
			fmt.Fprintf(stderr, "pliego import: \"%s\" cannot be used as a project folder name (Pliego would not list it); try \"%s\"\n", base, importer.FolderName(base))
			return 2
		}
	} else {
		r := *root
		if r == "" {
			r = defaultRoot()
		}
		dest = filepath.Join(r, importer.FolderName(t))
	}

	idx := fonts.NewIndex(fonts.LocalDirs(), fonts.DefaultCacheFile())
	idx.Start()
	lookup := func(family string) []fonts.FaceRef {
		idx.Wait(2 * time.Minute)
		return idx.Lookup(family)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	last := importer.Stage("")
	opt := importer.Options{
		Release: rel, Title: t, SourcePath: src, Replace: *force, Fonts: lookup,
		Resolver: &fonts.Resolver{Local: idx, Wait: 2 * time.Minute},
		Progress: func(s importer.Stage, done, total int) {
			if *quiet || s == last {
				return
			}
			last = s
			fmt.Fprintf(stderr, "  %s…\n", s)
		},
	}
	if !*quiet {
		fmt.Fprintf(stderr, "Importing %s into %s\n", src, dest)
	}
	res, err := importer.Import(ctx, src, dest, opt)
	if err != nil {
		fmt.Fprintf(stderr, "pliego import: %v\n", err)
		if importer.ErrorCode(err) == importer.CodeExists {
			fmt.Fprintln(stderr, "Use --force to replace it, or give another OUT_DIR.")
		}
		return 1
	}
	fmt.Fprint(stdout, res.Report.Text())
	fmt.Fprintf(stdout, "\nProject folder: %s\n", res.Dir)
	if res.Leftover != "" {
		fmt.Fprintf(stderr, "Note: the replaced project could not be deleted completely (a file in it is open in another program). The hidden folder %s will be removed by the next import.\n", res.Leftover)
	}
	if res.Report.Check.Errors > 0 {
		return 1
	}
	return 0
}

// RootMarker marks a "projects" folder one or two levels above pliego.exe as
// a Pliego projects root.
const RootMarker = ".pliego-root"

// defaultRoot is the projects root when --root is not given: $PLIEGO_ROOT,
// else a "projects" folder next to the executable (a portable install), else
// a "projects" folder one or two levels up that contains a .pliego-root
// marker file (e.g. <workspace>\projects for
// bin\pliego.exe), else <home>/Pliego. Without the marker
// an unrelated folder such as C:\Users\X\projects is never adopted. The
// folder is not created here.
func defaultRoot() string {
	if r := os.Getenv("PLIEGO_ROOT"); r != "" {
		return r
	}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		if r := rootNear(filepath.Dir(exe)); r != "" {
			return r
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "Pliego"
	}
	return filepath.Join(home, "Pliego")
}

// rootNear finds the projects root for an executable in dir (see defaultRoot).
func rootNear(dir string) string {
	for i := 0; i < 3; i++ {
		cand := filepath.Join(dir, "projects")
		if st, err := os.Stat(cand); err == nil && st.IsDir() {
			if i == 0 {
				return cand
			}
			if _, err := os.Stat(filepath.Join(cand, RootMarker)); err == nil {
				return cand
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}
