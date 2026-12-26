# AGENTS.md

Guidance for AI agents (and humans) working on **Pliego**. Pliego is a provider-free photobook editor: one Go
executable that serves a browser UI. It replaces the discontinued FotoPrix FotoLibro.

- User documentation: [README.md](README.md).
- Contracts and decisions: [docs/](docs/). Read the relevant contract before changing behaviour: many
  odd-looking choices are deliberate and recorded in [docs/decisions.md](docs/decisions.md).
- How FotoLibro's files work (reverse-engineering notes): [docs/kb/](docs/kb/README.md).

## Who uses it

Non-technical family users on Windows who make a few photobooks a year and order them from a print shop
(FotoPrix, Hofmann or any other).

- **Everything must be doable from the browser**, with plain words and no command line. The CLI is for
  developers.
- The interface is **Catalan by default**, with English as the other choice ([docs/i18n.md](docs/i18n.md)).
- Books are precious family data. Losing or silently changing a photo or a book is the worst possible bug.

## Commands

```sh
go build -o bin/pliego.exe ./cmd/pliego     # Go 1.25, stdlib + yaml.v3 + x/image + go-webview2; no Node/npm
go build -ldflags "-H=windowsgui -X main.windowDefault=1" -o bin/pliego-desktop.exe ./cmd/pliego   # desktop window build (docs/desktop.md)
powershell -File build/windows/build.ps1 [-Makensis PATH]   # both builds + the NSIS installer in dist/
go vet ./... && go test ./...               # unit + API tests (no -race needed; works without a C compiler)
gofmt -l .                                  # must print nothing
go run ./internal/devtools/webtest          # browser checks in headless Edge/Chrome (web/test/*.js)
go run ./internal/devtools/webtest -serve   # serve web/ and open /test/ by hand
go run ./internal/devtools/gensample        # regenerate the synthetic sample book in testdata/
bin/pliego.exe --root SCRATCH --library SCRATCH/library   # run against scratch folders
```

- `webtest` starts a headless Edge or Chrome with a temporary `pliego-webtest-*` profile. If a run is killed,
  stop the leftover `msedge`/`chrome` processes whose command line contains `pliego-webtest`, and delete the
  profile folder.
- `go test .` (root package) checks the Catalan dictionaries: every `t()` / `tn()` text in `web/js` needs a
  Catalan entry with the same `{placeholders}`.
- The UI can run without Go: serve `web/` with any static server and open `/?mock` (data from `web/dev/`).

## Layout

| Path | Purpose |
|---|---|
| `cmd/pliego` | CLI entry: desktop mode (default, opens the browser; `--window` or the `pliego-desktop.exe` build opens a WebView2 window, `window_windows.go`), `serve`, `import`, `check` |
| `assets.go` | `//go:embed all:web`: the UI is inside the binary |
| `internal/server` | HTTP API, auth (cookie token + CSRF header), static files, SSE events |
| `internal/edit` | Save pipeline: revisions/If-Match, atomic writes, single-writer lock, uploads, masks/overlays, trash |
| `internal/project`, `internal/model`, `internal/yamlio`, `internal/geometry` | Project folders, the YAML model, page/spine geometry |
| `internal/pha` | Decoder for FotoLibro `.PhA` files (Delphi TObjectStorage) |
| `internal/importer` | `.PhA` → Pliego project, original photos kept byte for byte, baked fallbacks |
| `internal/export` | Print export: presets (`presets.yaml`), plan, preflight, TIFF/PNG/JPEG encoders |
| `internal/library` | User library (saved layouts) and starter layouts |
| `internal/newbook` | "New photobook": book formats and creation |
| `internal/librephotos` | Client for a self-hosted LibrePhotos server (shared albums, originals after sign-in) |
| `internal/media`, `internal/fonts` | Image probing (EXIF orientation, shot date, ICC), derivatives; font indexing |
| `internal/i18n` | Server messages in the interface language |
| `web/js/render` | **The only renderer** (Canvas 2D): the editor, the previews and the export all use it |
| `web/js/editor` | The editor: selection, handles, text editing, drawers (Photos, Layouts, Backgrounds, Masks and frames) |
| `web/js/export` | Export dialog, worker and runner (the browser renders, Go encodes) |
| `web/js/ui` | Start screen, viewer, import dialog, inspector, navigator |
| `web/js/i18n*` | `t()`, `tn()`, `num()` and the Catalan dictionaries |
| `web/test`, `web/dev` | Browser checks and the `?mock` API |
| `testdata/` | Synthetic books and images only |
| `docs/` | Contracts (format, editor, export, ...), ADRs, milestone reports, `kb/` |

## Rules that are easy to break

1. **Never write into a real book while developing or testing.** Copy books to a scratch folder and run with
   `--root SCRATCH --library SCRATCH/library` (or `PLIEGO_LIBRARY`). The default projects root is found via a
   `.pliego-root` marker, which may be the user's real folder. Open `.PhA` files read-only.
2. **Original photos are kept byte for byte.** Never re-encode, resize or strip a user's photo on import or
   upload. Derivatives live in `.cache/`. HEIC is refused with a clear message.
3. **One renderer (ADR-009).** What the editor shows is what the export prints. Never add a second drawing path
   in Go. Change `web/js/render` and check the export pixel tests.
4. **Saving is safe by construction (ADR-021/022).**
   - Every write carries the file's revision (If-Match → 409 on conflict).
   - Writes are atomic (temp file + rename).
   - Saving an unedited book changes no byte.
   - Only one window may write (`.cache/lock`). Don't weaken any of this.
5. **All visible text goes through `t()`** (browser) or `internal/i18n` (server), with a Catalan entry.
   - Keep whole sentences with placeholders. Use `num()` for decimals (Catalan uses a decimal comma).
   - Error *codes* stay English and stable; the UI switches on them.
6. **Everything from the browser.** A feature that needs the CLI is not finished.
7. **Privacy.**
   - No personal photos, real book content, names, local paths or IP addresses in the repo, tests, docs or
     screenshots. Use the synthetic sample (`testdata/`, `gensample`) and placeholders.
   - LibrePhotos passwords are never stored or logged. At most a refresh token is kept, in the user config
     folder, when the user asks to stay signed in.
8. **Provider sizes are measured, not official.** `presets.yaml` values come from the providers' web editors
   (see `docs/kb/provider-*.md`). Mark guesses as estimated, and tell users to check the provider's preview.
9. **Tests.** Real-book tests run only when `PLIEGO_REAL_BOOKS` / `PLIEGO_REAL_PROJECTS` point at the books.
   They are read-only and skipped otherwise. Their files (`*realbooks_test.go`, `crosscheck_test.go`) are kept
   out of the public repo.

## Working style

- Read the contract for the area (`docs/editor.md`, `docs/export.md`, `docs/project-format.md`, ...).
  Update it in the same change when behaviour changes. Add an ADR to `docs/decisions.md` for a real design
  choice.
- Before you finish, run gofmt, vet, `go test ./...` and `webtest`. Say plainly what you did not run
  (for example: not tried in a real browser, not checked against the provider's preview).
- Keep commits focused, with messages in English that say why.

## Roadmap

See [docs/roadmap.md](docs/roadmap.md). The next big step is a desktop app (Wails + WebView2) instead of
"server + browser".
