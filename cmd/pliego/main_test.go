package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const projects = "../../testdata/projects"

func runCmd(args ...string) (code int, stdout, stderr string) {
	var o, e bytes.Buffer
	code = run(args, &o, &e)
	return code, o.String(), e.String()
}

// `pliego check` exit codes (format §11): 0 = no errors (warnings and notes
// allowed), 1 = errors, 2 = cannot read / usage.
func TestCheckExitCodes(t *testing.T) {
	code, out, _ := runCmd("check", filepath.Join(projects, "broken-yaml"))
	if code != 1 {
		t.Errorf("broken-yaml: exit %d, want 1\n%s", code, out)
	}
	if !strings.Contains(out, "book.yaml:4: error: YAML error:") {
		t.Errorf("broken-yaml output:\n%s", out)
	}

	code, out, _ = runCmd("check", filepath.Join(projects, "sample-20x15"))
	if code != 0 {
		t.Errorf("sample (warnings only): exit %d, want 0\n%s", code, out)
	}
	if !strings.Contains(out, "0 errors") || !strings.Contains(out, "warning") || !strings.Contains(out, ": info: ") {
		t.Errorf("sample output:\n%s", out)
	}

	// --quiet hides notes, before or after the folder; the alias validate works.
	for _, args := range [][]string{
		{"check", "--quiet", filepath.Join(projects, "sample-20x15")},
		{"validate", filepath.Join(projects, "sample-20x15"), "--quiet"},
	} {
		code, out, _ = runCmd(args...)
		if code != 0 || strings.Contains(out, ": info: ") {
			t.Errorf("%v: exit %d\n%s", args, code, out)
		}
	}
	if code, _, _ := runCmd("check", "--quiet", filepath.Join(projects, "broken-yaml")); code != 1 {
		t.Errorf("broken-yaml --quiet: exit %d, want 1", code)
	}

	// A spread with a YAML error and a listed spread with no file are errors too.
	dir := t.TempDir()
	write := func(name, body string) {
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("book.yaml", "pliego: \"1.0\"\npage: {width: 200, height: 150}\nendpapers: {front: false, back: false}\nspreads: [s01, s02]\n")
	write("spreads/s01.yaml", "type: pages\nelements: [\n")
	code, out, _ = runCmd("check", dir)
	if code != 1 || !strings.Contains(out, "spreads/s01.yaml:") || !strings.Contains(out, "spreads/s02.yaml does not exist") {
		t.Errorf("spread errors: exit %d\n%s", code, out)
	}
	write("spreads/s01.yaml", "type: pages\n")
	write("spreads/s02.yaml", "type: pages\n")
	if code, out, _ = runCmd("check", dir); code != 0 {
		t.Errorf("fixed project: exit %d\n%s", code, out)
	}

	// Cannot read / usage.
	if code, _, errOut := runCmd("check", t.TempDir()); code != 2 || !strings.Contains(errOut, "no book.yaml") {
		t.Errorf("not a project: exit %d %q", code, errOut)
	}
	if code, _, _ := runCmd("check"); code != 2 {
		t.Errorf("no folder: exit %d", code)
	}
	if code, _, _ := runCmd("check", "a", "b"); code != 2 {
		t.Errorf("two folders: exit %d", code)
	}
	if code, _, _ := runCmd("check", "--nope", dir); code != 2 {
		t.Errorf("unknown flag: exit %d", code)
	}
}

func TestVersionAndHelp(t *testing.T) {
	if code, out, _ := runCmd("version"); code != 0 || !strings.HasPrefix(out, "pliego ") {
		t.Errorf("version: %d %q", code, out)
	}
	if code, out, _ := runCmd("help"); code != 0 || !strings.Contains(out, "pliego check PROJECT_DIR") {
		t.Errorf("help: %d", code)
	}
}

func TestServeArgumentErrors(t *testing.T) {
	cases := [][]string{
		{"--listen", "0.0.0.0:0"},                         // desktop mode never listens publicly
		{"serve", "--listen", "0.0.0.0:0", "--root", "."}, // server mode without a token
		{"serve", "--server"},                             // server mode needs --root
		{"--listen", "nonsense"},
		{filepath.Join(projects, "nope")},
		{"a", "b"},
	}
	for _, args := range cases {
		if code, _, _ := runCmd(args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	short := filepath.Join(t.TempDir(), "token")
	os.WriteFile(short, []byte("short\n"), 0o600)
	if code, _, errOut := runCmd("serve", "--token-file", short, "--root", projects, "--listen", "127.0.0.1:0"); code != 2 ||
		!strings.Contains(errOut, "shorter than 16") {
		t.Errorf("short token: exit %d %q", code, errOut)
	}
}

// A "projects" folder above the executable is adopted only with a
// .pliego-root marker (verifier F10); one next to it always is.
func TestRootNear(t *testing.T) {
	top := t.TempDir()
	bin := filepath.Join(top, "app", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	up := filepath.Join(top, "projects")
	os.Mkdir(up, 0o755)
	if got := rootNear(bin); got != "" {
		t.Fatalf("unmarked %s adopted", got)
	}
	os.WriteFile(filepath.Join(up, RootMarker), nil, 0o644)
	if got := rootNear(bin); got != up {
		t.Fatalf("marked root: %q", got)
	}
	next := filepath.Join(bin, "projects")
	os.Mkdir(next, 0o755)
	if got := rootNear(bin); got != next {
		t.Fatalf("folder next to the exe: %q", got)
	}
}

// The GUI build's failure message box shows the last line written.
func TestLastLine(t *testing.T) {
	var b bytes.Buffer
	l := &lastLine{w: &b}
	l.Write([]byte("Pliego 0.1\n"))
	l.Write([]byte("pliego: cannot open projects root X: denied\n\n"))
	if l.last != "pliego: cannot open projects root X: denied" || !strings.Contains(b.String(), "Pliego 0.1") {
		t.Fatalf("%q", l.last)
	}
}

// --window and --browser parse; --browser wins over the desktop build's default.
func TestWindowFlags(t *testing.T) {
	o, _, err := parseServe("pliego", []string{"--window", "--browser"}, &bytes.Buffer{})
	if err != nil || !o.window || !o.browser {
		t.Fatalf("%+v %v", o, err)
	}
}
