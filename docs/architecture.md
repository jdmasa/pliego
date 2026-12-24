# Pliego architecture

Status: **authoritative** for milestone 1. Sections marked *(M2+)* are the plan for later milestones and may be
refined. The project format itself is defined in [project-format.md](project-format.md). The reasons behind
these choices are in [decisions.md](decisions.md).

---

## 1. Shape of the system

```
┌──────────────────── one Go executable "pliego" (CGO_ENABLED=0) ────────────────────┐
│  net/http server                                                                   │
│    /api/*      JSON API (read-only in M1), original files, display derivatives,    │
│                font files                                                          │
│    /*          web UI: plain HTML/CSS/JS ES modules embedded with go:embed         │
│  project I/O: YAML ⇄ model (normalize, validate), derived geometry                 │
│  media: probe, EXIF orientation, browser-displayable derivatives in .cache/        │
│  fonts: project → local system/FotoPrix → Google Fonts → fallback                  │
│  (M2) .PhA importer   (M4) TIFF/PNG/JPEG encoders                                  │
└───────────────▲────────────────────────────────────────────────────────────────────┘
                │ 127.0.0.1 (desktop) or LAN / reverse proxy (server mode)
┌───────────────┴────────────────────────────────────────────────────────────────────┐
│ Browser UI: vanilla JavaScript ES modules, no build step, no npm                   │
│   ONE renderer (Canvas 2D) implementing project-format.md §9, used for the editor  │
│   canvas, navigator thumbnails, full-screen preview and (M4) print export          │
│   SVG overlay for guides, selection and handles                                    │
└────────────────────────────────────────────────────────────────────────────────────┘
```

**Key decision: the browser is the only renderer and Go never draws a page.** Go:
- loads, validates and (from M3) saves YAML;
- serves original bytes and upright, browser-decodable derivatives;
- resolves fonts and supplies their metrics;
- (M4) encodes the pixels the browser renders at print resolution.

What you see is what gets exported, with one text layout and one adjustment pipeline. The rendering rules are normative (format §9), so a Go rasterizer for headless export can be added later without changing the format.

---

## 2. Command line and modes

```
pliego [--root DIR] [--listen ADDR] [--no-browser] [PROJECT_DIR]
        Desktop mode (the default). Serves on 127.0.0.1:<random port>, opens the default browser.
        --root: the projects root (default: $PLIEGO_ROOT, else a "projects" folder next to the executable,
                else one found one or two levels up that holds a .pliego-root file, else <home>/Pliego;
                created if missing).
        --max-upload MB: largest .PhA accepted by the web import (default 4096).
        --max-image-upload MB: largest photo accepted by the editor's upload (M3a, default 200).
        PROJECT_DIR (optional): open that project directly; its parent becomes the root.
pliego serve --root DIR [--listen :8080] [--token-file FILE] [--insecure-no-auth]
        Server mode (Linux server, NAS, container). No browser, projects confined to --root.
pliego check PROJECT_DIR
        Validate a project (format §11). Prints problems as "file:line: level: message".
        Exit code 0 = no errors, 1 = errors, 2 = cannot read.
pliego version
pliego import [--release current|max|base|N] [--force] [--title T] [--root DIR] FILE.PhA [OUT_DIR]
        Import a FotoLibro book (OUT_DIR defaults to <projects root>/<file name>; --force replaces it).
        The same import is in the web UI (projects page: "Import FotoLibro book", or drop a .PhA).
pliego schema                        (M3; prints the JSON Schemas)
```

A user can double-click `pliego.exe` on Windows: with no arguments it starts desktop mode and opens the browser; the console window shows the URL and closing it stops the server. Everything, including importing FotoLibro books, is done in the browser. Idle shutdown and single-instance hand-off arrive in M3.

---

## 3. Go module layout

Module name **`pliego`**, `go 1.25`. Dependencies:
- **`gopkg.in/yaml.v3`**: the YAML Node API, which gives line numbers, comments and in-place edits.
- **`golang.org/x/image`**: TIFF (LZW), BMP and WebP decoding; `draw.CatmullRom` resampling; `font/sfnt` for font tables; `font/gofont` as the embedded fallback font.

There are no other third-party modules. File watching is done by polling `stat`, and the JSON Schema is written by hand.

```
app/
├── go.mod                       module pliego / go 1.25
├── cmd/pliego/main.go           flags, sub-commands, mode selection
├── internal/
│   ├── model/                   format types and rules:
│   │                              Book, SpreadDoc, Element (one struct, Type selects the active fields), Fill,
│   │                              Background, Paragraph, Run, Shadow, Border, Baked; defaults table;
│   │                              Normalize(yaml.Node) → map[string]any (JSON-ready, unknown keys carried through);
│   │                              (M3) Compact(map) → node edits
│   ├── yamlio/                  parse with line/column info; YAML 1.1 boolean and unquoted-'#' detection;
│   │                              node → any conversion; (M3) canonical writer (format §10) and atomic save
│   ├── geometry/                page count, spine width, trim/bleed boxes, page and panel rects, folds, labels,
│   │                              cover `on` origins, export pixel size (format §9.7)
│   ├── check/                   validation rules → []Problem{Level, Code, File, Line, Spread, Element, Message}
│   ├── project/                 root scan, project open, parsed-file cache keyed by (path, size, mtime),
│   │                              rev = first 16 hex digits of sha256(file bytes), path confinement (Resolve)
│   ├── media/                   probe: format, pixel size, EXIF orientation, ICC presence, alpha;
│   │                              display derivatives (upright, browser-decodable) cached in .cache/display/
│   ├── fonts/                   sfnt reading (name IDs 1/2/16/17, OS/2 weight/fsSelection/win metrics, hhea, post),
│   │                              local index (system + FotoPrix dirs, cached in the user cache dir), resolver,
│   │                              substitutes, embedded fallback (gofont); (M2) Google Fonts download
│   ├── server/                  routes (Go 1.22+ ServeMux patterns), JSON errors, auth middleware,
│   │                              Host/Origin checks, static files from web.FS
│   ├── desktop/                 open the browser (rundll32 url.dll,FileProtocolHandler / open / xdg-open), token
│   ├── pha/                     .PhA decoder (Go port of tools/pha_dump.py; read-only)
│   ├── importer/                .PhA → project mapping (format §8.1), report, FotoLibro.db reader
│   ├── edit/                    (M3a, editor.md §4, §6, §8, §9) save pipeline (canonicalise, validate, minimal node
│   │                              edits, text compaction, derived comments, baked rules), spread operations, lock,
│   │                              watcher and SSE hub, photo uploads, file copy
│   ├── library/                 (M3b, layouts.md) user layout library in os.UserConfigDir()/pliego/library (--library, $PLIEGO_LIBRARY) + embedded starter layouts
│   └── export/                  (M4, export.md §13.1) presets.yaml (embedded), settings, plan (mapping geometry,
│                                  cover re-layout, pieces), preflight, job manager, tiff, png (pHYs + sRGB), icc,
│                                  jpeg444/ (vendored stdlib encoder, 4:4:4, q100), export.yaml, zip
├── web/
│   ├── embed.go                 package web; //go:embed index.html css js img → var FS embed.FS
│   ├── index.html
│   ├── css/app.css
│   ├── img/icons.svg
│   └── js/…                     see §6
├── testdata/
│   └── projects/sample-20x15/   hand-written sample project covering every element type (M1 has no importer)
└── docs/
```

Build: `go build -o pliego.exe ./cmd/pliego`. Cross-compile with `GOOS=linux|darwin|windows GOARCH=amd64|arm64 CGO_ENABLED=0`. Nothing else is needed: there is no Node and no web build.

**Model strategy.** Spread and book files are kept as `yaml.Node` trees. `Normalize` walks the tree and does the following:
- fills defaults;
- expands the text simple form into the rich form, with styles fully resolved on runs;
- turns every Fill into an object;
- resolves colours to `#rrggbbaa`;
- copies unknown and `x-` keys through unchanged.

From M3, a save takes normalized JSON back, compacts it (removes defaults, collapses text to the simple form when possible) and applies it to the original node tree. Unknown keys and comments therefore survive (format §7.1).

---

## 4. HTTP API

General rules:
- Everything is JSON (UTF-8), except file and font bytes.
- **JSON uses the YAML key names.** The server returns the **normalized** form: every key is present with its default.
- Keys starting with `_` are derived by the server. From M3 they are ignored when sent back.
- Unknown and `x-` keys appear unchanged. From M3, clients MUST send them back.
- Errors look like this:
  ```json
  {"error": {"code": "not_found", "message": "spread 's99' not found"}}
  ```
  Codes: `bad_request` 400, `unauthorized` 401, `forbidden` 403, `not_found` 404, `misdirected` 421 (bad Host), `yaml_error` 422, `unsupported_media` 415, `internal` 500.
- `{pid}` is the name of a project folder directly under the projects root, path-escaped. It must not contain `/`, `\`, NUL or `..`, and must not start with `.`. A folder is a project when it contains `book.yaml`.
- `{sid}` is a spread id (`[A-Za-z0-9_-]{1,40}`).
- `{path...}` is a project-relative path (`images/04_COLOR.jpg`). It is resolved and confined to the project, and symlinks that escape it are rejected (403).
- Revisions: `rev` = the first 16 hex digits of sha256 of the file bytes. JSON responses carry `ETag: "<rev>"` and honour `If-None-Match` (304).

### 4.1 Milestone 1 contract (read-only viewer)

#### `GET /api/app`
```json
{
  "name": "pliego",
  "version": "0.1.0",
  "format": "1.0",
  "mode": "desktop",
  "read_only": true,
  "projects_root": "<workspace>\\projects"
}
```
`mode` is `"desktop"` or `"server"`. `projects_root` is `null` in server mode, so server paths are not exposed.

#### `GET /api/projects`
```json
{
  "projects": [
    {
      "id": "bookA",
      "title": "Summer holidays",
      "product": "Fotolibro Plus 20x15, Tapa acolchada",
      "page": {"width": 201, "height": 147},
      "page_count": 20,
      "spread_count": 13,
      "cover": true,
      "modified": "2026-12-13T19:05:12Z",
      "problems": {"errors": 0, "warnings": 2},
      "error": null
    }
  ]
}
```
- Lists every immediate subfolder of the root that contains `book.yaml`, sorted by `title` (case-insensitive).
- `modified` is the newest mtime of `book.yaml` and `spreads/*.yaml`.
- If `book.yaml` cannot be parsed, the entry is still listed, with `error: {"code": "yaml_error", "message", "file", "line", "column"}` and the other fields `null`.

#### `GET /api/projects/{pid}`
```json
{
  "id": "bookA",
  "rev": "3be0c4a1d2e5f607",
  "book": {
    "pliego": "1.0", "requires": [], "title": "Summer holidays", "language": "ca",
    "product": {"name": "Fotolibro Plus 20x15, Tapa acolchada", "page_count": {"min": 20, "max": 60, "step": 20}},
    "page": {"width": 201, "height": 147, "bleed": 3, "safe": 10},
    "cover": {"layout": "wrap", "width": 210, "height": 153, "bleed": 6, "safe": 10, "spine": {"base": 7, "per_page": 0.2}},
    "endpapers": {"front": true, "back": true},
    "spreads": ["cover", "endpaper-front", "s01", "s02", "s03", "s04", "s05", "s06", "s07", "s08", "s09", "s10", "endpaper-back"],
    "page_numbers": null,
    "defaults": {"font": "Arial", "size": 12, "color": "#000000ff", "background": "#ffffffff"},
    "export": {"format": "tiff", "dpi": 300, "bleed": true, "single_pages": "spread", "jpeg_quality": 100},
    "x-pha": {"product_id": 38, "cover_id": 7, "source_sha256": "3f9a0c…"}
  },
  "geometry": {"page_count": 20, "spine": 11},
  "spreads": [ SpreadInfo, … ],
  "media": [
    {"path": "images/04_COLOR.jpg", "format": "jpeg", "width": 420, "height": 468, "orientation": 1,
     "icc": false, "alpha": false, "bytes": 106073, "modified": "2022-12-17T20:38:29Z",
     "browser_native": true, "used": 1}
  ],
  "fonts": {
    "faces": [ FontFace, … ],
    "families": [
      {"family": "Komika Text", "status": "project", "used_by": ["cover/e172", "s01/e428"]},
      {"family": "Arial", "status": "system", "used_by": ["cover/e172"]},
      {"family": "Nexa Heavy", "status": "missing", "substitute": "Go", "used_by": ["endpaper-front/e301"]}
    ]
  },
  "problems": [ Problem, … ]
}
```
- `spreads` is in book order. Unlisted spread files come last, with a problem. A listed id whose file is missing gets a SpreadInfo with `error`.
- `media` covers every file under `images/` and `assets/`, plus any other raster file referenced by a spread (`import/baked/…`).
  - `width`/`height` are **upright** (after EXIF orientation).
  - `browser_native` is false for TIFF, BMP, HEIC and CMYK JPEG. Those are served as derivatives (see `display`).
  - `used` counts references. Files that cannot be probed get `"format": "unknown"` and a problem.
- `fonts.families` lists every family referenced by text, page numbers and `defaults.font`. `status` is `project`, `system`, `fotoprix` or `missing`. `substitute` names the family actually used for a missing family.
- Problems from all spreads are included, so the viewer can show a project-wide list.

**SpreadInfo**
```json
{
  "id": "cover",
  "file": "spreads/cover.yaml",
  "type": "cover",
  "label": "Cover",
  "rev": "9c1e4b20aa7d3f11",
  "error": null,
  "trim": [431, 153],
  "bleed": 6,
  "bleed_box": [-6, -6, 443, 165],
  "pages": [
    {"role": "back-cover",  "label": "Back cover",  "number": null, "rect": [0, 0, 210, 153],   "safe": 10},
    {"role": "spine",       "label": "Spine",       "number": null, "rect": [210, 0, 11, 153],  "safe": 0},
    {"role": "front-cover", "label": "Front cover", "number": null, "rect": [221, 0, 210, 153], "safe": 10}
  ],
  "folds": [210, 221],
  "origins": {"back": [0, 0], "spine": [210, 0], "front": [221, 0]},
  "export_px": [5232, 1949]
}
```
- Rect arrays are `[x, y, w, h]` and the bleed box is `[x, y, w, h]`, all in mm.
- `folds` are vertical guide x positions: the fold for `pages`, the spine edges for a cover.
- `origins` appears only on wrap covers.
- For `pages` spreads, `label` is `"Pages 1-2"` and `pages[].number` holds the page numbers. Endpapers have one page with role `endpaper-front`/`endpaper-back`.
- `export_px` uses `book.export` (dpi and bleed) and format §9.7. For endpapers it follows `single_pages`.
- If the file cannot be parsed, `error` is `{"code": "yaml_error", "message", "line", "column"}`. The geometry fields are still filled from `book.yaml` and the type implied by the id or position.

**FontFace**
```json
{
  "id": "f3a91c2e0b7d",
  "family": "Komika Text",
  "weight": 700,
  "style": "normal",
  "source": "project",
  "file": "fonts/KOMTXTB_.ttf",
  "format": "truetype",
  "url": "/api/projects/bookA/fonts/f3a91c2e0b7d",
  "metrics": {"upem": 1000, "win_ascent": 1020, "win_descent": 290, "ascender": 950, "descender": -250,
              "line_gap": 0, "underline_position": -120, "underline_thickness": 50,
              "strike_position": 300, "strike_thickness": 50}
}
```
- Only faces of families the project uses are listed: all faces of each resolved family, plus the fallback faces when any family is missing.
- `source` is `project`, `system`, `fotoprix` or `fallback`. `file` is set only for `project`; local paths are never exposed.
- `format` is `truetype`, `opentype`, `collection` (served as the extracted face) or `woff2`.
- `metrics` are in font units, from the OS/2, hhea and post tables (format §9.6).
- `id` is stable for a given file: the first 12 hex digits of sha256(source + path + face index).

**Problem**
```json
{"level": "warning", "code": "low_resolution", "file": "spreads/s01.yaml", "line": 14,
 "spread": "s01", "element": "e176", "message": "Photo is 70 dpi at this size (300 dpi export); below 150 dpi it will look soft."}
```
- `level` is `error`, `warning` or `info`.
- `code` is a stable identifier: `yaml_error`, `unknown_key`, `missing_file`, `missing_font`, `unquoted_color`, `order`, `unlisted_spread`, `page_count`, `low_resolution`, `text_overflow` (M3; needs the browser layout), `baked_missing`, `border_with_mask`, `unsupported_format`, `unused_image`.

#### `GET /api/projects/{pid}/spreads/{sid}`
```json
{
  "id": "s01",
  "rev": "9c1e4b20aa7d3f11",
  "info": SpreadInfo,
  "spread": {
    "type": "pages",
    "label": null,
    "background": {"mode": "split",
                   "left":  {"kind": "color", "color": "#ffffffff"},
                   "right": {"kind": "image", "image": "assets/backgrounds/kraft.jpg", "fit": "tile", "tile": 40,
                             "zoom": 1, "focus": [0.5, 0.5]}},
    "page_numbers": {"left": true, "right": true},
    "elements": [
      {
        "type": "photo", "id": "e176", "name": null,
        "x": 15.4, "y": 15.3, "w": 152.8, "h": 114.6, "on": null, "rotation": 0, "opacity": 1,
        "src": "images/04_COLOR.jpg", "fit": "fill", "zoom": 1, "focus": [0.5, 0.5], "turn": 0, "flip": null,
        "adjust": {"brightness": 10, "contrast": 0, "saturation": 0, "cyan_red": 0, "magenta_green": 0, "yellow_blue": 0},
        "effect": "none", "redeye": [], "mask": null, "mask_invert": false, "overlay": null, "fill": null,
        "border": null, "shadow": null, "locked": false, "hidden": false,
        "render": "live", "baked": {"file": "import/baked/e176.png", "bbox": [15.4, 15.3, 152.8, 114.6]},
        "x-pha": {"id": 176, "class": "FrameBox", "v": 13},
        "_origin": [0, 0], "_line": 14
      },
      {
        "type": "text", "id": "e428", "name": null,
        "x": 227.1, "y": 54.7, "w": 154.8, "h": 34.3, "on": null, "rotation": 0, "opacity": 1,
        "text": [
          {"align": "left", "list": null, "space_before": 0, "space_after": 0,
           "indent": {"left": 0, "right": 0, "first": 0},
           "style": {"font": "Komika Text", "size": 48, "color": "#000000ff", "bold": true, "italic": false,
                     "underline": false, "strike": false, "highlight": null, "letter_spacing": 0},
           "runs": [
             {"text": "A L'BOOKA LI AGRADA...", "font": "Komika Text", "size": 48, "color": "#000000ff",
              "bold": true, "italic": false, "underline": false, "strike": false, "highlight": null,
              "letter_spacing": 0}
           ]}
        ],
        "valign": "top", "line_height": "normal", "padding": [6, 6, 6, 6], "fill": null, "overflow": "visible",
        "border": null, "shadow": null, "locked": false, "hidden": false,
        "render": "live", "baked": {"file": "import/baked/e428.png", "bbox": [227.1, 54.7, 154.8, 34.3]},
        "x-pha": {"id": 428, "class": "RTFBox", "v": 13},
        "_origin": [0, 0], "_line": 24
      }
    ],
    "x-pha": {"id": 17, "class": "Sheet", "v": 14}
  },
  "problems": [ Problem, … ]
}
```

Normalization rules the client can rely on:
- **Background** is always `{"mode": "whole", "fill": Fill}` or `{"mode": "split", <part>: Fill, …}`, where the parts are `left`/`right` or `back`/`spine`/`front`. Omitted parts are filled with `defaults.background`.
- **Fill** is one of:
  - `{"kind": "color", "color"}`
  - `{"kind": "image", "image", "fit", "tile", "zoom", "focus"}`
  - `{"kind": "gradient", "stops": [[pos, color], …], "angle", "radial"}`

  A pattern is an image with `fit: "tile"`.
- **Colours** are `#rrggbbaa`, lowercase.
- **Text** is always the rich list. Every run carries its fully resolved style. `style` on a paragraph is its resolved paragraph style, used for empty paragraphs and list markers.
- **Element fields**:
  - `padding` is always `[top, right, bottom, left]`.
  - `flip` is `null`, `"h"`, `"v"` or `"hv"`.
  - `_origin` is the spread-space offset of `x, y` (non-zero only for cover elements with `on`).
  - `_line` is the element's line in the YAML file.
- **Element types** that are `x-…` are passed through as written, plus `_origin` and `_line`.

Errors: `404 not_found` if the id is neither listed in `book.yaml` nor present as a file. `422 yaml_error` (with `file`, `line`, `column`) if the file cannot be parsed or is not a valid spread.

#### `GET /api/projects/{pid}/files/{path...}`
- Returns the **original bytes** of a file inside the project.
- Allowed top-level folders: `images/`, `assets/`, `fonts/`, `import/`. Anything else is 403; the YAML files are served only as JSON.
- `Content-Type` comes from the extension, with sniffing as a fallback. The response supports `Range`, `ETag` and `Last-Modified` (`http.ServeContent`), with `Cache-Control: no-cache`.

#### `GET /api/projects/{pid}/display/{path...}?max=N`
Returns an **upright, browser-decodable** version of an image for rendering. Query parameter `max` is the longest side in px: `0` means full size (the default). Other values are rounded up to one of 256, 512, 1024, 2048 or 4096.

Behaviour:
- **Original bytes are served** (`X-Pliego-Display: original`) when the file is JPEG, PNG, GIF or WebP, its EXIF orientation is 1 or absent, it is not CMYK, and `max` is 0 or ≥ its longest side.
- **Otherwise a derivative is served** (`X-Pliego-Display: derived`):
  - EXIF orientation is applied, and the image is resampled with Catmull-Rom.
  - It is encoded as PNG when it has alpha or when `max=0`, and as JPEG quality 90 otherwise.
  - An embedded ICC profile is copied into the derivative (PNG `iCCP` / JPEG APP2), so the browser still colour-manages it.
  - Derivatives are cached in `<project>/.cache/display/<sha1(path)>-<size>-<max>.{png,jpg}` and regenerated when the source size or mtime changes.
- Response headers `X-Pliego-Width` and `X-Pliego-Height` give the upright size of the full image.
- HEIC/AVIF that Go cannot decode → `415 unsupported_media`.

#### `GET /api/projects/{pid}/fonts/{fid}`
Returns the font bytes for a face id listed in `fonts.faces`. A collection (`.ttc`) is served as the single extracted face. `Content-Type` is `font/ttf`, `font/otf` or `font/woff2`, with `Cache-Control: private, max-age=86400`. A face id that is unknown or not used by this project gives 404.

#### Static UI
- `GET /` serves `index.html`.
- `GET /css/*`, `/js/*` and `/img/*` serve the embedded `web/` files, with `Cache-Control: no-cache` plus ETag. There are no hashed file names, because there is no build step.
- Any other non-`/api/` path is 404. The UI uses hash routing (`#/`, `#/p/{pid}`, `#/p/{pid}/{sid}`, `#/p/{pid}/{sid}/preview`), so no SPA fallback is needed.

#### Authentication (M1)
- **Desktop mode.**
  - At start, a random 256-bit token is generated and the browser is opened at `http://127.0.0.1:<port>/?t=<token>`.
  - That request sets the cookie `pliego_session=<token>` (HttpOnly, SameSite=Strict, Path=/) and redirects (303) to `/`.
  - Every `/api/*` request without the cookie gets 401.
  - Every request whose `Host` is not `127.0.0.1:<port>` or `localhost:<port>` gets 421, which prevents DNS rebinding.
- **Server mode.**
  - With `--token-file`, the same cookie flow (`/?t=`) or `Authorization: Bearer <token>` is required.
  - Without a token, `serve` refuses to listen on a non-loopback address unless `--insecure-no-auth` is given.

### 4.2 Later endpoints *(M2+, indicative)*

| milestone | endpoints |
|---|---|
| Start screen: new book (done, [start-screen.md](start-screen.md)) | `GET /api/book-formats` → `{formats, limits}`; `POST /api/projects` `{title, format, pages, width?, height?}` → 201 `{project, title, format, pages}` (CSRF header + same-origin like every write; 422 `invalid` with `field`; never overwrites: a taken folder name gets `-2`, `-3`, …). The body may also carry `endpapers` (bool: first and last page are single pages; default = the format's). |
| Start screen: delete a book (done, [start-screen.md](start-screen.md)) | `DELETE /api/projects/{pid}` → 200 `{project, title, trash, folder}` (CSRF header + same-origin; `trash`/`folder` are empty in server mode). The folder is **moved** to `<root>/.trash/<name>-<yyyymmdd-hhmmss>` (`-2`, `-3` on a clash), never erased; the list ignores `.trash`. 423 `locked` while a live edit session holds the book (unless that session is sent in `X-Pliego-Session`), 404 `not_found` for a folder without `book.yaml`, 403 for links or anything that is not a direct child of the root; `GET /api/app` → `edit.trash_dir` (desktop mode). |
| Editor: endpapers on/off ([editor.md](editor.md) §9.5) | `POST /api/projects/{pid}/endpapers` `{front?, back?, discard?}` with `If-Match` (book rev) and `X-Pliego-Session` → SpreadsChanged + `{endpapers, removed, restored}`; 409 `has_content` when a page that is turned off holds something (resend with `discard: true`). |
| M2 import (done, §4.3) | `GET /api/imports/check`, `POST /api/imports` (multipart upload), `GET` / `DELETE /api/imports/{job}`. Still to come: `POST /api/projects/{pid}/fonts/fetch` `{family}` → Google Fonts download into `fonts/` |
| M3a editing (contract: [editor.md](editor.md) §3, ADR-021…024) | `POST /api/projects/{pid}/session` `{client, label, take_over}` → `{session, mode: edit\|read_only, …}`, `DELETE …/session/{session}`; `GET /api/events?pid=&session=` (SSE: `hello`, `file-changed`, `media-changed`, `lock`, `lock-request`, `lock-lost`); `PUT /api/projects/{pid}/spreads/{sid}` `{spread}` and `PUT …/book` `{book}` with `If-Match: <rev>` → `{rev, changed, …, notes}`, or 409 `conflict` `{current_rev, current}`, or 422 `would_drop_data` / `invalid`, or 423 `locked`; `POST …/spreads` `{after, count}` or `{after, restore}`; `DELETE …/spreads/{sid}?rev=`; `POST …/spreads/reorder` `{order}`; `POST …/images` (multipart, one file, original bytes stored unchanged) → `{path, created, duplicate_of, media}`; `POST …/files/copy` `{from, paths}`; `GET /api/fonts`; `GET …/fonts?family=`. Writes need `X-Pliego-Request` and `X-Pliego-Session` |
| M3b layouts (contract: [layouts.md](layouts.md)) | `GET` / `POST /api/library/layouts`, `PATCH` / `DELETE /api/library/layouts/{id}` (writes: CSRF header + same origin). M3b (later): `GET /api/library/{backgrounds,cliparts,masks}`; `POST …/assets` `{library_item}`; `POST …/fonts/fetch` `{family}`; `GET /api/fs?path=` (desktop folder picker); `fonts-changed` event; heartbeat → idle shutdown |
| Photos from LibrePhotos (done, [librephotos.md](librephotos.md)) | `POST /api/librephotos/albums` `{link}` → `{album, server, title, photos: [{hash, aspect, date, thumb}], videos, account}`; `GET /api/librephotos/albums/{album}/thumbs/{hash}` (proxied, sniffed type); `POST …/albums/{album}/signin` `{username, password, remember}` → `{account}`; `POST …/albums/{album}/signout` → `{account}`; `POST /api/projects/{pid}/librephotos` `{album, hash}` with `X-Pliego-Session` → Uploaded + `{quality: original\|copy\|reduced, width, height}` (same store path as `…/images`). Writes: CSRF header + same origin. Tokens stay in the Pliego process; never in answers, logs or books |
| M4 export (contract: [export.md](export.md) §9) | `GET /api/export-presets`; `POST /api/projects/{pid}/export-plan` `ExportSettings` → `Plan` (renders, mapped docs, outputs, preflight); `POST /api/projects/{pid}/exports` `{settings, plan_hash, confirmed}` → 202 `{job, plan}`; `GET /api/projects/{pid}/exports`; `GET /api/exports/{job}`; `PUT /api/exports/{job}/renders/{n}/rows?y=&h=` (raw RGBA band) → 204; `POST /api/exports/{job}/renders/{n}/done` → `{n, outputs, status}`; `POST /api/exports/{job}/finish`; `DELETE /api/exports/{job}`; `GET /api/projects/{pid}/exports/{name}/zip` (both modes); `POST /api/projects/{pid}/exports/{name}/open` (desktop mode only). Non-GET calls need `X-Pliego-Request` (ADR-019) |

### 4.3 FotoLibro import (M2)

All four endpoints use the normal session cookie / bearer token. The two state-changing ones also need the header
`X-Pliego-Request` (any value), and a request whose `Origin` is not this server is refused (403): a cross-site page
cannot add that header without a CORS preflight, which is never granted.

- `GET /api/imports/check?name=TITLE` → `{"title", "folder", "exists", "suggestion", "max_upload"}`. `folder` is the
  safe folder name for the title; `suggestion` is a free `folder-2`, `folder-3`… when it exists.
- `POST /api/imports?name=TITLE&conflict=fail|copy|replace&release=current[&job=ID]` with `multipart/form-data` and one part
  `file` (the `.PhA`). The part is streamed to a temporary file (never held in memory), its signature checked, and
  a background job started → `202 {JobStatus}`. Errors: `409 exists` (`{folder, suggestion}`) when the folder
  exists and `conflict=fail`; `413 too_large` above `--max-upload` (default 4096 MB); `422 not_pha`; `403` without
  the header. `copy` imports into the suggestion; `replace` swaps the old folder out only after the new one is
  complete. The client never sends a server path; the destination is always `<root>/<folder>`. `job` (16-64
  lowercase hex digits, picked by the browser) becomes the job id; a used id gives `409`. When that id was
  cancelled before the upload finished, nothing is imported and the reply is `202` with `state: canceled`.
- `GET /api/imports/{job}` → `JobStatus`:
  ```json
  {"job": "…", "state": "running", "stage": "spreads", "stages": ["reading","photos","spreads","fonts","writing"],
   "done": 7, "total": 25, "progress": 0.52, "title": "bookA", "folder": "bookA", "source": "bookA.PhA", "bytes": 346828800,
   "started": "…"}
  ```
  `project`, `report`, `error` and `finished` appear when set. `state` is `queued` (another import runs; one at a
  time), `running`, `done` (`project` = the new pid, `report` =
  the project's `import/report.yaml` as JSON), `failed` (`error: {code, message}` with a plain message; codes
  `not_pha`, `not_photobook`, `locked`, `damaged`, `io`) or `canceled`. Finished jobs are forgotten after an hour.
- `DELETE /api/imports/{job}` cancels; the temporary upload and any partial project are removed. For a well-formed
  id with no job yet (the upload is still arriving) it records the cancel and answers `{state: "canceled"}`; that
  upload is then dropped, and `GET` on the id also answers `canceled`. The UI asks "Stop importing this book?"
  inside the dialog, cancels, then polls until the job is `canceled`, `failed` or `done` and says which.

`GET /api/app` carries `"import": {"max_upload": <bytes>}`. The UI (`web/js/ui/import.js`) uploads with
`XMLHttpRequest` for the upload percentage, then polls the job.

---

## 5. Font strategy

Families come from text runs, page numbers and `defaults.font`. A face is requested as (family, weight, style): bold = 700, regular = 400.

### 5.1 Resolution order (first hit wins)
1. **Project `fonts/`.** Every font file in the folder is indexed by its own tables, not by its file name.
2. **Local fonts.**
   - System folders:
     - Windows: `%WINDIR%\Fonts` and `%LOCALAPPDATA%\Microsoft\Windows\Fonts` (where Nexa Heavy lives);
     - macOS: `/System/Library/Fonts`, `/Library/Fonts`, `~/Library/Fonts`;
     - Linux: `/usr/share/fonts`, `/usr/local/share/fonts`, `~/.local/share/fonts`, `~/.fonts`.
   - FotoPrix folders: `%APPDATA%\FotoPrix\FotoLibro\Fonts` (Komika Text, SF Comic Script, …) and `%ProgramFiles%\FotoPrix\FotoLibro\Fonts`.
   - The index is built in the background at start-up and cached in `os.UserCacheDir()/pliego/fonts-index.json`, keyed by (path, size, mtime).
3. **Google Fonts download** *(M2)*.
   - Request `https://fonts.googleapis.com/css2?family=<Family>:ital,wght@0,400;0,700;1,400;1,700` with a non-browser User-Agent, so the API returns TrueType URLs. Then download the `.ttf` files from `fonts.gstatic.com` into the project's `fonts/`. A fallback is the `google/fonts` GitHub repository.
   - Only the family name leaves the machine.
   - The licence (OFL or Apache) is recorded in `fonts/LICENSES.md`.
   - Triggered by the importer for missing families, or by the user from the Fonts panel. M1 does not download (it is read-only).
4. **Fallback with a warning.**
   - First a metric-compatible substitute if one is installed: Arial → Liberation Sans/Arimo, Times New Roman → Liberation Serif/Tinos, Courier New → Liberation Mono/Cousine, Verdana and Tahoma → DejaVu Sans.
   - Otherwise the embedded **Go** fonts (`x/image/font/gofont`, BSD licence).
   - The family is shown as `missing` with its substitute. Affected elements get a badge, and (M4) export requires confirmation.

### 5.2 Matching
- A requested family matches a face when it equals (case-insensitive) one of:
  - the typographic family (name ID 16);
  - the legacy family (ID 1);
  - or "ID16 + ' ' + ID17".
- So "Nexa Heavy" matches family "Nexa", subfamily "Heavy". The weight comes from OS/2 `usWeightClass`, and italic from `fsSelection`.
- Within a family, the face is chosen with the CSS font-matching algorithm. If no italic face exists, the renderer synthesises an oblique (skew −12°). If no bold face exists, the renderer synthesises bold (stroke of 0.03 em). A synthesised style raises a problem.

### 5.3 Copy policy *(M2/M3; M1 never writes)*
- Downloaded open fonts and FotoPrix fonts are copied into `fonts/` when first used. User-installed fonts, such as Nexa Heavy in the per-user folder, are also copied, because the KB says the migration must carry them. All copies get an entry in `fonts/LICENSES.md` with their origin and a "check the licence before sharing this folder" note.
- OS core fonts (Arial, Times New Roman, Verdana, Tahoma, Courier New, Georgia, Trebuchet MS, Comic Sans MS, Wingdings, Segoe *, Calibri) are referenced by name and never copied.

### 5.4 Browser side
- The UI registers each face from `fonts.faces` as `new FontFace("pf-" + id, url(...))` under a **unique alias family**, then waits for `document.fonts.load` before drawing. The renderer chooses the face itself (§5.2), so the browser can never silently substitute another installed font.
- Text metrics for layout come from `FontFace.metrics` (format §9.6). Advances come from `measureText` on the alias family.

---

## 6. Frontend structure (`web/`)

Plain JavaScript ES modules loaded with `<script type="module" src="/js/main.js">`. There is no framework, no build, no npm and no TypeScript; JSDoc comments document types. Canvas 2D draws content, and an absolutely positioned SVG layer on top draws guides, outlines, handles and badges.

```
web/
├── index.html
├── css/app.css                    layout grid: top bar · left navigator · canvas area · bottom drawer (M3) · side panel
├── img/icons.svg                  SVG sprite
└── js/
    ├── main.js                    boot, hash router, error boundary
    ├── api.js                     fetch wrappers → typed results / ApiError {code, message, status}
    ├── util/
    │   ├── dom.js                 tiny h(tag, attrs, ...children) helper, event helpers
    │   ├── units.js               mm ↔ px at a scale, pt ↔ mm
    │   └── color.js               #rrggbbaa parsing, CSS strings
    ├── model/
    │   ├── geometry.js            element matrix, rotated bbox, cover origins, hit tests (mirrors internal/geometry)
    │   └── crop.js                format §5.2 visible-window math, effective dpi
    ├── render/                    format §9, the ONE renderer
    │   ├── renderer.js            renderSpread(ctx, {info, spread, scale, area, quality}, res) → Promise
    │   ├── images.js              ImageBitmap cache keyed by (path, max); picks the smallest display size ≥ needed px
    │   ├── photo.js               photo/image elements: orientation is done server-side; turn/flip, crop, fill, mask
    │   │                            (destination-in), overlay, border
    │   ├── adjust.js              §9.5 compiled to 3 LUTs + optional matrix; runs in adjust-worker.js on ImageData;
    │   │                            results cached per (path, size, adjust hash)
    │   ├── adjust-worker.js
    │   ├── text.js                §9.6 layout (greedy breaking, metrics from the server, Intl.Segmenter graphemes),
    │   │                            then drawing (fillText per run, decorations, synthetic styles)
    │   ├── fill.js                colours, gradients (CSS angle), image fills and tiles, split backgrounds
    │   ├── shadow.js              silhouette → offscreen → blur (ctx.filter where available, else a box-blur ×3 approximation)
    │   ├── baked.js               render: baked
    │   └── fonts.js               FontFace registration with alias families, face matching, load waiting
    ├── ui/
    │   ├── projects.js            project list (cards with a cover thumbnail rendered client-side)
    │   ├── viewer.js              project screen: top bar (title, product, page count, zoom, preview button)
    │   ├── navigator.js           left strip: cover, endpapers and spreads as thumbnails (renderer at ~160 px,
    │   │                            cached by spread rev), current spread highlighted, keyboard ↑/↓
    │   ├── canvas-view.js         spread canvas: fit/zoom/pan, devicePixelRatio, re-render on resize; drop shadow
    │   ├── overlay.js             SVG: trim, bleed tint, safe area, fold/spine (dashed), element outlines on hover,
    │   │                            problem badges (low dpi, missing font, baked, overflow)
    │   ├── inspector.js           read-only properties of the clicked element (M1), becomes palettes in M3
    │   ├── problems.js            project-wide problem list; click → go to the spread and highlight the element
    │   └── preview.js             full-screen preview (Fullscreen API), ←/→/Home/End, Esc, no guides
    ├── editor/                    (M3a, editor.md §10.1) editor.js, doc-store.js, edit-api.js, session.js, events.js,
    │                              save.js (autosave), commands.js, history.js, selection.js, transform.js, handles.js,
    │                              snapping.js, clipboard.js, tools.js, keys.js, frame-tools.js, text-dialog.js (plain
    │                              text, runs kept), upload.js (drag and drop from the OS), spreads.js, drawer-photos.js,
    │                              units.js; (M3b) on-canvas text editing, layouts/backgrounds/cliparts/masks tabs,
    │                              image-editor.js
    └── export/                    (M4) export-dialog.js, export-worker.js (OffscreenCanvas band renderer)
```

**Renderer quality modes.**
- `screen`: display derivatives sized to the needed px, re-rendered when zooming settles.
- `thumb`: 512 px derivatives at most.
- `print` (M4): full-resolution or exact-scale images; adjustments are computed at full size.

---

## 7. Rendering and export strategy

**Screen.** The canvas covers the visible viewport only, at `devicePixelRatio`. Images come from `display/…?max=` at the smallest size that is at least the needed pixels. While panning, the last frame is transformed; a re-render follows when movement stops.

**Pixel pipeline** (all screens and the export follow format §9):
- Adjustments are our own LUT math in a worker, not `ctx.filter`, because CSS filters differ between browsers and Safari lacks them.
- Masks are converted once per (mask, size) to an alpha canvas (luminance → alpha unless the file has alpha). They are applied with `destination-in` on the element's offscreen layer.
- Groups use an offscreen layer only when needed: opacity < 1 together with several layers, a mask, or a shadow.
- Baked rasters are drawn into `baked.bbox` without rotation.

**Export** *(M4; the full contract is [export.md](export.md), decisions in ADR-020)*:
1. The user picks a **preset** (embedded table `internal/export/presets.yaml`, served by `GET /api/export-presets`): generic presets at the book's own size, or provider products (FotoPrix web Fotolibro 20x15, ProBook 21x21) with their own canvas, cover white area, spine formula, safety bands and logo zone. Every value is editable in the dialog.
2. **Go plans, the browser draws.** Go computes the plan: target sizes (format §9.7), the mapping of each spread onto the target canvas (`adapt`/`fill`/`fit`/uniform scale; covers re-laid by panel), the output pieces (one-image or three-image cover) and the server-side preflight. Each render carries a **mapped doc** in the ordinary spread-response shape, so the browser renders it with the unchanged renderer (`web/js/render/*`) and never computes geometry.
3. Photos come as lossless display derivatives at the bucket just above the need (`display/…?max=N&lossless=1`), or the original; the browser's high-quality reduction does the last step (< 2:1). This replaces the earlier exact-scale idea (ADR-020).
4. The browser renders each plan render in **horizontal bands of ≤ 1024 rows** (128-row overlap for shadows), in a module Worker with `OffscreenCanvas` (main-thread fallback), after every font face has loaded. This keeps every canvas under browser limits, even for a 600 dpi cover (11027 × 4925).
5. Each band's `getImageData` is sent as raw RGBA (`PUT …/renders/{n}/rows`). Go assembles the render, composites alpha over white, cuts its outputs and encodes them:
   - **TIFF** (default for generic presets): our own baseline writer. Uncompressed RGB 8-bit, strips, XResolution/YResolution plus ResolutionUnit = inch, and the ICC tag 34675 with a compact sRGB profile generated by code.
   - **PNG** (default for FotoPrix, which accepts only PNG/JPEG): stdlib encoder plus `sRGB`, `gAMA`, `cHRM` and `pHYs` chunks (no `iCCP`, which PNG forbids together with `sRGB`).
   - **JPEG**: a vendored copy of the stdlib `image/jpeg` encoder (BSD licence kept) changed to 4:4:4 sampling, quality 100, a JFIF density in dpi and an APP2 ICC profile.
6. Output goes to `<project>/exports/<YYYYMMDD-HHMMSS>-<preset id>/NN_<spread-id>.<ext>` (`00_cover.png` or `00a_cover-back`/`00b_cover-spine`/`00c_cover-front`, then endpapers, spreads, added blank double pages), plus `export.yaml` with the settings, product geometry, px and cm sizes and sha256 of each file. The result can be downloaded as a ZIP in both modes and, in desktop mode, opened in the file manager.
7. Before rendering, the export waits for every font face. Preflight (missing fonts, empty frames, low dpi at the export size, text overflow, safety bands and gutter, the provider's logo zone, three-image cuts, page count against the product's range with a one-click "add N blank double pages", the mapping used) is listed in plain words and warnings must be confirmed.

**Future headless export.** `pliego export` without a browser needs either a Go rasterizer that implements format §9, or headless Chromium. It is not planned before M4. The normative contract keeps the option open.

---

## 8. Server mode

`pliego serve --root /srv/pliego --listen :8080 --token-file /etc/pliego/token`

- No browser is launched. There is no `/api/fs` and no import from local paths: everything arrives by upload (M2/M3). Projects are only the folders directly under `--root`.
- **Path confinement**: every path is resolved with `filepath.EvalSymlinks` and must stay inside the project folder; otherwise 403.
- TLS is provided by a reverse proxy. `--tls-cert`/`--tls-key` are planned for M3.
- *(M3a)* Single writer per project: a lock file in `.cache/lock` holds the session id (with a heartbeat, so two Pliego processes on one root respect each other), and a second session opens read-only (editor.md §6). Photo uploads are limited by `--max-image-upload` (default 200 MB per photo).
- *(M4)* Exports are downloaded as a ZIP. Concurrency is limited (`--max-jobs`).
- v1 is a single shared workspace with no per-user isolation. Put it behind the proxy's own authentication if several people use it.

---

## 9. Milestone plan

### M1: read-only viewer
**Scope**
- `cmd/pliego` desktop and server modes, and `pliego check`.
- YAML loading with line numbers, normalization, validation, derived geometry.
- Media probe and display derivatives (TIFF, BMP, WebP, EXIF orientation).
- Font index, resolution and fallback (no download).
- The full §4.1 API.
- UI: project list; viewer with navigator, spread canvas (fold, bleed, safe and spine guides), zoom/fit, element outlines and inspector, problems panel, full-screen preview.
- The renderer implements all of format §9 except `redeye`.
- `testdata/projects/sample-20x15/` exercises every element type, `on:` anchoring, masks, shadows, a baked element, an `x-` element and an unknown key.

**Exit criteria**
- The sample renders correctly in Chromium and Firefox.
- `go test ./...` passes: geometry tables, crop math, normalization goldens, path confinement, API handlers.
- `pliego check` reports every seeded mistake.

### M2: `.PhA` importer
**Scope**
- `internal/importer/pha`: a Go port of `tools/pha_dump.py`.
  - Container walk, version-keyed record layouts, release selection.
  - TIEBITMAPRAW → PNG, TIFF passthrough.
  - WPTools markup parser (styles, CharStyleMask/ON, colour names, entities).
- Mapping per format §8.1. Writes `import/` (report, pha-objects, baked, thumbs, records).
- Font copying and Google Fonts download.
- `pliego import`, plus an "Import .PhA" action in the UI.

**Validation**
- Import bookA, BookC, BookB, 2024 and 2023, then compare each live render against its baked raster: crop within 1–6 px, text line counts, rotation sign on the FLP 5°/10° frames, whole spreads against the 160-px thumbnails.
- Elements that fail are marked `render: baked`.
- Track `file-format.md` revisions through `spec_rev`.

### M3: editing
**M3a** (contract: [editor.md](editor.md)):
- Write API with revisions, minimal-edit canonical writer with a no-op for unedited saves, atomic saves, unknown-key preservation tests, one writer per book (others read-only), SSE external-change reload, autosave with a visible status.
- Editor: selection, 8 handles plus rotation, snapping and smart guides, multi-select, copy/paste between spreads and books, numeric and slider rotation/opacity, z-order, lock, undo/redo; editable Properties panel; plain-text edit dialog that keeps formatting.
- Frame palette: pan, zoom, fit, fill, turn, flip, replace, remove.
- Photo upload (drag and drop, Add photos), Photos drawer tab; add, delete and reorder spreads; page count and spine handling.

**M3b** (later):
- On-canvas rich-text editing.
- Bottom drawer with Layouts (done, [layouts.md](layouts.md): save from a page, starter layouts, apply with photo refill), Backgrounds, Cliparts and Masks (embedded starter library plus user library).
- Image editor dialog: adjustments, effects, border, flip.
- Google Fonts download; idle shutdown, single instance.

### M4: export
Contract: [export.md](export.md) (ADR-020).
- Export dialog (everything in the browser) and preflight, band renderer in a worker, lossless display derivatives, TIFF/PNG/JPEG writers with dpi and sRGB, `export.yaml`, ZIP in both modes, Open folder in desktop mode.
- Provider presets as embedded data (generic with/without bleed, single pages; FotoPrix web Fotolibro 20x15 and ProBook 21x21), mapping modes adapt/fill/fit, cover re-layout by panel, one-image or three-image cover.
- Writer conformance tests: TIFF tags, PNG `pHYs`/`sRGB`, JPEG 4:4:4 sampling factors and q100; worked examples of export.md §7 as Go table tests.

---

## 10. Testing

- **Go**: table tests for geometry (FotoLibro Plus spine 7 + 0.2/page, ProBook 9 + 0.4/page, export pixel sizes), crop math (Trim ↔ zoom/focus round trip), normalization goldens (YAML in → JSON out), check rules, path confinement, font name matching, handler tests with `httptest`.
- **Browser**: `web/test/index.html` runs renderer unit checks (crop windows, text breaking on fixed metrics, adjust LUTs) in any browser. The embedded UI never serves it. Headless, with no Node or npm: `go run ./internal/devtools/webtest` (needs Edge or Chrome; exit 1 when a check fails). By hand: `pliego serve --dev-web ./web` and open `/test/`. That mode serves the UI from disk instead of the embedded copy, and also serves `/test/` and `/dev/`, so UI work becomes a save-and-reload loop.
- **Visual** (M2+): renders of imported projects compared with FotoLibro's baked rasters and thumbnails.
