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

## Icon and version information

- The icon is the favicon's open book (`web/img/favicon.svg`), rendered at 16–256 px into
  `build/windows/icon.ico` (PNG entries) and `build/windows/icon.png` (512 px).
- `cmd/pliego/winres/winres.json` describes the resources: the icon (group `#1`, also the window icon:
  `IconId: 1`), version information and a manifest (per-monitor DPI v2, long paths, common controls v6).
- [go-winres](https://github.com/tc-hib/go-winres) turns it into `cmd/pliego/rsrc_windows_{amd64,arm64}.syso`,
  which are committed, so a plain `go build` includes them. After changing the icon or the version:
  `cd cmd/pliego && go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64,arm64`. Keep the version there
  in step with `server.Version`.

## Installer

`build/windows/installer.nsi` (NSIS 3, Modern UI) makes `dist/Pliego-Setup-<version>.exe`.
`build/windows/build.ps1` builds both programs and the installer (`-Makensis PATH` when NSIS is not on the PATH;
the portable NSIS zip works).

- **Per user, no administrator rights:** installs `Pliego.exe` (the window build) and `LICENSE.txt` to
  `%LOCALAPPDATA%\Programs\Pliego`, a Start-menu shortcut, an optional desktop shortcut (on by default) and an
  entry in Settings › Apps (`HKCU\…\Uninstall\Pliego`).
- English, Catalan or Spanish, following the Windows language.
- Refuses to install or uninstall while Pliego is open (it checks the window's mutex) and asks the user to close
  it; silent runs (`/S`) stop with exit code 2.
- Checks for the WebView2 Runtime (registry) and offers its download page when it is missing.
- **Uninstalling keeps the books** (the projects folder, `%USERPROFILE%\Pliego` by default) and the user library
  and WebView2 profile (`%AppData%\pliego`).
- Silent use: `Pliego-Setup-<v>.exe /S [/D=FOLDER]`, `Uninstall.exe /S`.
- Tested 2026-12-26: silent install to a scratch folder (files, shortcuts, Apps entry), the installed program
  passed the window check, the installer stopped while Pliego was open, and the uninstall removed everything it
  added and kept the books.

## Releases

- `.github/workflows/ci.yml` runs on every push to `main` and every pull request (Windows runner): gofmt, vet,
  `go test`, the browser checks, Linux/macOS compile checks, both Windows programs and the installer. They are kept
  as the `pliego-windows` artifact for 14 days.
- `.github/workflows/release.yml` runs when a tag `vX.Y.Z` is pushed:

  ```sh
  git tag v0.2.0 && git push origin v0.2.0
  ```

  The tag sets the version everywhere (`-X pliego/internal/server.Version`, the `.syso` version resources, the
  installer). The release gets `Pliego-Setup-X.Y.Z.exe`, `Pliego-X.Y.Z-portable.exe` (the window program, no
  install), `pliego-X.Y.Z-windows-amd64-console.exe`, browser-mode builds for Linux and macOS (amd64, arm64) and
  `SHA256SUMS.txt`, plus notes generated from the commits.
- Before tagging, set `server.Version` and the versions in `cmd/pliego/winres/winres.json` to the new number, so
  local builds say the same.

## Updates

Pliego tells you when a newer release is on GitHub (`internal/update`, `internal/server/update.go`,
`web/js/ui/update-banner.js`).

- The start screen asks the server; the server asks
  `https://api.github.com/repos/jdmasa/pliego/releases/latest` at most every **12 hours**. The answer is cached in
  memory and in `%LocalAppData%\pliego\update.json`, so restarts don't ask again. Nothing about you or your books is
  sent; the User-Agent is `Pliego/<version>`. Drafts, pre-releases and tags that are not `vX.Y.Z` are ignored.
- When the release is newer, a banner says "Pliego X.Y.Z is available (you have …)". **Download** opens the release
  page in your default browser (`POST /api/update/open` opens only the GitHub release page from the cached
  answer). **Not now** hides the banner until an even newer version comes out. Clicking the version number in the
  top bar checks again (at most once a minute).
- Pliego never downloads or installs anything by itself: you run the new installer over the old one (books and
  settings stay).
- Only in desktop mode (`pliego.exe` and `pliego-desktop.exe`), never in server mode. Turn it off with
  `--no-update-check` or `PLIEGO_NO_UPDATE_CHECK=1`.

## Not done yet

- The installed app still uses `%USERPROFILE%\Pliego` as its books folder; the roadmap suggested
  `Documents\Pliego`.
- Code signing (SmartScreen warns about unsigned programs).
- Links that open a new window (`target=_blank`) open a plain WebView2 popup, not the default browser.
