# Print export (milestone 4): the contract

Status: **authoritative contract for M4** (2026-12-16). Two builders implement it in parallel: the **Go builder**
(presets, plan geometry, preflight, jobs, encoders, files) and the **UI builder** (dialog, worker, band renderer,
browser checks). Change it only by agreement; record every change in §13.6.

Revised 2026-12-17: every number in §3.4 and §7 was recomputed from the real projects (bookA, 2024, read-only) and
the presets were checked against the provider file; ADR-020 and architecture.md §4.2/§7/§9 now point here.

Read with: [architecture.md](architecture.md) §4, §7; [decisions.md](decisions.md) ADR-009, ADR-014, ADR-016,
ADR-019, **ADR-020**; [project-format.md](project-format.md) §3, §5.6, §6.3, §6.4, §9 (§9.7 pixel size); and
`docs/kb/provider-fotoprix-web.md` (the FotoPrix measurements, source of truth for the presets).

Contents: 1 user flow · 2 terms · 3 presets · 4 settings · 5 geometry · 6 cover pieces · 7 worked examples ·
8 preflight · 9 HTTP API · 10 files and export.yaml · 11 encoders · 12 browser pipeline · 13 division of work ·
14 open points.

---

## 1. What the user does (everything in the browser)

1. Double-click `pliego.exe`, open a book, click **Export for printing** (viewer top bar).
2. The dialog shows a **preset** list. The preset whose `suggest_for` matches the book's `product.name` is
   pre-selected (bookA → "FotoPrix web – Fotolibro 20x15", 2024 → "FotoPrix web – ProBook 21x21"), else
   "Generic: spreads with bleed". The last settings used for a project are remembered (browser `localStorage`,
   key `pliego.export.<pid>`).
3. The user may change: file format, dpi, cover layout (one image / three images / no cover), "panels without
   hinges", endpapers, mapping mode, extra blank double pages, and under **Measurements** every product number
   (sizes, spine formula or a fixed spine, hinges, safety bands, logo zone).
4. **Check** → the server computes the plan and its checks; the browser loads every font and lays out the texts.
   The dialog lists the findings in plain words (§8), with one-click fixes ("Add 3 blank double pages at the
   end") and small previews of the pages with the provider's hatched areas drawn over them.
5. **Export** (with "I have read the warnings" ticked when there are warnings; errors block). A progress bar
   ("Making page 3 of 14…") and a **Stop** button; the page stays responsive.
6. Result: "14 files saved", the folder (desktop: full path), **Open folder** (desktop only), **Download ZIP**
   (both modes), the file list with pixel and cm sizes.

A command line is not part of M4 (export needs the browser renderer, ADR-009).

---

## 2. Terms

| term | meaning |
|---|---|
| **source** | the book as stored: spread space of format §3 (mm, origin = trim top-left) |
| **target canvas** | the image the provider wants: `Wt × Ht` mm, `Wpx × Hpx` px |
| **render** | one rasterisation by the browser: one mapped doc → one `Wpx × Hpx` RGBA image sent to Go in bands |
| **output** | one file cut from a render (`rect` in px). A render has 1 output, or 3 (three-image cover), or 2 (single pages) |
| **k** | the uniform scale source mm → target mm |
| **virtual space** | the space of the mapped doc: source mm, shifted/extended so that the area `V` maps exactly onto the target canvas. Untouched elements keep their source `x, y, w, h` |
| **V** | `[Vx, Vy, Vw, Vh]` virtual mm, `Vw = Wt/k`, `Vh = Ht/k`. Target mm: `pT = k·(pV − (Vx, Vy))`. Pixels: `px = (pV − (Vx, Vy))·(Wpx/Vw, Hpx/Vh)` |
| **zone** | target cover part used for re-layout: back = back panel + its hinge, spine, front = hinge + front panel |
| **plan** | Go's complete description of an export (renders, mapped docs, outputs, checks), §9.3 |

**Single source of geometry:** all mapping math lives in Go (`internal/export`). The browser never maps: it
draws the mapped docs it receives with the unchanged renderer (`web/js/render/*`). So the export, its preview
and export.yaml agree by construction.

---

## 3. Presets

### 3.1 Where they live and how they are served

- File: **`app/internal/export/presets.yaml`**, embedded with `//go:embed presets.yaml` in package `export`.
  Data, not code: adding a provider = editing this file. A Go test validates it (unique ids, defaults among
  the options, positive sizes, `formats` ⊆ {tiff, png, jpeg}).
- Endpoint: **`GET /api/export-presets`** → the file as JSON (same key names), plus derived numbers for display:
  ```json
  {"version": 1, "presets": [ Preset, … ]}
  ```
  The dialog copies the chosen preset into editable `ExportSettings` (§4); the server never trusts derived
  numbers from the client, it recomputes them from the settings.

### 3.2 Schema

| key | type | meaning |
|---|---|---|
| `id` | `[a-z0-9-]{1,60}` | stable id; also the export folder suffix |
| `name` | string | shown in the dialog |
| `provider` | string | "" for generic |
| `notes` | string | plain-language note shown under the preset |
| `suggest_for` | [string] | case-insensitive prefixes of `book.product.name` that pre-select this preset |
| `target` | `book` \| `product` | `book`: the book's own size; `product`: the `product` block |
| `book` | map | `target: book` only: `area: bleed\|trim`, `single_pages: bool` |
| `product` | ProductGeometry | `target: product` only (below) |
| `formats` / `format` | [enum] / enum | offered formats / default (`tiff`, `png`, `jpeg`) |
| `dpi` | int | default 300 |
| `cover_layouts` / `cover_layout` | [enum] / enum | `one`, `three`, `none` |
| `cover_hinges` | bool | three-image layout: back/front pieces include their hinge (default true) |
| `endpapers_options` / `endpapers` | [enum] / enum | `sheet`, `page`, `inner`, `skip` (§5.4) |
| `mappings` / `mapping` | [enum] / enum | `auto`, `adapt`, `fill`, `fit` (product only; §5.2) |

**ProductGeometry** (all mm):

```yaml
name: Fotolibro 20x15, Tapa dura laminada mate
measured: "2026-12-16, FotoPrix web editor rulers, ±1 mm"
pages: {min: 26, max: 170, step: 2}       # page count the product accepts
inner:
  width: 400                              # double-page canvas, fold at width/2
  height: 150
  source_area: bleed                      # which part of a book spread maps onto it: bleed | trim
  safety: {outer: 5, gutter: 10}          # hatched band on the outer edges; gutter = total width centred on the fold (0 = none)
cover:                                    # the white area only (user decision: no grey wrap)
  height: 153
  back: 189.5                             # back panel
  hinge: 18                               # each of the two hinges (0 = none: a three-image cover is back | spine | front)
  front: 189.5                            # front panel
  spine: {base: 9.1, per_page: 0.0347, round: 0.1}   # spine = round_to(base + per_page × pages, round)
  bleed: 0                                # optional: canvas part outside the cut line on all four sides, included in height/back/front (Hofmann 4.5)
  logo: {rect: [93, 138, 21, 7], margin: 2}          # [x, y, w, h] from the white area's top-left; checked grown by margin; optional what: "..." completes the logo_zone message
  reference: {sheet: [485, 193]}          # white area + grey wrap; informative, never exported
```

Spine rounding: `spine = floor((base + per_page·pages)/round + 0.5 + 1e-9) · round`. A fixed override
`ExportSettings.spine_mm` wins over the formula.

### 3.3 The table (initial content of `presets.yaml`)

```yaml
version: 1
presets:
  - id: generic-bleed
    name: "Generic: spreads with bleed"
    provider: ""
    notes: "The book's own size, bleed included. One image per double page, the cover in one piece. For any print shop."
    suggest_for: []
    target: book
    book: {area: bleed, single_pages: false}
    formats: [tiff, png, jpeg]
    format: tiff
    dpi: 300
    cover_layouts: [one, three, none]
    cover_layout: one
    cover_hinges: false
    endpapers_options: [sheet, page, skip]
    endpapers: sheet

  - id: generic-trim
    name: "Generic: spreads without bleed"
    provider: ""
    notes: "The book's own size, cut exactly at the page edge (no bleed)."
    suggest_for: []
    target: book
    book: {area: trim, single_pages: false}
    formats: [tiff, png, jpeg]
    format: tiff
    dpi: 300
    cover_layouts: [one, three, none]
    cover_layout: one
    cover_hinges: false
    endpapers_options: [sheet, page, skip]
    endpapers: sheet

  - id: generic-pages
    name: "Generic: single pages"
    provider: ""
    notes: "Every page as its own image, with bleed on all four sides. The cover as back, spine and front."
    suggest_for: []
    target: book
    book: {area: bleed, single_pages: true}
    formats: [tiff, png, jpeg]
    format: tiff
    dpi: 300
    cover_layouts: [three, one, none]
    cover_layout: three
    cover_hinges: false
    endpapers_options: [page, sheet, skip]
    endpapers: page

  - id: fotoprix-fotolibro-20x15
    name: "FotoPrix web – Fotolibro 20x15 (Tapa dura laminada mate)"
    provider: FotoPrix web
    notes: "Sizes measured in the FotoPrix web editor (about ±1 mm). FotoPrix accepts PNG and JPEG. Check the result with FotoPrix's 'Vista Previa' before ordering."
    suggest_for: ["Fotolibro Plus 20x15", "Fotolibro 20x15"]
    target: product
    product:
      name: "Fotolibro 20x15, Tapa dura laminada mate"
      measured: "2026-12-16, FotoPrix web editor rulers, ±1 mm"
      pages: {min: 26, max: 170, step: 2}
      inner:
        width: 400
        height: 150
        source_area: bleed
        safety: {outer: 5, gutter: 10}
      cover:
        height: 153
        back: 189.5
        hinge: 18
        front: 189.5
        spine: {base: 9.1, per_page: 0.0347, round: 0.1}
        logo: {rect: [93, 138, 21, 7], margin: 2}
        reference: {sheet: [485, 193]}
    formats: [png, jpeg]
    format: png
    dpi: 300
    cover_layouts: [one, three, none]
    cover_layout: one
    cover_hinges: true
    endpapers_options: [skip, inner]
    endpapers: skip
    mappings: [auto, adapt, fill, fit]
    mapping: auto

  - id: fotoprix-probook-21x21
    name: "FotoPrix web – ProBook 21x21 (Tapa Dura laminada mate)"
    provider: FotoPrix web
    notes: "Sizes measured in the FotoPrix web editor (about ±1 mm; the page height 20.2 cm is not confirmed yet). Lay-flat pages: no gutter. FotoPrix accepts PNG and JPEG."
    suggest_for: ["ProBook 19x19", "ProBook"]
    target: product
    product:
      name: "ProBook 21x21, Tapa Dura laminada mate"
      measured: "2026-12-16, FotoPrix web editor rulers, ±1 mm; spine confirmed at 50 pages"
      pages: {min: 40, max: 60, step: 2}
      inner:
        width: 420
        height: 202
        source_area: bleed
        safety: {outer: 4, gutter: 0}
      cover:
        height: 208.5
        back: 200.5
        hinge: 18
        front: 200.5
        spine: {base: 6.0, per_page: 0.475, round: 0.1}
        logo: {rect: [99, 194, 20, 7], margin: 2}
        reference: {sheet: [538.5, 242.5]}
    formats: [png, jpeg]
    format: png
    dpi: 300
    cover_layouts: [one, three, none]
    cover_layout: one
    cover_hinges: true
    endpapers_options: [skip, inner]
    endpapers: skip
    mappings: [auto, adapt, fill, fit]
    mapping: auto

  # Hofmann (2026-12-19, estimated from 8 editor screenshots, ±1 mm; docs/kb/provider-hofmann.md).
  # Bleed 4.5 mm on every side, no gutter band, no hinges, spine 5.0 + 0.089 × pages. The 20x15 entry is the
  # same with width 409, height 159, back/front 204.5, logo rect [169.5, 129.5, 25, 10].
  - id: hofmann-cuadrado-21x21
    name: "Hofmann – Álbum Cuadrado Grande 21x21 (Tapa dura)"
    provider: Hofmann
    notes: "Sizes estimated from Hofmann's editor (±1 mm); check with Vista previa before ordering. …"
    suggest_for: []
    target: product
    product:
      name: "Álbum de Fotos Cuadrado Grande 21x21, Tapa dura"
      pages: {min: 24, max: 160, step: 2}
      inner: {width: 429, height: 219, source_area: bleed, safety: {outer: 7.5, gutter: 0}}
      cover:
        height: 219
        back: 214.5
        hinge: 0
        front: 214.5
        bleed: 4.5
        spine: {base: 5.0, per_page: 0.089, round: 0.1}
        logo: {rect: [179.5, 189.5, 25, 10], margin: 2, what: "a barcode at the bottom right of the back cover, next to the spine"}
    formats: [png, jpeg]
    format: png
    cover_layouts: [one, three, none]
    cover_hinges: true            # hinge 0: the three pieces are back | spine | front either way
    endpapers_options: [page, skip]
    endpapers: page               # Hofmann: first and last page are single pages, half the double page (§5.4); both or neither
    mappings: [auto, adapt, fill, fit]
    mapping: auto
```

### 3.4 Derived sizes at 300 dpi (`px = round_half_up(mm · 300 / 25.4)`)

| preset | item | mm | px |
|---|---|---|---|
| Fotolibro 20x15 | inner double page | 400 × 150 | **4724 × 1772** |
| | cover, 20 pages (spine 9.8) | 424.8 × 153 | 5017 × 1807 |
| | cover, **26 pages** (spine 10.0) | 425.0 × 153 | **5020 × 1807** |
| | cover, 170 pages (spine 15.0) | 430.0 × 153 | 5079 × 1807 |
| | (reference: sheet with grey wrap, not exported) | 485 × 193 | 5728 × 2280 |
| ProBook 21x21 | inner double page | 420 × 202 | **4961 × 2386** |
| | cover, 40 pages (spine 25.0) | 462.0 × 208.5 | 5457 × 2463 |
| | cover, **50 pages** (spine 29.8) | 466.8 × 208.5 | **5513 × 2463** |
| | cover, 60 pages (spine 34.5) | 471.5 × 208.5 | 5569 × 2463 |
| | (reference: sheet with grey wrap, not exported) | 538.5 × 242.5 | 6360 × 2864 |
| Hofmann 21x21 | inner double page | 429 × 219 | **5067 × 2587** |
| | cover, **24 pages** (spine 7.1) | 436.1 × 219 | **5151 × 2587** |
| | cover, 50 pages (spine 9.5) | 438.5 × 219 | 5179 × 2587 |
| | cover, 160 pages (spine 19.2) | 448.2 × 219 | 5294 × 2587 |
| Hofmann 20x15 | inner double page | 409 × 159 | **4831 × 1878** |
| | cover, **24 pages** (spine 7.1) | 416.1 × 159 | **4915 × 1878** |
| | cover, 50 pages (spine 9.5) | 418.5 × 159 | 4943 × 1878 |
| | cover, 160 pages (spine 19.2) | 428.2 × 159 | 5057 × 1878 |
| Generic, bookA (FotoLibro Plus 20x15) | spread with bleed / trim | 408 × 153 / 402 × 147 | 4819 × 1807 / 4748 × 1736 |
| | cover with bleed / trim, 20 pages | 443 × 165 / 431 × 153 | 5232 × 1949 / 5091 × 1807 |
| | single page with bleed | 207 × 153 | 2445 × 1807 |

Notes on the measurements (kept editable in the dialog):
- Fotolibro front panel: the provider prose says "≈ 19.0", but its ruler table (23.55 → 42.5) and both measured
  white-area widths (42.5 at 26 pages, 43.0 at 170) give **18.95**. The preset uses 189.5 so that the widths
  and 5020 px match the measurements.
- ProBook at 50 pages: the formula gives 29.75 → 29.8 mm (measured 2.98 cm), white area 466.8 mm = 5513 px. The
  provider note rounds it to 46.7 cm (5516 px).
- Logo zones are the measured rectangles in white-area coordinates: Fotolibro x 9.3–11.4 cm, y 13.8–14.5 cm;
  ProBook x 9.9–11.9 cm, y 19.4–20.1 cm. Both are centred on back panel + hinge (10.375 / 10.925 cm), not on the
  back panel alone; the preset stores the measured rect, so no centring rule is needed.
- The task brief's "front 19.0" for the Fotolibro and the provider file's "width = 38.0 + 3.6 + spine" (42.6 cm at
  26 pages) disagree with the two measured widths (42.5, 43.0); the preset follows the measured widths.
- The page `step` (2) and FotoPrix's handling of endpapers are not verified (§14).

---

## 4. Export settings

`ExportSettings` (JSON, sent by the UI; Go fills missing keys from the preset, validates and echoes the
normalized form in the plan):

```json
{
  "preset": "fotoprix-fotolibro-20x15",
  "format": "png",
  "dpi": 300,
  "mapping": "auto",
  "cover_layout": "one",
  "cover_hinges": true,
  "endpapers": "skip",
  "add_blank_spreads": 3,
  "spine_mm": null,
  "edge_tolerance": 0.5,
  "only": null,
  "book": null,
  "product": { "…": "ProductGeometry, the user's edited copy (target: product only)" }
}
```

| key | rule |
|---|---|
| `preset` | must exist |
| `format` | must be in the preset's `formats` (else 400 `bad_request`) |
| `dpi` | integer 72…1200 |
| `mapping` | in `mappings` (product presets); ignored for `target: book` |
| `cover_layout` | in `cover_layouts` |
| `endpapers` | in `endpapers_options` |
| `add_blank_spreads` | integer 0…100; product presets only (book presets: must be 0) |
| `spine_mm` | null or 0…200; product presets only |
| `edge_tolerance` | mm, 0…5 (default 0.5) |
| `only` | null or a list of spread ids: export only those renders (numbering stays as in the full export) |
| `book` | null or `{area, single_pages}` overriding the preset's `book` block (book presets) |
| `product` | null (= preset's) or a full ProductGeometry; every length > 0 except `hinge`, `safety.*`, `spine.per_page` ≥ 0; `inner.width`/`height` 20…2000; `cover.height` 20…1000; safety bands < half the canvas |

---

## 5. Geometry

All lengths are mm, floats. Target mm values are rounded to 1e-6 (like `geometry.r6`) before converting to px.
`round(x)` below is **half up**: `floor(x + 0.5)`.

### 5.1 Pixels (format §9.7 applied to the target)

- `Wpx = round(Wt · dpi / 25.4)`, `Hpx = round(Ht · dpi / 25.4)`.
- The render maps `V` onto the pixel grid with `sx = Wpx / Vw`, `sy = Hpx / Vh` (equal to within rounding), i.e.
  the existing renderer contract `ctx.setTransform(sx, 0, 0, sy, −Vx·sx, −Vy·sy)`.
- Every render must satisfy `Wpx, Hpx ≤ 30000` and `Wpx·Hpx ≤ 100 000 000` (preflight error `too_large`).

### 5.2 Inner double pages onto a product canvas

Source area `A = [Ax, Ay, Aw, Ah]`: the spread's bleed box (`source_area: bleed`) or trim box (`trim`).
Target canvas `Wt × Ht` = `product.inner`. Aspect `r = W/H`.

| mode | k | growth |
|---|---|---|
| `fit` | `min(Wt/Aw, Ht/Ah)` | no; background colour fills the bands |
| `adapt` | `min(Wt/Aw, Ht/Ah)` | yes (below) |
| `fill` | `max(Wt/Aw, Ht/Ah)` | no; the overflow is cut |
| `auto` | = `adapt`. Reported as **`scale`** when `|r_T/r_A − 1| ≤ 0.002` (then the gaps are ≈ 0 and nothing grows) |

`V` is centred on `A`: `Vw = Wt/k`, `Vh = Ht/k`, `Vx = Ax − (Vw − Aw)/2`, `Vy = Ay − (Vh − Ah)/2`.
Gaps per side: `gL = gR = (Vw − Aw)/2`, `gT = gB = (Vh − Ah)/2` (≥ 0 for fit/adapt, ≤ 0 for fill).

**Edge growth** (adapt on spreads and endpapers; always on covers, §5.5). An element **grows** when all hold:
1. it is visible (`hidden` false), not drawn from a baked raster (`render: baked` with a baked file, or an `x-`
   type), and its type is `photo` (any `fit`, masked or not), `shape` with `shape: rect`, or `image` with
   `fit: fill`. Text, other images, ellipses and baked rasters never grow; they only scale with k;
2. its rotation is a multiple of 90° (within 0.01°);
3. it **touches** an outer edge: its rotated bbox `[ex0, ey0, ex1, ey1]` (source coords) reaches the source
   **trim** edge within `edge_tolerance` (default **0.5 mm**) or beyond: left `ex0 ≤ 0 + tol`, top
   `ey0 ≤ 0 + tol`, right `ex1 ≥ TW − tol`, bottom `ey1 ≥ TH − tol` (TW × TH = trim size). The fold is not an
   outer edge;
4. that side has a gap `g > 0.01`.

Then that edge moves (virtual coords): left `ex0' = min(ex0 − gL, Vx)`; top `ey0' = min(ey0 − gT, Vy)`; right
`ex1' = max(ex1 + gR, Vx + Vw)`; bottom `ey1' = max(ey1 + gB, Vy + Vh)`. So an element ending at the bleed edge
ends at the new canvas edge, one ending at the trim edge is extended to the canvas edge, and one overhanging
past the bleed keeps its overhang. The box is rebuilt from the grown bbox: centre = bbox centre; rotation
0/180: `w = ex1' − ex0'`, `h = ey1' − ey0'`; rotation ±90: `w = ey1' − ey0'`, `h = ex1' − ex0'`; `x = cx − w/2`,
`y = cy − h/2`. `zoom`, `focus`, `fit` are kept, so a photo re-cover-fits its new box (never stretched; a full-
bleed photo loses a little at the other sides). Masks and overlays stretch with the box (format §5.2).

Everything else keeps its source coordinates in virtual space, i.e. it is scaled by k about the canvas centre.
Backgrounds fill the whole canvas (§5.6, renderer change R1).

### 5.3 Book-size presets (`target: book`)

No mapping: `k = 1`, `V = A`, no growth.
- Spreads: `A` = bleed box (`area: bleed`) or trim box (`trim`).
- `single_pages: true`: each inner page is its own render: `A = [page.x − b, −b, pw + 2b, ph + 2b]` (bleed on all
  four sides; the fold-side bleed shows the facing page's continuing content). Without bleed: the page rect.
  Two renders per spread, outputs `-left` and `-right`.
- Cover: `A` = the cover bleed box or trim box; `V = A`.

### 5.4 Endpapers and blank double pages

| `endpapers` | renders |
|---|---|
| `sheet` (ADR-014 default) | one render per endpaper; `A` = the full sheet: front `[−pw − b, −b, 2pw + 2b, ph + 2b]`, back `[−b, −b, 2pw + 2b, ph + 2b]` (without bleed: `[−pw, 0, 2pw, ph]` / `[0, 0, 2pw, ph]`). The page sits on the right half (front) or left half (back); the other half is white |
| `page` | `A` = page + bleed `[−b, −b, pw + 2b, ph + 2b]` (without bleed: the page) |
| `page` (product presets, Hofmann) | a **single page**, half of the provider's double page: target `inner.width / 2 × inner.height`, whatever the book's size. The bleed lies on the outer edge, the top and the bottom, none at the glued inner edge. Source: front (the right half of its sheet) `A = [0, −b, pw + b, ph + 2b]`, back (the left half) `A = [−b, −b, pw + b, ph + 2b]` (`b` = 0 with `source_area: trim`), mapped with the spreads' mode (§5.2); the horizontal gap of the mapping goes to the outer edge only, so `V` starts at the glued edge (front `V.x = 0`, back `V.x + V.w = pw`), and growth is only on the outer edges. Hofmann 21x21: 214.5 × 219 mm = 2533 × 2587 px; 20x15: 204.5 × 159 mm = 2415 × 1878 px. Both endpapers or neither: with only one, `P_t` is odd and preflight warns `endpapers_one_side`. Each endpaper counts as **1 page** of the target, named `NN_endpaper-front` and `NN_endpaper-back`, labelled "First page (single)" and "Last page (single)"; no safety band is checked on them. Info `endpapers_single` |
| `inner` (product presets) | the `sheet` area mapped onto the inner canvas like a spread (§5.2, same mode). Growth only on the page's outer edges (front: right/top/bottom; back: left/top/bottom). Each endpaper counts as **2 pages** of the target |
| `skip` | not exported; preflight `endpapers_skipped` when they have content |

The **printable box** of an endpaper render (its `doc.info.bleed_box`) is page + bleed, extended on the page's
outer sides to the canvas edge (`inner` only). Outside it the canvas is white.

**Blank double pages** (`add_blank_spreads = N`, product presets): N renders after the last inner spread and
before `endpaper-back` (when exported). Doc: same `info` as a mapped inner spread (pages without numbers),
`spread = {type: pages, background: {mode: whole, fill: {kind: color, color: book.defaults.background}},
elements: [], page_numbers: {left: false, right: false}}`.

**Target page count** `P_t = 2 × (inner spreads exported, ignoring "only") + 2 × N + 2 × (endpapers when
"inner") + 1 × (endpapers when "page", product presets)`: Hofmann counts the two single pages, so 24 pages = 1 + 11 double pages + 1 (a book of 22 inner pages with both endpapers is 24). The spine of a product cover uses `P_t` (or `spine_mm`).

### 5.5 Covers

**Book presets:** identity (§5.3).

**Product presets, source `cover.layout: wrap`: re-laid by panel.** Source (trim coords): panel width `cw`,
spine `s`, height `ch`, panels back `[0, cw]`, spine `[cw, cw + s]`, front `[cw + s, 2cw + s]`, width
`TW = 2cw + s`. Target (white area): `B`, `H` (hinge), `S` (spine), `F`, `Ht`; `Wt = B + 2H + S + F`; zones
back `Zb = [0, B + H]`, spine `Zs = [B + H, B + H + S]`, front `Zf = [B + H + S, Wt]`.

- `k = Ht / ch` (source trim height ↔ white area height; the source bleed falls outside, where FotoPrix puts
  its own wrap). `V = [0, 0, Wt/k, Ht/k]`; vertical positions are unchanged in virtual space.
- **Panel shift** (centre anchoring): `Δp = mid(Zp)/k − mid(Pp)` for p ∈ {back, spine, front}; whole cover:
  `Δw = (Wt/2)/k − TW/2`. Each element keeps its offset from the **centre** of its panel (scaled by k); the
  spine content is therefore centred on the target spine. This is how Pliego reads "keeps its offset relative
  to its panel" (`on:`, ADR-006).
- **Assignment:** `on: back|spine|front` → that panel. No `on`: when its rotated bbox overlaps both the back and
  the front panel by more than 0.5 mm → **whole**; else the panel containing its box centre (ties → the panel
  on the left).
- **New position:** `x' = x + _origin.x + Δp`, `y' = y + _origin.y`, `_origin = [0, 0]`; `baked.bbox` shifted the
  same way (made absolute). `w, h, rotation` unchanged.
- **Growth:** the rule of §5.2 with the cover's outer trim edges: left gap `gL = Δback` (elements of back or
  whole), right gap `gR = Wt/k − (TW + Δfront)` (front or whole); top/bottom gaps are 0 by construction.
  Touch test against the source trim edges (`ex0 ≤ tol`, `ex1 ≥ TW − tol`).
- Backgrounds: a split background paints `back` over Zb, `spine` over Zs, `front` over Zf (via the mapped
  `info.pages`, §5.6).
- Source `cover.layout: one-piece`: mapped as a whole like a spread (§5.2, `A` = trim, same mode; no panels);
  preflight `cover_one_piece`. No cover in the book: no cover render; preflight `no_cover`.

### 5.6 The mapped doc (what Go emits for each render)

`render.doc = {id, rev, info, spread}`, the same shape as `GET /api/projects/{pid}/spreads/{sid}`, in virtual mm:

| field | inner spread / blank | endpaper (`sheet`, `page`, `inner`) | single page | product cover | book cover |
|---|---|---|---|---|---|
| `info.type` | `pages` | `endpaper-front/back` | `pages` | `cover` | `cover` |
| `info.trim` | source trim | source trim (the page) | source trim | `[Vw, Vh]` | source |
| `info.pages` | source pages (with numbers; null for blanks) | the page | source pages | zones ÷ k, roles `back-cover`, `spine`, `front-cover` | source |
| `info.bleed` | source bleed | source bleed | source bleed | 0 | source |
| `info.bleed_box` | **V** | printable box (§5.4) | **A** | **V** | **A** |
| `info.folds` | source | `[]` | source | `[(B+H)/k, (B+H+S)/k]` | source |
| `spread` | source spread, grown elements rewritten | same | unchanged | all elements shifted, grown ones rewritten | unchanged |

Rewritten elements change only `x, y, w, h`, `_origin`, `baked.bbox`; every other key (text, fills, `_line`,
`x-` keys) is copied unchanged. The render also carries `area` = **V** (or **A**): the region mapped onto
`Wpx × Hpx`. The browser paints the area white, then `drawSpread(..., {clip: 'bleed'})` (clip and background =
`info.bleed_box`).

**Renderer change R1 (UI builder, `web/js/render/fill.js` `backgroundParts`):** a page/panel rect side that lies
on a trim edge is extended **to the corresponding `bleed_box` edge** (today: by `info.bleed`). Identical for
ordinary spreads (`bleed_box = trim ± bleed`); needed so split backgrounds fill `V`.

---

## 6. Cover pieces (outputs of the cover render)

Cut positions in px: `X(x) = round(x · Wpx / Wt)` (x in target mm from the left edge). Pieces are column ranges
of the **one** cover render, so an element crossing a cut is drawn once and cut.

| layout | pieces `[x0, x1)` px | files |
|---|---|---|
| `one` | `[0, Wpx)` | `00_cover.<ext>` |
| `three`, `cover_hinges: true` (default) | back `[0, X(B+H))`, spine `[X(B+H), X(B+H+S))`, front `[X(B+H+S), Wpx)`: side by side they equal the one-image cover pixel for pixel | `00a_cover-back`, `00b_cover-spine`, `00c_cover-front` |
| `three`, `cover_hinges: false` | back `[0, X(B))`, spine `[X(B+H), X(B+H+S))`, front `[X(B+2H+S), Wpx)`; the hinge columns are dropped (preflight `hinges_dropped`) | same names |
| `three`, book presets | cuts at the source folds: `X(cw − Ax)`, `X(cw + s − Ax)` with `Wt = Aw` (no hinges; bleed stays on the outer pieces) | same names |
| `none` | no cover render | |

Every piece spans the full height `[0, Hpx)`. export.yaml records each piece's px rect on the full cover and its
nominal mm.

Piece widths follow the cuts of the one cover image, not the rounding rule of §5.1, so a piece can be 1 px
narrower or wider than `round(mm · dpi / 25.4)`: the ProBook spine at 50 pages is 351 px for its nominal 29.8 mm
(`X(248.3) − X(218.5) = 2932 − 2581`; 29.8 mm alone would round to 352). That is the price of pieces that join
pixel for pixel (0.085 mm here). export.yaml therefore also writes each cover piece's **`actual_mm` /
`actual_cm`** (= px × 25.4 / dpi, e.g. `[29.718, 208.534]`) next to the nominal `mm`. A piece narrower than
1 px is an `empty_piece` error (§8).

---

## 7. Worked examples (300 dpi)

### 7.1 bookA (FotoLibro Plus 20x15, 20 pages) → FotoPrix Fotolibro 20x15

Source: page 201 × 147, bleed 3; spread trim 402 × 147, bleed box `[−3, −3, 408, 153]`; cover panel 210 × 153,
spine 7 + 0.2 × 20 = 11, bleed 6. Settings: preset defaults (PNG, auto, one-image cover, endpapers skip) plus
the fix `add_blank_spreads: 3` → `P_t = 20 + 6 = 26`.

**Spread s01.** `A` = bleed box, aspect 408/153 = 2.6667 = 400/150 → mode `scale`. `k = 400/408 = 0.980392`,
`V = A = [−3, −3, 408, 153]`, gaps 0, nothing grows. 4724 × 1772 px. Positions in target mm,
`xT = k·(x + 3)`:
- e176 photo (x 15.4, y 15.3, 152.8 × 114.6): `[18.04, 17.94] – [167.84, 130.29]`, clear of the 5 mm band and of
  the gutter `[195, 205]`. Effective resolution: the 420 px window over 152.8·k = 149.80 mm → **71 dpi** →
  `low_resolution` warning.
- e428 text (x 227.1 … 381.9, y 54.7 … 89.0): `[225.59, 56.57] – [377.35, 90.20]`: clear.
- (s08 e452, a full-spread photo x −26.9 … 405: target −23.43 … 400.0: reaches both canvas edges, so no band
  finding, but it spans the gutter → `crosses_gutter` info.)

**Cover.** `S = spine(26) = 10.0`, `Wt = 189.5 + 18 + 10 + 18 + 189.5 = 425.0`, `Ht = 153` → **5020 × 1807** px.
`k = 153/153 = 1`, `V = [0, 0, 425, 153]`. Zones: Zb `[0, 207.5]` (mid 103.75), Zs `[207.5, 217.5]` (212.5),
Zf `[217.5, 425]` (321.25). Source mids: back 105, spine 215.5, front 326.
`Δback = −1.25`, `Δspine = −3.0`, `Δfront = −4.75`. Gaps: `gL = −1.25`, `gR = 425 − (431 − 4.75) = −1.25` → no
growth (the old cover is 1.25 mm wider per side; that strip falls off the outer edges).
- e489 photo `on: spine` (x −4.6, w 20.7): absolute 205.4 → **202.4 … 223.1** (spans the spine and both hinges).
- e425 spine text `on: spine`, rotation −90 (x −84.2, w 196, h 32): centre 223.8 → 220.8, `x' = 122.8`; rotated
  bbox x **204.8 … 236.8** (offset from the spine centre stays +8.3).
- e172 title `on: front` (x 9, w 191): absolute 230 → **225.25 … 416.25**.

Three-image cover: cuts `X(207.5) = 2451`, `X(217.5) = 2569` → back 2451, spine 118, front 2451 px (sum 5020).
Without hinges: back `[0, 2238)`, spine `[2451, 2569)`, front `[2782, 5020)`. In the three-image layout e489
and e425 cross cuts → `split_by_cut`. e425's content box overlaps the right hinge `[217.5, 235.5]` by 18 mm →
`cover_hinge` (info; the source already has it 8.3 mm right of the spine centre). Logo zone grown by the margin:
x 91…116, y 136…147: nothing under it.

Expected server preflight for bookA with these settings: `page_count_low` disappears once the fix is applied (it
is shown with `fix: {add_blank_spreads: 3}` when the user starts from 0), `endpapers_skipped`, `mapping_used`
(scale, 98 %), `cover_relayout` ("The spine is 1.0 cm (for 26 pages)"), `cover_hinge` (e425), `crosses_gutter`
(s08 e452 and other spread-wide photos), `low_resolution`/`soft_resolution` per photo, plus font items as the
fonts on the computer decide.

Files: `00_cover.png`, `01_s01.png` … `10_s10.png`, `11_blank-1.png` … `13_blank-3.png` (endpapers skipped →
`endpapers_skipped` warning, because they hold text).

### 7.2 2024 (ProBook 19x19, 50 pages) → FotoPrix ProBook 21x21

Source: page 190 × 190, bleed 3; spread trim 380 × 190, bleed box `[−3, −3, 386, 196]`; cover panel 199 × 196,
spine 9 + 0.4 × 50 = 29. `P_t = 50` (endpapers skipped; within 40–60).

**Inner spreads** (auto → adapt; aspect 1.9694 vs 2.0792). `k = min(420/386, 202/196) = 1.030612` (fill would
be 1.088083). `Vw = 407.525`, `Vh = 196`, `V = [−13.762, −3, 407.525, 196]`; `gL = gR = 10.762`, `gT = gB = 0`.
4961 × 2386 px. Target `xT = k·(x + 13.762)`, `yT = k·(y + 3)`.
- s01: e511 photo → `[30.67, 19.89] – [202.17, 148.51]`; e512 photo → `[247.10, 19.89] – [368.71, 182.11]`;
  e514 text → `[30.67, 155.62] – [202.17, 182.11]`. Nothing touches an edge; nothing grows; the background
  colour fills about 11.1 mm on each side.
- s12: e645 text (x 223.3 … 383.0) touches the right edge but is text → not grown; target 244.32 … 408.91,
  clear of the 4 mm band.
- Growth example (any book): a full-bleed photo `x −3, y −3, w 386, h 196` touches all sides; left/right grow
  by 10.762 → `x −13.762, w 407.525` (aspect 1.969 → 2.079: the photo re-cover-fits and loses about 5 mm at the
  top and bottom in the target). A photo at `x 0, w 190` (left page, ending at the trim) grows to
  `x −13.762, w 203.762`.
- fill instead: k 1.088083, about 5.6 mm cut at top and bottom (target); fit: bands of 11.09 mm left and right.

**Cover.** `S = round(6.0 + 0.475 × 50) = 29.8`, `Wt = 200.5 + 18 + 29.8 + 18 + 200.5 = 466.8`, `Ht = 208.5`
→ **5513 × 2463** px. `k = 208.5/196 = 1.063776`, `V = [0, 0, 438.814, 196]`. Zones: Zb `[0, 218.5]`,
Zs `[218.5, 248.3]`, Zf `[248.3, 466.8]`. `Δback = 3.200`, `Δspine = 5.907`, `Δfront = 8.614`;
`gL = gR = 3.200` (elements touching the outer cover edges would grow by 3.2 virtual mm).
- e450 title `on: front` (x 27.9, w 142.1): absolute 255.9 → 264.514; target **281.38 … 432.55**, y 87.34 … 116.48;
  its centre 356.96 vs zone centre 357.55 (the source offset −0.55 × k).
- e8 spine text `on: spine`, rotation −90 (x −56, w 141, h 6): centre 213.5 → 219.407, target centre **233.40** =
  the target spine centre; rotated bbox x 230.21 … 236.59.
- Three-image cuts: `X(218.5) = 2581`, `X(248.3) = 2932` → 2581 / 351 / 2581 px. Without hinges: back
  `[0, 2368)`, spine `[2581, 2932)`, front `[3145, 5513)`.
- At 600 dpi the same cover is 11027 × 4925 px (the "large canvas" acceptance case, §13.5).

Files: `00_cover.png`, `01_s01.png` … `25_s25.png` (26 files). Expected server preflight: `endpapers_skipped`
(both endpapers hold a photo and text; with `endpapers: inner` they become 2 more double pages and `P_t = 54`,
still within 40–60), `mapping_used` (adapt, 103 %, "photos touching the left and right edges are extended"),
`grown` when a spread has edge-touching photos, `cover_relayout` ("The spine is 3.0 cm (for 50 pages)"; 29.8 mm
shown to 1 decimal in cm), plus resolution and font items.

---

## 8. Preflight

Item shape (both sources):

```json
{"code": "low_resolution", "level": "warning", "source": "server", "render": 1, "sid": "s01", "element": "e176",
 "where": "Pages 1-2", "what": {"type": "photo", "text": null},
 "message": "A photo on Pages 1-2 is only 71 dpi at this size. It will look blurry when printed.",
 "value": 71, "fix": null, "fix_label": null}
```

- `level`: `error` (export blocked), `warning` (the user must tick "I have read the warnings"), `info`.
- `where`: the SpreadInfo label ("Cover", "Pages 1-2", "Front endpaper"); cover items add the zone: "Cover (back)",
  "Cover (spine)", "Cover (front)". `what.text` = the first 30 characters of a text element.
- In messages, `<item>` is "a photo", "a picture", "a coloured shape", or `the text “…”`.
- `fix`: a settings patch the dialog applies with one click (`fix_label` is the button text).
- Geometric checks use target mm: element rotated bbox; for **text the content box** (box minus padding).
- One item per (code, render, element); identical items on many spreads may be grouped by the UI.

| code | level | by | when (exact) | message (English, simple words) |
|---|---|---|---|---|
| `unreadable_spread` | error | Go | a listed spread file has an error | "<where> cannot be read (spreads/<file> line <n>). Fix the file first." |
| `too_large` | error | Go | a render exceeds §5.1 limits | "These settings make an image of <W> × <H> pixels, more than Pliego can export. Choose a lower dpi." |
| `bad_size` | error | Go | a render would be < 1 px or its mm size is not a finite positive number | "<where> would be an image without pixels (<w> × <h> mm). Check the measurements." |
| `empty_piece` | error | Go | an output piece is < 1 px wide (e.g. a 0 mm or very thin spine at a low dpi, three-image cover) | spine: "The spine (<s> mm) is too narrow to be its own image at <dpi> dpi (less than 1 pixel). Choose a wider spine under Measurements, a higher dpi, or the one-image cover." |
| `missing_font` | warning | Go | a used family has status `missing` | "The font “<family>” is not on this computer. Its text will be printed with “<substitute>” instead. To use the right font, install “<family>” on this computer, then press Check again." (the bundled fallback “Go” is called "Pliego's standard font") |
| `font_load_failed` | warning | browser | a face did not load in the export renderer | "The font “<family>” could not be loaded. Its text will be printed with another font. To use the right font, install it on this computer, then press Check again." |
| `missing_photo` | warning | Go | `src`/mask/baked file missing or not decodable | "The file <path> is missing or cannot be read. <item> on <where> will not be printed." |
| `empty_photo` | warning | Go | visible photo without `src` | "Empty photo frame on <where>. It will not be printed; the background shows there." |
| `low_resolution` | warning | Go | effective dpi < **150** at the target size | "<item> on <where> is only <n> dpi at this size. It will look blurry when printed." |
| `soft_resolution` | info | Go | 150 ≤ effective dpi < **200** | "<item> on <where> is <n> dpi at this size. It may look a little soft." |
| `text_overflow` | warning | browser | `layoutText(...).overflow` | "The text “…” on <where> does not fit in its box. Part of it may overlap other things or be cut off." |
| `text_in_safety_band` | warning | Go | text content box overlaps an outer band or the gutter by > 0.1 mm | outer: "The text “…” on <where> is very close to the edge (in the hatched area of the provider's editor). It may be cut off." gutter: "The text “…” on <where> is in the middle fold. It may disappear into the binding." |
| `edge_in_safety_band` | info | Go | a non-text element's edge lies inside an outer band: 0.1 mm < distance d to the canvas edge < band | "<item> on <where> ends <d> mm from the page edge, inside the provider's hatched band. After cutting, a white strip of up to <d> mm may show. Move it in, or make it reach the edge." + when the mode is not adapt, the element could grow and "adapt" has a gap on that side: " With the page-shape mode “Adapt”, photos that touch the page edge are extended to the new edge." (e.g. a photo ending at the source trim keeps the white bleed strip, 3.26 mm, in fill mode) |
| `crosses_gutter` | info | Go | gutter > 0 and a non-text element overlaps the gutter band by > 0.1 mm | "<item> on <where> crosses the middle fold. The part in the fold (<g> cm) will be hard to see." |
| `cut_off` | warning (text) / info | Go | an element that does not touch the source edges extends > 0.5 mm past the target canvas | "Part of <item> on <where> is cut off at the <side> by the new page size." |
| `logo_zone` | warning | Go | product cover, any visible element overlaps `logo.rect` grown by `logo.margin` | "FotoPrix prints its logo at the bottom centre of the back cover. Part of <item> is under it and will be covered." |
| `cover_hinge` | info | Go | product cover, text content box overlaps a hinge zone by > 0.5 mm | "The text “…” is on the fold next to the spine. It may be hard to read there." |
| `split_by_cut` | info | Go | three-image layout, bbox extends > 0.5 mm on both sides of a cut | "<item> crosses from the <zone> into the <zone>. It is split between <file> and <file>; put the images edge to edge to join it." |
| `hinges_dropped` | warning | Go | three-image without hinges and an element overlaps a hinge zone by > 0.5 mm (also one info item always: "The 1.8 cm strips next to the spine are left out of the three images.") | "<item> is partly on the strip next to the spine, which is left out. That part will be missing." |
| `page_count_low` | warning | Go | `P_t` < `pages.min` | "This book has <P_t> pages. <product> needs at least <min>. Add <N> blank double pages at the end (in the background colour), or add pages in FotoPrix." `fix: {add_blank_spreads: current + N}`, N = ceil((min − P_t)/2), label "Add <N> blank double pages at the end" |
| `page_count_high` | warning | Go | `P_t` > `pages.max` | "This book has <P_t> pages; <product> allows at most <max>. Choose another product or remove pages." |
| `page_count_step` | warning | Go | `(P_t − min) mod step ≠ 0`, not shown with `endpapers_one_side` | "<product> needs a page count in steps of <step>. Add <N> blank double pages at the end." (fix, N = the fewest that reach a step); when blank double pages (+2 each) cannot reach one: "This book has <P_t> pages; <product> needs a page count in steps of <step> from <min>. Blank double pages cannot reach it: add or remove pages in the book." (no fix) |
| `endpapers_one_side` | warning | Go | `endpapers: page` on a product preset and exactly one endpaper on | "<provider> uses a single page after the cover AND before the back cover: turn on both endpapers in Book settings, or neither." |
| `endpapers_skipped` | warning | Go | `endpapers: skip` and an endpaper has a visible element or a background other than white | "Your book has endpaper pages with photos or text. <product> has no endpaper pages, so they are not exported. To keep them, choose “Endpapers: as double pages” (each adds 2 pages)." |
| `endpapers_as_pages` | info | Go | `endpapers: inner` | "The endpapers are exported as double pages (one half white). Use them as the first and last double page in FotoPrix. They add <n> pages." |
| `endpapers_single` | info | Go | `endpapers: page` on a product preset, at least one endpaper exported | "The first and last page are exported as single pages (<n> images, no bleed on the glued edge). <provider> counts them as pages: this book has <P_t> pages in all." |
| `mapping_used` | info | Go | product presets, one item for inner pages | scale: "The pages are scaled to <p> % to fit the canvas exactly. Nothing is cut and no margins are added." adapt: "The pages of this book (<w> × <h> cm) have a different shape. They are scaled to <p> % to the <height/width>; photos touching the <left and right / top and bottom> edges are extended, the rest gets the background colour." fill: "… scaled to <p> % to cover the canvas; about <c> mm is cut at the <sides>." fit: "… scaled to <p> %; bands of background colour are added at the <sides>." |
| `grown` | info | Go | ≥ 1 element grew | "<n> photos or shapes touching the page edge were extended to the new edge." |
| `cover_relayout` | info | Go | product wrap cover | "The cover is rearranged for the new size: back cover, spine and front cover each keep their content. The spine is <S/10, 1 decimal> cm (for <P_t> pages)." |
| `cover_one_piece` | info | Go | source one-piece cover onto a product | "This book's cover is one piece without a spine. It is scaled as a whole; check the spine area." |
| `no_cover` | info | Go | product preset and the book has no cover | "This book has no cover. Make the cover in FotoPrix." |

Effective dpi = (visible window width in source px, format §5.2, upright) ÷ (`w`·k / 25.4), using the element's
`w` after growth. Applies to photos and to baked rasters (raster px ÷ bbox width·k).

**Measured on the pixels (browser).** `split_by_cut` and `cover_hinge` are decided by Go on element boxes. During
Check the browser re-draws each such element's box twice at about 8 px/mm, with and without the element, and
keeps only the columns where the element visibly changes the picture (a white photo frame on white, the empty
part of a text box, transparent margins and covered parts do not count). An item whose visible content lies in
one piece (or outside the hinge zones) by all but ≤ 0.5 mm is **withdrawn**: the dialog does not show it and the
create request lists it in `browser.dismissed` (§9.2), so export.yaml does not record it. Only these two "Good
to know" codes can be withdrawn (Go refuses others), so a withdrawal never changes whether the export needs the
confirmation. On bookA (Fotolibro, three-image cover) this removes the `split_by_cut` items of e489 (the "66"
photo frame) and e425 (spine text) and the `cover_hinge` items of e425 and e172: the exported cover has ink only
in 208.1–216.7 mm, inside the spine 207.5–217.5.

---

## 9. HTTP API

### 9.1 Rules

- Auth: the existing session cookie / bearer token (ADR-016). **Every non-GET endpoint** also needs the
  `X-Pliego-Request` header and a same-server `Origin` when one is sent (`csrfOK`, ADR-019); otherwise 403.
- Errors: the usual `{"error": {"code", "message", …}}`. New codes: `busy` 409, `plan_changed` 409,
  `out_of_order` 409, `preflight_error` 422, `not_confirmed` 422, `wrong_size` 400, `too_large` 413,
  `gone` 410, `io` 500.
- `{job}`: 32 lowercase hex digits from the server. `{name}`: an export folder name matching
  `^[0-9]{8}-[0-9]{6}-[a-z0-9-]{1,60}(-[0-9]+)?$` that exists directly under `<project>/exports/` and holds an
  `export.yaml`.

### 9.2 Endpoints

| method and path | body | answer |
|---|---|---|
| `GET /api/export-presets` | | `{version, presets}` (§3) |
| `POST /api/projects/{pid}/export-plan` | `ExportSettings` | 200 `Plan` (no side effects) |
| `POST /api/projects/{pid}/exports` | `{settings, plan_hash, confirmed, browser?}` | 202 `{job: JobStatus, plan: Plan}` |
| `GET /api/projects/{pid}/exports` | | `{exports: [ExportSummary]}`, newest first |
| `GET /api/exports/{job}` | | `JobStatus` |
| `PUT /api/exports/{job}/renders/{n}/rows?y=Y&h=H` | raw RGBA, `application/octet-stream`, exactly `Wpx·H·4` bytes | 204 |
| `POST /api/exports/{job}/renders/{n}/done` | | 200 `{n, outputs: [FileInfo], status: JobStatus}` |
| `POST /api/exports/{job}/finish` | | 200 `JobStatus` (`state: done`) |
| `DELETE /api/exports/{job}` | | 200 `JobStatus` |
| `GET /api/projects/{pid}/exports/{name}/zip` | | `application/zip` stream |
| `POST /api/projects/{pid}/exports/{name}/open` | | 204; desktop mode only, else 403 `forbidden` |
| `DELETE /api/projects/{pid}/exports/{name}` | | 204; removes a finished export folder (404 unknown name, 409 `in_use` when the folder cannot be moved) |

`GET /api/app` gains `"export": {"open_folder": <desktop mode>, "max_render_px": 100000000,
"max_band_bytes": 67108864}`.

Details:
- **Create**: Go recomputes the plan from `settings`. Its `plan_hash` must equal the one the user checked
  (else 409 `plan_changed` with the new hash: a spread changed; the UI re-runs Check). Any `error` item → 422
  `preflight_error`; any `warning` with `confirmed: false` → 422 `not_confirmed`. Another active job for the
  project **folder** (the same folder under another pid spelling, e.g. another letter case on Windows, is the same
  book), or 2 active jobs in the server → 409 `busy` `{job}` (the dialog offers "Stop the other export and start
  this one" when `job` is set). Optional `browser: {items, dismissed}`: the browser's own findings (`font_load_failed`,
  `text_overflow`; level warning/info; recorded in export.yaml with `source: browser`; a browser warning also needs
  `confirmed`) and the server items it withdrew after measuring the pixels (`[{code, render, element}]`, only
  `split_by_cut` / `cover_hinge`, §8); anything else → 400. A plan whose JSON cannot be encoded is never answered
  with an empty body: degenerate measurements are a 400 when planning.
- **Rows**: renders are sent in order `n = 0, 1, …`, rows of a render top to bottom. `y` must equal the next
  expected row; a repeat of rows already received (`y + H ≤ next_y`) answers 204 and is ignored (safe retry);
  anything else → 409 `out_of_order {n, next_y}`. `1 ≤ H ≤ 2048`, body ≤ `max_band_bytes`; wrong length →
  400 `wrong_size`. Rows for a canceled/failed job → 410 `gone`. One band upload per job at a time: a second
  concurrent PUT → 409 `out_of_order` before its band is allocated. `y` is checked as `0 ≤ y ≤ Hpx − H` (no overflow).
- **Done**: all `Hpx` rows received, else 409 `out_of_order`. Go encodes every output of the render
  (synchronously; seconds for big TIFFs), writes them into the temp folder, hashes them and frees the buffer.
- **Finish**: all renders done; writes `export.yaml`, renames the temp folder to its final name.
- **Delete** (`/api/exports/{job}`): running job → canceled, temp folder removed. Finished job → only forgotten
  (its files stay). The dialog also sends it with `fetch(…, {keepalive: true})` on `pagehide` when the tab is
  closed or reloaded during an export. Export folders are removed only by
  `DELETE /api/projects/{pid}/exports/{name}` (the dialog's "Delete" under Earlier exports, after a confirmation):
  the folder is renamed to `.tmp-del-<name>` first, then removed.
- **ZIP**: files in name order plus `export.yaml`; PNG/JPEG stored, TIFF and YAML deflated (BestSpeed); ZIP64
  as needed; `Content-Disposition: attachment; filename="<pid-ascii>-<name>.zip"; filename*=UTF-8''…`.
- **Open**: opens the export folder in the file manager (`explorer.exe <path>` on Windows, exit code ignored;
  `open` on macOS; `xdg-open` on Linux) via `desktop.OpenFolder`.

### 9.3 JSON shapes

**Plan**
```json
{
  "plan_hash": "9f2c0e1ab3d4c5e6",
  "project": "bookA",
  "book_rev": "3be0c4a1d2e5f607",
  "settings": { "…": "normalized ExportSettings" },
  "preset": {"id": "fotoprix-fotolibro-20x15", "name": "…", "provider": "FotoPrix web", "target": "product"},
  "product": { "…": "ProductGeometry used (null for book presets)" },
  "book": {"page_count": 20, "page": [201, 147], "bleed": 3, "cover": {"width": 210, "height": 153, "spine": 11, "bleed": 6}},
  "target": {"page_count": 26, "spine_mm": 10.0, "inner_mm": [400, 150], "inner_px": [4724, 1772],
             "cover_mm": [425.0, 153], "cover_px": [5020, 1807], "mode": "scale", "k_inner": 0.980392156863, "k_cover": 1.0},
  "renders": [ Render, … ],
  "preflight": [ PreflightItem, … ],
  "totals": {"renders": 14, "files": 14, "pixels": 117893204, "rows": 24843, "estimated_bytes": 353679612}
}
```
`plan_hash` = first 16 hex digits of sha256 over the canonical JSON of `{settings, product, book_rev, spread
revs, renders without doc}`. `totals`: `pixels` = Σ Wpx·Hpx over renders, `rows` = Σ Hpx (the progress
denominator), `estimated_bytes` = `pixels · 3` (the uncompressed size: exact for TIFF within headers, an upper
bound for PNG/JPEG, often many times too large, so the dialog shows it for TIFF only). Example numbers are bookA's (§7.1): cover 5020 × 1807 +
13 × 4724 × 1772.

**Render**
```json
{
  "n": 0, "kind": "cover", "sid": "cover", "label": "Cover", "mode": "panels",
  "px": [5020, 1807], "mm": [425.0, 153], "k": 1.0,
  "area": [0, 0, 425.0, 153],
  "doc": {"id": "cover", "rev": "9c1e4b20aa7d3f11", "info": { "…": "§5.6" }, "spread": { "…": "§5.6" }},
  "outputs": [{"file": "00_cover.png", "piece": "whole", "rect": [0, 0, 5020, 1807], "mm": [425.0, 153]}],
  "guides": {"safety": [], "gutter": null, "folds": [207.5, 217.5], "hinges": [[189.5, 18], [217.5, 18]],
             "cuts": [], "logo": [93, 138, 21, 7]}
}
```
- `kind`: `cover`, `endpaper-front`, `endpaper-back`, `spread`, `page`, `blank`. `sid` is null for blanks.
- `target_label` (added 2026-12-19): what the image is in the product. Provider presets count the target book's
  double pages in order, blanks and endpapers-as-pages included: "Double page 2 (pages 3-4)"; the cover is "Cover".
  Book presets repeat `label`. The dialog shows it on the previews and next to every file; export.yaml writes it
  as `label`. File names keep `NN_<sid>` (§10, a user decision).
- `mode`: `identity`, `scale`, `adapt`, `fill`, `fit`, `panels`.
- `piece`: `whole`, `back`, `spine`, `front`, `left`, `right`.
- `guides` are in **target mm**, for the dialog's preview overlay only (never rendered into files):
  `safety` = outer band rects, `gutter` = rect or null, `folds` = x lines, `hinges` = `[x, w]`, `cuts` = x of
  three-image cuts, `logo` = rect or null.

**JobStatus**
```json
{"job": "3f9c…", "project": "bookA", "state": "rendering", "preset": "fotoprix-fotolibro-20x15",
 "renders_total": 14, "renders_done": 3, "rows_total": 24843, "rows_done": 5863, "progress": 0.236,
 "current": {"n": 3, "next_y": 512},
 "files": [ FileInfo, … ], "folder": null, "path": null,
 "error": null, "started": "2026-12-16T18:30:05+01:00", "finished": null}
```
`rows_done` = Σ Hpx of done renders + `current.next_y` (here 1807 + 1772 + 1772 + 512); `progress` =
`rows_done / rows_total`, 4 decimals max.
`state`: `rendering`, `finishing`, `done`, `failed`, `canceled`. `folder` = the final folder name once done;
`path` = its absolute path in desktop mode only (null in server mode). `error`: `{code, message}` with codes
`abandoned`, `io`, `internal`.

**FileInfo** `{"file": "00_cover.png", "px": [5020, 1807], "bytes": 4567890, "sha256": "…"}`

**ExportSummary** `{"name", "created", "preset", "preset_name", "format", "dpi", "files", "bytes", "cover_layout",
"cover_hinges", "endpapers", "add_blank_spreads", "mapping", "mode", "page_count"}` (the last seven from export.yaml,
so the dialog can say what sets an export apart: "26 pages · cover in 3 images · +3 blank double pages").

### 9.4 Limits, temp files, concurrency (Go)

- Active jobs: 1 per project, 2 per server. Renders of a job are sequential; Go holds **one** render buffer at a
  time (RGB, 3 bytes per px: at most 300 MB at 100 Mpx).
- Temp folder: `<project>/exports/.tmp-<job>/`. Final: `<project>/exports/<YYYYMMDD-HHMMSS>-<preset id>/`
  (local time; `-2`, `-3`… if taken), by rename at finish. Cancel, failure or abandonment removes the temp
  folder. Stale `.tmp-*` folders (no live job of the manager uses them, e.g. after a crash) are removed when a job
  is created, when the project's export list is read, and for every project when the server starts.
- "One per project" compares the canonical project folder, never the pid string.
- A job with no request for **10 minutes** becomes `failed` (`abandoned`) and its temp folder is removed.
  Finished jobs are forgotten after 1 hour (the folder stays; ZIP/open use the folder name).
- Pixels arriving with alpha < 255 are composited over white: `c' = (c·a + 255·(255 − a) + 127) / 255`.
- Paths are never taken from the client; every path is resolved under the project (`project.Resolve`).

---

## 10. Files

### 10.1 Layout and names

```
<project>/exports/20261216-183005-fotoprix-fotolibro-20x15/
  00_cover.png                (or 00a_cover-back.png, 00b_cover-spine.png, 00c_cover-front.png)
  01_s01.png … 10_s10.png
  11_blank-1.png … 13_blank-3.png
  export.yaml
```
- Order = book order: cover, `endpaper-front`, inner spreads, blanks, `endpaper-back`. `NN` = render index,
  2 digits (3 when there are more than 100 renders). Name = `NN_<sid>` (`blank-<i>` for blanks);
  single pages `NN_<sid>-left`, `NN_<sid>-right`; cover pieces `00a_cover-back`, `00b_cover-spine`,
  `00c_cover-front`. With `only`, the numbers stay those of the full export.
- Extensions: `.tif`, `.png`, `.jpg`.
- `exports/` is already in the project's `.gitignore`.

### 10.2 `export.yaml`

```yaml
pliego_export: 1
created: 2026-12-16T18:30:05+01:00
app: {name: pliego, version: 0.1.0}
project: {id: bookA, title: "Summer holidays", book_rev: 3be0c4a1d2e5f607}
preset: {id: fotoprix-fotolibro-20x15, name: "FotoPrix web – Fotolibro 20x15 (Tapa dura laminada mate)", provider: FotoPrix web}
settings: {format: png, dpi: 300, mapping: auto, cover_layout: one, cover_hinges: true, endpapers: skip,
           add_blank_spreads: 3, spine_mm: null, edge_tolerance: 0.5, color: sRGB,
           png: {srgb_chunk: true}, jpeg: {quality: 100, subsampling: "4:4:4"}, tiff: {compression: none}}
product: { … the ProductGeometry used, after the user's edits … }
book: {page_count: 20, page_mm: [201, 147], bleed_mm: 3, cover_mm: {panel: [210, 153], spine: 11, bleed: 6}}
target: {page_count: 26, spine_mm: 10, inner_mm: [400, 150], inner_px: [4724, 1772], cover_mm: [425, 153], cover_px: [5020, 1807], mode: scale}
files:
  - file: 00_cover.png
    kind: cover
    sid: cover
    source_rev: 9c1e4b20aa7d3f11
    mode: panels
    k: 1
    piece: whole
    px: [5020, 1807]
    mm: [425, 153]
    cm: [42.5, 15.3]
    dpi: 300
    cover_rect_px: [0, 0, 5020, 1807]      # pieces: position on the full cover
    cover_rect_mm: [0, 0, 425, 153]
    bytes: 4567890
    sha256: 5d41402abc4b2a76b9719d911017c592…
  - file: 01_s01.png
    kind: spread
    sid: s01
    …
preflight:                                  # what the user saw and confirmed
  - {code: low_resolution, level: warning, where: "Pages 1-2", element: e176, message: "…"}
```
mm values rounded to 0.001, `k` to 6 decimals. `cover_rect_*` only on cover outputs. Added 2026-12-19: every file has
`label` (the render's `target_label`); cover pieces also have `actual_mm` / `actual_cm` (§6); `preflight` lists the
server items minus those the browser withdrew (§8), then the browser's items with `source: browser`.
export.yaml sits next to the images; the result screen says it is Pliego's record and must not be uploaded.

---

## 11. Encoders (Go, `internal/export`)

All outputs: 8-bit sRGB RGB, opaque, dpi metadata = `settings.dpi`, sRGB declared.

**sRGB profile** (`icc.go`): a compact ICC v2.1 display profile generated by code (no third-party bytes):
class `mntr`, space `RGB `, PCS `XYZ `, D50; tags `desc` ("sRGB (Pliego)"), `cprt` ("No copyright, use
freely"), `wtpt` (0.9642, 1.0, 0.8249), `rXYZ` (0.4361, 0.2225, 0.0139), `gXYZ` (0.3851, 0.7169, 0.0971),
`bXYZ` (0.1431, 0.0606, 0.7141) as s15Fixed16, `rTRC`/`gTRC`/`bTRC` sharing one `curv` of 1024 entries of the
sRGB EOTF. Header size field = byte length, tags 4-byte aligned.

| format | requirements |
|---|---|
| **TIFF** (`.tif`) | baseline, little-endian `II*\0`, uncompressed, RGB chunky 8-8-8. Tags in ascending order: 254 NewSubfileType 0; 256/257 width/height LONG; 258 BitsPerSample 8,8,8; 259 Compression 1; 262 Photometric 2; 273 StripOffsets; 274 Orientation 1; 277 SamplesPerPixel 3; 278 RowsPerStrip = max(1, floor(1 MiB / (W·3))); 279 StripByteCounts; 282/283 X/YResolution RATIONAL dpi/1; 284 PlanarConfiguration 1; 296 ResolutionUnit 2 (inch); 305 Software "Pliego <version>"; 306 DateTime "YYYY:MM:DD HH:MM:SS"; 34675 ICC profile (UNDEFINED). Classic TIFF (files < 4 GiB, guaranteed by the px limit) |
| **PNG** (`.png`) | IHDR colour type 2, depth 8, no interlace; before IDAT: `sRGB` (intent 0), `gAMA` 45455, `cHRM` (31270, 32900, 64000, 33000, 30000, 60000, 15000, 6000), `pHYs` = `round(dpi / 0.0254)` px per metre both axes, unit 1 (300 dpi → 11811); `tEXt` Software. **No `iCCP`** (PNG forbids it together with `sRGB`). zlib default level, per-row adaptive filter |
| **JPEG** (`.jpg`) | vendored copy of the Go stdlib `image/jpeg` writer in `internal/export/jpeg444/` (BSD licence and `LICENSE` file kept), changed to: quality 100 (all quantisation values 1), **4:4:4** (sampling 0x11 for Y, Cb, Cr), baseline huffman tables; markers SOI, APP0 JFIF 1.01 units 1, X/Y density = dpi, no thumbnail; APP2 `ICC_PROFILE\0` (seq 1 of 1) with the sRGB profile; DQT; SOF0; DHT; SOS; EOI |

**Conformance tests** (Go, `internal/export/*_test.go`, on generated images, e.g. 37 × 23 random RGB and
5020 × 7 gradients):
- TIFF: walk the IFD: every tag above with the exact type and value; strips cover the image; decode with
  `golang.org/x/image/tiff` and compare pixels exactly; tag 34675 equals the profile bytes.
- PNG: walk chunks, check every CRC, chunk order (`sRGB`/`gAMA`/`cHRM`/`pHYs` before IDAT), no `iCCP`, `pHYs`
  = 11811/11811/1 at 300 dpi and 23622 at 600; decode with `image/png` and compare exactly.
- JPEG: parse markers: APP0 `JFIF\0` units 1 and density = dpi; APP2 profile intact; SOF0 3 components each
  sampling 0x11; every DQT value 1; decode with `image/jpeg`: result is `*image.YCbCr` with
  `YCbCrSubsampleRatio444`; per-channel max error ≤ 4 and mean ≤ 0.6 against the source.
- ICC: header signature `acsp` at 36, size field = length, version 2.1, required tags present, XYZ values within
  1e-4 of the values above, curve monotonic with endpoints 0 and 65535.
- Pieces: a three-image render's pieces concatenated equal the one-image file pixel for pixel.

---

## 12. Browser rendering pipeline (UI builder)

1. **Reuse, do not fork**: `render/renderer.js` (`prepareSpread`, `drawSpread`), `images.js`, `fonts.js`,
   `text.js`, `fill.js`, `photo.js`, `adjust.js`, `shadow.js`, `baked.js`, `model/*`. The project object is the
   normal `GET /api/projects/{pid}` response (a shallow copy with `geometry.page_count = plan.target.page_count`).
2. **Renderer changes** (small, behaviour-preserving for the viewer):
   - R1 `fill.js` `backgroundParts`: extend to `bleed_box` edges (§5.6).
   - R2 `fonts.js`: use `globalThis.document?.fonts ?? globalThis.fonts` so faces register and load inside a
     worker (today `loadFaces` returns early without `document`).
   - R3 `images.js`: an `ImageStore` option `{lossless: true}` that adds `lossless=1` to display URLs, and
     `dispose()` that closes every bitmap. Quality `print`: no cap, requests `max = bucket` (lossless PNG
     derivative by Go) when the need ≤ 4096 px and the original is larger, else `max = 0`.
3. **Go side of R3** (Go builder): `GET …/display/{path}?max=N&lossless=1` encodes derivatives as PNG
   (cache name with `-L`); originals are still served as-is when `CanServeOriginal`.
4. **Worker**: `web/js/export/export-worker.js`, a module worker (`new Worker(url, {type: 'module'})`) with
   `OffscreenCanvas`. It loads fonts and images, renders bands and **PUTs the rows itself** (same-origin fetch
   carries the cookie; it adds `X-Pliego-Request: export`). The main thread only gets progress messages.
   **Fallback** when module workers, `OffscreenCanvas` 2D or `self.fonts` are missing: the same `band-render.js`
   runs on the main thread, yielding (`setTimeout 0`) between bands.
   Worker-safety audit of the reused modules (2026-12-17): `renderer.js`, `adjust.js` and `text.js` already prefer
   `OffscreenCanvas`; `images.js` decodes with `createImageBitmap` (its `new Image()`/`document` fallback is never
   reached in a worker); `fonts.js` needs R2; `api.js` reads `location.search` for `?mock`, and in a worker that
   is the worker's URL, so create the worker as `new URL('./export-worker.js' + location.search, import.meta.url)`
   so mock mode carries over. Nothing under `web/js/ui/` or `util/dom.js` may be imported by the worker.
5. **Fonts first**: during Check the worker registers every face used by all renders and waits for all of them
   (`FontFace.load()`); failures become `font_load_failed`. Text overflow (`layoutText(project, el).overflow`)
   is computed there too. Export starts only after this.
6. **Band render** (`web/js/export/band-render.js`, the one function used by the worker, the fallback and the
   dialog's 1:1 preview):
   ```js
   // Render rows [y, y + h) of a plan render. Returns ImageData (Wpx × h).
   export async function renderBand(project, render, store, y, h, {overlap = 128} = {})
   ```
   - canvas `Wpx × (h + top + bottom)`, `top = min(overlap, y)`, `bottom = min(overlap, Hpx − y − h)`, context
     `getContext('2d', {willReadFrequently: true})` (CPU raster, identical in worker and page);
   - fill white; `sx = Wpx/area.w`, `sy = Hpx/area.h`;
     `ctx.setTransform(sx, 0, 0, sy, −area.x·sx, −area.y·sy − (y − top))`;
     `drawSpread(ctx, project, render.doc, store, {clip: 'bleed', placeholders: false, quality: 'print'})`;
   - `getImageData(0, top, Wpx, h)`. The overlap keeps shadows and blurs identical across band edges.
   - `prepareSpread(project, doc, store, {scale: sx, quality: 'print'})` once per render.
   - Band height `h = clamp(floor(2^24 / Wpx) − 2·overlap, 64, 1024)` (1024 for every preset at 300 dpi).
7. **Memory**: one `ImageStore` per render, `dispose()`d after its `done`; at most one band canvas plus one
   ImageData alive. Must work for 6360 × 2864 and the 11027 × 4925 cover (600 dpi).
8. **Same pixels as the preview**: the dialog's previews and 1:1 view call `renderBand` on the plan's docs with
   the same store options, so they equal the files exactly. (The viewer uses JPEG display derivatives and the
   GPU canvas; it may differ below one pixel, as format §9 allows.)
   Measured 2026-12-19: Chromium anti-aliases a clipped photo edge that covers part of a pixel on a visible
   `HTMLCanvasElement` but not on an `OffscreenCanvas` (the export ends the photo at the nearest pixel centre: its
   position is right). So the viewer and a file can differ on **one pixel row or column along photo edges** (up to
   about 127 levels there, ≤ 1 level elsewhere; bookA s01 row 1539, 2024 s01 four columns). The dialog's previews and zoom
   are therefore drawn on an `OffscreenCanvas` like the files and then copied to the visible canvas (their
   pictures are still the JPEG display images at screen size).
9. **Progress and Stop**: progress = rows sent / total rows. Stop asks inside the dialog ("Stop exporting? The
   files made so far are deleted."), terminates the worker and sends `DELETE /api/exports/{job}`, then reads the
   job state and says what happened.

Worker messages (UI-internal, recommended): page → worker `{type: 'check', pid, project, plan}`,
`{type: 'export', job, plan}`, `{type: 'cancel'}`; worker → page `{type: 'checked', items}`,
`{type: 'progress', n, rows, rows_total}`, `{type: 'render-done', n, outputs}`, `{type: 'finished', status}`,
`{type: 'error', message}`.

---

## 13. Division of work

### 13.1 Go builder owns

| file | content |
|---|---|
| `internal/export/presets.yaml`, `presets.go` | §3: embed, parse, validate, JSON for the endpoint |
| `internal/export/settings.go` | §4 normalize/validate |
| `internal/export/plan.go` (+ `geometry.go` as needed) | §5, §6: renders, V, k, growth, cover re-layout, mapped docs, pieces, guides, plan hash |
| `internal/export/preflight.go` | §8 server-side items |
| `internal/export/job.go` | job manager, temp folders, row assembly, timeouts |
| `internal/export/tiff.go`, `png.go`, `icc.go`, `jpeg444/` | §11 |
| `internal/export/manifest.go`, `zip.go` | export.yaml, ZIP, export list |
| `internal/export/*_test.go` | conformance (§11), worked examples of §7 as table tests, presets validation |
| `internal/server/exports.go`, `exports_test.go` | §9 handlers (httptest: auth, CSRF, order, sizes, cancel, finish, zip, open in server mode → 403) |
| `internal/desktop/desktop.go` | add `OpenFolder(path string) error` |
| `internal/media` + `handleDisplay` in `internal/server/handlers.go` | `lossless=1` (§12.3) |
| `testdata/projects/export-fl20x15/`, `testdata/projects/export-pb19/` | small synthetic projects with the bookA / 2024 geometry and the element boxes of §7, generated images only (no private photos) |

Optional real-book test, read-only, skipped unless `PLIEGO_REAL_PROJECTS` points at `<workspace>\projects`:
plans for bookA and 2024 reproduce §7's numbers.

### 13.2 UI builder owns

| file | content |
|---|---|
| `web/js/export/export-dialog.js` | §1 dialog: presets, editable settings and measurements, Check, preflight list with fixes, previews with guides, confirm, progress, Stop, result (Open folder, Download ZIP) |
| `web/js/export/export-api.js` | fetch wrappers for §9 (keeps `api.js` untouched) |
| `web/js/export/export-worker.js`, `band-render.js`, `preflight-browser.js` | §12 |
| `web/js/render/fill.js`, `fonts.js`, `images.js` | R1, R2, R3 only |
| `web/css/export.css` | dialog styles |
| `web/test/export-test.js`, `web/dev/mock-api.js` (export routes) | browser checks: R1 unchanged for normal spreads and filling `V`; banded render equals a one-shot render of the same doc (bands of 37 and 1024 rows; max channel difference ≤ 1, ≥ 99.99 % identical); worker and page renders agree; fonts load in the worker |
| `README.md` | user section "Export for printing" |

### 13.3 Shared files: one-line registrations only

| file | owner | edit |
|---|---|---|
| `internal/server/server.go` | Go | a struct field, its initialisation in `New`, one call `s.routesExport(m)` (routes live in `exports.go`) |
| `internal/server/handlers.go` | Go | one `"export": s.exportAppInfo()` entry in `handleApp` (+ the `lossless` parameter in `handleDisplay`) |
| `web/index.html` | UI | one `<link rel="stylesheet" href="/css/export.css">` |
| `web/js/ui/viewer.js` | UI | the "Export for printing" button that calls `openExportDialog(project)` |
| `web/test/test.js` (or `web/test/index.html`) | UI | one import of `export-test.js` |
| `docs/architecture.md`, `docs/decisions.md`, this file | both | append to §13.6 only; re-read before editing |

### 13.4 The interface between the builders

Exactly the JSON of §3.2 (Preset), §4 (ExportSettings), §8 (PreflightItem), §9.3 (Plan, Render, JobStatus,
FileInfo, ExportSummary) and the mapped doc of §5.6. The UI never computes geometry: it shows `plan.target`,
`render.px/mm`, `outputs`, `guides` and renders `render.doc` over `render.area`. Until the Go side is ready the
UI builder works against `web/dev/mock-api.js` returning a hand-made plan for `sample-20x15`.

### 13.5 Acceptance (after both builders; scratch output only in `<workspace>\work\export\` or the
projects' own `exports/`)

- `go vet ./...` clean, `gofmt` clean, `go test ./...`, `go run ./internal/devtools/webtest`,
  `go build -o bin/pliego.exe ./cmd/pliego` all pass.
- Headless Edge via `<workspace>\work\importer\verify\vis\cdp.py` (PowerShell): bookA with the FotoPrix
  Fotolibro preset, fix "add 3 blank double pages" → 14 PNGs: cover 5020 × 1807, spreads 4724 × 1772, pHYs
  11811; export.yaml sha256 values match the files; ZIP downloads. 2024 with the ProBook preset → cover
  5513 × 2463, 25 spreads 4961 × 2386, `endpapers_skipped` shown. The three-image cover (hinges on) joined
  equals the one-image cover pixel for pixel. A 600 dpi ProBook cover (11027 × 4925) exports without error
  while the page stays responsive. Stop removes the temp folder. JPEG files are 4:4:4 and q100; TIFF files carry
  the resolution and ICC tags.
- One exported spread compared with `renderBand` of the same doc in the page: identical.

### 13.6 Changes during implementation

(append: date, builder, section, change, reason)

- 2026-12-17, Go builder, §13.1: the synthetic test projects live in **`testdata/export/`** (`export-fl20x15`,
  `export-pb19`), not `testdata/projects/`: the existing workspace tests (project, server) count the projects
  under `testdata/projects/`. Images are generated (gradients), no photos.
- 2026-12-17, Go builder, §9.3 Render: `n` is the position in `plan.renders` (contiguous, the `{n}` of the row and
  done URLs). New key **`number`** = the `NN` of the file names (full-export numbering, so with `only` it differs
  from `n`). Output gains **`mm_rect`** `[x, 0, w, h]` = the piece's nominal rect in target mm on the render
  (export.yaml `cover_rect_mm`).
- 2026-12-17, Go builder, §5.3 single pages: one render per spread (the spread's bleed box) with **two outputs**
  `-left` / `-right` cut from it (they overlap by 2 × bleed at the fold), as §2 and §10 describe; not two renders.
  Each piece is `pw + 2b` wide (2445 px for bookA).
- 2026-12-17, Go builder, §8: `endpapers_skipped` is one item for both endpapers; for book presets its message is
  "Your book has endpaper pages with photos or text. With these settings they are not exported." `logo_zone`
  names `preset.provider` ("FotoPrix web prints its logo…"). `missing_font` only for families used by an exported
  render (or the page-number font when inner pages are exported). `grown` is one item per render. Items are sorted
  error, warning, info. The "touches the source edges" test (growth exemption of `cut_off`) uses all four trim
  edges, also on covers (bookA e425 overhangs top and bottom in the source and is not reported).
- 2026-12-17, Go builder, §8 `split_by_cut`: the cuts are always `B + H` and `B + H + S` (also without hinges; the
  dropped strips are `hinges_dropped`); an element spanning all three pieces lists the three files.
- 2026-12-17, Go builder, §4: `settings.mapping` is `""` for book presets. `busy` carries `{job: null}` when the
  server-wide limit (2) is reached. §9.2 Rows: rows for an already finished render count as an exact repeat (204).
- 2026-12-17, Go builder, §11: the JPEG encoder is `internal/export/jpeg444` (`EncodeRGB` on packed RGB); the
  render buffer is packed RGB (`export.RGB`), alpha composited on arrival.
- 2026-12-17, UI builder, §12.6 band render: the band canvas starts on a device row that is a multiple of 16
  (`top = y − 16·floor(max(0, y − overlap)/16)`, so `overlap ≤ top < overlap + 16`) and the area translation is
  rounded to 1/256 px (`round(−area.x·sx·256)/256`, same for y; at most 1/512 px). Reason: Chrome dithers gradients
  by device position and rasterises in float32; without this, 37-row bands differed from a one-shot render on
  ~3 % of the pixels of a spread with a gradient background. Measured now (webtest): plain fills, gradients,
  upright images: max 1, 99.9999 % identical; rotated/masked photos with soft shadows (sample s02) at 1024-row
  bands, 300 dpi: max 4, 99.995 % identical; with 37-row bands a single rotated-edge pixel can differ by up to
  ~105 levels (anti-aliasing coverage flip), 99.97 % identical. The §13.2 "max ≤ 1" holds for everything but
  rotated edges and soft shadows; the browser test asserts ≥ 99.95 % identical and ≤ 0.002 % of pixels off by
  more than 8 levels for those. Worker and page renders of the same band are identical (max 0).
- 2026-12-17, UI builder, §12.4 worker URL: the worker is created with `?mock` only when the page runs in mock
  mode (not the whole `location.search`). In mock mode the mock's jobs live in the page, so the worker relays
  its row/done/finish calls to the page (`{type: 'io'}` → `{type: 'io-reply'}`); with the real server it PUTs
  itself. Fallback (no module worker / OffscreenCanvas / `self.fonts`): same code on the main thread.
- 2026-12-17, UI builder, §13.4 mock: `web/dev/mock-export-plan.js` is a JS mirror of §5, §6, §8 (server items)
  used by `web/dev/mock-export.js` and by `web/test/export-test.js`, which checks the worked examples of §7
  (bookA spread and cover, 2024 spread growth/fill/fit and cover, piece cuts 2451/2569 and 2581/2932, totals
  117893204 px / 24843 rows). The production UI does not import it. Choices made there where §8 left room:
  one `split_by_cut` item per element (naming every piece it touches); `cover_hinge` uses the
  text content box (so the padding counts).
- 2026-12-17, integration, §8 messages: `page_count_low` reuses the fix label in its text ("Add 1 blank double page at the end"); `grown` says "1 photo or shape … was extended" for one element; `split_by_cut` for an element in all three pieces reads "<item> reaches over the spine into the back and front covers. It is split between …" (two pieces: unchanged "crosses from the <zone> into the <zone>"). The mock and its browser test follow.
- 2026-12-17, integration, §1 step 3 (dialog): the Measurements fields show cm with up to 6 decimals (the per-page spine growth is 0.00347 cm) and accept any decimal (`step="any"`), so browser form validation can never block Check; the result list shows each file's nominal cm from the plan output `mm`, not px ÷ dpi.
- 2026-12-17, integration, §13.5: acceptance run through the browser on bookA, 2024, BookC and the samples, re-checked by `internal/devtools/exportcheck` (new dev tool: parses PNG/JPEG/TIFF containers, sizes, dpi, sha256, ZIP, joined cover pieces, rows vs a raw browser band). Results in milestone-4.md.
- 2026-12-19, verification fixes (three verifiers; details in milestone-4.md "Fixed after verification"):
  §9.4 the per-book busy check compares the canonical project folder (on Windows `EXPORT-FL20X15` started a second
  job for the same folder and deleted the first one's temp folder); stale `.tmp-*` cleanup never touches a live
  job and also runs at server start and when the export list is read; `PutRows` checks `y ≤ Hpx − h` (no
  overflow) and reads one band per job at a time (409 `out_of_order` for a concurrent PUT, before allocating).
  §3.2/§4 `cover.spine.round` must be 0.01–100 mm and the logo rect finite; plans with non-finite sizes are a 400;
  `planHash` fails instead of hashing an empty input; the handlers never answer an empty 200/202. §8 new errors
  `bad_size` and `empty_piece` (a 0 mm spine in a three-image cover was accepted and failed at Done);
  `edge_in_safety_band` gives the strip width and points to "Adapt"; `missing_font` / `font_load_failed` say how
  to fix it; `split_by_cut` and `cover_hinge` are re-measured on the pixels in the browser and withdrawn when
  nothing visible is split or on the fold (create request `browser.dismissed`; browser items now recorded in
  export.yaml). §9.2 new `DELETE /api/projects/{pid}/exports/{name}`; ExportSummary gains seven settings fields;
  Render gains `target_label`; the dialog cancels its job with a keepalive DELETE on `pagehide` and offers to stop
  an orphan job named by `busy`. §6/§10.2 cover pieces record `actual_mm` / `actual_cm`; files record `label`.
  §12.4 worker messages carry a request id `req` echoed in every reply (two Checks at once mixed up their answers).
  §12.8 the dialog's previews are drawn on an OffscreenCanvas (the viewer's visible canvas anti-aliases clipped
  photo edges differently).
- 2026-12-19, Hofmann presets: `hofmann-cuadrado-21x21` and `hofmann-apaisado-20x15` (§3.3, §3.4; sizes
  estimated from editor screenshots, ±1 mm, said in `notes`, which the dialog shows). §3.2 new optional
  `cover.bleed` (canvas part outside the cut on all four sides; the source cover's trim maps inside it and
  elements reaching the source bleed grow into it) and `cover.logo.what` (the logo_zone message: "Hofmann prints a
  barcode at the bottom right of the back cover…"). `cover.hinge: 0` is allowed: no hinge guides, no
  `cover_hinge` / `hinges_dropped` items, three-image cuts are back | spine | front whatever `cover_hinges` says,
  and the dialog hides the "Panels without hinges" checkbox.
- 2026-12-21, endpapers as single pages (Hofmann): `endpapers: page` is now allowed for product presets (the validator
  no longer says "skip or inner only"); both Hofmann presets offer `[page, skip]` and default to `page` (FotoPrix
  presets are unchanged: `[skip, inner]`, default `skip`; whether FotoPrix has single first and last pages is still
  unknown, §14). §5.4: the single page is `pw + b` wide (bleed on the outer edge, the top and the bottom; none on the
  glued edge: the front page is the right half of its sheet, the back page the left half) and `ph + 2b` high, `b` =
  the book's own bleed. This is a decision from the screenshots, not a measurement: Hofmann's upload rules are
  unconfirmed. Page count: each single page is 1 page, so `P_t = 24` for 1 + 11 double pages + 1; the spine follows
  `P_t`. Preflight: new info `endpapers_single`; `endpapers_skipped` says "choose Endpapers: as single pages" for
  presets that offer it. Render labels "First page (single)" / "Last page (single)"; with a single first page the double
  pages are labelled "pages 2-3", "4-5", … The two Hofmann presets now have `suggest_for` (their product names), so Export suggests them. New Hofmann books get the endpapers by default (start-screen.md). The JS mock
  (`web/dev/mock-export-plan.js`) only mirrors the FotoPrix presets and was not changed.
- 2026-12-24, review fixes (Go builder). §5.4: a product single page is now half of the provider's double page
  (`inner.width / 2 × inner.height`, e.g. Hofmann 20x15 204.5 × 159 mm, not the source page's 204 × 153), mapped
  with the spreads' mode, the glued edge kept at the glued edge. §8: new warning `endpapers_one_side` (one
  endpaper on with `endpapers: page`: the count is odd); `page_count_step` offers only a fix that reaches a step
  (else no fix). An unreadable back endpaper is reported (`unreadable_spread`) instead of crashing the plan.
  Book settings shows a one-line hint when only one endpaper switch is on.

---

## 14. Open points (do not block M4)

- FotoPrix numbers are ruler readings (±1 mm): confirm with a test upload and "Vista Previa", especially the
  ProBook page height (20.2 vs 21 cm), the page `step`, and whether FotoPrix products have endpaper pages
  (default `skip`, option `inner`).
- Spine rounding steps used by FotoPrix are unknown; `spine_mm` overrides.
- Exact-scale reductions by Go (`display?scale=`, architecture §7 before ADR-020) are replaced by lossless
  bucket derivatives plus the browser's high-quality reduction; revisit if softness shows.
- A headless `pliego export` (Go rasterizer, ADR-009) remains future work.
