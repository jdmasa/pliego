# Architecture decision records

Short records. Each one gives the context, the decision and its consequences. A new decision supersedes an older one by number.

---

## ADR-001: Base design is the "readable folder" proposal, with grafts (2026-12-13)

**Context.** Three proposals were judged:
- "simple": a readable folder, mm units, one YAML file per spread;
- "fidelity": nothing imported is ever lost;
- "render": a shared Go core compiled to WASM, plus a deterministic Go rasterizer.

**Scoring** (1 = poor, 5 = excellent):

| criterion | simple | fidelity | render |
|---|---|---|---|
| Requirement fit (folder + YAML, originals kept, fixed size, spread export, single Go binary) | 4 | 4 | 3 |
| Hand-editability of the YAML | **5** | 2 | 3 |
| Import fidelity / extensibility | 3 | **5** | 4 |
| Render / export correctness | 3 | 3 | **5** |
| Implementation simplicity for M1 | **5** | 2 | 1 |
| **Total** | **20** | 16 | 16 |

Notes on the scores:
- *simple* loses points for fidelity, because unknown `.PhA` fields have nowhere to go, and for render correctness, because its rules were informal. Its file-name ordering also renames files on every reorder.
- *fidelity* inlines every raw field into the spread files, which makes them hard to read. It also needs a hash-based "pristine" machinery and a large API surface.
- *render* has the best correctness story. But it needs a WASM toolchain plus a HarfBuzz port (`go-text`), a custom CMS and two painters. That conflicts with "no build step, minimal dependencies" and makes M1 the hardest of the three.
- All three assumed TypeScript, Svelte and Vite. That was overridden by ADR-010.

**Decision.** Use *simple* as the base. Graft:
- from *fidelity*:
  - unknown-key preservation and an `x-` namespace;
  - a small `x-pha` link on each element, with the full raw fields in `import/pha-objects.yaml` and undecodable records as `.bin`;
  - dropped provider artefacts recorded, never silent;
  - the `requires` list;
  - an explicit element `type`;
  - spread order in a manifest list;
- from *render*:
  - a **normative rendering contract** (format §9): transform order, crop math, adjustment formulas, text layout rules, paint order and the export pixel-size rounding rule;
  - stable spread ids;
  - win-metrics line height for WPTools parity;
  - effective-dpi preflight thresholds.

**Consequences.** The format is readable and small, yet the import is lossless. A Go rasterizer can be added later because the rules are written down, not implicit in the browser.

## ADR-002: Original files are stored byte for byte (user decision, reaffirmed: "keep original file format")

**Decision.** Photos, cliparts, masks, backgrounds and fonts are kept in their original format with identical bytes:
- no TIFF conversion, recompression, rotation or metadata stripping;
- browser-friendly derivatives (upright, decoded TIFF, resized) exist only in `.cache/` and can be regenerated;
- the only converted pixels are FotoLibro's private `TIEBITMAPRAW` buffers, written as lossless PNG, because they are not a file format;
- TIFF bitmaps found in a `.PhA` are kept as `.tif`;
- masks embedded in a `.PhA` (bookA: a grey LZW TIFF) are kept as-is.

**Consequences.**
- Go must decode TIFF, BMP and WebP for derivatives (`golang.org/x/image`).
- HEIC and AVIF can be stored but not rendered in v1.
- Projects are as large as their photos, so Git LFS is recommended for versioning.

## ADR-003: Spread order lives in `book.yaml`, files have stable ids

**Context.** File-name ordering (`00-cover.yaml`, `03-p03-04.yaml`) reads nicely, but every reorder renames many files, which collides with hand edits and sync tools.

**Decision.**
- `book.yaml: spreads:` is the book order.
- The files are `cover`, `endpaper-front`, `endpaper-back`, and `sNN` for inner spreads. `sNN` is assigned at creation and never renamed.
- The writer annotates the list with page labels as comments.
- Page numbers and page count are derived from the order and never stored.

## ADR-004: Explicit `type`, flat geometry, zoom/focus crop

**Decision.**
- Every element has `type: photo|text|image|shape` (or `x-…`).
- Geometry is flat `x, y, w, h, rotation` (unrotated box, rotation about its centre).
- A photo crop is `zoom` + `focus`, relative to a cover-fit (or contain-fit) base window. This maps losslessly from the `.PhA` Trim, survives frame resizing and is easy to hand-edit.
- Rejected:
  - the key-as-kind style (`- image: path`), because it is ambiguous with future kinds;
  - an absolute source-px window, because it depends on resolution and is awkward to edit.

## ADR-005: Units

**Decision.** Millimetres as floats (0.001 mm precision on write), points for type, degrees clockwise normalised to (−180, 180], opacity 0–1, and `#rrggbb[aa]` colours, always quoted. `.PhA` units (0.1 mm, counter-clockwise degrees, 0–255 opacity, 1/100 pt) convert exactly.

## ADR-006: Cover elements anchor to a panel with `on:`

**Decision.** On wrap covers, an element can say `on: back|spine|front`, so that it follows spine-width changes without being rewritten. Without `on:`, the element spans the cover and stays put, with a warning when the spine changes. The importer and the editor always write `on:`, choosing the panel by the element's centre.

## ADR-007: Extension and versioning

**Decision.**
- `pliego: "1.0"` (major.minor string). Readers refuse another major and preserve unknown minor additions.
- Unknown keys are preserved everywhere. The writer edits YAML node trees in place.
- `x-` keys and `type: x-…` elements are extension space.
- `requires:` lists must-understand features; when one is missing, the project opens read-only.
- Major migrations back up the old YAML to `.cache/`.

## ADR-008: Baked fallback is explicit (`render: live|baked`)

**Decision.**
- Imported elements keep FotoLibro's cached render in `baked: {file, bbox}`.
- The importer sets `render: baked` only when it cannot reproduce the element: a missing font, an unknown class, uncalibrated colour parameters, or a text line-count mismatch.
- A pure move keeps an element baked. Any other edit switches it to `live` after a prompt.
- Rejected: hash-based "pristine" detection. It is invisible to hand editors and fragile.

## ADR-009: The browser is the single renderer; Go encodes

**Context.** The options were:
- A. Browser renders the export in bands, Go encodes.
- B. Shared Go core in WASM plus a Go rasterizer.
- C. Headless Chromium.

**Decision.** Option A. Mitigations against browser variance:
- our own adjustment math (no `ctx.filter`);
- exact-scale image reductions done by Go;
- alias-registered font faces so no substitution can happen;
- format §9 written as a normative contract.

**Consequences.**
- Export needs an open browser tab, in server mode too.
- Chromium and Firefox are the primary targets.
- Headless export (a Go rasterizer implementing §9) stays possible later and is not planned before M4.

## ADR-010: Frontend is vanilla JavaScript ES modules, no build step

**Decision.**
- No npm, bundler, framework or TypeScript. Plain ES modules and CSS are embedded with `go:embed`.
- Canvas 2D draws content, and an SVG overlay draws guides, handles and badges.
- JSDoc documents types.
- `--dev-web` serves the UI from disk during development.

**Consequences.** Anyone can build with just Go. UI state management is hand-written (small modules, explicit render calls). The UI uses only browser APIs that need no polyfill: `FontFace`, `Intl.Segmenter`, `OffscreenCanvas` (optional) and the Fullscreen API.

## ADR-011: Minimal Go dependencies

**Decision.**
- Only `gopkg.in/yaml.v3` and `golang.org/x/image`. The latter covers TIFF/BMP/WebP decoding, resampling, the `sfnt` font tables and the `gofont` fallback.
- No fsnotify (polling `stat` instead), no JSON Schema library (the schema is written by hand), no third-party router (Go 1.22+ ServeMux).
- The JPEG 4:4:4 encoder is a vendored, modified copy of the standard library's.

## ADR-012: Font resolution chain and copy policy

**Decision.**
- Resolution order: project `fonts/` → local system and FotoPrix font folders → Google Fonts download (M2+) → a metric-compatible substitute or the embedded Go fonts, with a warning.
- Faces are matched by their own name tables. Only the family name is sent to Google.
- Copy policy: FotoPrix fonts, downloaded fonts and user-installed fonts are copied into `fonts/`, with origin and licence notes in `fonts/LICENSES.md`. OS core fonts are referenced by name, never copied.

## ADR-013: API mirrors the YAML; the server normalizes

**Decision.**
- JSON uses the YAML key names.
- The server returns the normalized form: defaults filled in, text expanded to fully resolved runs, Fills as objects, colours as `#rrggbbaa`.
- `_`-prefixed keys are derived and read-only.
- Unknown and `x-` keys pass through unchanged.
- From M3, saves use per-file revisions (`If-Match`). A save that would drop on-disk unknown keys gets 422 `would_drop_data`.

## ADR-014: Export defaults

**Decision.**
- Uncompressed TIFF at 300 dpi with bleed. PNG and JPEG (quality 100, 4:4:4) are options.
- One image per spread: the cover is back + spine + front, and endpapers are full-width sheets with the unprinted half white (`single_pages: spread`; `page` is optional).
- Pixel size = `round(mm × dpi / 25.4)` on the exported area. Examples: a 20x15 inner spread is 4819 × 1807, its cover 5232 × 1949.
- An sRGB ICC profile and the dpi are embedded in the files.

## ADR-015: Provider artefacts are dropped but recorded

**Decision.** `%ENVELOPENUMBER%` barcodes, `%LOGO%` and `%PRODUCTMASK%` are not imported as elements. Their raw fields stay in `import/pha-objects.yaml`, and the reason is listed in `import/report.yaml`. `%BACK%` becomes an ordinary spine text element.

## ADR-016: M1 security

**Decision.**
- Desktop mode: bind to `127.0.0.1` on a random port; a 256-bit token in the launch URL is exchanged for an HttpOnly, SameSite=Strict cookie; `Host` must be loopback (421 otherwise), which blocks DNS rebinding.
- Server mode: requires `--token-file`, unless it listens on loopback or is explicitly run with `--insecure-no-auth`.
- All file access is confined to the project folder, with symlinks resolved.

## ADR-017: Open questions carried into the format (tracked, not blocking M1)

All of these are marked provisional in format §8.1, and they are resolved by the FotoLibro test plan (`docs/kb/test-plan.md`):
- the rotation sign for angles other than 90°;
- the crop when EXIF orientation is not 1;
- the ImageFillFlag, Border and FrameRotation semantics;
- the FotoLibro colour-adjustment scale;
- the GradientBox, BrushBox and LayerShadow layouts;
- the import default for undo releases (`base` vs `max`).

Raw fields are kept, so an improved mapping can be re-applied to imported projects.

## ADR-018: FotoLibro colour offsets are a live adjustment, `adjust.red/green/blue` (2026-12-15)

**Context.** Test T11a showed that FotoLibro's FrameBox Red/Green/Blue are additive per-channel offsets on 8-bit
values, out = clamp(in + v, 0, 255), exactly; "brillo" sets all three. None of Pliego's 1.0 sliders (§9.5) can
express that exactly (brightness is a gamma curve, balance is ±0.15).

**Decision.** Add three optional keys to `adjust`: `red`, `green`, `blue`, in 8-bit levels (−255…+255), applied
as step 0 of §9.5 and clamped at once. The importer maps FrameBox Red/Green/Blue onto them one to one, so such
photos stay live and editable. Contrast, Saturation, Monocrome and Negative are still uncalibrated and keep the
baked fallback (ADR-008). This is a minor, additive format change (1.0 readers keep the keys as unknown).

## ADR-019: FotoLibro import from the browser (2026-12-15)

**Context.** Users are not familiar with command lines. They double-click pliego.exe and must be able to import
a `.PhA` book from the browser, in desktop and server mode alike.

**Decision.**
- The only way the UI sends a book is a multipart upload (`POST /api/imports`), streamed to a temporary file and
  removed on success, failure and cancel. The server never takes a path from the client. Limit: `--max-upload`
  (default 4096 MB; FotoLibro books are 4 MB to 2 GB).
- State-changing import requests need the session cookie (SameSite=Strict) **and** the `X-Pliego-Request` header,
  and a foreign `Origin` is refused (CSRF).
- The import runs as a background job; the UI polls `GET /api/imports/{job}` for stage and progress. One import
  runs at a time.
- An existing project name is never overwritten silently: the UI offers "import as a copy" (`name-2`) or
  "replace" with an explicit confirmation (`conflict=copy|replace`).
- The result screen is built from the new project's `import/report.yaml`, the same file `pliego import` prints.
- The default projects root (desktop mode and `pliego import`) is `$PLIEGO_ROOT`, else a `projects` folder next to
  the executable, else a `projects` folder one or two levels up that contains a `.pliego-root` marker file (so an
  unrelated `C:\Users\X\projects` is never adopted), else `<home>/Pliego`.
- Stop is asked inside the dialog (a native `confirm()` would pause the page while the upload goes on). The browser
  picks the job id and sends it with the upload (`job=`), so Stop can cancel the import even before the upload
  response arrives; a cancel for an id whose upload is still arriving makes the server drop that upload. After
  Stop the dialog reads the job's final state and says what really happened ("Nothing was added" only for
  `canceled`).

## ADR-020: Print export with provider presets; Go plans, the browser draws (2026-12-16)

**Context.** Users are not technical and print through a provider's web editor (today FotoPrix web), whose
products differ from the old FotoLibro sizes (Fotolibro Plus 20x15 → Fotolibro 20x15 at 40 × 15 cm; ProBook
19x19 → ProBook 21x21 at 42 × 20.2 cm). FotoPrix accepts only PNG/JPEG, shows its cover as a white area inside a
grey wrap, prints its logo on the back cover and has page ranges (26–170, 40–60). The full contract is
[export.md](export.md).

**Decision.**
- Export runs entirely from the browser (dialog → Check → Export → files, ZIP, Open folder). No CLI in M4.
- **Presets are data**: `internal/export/presets.yaml`, embedded and served by `GET /api/export-presets`. Generic
  presets (spreads with bleed, without bleed, single pages; TIFF default) and provider products (canvas, cover
  white area, hinge, spine formula with rounding, safety bands, gutter, logo zone, page range; PNG default, JPEG
  option, no TIFF for FotoPrix). Every value is editable in the dialog; the server recomputes everything from
  the edited settings.
- **The cover export is the white area only** (user decision): back + hinge + spine + hinge + front. The grey
  wrap is recorded for reference and never exported.
- **Cover layouts**: one image (default for FotoPrix) or three images `00a_cover-back`, `00b_cover-spine`,
  `00c_cover-front` cut from the one cover render, so elements crossing a cut are drawn once and split. By
  default back and front include their hinge, so the pieces side by side equal the one-image cover pixel for
  pixel; "panels without hinges" drops the hinge columns.
- **Mapping onto a different size** (inner pages): `auto` (= `adapt`, reported as a uniform `scale` when the
  aspects match within 0.2 %, as for the old 20x15 spread with bleed onto 40 × 15), `adapt` (scale to fit, photos
  and rect shapes touching an outer trim edge within 0.5 mm grow to the new edge and re-cover-fit, never
  stretched), `fill` (cover, crop), `fit` (contain, background bands). Covers are re-laid **by panel**:
  `k = white area height / source trim height`, each element keeps its offset from the centre of its panel
  (`on:`), spine content is centred on the target spine, outer-edge elements grow.
- **Single source of geometry**: Go computes the plan (target sizes, mapped docs in the ordinary spread-response
  shape, outputs, guides, preflight). The browser draws the mapped docs with the unchanged renderer, so the
  exported pixels equal the dialog's preview at that scale. Small renderer changes only: split backgrounds fill
  `info.bleed_box` (R1), fonts load inside a worker (R2), a lossless image-store mode (R3).
- **Image quality**: photos come as lossless display derivatives at the bucket just above the need (or the
  original), and the browser's high-quality reduction does the last step, below 2:1. This replaces ADR-009's
  "exact-scale image reductions done by Go" bullet: each element has its own scale and crop, and the dialog's
  preview must use the same pixels.
- **Transport**: the worker PUTs raw RGBA bands per render in order; Go assembles one render at a time,
  composites over white, cuts and encodes. Jobs: 1 per project, 2 per server, abandoned after 10 minutes, temp
  folder `exports/.tmp-<job>/` renamed to `exports/<YYYYMMDD-HHMMSS>-<preset>/` at finish. Non-GET calls need the
  `X-Pliego-Request` header (ADR-019). The API never deletes finished exports.
- **sRGB declaration**: TIFF and JPEG embed a code-generated sRGB ICC profile; PNG uses the `sRGB` chunk (plus
  `gAMA`/`cHRM`) instead of `iCCP`, because PNG forbids both together. This replaces the "`pHYs` and `iCCP`"
  wording of the earlier plan.
- **Preflight** is shown in plain English and must be confirmed when it has warnings; errors block. A page count
  below the product's minimum offers "add N blank double pages at the end, in the background colour".

**Consequences.**
- Adding a provider is a YAML edit plus measurements; the numbers are ruler readings (±1 mm) to confirm with a
  test upload ("Vista Previa").
- Two builders can work in parallel against the JSON shapes of export.md §13.4.
- Headless export (ADR-009) stays future work; the plan format is renderer-independent, so a Go rasterizer could
  consume the same mapped docs later.

## ADR-021: Editing saves whole files with minimal node edits, autosaved, never a silent loss (2026-12-19)

**Context.** From M3a the browser edits books. Users are not technical: there is no Save button to forget, and
nothing may be lost. The YAML must stay readable and diff-friendly, keep what Pliego does not understand (ADR-007)
and keep its comments. All imported books were written by Pliego's own encoder and re-encode byte for byte.

**Decision** (contract: [editor.md](editor.md) §4, §7).
- The unit of saving is a file. The browser sends the whole normalized document of a spread (or the book) with
  `If-Match: <rev>`; a different rev on disk is a 409 with the current document.
- The server compares normalized values, not text: an unedited save is a **no-op** (file, rev and mtime untouched).
  Otherwise it edits the parsed node tree **key group by key group**: unchanged groups keep their exact text and
  comments, changed groups are re-encoded canonically, the text keys of a text element form one group compacted as
  the importer writes it. A replaced value inherits its comments.
- Unknown and `x-` keys must come back (422 `would_drop_data`); `_` keys are derived and ignored.
- The output is read back and compared with what was meant before an atomic write (temp, fsync, rename); a writer
  bug can never corrupt a book.
- The browser autosaves each changed file 2 s after its last change (10 s at most), saves at once on Ctrl+S, before
  spread operations and export, when hidden or left, retries with back-off, shows Saved / Saving… / Not saved –
  Retry, keeps a rescue copy in `localStorage` when a save fails, and asks before the tab closes with unsaved work.
- Undo history lives in the browser only (format §1).

**Consequences.** Diffs of imported books show only the edited lines. Hand-written files lose blank lines and
comment alignment on their first changed save (a known encoder limit), never content. The Go builder and the UI
builder work in parallel against editor.md §13.4.

## ADR-022: One writer per book, a lock file with a heartbeat, and server-sent events (2026-12-19)

**Context.** A book can be open in two tabs, in two copies of Pliego on the same folder (desktop and server mode),
and in a text editor or git. Merging concurrent edits is not worth its complexity for a photobook.

**Decision** (editor.md §6).
- One edit session per book, held by one tab; the others open the book read-only and say why. The lock is
  `<project>/.cache/lock` with a heartbeat every 10 s (stale after 30 s), so separate processes respect each other;
  a session lives while its event stream is open plus 20 s.
- **Edit here instead** takes over: the holder in the same process is asked to save and release (5 s), a holder in
  another process loses the lock at its next heartbeat; writes always re-check the lock file (423 otherwise).
- `GET /api/events` (SSE) reports file changes by the app and from outside (a 1 s `stat` poller, no fsnotify,
  ADR-011), photo changes and lock changes. A tab without unsaved changes reloads silently; with unsaved changes
  the user chooses "Keep my version" or "Use the other version".
- Writes need `X-Pliego-Request`, a same-server `Origin` (ADR-019) and the session header.

**Consequences.** No merge logic; a second window is useful for looking. A crashed tab or process blocks editing
for at most 30 s.

## ADR-023: Photo upload keeps originals, dedupes, and refuses formats Pliego cannot draw (2026-12-19)

**Context.** ADR-002 keeps originals byte for byte, and the format allows HEIC/AVIF for storage. Go has no pure-Go
HEIC decoder and Chromium/Firefox cannot draw HEIC, so an uploaded iPhone photo would be an empty frame.

**Decision** (editor.md §8). Uploads go to `images/` under the original (cleaned) name, unchanged, one file per
request (200 MB and 150 megapixels at most by default); a file identical (sha256) to one already in `images/` is not
stored again and the existing path is returned; a different file with the same name gets ` (2)`. JPEG, PNG, TIFF,
GIF, WebP and BMP are accepted; HEIC/HEIF/AVIF are refused with instructions to save as JPEG; anything else is
refused. Pasting from another book copies the referenced files with the same rules (`POST …/files/copy`).

**Consequences.** Every photo in the editor can be drawn and exported. HEIC support can come later without a format
change.

## ADR-024: The editor adds and removes one double page at a time; product page ranges are advice (2026-12-19)

**Context.** Format §6.1 said pages change in multiples of `product.page_count.step`. The imported products are
FotoLibro's (Fotolibro Plus 20x15: 20–60 in steps of 20), but the books are now printed elsewhere (FotoPrix web
Fotolibro 20x15: 26–170). Bringing bookA, BookB and BookC from 20 to 26 pages must be possible in the editor.

**Decision.** The editor adds and deletes one `pages` spread (2 pages) at a time, or N at the end; `product.page_count`
only produces a warning and a sentence in the page count popover; the hard limits are one double page at least and
250 at most. Deleted spread files go to `.cache/deleted/` so Undo restores them byte for byte; new ids never reuse a
number still in that trash. The spine and the cover geometry are derived by the server after every change, and
elements anchored with `on:` follow (ADR-006). Supersedes the "multiples of step" sentence of format §6.1.

**Consequences.** The export's "add N blank double pages" fix and the editor give the same result; the export
preflight keeps checking the provider's range.

## ADR-025: Background colours use the existing format; the book default means "pages without their own colour" (2026-12-24)

**Context.** The Backgrounds tab needs per-page and per-panel colours, a book default and "recent colours". Format
§5.6 already has split backgrounds (`{left, right}` on double pages, `{back, spine, front}` on wrap covers) and
`defaults.background`; an omitted spread background takes the default, and the canonical writer omits a background
equal to the default. So "default for new pages only" cannot be expressed without writing the old colour into every
spread that relies on the default, and saves of `book.yaml` and spread files are independent, so a spread saved before
the book would be compacted against the old default and lose the pinned colour.

**Decision.** No format change. "Use as book default" sets `defaults.background`: new pages and every page without
a colour of its own follow it (the confirmation says how many), pages with their own colour keep it, and only
`book.yaml` is saved. Per-panel cover colours are offered on wrap covers only (the save validation refuses others).
Recent colours are per user in the browser's `localStorage`, not in the project (no UI state in books) and not in the
user library (no new API for a list of 12 colours).

**Consequences.** A hand-written or imported spread that says `background:` with exactly the old default colour is
indistinguishable in memory from an omitted one; it follows the new default on screen until the next reload, where
it shows its explicit colour again. Recent colours do not follow the user to another browser.

## ADR-026: Built-in masks are grey PNG files in the book with stable names; layouts keep them by id (2026-12-24)

**Context.** The Masks tab needs Pliego's own mask shapes. Format §5.2 stores a mask as an image file of the book
stretched to the frame; there is no vector mask or corner radius for photos. A rounded rectangle or heart drawn once
and stretched to any frame would get uneven corners and a squashed heart. Layouts must never refer to files of a book.

**Decision.** No format change. The editor draws a built-in mask at the frame's aspect ratio (longest side 1024 px,
the other rounded to 8 px) and the server stores it, re-encoded as an 8-bit greyscale PNG, at
`assets/masks/pliego-<id>-<W>x<H>.png` through `POST …/masks` (name checked, PNG only, size must match the name, 4 MB,
never overwrites: an existing name is reused). The name is a pure function of the shape and the frame's proportions,
so the editor knows the path before the file exists and stores the file before it commits the change. Layout items
gain `mask: builtin:<id>` (+ `mask_invert`), validated by `internal/library`; the file is made again for the new frame
when the layout is applied. Masks that are files of the book (imported) are still dropped from layouts.

**Consequences.** Any reader of the format draws built-in masks (they are ordinary mask files). A frame resized to
very different proportions stretches its mask until the mask is chosen again. Each frame shape used adds one small
PNG (~5-20 KB) to the book; unused ones stay, like unused photos. Shape ids are permanent: a new design needs a new id.
