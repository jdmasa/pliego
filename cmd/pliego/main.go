// Command pliego is the Pliego photobook editor: a local web server with an
// embedded UI (desktop mode), a server mode, and a project checker.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"pliego"
	"pliego/internal/desktop"
	"pliego/internal/fonts"
	"pliego/internal/model"
	"pliego/internal/pha"
	"pliego/internal/project"
	"pliego/internal/server"
)

const usage = `Pliego %s — photobook editor (project format %s)

Usage:
  pliego [options] [PROJECT_DIR]
        Desktop mode: serve on 127.0.0.1:<random port> and open the browser.
        PROJECT_DIR opens that project; its parent folder becomes the root.
  pliego serve [options]
        Like desktop mode, but switches to server mode when --server,
        --token-file or --insecure-no-auth is given, or --listen is not a
        loopback address. Server mode opens no browser.
  pliego check PROJECT_DIR      (alias: validate)
        Validate a project. Prints "file:line: level: message".
        Exit code 0 = no errors, 1 = errors, 2 = cannot read.
  pliego import [--release R] [--force] [--title T] [--root DIR] [--quiet] FILE.PhA [OUT_DIR]
        Import a FotoLibro book (also available in the web UI).
  pliego version

Options:
  --root DIR            projects root (desktop default: $PLIEGO_ROOT, a
                        "projects" folder next to pliego.exe, one or two levels up
                        when it holds a .pliego-root file, or <home>/Pliego)
  --max-upload SIZE     largest .PhA upload accepted by the web UI, in MB
                        (default 4096)
  --max-image-upload SIZE  largest photo the editor accepts, in MB (default 200)
  --library DIR            folder of the user library (saved layouts); default $PLIEGO_LIBRARY,
                           else <user config dir>/pliego/library
  --listen ADDR         listen address (alias --addr). Desktop: 127.0.0.1:47815
                        when free, else a random port;
                        server: 0.0.0.0:8080
  --no-browser          do not open the browser (desktop mode)
  --window              open Pliego in its own window (WebView2, Windows) instead
                        of the browser; the default of pliego-desktop.exe
  --browser             open the browser even in pliego-desktop.exe
  --no-update-check     never ask GitHub whether a new version exists (desktop
                        mode asks at most every 12 hours; also PLIEGO_NO_UPDATE_CHECK=1)
  --server              server mode (binds 0.0.0.0:8080 unless --listen)
  --token-file FILE     server mode: require this token (cookie via /?t=TOKEN,
                        or "Authorization: Bearer TOKEN")
  --insecure-no-auth    server mode: allow a non-loopback address without a token
  --dev-web DIR         serve the UI from DIR instead of the embedded copy
`

// windowDefault is "1" in pliego-desktop.exe, the Windows GUI build (docs/desktop.md):
//
//	go build -ldflags "-H=windowsgui -X main.windowDefault=1" -o bin/pliego-desktop.exe ./cmd/pliego
//
// It opens a desktop window by default, has no console (output goes to a log file) and shows failures in a
// message box.
var windowDefault string

func main() {
	if windowDefault != "1" {
		os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
	}
	out := &lastLine{w: io.Discard}
	if f := openLog(); f != nil {
		defer f.Close()
		out.w = f
	}
	code := run(os.Args[1:], out, out)
	if code != 0 {
		showError("Pliego could not start.\n\n" + out.last)
	}
	os.Exit(code)
}

// openLog opens <user config dir>/pliego/pliego-desktop.log for the GUI build (a new log on every start).
func openLog() *os.File {
	d, err := os.UserConfigDir()
	if err != nil {
		return nil
	}
	dir := filepath.Join(d, "pliego")
	if os.MkdirAll(dir, 0o755) != nil {
		return nil
	}
	f, err := os.Create(filepath.Join(dir, "pliego-desktop.log"))
	if err != nil {
		return nil
	}
	return f
}

// lastLine passes writes on and remembers the last non-empty line (for the failure message box).
type lastLine struct {
	w    io.Writer
	last string
}

func (l *lastLine) Write(p []byte) (int, error) {
	for _, s := range strings.Split(string(p), "\n") {
		if s = strings.TrimSpace(s); s != "" {
			l.last = s
		}
	}
	return l.w.Write(p)
}

func run(args []string, stdout, stderr io.Writer) int {
	cmd := ""
	if len(args) > 0 && args[0] == "pha-dump" { // debug: decode a FotoLibro .PhA to JSON
		return pha.RunCLI(args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "import" { // import a FotoLibro .PhA (import.go)
		return runImport(args[1:], stdout, stderr)
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "serve", "check", "validate", "version", "help", "desktop":
			cmd, args = args[0], args[1:]
		}
	}
	switch cmd {
	case "version":
		fmt.Fprintf(stdout, "pliego %s (format %s)\n", server.Version, model.FormatVersion)
		return 0
	case "help":
		fmt.Fprintf(stdout, usage, server.Version, model.FormatVersion)
		return 0
	case "check", "validate":
		return runCheck(args, stdout, stderr)
	}
	return runServe(cmd, args, stdout, stderr)
}

// ------------------------------------------------------------------ check

func runCheck(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("check", flag.ContinueOnError)
	fl.SetOutput(stderr)
	quiet := fl.Bool("quiet", false, "print errors and warnings only (no info)")
	// Flags may also follow the folder: `pliego check DIR --quiet`.
	var pos []string
	for {
		if err := fl.Parse(args); err != nil {
			return 2
		}
		if fl.NArg() == 0 {
			break
		}
		pos, args = append(pos, fl.Arg(0)), fl.Args()[1:]
	}
	if len(pos) != 1 {
		fmt.Fprintln(stderr, "usage: pliego check [--quiet] PROJECT_DIR")
		return 2
	}
	dir := pos[0]
	abs, err := filepath.Abs(dir)
	if err != nil {
		fmt.Fprintln(stderr, "pliego:", err)
		return 2
	}
	idx := fonts.NewIndex(fonts.LocalDirs(), fonts.DefaultCacheFile())
	resolver := &fonts.Resolver{Local: idx, Wait: 2 * time.Minute}
	a, err := project.Analyze(abs, filepath.Base(abs), resolver)
	if err != nil {
		fmt.Fprintf(stderr, "pliego: cannot read %s: %v\n", dir, err)
		return 2
	}
	errs, warns := model.CountProblems(a.Problems)
	infos := 0
	for _, p := range a.Problems {
		if p.Level == model.LevelInfo {
			infos++
			if *quiet {
				continue
			}
		}
		loc := p.File
		if loc == "" {
			loc = "."
		}
		if p.Line > 0 {
			loc = fmt.Sprintf("%s:%d", loc, p.Line)
		}
		where := ""
		if p.Element != "" {
			where = " [" + p.Spread + "/" + p.Element + "]"
		}
		fmt.Fprintf(stdout, "%s: %s: %s%s (%s)\n", loc, p.Level, p.Message, where, p.Code)
	}
	if a.Project.Book != nil {
		fmt.Fprintf(stdout, "%s: %d spreads, %d pages — %d errors, %d warnings, %d notes\n",
			a.Project.Book.Title, len(a.Project.Spreads), a.Project.Layout.PageCount, errs, warns, infos)
	}
	if errs > 0 {
		return 1
	}
	return 0
}

// ------------------------------------------------------------------ serve

type serveOpts struct {
	root, listen, tokenFile, devWeb string
	library                         string // --library (user library folder)
	noBrowser, server, insecure     bool
	window, browser                 bool // --window (desktop window), --browser (a browser tab)
	noUpdateCheck                   bool // --no-update-check (also PLIEGO_NO_UPDATE_CHECK=1)
	maxUploadMB                     int64
	maxImageMB                      int64 // --max-image-upload (editor photo uploads)
}

func parseServe(name string, args []string, stderr io.Writer) (serveOpts, []string, error) {
	var o serveOpts
	fl := flag.NewFlagSet(name, flag.ContinueOnError)
	fl.SetOutput(stderr)
	fl.Usage = func() { fmt.Fprintf(stderr, usage, server.Version, model.FormatVersion) }
	fl.StringVar(&o.root, "root", "", "projects root")
	fl.StringVar(&o.listen, "listen", "", "listen address")
	fl.StringVar(&o.listen, "addr", "", "listen address (alias of --listen)")
	fl.StringVar(&o.tokenFile, "token-file", "", "server mode token file")
	fl.StringVar(&o.devWeb, "dev-web", "", "serve the UI from this folder")
	fl.BoolVar(&o.noBrowser, "no-browser", false, "do not open the browser")
	fl.BoolVar(&o.window, "window", false, "open a desktop window instead of the browser")
	fl.BoolVar(&o.browser, "browser", false, "open the browser even in the desktop app")
	fl.BoolVar(&o.noUpdateCheck, "no-update-check", false, "never ask GitHub for a new version")
	fl.BoolVar(&o.server, "server", false, "server mode")
	fl.BoolVar(&o.insecure, "insecure-no-auth", false, "allow server mode without a token")
	fl.Int64Var(&o.maxUploadMB, "max-upload", server.DefaultMaxUpload>>20, "largest .PhA upload in MB")
	fl.Int64Var(&o.maxImageMB, "max-image-upload", 200, "largest photo upload in MB")
	fl.StringVar(&o.library, "library", "", "user library folder (saved layouts)")
	// Allow flags after positional arguments.
	var pos []string
	for {
		if err := fl.Parse(args); err != nil {
			return o, nil, err
		}
		if fl.NArg() == 0 {
			break
		}
		pos = append(pos, fl.Arg(0))
		args = fl.Args()[1:]
	}
	return o, pos, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func runServe(cmd string, args []string, stdout, stderr io.Writer) int {
	o, pos, err := parseServe(map[string]string{"": "pliego"}[cmd]+cmd, args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	logger := log.New(stderr, "pliego: ", 0)

	// Mode selection.
	mode := server.ModeDesktop
	if o.server || o.tokenFile != "" || o.insecure {
		mode = server.ModeServer
	}
	if cmd == "serve" && o.listen != "" {
		if h, _, err := net.SplitHostPort(o.listen); err == nil && !isLoopback(h) {
			mode = server.ModeServer
		}
	}
	listen := o.listen
	preferPort := false
	if listen == "" {
		if mode == server.ModeServer {
			listen = "0.0.0.0:8080"
		} else {
			listen = "127.0.0.1:0"
			preferPort = true
		}
	}
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		logger.Printf("bad --listen address %q: %v", listen, err)
		return 2
	}
	if mode == server.ModeDesktop && !isLoopback(host) && host != "" {
		logger.Printf("desktop mode only listens on 127.0.0.1; use `pliego serve --server` to listen on %s", listen)
		return 2
	}
	// Desktop window (docs/desktop.md) instead of a browser tab; one window per user.
	useWindow := mode == server.ModeDesktop && !o.browser && !o.noBrowser && (o.window || windowDefault == "1")
	if useWindow && !windowSupported() {
		logger.Printf("%v; opening the browser instead", errNoWebView)
		useWindow = false
	}
	if useWindow && !singleInstance() {
		fmt.Fprintln(stdout, "Pliego is already open; its window was brought to the front.")
		return 0
	}
	if mode == server.ModeDesktop && host != "127.0.0.1" {
		// Desktop mode always binds 127.0.0.1 (architecture §4.1).
		_, port, _ := net.SplitHostPort(listen)
		listen = net.JoinHostPort("127.0.0.1", port)
	}

	// Root and optional project.
	openPID := ""
	root := o.root
	if len(pos) > 1 {
		logger.Printf("too many arguments: %s", strings.Join(pos, " "))
		return 2
	}
	if len(pos) == 1 {
		if mode == server.ModeServer {
			logger.Printf("server mode does not open a project directly; use --root")
			return 2
		}
		pdir, err := filepath.Abs(pos[0])
		if err != nil {
			logger.Print(err)
			return 2
		}
		if _, err := os.Stat(filepath.Join(pdir, "book.yaml")); err != nil {
			logger.Printf("%s is not a Pliego project (no book.yaml)", pos[0])
			return 2
		}
		root, openPID = filepath.Dir(pdir), filepath.Base(pdir)
	}
	if root == "" {
		if mode == server.ModeServer {
			logger.Printf("server mode needs --root DIR")
			return 2
		}
		root = defaultRoot() // import.go: $PLIEGO_ROOT, a "projects" folder near the exe, or <home>/Pliego
		if err := os.MkdirAll(root, 0o755); err != nil {
			logger.Printf("cannot create %s: %v", root, err)
			return 2
		}
	}

	// Authentication.
	token := ""
	switch {
	case mode == server.ModeDesktop:
		if token, err = desktop.NewToken(); err != nil {
			logger.Print(err)
			return 2
		}
	case o.tokenFile != "":
		data, err := os.ReadFile(o.tokenFile)
		if err != nil {
			logger.Printf("cannot read --token-file: %v", err)
			return 2
		}
		token = strings.TrimSpace(string(data))
		if len(token) < 16 {
			logger.Printf("the token in %s is empty or shorter than 16 characters", o.tokenFile)
			return 2
		}
	default:
		if !isLoopback(host) && !o.insecure {
			logger.Printf("refusing to listen on %s without authentication: give --token-file FILE, "+
				"or --insecure-no-auth if a proxy in front handles authentication", listen)
			return 2
		}
	}

	idx := fonts.NewIndex(fonts.LocalDirs(), fonts.DefaultCacheFile())
	idx.Start()
	ws, err := project.NewWorkspace(root, &fonts.Resolver{Local: idx})
	if err != nil {
		logger.Printf("cannot open projects root %s: %v", root, err)
		return 2
	}

	var web fs.FS = pliego.WebFS()
	if o.devWeb != "" {
		web = os.DirFS(o.devWeb)
	}

	var ln net.Listener
	if preferPort {
		// The same address on every start when it is free, so a page left open
		// and its unsaved-changes rescue copy (kept per address in the browser)
		// belong to the next start too (review UX-2). Busy: any free port.
		ln, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", DesktopPort))
	}
	if ln == nil {
		ln, err = net.Listen("tcp", listen)
	}
	if err != nil {
		logger.Printf("cannot listen on %s: %v", listen, err)
		return 2
	}
	port := ln.Addr().(*net.TCPAddr).Port
	cfg := server.Config{Mode: mode, Workspace: ws, Token: token, Web: web, WebDev: o.devWeb != "", Logger: logger}
	cfg.MaxUpload = o.maxUploadMB << 20     // FotoLibro .PhA uploads (web import)
	cfg.MaxImageUpload = o.maxImageMB << 20 // editor photo uploads
	cfg.LibraryDir = o.library              // saved layouts (--library, $PLIEGO_LIBRARY)
	cfg.UpdateCheck = mode == server.ModeDesktop && !o.noUpdateCheck && os.Getenv("PLIEGO_NO_UPDATE_CHECK") != "1"
	go server.CleanupUploads()
	if mode == server.ModeDesktop {
		cfg.AllowedHosts = []string{fmt.Sprintf("127.0.0.1:%d", port), fmt.Sprintf("localhost:%d", port)}
	}
	handler := server.New(cfg)
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	srv.RegisterOnShutdown(handler.ShutdownStreams)
	defer handler.Close() // releases the book locks this process holds

	fmt.Fprintf(stdout, "Pliego %s — projects in %s\n", server.Version, ws.Root)
	if mode == server.ModeDesktop {
		u := fmt.Sprintf("http://127.0.0.1:%d/?t=%s", port, token)
		if openPID != "" {
			u += "#/p/" + url.PathEscape(openPID)
		}
		if useWindow {
			fmt.Fprintf(stdout, "Desktop window on http://127.0.0.1:%d/\n", port)
			go func() {
				if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
					logger.Print(err)
				}
			}()
			err := openWindow(u)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			srv.Shutdown(ctx)
			if err != nil {
				logger.Printf("cannot open the window: %v. Install it from https://go.microsoft.com/fwlink/p/?LinkId=2124703 "+
					"or start Pliego with --browser", err)
				return 1
			}
			return 0
		}
		fmt.Fprintf(stdout, "Open %s\n", u)
		fmt.Fprintln(stdout, "Close this window (or press Ctrl+C) to stop Pliego.")
		if !o.noBrowser {
			if err := desktop.OpenBrowser(u); err != nil {
				logger.Printf("cannot open the browser (%v); open the link above by hand", err)
			}
		}
	} else {
		shown := ln.Addr().String()
		fmt.Fprintf(stdout, "Server mode on http://%s/\n", shown)
		switch {
		case token != "":
			fmt.Fprintln(stdout, "Sign in by opening /?t=<token from --token-file>, or send \"Authorization: Bearer <token>\".")
		case !isLoopback(host):
			fmt.Fprintln(stdout, "WARNING: no authentication (--insecure-no-auth).")
		}
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	select {
	case err := <-errc:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Print(err)
			return 1
		}
	case <-sig:
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		srv.Shutdown(ctx)
	}
	return 0
}

// DesktopPort is the port desktop mode tries first (review UX-2).
const DesktopPort = 47815
