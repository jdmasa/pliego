# Editor, first half (milestone 3a): the contract

Status: **authoritative contract for M3a** (2026-12-19). Two builders implement it in parallel: the **Go builder**
(save pipeline, write API, lock, events, uploads, spread operations, fonts list) and the **UI builder** (the
editor in the browser). Change it only by agreement; record every change in §14.

Read with: [architecture.md](architecture.md) §3, §4 (rules, §4.1 shapes), §5.3, §6; [decisions.md](decisions.md)
ADR-003, ADR-006, ADR-007, ADR-008, ADR-009, ADR-013, ADR-016, ADR-019, **ADR-021 to ADR-024**;
[project-format.md](project-format.md) §2, §3, §5, §6, §7, §9, §10; [export.md](export.md) §5.6 (the export reads
the files on disk, so it must see saved edits); `docs/kb/ui-reference.md` (FotoLibro's UI, the model for
where things are).

Contents: 1 scope · 2 what the user does · 3 HTTP API · 4 save pipeline (Go) · 5 worked examples · 6 lock, read-only,
events · 7 autosave · 8 photos · 9 double pages · 10 browser architecture · 11 interactions · 12 UI layout and texts ·
13 division of work · 14 changes during implementation · 15 open points.

---

## 1. Scope

**In M3a:** saving (write API with revisions, canonical minimal-edit writer, atomic writes, unknown/`x-` keys and
comments kept, no-op for unedited saves), one writer per book (others read-only), external-change reload (SSE),
autosave with a visible status, selection and transform of elements on the canvas (move, resize, rotate, snapping
and guides, multi-select, nudge), z-order, lock, delete, duplicate, copy/paste (between spreads and books),
undo/redo, an editable Properties panel (position, size, rotation, opacity, lock, text box style), a plain-text
edit dialog for text boxes, the photo frame tools (pan, zoom, fit/fill, rotate 90°, flip, replace, remove),
photo upload (drag and drop, "Add photos"), the drawer's Photos tab, new empty text boxes and photo frames, and
double pages (add, delete, reorder, page count, spine).

**Not in M3a (M3b, later):** on-canvas rich text, layouts, backgrounds/cliparts/masks drawer tabs, the image editor
dialog (adjustments, effects, borders), Google Fonts download, idle shutdown and single instance. §10.9 lists the
extension points left for them.

**Real data rule.** Never save books in `<workspace>\projects` during development. Copy a book to
`<workspace>\work\editor\root\<book>` and run `pliego --root <workspace>\work\editor\root` for any test that
saves. Repo tests use `testdata/` and generated images only. The four exports under `projects\bookA\exports` and
`projects\2024\exports` stay.

**Users are not technical** (explicit requirement). Everything is done in the browser, in plain English with simple
words; every tool has a tooltip with its keyboard shortcut; nothing is lost silently; FotoLibro's layout is the
reference (§12).

---

## 2. What the user does

1. Opens a book. If no other window edits it, the book is editable at once (no "Edit" button). The top bar shows
   **Saved**.
2. Clicks a photo, text or shape: it gets a frame with 8 handles and a rotation handle. Drags it, resizes it,
   rotates it; guides appear when an edge or centre lines up with a page edge, the fold, the centre, the safe area or
   another item. Arrow keys nudge it.
3. Changes numbers in **Properties** (right panel): position and size in cm, rotation and opacity with a number and
   a slider, **Lock position**; for a text box the font, size, bold/italic/underline, colour, alignment and
   background; for a photo frame the frame tools (move the photo inside the frame, zoom, Fit/Fill, rotate, flip,
   remove the photo).
4. Double-clicks a text box to fix a typo in a simple dialog; formatting stays.
5. Drops photos from a folder onto the window, or clicks **Add photos**. They appear in the **Photos** tab of the
   bottom drawer, marked "unused" until placed. Dragging a photo onto the page makes a new frame; onto a frame it
   replaces the photo.
6. Adds a double page after the current one, deletes one (after a question), drags double pages in the left strip to
   reorder them. The page count and the spine width follow.
7. Undoes and redoes anything with Ctrl+Z / Ctrl+Y. Every change is saved automatically about 2 seconds after the
   last one; **Saving…** then **Saved**. If saving fails the status turns red, **Not saved – Retry**, and Pliego
   keeps trying; closing the window then asks first.
8. **Export for printing** (M4) works on the edited book: the dialog saves first.

---

## 3. HTTP API

### 3.1 Rules (in addition to architecture §4)

- Auth: the existing session cookie / bearer token (ADR-016). **Every non-GET endpoint** below also needs the
  `X-Pliego-Request` header and a same-server `Origin` when one is sent (`csrfOK`, ADR-019); otherwise 403.
- **Writes need the book's edit session** (§6): header `X-Pliego-Session: <session>`. Missing, wrong or expired →
  423 (`locked` or `session_expired`).
- **Revisions.** `rev` = first 16 hex digits of sha256 of the file bytes (as today). Writes to an existing file need
  `If-Match: <rev>` with the **`rev` field** of the last GET or write response (quotes optional; this is not the
  JSON response's `ETag` header, which hashes the body). Missing → 428 `precondition_required`. A different rev on
  disk → 409 `conflict`.
- **Input** is the normalized JSON of architecture §4.1, the same shape the GETs return, with every unknown and `x-`
  key sent back unchanged. Keys starting with `_` (`_origin`, `_line`, at any depth) are ignored.
- **Every write is serialised per book folder** (one mutex per canonical project folder, as the export's busy check),
  so two requests can never interleave on one book.
- New error codes: `precondition_required` 428, `conflict` 409, `would_drop_data` 422, `invalid` 422, `locked` 423,
  `session_expired` 423, `last_spread` 422, `not_pages` 422, `exists` 409, `too_large` 413, `too_many_pixels` 413,
  `unsupported_media` 415, `damaged` 422, `io` 500. Existing: `bad_request`, `not_found`, `yaml_error` 422,
  `forbidden`, `unauthorized`, `internal`.
- Body limits: PUT spread 8 MiB, PUT book 1 MiB, other JSON bodies 1 MiB, one photo `--max-image-upload` (default
  200 MiB).

### 3.2 Endpoints

| method and path | body | answer |
|---|---|---|
| `GET /api/app` | | gains `"read_only": false` and `"edit": {"max_image_upload": 209715200, "autosave_ms": 2000, "max_spreads": 250}` |
| `POST /api/projects/{pid}/session` | `{"client", "label", "take_over"}` | 200 `Session` (§6.2) |
| `DELETE /api/projects/{pid}/session/{session}` | | 204 (idempotent) |
| `GET /api/events?pid={pid}[&session={session}]` | | `text/event-stream` (§6.4) |
| `PUT /api/projects/{pid}/spreads/{sid}` | `{"spread": Spread}` | 200 `SpreadSaved` |
| `PUT /api/projects/{pid}/book` | `{"book": Book}` | 200 `BookSaved` |
| `POST /api/projects/{pid}/spreads` | `SpreadAdd` | 201 `SpreadsChanged` (+ `created`, `docs`) |
| `DELETE /api/projects/{pid}/spreads/{sid}?rev={spread rev}` | | 200 `SpreadsChanged` (+ `deleted`) |
| `POST /api/projects/{pid}/spreads/reorder` | `{"order": [ids]}` | 200 `SpreadsChanged` |
| `POST /api/projects/{pid}/images` | `multipart/form-data`, exactly one part `file` | 201 / 200 `Uploaded` (§8) |
| `POST /api/projects/{pid}/files/copy` | `{"from": pid, "paths": [paths]}` | 200 `{"paths": {old: new}, "created": [new paths]}` |
| `GET /api/fonts` | | 200 `{"ready", "families": [FamilyEntry]}` |
| `GET /api/projects/{pid}/fonts?family=NAME` | | 200 `{"family", "status", "substitute", "faces": [FontFace]}` |

`PUT …/spreads/{sid}`, `PUT …/book`, `POST/DELETE …/spreads…` take `If-Match` (spreads ops: the **book** rev).
`POST …/images` and `POST …/files/copy` need the session but no `If-Match` (they never overwrite).

The `POST …/pages {count}` of the earlier plan is replaced by `POST …/spreads` with `count` (§9).

### 3.3 JSON shapes

**SpreadSaved** (PUT spread):
```json
{"id": "s01", "rev": "5e0b…", "changed": true,
 "info": SpreadInfo, "spread": Spread, "problems": [Problem],
 "notes": [{"code": "baked_to_live", "element": "e1136", "message": "…"}]}
```
- `changed: false` = nothing differed from the file; the file was not touched and `rev` is the old one (§4.6).
- `spread` is the re-normalized saved file (fresh `_line`). Its content equals what was sent except where a `note`
  says otherwise.
- `notes[].code`: `baked_to_live` (the server switched a baked element to `render: live`, §4.8), `ids_written`
  (elements that had no id on disk got one written, §4.5), `font_copied` (`family`; a FotoPrix or user font was
  copied into `fonts/`, architecture §5.3).

**BookSaved** (PUT book): `{"rev", "changed", "book", "geometry": {"page_count", "spine"}, "spreads": [SpreadInfo],
"problems": [Problem]}` (problems = book-level, as in the project GET).

**SpreadAdd** (POST spreads), one of:
```json
{"after": "s10", "count": 1}
{"after": "s04", "restore": "20261219-153000-s05.yaml"}
{"after": "s04", "id": "s05", "spread": Spread}
```
- `after`: the id the new spread(s) follow in book order; `null` = after the last `pages` spread. Must be a `pages`
  spread, or `endpaper-front` / `cover` (to insert first), never `endpaper-back`.
- `count`: 1–50 blank double pages (§9.1).
- `restore`: a trash name from a delete answer (undo of delete, §9.2): the file comes back byte for byte.
- `id` + `spread`: fallback restore when the trash file is gone; `id` must be free; the file is written by the
  canonical writer.

**SpreadsChanged** (all spread operations):
```json
{"book_rev": "…", "book_spreads": ["cover", "endpaper-front", "s01", "…", "endpaper-back"],
 "spreads": [SpreadInfo], "geometry": {"page_count": 26, "spine": 12.2}, "problems": [Problem],
 "created": ["s11", "s12", "s13"], "docs": [SpreadDoc],
 "deleted": {"id": "s05", "after": "s04", "index": 6, "trash": "20261219-153000-s05.yaml", "doc": SpreadDoc}}
```
`spreads` is the full new SpreadInfo list (labels, page numbers and the cover geometry all change with the order
and the page count). `created`/`docs` only on add (`docs` = GET spread responses of the new spreads), `deleted` only
on delete (`doc` = the GET spread response from just before the delete).

**Session**:
```json
{"session": "9f2c…(32 hex)", "mode": "edit", "holder": null}
{"session": null, "mode": "read_only", "reason": "locked",
 "holder": {"label": "Edge", "since": "2026-12-19T15:02:11Z", "here": true}}
```
`reason`: `locked` (another window or another copy of Pliego edits it; `here` = same Pliego process), `requires`
(+ `features: […]`, format §4 `requires`), `book_error` (book.yaml cannot be read).

**Uploaded**: §8.2. **FamilyEntry**: `{"family": "Komika Text", "source": "fotoprix", "faces": [{"weight": 400,
"style": "normal"}, {"weight": 700, "style": "normal"}]}`; `source` is `project` (only in the per-project call),
`system`, `fotoprix` or `fallback`; sorted by family, case-insensitive; `ready: false` while the font index is still
being built (the client asks again after 1 s).

**Errors** (body `{"error": {"code", "message", …}}`):

| code | status | extra fields | when |
|---|---|---|---|
| `conflict` | 409 | `current_rev` (null when the file is gone), `current` (the GET spread response, or `{rev, book}` for the book; null when gone) | the file changed since `If-Match` |
| `would_drop_data` | 422 | `missing: [{"element": "e176" \| null, "path": "x-pha"}]` | the input lacks unknown/`x-` data present on disk (§4.4) |
| `invalid` | 422 | `problems: [{"path": "elements[3].w", "element": "e9", "message"}]` | the input breaks a format rule (§4.3) |
| `yaml_error` | 422 | `file, line, column` | the file on disk cannot be parsed; it is **never** overwritten (format §10) |
| `locked` | 423 | `holder` | no session, or another session holds the book |
| `session_expired` | 423 | | the session timed out (§6.3); the client asks for a new one and retries |
| `last_spread` | 422 | | deleting the only `pages` spread |
| `not_pages` | 422 | | deleting or moving the cover or an endpaper |
| `exists` | 409 | `id` | restoring an id whose file exists |

Messages are plain English and may be shown to the user, but the UI uses its own texts (§12.3) keyed by `code`.

---

## 4. Save pipeline (Go)

Package **`internal/edit`** (new). Entry points (names indicative, signatures binding for the handlers):

```go
func (m *Manager) SaveSpread(pid, sid, ifMatch string, in []byte) (*SpreadResult, error)
func (m *Manager) SaveBook(pid, ifMatch string, in []byte) (*BookResult, error)
func (m *Manager) AddSpreads(pid, ifMatch string, req AddRequest) (*SpreadsResult, error)
func (m *Manager) DeleteSpread(pid, sid, ifMatch, spreadRev string) (*SpreadsResult, error)
func (m *Manager) Reorder(pid, ifMatch string, order []string) (*SpreadsResult, error)
// typed errors: *ConflictError, *DropError, *InvalidError, *yamlio.Error, ErrLastSpread, ErrNotPages, …
```

### 4.1 Steps of `PUT …/spreads/{sid}`

1. Auth, CSRF, session (§6), `{sid}` valid, body ≤ 8 MiB, JSON decoded with `UseNumber`.
2. Take the book's write mutex.
3. Read `spreads/<sid>.yaml`. Missing → 409 `conflict` with `current: null`. `rev(bytes) ≠ If-Match` → 409
   `conflict` with the current GET response.
4. `yamlio.Parse`. Error → 422 `yaml_error` (the file stays as it is).
5. Normalize the disk file with the current book (`model.NormalizeSpread`) → **old**, marshalled to generic JSON.
6. Remove every `_` key from the input → **new**.
7. **Validate** new (§4.3) → 422 `invalid`.
8. **Canonicalise** old and new (§4.2) and compare. Equal → **no-op**: 200 with `changed: false`, the old rev, the
   file untouched (§4.6).
9. **Drop check** (§4.4) → 422 `would_drop_data`.
10. **Baked check** (§4.8): may switch elements to live and add notes.
11. **Apply** new onto the parsed node tree with minimal edits (§4.5), then refresh derived comments (§4.7).
12. `yamlio.Encode` → bytes. **Round-trip check:** parse and normalize the bytes again and compare with new
    (canonicalised); a difference is a writer bug → 500 `internal` ("save check failed"), the file untouched, the
    detail logged.
13. `yamlio.WriteAtomic` (temp file in the same folder, write, fsync, rename; on Linux/macOS also fsync the folder,
    best effort; on Windows the rename replaces the file). A failure leaves the old file intact → 500 `io`.
14. Record the written (path, size, mtime, rev) so the watcher does not report it as an outside change (§6.4), then
    broadcast `file-changed` with `by: "app"` and the writer's session.
15. Font copy policy (architecture §5.3) for the families the file now uses → `font_copied` notes.
16. Answer `SpreadSaved` from a fresh `Workspace.Open` (info, problems).

`PUT …/book` follows the same steps with `book.yaml`, `model.NormalizeBook` and the book rules of §4.3.

### 4.2 Canonical values and derived keys

**Ignored on input (derived):** every key whose name starts with `_` (`_origin`, `_line`), at any depth. Nothing
else is ignored: `background.mode`, paragraph `style`, the fully resolved run styles and all default values are
semantic input.

**Canonicalisation** (both sides, before comparing and before writing), by key:
- lengths in mm (`x y w h`, `padding`, `radius`, `border.width`, `stroke.width`, `shadow.x/y/blur`, `indent.*`,
  `tile`, `baked.bbox`) and degrees (`rotation`, `angle`): rounded to 0.001; `rotation` normalised to (−180, 180];
- `zoom`, `focus`, gradient stop positions, `opacity`: 4 decimals; `size`, `letter_spacing`, `space_before/after`:
  2 decimals; `adjust.*`: 3 decimals;
- colours: `#rrggbbaa` lowercase (the normalized form);
- `-0` → `0`; integers and floats compare by value (`12` = `12.0`).

Equality is deep equality of the canonical generic JSON, object key order ignored, array order significant.

### 4.3 Validation (422 `invalid`)

Spread: `type` must equal the disk file's type (a spread cannot change type); `label` string or null;
`background` = `{mode: whole, fill}` or `{mode: split, <parts>}` with the parts of the spread type (§5.6);
`page_numbers` `{left, right}` booleans; `elements` ≤ 2000.

Element: `type` is `photo|text|image|shape|x-…` and **equals the disk element's type** when the id exists there;
`id` matches `[A-Za-z0-9_-]{1,40}` and is unique in the spread; `x, y, rotation` finite; `w, h` finite, > 0 and
≤ 10000; `on` only on wrap covers and one of `back|spine|front`; `opacity` 0–1; `zoom` 0.05–100; `focus` two
finite numbers; `turn` 0/90/180/270; `flip` null/`h`/`v`/`hv`; `fit` allowed for the type (format §5.2/§5.3);
colours `#rrggbbaa`; every path passes `model.ValidRelPath` and resolves inside the project (the file need not
exist: a missing file is a warning in `problems`, as today); `text` is a list of paragraphs with `runs` of
`{text, <style>}`; `size` 0.5–2000 pt; `x-…` elements need only `x, y, w, h` finite (w, h > 0).

Book (PUT book): only `title`, `language`, `product`, `page_numbers`, `defaults`, `export` and unknown/`x-` keys may
differ from the disk; a change to `pliego`, `requires`, `page`, `cover`, `endpapers` or `spreads` is `invalid`
("use the double page tools" for `spreads`; "fixed for the life of the project" for the others).

### 4.4 Unknown and `x-` keys (422 `would_drop_data`)

Every unknown or `x-` key present on disk must be present in the input, at the same place, unless the object that
held it is gone:
- objects are matched by place: the spread root; elements **by id** (an element deleted in the input takes its keys
  with it); nested maps (`background` and its parts, `page_numbers`, `baked`, `border`, `shadow`, `adjust`, `fill`,
  `stroke`, `indent`, the book's maps) by their key in the matched parent;
- inside `text`, paragraph and run identity is unclear after an edit, so the **multiset** of unknown
  `(key, value)` pairs found in paragraphs and runs must be contained in the input's.

The value may change (the editor never changes them; a hand-made client may). `missing[]` lists `{element, path}`
(`path` like `x-pha`, `baked.x-note`, `text[*].x-mark`). The UI never triggers this: it keeps every key it does not
edit (§10.3). Copies made by duplicate/paste drop `x-pha` on purpose (§11.8); that is a new element, not a drop.

### 4.5 Applying edits to the node tree (minimal edits)

The parsed `yaml.Node` tree of the disk file is edited in place, so everything not edited keeps its exact text and
comments. The importer's files are produced by the same encoder, so for them **only the edited lines change**
(measured 2026-12-19: all 241 YAML files of the real books, the samples and `testdata/export` re-encode byte for
byte; `<workspace>\work\editor\rt`).

**Root keys** (`type`, `label`, `background`, `page_numbers`, `elements`, unknown/`x-` keys): a key whose
canonical value is unchanged keeps its nodes. A changed key gets a new value node (§4.5.3); a key whose new value
is the default and that exists on disk is removed; a new non-default key is inserted at its canonical place.

**Elements** (`elements` sequence): the old normalized elements correspond one to one, by index, to the sequence
items (the reader assigns ids to items without a valid id, `model.assignIDs`), so each old id knows its node. The
new sequence is built in input order:
- an id that existed: **its item node is reused** (with its comments) and edited key group by key group (below);
- a new id: a new canonical element node (§4.5.3);
- old ids absent from the input are dropped with their comments.

When the file changes at all, items that had no valid id on disk get `id:` written with their normalized id (note
`ids_written`), so ids stay stable for later loads.

**Key groups of an element.** A group is compared as a whole on its normalized fields; an unchanged group keeps
its nodes untouched, even when they are not canonical (`color: white`, an explicit default).

| group | YAML keys | normalized fields |
|---|---|---|
| each common or kind key | its own key: `type id name on x y w h rotation opacity src fit zoom focus turn flip adjust effect redeye mask mask_invert overlay fill valign line_height padding overflow shape stroke radius border shadow locked hidden render baked` | the same field |
| **text** | `text font size color bold italic underline strike highlight letter_spacing align list space_before space_after` | `text` (all paragraphs and runs) |
| each unknown / `x-` key | its own key | the same key |

A changed group: the group's new canonical pairs replace its old pairs; they take the position of the group's first
existing key, in canonical order (format §10); keys of the group that are no longer needed are removed. A group
with no key on disk is inserted **before the first existing key that comes after it in canonical order** (unknown
and `x-` keys count as coming after every known key); if there is none, it is appended.

**Comments.** A replaced value node inherits the old value node's `LineComment`, `HeadComment` and `FootComment`;
the key node is reused, so a comment on the key survives. Removed keys and elements lose their comments; inside a
regenerated text group, comments below the `text:` key are lost. The top-of-file comment is on the root node and is
always kept.

**Style of nested maps and lists.** A replaced map or list keeps the old node's style (flow or block) when the old
value was also a map or list; otherwise the canonical style applies (format §10: small maps and short lists flow).

`x-…` elements (the whole element is unknown): only `x`, `y`, `w`, `h`, `rotation`, `opacity`, `locked`, `hidden`,
`baked` are editable; each is its own group; everything else must come back unchanged.

#### 4.5.1 Compacting text (the text group)

The text group is regenerated from the normalized paragraphs exactly as the importer writes it
(`internal/importer/text.go`: `styleKeys`, `simple`, `writeText`, `simpleRoundTrips`, `paraNode`, `layKeys`). The
Go builder moves those helpers into `internal/edit` (or a shared package) and makes the importer call them, keeping
the importer's output byte-identical (its tests and the real-book test must still pass). Rules:

1. **Box style** = the style (font, size, color, bold, italic, underline, strike, highlight, letter_spacing) of the
   most characters over all runs; ties: the first. With no characters at all: the first paragraph's `style`.
2. **Box paragraph keys** (`align`, `space_before`, `space_after`): the value of the most paragraphs; ties: the first
   paragraph's.
3. Box-level keys are written only when they differ from `book.defaults` (font, size, color) or from the format
   default (the others).
4. **Simple form** when every paragraph has the box paragraph keys, no `list`, zero `indent`, every run has the box
   style, every empty paragraph's style is the box style, no run contains `\n`, and `simpleRoundTrips` holds:
   `text:` is the paragraphs joined with `\n` (a `|` block when there are several).
5. **Rich form** otherwise: a list; a paragraph is a plain string when it has the box paragraph keys and all its
   runs (merged when adjacent runs share a style) have the box style; otherwise a map with, in this order, the
   paragraph keys that differ, the style keys that differ (empty paragraphs only: their `style`), then `runs`; a
   run is a string when it has the box style (or the paragraph's), else `{text, <keys that differ>}`.
6. Style keys appear in the order `font size color bold italic underline strike highlight letter_spacing`.

**Golden test** (Go builder): for every text element of the real books (read-only, `PLIEGO_REAL_PROJECTS`) and of
`testdata/`, compacting its normalized text and encoding the element gives back the same lines as the file.

#### 4.5.2 Compacting other keys

- **Defaults omitted** (format §5 tables): `rotation 0`, `opacity 1`, `fit` (photo `fill`, image `contain`),
  `zoom 1`, `focus [0.5, 0.5]`, `turn 0`, `flip null`, `adjust` all 0 (each key omitted when 0), `effect none`,
  `redeye []`, `mask null`, `mask_invert false`, `overlay null`, photo/text `fill null`, `valign top`,
  `line_height normal`, `padding [0,0,0,0]`, `overflow visible`, `shape rect`, shape `fill "#000000"`,
  `stroke null`, `radius 0`, `border null`, `shadow null`, `locked false`, `hidden false`, `render live`,
  `baked null`, `name null`, `on null`.
- `padding`: one number when the four sides are equal, else `[top, right, bottom, left]`.
- Colours: `"#rrggbb"` when the alpha is `ff`, else `"#rrggbbaa"`, always double-quoted, lowercase.
- **Fill**: colour → the string; image → `{image: p}` plus `fit`, `zoom`, `focus` when not default; tiled image →
  `{pattern: p, tile: t}` (`tile` omitted when null); gradient → `{gradient: [...], angle, radial}` with stops as
  plain colours when evenly spaced (positions `i/(n−1)`), else `[pos, colour]` pairs; `angle` omitted when it equals
  the reader's default; `radial` omitted when false.
- **background**: `whole` with the colour `defaults.background` → key omitted (removed when present); `whole` →
  the Fill; `split` → a map of the parts that differ from `defaults.background`.
- **page_numbers** (spread): omitted when both are true; else `{left: false}` / `{right: false}` /
  `{left: false, right: false}`.
- **baked**: `{file, bbox}` flow map (plus its unknown keys).
- Numbers: shortest form after rounding (`12`, `15.4`, `-3`, never `12.50`); strings quoted when YAML could misread
  them (the importer's `ystr` rule).

#### 4.5.3 New nodes

New element nodes are block mappings in canonical key order (format §10). New spread files: the derived head
comment (§4.7) plus `type: pages`.

### 4.6 The no-op guarantee

- **Unedited save:** step 8 finds old = new and does nothing: the file keeps its bytes and its mtime, `rev` is
  unchanged, no event is sent. This holds for every file, hand-written or not, because the comparison is on
  normalized values, never on text.
- **Edited save:** only the changed key groups are re-encoded. For files written by Pliego (all imported books) the
  diff is exactly the changed lines (§5). **Known limitation:** for a hand-written file the first changed save also
  drops its blank lines and collapses the spaces before end-of-line comments (milestone-1 known gap of
  `yamlio.Encode`; seen on `testdata/projects/sample-20x15`). The content and the comments survive.
- The UI never sends a file that has no pending change (§7), so in normal use step 8 is a safety net.

### 4.7 Derived comments

The app writes two kinds of position comments (ADR-003); they are refreshed when their file is written:
- `book.yaml`, `spreads:` items: a line comment that is empty or matches `^#\s*pages \d+-\d+$` is set to
  `# pages a-b` for every `pages` spread in order; other comments are left alone; cover and endpapers get none.
- First line of a spread file's head comment, when it matches
  `^# Pages \d+-\d+\. Left page x 0\.\.[0-9.]+, right page x [0-9.]+\.\.[0-9.]+, fold at [0-9.]+\.$` or
  `^# Cover: back [0-9.]+ \+ spine [0-9.]+ \+ front [0-9.]+ mm$`: regenerated with the current numbers (numbers in
  the shortest form). Other head comment lines (e.g. "# Imported from FotoLibro (sheet 17).") are kept.

Reordering, adding and deleting double pages write only `book.yaml` (format §0.4), so the head comment of another
spread file can be stale until that file is next saved. That is accepted: it is a comment.

### 4.8 Baked fallbacks (ADR-008, format §6.4)

An element with `render: baked` stays baked only for a **pure move**. Compared with the disk element, the edit is a
pure move when the only differences are:
- the position: `x`, `y` and `on` changed such that the absolute position moved by (dx, dy), and `baked.bbox`
  moved by the same (dx, dy) in absolute spread space (±0.001 mm), its size unchanged;
- and/or the keys that do not change the drawing: `name`, `locked`, `hidden`, `opacity` (a baked raster is drawn with
  the element's opacity), and its place in the list (z-order).

Anything else (`w`, `h`, `rotation`, the picture, crop, `turn`, `flip`, `adjust`, `effect`, `mask`, text, styles,
`padding`, `fill`, `border`, `shadow`, …) needs `render: live`. **The UI asks first** (§12.3 "Change this item?")
and sends `render: "live"` itself, keeping `baked` so the imported look can come back later. If the server still
receives a non-pure edit with `render: baked` it switches the element to live, keeps `baked`, saves and adds a
`baked_to_live` note (a safety net against a UI bug, never a silent loss of the edit).

For `render: live` elements that keep a `baked` (most imported ones), the UI moves `baked.bbox` along with pure moves
(so switching back later stays in place) and leaves `baked` unchanged for any other edit. Duplicates and pastes
drop `baked` when the element is live (§11.8).

Example: 2023 `s25` e1136 is baked ("FotoLibro contrast setting"). Zooming its crop to 1.2 asks first; the answer
writes `zoom: 1.2` and removes `render: baked` (§5.6). Live drawing applies its `adjust` red/green/blue offsets
(ADR-018) but not FotoLibro's contrast, so the photo may look a little flatter: the question says so.

---

## 5. Worked examples (real files, read-only; the diffs are what the writer must produce)

### 5.1 bookA `s01`: move the text e428 by 10 mm right and 5 mm down

The UI sends the whole spread (normalized, as received) with e428 changed: `"x": 237.1, "y": 59.7`, and, because
e428 keeps a `baked` (live element), `"baked": {"file": "import/baked/e428.png", "bbox": [237.1, 59.7, 154.8, 34.3]}`.
Groups changed: `x`, `y`, `baked`. Diff:
```diff
   - type: text
     id: e428
-    x: 227.1
-    y: 54.7
+    x: 237.1
+    y: 59.7
     w: 154.8
@@
-    baked: {file: import/baked/e428.png, bbox: [227.1, 54.7, 154.8, 34.3]}
+    baked: {file: import/baked/e428.png, bbox: [237.1, 59.7, 154.8, 34.3]}
```
Response `changed: true`, new `rev`; the head comment ("# Pages 1-2. …") already matches and is unchanged.

### 5.2 bookA `s01`: enlarge photo e176 from its bottom-right corner, keeping its shape

w 152.8 → 170, h = 114.6 × 170 / 152.8 = 127.5 (rounded to 0.001), top-left fixed. `zoom`/`focus` stay default (the
crop is relative, format §5.2); `baked` unchanged (live element, not a move). Diff:
```diff
-    w: 152.8
-    h: 114.6
+    w: 170
+    h: 127.5
```

### 5.3 bookA `cover`: drag the title e172 200 mm to the left, onto the back cover

e172 is `on: front` (origin 221 at 20 pages), x 9 → absolute 230; moved to absolute 30; its centre 30 + 95.5 =
125.5 lies in the back panel [0, 210], so the UI writes `on: back`, `x: 30`, `_origin` [0, 0] locally, and moves
`baked.bbox` (relative to `on`) to absolute 30 → `[30, 61.7, 191, 32]`. Diff:
```diff
-    on: front
-    x: 9
+    on: back
+    x: 30
@@
-    baked: {file: import/baked/e172.png, bbox: [9, 61.7, 191, 32]}
+    baked: {file: import/baked/e172.png, bbox: [30, 61.7, 191, 32]}
```

### 5.4 bookA: add 3 double pages at the end (26 pages, FotoPrix's minimum)

`POST /api/projects/bookA/spreads`, `If-Match: <book rev>`, `{"after": "s10", "count": 3}`. Next free number: the
highest `sNN` among `book.spreads`, `spreads/*.yaml` and `.cache/deleted/*-sNN.yaml` is 10 → `s11`, `s12`, `s13`.
`book.yaml`:
```diff
   - s10 # pages 19-20
+  - s11 # pages 21-22
+  - s12 # pages 23-24
+  - s13 # pages 25-26
   - endpaper-back
```
New `spreads/s11.yaml` (s12, s13 alike):
```yaml
# Pages 21-22. Left page x 0..201, right page x 201..402, fold at 201.
type: pages
```
Answer: `created: ["s11", "s12", "s13"]`, `geometry: {page_count: 26, spine: 12.2}` (7 + 0.2 × 26), the cover's
SpreadInfo now `trim: [432.2, 153]`, `origins.front: [222.2, 0]`, `folds: [210, 222.2]`. `cover.yaml` is not
written: its elements are all `on:` and follow. Its head comment still says "spine 11" until the cover is next
saved, then "# Cover: back 210 + spine 12.2 + front 210 mm". `problems` gains the soft `page_count` warning (the old
FotoLibro product takes 20, 40 or 60 pages); nothing is blocked.

### 5.5 2024: move `s05` before `s02`

`POST /api/projects/2024/spreads/reorder`, `{"order": ["cover", "endpaper-front", "s01", "s05", "s02", "s03", "s04",
"s06", …, "s25", "endpaper-back"]}`:
```diff
   - s01 # pages 1-2
+  - s05 # pages 3-4
-  - s02 # pages 3-4
-  - s03 # pages 5-6
-  - s04 # pages 7-8
-  - s05 # pages 9-10
+  - s02 # pages 5-6
+  - s03 # pages 7-8
+  - s04 # pages 9-10
   - s06 # pages 11-12
```
No spread file is written (`s05.yaml` still starts "# Pages 9-10." until it is next saved, §4.7).

### 5.6 2024 `s01`: replace the photo in frame e512 with an uploaded photo

After `POST …/images` answered `images/IMG_0042.jpg`, the drop sets `src` and resets the crop (`fit fill`, `zoom 1`,
`focus [0.5, 0.5]`, `turn 0`, `flip null`, `adjust` 0, `effect none`, `redeye []`), all of which were already defaults:
```diff
-    src: images/IMG-20240112-WA0001.jpg
+    src: images/IMG_0042.jpg
```
`baked` stays (live element; it is FotoLibro's picture of the imported look).

### 5.7 2024: fix typos in text boxes

- `s01` e514 (simple form), "Poblenou." → "Poblenou!": the text group is regenerated, one line changes (shortened
  here with "…"):
  ```diff
  -    text: El dia de Reis! Aquest any … en un apartament llogat al Poblenou.
  +    text: El dia de Reis! Aquest any … en un apartament llogat al Poblenou!
  ```
- `s02` e518 (rich form: three runs, the middle one italic; a second plain paragraph), "s'hi troba..." →
  "s'hi troba…": the dialog keeps the runs (§11.9), the box style is still Nexa Heavy 14, the regenerated group
  equals the old one except that run:
  ```diff
         - runs:
  -          - El Jose viatja a Porto per feina i s'hi troba... el Torres! Mengen
  +          - El Jose viatja a Porto per feina i s'hi troba… el Torres! Mengen
             - {text: ' francesinha', italic: true}
  ```

### 5.8 2023 `s25`: zoom the crop of the baked photo e1136 (copy of the book only)

After "Change this item?" → **Change it**, the UI sends `zoom: 1.2`, `render: "live"`:
```diff
     src: images/IMG-20231207-WA0006.jpg
+    zoom: 1.2
     adjust: {red: 43, green: 43, blue: 43}
-    render: baked
     baked: {file: import/baked/e1136.png, bbox: [18.8, 16.5, 157.4, 118]}
```
(`zoom` goes before `adjust`, the first existing key after it in canonical order.) A pure move of e1136 instead
changes `x`, `y` and `baked.bbox` and keeps `render: baked`.

### 5.9 No-op

GET `bookA/spreads/s01`, then PUT its `spread` unchanged with its `rev`: `changed: false`, same `rev`, the file's
bytes and mtime unchanged, no `file-changed` event. The Go test does this for every spread and `book.yaml` of every
real book on a temporary copy (`PLIEGO_REAL_PROJECTS`, read-only source).

---

## 6. One writer per book, read-only mode, events

### 6.1 Model

- At most **one edit session per book**. A session belongs to one browser tab. The UI asks for it when it opens a
  book; every other tab (or another copy of Pliego on the same folder) opens the book **read-only** and says why.
- The lock is a file `<project>/.cache/lock` (JSON, written atomically), so two Pliego processes on the same root
  respect each other:
  ```json
  {"session": "9f2c…", "client": "4b1e…", "label": "Edge", "server": "<random id of this Pliego process>",
   "os_pid": 11234, "host": "DESKTOP-7", "acquired": "2026-12-19T15:02:11Z", "heartbeat": "2026-12-19T15:04:41Z"}
  ```
- The owning process refreshes the lock every 10 s while the session is alive by touching the file's modification
  time (never rewriting it, §14). A lock whose `heartbeat` and file time are both older than **30 s** is stale and
  may be taken.
- A session is **alive** while its tab keeps the event stream (§6.4) open, and for **20 s** after it closes (a
  reload reconnects in time). Then the session expires and the lock file is removed.
- Before every write the server re-reads the lock file: if it no longer names the session (another process took
  it), the write fails with 423 `locked` and the tab gets `lock-lost`.
- The client id is random per tab and kept in `sessionStorage` (`pliego.client`), so a reloaded tab gets its own
  lock back at once.

### 6.2 Endpoints

- `POST /api/projects/{pid}/session` `{"client": "<16-64 hex>", "label": "Edge", "take_over": false}`:
  - lock free, stale, or held by the same `client` → 200 `{"session", "mode": "edit", "holder": null}`;
  - held by someone else → 200 `{"session": null, "mode": "read_only", "reason": "locked", "holder"}`;
  - book unreadable or `requires` not understood → read-only with that `reason`;
  - `take_over: true` while held: if the holder is a session of this process, the server sends it `lock-request`
    and waits up to **5 s** for it to release (it saves first, §7.4), then grants (a holder that did not answer is
    dropped; its later writes get 423). If the holder is another process, the server overwrites the lock file;
    that process notices within 10 s (heartbeat) and tells its tab `lock-lost`. The answer comes when granted (at
    most 6 s).
- `DELETE /api/projects/{pid}/session/{session}`: release (sent with `fetch(…, {keepalive: true})` on `pagehide`
  and when leaving the book). 204, also for an unknown session.

### 6.3 Write checks

Every write handler calls `edit.Locks.Check(projectDir, session)`: 423 `locked` (no or wrong session, with
`holder`) or 423 `session_expired` (the session timed out). On `session_expired` the UI asks for a new session; if
it gets `edit` it retries the write once, silently; else it turns read-only (§12.3).

### 6.4 Events (`GET /api/events?pid=…&session=…`)

`text/event-stream`, one stream per tab and book; `session` is optional (read-only tabs omit it). Comment line
`: ping` every 15 s. On connect the server sends `hello`. EventSource reconnects by itself; after every `hello` the
client checks the revs it holds (one `GET /api/projects/{pid}`) to catch anything missed.

| event | data | meaning |
|---|---|---|
| `hello` | `{"server", "pid", "session", "lock": {"state", "mine", "holder"}}` | connected |
| `file-changed` | `{"pid", "file": "spreads/s03.yaml", "sid": "s03" \| null, "rev": "…" \| null, "by": "app" \| "outside", "session": "…" \| null}` | a book or spread file changed or disappeared (`rev: null`), by this app (a write through the API; `session` = the writer) or outside (another program, a hand edit, git) |
| `media-changed` | `{"pid", "added": [paths], "removed": [paths], "by"}` | files appeared in or left `images/` (upload, file copy, outside) |
| `lock` | `{"pid", "state": "held" \| "free", "mine", "holder"}` | the lock changed |
| `lock-request` | `{"pid", "from": {"label"}, "deadline_ms": 5000}` | to the holder: another tab wants to edit; save now and release |
| `lock-lost` | `{"pid", "reason": "taken_over" \| "expired"}` | to the old holder: it is read-only now |
| `book-deleted` | `{"pid", "title"}` | the book was moved to the trash: the last event, the stream ends; the editor goes back to the start screen |

**Watcher** (Go, `internal/edit/watch.go`): while a book has at least one stream, poll every 1 s: `stat` of
`book.yaml`, the listing of `spreads/` (name, size, mtime); every 3 s the listing of `images/` (names only). A file
whose (size, mtime) differs from the last seen and from the last write recorded by the app (§4.1 step 14) is an
outside change: read it, compute its rev, broadcast `file-changed` `by: "outside"`. No fsnotify (ADR-011).

**Client reaction to `file-changed`:**
- `by: "app"` with this tab's session → ignore. With another session (this tab is read-only) → reload that file
  (GET) and redraw.
- `by: "outside"`: if this tab has **no unsaved change** to that file → reload it, keep the selection by id, toast
  "“Pages 3-4” was changed outside Pliego and has been reloaded." If it **has** unsaved changes → the conflict dialog
  (§12.3): **Keep my version** saves with `If-Match` = the new rev; **Use the other version** reloads it and clears
  the undo history (toast says so).
- `book.yaml` changed → reload the project (GET project), the navigator and every spread whose rev changed.

---

## 7. Autosave

### 7.1 What is saved

The unit is a file: `book.yaml` or one spread. A command (§10.4) marks the files it touches dirty. A save sends the
**whole current document** of that file (`PUT` with its last rev). Spread operations (§9) are not autosaved: they are
immediate calls, made after a flush of the files they touch.

### 7.2 When

- **2 s after the last change** to a file (debounce), and at the latest **10 s** after its first unsaved change
  during continuous editing; never during a drag (the drag's end is the change).
- **At once:** Ctrl+S; before a spread operation (the files it touches); before **Export for printing** (all files);
  when the tab becomes hidden (`visibilitychange`); before leaving the book (back to All projects); on
  `lock-request`.
- **On `pagehide`:** pending saves are sent with `fetch(…, {keepalive: true})` when the body is under 60 KiB (the
  browser's keepalive limit); and while anything is unsaved or saving, `beforeunload` asks the browser's standard
  "Leave site?" question.

### 7.3 Order and state

- At most one request in flight per file. A change made during a save marks the file dirty again; the next save
  starts when the answer arrives. Each file keeps a change counter; the counter sent with a save tells, when the
  answer comes, whether newer changes exist.
- After a successful save: store `rev`; if no newer change exists, copy `_line` (and nothing else) from the answer
  into the in-memory elements by id; apply the `notes` (`baked_to_live` → set `render: "live"`).
- Overall status (top bar, §12.3): **Saved** (nothing dirty or in flight), **Saving…** (something dirty or in
  flight), **Not saved – Retry** (the last attempt for some file failed), **Read-only**.

### 7.4 Failures (never lose an edit silently)

| answer | what the UI does |
|---|---|
| network error, 5xx | status **Not saved – Retry**; retry after 2, 4, 8, 16, 30, 30… s; the tooltip says when; **Retry** tries now |
| 409 `conflict` | conflict dialog (§12.3) for that file |
| 423 `session_expired` | new session; retry once; else read-only (keeping the unsaved documents, see below) |
| 423 `locked` | read-only banner "taken over" (§12.3) |
| 422 `invalid`, `would_drop_data`, 500 `internal` | **Not saved – Retry** with "Pliego could not save “Pages 3-4” (a problem in Pliego)."; details in the console; no automatic retry |
| 422 `yaml_error` | that spread becomes read-only with the file and line |

**Rescue copy.** Whenever a save fails, and when the tab is hidden while something is unsaved, the unsaved
documents are written to `localStorage` key `pliego.unsaved.<pid>` (`{saved_at, files: {sid|"book": {base_rev,
doc}}}`) and removed after the next successful save of those files. When a book opens and such an entry exists, the
UI offers: "Pliego found changes to this book that were not saved (Pages 3-4, today 15:02). Put them back?"
**Put them back** saves them with `If-Match` = the current revs (like Keep my version); **Throw them away** removes
the entry. When the tab is read-only, the offer waits until the book can be edited here.

---

## 8. Photos: upload, copy, the Photos tab

### 8.1 Rules (format §1 "Images", ADR-002, ADR-023)

- Uploaded photos go to `images/` under their original base name, **bytes unchanged** (no conversion, rotation or
  metadata change). Names are cleaned with the importer's rules (format §8.1 last paragraph; the Go builder exports
  that helper). A different file with the same name (compared case-insensitively) gets ` (2)`, ` (3)`… before the
  extension. Nothing is ever overwritten.
- **Duplicates:** a file whose sha256 equals a file already in `images/` is not stored again; the answer names the
  existing file (`duplicate_of`). Hashes of `images/` are cached in memory by (path, size, mtime).
- **Accepted** (sniffed from the bytes, not the extension): JPEG, PNG, TIFF, GIF, WebP, BMP.
- **Refused** with 415 `unsupported_media` and `format`: HEIC/HEIF/AVIF (`ftyp` brands `heic heix hevc hevx heim
  heis mif1 msf1 avif avis` → `format: "heic"` or `"avif"`): Pliego cannot draw them yet (ADR-023); anything else
  (`format: "unknown"`, or `"pdf"`, `"psd"` when recognised).
- **Limits:** one file per request; at most `--max-image-upload` MB (default 200) → 413 `too_large` `{limit}`; at
  most 150 megapixels after decoding the header → 413 `too_many_pixels` `{megapixels, limit}`; a header that does
  not decode → 422 `damaged`.
- The body is streamed to `images/.upload-<random>.tmp` (hashing while writing), fsynced, checked, then renamed
  under the book's write mutex; on any failure the temp file is removed. Stale `.upload-*.tmp` files are removed when
  a session starts.
- Fonts are not uploaded in M3a.

### 8.2 `POST /api/projects/{pid}/images`

`multipart/form-data` with exactly one part `file` (its filename is the original name). Answers:
```json
201 {"path": "images/IMG_0042.jpg", "created": true, "duplicate_of": null, "original_name": "IMG_0042.jpg",
     "media": {"path": "images/IMG_0042.jpg", "format": "jpeg", "width": 4032, "height": 3024, "orientation": 6,
               "icc": true, "alpha": false, "bytes": 3311020, "modified": "…", "browser_native": false, "used": 0}}
200 {"path": "images/IMG_0042.jpg", "created": false, "duplicate_of": "images/IMG_0042.jpg",
     "original_name": "IMG_0042 copy.jpg", "media": {…}}
```
`media` has the shape of the project's `media` entries (architecture §4.1; upright `width`/`height`). The UI uploads
the files of one drop one by one, two at a time, with `XMLHttpRequest` for the progress. Each upload broadcasts
`media-changed`.

### 8.3 `POST /api/projects/{pid}/files/copy` (paste from another book)

`{"from": "2024", "paths": ["images/IMG_1.jpg", "assets/masks/Mascara07H.tif"]}` (≤ 100 paths; top folders `images/`
and `assets/` only; source and target confined as usual). Each file is copied byte for byte into the same folder
of this book with the same dedupe and naming rules. Answer `{"paths": {"images/IMG_1.jpg": "images/IMG_1 (2).jpg",
…}, "created": ["images/IMG_1 (2).jpg"], "missing": []}`. A missing source is skipped and listed in `missing` (§14).

### 8.4 The Photos tab (drawer)

The drawer's first tab is renamed **Photos** (was Images): an **Add photos…** button (file picker, `multiple`,
`accept` = the accepted types), a filter **All / Not used yet**, the thumbnail size slider, and one tile per file of
`images/` with a **used** count chip or **unused**. "Used" counts the references in the in-memory documents (`src`
of photos and images; all spreads are loaded, §10.2), so it updates as soon as a photo is placed or removed. Tiles
are draggable onto the canvas (§11.6). The other tabs keep their "coming soon" panel, worded "This arrives in a
later version of Pliego."

---

## 9. Double pages

### 9.1 Add

- **Add double page** (navigator, status bar) adds one blank double page **after the current spread**. When the
  cover or the front endpaper is current it becomes the first double page (`after` = that spread); when the back
  endpaper is current it goes before it (`after: null`). The page count popover adds N at the end (`after: null`).
- The new spread is `type: pages` with no background key (it shows `defaults.background`) and no elements, id = the
  next free `sNN` (§5.4). It becomes the current spread.
- Hard limits: at most `max_spreads` (250) `pages` spreads → 422 `invalid`. The product's `page_count` is only
  advice (ADR-024): the status bar and the popover show it; nothing is blocked.
- Undo = delete those spreads (no question); redo = restore them from the trash.

### 9.2 Delete

- Only `pages` spreads; not the last one (`last_spread`). The UI asks (§12.3) unless the spread is empty.
- The UI flushes that spread's pending save, then `DELETE …/spreads/{sid}?rev=<spread rev>` with `If-Match` = the
  book rev. The server moves the file to `.cache/deleted/<YYYYMMDD-HHMMSS>-<sid>.yaml` (`-2`… if taken) and removes
  the id from `book.yaml`. The answer's `deleted` carries the trash name and the old document.
- Undo = `POST …/spreads {"after": deleted.after, "restore": deleted.trash}`, which moves the file back byte for byte
  (same id, same rev); if the trash file is gone (someone cleared `.cache/`), the UI falls back to
  `{"after", "id", "spread": deleted.doc.spread}`.
- The trash is a safety net in `.cache/` (safe to delete, format §1); the API never empties it.

### 9.3 Reorder

Drag a double page's thumbnail in the navigator (only `pages` spreads move; the cover stays first, the front
endpaper second, the back endpaper last), or Alt+↑/↓ on a focused thumbnail. The UI reorders at once and calls
`POST …/spreads/reorder` with the full new order of the listed ids; unlisted spread files are not part of it. On
failure the old order comes back with a message. Undo/redo = reorder back/forward.

### 9.4 Page count and spine

- Page count = 2 × the `pages` spreads (format §4). The spine and the cover geometry are derived by the server; after
  every spread operation the UI replaces `project.spreads`, `project.book.spreads` and `project.geometry` from the
  answer, updates the cover document's `info` (trim, pages, folds, origins) and recomputes each cover element's
  `_origin` from `info.origins[on]`, then redraws. Elements with `on` follow the spine; for cover elements without
  `on` the UI shows "The spine is now 1.22 cm wide. 2 items on the cover are not attached to the back, spine or
  front, so they did not move: check the cover." (format §6.1).
- The status bar shows "26 pages" (a button) and "spine 1.22 cm". The popover: "This book has 26 pages (13 double
  pages)." · the old product's rule when known: "FotoLibro sold this book with 20 to 60 pages, in steps of 20. Your
  print shop may need another number: Export for printing checks it." · **Add [1] double page(s) at the end** ·
  **Delete this double page**.

### 9.5 Single first and last page (endpapers) on or off

Old FotoLibro books and Hofmann have a single page right after the cover and one before the back cover (glued to
the cover, so they show one page, not two). FotoPrix pages are double pages as far as we know. The top bar's
**Book settings** has two switches (front, back) and the hint "Hofmann and FotoLibro use a single page after the
cover and before the back cover." `POST /api/projects/{pid}/endpapers {front?, back?, discard?}` (book `If-Match`,
edit session, like §9.1–9.3):

- **On**: adds `endpaper-front` right after the cover (first when the book has no cover) and/or `endpaper-back` last,
  sets `endpapers: {front, back}` in book.yaml (both on = the default, key left out). The file is `type:
  endpaper-<side>` only, so it is blank in the book's background colour with the fixed page size of the book
  (format §6.1: one page `[0, 0, pw, ph]`). If the trash (`.cache/deleted/`) holds an earlier copy of that page, it
  comes back instead, so off then on is an undo.
- **Off**: moves the file to `.cache/deleted/` (same trash as a deleted double page) and removes it from `spreads`.
  A page with a visible element or a non-white background answers `409 has_content`; the UI asks "Turn this page
  off?" and sends it again with `discard: true`.
- The page count (`pages` spreads only) and the spine of the book do not change: the export counts the single pages
  where the provider does (export.md §5.4). Everything is written in one go with a read-back check; a failure puts
  the files back. 423 `locked` / `session_expired` as for every write.
- New photobook has the same choice (a checkbox; default = what the chosen size uses).

---

## 10. Browser architecture

### 10.1 Modules (`web/js/editor/`, new; all owned by the UI builder)

| module | role |
|---|---|
| `editor.js` | `class Editor`: created by the Viewer when `app.read_only === false`; owns the store, history, selection, save manager, session, events; wires tools, keys, palettes; `flush()`, `destroy()` |
| `doc-store.js` | the in-memory book: `project` (book, spreads infos, media, fonts, geometry) and every spread document, **the same objects the Viewer, navigator, preview and renderer use**; revs; change counters; `changed(sid, ids?)` notifications |
| `edit-api.js` | fetch wrappers for §3 (uses `rawFetch`/`ApiError` from `api.js`; adds `X-Pliego-Request`, `X-Pliego-Session`, `If-Match`); the upload with `XMLHttpRequest` |
| `session.js` | session acquire/release, read-only state, take-over flow, `sessionStorage` client id |
| `events.js` | the SSE client (in mock mode: `openMockEvents` from `web/dev/mock-edit.js`) |
| `save.js` | `SaveManager`: dirty files, debounce, queue, retry, status, conflicts, rescue copy, `flush(files?)` |
| `commands.js` | command constructors (§10.4) |
| `history.js` | undo/redo stacks, transactions, merging |
| `selection.js` | selected ids, hit testing, click/Shift/Ctrl/Alt rules, rubber band |
| `transform.js` | pure geometry: move, resize with a fixed anchor under rotation, rotate, aspect, cover `on` re-expression, crop pan/zoom/turn/flip focus maps (§11) |
| `handles.js` | the SVG handle layer and its pointer interactions (live preview, commit on release, Esc cancels) |
| `snapping.js` | snap targets, nearest-candidate search, guide lines (§11.4) |
| `clipboard.js` | copy/cut/paste/duplicate, `localStorage` `pliego.clipboard`, cross-book file copy |
| `tools.js` | the edit toolbar (§12.1) and the actions behind it (add text box, add photo frame, z-order, lock, delete) |
| `keys.js` | the shortcut table (§11.10), one `onKey(e)` called by `Viewer.onKey` |
| `frame-tools.js` | the photo frame section of Properties and crop mode (§11.5) |
| `text-dialog.js` | the plain-text edit dialog and its run-preserving merge (§11.9) |
| `upload.js` | OS drag and drop over the window, the Add photos picker, the upload queue and its messages |
| `spreads.js` | add/delete/reorder actions, the page count popover, spine messages |
| `drawer-photos.js` | the Photos tab content (used by `ui/drawer.js`) |
| `units.js` | cm ↔ mm, parsing "2,5" and "2.5", formatting |

Changed existing UI files (UI builder): `ui/inspector.js` (becomes the editable Properties panel, read-only when
not editing), `ui/canvas-view.js` (interaction hook, §10.6), `ui/overlay.js` (selection/guides drawing helpers),
`ui/navigator.js` (reorder, add/delete, refresh on change), `ui/drawer.js` (Photos tab), `ui/viewer.js` (creates the
Editor; export flushes first), `css/editor.css` (new), `img/icons.svg` (new icons).

### 10.2 Sharing the document with the viewer and the renderer (ADR-009)

- At open the Editor awaits **all** spread documents (`viewer.loadSpread` for every id; 28 for the ProBooks), so
  copy/paste, used counts and spread operations work everywhere. The documents are the normalized JSON of §4.1;
  commands mutate them **in place**; the renderer, the navigator thumbnails, the preview and the Properties panel
  read the same objects. There is no second model.
- The editor never draws content: the canvas is still `drawSpread` (`render/renderer.js`), so what the editor shows
  is what the export draws (ADR-009). The editor draws only overlays (selection, handles, guides, crop ghost) in the
  SVG layer or a separate overlay canvas.
- The client keeps the derived `_origin` of cover elements current (from `info.origins[on]`) because the renderer
  uses it; the server ignores it.
- The export reads the files: `Viewer` calls `await editor.flush()` before opening the export dialog; the dialog is
  modal, so nothing changes while it is open. The plan then matches the canvas.

### 10.3 Keeping what the editor does not understand

Commands copy elements with `structuredClone` and change only the fields they own. Unknown and `x-` keys, `_line`,
`baked` (except the moves of §4.8), and every field without a UI are carried unchanged. `x-…` elements can be
selected, moved, rotated, resized, locked, hidden, deleted and reordered (format §7.2), nothing else.

### 10.4 Commands and history

```js
/** @typedef {object} Command
 * @property {string} label          plain words for the tooltip: "Move", "Resize", "Delete 2 items", "Add double page"
 * @property {string[]} files        'book' and/or spread ids it touches (marked dirty after do/undo)
 * @property {string|null} sid       the spread to show when it is undone or redone
 * @property {string[]} selBefore    selected ids before
 * @property {string[]} selAfter     selected ids after
 * @property {string} [mergeKey]     consecutive commands with the same key within 1 s merge (nudges, spinners)
 * @property {(s: DocStore) => void | Promise<void>} do
 * @property {(s: DocStore) => void | Promise<void>} undo
 */
```
- **ElementsChange**`(sid, before, after)`: `before`/`after` are `{order: string[], els: Map<id, element|null>}`
  snapshots of only the touched elements plus the element order. Covers move, resize, rotate, every property,
  crop, replace/remove photo, text edits, add, delete, duplicate, paste, z-order, lock. `do` puts the `after`
  clones in place (keeping the other objects), `undo` the `before` clones.
- **SpreadChange**`(sid, beforeFields, afterFields)`: spread-level keys (`label`, `background`, `page_numbers`);
  M3a has no UI for them, but M3b's backgrounds use it.
- **SpreadsAdd / SpreadDelete / SpreadsReorder**: async; they call the server (§9) and apply the answer.
- **Group**`(commands)`: several as one step.
- `history.push(cmd, {applied})`: interactions apply their changes live and push an already applied command (one
  step per drag, slider drag or dialog OK). `transaction(fn)` groups everything pushed inside. Undo/redo **go to the
  spread** of the command, restore its selection, mark its files dirty. History is unlimited for the session and
  is cleared when a file is reloaded with "Use the other version" (§6.4) and when the book is closed. While an async
  command runs, undo/redo wait (buttons disabled). A failed async undo leaves the history as it was and says so.
- Undo/redo buttons' tooltips name the step: "Undo Move (Ctrl+Z)".

### 10.5 Coordinates and units

- **Spread space** (format §3): mm, origin = trim top-left, y down. **Element space:** `x, y` (relative to the
  `on` panel origin on wrap covers: absolute = `x + _origin[0]`, `y + _origin[1]`), unrotated `w × h`, rotation
  clockwise in degrees about the centre, normalised to (−180, 180].
- **Screen ↔ spread:** `CanvasView.clientToMm(cx, cy)` (exists): `mm = bleedBox.xy + (scroll + client − offset) /
  pxPerMm`, `pxPerMm = zoom × 96 / 25.4`. The inverse is `mmToClient`. Pointer deltas become mm deltas by dividing
  by `pxPerMm`.
- **Spread ↔ element local:** subtract the element centre, rotate by −rotation (`model/geometry.js`
  `containsPoint`, `elementMatrix`). Resizing works in local space and converts back (§11.3).
- **Precision:** values are rounded to 0.001 mm and 0.001° when a command is committed (not during the live
  preview); zoom/focus to 4 decimals.
- **UI units:** lengths in **cm** with up to 2 decimals (0.1 mm); input accepts a comma or a point ("2,5" = "2.5").
  Font sizes in pt; rotation in degrees (one decimal); opacity in % (0–100, stored as `pct/100` with 4 decimals).
- **Position fields** are the stored `x, y`: on double pages and endpapers measured from the left/top trim edge of
  the spread ("from the left edge of the double page"); on a cover from the left/top edge of the element's panel
  ("from the left edge of the front cover").

### 10.6 Canvas integration and redraw

- `CanvasView` gains `setInteraction(handler)`: in edit mode pointer events go to the editor's handler first
  (select, drag, rubber band, handles); panning moves to the middle button, Space+drag, the wheel and the
  scrollbars. Without a handler (read-only) it behaves as today (left drag pans, click selects).
- **Redraw:** a change schedules one `paint()` per animation frame (existing `schedule()`). During an interaction
  the canvas paints a cached bitmap of the elements **below** the lowest moving element (and the background), then
  the moving elements and those above them, each frame; the cache is dropped at the end. Requirement: dragging a
  photo on a 2024 spread at fit zoom keeps ≥ 30 frames per second on the development PC; if the full repaint meets
  that, the layer cache may be skipped. Images are requested for the new size after the interaction (existing
  `load()`).
- The navigator thumbnail of a changed spread re-renders 800 ms after its last change (`navigator.refresh(sid)`),
  from the in-memory document.
- `mediaIndex(project)` caches by project object: after an upload the store adds the entry and the index is rebuilt
  (`render/images.js` gets an `invalidateMedia(project)` export; UI builder).

### 10.7 Selection model

- Selection = a list of element ids of the **current spread**; changing spread clears it. The **primary** item is
  the last one clicked (its handles and Properties are shown for a single selection).
- A single selection shows 8 resize handles and a rotation handle; a multiple selection shows each outline plus
  the group's axis-aligned box, and supports move, nudge, delete, duplicate, copy, z-order, lock and opacity (no
  resize or rotate in M3a).
- A locked item can be selected (to unlock it, crop it or edit its text) and shows a lock badge and grey handles;
  it cannot be moved, resized, rotated or deleted. Rubber band and Select all skip locked and hidden items.

### 10.8 Mock development

Until integration the UI builder works with `?mock` (`web/dev/`): `mock-edit.js` (new) answers every §3 route in
memory with the §3.3 shapes (revs = hash of the JSON; real `would_drop_data` and `conflict` logic on the mock
documents), and `openMockEvents(pid, session)` returns an object with `addEventListener`/`close` like EventSource.
Switches: `?mock&readonly` (another window holds the lock), `?mock&fail=save` (saves fail with a network error),
`?mock&conflict` (the next save answers 409), `?mock&slow` (2 s per request). Uploads register their blob in
`mock-api.js` (`registerPicture(path, blob, w, h)`) so `display/` serves it.

### 10.9 Extension points for M3b

- `frame-tools.js` reserves an **Edit image…** button slot (hidden) for the image editor; `text-dialog.js` is opened
  through `editor.editText(el)` so an on-canvas editor can replace it; the drawer has a tab registry
  (`registerDrawerTab({id, label, icon, render})`); layouts/backgrounds use `SpreadChange` and `ElementsChange`;
  library items will arrive through a `POST …/assets` endpoint next to `files/copy`.

---

## 11. Interactions

### 11.1 Selecting

| action | result |
|---|---|
| click an item | select it (top-most visible item under the pointer, locked included) |
| Shift+click or Ctrl+click | add it to / remove it from the selection |
| Alt+click | select the item underneath the selected one (cycles) |
| drag on an empty place (or on a locked item) | rubber band: selects the unlocked, visible items whose rotated box lies fully inside; with Shift/Ctrl adds |
| click an empty place | clear the selection |
| Tab / Shift+Tab | next / previous item in list order |
| Ctrl+A | all unlocked, visible items of the spread |
| Esc | leave crop mode, else cancel a drag in progress (everything returns), else clear the selection |

Hit area: at least 8 CSS px for small items. Drag starts after 3 px of movement.

### 11.2 Moving

- Drag an item (or any selected item: the whole selection moves). Arrow keys nudge **1 mm**, Shift+arrow **10 mm**,
  Alt+arrow **0.1 mm**; consecutive nudges of the same selection within 1 s are one undo step. Without a selection
  the arrows keep changing spread (as today).
- On wrap covers, at the end of a move each item gets `on` = the panel containing its centre (ties: the left one),
  `x, y` and `baked.bbox` re-expressed relative to it, `_origin` updated (ADR-006).
- Every move also moves `baked.bbox` (§4.8).

### 11.3 Resizing and rotating (single selection)

- **Handles:** 4 corners, 4 edge midpoints, constant 9 CSS px squares; the rotation handle is a circle 24 CSS px
  above the top edge's midpoint, in the item's rotated frame. Cursors follow the rotated direction.
- **Resize** works in the item's local (unrotated) space: the pointer delta is rotated by −rotation; the dragged
  edge(s) move; the **opposite corner or edge stays fixed in spread space** (after computing the new `w, h`, `x, y`
  are recomputed so that point does not move). Alt resizes about the centre. Minimum size 1 mm.
- **Aspect:** corner handles keep the aspect for photos, images and `x-` items, and do not for text boxes and shapes;
  Shift inverts that. Edge handles change one dimension.
- **Photo crop after resize:** `zoom` and `focus` are kept (format §5.2), then `focus` is clamped (§11.5).
- **Rotate:** angle = direction from the centre to the pointer, + 90°, normalised; **Shift snaps to 15°** steps;
  without Shift it sticks to 0°, ±90°, 180° within 2°. The tooltip by the pointer shows the angle.
- **Baked items:** the first resize or rotate (or any non-move edit) asks "Change this item?" (§12.3); Cancel
  restores the item.

### 11.4 Snapping and guides

- Candidate lines of the moving selection's axis-aligned box: left, centre, right (x) and top, middle, bottom (y);
  when resizing, only the moving edges.
- Targets: bleed box edges; trim edges; page rects' edges and centres; folds and spine edges (`info.folds`); the
  spread centre; safe-area lines (each page rect inset by its `safe`); the edges and centres of the rotated boxes of
  the other visible items of the spread.
- **Threshold 6 CSS px** (÷ `pxPerMm` in mm). Per axis the nearest target within the threshold wins; ties prefer
  trim/page/fold/spine, then items, then safe lines. The moved position is adjusted by that distance.
- Guides: thin magenta lines (`--guide` colour) across the bleed box at the snapped lines, shown while dragging.
- **Alt** while dragging disables snapping; the toolbar magnet button turns it off and on
  (`localStorage` `pliego.snap`, default on). Rotation does not use these guides.

### 11.5 Photo frames (Properties → Photo, and crop mode)

| tool | effect |
|---|---|
| **Move photo in frame** (hand icon; or double-click the photo; or Alt+drag inside a selected frame) | crop mode: dragging pans the picture; the wheel zooms it; the whole picture is shown faintly outside the frame; Enter, Esc or a click outside ends it; the end of each drag or wheel gesture is one undo step |
| Zoom slider + % field | `zoom` 50 %–400 % on a log slider (the field accepts 5 %–10000 %), about the frame centre (`focus` unchanged, then clamped) |
| **Fill** | `fit: fill`, `zoom 1`, `focus [0.5, 0.5]` ("Fill the frame with the photo") |
| **Fit** | `fit: contain`, `zoom 1`, `focus [0.5, 0.5]` ("Show the whole photo") |
| **Rotate left / right** | the visible picture turns 90°: right adds 90 to `turn` when `flip` is null or `hv`, 270 when it is `h` or `v` (flip applies after turn); `focus` maps right: (fx, fy) → (1 − fy, fx), left: (fy, 1 − fx) |
| **Flip horizontally / vertically** | toggles `h` / `v` in `flip` (null ↔ h, v ↔ hv, …); `focus` maps fx → 1 − fx / fy → 1 − fy |
| **Replace photo** | drop a Photos tile (or an OS file, after upload) onto the frame: `src` = the new path; `fit fill`, `zoom 1`, `focus` centre, `turn 0`, `flip null`, `adjust` 0, `effect none`, `redeye []`; mask, overlay, fill, border, shadow, opacity kept |
| **Remove photo** | `src: null` and the same resets; the empty frame stays (a grey slot with "Drop a photo here") |

**Pan math** (format §5.2): IW × IH = the displayed picture (upright size from `media`, then `turnedSize`); visible
window `vw × vh` from `cropWindow`. A drag of (dx, dy) mm in the frame's local space (pointer delta rotated by
−rotation) changes `fx −= dx · (vw / w) / IW`, `fy −= dy · (vh / h) / IH` (focus is in displayed-picture coordinates,
after flip, so no flip case is needed).

**Clamp** (after pan, zoom, resize): per axis, when the window fits in the picture (`vw ≤ IW`) keep it inside:
`fx ∈ [vw / 2IW, 1 − vw / 2IW]`; when it is larger (zoom below 1, or Fit), keep the picture inside the window:
`fx ∈ [1 − vw / 2IW, vw / 2IW]`. Same for y. So the user never makes an unexpected gap; frames imported with a gap
(bookA e489, zoom 0.594) keep theirs until they are panned.

The section also shows the photo's file name, pixel size and its effective dpi with the existing warning colours.

### 11.6 New items and drops

- **Add photo frame** (toolbar, P): an empty photo frame, 4:3, its width half the page width, centred on the page in
  the middle of the view (the right page of a double page when both are equally visible; the front cover on the
  cover), selected.
- **Add text box** (toolbar, T): width half the page width, height 20 mm, same placement; text "Your text",
  `font` = `defaults.font`, `size` 24, `color` = `defaults.color`; the text dialog opens at once with the text
  selected; Cancel there removes the new box (one undo step either way).
- **Drop a Photos tile on an empty place:** a new photo frame with the photo's aspect (upright, after `turn` 0),
  fitted inside half the page width and 60 % of the page height, centred on the drop point and kept inside the page
  under it; `fit fill`, `zoom 1` (the whole photo shows, cover-fit). **On a frame:** replace (§11.5). **On a
  locked frame:** replace too (content stays editable, format §5.1).
- **Drop OS files** anywhere on the book screen: a full-window overlay "Drop photos to add them to this book";
  after upload, files dropped on a frame fill it (the first file), files dropped on an empty place make frames at
  the drop point (cascaded 5 mm), files dropped elsewhere are only added to Photos. A dropped `.PhA` gets "To import
  a FotoLibro book, go back to All projects."
- New ids: `e` + (highest number among the spread's `e<number>` ids + 1).

### 11.7 Arrange and delete

- **Bring to front / Send to back:** to the end / start of the list. **Forward / Backward:** above / below the next
  item up / down in the list **whose box overlaps** the selection (one list step when none overlaps). A
  multiple selection keeps its internal order.
- **Lock / Unlock** (`locked`); **Delete** (Delete or Backspace): removes unlocked selected items (locked ones stay,
  with the hint "Locked items were not deleted."); toast "Deleted 2 items. Press Ctrl+Z to undo."
- **Duplicate** (Ctrl+D): copies placed 5 mm right and down, selected.

### 11.8 Copy and paste

- **Copy** (Ctrl+C) / **Cut** (Ctrl+X): the selected items (cut skips locked) go to memory and to `localStorage`
  `pliego.clipboard` = `{"pliego_clipboard": 1, "pid", "sid", "spread_type", "page": {width, height}, "origins",
  "elements": [normalized elements], "copied"}`, so another tab or book can paste.
- **Paste** (Ctrl+V): new ids; `x-pha` removed; `baked` removed when `render` is live; positions taken in absolute
  spread mm (from the source origins). Same spread: when an item at the same place exists, offset 5 mm right and
  down (again for each further paste). Another spread: same absolute position, then moved so its centre lies inside
  the target trim box; on a wrap cover `on` is assigned (§11.2). Another book: first `POST …/files/copy` for every
  `src`, `mask`, `overlay` and fill image path (message "Copying 2 photos into this book…"), paths rewritten from the
  answer; `render: baked` items become live with `baked` removed (their raster belongs to the other book), toast
  "1 pasted item is now drawn by Pliego." Sizes stay in mm.
- One undo step per paste.

### 11.9 Plain-text edit dialog (double-click a text box, or Enter)

> Since 2026-12-24 a double-click or Enter edits the text **in place** with a formatting toolbar
> ([text-editing.md](text-editing.md)); this dialog is the toolbar's **Plain text…** fallback.

- A dialog "Edit text" with a large textarea showing the box's text (paragraphs separated by line breaks), **OK**
  (Ctrl+Enter) and **Cancel** (Esc), and the note "Fonts, sizes and colours stay as they are. New text takes the
  style of the text just before it."
- **Run-preserving merge:** the model string M joins paragraphs with `\n` (paragraph break) and keeps soft breaks as
  U+2028; the textarea shows T = M with U+2028 replaced by `\n` (same length, so positions match). On OK the common
  prefix and suffix of T_old and T_new give one changed region; the same region is replaced in M: deleted characters
  leave their runs (empty runs disappear; a paragraph left empty keeps the style of its last run as its `style`),
  inserted characters join the run before the insertion point (the paragraph's first run at its start), an inserted
  `\n` starts a new paragraph that copies the paragraph keys of the one it splits. Text outside the region keeps its
  runs exactly. A soft break typed now becomes a paragraph break (only existing soft breaks survive), which is
  stated in the dialog's tooltip.
- No flattening ever happens, so no warning is needed. Box-wide style changes are made in Properties (§11.11).
- A baked text box asks "Change this item?" first.

### 11.10 Keyboard shortcuts (all shown in tooltips)

| keys | action |
|---|---|
| Ctrl+Z | Undo |
| Ctrl+Y, Ctrl+Shift+Z | Redo |
| Ctrl+S | Save now (the browser's save dialog is prevented) |
| Ctrl+C / Ctrl+X / Ctrl+V | Copy / Cut / Paste |
| Ctrl+D | Duplicate |
| Delete, Backspace | Delete |
| Ctrl+A | Select all |
| Esc | Leave crop mode / cancel the drag / clear the selection |
| Tab, Shift+Tab | Next / previous item |
| Arrow keys | Nudge 1 mm (no selection: previous/next spread, as today) |
| Shift+Arrow / Alt+Arrow | Nudge 10 mm / 0.1 mm |
| Ctrl+] / Ctrl+[ | Forward / Backward |
| Ctrl+Shift+] / Ctrl+Shift+[ | Bring to front / Send to back |
| Ctrl+Shift+L | Lock / Unlock |
| Enter, double-click | Edit text (text box) / Move photo in frame (photo) |
| E, double-click in crop mode | Edit photo… (colours, effects, border, shadow; [photo-adjustments.md](photo-adjustments.md)) |
| T / P | Add text box / Add photo frame |
| Space+drag, middle-button drag | Pan the view |
| Alt (while dragging) | No snapping |
| Shift (while resizing / rotating) | Other aspect rule / 15° steps |
| Page Up / Page Down, Home / End | Previous / next, first / last spread (as today) |
| F, G, 0, 1, +, − | Preview, guides, fit, 100 %, zoom (as today) |

Shortcuts are ignored while typing in a field (`isTypingTarget`), except Ctrl+S (save now). Ctrl+Z/Y in a field are
the field's own undo, not the book's.

### 11.11 Properties panel (`ui/inspector.js`)

Tabs on the right: **Properties** (was Element), Problems, Fonts. Nothing selected: the spread's facts as today plus
"Click an item to change it." Read-only: every field disabled with the read-only banner's reason.

| section | fields |
|---|---|
| (header) | the kind ("Photo frame", "Text box", "Image", "Shape", "Extension item") and, for baked items, "Shown as FotoLibro drew it" |
| Position and size | **X**, **Y** (cm, "from the left/top edge of …", §10.5), **Width**, **Height** (cm, ≥ 0.1), **Keep shape** toggle (chain icon; default on for photos), **Rotation** (number −180…180 + slider), **Opacity** (% number + slider), **Lock position** checkbox ("Locked items can't be moved, resized or deleted.") |
| Photo (photo frames) | §11.5 |
| Text (text boxes) | **Font** (a list: the book's fonts first, then all fonts from `GET /api/fonts`; a missing family shows "(missing)"), **Size** (pt, 4–400, step 0.5), **Bold** / **Italic** / **Underline** toggles, **Colour** (colour picker + hex field), **Align** left/centre/right/justify, **Background**: "None" checkbox or a colour; an **Edit text…** button |
| Multiple items | "3 items selected", Opacity, Lock, and the arrange buttons |

- A text style change applies to **every run and every paragraph `style`** of the box (box-wide in M3a); fields show
  the common value or "Mixed" (empty select, indeterminate toggle). Choosing a family not used by the book loads its
  faces with `GET /api/projects/{pid}/fonts?family=` and registers them (`render/fonts.js` `loadFaces`) before the
  redraw.
- Numbers commit on Enter or leaving the field (Esc restores); ↑/↓ in a field step 0.1 cm (Shift 1 cm), 1° or 1 %;
  a slider shows the change live and is one undo step on release. Invalid input turns the field red and is not
  applied.

---

## 12. UI layout and texts

### 12.1 Layout (FotoLibro's places, ui-reference §1)

```
┌ top bar: Pliego · title/product · [Saved ✓] [Read-only badge] ········ zoom − [slider] + 100 % fit · guides · Export for printing · Preview ┐
├ edit toolbar: ↶ Undo ↷ Redo │ Add photos · Add photo frame · Add text box │ Bring to front · Forward · Backward · Send to back │ Duplicate · Delete │ Lock │ Snap ┤
├ navigator (spreads, drag to reorder, "+ Add double page") │ canvas (handles, guides, crop mode) │ Properties · Problems · Fonts ┤
├ status bar: [26 pages ▾] spine 1.22 cm · 13 spreads │ |◀ ◀ [Pages 3-4] ▶ ▶| 🗑 Delete this double page │ page numbers · book size ┤
└ drawer: Photos · Layouts · Backgrounds · Cliparts · Masks ┘
```
- The read-only banner sits under the edit toolbar across the canvas column; in read-only mode the edit toolbar's
  buttons are disabled (their tooltips say why).
- Thumbnails in the navigator have a "⋯" menu: **Add double page after**, **Delete double page**, **Move earlier**,
  **Move later** (pages spreads only).

### 12.2 Tooltips (examples; every button has one)

"Undo Move (Ctrl+Z)", "Redo (Ctrl+Y)", "Add photos from your computer", "Add an empty photo frame (P)", "Add a text box
(T)", "Bring to front (Ctrl+Shift+])", "Forward (Ctrl+])", "Backward (Ctrl+[)", "Send to back (Ctrl+Shift+[)",
"Duplicate (Ctrl+D)", "Delete (Delete)", "Lock or unlock the position (Ctrl+Shift+L)", "Snap to guides and items
(hold Alt to stop snapping while dragging)", "Move the photo inside the frame (double-click)", "Fill the frame with the
photo", "Show the whole photo", "Rotate the photo left", "Rotate the photo right", "Flip left to right", "Flip top to
bottom", "Remove the photo (the frame stays)", "Add a double page after this one", "Delete this double page".

### 12.3 Texts

**Save status** (top bar):
- **Saved** — tooltip "All changes are saved in the book's folder."
- **Saving…**
- **Not saved – Retry** (red; click = retry now) — tooltips: "Pliego is not reachable. Your changes are kept in this
  window and Pliego tries again in 8 s." / "Pliego could not save “Pages 3-4” (a problem in Pliego). Your changes are
  kept in this window."
- **Read-only**

**Read-only and lock:**
- Banner: "Read-only: this book is open for editing in another window." [**Edit here instead**]
- Another copy of Pliego (`here: false`): "Read-only: this book is open for editing in another copy of Pliego."
  [**Edit here instead**]
- Holder gone (`lock` free): "The other window closed this book." [**Edit here**]
- While taking over: "Asking the other window to save and let go…"; then toast "You can edit this book here now."
- The window that lost it: "This book is now being edited in another window. Everything you did here was saved."
  [**Edit here instead**] — or, when something could not be saved: "This book is now being edited in another
  window. Your last changes here could not be saved." [**Edit here instead**]
- `requires`: "This book uses features this version of Pliego does not know (fill.mesh). It opens read-only so nothing
  is lost."
- `book_error`: "This book can't be edited because book.yaml has a mistake (line 7). Fix the file, then open the book
  again."
- Unreadable spread: "This double page can't be edited because its file has a mistake (spreads/s03.yaml, line 12)."
- Session expired and taken: "Pliego lost the connection to this book for a while and another window is editing it
  now."

**Conflicts and outside changes:**
- Dialog title "This book was changed somewhere else"; text "“Pages 3-4” was changed in another window or program
  while you were working on it. Which version do you want to keep?"; buttons **Keep my version** / **Use the other
  version**; small print "Keep my version replaces the other changes on this double page. Use the other version
  undoes your recent changes on it."
- Toast "“Pages 3-4” was changed outside Pliego and has been reloaded."
- Toast "Undo history was cleared because the book was changed outside this window."
- Rescue: "Pliego found changes to this book that were not saved (Pages 3-4, today 15:02). Put them back?" **Put them
  back** / **Throw them away**.

**Baked items:**
- Title "Change this item?"; text "Pliego shows this item as FotoLibro drew it, because Pliego can't redo some of its
  settings exactly (for example FotoLibro's contrast). If you change it, Pliego draws it itself and it may look a
  little different. Moving it keeps FotoLibro's picture."; checkbox "Don't ask again for this book"
  (`sessionStorage`); buttons **Change it** / **Cancel**.
- Note toast (`baked_to_live` from the server): "Pliego now draws “e1136” itself."

**Photos:**
- Progress: "Adding 3 photos… (2 of 3)"; done: "3 photos added." / "1 photo added."
- Duplicates: "2 photos were already in this book and were not added again: IMG_1.jpg, IMG_2.jpg."
- `unsupported_media` heic: "IMG_9.HEIC is in HEIC format (from an iPhone), which Pliego can't use yet. Save it as
  JPEG and add it again. On the iPhone: Settings › Camera › Formats › Most Compatible."
- avif: "photo.avif is in AVIF format, which Pliego can't use yet. Save it as JPEG and add it again."
- unknown: "notes.pdf is not a photo Pliego can use. Use JPEG, PNG, TIFF, GIF, WebP or BMP."
- `too_large`: "scan.tif is larger than 200 MB, the most Pliego accepts. Make a smaller copy and add that."
- `too_many_pixels`: "pano.jpg is very large (210 megapixels). Pliego accepts photos up to 150 megapixels; make a
  smaller copy and add that."
- `damaged`: "IMG_3.jpg could not be read; the file may be damaged."
- network: "IMG_4.jpg was not added: Pliego is not reachable. Try again."
- `io`: "IMG_5.jpg was not added: Pliego could not write it (is the disk full?)."
- `.PhA`: "To import a FotoLibro book, go back to All projects."
- Drop overlay: "Drop photos to add them to this book"; empty frame: "Drop a photo here".
- Paste from another book: "Copying 2 photos into this book…"; "1 pasted item is now drawn by Pliego."

**Double pages:**
- Delete question title "Delete pages 5-6?"; text "The double page and everything on it will be removed: 3 photos and 1
  text. You can undo this with Undo (Ctrl+Z)."; buttons **Delete pages** / **Cancel**.
- "A book needs at least one double page."; "The cover and the endpapers can't be deleted or moved."
- "Pliego can't add more double pages (the most is 250)."
- Spine: "The spine is now 1.22 cm wide (26 pages)." (+ the unattached-items sentence of §9.4 when it applies).
- Reorder failure: "The double pages could not be moved: <reason>. The old order is back."

**Editing:**
- Locked drag: "This item is locked. Unlock it in Properties to move it."
- "Locked items were not deleted."; "Deleted 2 items. Press Ctrl+Z to undo."
- Text dialog: title "Edit text", note above, buttons **OK** / **Cancel**.
- Properties empty: "Click an item to change it."
- Invalid field: tooltip "Type a number, for example 2.5".

---

## 13. Division of work

### 13.1 Go builder owns

| file | content |
|---|---|
| `internal/edit/` (new): `manager.go`, `save.go`, `canon.go`, `validate.go`, `apply.go`, `compact.go`, `text.go`, `comments.go`, `baked.go`, `spreads.go`, `lock.go`, `watch.go`, `events.go` (hub), `uploads.go`, `copy.go`, `*_test.go` | §4, §6, §8, §9 |
| `internal/server/edit.go` (+ `edit_test.go`) | handlers for §3.2 (session, events, PUT spread/book, spread ops, images, files/copy, fonts) and `routesEdit(m)` |
| `internal/importer/text.go`, `ynode.go`, `names.go` | only the move of the text compaction and name-cleaning helpers to shared code (§4.5.1, §8.1), output byte-identical |
| `internal/model`, `internal/yamlio`, `internal/fonts`, `internal/media`, `internal/project` | additions needed by the above (exported helpers, family list, face lookup by id for any indexed face, HEIC/AVIF sniffing, folder fsync) |
| `testdata/edit/` (new) | small synthetic books: one imported-style (Pliego-written) with a baked element, `x-` keys, unknown keys, comments, an id-less element, a rich text; one hand-written; generated images only |

Go tests (at least): the no-op on every file of the real books on a temporary copy (`PLIEGO_REAL_PROJECTS`,
skipped when unset); the text golden of §4.5.1; each worked example of §5 as a table test on copies; unknown/`x-` key
preservation and `would_drop_data`; conflict (two PUTs with one rev → one 409); round-trip check failure leaves the
file; atomic write failure leaves the file; baked pure-move vs non-move and the safety net; ids written; derived
comments; spread add/delete/restore/reorder (ids, trash, comments, geometry); lock (second session read-only, take
over in-process and across "processes" with two Managers on one folder, expiry, `session_expired`); events (hello,
outside change detected, own write not reported); uploads (dedupe, ` (2)` naming, case-insensitive clash, HEIC
refusal, size and pixel limits, damaged, temp removed); files/copy; CSRF/session/If-Match enforcement on every write.

### 13.2 UI builder owns

| file | content |
|---|---|
| `web/js/editor/*` (new, §10.1) | the editor |
| `web/css/editor.css` (new) | toolbar, handles, guides, banners, dialogs, popovers, status |
| `web/js/ui/inspector.js`, `navigator.js`, `drawer.js`, `canvas-view.js`, `overlay.js` | §10.1, §10.6, §11.11, §8.4, §9.3 |
| `web/js/render/images.js` | `invalidateMedia(project)` only |
| `web/img/icons.svg` | new icons (undo, redo, text, frame, front/back, duplicate, delete, lock, magnet, hand, rotate, flip, plus) |
| `web/dev/mock-edit.js` (new), `web/dev/mock-api.js` | §10.8 |
| `web/test/editor-test.js` (new) | pure checks: resize with a fixed anchor under rotation (0°, 30°, −90°), rotation snapping, cover `on` re-expression, snapping choice and threshold, crop pan/zoom clamp and turn/flip focus maps, the run-preserving text merge (insert, delete across runs, new paragraph, soft breaks kept), id generation, paste offsets, z-order with overlap, cm parsing ("2,5"), history grouping/merging and undo/redo invariants, autosave debounce/flush/retry states on the mock |
| `README.md` | user section "Editing a book" |

### 13.3 Shared files: one-line registrations only

| file | owner | edit |
|---|---|---|
| `internal/server/server.go` | Go | struct field(s) for the edit manager, its initialisation in `New`, one call `s.routesEdit(m)` |
| `internal/server/handlers.go` | Go | in `handleApp`: `"read_only": false` and one `"edit": s.editAppInfo()` entry; `handleFont` asks the edit/fonts helper for faces not used yet (§3.2 fonts) |
| `cmd/pliego/main.go` | Go | the `--max-image-upload MB` flag and its `Config` field |
| `web/index.html` | UI | one `<link rel="stylesheet" href="/css/editor.css">` |
| `web/js/ui/viewer.js` | UI | create/destroy the Editor; call `editor.onKey` first in `onKey`; `await this.editor?.flush()` before `openExportDialog`; mount the edit toolbar, banner and save status |
| `web/js/main.js` | UI | nothing, unless leaving a book must await `viewer.destroy()` (then one line) |
| `web/test/test.js` (or `index.html`) | UI | one import of `editor-test.js` |
| `docs/architecture.md`, `docs/decisions.md`, `docs/project-format.md`, this file | both | append to §14 only; re-read before editing |

Other agents may edit files at the same time: re-read a file right before editing it and keep edits to shared files
minimal and local.

### 13.4 The interface between the builders

Exactly the JSON of §3.3 (SpreadSaved, BookSaved, SpreadAdd, SpreadsChanged, Session, Uploaded, FamilyEntry, the error
table), §6.4 (events), §8.2–8.3 and the normalized documents of architecture §4.1. The UI never edits YAML and never
computes the spine or page labels; the Go side never draws. Until integration the UI works against `?mock` (§10.8).

### 13.5 Acceptance (after both builders; scratch copies only, `<workspace>\work\editor\root\`)

- `go vet ./...` clean, `gofmt` clean, `go test ./...`, `go run ./internal/devtools/webtest`,
  `go build -o bin/pliego.exe ./cmd/pliego` pass.
- Headless Edge driven over DevTools (`<workspace>\work\importer\verify\vis\cdp.py` from PowerShell) on copies of
  bookA and 2024:
  - open → status Saved; GET-then-PUT of every spread unchanged leaves every file byte-identical (sha256 before and
    after);
  - the edits of §5.1–5.3, §5.6–5.7 through the UI produce exactly those diffs (compare with the originals);
  - add 3 double pages to bookA → 26 pages, spine 12.2 mm; **Export for printing** with the FotoPrix Fotolibro 20x15
    preset then needs no blank pages and exports 14 files (13 double pages + cover), checked with
    `internal/devtools/exportcheck`;
  - delete a double page, undo → the file is back byte for byte; reorder → only `book.yaml` changes;
  - upload a generated JPEG twice → one file, the second reported as a duplicate; a generated HEIC-branded file is
    refused with the HEIC message;
  - a second tab opens read-only; **Edit here instead** takes over after the first tab saved; the first tab shows
    the "now being edited in another window" banner;
  - an outside edit of a spread file (by a script) reloads the canvas within 2 s; with unsaved changes the conflict
    dialog appears and both answers work;
  - stop the server during editing → **Not saved – Retry**; restart → saved, nothing lost; close the tab with unsaved
    changes → the browser asks first; reopen → the rescue offer appears and puts the changes back;
  - the canvas after edits equals the export's render of the same spread (the export path draws the saved files with
    the same renderer).
- Stop every server and browser started, by PID.

---

## 14. Changes during implementation

(append: date, builder, section, change, reason)

- 2026-12-19, Go, §4: the `Manager` entry points take the edit session as an extra argument
  (`SaveSpread(pid, sid, ifMatch, session, body)`, `SaveBook(pid, ifMatch, session, body)`, `AddSpreads(pid, ifMatch,
  session, req)`, `DeleteSpread(pid, sid, ifMatch, spreadRev, session)`, `Reorder(pid, ifMatch, session, order)`),
  because the lock check runs under the book's write mutex. No change to the HTTP API.
- 2026-12-19, Go, §4.5.1: the text compaction lives in `internal/edit/text.go` as a re-implementation of the importer's
  rules instead of moving the importer's helpers. The importer is unchanged, so its output stays byte-identical. The
  golden test (`TestRealTextGolden` with `PLIEGO_REAL_PROJECTS`, `TestTestdataStable`) checks that the two agree on
  all 121 text elements of the real books and on `testdata/edit`.
- 2026-12-19, Go, §4.7: the YAML parser attaches a file's top comment to the first key when no blank line follows it.
  The head comment refresh looks there as well as on the root.
- 2026-12-19, Go, §9.2: a second delete in the same second is trashed as `<YYYYMMDD-HHMMSS>-<n>-<sid>.yaml`. The
  name still ends in `-<sid>.yaml`, so the next free number and restore read it the same way.
- 2026-12-19, Go, §6.3: if the lock file disappears while a live session holds the book (someone cleared `.cache/`),
  the next write writes it again instead of making the tab read-only. Nobody else holds the book in that case.
- 2026-12-19, Go, §3.3: Session `book_error` answers also carry `file` and `line` for the §12.3 text.
- 2026-12-19, Go, §8.1: when a session starts, only `.upload-*.tmp` files older than one minute are removed, so an
  upload still running in another tab keeps its temp file.
- 2026-12-19, Go, §3.2 fonts: `GET /api/fonts` also lists the embedded fallback family `Go` (`source: fallback`).
  The faces that `GET …/fonts?family=` returns are served by the existing `GET …/fonts/{fid}`. While the local font
  index is still building, the font copy on save is skipped and the next save does it.
- 2026-12-19, UI, §10.1: two small modules were added next to the listed ones: `editor/text-style.js` (box-wide
  style changes, common value / Mixed, colour codes; pure, tested) and `editor/dialogs.js` (question dialog, toasts,
  "Change this item?", the conflict dialog). `editor/handles.js` holds the whole canvas interaction (select, move,
  resize, rotate, rubber band, crop pan and wheel zoom) plus the overlay drawing.
- 2026-12-19, UI, §10.6: `CanvasView.loadQuiet()` fetches new pictures / sizes after an edit without the
  "Loading…" note. The layer cache for drags was not needed: the full repaint is used. The ≥ 30 fps requirement on a
  2024 spread is still to be measured at acceptance.
- 2026-12-19, UI, §10.9: the drawer's extension point is `registerDrawerTab({id, label, icon, render})` (before a
  drawer is built) plus `Drawer.override(id, tab)` (live drawer; the editor's Photos tab uses it). The Images tab is
  labelled Photos for everybody.
- 2026-12-19, UI, §7.3: `SaveManager` treats change counter 0 as the clean state of a file (the documents are clean
  when the store is built), so the first change of any file is always saved.
- 2026-12-19, UI, §12.1: besides the "⋯" menu and "+ Add double page" in the navigator, the bottom bar's spread
  navigation has + (add after the current one) and a trash button. Double-clicking a Photos tile puts the photo into
  the selected frame, or in a new frame in the middle of the page.
- 2026-12-19, UI, §13.5: `globalThis.__pliegoEditor` points at the running Editor, for the DevTools acceptance
  drivers (`<workspace>\work\editor\ui\drive_*.py`). The UI does not use it.
- 2026-12-19, integrate, §11.6: new photo frames sent `adjust` without `red`/`green`/`blue`; the server's read-back
  check (rightly) refused the save ("read back differs: adjust.red"). The client (and the mock, which had the same
  gap and hid it) now sends all nine `adjust` keys. Found only against the real server.
- 2026-12-19, integrate, §11.11: Properties no longer waits for a focused **button** (or checkbox, colour, released
  slider) to lose focus before it rebuilds; only fields the user types in wait. Before, clicking Flip and then
  dropping a photo left the panel showing the old photo. The focused control gets its focus back after the rebuild.
- 2026-12-19, integrate, §11.1: dragging on a locked item keeps it selected (the rubber band adds to it) instead of
  replacing the selection with the band, so Unlock is one click away.
- 2026-12-19, integrate, §6.4: a take-over sends `lock` `free` then `held` to the window that lost the book; the
  banner now comes back to "being edited in another window" instead of staying on "The other window closed this book".
- 2026-12-19, integrate, §8.4: the Photos tab fills its count, chips and empty-tab text on first show, and its
  **Add photos…** button follows the edit session (it stayed disabled when the session arrived after the tab).
- 2026-12-19, integrate, §13.5: acceptance runs on scratch copies in `<workspace>\work\editor\root` with the
  embedded build; drivers in `<workspace>\work\editor\int\` (`drive_bookA.py` 67/67, `drive_2024.py` 30/30,
  `drive_lock.py` 10/10, `drive_docs.py`); results in [milestone-3a.md](milestone-3a.md).
- 2026-12-19, review, §3/§6: decoding a JSON body stops at 64 levels of nesting (400), instead of a fatal stack
  overflow. A file holding a second YAML document is a `yaml_error`.
- 2026-12-19, review, §6.2: one writer per page instance. A second live page with the same client id (a duplicated
  tab copies sessionStorage) opens read-only (`holder.same_tab`); a reload gets the lock back under a **new** session
  id, so a late release of the old page can't end it. The heartbeat re-reads the lock file before writing it and never
  writes over a file it can't read for a moment (Windows sharing violations); a lock whose process no longer runs on
  this machine is stale at once. An unknown session on a free book answers `session_expired` (Pliego was started
  again), not `locked`. Shutdown closes the event streams and releases the locks.
- 2026-12-19, review, §4: a spread file that exists but can't be read answers 503 `io` (retried), not `conflict` with
  null revs; on any conflict without `current_rev` the client reads the rev again (never saves without If-Match).
  Renames of atomic writes retry for about half a second on access-denied / sharing violations (`yamlio.Rename`).
  Stale `.pliego-*.tmp` files (older than a minute) are removed when a session starts.
- 2026-12-19, review, §4.5.1: a paragraph or run text that yaml.v3 would write as a literal block starting with an
  empty line ("\n", "\nHello") is double-quoted, so it reads back the same (the read-back check refused it before).
- 2026-12-19, review, §5/§11: id-less `x-` items get an id on load (written on the next changed save), so undo and
  deletes never mix them up.
- 2026-12-19, review, §8.3: `files/copy` skips source paths that don't exist and lists them in `missing` (200); the
  paste keeps their paths ("missing photo") and says so.
- 2026-12-19, review, §9.2: the delete answer carries `deleted.comments` (head comment lines other than the position
  line); the fallback restore (`{after, id, spread, comments}`) writes them back, so it is byte-identical too.
- 2026-12-19, review, §7/§10: a resize/rotate waiting for the baked question keeps the interaction busy (no autosave
  of the uncommitted geometry). A spread reloaded because it changed elsewhere drops the undo history when any step
  touches it (`History.forget`), with a message. A save answered 401 is its own status ("Pliego was closed or started
  again") and is retried; the event stream reopens after an HTTP error.
- 2026-12-19, review, desktop: desktop mode listens on `127.0.0.1:47815` when free (else a random port), so a page
  left open and its rescue copy belong to the next start.
- 2026-12-19, review, §11/§12 UI: the upload overlay class is `ed-drop-overlay` (it clashed with the projects
  screen); crop mode has a hint bar with **Done** and draws the hidden part of the photo dimmed; **Swap photos** for
  two selected frames and **Show in Photos**; Properties puts Photo/Text first and never scrolls sideways; arrows
  without a selection do nothing while editing (Page Up/Down change the spread); dropped photos use the safe area,
  free space near the drop point, and a grid for several; toasts at the top centre while editing; plain-word problem
  locations and page-count warning (codes and files in tooltips); English dates; the problem badge sits clear of the
  resize handle. Export file names stay `NN_<sid>` (export.md §10, a user decision).
- 2026-12-24, fix, §6: the heartbeat refreshes the lock file's modification time, never its content; the freshness
  is the later of `heartbeat` and that time. A rewrite delayed past another process's take-over put the old session
  back, so both processes thought they held the book (TestLocks flake).
- 2026-12-24, Go + UI, delete a book (review R1, R2, L1, L2): `DeleteProject` moves the folder first and only then
  ends the holder's session (a failed move, e.g. a file open elsewhere on Windows, keeps the editor's lock); the
  locks' mutex is held from the holder check to the move, and a deleted book never gets a session. After the move
  the watcher stops and every stream of the book gets `book-deleted` and ends; `Unsubscribe` uses the book the
  stream was opened on (it used to re-resolve the pid, fail, and leak the watcher, which then reported the app's own
  writes to a new book of the same name as `outside`). The editor shows "This book was deleted." and goes back to the
  start screen. Endpapers: turning one on again also restores a trashed file of another id whose `type:` is that
  endpaper; an endpaper file that can't be read counts as having content (409 `has_content` instead of trashing it).
- 2026-12-24, Go + UI, §8: photos from a LibrePhotos server ([librephotos.md](librephotos.md)). The Photos tab has
  **From LibrePhotos…**: paste a shared album link, pick photos, optionally sign in, Import. The Pliego server does
  every request (package `internal/librephotos`, endpoints in `internal/server/librephotos.go`, architecture §4.2);
  each photo goes through `Manager.Upload` like a file from the computer (dedupe, limits, bytes unchanged) and the
  answer says `quality` (`original` signed in as the owner, `copy` signed in but LibrePhotos kept the original back,
  `reduced` not signed in) and the pixel size. LibrePhotos' Content-Type is ignored (it sends JPEG as image/webp);
  the bytes are sniffed. HEIC/AVIF originals fall back to LibrePhotos' JPEG copy (ADR-023).
- 2026-12-24, UI, §10.9/§11.11: plain-colour backgrounds ([backgrounds.md](backgrounds.md)). The drawer's
  **Backgrounds** tab (`editor/drawer-backgrounds.js`; pure logic and commands in `editor/backgrounds.js`) has a
  palette, recent colours (per user, `localStorage` `pliego.recentColours`), the colours in this book and a custom
  picker with a hex field. A click colours the chosen target (double page, left/right page, whole cover, back/spine/
  front of a wrap cover); a swatch can be dragged onto a page. **Apply to all pages…** (cover only when ticked) and
  **Use as book default…** ask first. Each action is one undo step (`kind: 'background'` / `'book-default'`
  commands) and saves through the normal autosave; spreads already in that colour are left out, so their files are
  not written. No format change: split backgrounds already existed (format §5.6). Properties with nothing selected
  shows the spread's background swatch(es), which open the same picker.
- 2026-12-24, UI, §11.9: full text editing on the page ([text-editing.md](text-editing.md)). Double-click a text
  box (or Enter, or **Edit text…** in Properties) edits it in place: a contenteditable overlay (`editor/text-edit.js`)
  at the box's place, size, rotation and zoom, with a floating toolbar (font, size, B/I/U, colour swatches + custom,
  paragraph alignment, **Plain text…**, **Done**). Every change goes through pure model operations
  (`editor/text-model.js`: split/merge runs, untouched paragraphs and runs keep their identity) and the DOM is rebuilt
  from the model (`editor/text-edit-dom.js`); only IME composition is read back from the DOM. The canvas leaves out
  the edited box's text (`render/text.js` `setEditingText`) and draws the result when editing ends; Esc, Ctrl+Enter,
  a click outside or Done make ONE undo step (`Edit text`, or `Add text box` for a new box, which keeps "Your text"
  when left empty). Changed paragraphs take the style of most of their characters as `style`, so the writer uses
  the simple form for unformatted text. The plain-text dialog stays as a fallback (**Plain text…**). No Go change.
- 2026-12-24, UI, §10.9/§11.5/§11.10/§11.11: photo adjustments ([photo-adjustments.md](photo-adjustments.md)). The
  reserved **Edit image…** slot became **Edit photo…** plus a summary line ("Adjusted: brightness +10, sepia") in
  Properties → Photo; several selected frames get **Edit N photos…**. Also **E**, the crop hint bar's button, and a
  double-click **in crop mode** on the cropped photo (the first double-click still enters crop mode). The modal
  dialog (`editor/photo-dialog.js`, pure logic in `editor/photo-adjust.js`) previews with `drawElement` (proxy
  bitmap while dragging, full on release) and edits brightness, contrast, saturation, red/green/blue, Auto
  (brightness + contrast suggestion), effect, border, shadow, rotate/flip. Apply is ONE undo step; with several
  photos only the touched fields are written to all. Baked photos ask "Change this item?" on open and become live
  on a real change, keeping `baked` (§4.8). No format or Go change.
- 2026-12-24, UI + Go, §10/§11: **masks** (docs/masks.md, ADR-026). New drawer tab `web/js/editor/drawer-masks.js` with
  15 built-in masks (`web/js/editor/masks.js`): click (selected photo frames) or drag onto a frame, "No mask"; ONE undo
  step each; a Mask row in Properties (Change…, Remove; note when a border is hidden by the mask). The mask file is
  drawn at the frame's aspect and stored first through the new `POST /api/projects/{pid}/masks` (`internal/edit/masks.go`:
  8-bit grey PNG, stable name `pliego-<id>-<W>x<H>.png`, reused never overwritten). Layouts keep `mask: builtin:<id>`
  (`internal/library`). The renderer draws an empty masked frame's placeholder in the mask's shape. No format change.

---

## 15. Open points (do not block M3a)

- A line-preserving writer that keeps blank lines and comment alignment of hand-written files on edited saves (§4.6).
- Whether FotoLibro reset the crop when a photo was replaced (M3a resets it, §11.5).
- HEIC/AVIF: decoding needs a decoder Pliego does not have without cgo; revisit when a pure-Go decoder or browser
  support is good enough (ADR-023).
- Head comments of spread files go stale after reorders (§4.7); a `pliego check --fix-comments` could refresh them.
- Multi-item resize and rotate, align/distribute, and a Layers panel (hidden items) are later work.
