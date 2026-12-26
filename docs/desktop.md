# The desktop window

`pliego-desktop.exe` shows Pliego in its own window instead of a browser tab. It is the same program as
`pliego.exe`, built for the Windows GUI subsystem with a different default:

```sh
go build -ldflags "-H=windowsgui -X main.windowDefault=1" -o bin/pliego-desktop.exe ./cmd/pliego
```

`pliego.exe --window` opens the same window from the console build (handy while developing: the console shows
the log). `pliego-desktop.exe --browser` opens a browser tab instead.

## How it works

- The local server starts exactly as in desktop mode: `127.0.0.1`, port 47815 when free (else a random one), a
  one-time token. Nothing in the API or the web UI changes, so updates (SSE), big `.PhA` uploads and export
  downloads work as in the browser.
- The window is a WebView2 control ([go-webview2](https://github.com/jchv/go-webview2), pure Go, no cgo) pointed at
  `http://127.0.0.1:<port>/?t=<token>`. It starts maximized.
- Native behaviour comes from WebView2 itself: file pickers open the Windows file dialog, and photos can be dragged
  in from Explorer. "Open folder" after an export uses the server's existing endpoint.
- **Decision (2026-12-26):** a plain WebView2 window was chosen over Wails v2. Wails routes every request through
  its own asset handler, which may not stream SSE or carry multi-GB uploads. The roadmap's "option B" keeps the
  code paths of the browser version.

## Closing

Closing the window does not destroy it at once. The window procedure catches `WM_CLOSE` and runs a script in the
page (`closeJS` in `cmd/pliego/window_windows.go`):

1. it saves what the editor still has to save (`__pliegoEditor.flush()`, at most 10 s);
2. it fires the page's own `beforeunload` checks: if an export is running or changes could not be saved, it asks
   "Close Pliego anyway?" (Catalan or English, following the interface language);
3. it fires `pagehide`, so the edit session is released and a running export is cancelled, as when a tab closes;
4. it calls the bound Go function `pliegoQuit`, which closes the window. The server then shuts down (3 s) and the
   book locks are released.

If the page never answers (hung), closing again 15 s after the first try closes the window anyway. Answering
"no" to the question resets that timer.

## One window per user

A named mutex (`Local\Pliego-Desktop-Window`) allows one window per Windows session. Starting Pliego again brings
the open window to the front (restoring it when minimized) and exits. `pliego.exe` in browser mode is not
affected; if both run, the second one gets a random port.

## Files

- WebView2 profile (cookies, local storage, the editor's rescue copies): `%AppData%\pliego\webview2`.
- Log of the GUI build (it has no console): `%AppData%\pliego\pliego-desktop.log`, new on every start. When
  Pliego cannot start, a message box shows the last log line.
- `PLIEGO_DEBUG=1` enables the WebView2 context menu and DevTools.

## Testing

Drive the real window over DevTools: start it with
`WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS=--remote-debugging-port=9333` on a scratch `--root` and `--library`, then
attach a CDP client to port 9333. The check used for this feature: the start page and the editor load in the
window, a second start exits, an edit made just before closing is saved, the process ends and the book lock is
released.

## Not done yet

- An application icon and version information (a `.syso` resource, for example with go-winres).
- The installer (NSIS: Start-menu entry, WebView2 bootstrapper when missing), GitHub Actions releases, and a
  version check.
- Code signing (SmartScreen warns about unsigned programs).
- Links that open a new window (`target=_blank`) open a plain WebView2 popup, not the default browser.
