# Milestone 1: read-only viewer (status 2026-12-14)

## What works

- `go vet ./...` is clean and `go build ./cmd/pliego` succeeds (Go 1.25, Windows).
- `pliego check <project>` validates a project and prints `file:line: level: message`. It handles the sample's deliberate warnings and the `broken-yaml` fixture.
- `pliego serve --root <dir>` serves the embedded UI and the API. Checks done by hand:
  - `/api/app`, `/api/projects`, `/api/projects/{pid}`, `/api/projects/{pid}/spreads/{sid}` and image files return correct data.
  - Path traversal attempts (`..%2f`, `%2e%2e`, `..%5c`, `C:%5c...`) return **403**.
  - API calls without the session token return **401**. The session cookie is `SameSite=Strict` and no CORS headers are sent.
- The UI has a project list, a spread strip (cover, endpapers, inner spreads), one spread on the canvas with fold, bleed and safe-area guides, a properties / problems / fonts side panel, spread navigation, and the bottom drawer (Images tab working).

## Screenshots (headless Edge, 1600x1000)

| | |
|---|---|
| Project list | ![](screenshots/m1-projects.png) |
| Cover with spine | ![](screenshots/m1-cover.png) |
| Pages 1-2 | ![](screenshots/m1-s01.png) |
| Pages 3-4 | ![](screenshots/m1-s02.png) |

## Automated tests (added 2026-12-15)

- **Go** (`go test ./...`): 70 tests over the M1 packages:
  - `internal/geometry`: page count, spine (formula, table fallback, fixed), wrap / one-piece cover, endpapers, export pixel sizes.
  - `internal/model`: loading `sample-20x15` and `broken-yaml`, missing / unlisted spreads, order and page-count rules, unknown keys and unquoted colours, element normalising, colours, paths, ids, `SaveTo` round trip.
  - `internal/yamlio`: the writer's output is stable when written again, the data survives, one edited value changes exactly one line, comments / key order / flow style / quoting are kept, LF line ends, YAML error lines, `WriteAtomic` writes only when the content changed.
  - `internal/project`: path confinement (including symlinks; on Windows the test falls back to a directory junction), analysis problems, media list, workspace list and cache.
  - `internal/fonts`: the embedded Go fonts, the project font, resolution and fallback, plus a system `.ttf` and a `.ttc` collection. The system-font tests skip when no Arial, DejaVu or Liberation font is installed.
  - `internal/media`: format sniffing, probing the sample images (EXIF orientation, TIFF), orientation, derivatives.
  - `internal/server`: launch token → `SameSite=Strict` HttpOnly cookie, 401 without the cookie, bearer token, Host check (421), no CORS, 403 for `..%2f`, `%2e%2e`, `..%5c`, `C:%5c…` and files outside `images/ assets/ fonts/ import/`, every JSON endpoint, ETags, files, display derivatives, fonts, static files.
  - `cmd/pliego`: `check` exit codes (0 with warnings, 1 with errors, 2 when it cannot read the folder or for wrong usage) and argument errors of `serve`.
- **Browser** (`web/test/`, 46 checks): run them headless with `go run ./internal/devtools/webtest`. It needs Edge or Chrome, but no Node and no npm. It serves `web/`, opens `web/test/` in a headless browser, prints the failures and exits 1 if a check fails. To run them by hand, use `go run ./internal/devtools/webtest -serve`, or `pliego serve --dev-web web` and open `/test/`. Both serve `/test/` and `/dev/` only in that mode.

## Closed on 2026-12-15

- `pliego check` exit code: it already exited 1 on errors (e.g. `broken-yaml`). This is now covered by tests. `pliego check DIR --quiet`, with the flag after the folder, used to fail with exit 2; it now works.
- **YAML error lines** were one line too early for yaml.v3 *parser* errors. yaml.v3 counts those lines from 0. For example, `broken-yaml` was reported at `book.yaml:3`, but the unclosed `{` is on line 4. `yamlio` now corrects the line.
- **Project card cover preview**: the card renders its first spread (the cover) with the shared renderer, as architecture.md describes (`web/js/ui/projects.js`). Before the fix, the render started only from an IntersectionObserver callback, which never fired in some runs (headless Edge, for one), so every card stayed blank. Cards already on screen now start at once. The observer now watches the scrolling list and only handles cards further down. A card whose preview fails shows an icon instead of an empty box.

## Known gaps

- The canonical writer (`yamlio.Encode`) drops blank lines and collapses the spaces before end-of-line comments. Re-saving a *hand-written* file therefore changes more lines than the edit itself. Files the writer produced are stable. This matters from milestone 3 (editing) on.
- On Windows, Go 1.23+ does not follow directory junctions in `filepath.EvalSymlinks`: a path through a junction fails to resolve. Images inside a project folder reached through a junction are reported missing (nothing is served from outside the project either way).
- Cross-compiling works: `GOOS=linux GOARCH=amd64` and `GOOS=darwin GOARCH=arm64` both build. The resulting binaries have not been run on those systems yet.
- The adversarial review step of the build workflow did not run (the importer workflow adds one).
- The importer is milestone 2 (done, see `milestone-2.md`); editing is milestone 3.
- Changed by milestone 2 for the viewer: text line height now includes the font's GDI external leading, and spaces at the end of a centred or right-aligned paragraph count in its last line (format §9.6). The default projects root above the executable needs a `.pliego-root` marker.

## How to run

```
go build -o bin/pliego.exe ./cmd/pliego
bin\pliego.exe serve --root testdata\projects
```

## How to test

```
go vet ./...
go test ./...
go run ./internal/devtools/webtest      # browser checks in web/test/ (headless Edge or Chrome)
```
