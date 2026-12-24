# Pliego project format, version 1.0

Status: **authoritative**. This document defines what a Pliego project is on disk. Code, importer and
renderer follow it. Changes go through `docs/decisions.md`.

Base: the "readable folder" proposal. Grafted onto it:
- from the "fidelity" proposal: lossless import provenance, preserving unknown keys, and baked fallbacks;
- from the "render" proposal: a normative rendering contract, stable spread ids, and exact export pixel sizes.

---

## 0. Principles

1. **A project is an ordinary folder** that you can understand by looking at it. Layout is plain-text YAML. There are no databases and no binary sidecars that matter.
2. **Originals are sacred.** Photos, cliparts, masks, backgrounds and fonts are stored **as their original files, byte for byte, in their original format**. That means no conversion to TIFF, no recompression, no rotation, and no EXIF/ICC stripping. Every edit is a parameter in YAML.
   - The only pixels the app ever *creates* in the project are import fallbacks taken from FotoLibro's private `TIEBITMAPRAW` buffers. Those are not a file format, so they are written as lossless PNG. TIFF/JPEG/PNG data found inside a `.PhA` is kept as-is.
3. **Units people use.** Lengths are millimetres (decimal floats). Font sizes are points. Angles are degrees, clockwise. Opacity runs 0–1. Colours are `"#rrggbb"`/`"#rrggbbaa"`.
4. **One spread = one YAML file.** A diff of an edit touches only that spread. Reordering spreads edits one list and never renames files.
5. **Write few keys.** Defaults are omitted, so a plain photo is about 6 lines.
6. **Nothing imported is lost, nothing unknown is destroyed.** Every reader and writer preserves keys it does not understand. The `x-` namespace carries extension data, such as the full decoded `.PhA` record of every imported object.
7. **Self-contained.** Every path is relative to the project folder. Absolute paths, `..` segments and symlinks that escape the folder are rejected.
8. **Intent, not pixels.** Files never contain values that depend on resolution or on a renderer. Crop windows, glyph positions and pixel sizes are derived, as defined in §9.

---

## 1. Folder layout

```
Summer holidays/                   ← project = any folder containing book.yaml (a ".pliego" suffix is allowed, not required)
├── book.yaml                    format version, product (fixed book size), spread ORDER, defaults, export settings
├── spreads/                     one file per spread, named by stable id (never by position)
│   ├── cover.yaml
│   ├── endpaper-front.yaml
│   ├── s01.yaml                 inner spreads: "s" + number assigned at creation, never renamed
│   ├── …
│   ├── s10.yaml
│   └── endpaper-back.yaml
├── images/                      the user's photos: ORIGINAL files, original names, byte for byte (subfolders allowed)
│   ├── 04_COLOR.jpg
│   └── 08_beach.jpg
├── assets/                      non-photo resources, also original files
│   ├── backgrounds/kraft.jpg
│   ├── cliparts/globus.png
│   ├── masks/Mascara07H.tif     (e.g. the 3000×2000 grey LZW TIFF embedded in a .PhA FrameBoxMask, unchanged)
│   └── overlays/frame-gold.png
├── fonts/                       font files used by this book (.ttf .otf .ttc .woff2), plus licence files
│   ├── KOMTXT__.ttf
│   ├── KOMTXTB_.ttf
│   └── LICENSES.md              written by the app: where each font came from and under which licence
├── import/                      present only in books imported from FotoLibro; never needed to open the book
│   ├── report.yaml              what was mapped, baked, dropped; source file hash; importer and spec revision
│   ├── pha-objects.yaml         EVERY decoded field of EVERY imported .PhA object (lossless provenance, §8)
│   ├── records/                 verbatim payloads of records with undecoded bytes or unknown class (<id>-c<class>v<ver>.bin)
│   ├── baked/                   FotoLibro's cached per-element renders at 254 dpi (e176.png, …)
│   └── thumbs/                  FotoLibro's 160-px spread thumbnails (ground truth for visual checks)
├── exports/                     generated print files (ignored by git)
│   └── 20261213-153000-tiff/00_cover.tif …
├── .cache/                      derived files (proxies, decoded TIFFs, metadata); safe to delete at any time
└── .gitignore                   written by the app: ".cache/" and "exports/"
```

Rules:
- **Images.** Dropped or uploaded files are copied into `images/` under their original base name. A different file with the same name gets ` (2)`, ` (3)`, … before the extension. A file whose bytes are identical (sha256) to an existing project file is not copied again; the existing path is reused. Unused images are kept, and the UI marks them "unused".
- **Assets.** A library item is copied to `assets/<kind>/<name>` the first time it is used. After that the project never depends on the library.
- **Fonts.** Every font file in `fonts/` is loaded. The family, weight and style are read **from the font's own name and OS/2 tables**, so the file name does not matter.
- **`import/`** may be deleted once the user is happy with an imported book. Elements whose `baked` file is missing then fall back to live rendering (§6.4).
- **The app writes nothing else.** Undo history lives in memory only, and git is the long-term history.
- Formats that are accepted for storage: JPEG, PNG, GIF, WebP, TIFF, BMP, AVIF and HEIC (stored but not rendered in v1, see the risks). Rendering derivatives (upright proxies, PNG versions of TIFF) live only in `.cache/`. Deleting `.cache/` must never change a render.
  The editor's photo upload (M3a) accepts only the formats it can draw (JPEG, PNG, TIFF, GIF, WebP, BMP) and refuses HEIC/AVIF with a plain message (ADR-023); such files placed in `images/` by hand are still kept.

---

## 2. Conventions

| topic | rule |
|---|---|
| encoding | UTF-8 without BOM, LF line endings, 2-space indent, final newline. YAML 1.2 subset: **no anchors, aliases or tags** |
| lengths | **millimetres**, floats. Written rounded to 0.001 mm in the shortest form (`12`, `15.4`, `-3`). A `.PhA` px at 254 dpi is exactly 0.1 mm, so imports are exact |
| font size, letter spacing | **points** (1 pt = 25.4/72 mm). WPTools 1/100 pt becomes 2 decimals (3600 → `36`) |
| angles | **degrees, clockwise on screen** (y points down), normalised to (−180, 180]. `.PhA` rotation is counter-clockwise-positive [confirmed by test T03: FotoLibro's "30° clockwise" is stored as 330], so the importer negates it |
| opacity | 0–1 float, written with up to 4 decimals. `round(opacity·255)` recovers the `.PhA` byte exactly |
| colour | `"#rrggbb"` or `"#rrggbbaa"` (sRGB, gamma-encoded; alpha `ff` = opaque). CSS colour names (`white`, `black`, …) are accepted on read. **Always quote hex colours**: in YAML a bare `#` starts a comment |
| paths | relative to the project folder, `/` separators, no `..`, case-sensitive matching (the checker warns if case differs from the file system) |
| ids | `[A-Za-z0-9_-]{1,40}`. Spread ids are unique in the project. Element ids are unique in their spread |
| z-order | list order: **first = bottom**, as in the `.PhA` LayerList |
| booleans | `true`/`false` only. YAML 1.1 forms (`yes`, `on`) are rejected with a hint |
| defaults | an omitted key means its documented default. Defaults never change within major version 1 |
| unknown keys | allowed on every map. Readers MUST keep them, and writers MUST write them back after the known keys in their original order (§7) |
| `x-` keys | extension namespace (`x-pha`, `x-myapp`). Never interpreted by core Pliego. Always preserved |

---

## 3. Units and coordinate system

**Spread space.** Every spread has its own space. The origin is the top-left corner of the spread's **trim box**, x points right, y points down, and the unit is mm. Bleed lies at negative coordinates or past the trim size. A full-bleed photo on a left page therefore starts at `x: -3, y: -3`.

| spread `type` | trim box (W × H) | bleed box | pages (derived) |
|---|---|---|---|
| `pages` | `2·page.width × page.height` | `[-b, -b, W+b, H+b]` with b = `page.bleed` | left page `[0,0,pw,ph]`, right page `[pw,0,pw,ph]`. The **fold** is at x = pw |
| `endpaper-front`, `endpaper-back` | `page.width × page.height` (the single printed page) | `[-b, -b, W+b, H+b]` | one page `[0,0,pw,ph]` |
| `cover` with `cover.layout: wrap` | `2·cover.width + spine × cover.height` | `[-cb, -cb, W+cb, H+cb]` with cb = `cover.bleed` | back `[0,0,cw,ch]`, spine `[cw,0,s,ch]`, front `[cw+s,0,cw,ch]` |
| `cover` with `cover.layout: one-piece` | `cover.width × cover.height` (whole printed piece) | same | one page `[0,0,cw,ch]` |

**Cover anchoring (`on:`).** The spine width changes with the page count. So that front and spine items need no rewriting when pages are added, each element on a wrap cover may name the panel its `x, y` are relative to:

| `on` | origin of `x, y` in spread space |
|---|---|
| `back` | (0, 0) |
| `spine` | (cover.width, 0) |
| `front` | (cover.width + spine, 0) |
| omitted | (0, 0), i.e. the whole cover. Use it for designs that deliberately span the cover. Such elements do not follow spine changes, and the editor warns when the spine changes |

The editor and the importer always write `on:` for cover elements, choosing the panel that contains the element's centre. `on:` is invalid on other spread types.

**Element geometry.** `x, y` is the top-left of the element's **unrotated** box, and `w, h` is its unrotated size (both > 0). `rotation` turns the box about its centre `(x + w/2, y + h/2)`. This is the CSS `left/top/width/height + transform-origin: center` model, so unrotated elements read literally.

Import: a `.PhA` layer stores its axis-aligned bbox plus the unrotated `Width/Height`. The importer converts it as follows:
- centre = bbox centre;
- `w, h` = Width/Height × 0.1 mm;
- `x = cx − w/2`, `y = cy − h/2`;
- `rotation = −Rotation`.

---

## 4. `book.yaml`

```yaml
# Pliego photobook. Lengths in millimetres. Hand edits are welcome; run `pliego check .` afterwards.
pliego: "1.0"                     # REQUIRED. Format version "major.minor" (a string)
title: Summer holidays
language: ca                      # BCP-47; default language of text (locl features, future hyphenation)

product:                          # informational, plus soft constraints (warnings only)
  name: Fotolibro Plus 20x15, Tapa acolchada
  page_count: {min: 20, max: 60, step: 20}

page:                             # inner pages and endpapers. FIXED for the life of the project
  width: 201                      # trimmed page size
  height: 147
  bleed: 3
  safe: 10                        # safe-area guide inset (editor guide only)

cover:                            # omit the block or write `cover: none` for books without a printed cover
  layout: wrap                    # wrap (back + spine + front) | one-piece
  width: 210                      # ONE panel for wrap; the whole piece for one-piece
  height: 153
  bleed: 6
  safe: 10
  spine: {base: 7, per_page: 0.2} # 7 + 0.2 × page count → 11 mm at 20 pages
  # spine: 11                     # …or a fixed width
  # spine: {table: {20: 11, 40: 15, 60: 19}}   # …or the provider's table (exact page counts)

endpapers: {front: true, back: true}

spreads:                          # BOOK ORDER. Each id → spreads/<id>.yaml. The app annotates page labels as comments
  - cover
  - endpaper-front
  - s01                           # pages 1-2
  - s02                           # pages 3-4
  - s03                           # pages 5-6
  - s04                           # pages 7-8
  - s05                           # pages 9-10
  - s06                           # pages 11-12
  - s07                           # pages 13-14
  - s08                           # pages 15-16
  - s09                           # pages 17-18
  - s10                           # pages 19-20
  - endpaper-back

page_numbers: none
# page_numbers: {style: arabic, format: "%1", position: bottom-outside, offset: 6, font: Arial, size: 9, color: "#555555"}

defaults:                         # what text and spreads get when they say nothing
  font: Arial
  size: 12
  color: "#000000"
  background: "#ffffff"

export:
  format: tiff                    # tiff (uncompressed, default) | png | jpeg (quality 100, 4:4:4)
  dpi: 300                        # any value; 254 reproduces FotoLibro's native grid
  bleed: true                     # include bleed in the output images
  single_pages: spread            # endpapers: spread (full sheet width, the unprinted half white) | page

x-pha:                            # import provenance summary (§8); the details are in import/
  product_id: 38
  cover_id: 7
  source_sha256: 3f9a0c…
```

| key | required | default | meaning |
|---|---|---|---|
| `pliego` | **yes** | | format version `"1.<minor>"`. Readers refuse other majors. Unknown minors are read, and their unknown keys are preserved |
| `requires` | no | `[]` | must-understand features (e.g. `[fill.mesh]`). A reader that lacks one opens the project **read-only** and says which feature is missing. No feature is defined in 1.0 |
| `title` | no | folder name | |
| `language` | no | `en` | |
| `product.name`, `product.page_count {min,max,step}` | no | | a page count outside min/max/step only warns |
| `page.width`, `page.height` | **yes** | | trimmed page size, mm |
| `page.bleed` | no | 3 | |
| `page.safe` | no | 10 | |
| `cover` | no | none | `layout` (wrap), `width`, `height` (required if there is a cover), `bleed` (6), `safe` (10), `spine` (required for wrap: a number, `{base, per_page}` or `{table}`) |
| `endpapers` | no | `{front: true, back: true}` | `true`/`false` is shorthand for both |
| `spreads` | **yes** | | book order, as a list of spread ids |
| `page_numbers` | no | `none` | §4.1 |
| `defaults.font/size/color/background` | no | Arial / 12 / `"#000000"` / `"#ffffff"` | |
| `export.format/dpi/bleed/single_pages` | no | tiff / 300 / true / spread | `export.jpeg_quality` (100) is also accepted |

**Derived, never stored:**
- **page count** = 2 × the number of `pages` spreads in `spreads`;
- **spine width**: the number, or `base + per_page × page count`, or the table entry for the page count. A missing table entry warns and uses the nearest lower entry;
- each spread's trim, bleed box, page rectangles, labels and page numbers.

**Order validation:**
- if there is a cover, the first id must be a `type: cover` spread;
- `endpaper-front` (if enabled) is second, and `endpaper-back` (if enabled) is last;
- everything else is `type: pages`.

Problems, each reported with file and line:
- a listed id with no file is an error;
- a spread file that is not listed is a warning, and the viewer shows it after the last spread.

### 4.1 Page numbers

```yaml
page_numbers:
  style: arabic            # none | arabic | roman | ROMAN
  format: "%1"             # %1 = page number, %2 = page count (FotoLibro tokens): "Pàgina %1 de %2"
  position: bottom-outside # bottom|top - outside|center|inside
  offset: 6                # mm from the trim edge to the nearest edge of the number's line box
  first: 1                 # number of the first inner page
  font: Arial
  size: 9
  color: "#555555"
```

Page numbers are drawn on inner pages only. A spread can hide them per page with `page_numbers: {left: false}` (see §5).

---

## 5. Spread files (`spreads/<id>.yaml`)

```yaml
type: pages                 # REQUIRED: cover | endpaper-front | pages | endpaper-back
label: Bodas de oro         # optional user label; default derived ("Cover", "Front endpaper", "Pages 1-2", …)
background: "#ffffff"       # optional Fill, or per page / per panel (§5.6)
page_numbers: {left: false} # optional: hide the number on one page of this spread
elements:                   # optional; drawn in list order, FIRST = BOTTOM
  - type: photo
    # … element keys, §5.1–5.5
```

The id is the file stem. An optional `id:` key, if present, must equal it.

### 5.1 Keys common to every element

| key | type | default | meaning |
|---|---|---|---|
| `type` | `photo` \| `text` \| `image` \| `shape` \| `x-…` | **required** | element kind. Other non-`x-` values are errors. `x-` types are extension kinds (§7.2) |
| `id` | id | assigned by the app | unique in the spread. The app adds one when it is missing (`e1`, `e2`, …; the importer uses `e<pha object id>`) |
| `name` | string | — | label in the Layers panel |
| `x`, `y` | mm | **required** | top-left of the unrotated box, in spread space or relative to `on` (§3) |
| `w`, `h` | mm | **required** | unrotated size (> 0) |
| `on` | `back`/`spine`/`front` | whole cover | wrap covers only (§3) |
| `rotation` | degrees | 0 | clockwise about the box centre |
| `opacity` | 0–1 | 1 | group opacity of the whole element, including border, shadow and overlay |
| `border` | `{width: mm, color}` | none | ring drawn **inside** the box edge. Ignored, with a warning, when the element has a `mask` |
| `shadow` | `{x: mm, y: mm, blur: mm, color}` | none | drop shadow of the element's silhouette. `blur` uses CSS semantics (Gaussian σ = blur/2). The colour's alpha sets the strength |
| `locked` | bool | false | geometry is locked: the element cannot be moved, resized, rotated or deleted in the editor. Its content (text, photo crop) stays editable. This is FotoLibro's "not Movable" |
| `hidden` | bool | false | not drawn and not exported (shown as a ghost in the Layers panel) |
| `render` | `live` \| `baked` | `live` | which representation is drawn (§6.4) |
| `baked` | `{file, bbox: [x, y, w, h]}` | none | import fallback raster (§6.4) |
| `x-pha` | map | — | link to the imported `.PhA` object (§8) |

### 5.2 `type: photo`: photo frames and empty photo slots

```yaml
- type: photo
  id: e176
  x: 15.4
  y: 15.3
  w: 152.8
  h: 114.6
  src: images/04_COLOR.jpg
  zoom: 1.2
  focus: [0.48, 0.52]
```

| key | type | default | meaning |
|---|---|---|---|
| `src` | path or null | null | the photo. `null` or absent = **empty photo slot** (layouts, placeholders) |
| `fit` | `fill` \| `contain` | `fill` | `fill`: the picture covers the box and the overflow is cropped. `contain`: the whole picture is visible, letterboxed on `fill` colour |
| `zoom` | ≥ 0.05 | 1 | magnification relative to `fit`. With `fill`, zoom 1 is the smallest scale that covers the box |
| `focus` | `[fx, fy]` | `[0.5, 0.5]` | the point of the picture, as fractions of its width/height, that sits at the **centre of the box**. Values that pan the window past the picture's edges are allowed; `fill` colour shows there |
| `turn` | 0 \| 90 \| 180 \| 270 | 0 | clockwise quarter-turns of the picture inside the box |
| `flip` | `h` \| `v` \| `hv` | none | mirror the picture |
| `adjust` | map | all 0 | `brightness, contrast, saturation, cyan_red, magenta_green, yellow_blue`, each −100…+100 (FotoLibro's "Editar imagen" sliders), plus `red, green, blue`: additive offsets in 8-bit levels, −255…+255 (FotoLibro's FrameBox Red/Green/Blue; "brillo" sets all three). Formulas are in §9.5 |
| `effect` | `none` \| `bw` \| `sepia` \| `negative` | none | |
| `redeye` | list of `[fx, fy, r]` | none | red-eye fixes. Centre and radius are fractions of the picture width. Rendering is reserved for 1.x; the key is preserved |
| `mask` | path | none | grey or alpha image **stretched to the box**. White/opaque = visible (soft vignettes, ovals, torn edges). A file with alpha uses alpha; otherwise its luminance is used. This is how FotoLibro applies FrameBoxMask (verified on bookA.PhA). The editor's built-in masks are ordinary mask files, 8-bit grey PNGs named `assets/masks/pliego-<id>-<W>x<H>.png` and drawn at the frame's aspect (docs/masks.md, ADR-026) |
| `mask_invert` | bool | false | |
| `overlay` | path | none | RGBA artwork drawn **over** the photo and stretched to the box (the "frame" half of a FotoLibro `.mask` container) |
| `caption` | `{text, font, size, color, align, box}` | none | text printed on the photo's frame, drawn after the overlay in the photo's own space, so it moves, rotates and resizes with it. `size` in pt (default 10), `font` empty = the book's default font, `color` default `#333333`, `align` `left`/`center`/`right` (default center), `box` `[x, y, w, h]` as fractions of the box (default `[0.05, 0.8, 0.9, 0.18]`), text vertically centred; `\n` starts a new line (docs/masks.md) |
| `fill` | colour | transparent | colour behind the picture inside the box |

**Crop semantics (normative).** All crop parameters act on the **displayed picture**: the source decoded, then EXIF orientation applied, then `turn`, then `flip`. Let that picture be IW × IH px, and let the box aspect be a = w/h.
- **Base window.**
  - With `fit: fill` it is the largest window of aspect a centred in the picture: if IW/IH > a, then `bw = IH·a, bh = IH`; else `bw = IW, bh = IW/a`.
  - With `fit: contain` it is the smallest window of aspect a that contains the picture: if IW/IH > a, then `bw = IW, bh = IW/a`; else `bw = IH·a, bh = IH`.
- **Visible window** = `(bw/zoom) × (bh/zoom)`, centred on `(fx·IW, fy·IH)`. It is mapped onto the box `[0,w]×[0,h]` with a uniform scale. Areas of the window outside the picture are transparent.

This is lossless with respect to the `.PhA` `Trim`. FotoLibro shows "the centred cover-fit of the frame aspect inside C", where C = Trim (R/B inclusive; any aspect ratio, T04a) or the whole picture when Trim is all zero. With V = that window (`x0, y0, x1, y1` in picture px):
- `zoom = bw / (x1 − x0)` (bw = the fill base window width above);
- `fx = (x0 + x1) / 2 / IW`, `fy = (y0 + y1) / 2 / IH`;
- when C has the picture aspect this is `zoom = IW / (R − L + 1)`, `fx = (L + R + 1) / 2 / IW`, `fy = (T + B + 1) / 2 / IH`;
- an all-zero Trim gives zoom 1, focus [0.5, 0.5].

Because zoom and focus are relative, resizing a frame or replacing its picture keeps a sensible crop, and a hand edit like `zoom: 1.5` does what you expect.

**Effective resolution** = visible window width in source px ÷ (w / 25.4). The UI warns below 200 dpi and shows an error style below 150 dpi, at the project's export dpi. This is computed, never stored.

### 5.3 `type: image`: cliparts, stickers, overlays

```yaml
- type: image
  x: 330
  y: 95
  w: 55
  h: 45
  rotation: 8
  src: assets/cliparts/globus.png
```

| key | default | meaning |
|---|---|---|
| `src` | **required** | path to the image (alpha honoured) |
| `fit` | `contain` | `contain` (centred, whole image), `stretch` (fill the box, non-uniform), `fill` (cover and crop, with `zoom`/`focus` as in §5.2) |
| `zoom`, `focus`, `turn`, `flip`, `adjust`, `effect`, `mask`, `mask_invert` | as in §5.2 | |

The difference from `photo`: an `image` is decoration. It has no placeholder state, no low-resolution warning, and its default fit is `contain`.

### 5.4 `type: text`: rich text

There are two equivalent forms. The app writes the simple one when it can.

**Simple form.** The whole box has one style. Each line of the string is a paragraph.

```yaml
- type: text
  x: 227.1
  y: 54.7
  w: 154.8
  h: 34.3
  text: A L'BOOKA LI AGRADA...
  font: Komika Text
  size: 48
  bold: true
  padding: 6
```

**Rich form.** `text` is a list of paragraphs. A paragraph is either a string (box style) or a map with:
- optional paragraph keys (`align`, `list`, `space_before`, `space_after`, `indent`);
- optional style keys (which then act as defaults for its runs);
- `runs`.

A run is a string or a map `{text, <style keys>}`.

```yaml
  text:
    - {font: Arial, size: 8}              # an empty paragraph (it still takes vertical space, as in WPTools)
    - align: center
      runs:
        - "L'BOOKA "
        - {text: HOLIDAYS, color: "#c0392b"}
```

Style resolution order: run → paragraph → box → `book.defaults`.

| key | type | default | allowed at |
|---|---|---|---|
| `font` | family name | `defaults.font` | box / paragraph / run |
| `size` | pt | `defaults.size` | box / paragraph / run |
| `color` | colour | `defaults.color` | box / paragraph / run |
| `bold`, `italic`, `underline`, `strike` | bool | false | box / paragraph / run |
| `highlight` | colour | none | box / paragraph / run |
| `letter_spacing` | pt | 0 | box / paragraph / run |
| `align` | `left`/`center`/`right`/`justify` | left | box / paragraph |
| `list` | `bullet`/`number` | none | paragraph |
| `space_before`, `space_after` | pt | 0 | box / paragraph |
| `indent` | `{left, right, first}` mm | 0 | paragraph |
| `line_height` | `normal` or a multiple of `normal` | `normal` | box |
| `valign` | `top`/`middle`/`bottom` | top | box |
| `padding` | mm, or `[top, right, bottom, left]` | 0 | box |
| `fill` | colour | transparent | box (background of the box) |
| `overflow` | `visible`/`clip` | visible | box |

- `\n` inside a run is a line break within the paragraph. `\t` advances to the next 12.7 mm tab stop. U+00AD is a soft hyphen.
- Text that does not fit is drawn anyway (`overflow: visible`). The editor marks the box with an overflow badge, and preflight reports it.
- Bold and italic select the matching face of the family. If there is no such face, the renderer synthesises it, and preflight reports a "synthetic style" note.
- Layout rules (line breaking, metrics, alignment) are in §9.6.

### 5.5 `type: shape`: colour blocks, gradients, patterns

```yaml
- type: shape
  x: 0
  y: 120
  w: 402
  h: 27
  fill: {gradient: ["#ffffff", "#f3c08a"], angle: 90}
```

| key | default | meaning |
|---|---|---|
| `shape` | `rect` | `rect` \| `ellipse` |
| `fill` | `"#000000"` | a Fill (§5.6) |
| `stroke` | none | `{width: mm, color}`, drawn inside the edge |
| `radius` | 0 | corner radius in mm (rect) |

This covers FotoLibro's GradientBox and BrushBox, and simple decorative bands.

### 5.6 Fill and `background`

A **Fill** is one of:

| form | example |
|---|---|
| colour | `"#f4e9d8"` |
| image | `{image: assets/backgrounds/kraft.jpg, fit: fill}`. `fit`: `fill` (default; `zoom`/`focus` as in §5.2), `contain`, `stretch`, `tile` (with `tile: <tile width mm>`, default = the image at 254 dpi) |
| pattern | `{pattern: assets/backgrounds/dots.png, tile: 20}` (shorthand for an image with `fit: tile`) |
| gradient | `{gradient: ["#ffffff", "#c0392b"], angle: 90}`. Stops are colours (evenly spaced) or `[position 0..1, colour]` pairs. `angle` uses CSS semantics (0 = to top, 90 = to right). `radial: true` gives a radial gradient centred in the box |

**`background`** (spread level) is a Fill that covers the whole **bleed box**. It can also be split by page or panel:

| spread | split form | painted area of each part |
|---|---|---|
| `pages` | `{left: Fill, right: Fill}` | the page rect, extended by the bleed on outer edges only. The two parts meet exactly at the fold |
| `cover` (wrap) | `{back: Fill, spine: Fill, front: Fill}` | the panel rect, extended by the bleed on outer edges only |

If `background` is omitted, `defaults.background` is used. A split form may omit parts; an omitted part takes `defaults.background`.

### 5.7 Layouts are spread files

A layout in the library is a spread file whose photo `src` keys are empty, plus a header key `designed_for: {width, height}` (the page size it was drawn for).
- Applying it to another page size scales boxes proportionally.
- A single-page layout uses `type: page` with page-relative coordinates.
- "Save as layout" writes exactly this to the user library.

---

## 6. Behaviour rules

### 6.1 Page count and the spine
- Pages are added or removed one `pages` spread (2 pages) at a time. `product.page_count` (min, max, step) is advice: a count outside it only warns, because the book may be printed with another provider (ADR-024). New spreads get the next free `sNN` id: one more than the highest number among the ids in `spreads`, the files in `spreads/` and the editor's trash `.cache/deleted/` (editor.md §9), written with at least two digits.
- The spine is recomputed from the new page count. Elements with `on: front` and `on: spine` follow automatically. Elements without `on` stay put, and the editor warns.

### 6.2 Empty slots
A `photo` with no `src` is a placeholder. The editor draws it as a grey slot with an "add photo" hint. **Export does not print placeholders**: it skips them and raises a preflight warning.

### 6.3 Endpapers
`endpaper-*` spreads are single pages. With `export.single_pages: spread`, the page and its bleed are placed on the half of a full sheet where the book has it:
- front endpaper on the right half;
- back endpaper on the left half;
- the other half is white.

With `page`, only the page and its bleed are exported.

### 6.4 Baked fallback rasters (import only)
- `baked.file` is a raster (PNG or the original TIFF) from FotoLibro's cached render. It is already rotated, so `baked.bbox` is **axis-aligned**: the element's rotated bounding box in the same space as `x, y` (spread space, or relative to `on`).
- `render: live` (default) draws the element natively and ignores `baked`. The importer still keeps `baked` for comparison and for "revert to imported look".
- `render: baked` draws the raster stretched to `baked.bbox` with the element's `opacity`, and nothing else. FotoLibro's raster already contains shadow and effects.
  - If the file is missing, the element is drawn live and a warning is raised.
  - If the element is an `x-` type with no live representation, nothing is drawn and a warning is raised.
- The importer sets `render: baked` only when it cannot reproduce the element. Examples: a missing font, an unknown class, an unsupported effect, or text whose line count differs from the baked raster.
- Editor behaviour on a baked element:
  - Moving it translates `x, y` and `baked.bbox` together, and it stays baked. A move may change `on` (the bbox is re-expressed relative to the new panel). Changing `name`, `locked`, `hidden`, `opacity` or the element's place in the list also keeps it baked.
  - Any other edit (resize, rotate, content) asks once, then switches to `render: live`. The `baked` key is kept, so the user can switch back. The writer enforces this: a non-move edit that arrives with `render: baked` is saved as live (editor.md §4.8).
  - On a `render: live` element that keeps a `baked`, moves translate `baked.bbox` too; other edits leave it as it is.

---

## 7. Extension mechanism and versioning

### 7.1 Unknown keys
- Every map in every file may carry keys this version does not define.
- Readers MUST keep them. Writers MUST write them back unchanged, after the known keys, in their original order. The Go writer edits the parsed YAML node tree in place, so unknown keys and their comments survive. The JSON API carries them through unchanged (architecture §4).
- `pliego check` reports unknown **non-`x-`** keys as warnings, with "did you mean …" (e.g. `colour` → `color`). It never reports `x-` keys.

### 7.2 `x-` namespace
- `x-<name>` keys hold extension data. Core Pliego never interprets them. The importer uses `x-pha`.
- `type: x-<name>` declares an extension element kind (for example `x-pha-calendar` for a FotoLibro CalendarBox). A renderer that does not know it draws `baked` if present, otherwise nothing, and lists a problem. The editor can still select, move and delete it, and it is always preserved.

### 7.3 Versions
- **Minor** versions (1.x) only add optional keys, enum values or `requires` features. A 1.0 reader opens a 1.3 file, preserves what it does not know, and draws unknown enum values with the documented fallback (or `baked`).
- **Major** versions require migration. On open, the app migrates step by step after copying the old YAML to `.cache/backup-<timestamp>/`. That location is deliberately outside the tracked files, because git is the history.

---

## 8. Import provenance (`.PhA`)

Nothing the decoder produces is thrown away, but spread files stay readable. That works in three layers:

1. **Spread files** hold only semantic keys plus a small link on each imported object:
   ```yaml
   x-pha: {id: 176, class: FrameBox, v: 13}
   ```
2. **`import/pha-objects.yaml`** holds every decoded field of every imported object, keyed by object id.
   - Field names are those of `docs/kb/file-format.md` / `pha_dump.py`, including `unk_*` values.
   - Integers stay integers. Flags and colours become strings such as `"0x0000003C"`. A TRect becomes `[L, T, R, B]`. Blobs become `{fmt, size, file}`, pointing at `import/baked/…` or `images/…`.
   - WPTools markup is stored verbatim as a block scalar, with `eol: crlf` recorded.
   - Layer `Name` holds the author's original photo path.
3. **`import/records/`** holds the verbatim bytes of any record with undecoded trailing bytes or an unknown class. A future decoder can re-derive elements from them without the original `.PhA`.

```yaml
# import/pha-objects.yaml (excerpt)
pliego_import: 1
objects:
  176:
    class: FrameBox
    v: 13
    release: 1
    spread: s01
    element: e176
    raw: {Name: '<FotoLibro projects>\fotos_bookA\04_COLOR.jpg', Left: 154, Top: 153, Right: 1682,
          Bottom: 1299, Width: 1528, Height: 1146, Rotation: 0, AlphaColor: "0xFFFFFFFF", Transparency: 255,
          RenderOperation: 0, Bitmap: {fmt: 10001, size: 2754252, file: import/baked/e176.png},
          Flags: "0x0000003C", Shadow: 0, Modified: 0, FrameRef: 471, Mask: 0, Border: 0, Trim: [0, 0, 0, 0],
          FrameAutoRotate: 0, FrameRotation: 0, ImageFillFlag: 1, Red: 0, Green: 0, Blue: 0, Contrast: 0,
          Saturation: 0, Monocrome: 0, Negative: 0, RequestImageEnhancement: 0, LowResInfo: 1, TrimInfo: 0}
  471:
    class: ImageData
    v: 0
    raw: {FileType: 3, Data: {size: 106073, file: images/04_COLOR.jpg, sha256: 3a7be0c1…}}
  428:
    class: RTFBox
    v: 13
    spread: s01
    element: e428
    raw: {Name: "", Left: 2271, Top: 547, Right: 3819, Bottom: 890, Width: 1548, Height: 343, Rotation: 0,
          Flags: "0x0000003C", MarginLeft: 60, MarginTop: 60, MarginRight: 60, MarginBottom: 60, Alignment: 0,
          Transparent: 1, PageCount: 1, Bitmap: {fmt: 10001, size: 2123933, file: import/baked/e428.png}}
    wptools:
      eol: crlf
      encoding: cp1252
      markup: |
        <!WPTools_Format V=610/>
        <StandardFont wpcss="CharFont:'Komika Text';CharFontSize:4800;CharStyleMask:15;CharStyleON:1;CharColor:clBlack;"/>
        …
```

`import/report.yaml` records:
- the source file (name, original path, size, sha256);
- the container preamble and the release chosen;
- the importer version and the `file-format.md` revision it implements (`spec_rev`), because that spec is still being revised;
- per-element decisions (mapped / baked + reason);
- **dropped** objects with reasons: provider artefacts `%ENVELOPENUMBER%` BarCodeBox, `%LOGO%` and `%PRODUCTMASK%`, plus undo releases and free extents not imported. Nothing disappears silently.

### 8.1 Mapping table (.PhA → Pliego)

Implemented by `internal/importer` (`pliego import`, and the web UI's "Import FotoLibro book"). Facts are those of
`file-format.md` §16-17 and `test-plan.md` §8 (rounds 1-3). "baked" means `render: baked` with FotoLibro's cached
render (§6.4) and a plain-language reason in report.yaml; the live keys are still written, so switching to
`render: live` later keeps everything that is known.

| .PhA | Pliego | raw kept in |
|---|---|---|
| object selection | the copy with the highest release ≤ preamble +0x10 (`current`, what FotoLibro shows); `pliego import --release max\|base\|N` for others | report.yaml `release` |
| Album PixelsPerInch | unit: px × 25.4 / ppi mm (254 ppi → exactly 0.1 mm) | pha-objects |
| Page rects (Category 4) | `page.width/height` (cross-checked with Album HORZSIZE/VERTSIZE) | pha-objects |
| Sheet BleedLeft (30 / 60 px) | `page.bleed`, `cover.bleed` (written only when not the defaults 3 / 6) | pha-objects |
| Page −1 (back cover) rect | `cover.width/height` (one panel); front.Left − back.Right = spine | pha-objects |
| Album BackSize + DB `Backsizes(CoverID, ID, pages)` | `cover.spine: {base, per_page}` when the product's table is exactly linear **and** gives the file's spine at its page count (FotoLibro Plus 7 + 0.2/page, ProBook 9 + 0.4/page); else `{table}`; else the fixed width. FotoLibro.db (`%APPDATA%\FotoPrix\FotoLibro`) is read when present, a built-in table otherwise | pha-objects |
| NumberOfPagesMin/Max/Mul | `product.page_count` | |
| Album ID, CoverID | `x-pha.product_id/cover_id`; `product.name` = DB product + ", " + cover name ("Fotolibro Plus 20x15, Tapa Acolchada") | |
| SheetList order | `book.yaml spreads` (ids `cover`, `endpaper-front`, `s01`…, `endpaper-back`) | |
| Sheet AlphaColor (ARGB) | spread `background: "#rrggbb"` [confirmed T02]. The alpha byte is ignored: FotoLibro shows 0x00FFFFFF and 0xFFFFFFFF alike and rewrites 0x00 → 0xFF on upgrade | |
| Page Category 1+2 / 0 / 3 / 4 / 5 | `cover` (wrap) / `cover` (one-piece) / `endpaper-front` / `pages` / `endpaper-back`. For single-page sheets the importer subtracts the page's x offset | |
| Page margins (100 px) | `page.safe` / `cover.safe` (written only when not 10) | |
| PageNumberPosition ≠ 0 | not imported yet (style not calibrated, T19); a warning in report.yaml | pha-objects |
| Layer bbox + Width/Height + Rotation | `x, y, w, h, rotation` (§3): centre = bbox centre, w/h = Width/Height, **`rotation = −Rotation`** normalised: .PhA degrees are counter-clockwise, so FotoLibro's "30° clockwise" (stored 330) is `rotation: 30` [confirmed T03] | |
| cover elements | `on:` = the panel containing the box centre; a quarter-turned element that crosses the spine (spine titles, bookA 425) and `%BACK%` get `on: spine` | |
| Transparency 0–255 | `opacity = T/255` (4 decimals; `round(opacity·255)` = T). Applied at compositing: the cached render is opaque [confirmed T17] | |
| Flags: Locked or not Movable | `locked: true` | raw Flags |
| Flags: not Visible | `hidden: true` | |
| Flags: StayOnTop/StayOnBottom, Background | list order = LayerList order, first = bottom (kept in raw) | |
| empty FrameBox (InvalidContent, FrameRef 0) | `type: photo` with no `src` (placeholder) | |
| deleted reserved slot (InvalidContent, Image 0, e.g. %LOGO%) | skipped, listed under `dropped` | pha-objects |
| FrameBox FrameRef → ImageData bytes | `src: images/<basename of layer Name>`, **bytes unchanged** (extension from the sniffed magic, then FileType 3 → .jpg, 8 → .png, 1 → .tif); identical files stored once (sha256); a different file with the same name gets " (2)"; the written file is re-hashed and must equal the bytes in the .PhA | report.yaml `photos` |
| Trim | `zoom` + `focus`, lossless (§5.2): FotoLibro shows the centred cover-fit of the frame aspect inside Trim (all zero = the whole picture); zoom = base window ÷ that window, focus = its centre ÷ picture size [confirmed T01, T04a]. When the window reaches past the picture (zoom-out, bookA 182/487/489) `fill:` = the layer AlphaColor (FotoLibro paints the frame colour there; checked on the renders) | |
| EXIF orientation ≠ 1 | crop computed on the upright picture, but baked: FotoLibro's behaviour is untested (T22). The orientation is the one Pliego displays the written file with (`media.Probe`: JPEG EXIF, TIFF tag 274, PNG eXIf), not only the JPEG EXIF the .PhA header probe sees | |
| ImageFillFlag | 1 → `fit: fill`; other values baked | |
| FrameRotation / FrameAutoRotate | non-zero → baked (T12b) | |
| **Red/Green/Blue** | `adjust: {red, green, blue}`: additive per-channel offsets in 8-bit levels, out = clamp(in + v, 0, 255), exactly (§9.5 step 0) [confirmed T11a: 56] | |
| Contrast / Saturation / Monocrome / Negative | non-zero → baked (scales not calibrated, T11b-g) | |
| Border | non-zero → baked (T15) | |
| Mask → FrameBoxMask (Name, FileType, Stream) | `mask: assets/masks/<basename of Name>`, the stream stored **byte for byte** (bookA: the library's 3000×2000 grey LZW TIFF), stretched to the box, white = visible. A stream that is not TIFF/PNG/JPEG (`.mask` container, T08b) → baked | report.yaml `masks` |
| RTFBox WPTools markup | `text`, simple form when one style, one alignment and no soft breaks, else rich. The simple form is used only when the YAML writer keeps every paragraph exactly (checked by writing and re-reading it): a leading empty paragraph, a line ending in a space or a whitespace-only line make yaml.v3 change a literal block, so such texts use the list form (2023 e606, e776, e894; 2024 e595). CharFont → `font`; CharFontSize/100 → `size`; CharStyleON & CharStyleMask (Delphi TFontStyles: 1 bold, 2 italic [confirmed T05], 4 underline, 8 strikeout) → `bold/italic/underline/strike`; CharColor (Delphi names `clRed`, `clWindowText`…, `$BBGGRR`, decimal TColor) → `"#rrggbb"`; paragraph Alignment 0/1/2 → `align` left/center/right (other codes baked); paragraph IndentLeft/IndentRight/IndentFirst (twips) → `indent: {left, right, first}` mm (2024 e557: 720 → 12.7 mm, checked on the render), SpaceBefore/SpaceAfter (twips) → `space_before/space_after` pt; ParID ignored; any other paragraph setting → baked; `&#10;` → `\n` in a run; empty paragraphs keep their own font/size (their height); box style = the style with the most characters | markup verbatim |
| RTFBox margins | `padding` (mm, `[top, right, bottom, left]` or one number) | |
| RTFBox Transparent | 1 → no fill; 0 → `fill: "#rrggbb"` from the layer AlphaColor (2024 box 557 "Amigues :)" is white) | |
| RTFBox Alignment / unk_rotation ≠ 0 | baked (not understood) | |
| fonts | every family/face is listed in report.yaml `fonts`; FotoPrix and per-user fonts are copied into `fonts/` (with `fonts/LICENSES.md`), OS core fonts are referenced; a missing family bakes the texts that use it (downloading is a later milestone) | report.yaml |
| `%BACK%` | imported (`name: Spine text`, `on: spine`) only when the author typed a text (flag InvalidContent cleared: 2023/2024 0xA4); an empty one or FotoLibro's untouched sample text ("Inserte el texto del lomo aquí", flags 0xA5) is listed under `dropped`. Every other layer on the spine is imported normally | |
| RTFBox with InvalidContent (template prompt never typed over, e.g. "Título / Nombre / Empresa" on the first endpaper, flags 0x3D) | **dropped**, listed under `dropped` with its text: typing into the box clears the flag, so a flagged box is FotoLibro's own hint, which would otherwise print | pha-objects |
| ImageBox (clipart) + ImageData | `type: image`, `fit: stretch`, file in `assets/cliparts/` (byte for byte); baked until a sample exists (T09) | |
| GradientBox | `type: shape`, `fill: {gradient}` from the stops (provisional), baked | records |
| BrushBox | `type: shape`, `fill` = AlphaColor, baked (no sample) | records |
| Layer.Shadow ≠ 0 (LayerShadow) | baked (no sample, T16); no `shadow:` key yet | pha-objects |
| RenderOperation ≠ 0 | baked | |
| CalendarBox, ProductMaskBox, unknown class | `type: x-pha-<class>`, baked | records/*.bin |
| every imported layer's cached Bitmap | `import/baked/e<id>.png` (RAW → lossless PNG) or the TIFF/PNG/JPEG payload kept as is, plus `baked: {file, bbox}` (bbox = the layer bbox, relative to `on`) | |
| Sheet thumbnail | `import/thumbs/<spread>.png` | |
| BarCodeBox (`%ENVELOPENUMBER%`), `%LOGO%`, `%PRODUCTMASK%` | **dropped**, listed in report.yaml | pha-objects |
| other releases, free extents, tombstones, unreferenced objects | not imported; counted under `dropped` | report.yaml |
| puzzles and other non-photobook products (no inner pages, or a `%PRODUCTMASK%`, e.g. BookD.PhA) | refused with a plain message | |

Classes without samples (12, 15, 16, 18, 19, 20) are mapped provisionally. Their raw fields and record bytes are kept, so the mapping can be improved later.

`import/report.yaml` has a `summary` block (counts and plain-language `messages`) that both `pliego import` and
the web UI show, followed by `spreads`, `photos`/`masks`/`cliparts` (file, sha256, `identical`), `fonts`,
`elements` (one line per element: `result: live | baked | placeholder`, `reason`, `notes`), `dropped`, `warnings`
and `check` (the result of `pliego check` on the new project), with `check.items` listing its errors and warnings in plain language (the result screen shows them under "Worth checking").

File and folder names: photo, mask and font names come from the author's paths and the folder from the book title. They are cleaned to names `pliego check` accepts (no path separators, reserved characters, control characters or trailing dots/spaces; Windows device names such as `CON`, `COM1`-`COM9`, `LPT1`-`LPT9`, judged before the first dot, get a `_` prefix; at most 180 bytes, cut at a character boundary, keeping an extension only when it is at most 16 bytes).

---

## 9. Rendering semantics (normative)

Every renderer (the editor canvas, previews, the export, a future Go rasterizer) implements exactly these rules. They may differ only below one pixel: antialiasing, and the resampling filter used on proxies.

### 9.1 Paint order of a spread
1. The spread `background` over the whole output canvas. A split background paints its parts as in §5.6.
2. Elements in list order, skipping `hidden` elements and empty photo slots.
3. Page numbers.
4. Clip to the output area: the bleed box, or the trim box when exported without bleed.

Editor overlays are never part of the render: trim and bleed lines, safe area, fold, spine edges, selection.

### 9.2 One element
The element is painted into a group in local, unrotated space `[0,w]×[0,h]`, in this order:
1. **content**: `fill` colour, then the picture (photo/image), the glyphs (text) or the shape;
2. **mask**: photo/image content alpha × mask value;
3. **border**;
4. **overlay**.

Then:
- **shadow**: the group's alpha silhouette is offset by (`shadow.x`, `shadow.y`) in spread mm (not rotated), blurred with a Gaussian of σ = blur/2, and tinted with the shadow colour. It is composited under the group.
- **placement**: the group is composited onto the spread with the transform `T(x + w/2, y + h/2) · R(rotation) · T(−w/2, −h/2)` (plus the `on` panel offset) and group `opacity`.
- **clipping**: content is clipped to the box. Text with `overflow: visible` is not clipped.

### 9.3 Images
- Decode the original, apply its EXIF orientation, then `turn`, then `flip`. Then apply the crop window (§5.2), then `adjust` (§9.5).
- Embedded ICC profiles are converted to sRGB. Untagged images are treated as sRGB.
- Pixels outside the picture are transparent.
- Resampling: high-quality (Catmull-Rom class or better) when reducing, bilinear or better when enlarging.

### 9.4 Compositing and colour
- The working and output space is **sRGB, gamma-encoded, 8 bits per channel**.
- Source-over blending is done on gamma-encoded values, as browsers do.
- Output is opaque RGB, composited over the spread background.

### 9.5 Colour adjustments (point operations, on values c ∈ [0,1], in this order)
0. **Offsets** (8-bit levels): R = clamp(R + red/255); G = clamp(G + green/255); B = clamp(B + blue/255), clamped to [0, 1] at once. On 8-bit input this is exactly FotoLibro's out = clamp(in + v, 0, 255) (test T11a).
1. **Balance**: R += 0.15·cyan_red/100; G += 0.15·magenta_green/100; B += 0.15·yellow_blue/100.
2. **Brightness**: c = c^γ with γ = 2^(−brightness/100).
3. **Contrast**: c = (c − 0.5)·(1 + contrast/100) + 0.5.
4. **Saturation**: c = Y + (c − Y)·(1 + saturation/100), where Y = 0.2126R + 0.7152G + 0.0722B.
5. **Effect**:
   - `bw`: c = Y;
   - `sepia`: the CSS `sepia(1)` matrix;
   - `negative`: c = 1 − c.
6. Clamp to [0, 1].

Operations are applied per pixel, so the result does not depend on resolution. These formulas are fixed for format 1. Mapping FotoLibro's own values onto them is an importer concern (test T11).

### 9.6 Text layout
- **Content box** = the box minus `padding`. Lines are laid out in pt at the font's design size, with no hinting. Results must not depend on output dpi.
- **Line metrics.** For each run, `asc = size·usWinAscent/upem` and `desc = size·usWinDescent/upem` (GDI/WPTools-like). If there is no OS/2 table, the hhea ascender/descender are used. The Go server supplies these numbers per face (architecture §5).
  - A line's natural height = max(asc) + max(desc) + max(gap) over its runs. `gap` is the font's GDI external leading, `size·max(0, hhea.lineGap − ((usWinAscent + usWinDescent) − (hhea.ascender − hhea.descender)))/upem` (the whole `hhea.lineGap` when the win metrics are missing). WPTools adds it below each line, so FotoLibro's line pitch includes it: Nexa Heavy 14 pt (upem 1000, win 998/298, lineGap 220) has a 7.49 mm pitch, measured on FotoLibro's render of 2024 e823; Komika Text adds 3 %, Arial 67/2048.
  - `line_height: normal` uses the natural height. A number multiplies it, and the extra space goes below the line.
  - The baseline is at line top + max(asc).
  - An empty paragraph has the height of its own style.
- **Breaking.** Greedy first-fit.
  - Break opportunities: after U+0020 runs, after `-`, at U+00AD (shown as a hyphen when used), and mandatory at `\n` and at paragraph ends.
  - A word wider than the line breaks at grapheme boundaries.
  - Trailing spaces hang: they are excluded from fit and alignment, except the spaces at the very end of a paragraph, which count in the width of its last line for `center` and `right` (WPTools: bookA e429 "…L'INDÍBIL " is centred with its final space, exact to 0.1 mm on FotoLibro's render). Spaces before a soft break `\n` still hang (bookA e447, right-aligned).
  - The available width subtracts `indent`, and also `indent.first` on the first line.
- **Alignment.** `left`/`center`/`right` act on the line's content width. `justify` distributes the extra space over U+0020 spaces on every line except a paragraph's last line and lines ending in `\n`. `valign` places the block of lines in the content box.
- **Spacing.** `letter_spacing` is added after each grapheme except the last one on a line. `space_before` and `space_after` are added as written, including on the first paragraph.
- **Decorations.** Underline position and thickness come from the font's `post` table, strike from OS/2. Both span the run.
- **Lists.** `bullet` draws "•" and `number` draws "1." in the paragraph's first-run style, hanging 6 mm left of the text.

### 9.7 Export pixel size
- s = dpi / 25.4 px per mm.
- `Wpx = round(Wmm · s)` and `Hpx = round(Hmm · s)`, rounding half up, where Wmm × Hmm is the exported area (bleed box, or trim box without bleed).
- Content is mapped with sx = Wpx/Wmm and sy = Hpx/Hmm, so the trim box lands exactly on the pixel grid.

| spread at 300 dpi with bleed | area (mm) | pixels |
|---|---|---|
| Fotolibro Plus 20x15 inner spread | 408 × 153 | 4819 × 1807 |
| Fotolibro Plus 20x15 cover, 20 pages | 443 × 165 | 5232 × 1949 |
| endpaper as `spread` | 408 × 153 | 4819 × 1807 |
| endpaper as `page` | 207 × 153 | 2445 × 1807 |

---

## 10. Canonical writer (diff-friendliness)

The app's writer guarantees the following:
- A file is rewritten **only if its content changed**, via a temp file, fsync, then rename. "Changed" is decided on the normalized values, not on the text: saving an unedited file never touches it (editor.md §4.6).
- Edits are minimal: only the keys whose values changed are re-encoded (the text keys of a text element count as one group); every other key keeps its exact text, even when it is not in canonical form. A new key goes before the first existing key that follows it in the key order below. A replaced value keeps the comments of the value it replaces (editor.md §4.5).
- The top-of-file comment block is always kept. Other comments are kept on a best-effort basis, because edits are applied to the YAML node tree in place.
- Position comments written by the app are refreshed when their file is written: the `# pages a-b` comments of `book.yaml spreads`, and a spread file's first head-comment line when it is the app's "# Pages …" or "# Cover: back … + spine … + front … mm" line (editor.md §4.7).
- When a spread file is changed, elements that had no valid `id` get the id the reader assigned, so ids stay stable.
- Before writing, the app reads its output back and checks that it gives exactly the values it meant to save; otherwise nothing is written.
- **Key order:**
  - element: `type`, `id`, `name`, `on`, `x`, `y`, `w`, `h`, `rotation`, `opacity`, kind-specific keys in the order of the tables above, `border`, `shadow`, `locked`, `hidden`, `render`, `baked`, `x-*`, then unknown keys.
  - book: as in §4.
- Defaults are omitted. Numbers use their shortest form (mm and degrees to 0.001; zoom and focus to 4 decimals; never `12.50`).
- Hex colours are always quoted and lowercase.
- Small maps and short lists use flow style: `focus: [0.5, 0.38]`, `adjust: {contrast: 10}`, runs `{text: …, bold: true}`. Everything else is block style.
- Strings are quoted when YAML could misread them (`"yes"`, `"0x…"`, `"012"`, `"1.0"`).
- A single-style text is written in the simple form (a `|` block scalar when it spans several lines). The rich form is used only when styles differ.
- Files the app cannot parse are **never overwritten**. That spread opens read-only with the error shown.

## 11. Validation (`pliego check <folder>`)

Each problem is reported with file, line, level and message. The exit code is non-zero on errors.

**Errors**
- `pliego` missing or of another major version.
- An unknown spread type, a missing `type`, or a reserved `type` that is not defined.
- `w`, `h` ≤ 0.
- A path that escapes the project.
- An id listed in `spreads` with no file.
- An order violation (§4).
- `on` used outside a wrap cover.
- A YAML syntax error.

**Warnings**
- A missing image, mask, asset or font file.
- An unknown non-`x-` key (with "did you mean").
- A null colour caused by an unquoted `#` (`color: #ff0000` parses as a comment, so the checker says "put quotes around "#rrggbb"").
- A page count outside the product's min/max/step.
- A spread file not listed in `book.yaml`.
- Text overflow; effective resolution below 150 dpi; a synthetic bold/italic face; a `render: baked` element whose file is missing; a border together with a mask.

**Info**
- Unused images.
- Effective resolution below 200 dpi.

A JSON Schema of `book.yaml` and spread files is shipped (`pliego schema`, `additionalProperties: true`), so editors such as VS Code with the YAML extension get completion.

---

## 12. Complete example: "Summer holidays" (Fotolibro Plus 20x15, 20 pages, imported, then edited)

`book.yaml` is shown in §4: page 201 × 147, bleed 3; cover panel 210 × 153, bleed 6; spine 7 + 0.2·20 = 11 mm, so the cover trim is 431 × 153.

### `spreads/cover.yaml`

```yaml
# Cover: back 210 + spine 11 + front 210 = 431 x 153 mm, bleed 6
type: cover
background:
  back: "#f4e9d8"
  spine: "#c0392b"
  front: {image: assets/backgrounds/paper-cream.jpg}
elements:
  - type: photo
    id: e1
    on: front
    x: 20
    y: 15
    w: 170
    h: 95
    src: images/08_beach.jpg
    zoom: 1.12
    focus: [0.46, 0.4]
    adjust: {brightness: 6, saturation: -10}
    border: {width: 1.5, color: "#ffffff"}
    shadow: {x: 1, y: 1.5, blur: 2.5, color: "#00000066"}
  - type: text                     # imported (E2-style RTFBox 172): an empty Arial 8 paragraph, then the title
    id: e172
    on: front
    x: 9                           # .PhA bbox 2300..4210 x 617..937 px -> 230..421 mm; front panel starts at 221
    y: 61.7
    w: 191
    h: 32
    text:
      - {font: Arial, size: 8}
      - align: center
        runs:
          - {text: "SUMMER HOLIDAYS", font: Komika Text, size: 36, bold: true}
    baked: {file: import/baked/e172.png, bbox: [9, 61.7, 191, 32]}
    x-pha: {id: 172, class: RTFBox, v: 13}
  - type: text
    id: e8
    name: Spine title
    on: spine
    x: -54.5                       # 120 x 9 box centred on the spine centre (5.5, 76.5), then turned
    y: 72
    w: 120
    h: 9
    rotation: -90                  # reads bottom-to-top (.PhA Rotation 90)
    text: SUMMER HOLIDAYS
    font: Komika Text
    size: 16
    color: white
    align: center
    valign: middle
    padding: 0.5
    locked: true
    x-pha: {id: 8, class: RTFBox, v: 13}
  - type: photo                    # the "66" candles: a small photo frame in bookA.PhA, not a clipart
    id: e489
    on: spine
    x: -0.5
    y: 124
    w: 12
    h: 12.5
    src: images/06_COLOR.jpg
    baked: {file: import/baked/e489.png, bbox: [-0.5, 124, 12, 12.5]}
    x-pha: {id: 489, class: FrameBox, v: 13}
x-pha: {id: 5, class: Sheet, v: 14}
```

### `spreads/endpaper-front.yaml`

```yaml
type: endpaper-front               # single page, x 0..201
background: "#f4e9d8"
elements:
  - type: photo                    # empty photo slot from a layout
    id: e2
    x: 40
    y: 30
    w: 121
    h: 87
  - type: text                     # imported; its font was missing at import, so FotoLibro's render is shown
    id: e301
    x: 20
    y: 125
    w: 161
    h: 12
    text: For everyone who came along
    font: Nexa Heavy
    size: 14
    align: center
    render: baked
    baked: {file: import/baked/e301.png, bbox: [20, 125, 161, 12]}
    x-pha: {id: 301, class: RTFBox, v: 13}
```

### `spreads/s01.yaml` (pages 1-2: imported photo and text, plus a clipart and a band added in Pliego)

```yaml
# Pages 1-2. Left page x 0..201, right page x 201..402, fold at 201.
type: pages
background:
  left: "#ffffff"
  right: {pattern: assets/backgrounds/kraft.jpg, tile: 40}
elements:
  - type: shape                    # added in Pliego: a gradient band across the right page, into the bleed
    id: e3
    x: 201
    y: 120
    w: 204
    h: 30
    fill: {gradient: ["#ffffff00", "#f3c08a"], angle: 180}
  - type: photo                    # FrameBox 176: 420 x 468 px original in a 152.8 mm frame, about 70 dpi (warning)
    id: e176
    x: 15.4
    y: 15.3
    w: 152.8
    h: 114.6
    src: images/04_COLOR.jpg       # byte-identical to the original fotos_bookA\04_COLOR.jpg
    adjust: {brightness: 10}       # added by the user after import
    baked: {file: import/baked/e176.png, bbox: [15.4, 15.3, 152.8, 114.6]}
    x-pha: {id: 176, class: FrameBox, v: 13}
  - type: text                     # RTFBox 428: Komika Text 48 pt bold, black, margins 60 px
    id: e428
    x: 227.1
    y: 54.7
    w: 154.8
    h: 34.3
    text: A L'BOOKA LI AGRADA...
    font: Komika Text
    size: 48
    bold: true
    padding: 6
    baked: {file: import/baked/e428.png, bbox: [227.1, 54.7, 154.8, 34.3]}
    x-pha: {id: 428, class: RTFBox, v: 13}
  - type: image                    # clipart from the built-in library
    id: e4
    name: Balloons
    x: 330
    y: 95
    w: 55
    h: 45
    rotation: 8
    opacity: 0.9
    src: assets/cliparts/globus.png
    shadow: {x: 0.8, y: 0.8, blur: 1.5, color: "#00000040"}
x-pha: {id: 17, class: Sheet, v: 14}
```

### `spreads/s10.yaml` (pages 19-20: a full-spread background photo with a mask)

```yaml
type: pages
elements:
  - type: photo                    # bookA FrameBox 452: a photo covering the spread plus bleed
    id: e452
    x: -26.9
    y: -3
    w: 431.9
    h: 153
    src: images/Fondo_negro.jpg
    locked: true
    x-pha: {id: 452, class: FrameBox, v: 13}
  - type: photo                    # bookA FrameBox 454 with FrameBoxMask 483 (embedded 3000 x 2000 grey TIFF)
    id: e454
    x: 230
    y: 20
    w: 150
    h: 100
    src: images/Fondo_negro.jpg
    mask: assets/masks/Mascara07H.tif
    x-pha: {id: 454, class: FrameBox, v: 13}
```

### `import/report.yaml` (excerpt)

```yaml
pliego_import: 1
source: {name: bookA.PhA, path: '<FotoLibro projects>\bookA.PhA', bytes: 346828800, sha256: 3f9a0c…}
imported: 2026-12-20T10:12:00Z
importer: {version: 0.2.0, spec_rev: "file-format.md 2026-12-13"}
container: {magic: AB#3aZ10, FileVersion: 14, unk_0x0C: 1, unk_0x10: 17, layout: paged}
release: max
fonts:
  - {family: Komika Text, status: copied, from: '%USERPROFILE%\AppData\Roaming\FotoPrix\FotoLibro\Fonts', files: [KOMTXT__.ttf, KOMTXTB_.ttf]}
  - {family: Nexa Heavy, status: missing}
elements:
  - {spread: s01, element: e176, pha: 176, result: live, note: "low resolution: 70 dpi"}
  - {spread: endpaper-front, element: e301, pha: 301, result: baked, reason: "font 'Nexa Heavy' not found"}
dropped:
  - {pha: 174, class: BarCodeBox, name: "%ENVELOPENUMBER%", reason: provider artefact}
  - {pha: 9, class: ImageBox, name: "%LOGO%", reason: provider artefact}
  - {what: undo releases other than the chosen one, count: 16}
  - {what: free extents, count: 12, reason: stale data}
```
