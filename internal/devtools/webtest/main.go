// Command webtest runs the browser unit checks in web/test/ without Node or
// npm: it serves web/ on 127.0.0.1, opens web/test/ in a headless Edge or
// Chrome, waits for the page to POST its results and exits 1 if any check
// failed (2 if the run could not complete).
//
//	go run ./internal/devtools/webtest                 # headless run
//	go run ./internal/devtools/webtest -serve          # serve only; open the printed URL by hand
//	go run ./internal/devtools/webtest -browser PATH   # a specific Chromium-based browser
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type report struct {
	Pass     int      `json:"pass"`
	Fail     int      `json:"fail"`
	Failures []string `json:"failures"`
}

func main() {
	web := flag.String("web", "web", "folder that contains index.html, js/, dev/ and test/")
	browser := flag.String("browser", "", "Chromium-based browser executable (default: Edge, then Chrome)")
	serveOnly := flag.Bool("serve", false, "only serve web/ and print the test URL")
	timeout := flag.Duration("timeout", 90*time.Second, "how long to wait for the results")
	flag.Parse()
	os.Exit(run(*web, *browser, *serveOnly, *timeout))
}

func run(web, browser string, serveOnly bool, timeout time.Duration) int {
	if st, err := os.Stat(filepath.Join(web, "test", "test.js")); err != nil || st.IsDir() {
		fmt.Fprintf(os.Stderr, "webtest: %s/test/test.js not found (run from the repository root or pass -web)\n", web)
		return 2
	}
	// ES modules need a JavaScript MIME type; the Windows registry may say text/plain.
	for ext, t := range map[string]string{".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8",
		".css": "text/css; charset=utf-8", ".svg": "image/svg+xml", ".html": "text/html; charset=utf-8"} {
		mime.AddExtensionType(ext, t)
	}
	results := make(chan report, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /__report", func(w http.ResponseWriter, r *http.Request) {
		var rep report
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err := json.Unmarshal(body, &rep); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		select {
		case results <- rep:
		default:
		}
	})
	mux.Handle("/", http.FileServer(http.Dir(web)))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, "webtest:", err)
		return 2
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)
	defer srv.Close()
	url := fmt.Sprintf("http://%s/test/", ln.Addr())

	if serveOnly {
		fmt.Printf("Open %s in a browser (Ctrl+C to stop).\n", url)
		select {}
	}
	if browser == "" {
		browser = findBrowser()
	}
	if browser == "" {
		fmt.Fprintln(os.Stderr, "webtest: no Edge or Chrome found; pass -browser PATH, or use -serve and open the URL by hand")
		return 2
	}
	profile, err := os.MkdirTemp("", "pliego-webtest-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "webtest:", err)
		return 2
	}
	defer os.RemoveAll(profile)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, browser, "--headless", "--disable-gpu", "--no-proxy-server",
		"--no-first-run", "--disable-extensions", "--user-data-dir="+profile, url+"?report=1")
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "webtest: cannot start the browser:", err)
		return 2
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	stop := func() {
		cancel()
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
		}
		time.Sleep(300 * time.Millisecond) // let child processes release the profile folder
	}

	select {
	case rep := <-results:
		stop()
		for _, f := range rep.Failures {
			fmt.Println("FAIL", f)
		}
		fmt.Printf("web/test: %d passed, %d failed\n", rep.Pass, rep.Fail)
		if rep.Fail > 0 || rep.Pass == 0 {
			return 1
		}
		return 0
	case err := <-exited:
		if err == nil {
			err = errors.New("exited before reporting")
		}
		fmt.Fprintln(os.Stderr, "webtest: the browser stopped before the checks finished:", err)
		return 2
	case <-time.After(timeout):
		stop()
		fmt.Fprintf(os.Stderr, "webtest: no results after %s (open %s by hand to see why)\n", timeout, url)
		return 2
	}
}

func findBrowser() string {
	var cands []string
	switch runtime.GOOS {
	case "windows":
		for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles", "LocalAppData"} {
			if d := os.Getenv(env); d != "" {
				cands = append(cands, filepath.Join(d, "Microsoft", "Edge", "Application", "msedge.exe"),
					filepath.Join(d, "Google", "Chrome", "Application", "chrome.exe"))
			}
		}
	case "darwin":
		cands = []string{"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Chromium.app/Contents/MacOS/Chromium"}
	}
	for _, c := range cands {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	for _, n := range []string{"microsoft-edge", "google-chrome", "chromium", "chromium-browser", "msedge", "chrome"} {
		if p, err := exec.LookPath(n); err == nil && !strings.Contains(p, "WindowsApps") {
			return p
		}
	}
	return ""
}
