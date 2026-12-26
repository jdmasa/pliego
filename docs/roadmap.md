# Roadmap

What is done is in the [README](../README.md#status). This is what comes next, roughly in order.

## 1. A desktop app (WebView2)

**Status:** the window is done (`pliego-desktop.exe`, see [desktop.md](desktop.md)), built with a plain WebView2
window over the local server (option B below) rather than Wails. The app icon and a per-user NSIS installer are
done too, as are GitHub Actions (CI and releases on `vX.Y.Z` tags) and the new-release check. Still to do: signing.

Today Pliego works like this:

- `pliego.exe` starts a small local web server.
- It opens the default browser with a one-time token.
- A console window must stay open while you work.

That works, but for family users a real application is better: its own window, a Start-menu entry, an
installer and no browser tab to lose. The plan follows the approach of the maintainer's
[dropbox-uploader](https://github.com/jdmasa/dropbox-uploader), a Go + [Wails v2](https://wails.io) + WebView2
app with an NSIS installer.

**Shape:**

- Keep the HTTP API and the web UI as they are. They are the product, and `pliego serve` must keep working for
  servers.
- Option A (preferred to try first): Wails' `AssetServer.Handler` serves both `web/` and `/api/*` from the
  same `http.Handler` (`internal/server`) inside the WebView, so there is no TCP port and no token.
  - **Check first:** Server-Sent Events (`/api/events`) must stream through the WebView2 custom-scheme handler.
  - If they don't, switch the editor's event stream to polling or to Wails events behind the same interface
    (`web/js/editor/events.js`).
- Option B (fallback): keep the server on `127.0.0.1:<random port>` and point a WebView2 window
  (`go-webview2`) at it. No browser and no console, with the same code paths as today.
- Native touches through small Wails bindings, each with a browser fallback so `serve` mode still works:
  - "Choose a .PhA file" and "Add photos" with the Windows file dialog;
  - "Open folder" after an export;
  - drag and drop from Explorer;
  - single instance;
  - "Are you sure?" on close while saving or exporting.
- **Build and release:**
  - GitHub Actions: tests, a Windows amd64 build, the NSIS installer (installs WebView2 if missing), and a
    portable `.exe`;
  - releases on a `v*` tag;
  - a version check against GitHub Releases.
- **Keep:** the projects folder logic (`.pliego-root`, then `projects` next to the exe, then `~/Pliego`). In the
  installed app the default becomes `Documents\Pliego`.

**Open questions:**

- Wails v2 or v3?
- Code signing (SmartScreen warns about unsigned apps).
- Whether `pliego serve` and the desktop app ship as one binary with two modes.

## 2. Editor

- **Cliparts** (decorative images) and **background images / patterns**. The model already supports them
  (`image` elements, `fill` with an image).
- Layouts that keep masks and frames copied from a book (today only built-in masks and frames are kept).
- Import FotoLibro's own layouts (only the ~20 layouts installed locally can be read; see `kb/library-format.md`).
- Red-eye removal and colour filters in the photo dialog. An adjustment preview that follows frame rotation.
- Spanish as a third interface language (the i18n is ready: add `web/js/i18n/es-*.js` and a server catalog).

## 3. Print providers

- Check the Hofmann sizes (estimated to ±1 mm from screenshots) with Hofmann's "Vista previa", and confirm
  whether its first and last pages are single pages.
- Do a real FotoPrix test upload of a three-image cover.
- More providers: add a preset to `internal/export/presets.yaml` plus a `kb/provider-*.md` note with the
  measurements.

## 4. Smaller things

- Font download for imported books whose fonts are missing on this computer.
- Show the photo's shot date in the Photos tab tooltip.
- An "Open recent" list on the start screen.
