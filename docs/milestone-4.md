# Milestone 4: print export (status 2026-12-19)

Pliego makes the image files to print a book, from the browser: one image per double page plus the cover,
at the book's own size or at the size of a print product (FotoPrix web Fotolibro 20x15 and ProBook 21x21).
The editor still opens books read-only (editing is milestone 3).

The contract is [export.md](export.md); this page says what was built, how to use it, what was checked on the
real books, and what is still open.

## What export does

- **Everything in the browser.** Double-click `pliego.exe`, open a book, click **Export for printing**, choose
  the product, read the checks, click **Export**. No command line.
- **One renderer.** The browser draws the files with the same renderer as the viewer (ADR-009), in a background
  worker (`OffscreenCanvas`), in bands of up to 1024 rows that it sends to Pliego. Go only computes the page
  layout for each image (the *plan*), checks the book, and encodes the files. The page stays responsive: the
  longest pause of the page measured during the real exports was 16 ms.
- **Formats** (all 8-bit sRGB, resolution written into the file):
  - **TIFF**: uncompressed, with the dpi and an embedded sRGB profile (the generic presets' default);
  - **PNG**: lossless, with the dpi (`pHYs`) and the sRGB mark (the FotoPrix presets' default);
  - **JPEG**: quality 100 with no colour subsampling (4:4:4), dpi in the JFIF header, sRGB profile.
- **Presets** (data in `internal/export/presets.yaml`, every number editable in the dialog under **Measurements**):

  | preset | inner image (300 dpi) | cover (300 dpi) | formats |
  |---|---|---|---|
  | Generic: spreads with bleed | the book's spread + bleed (bookA: 4819 × 1807) | the book's cover + bleed | TIFF, PNG, JPEG |
  | Generic: spreads without bleed | the book's spread (bookA: 4748 × 1736) | the book's cover | TIFF, PNG, JPEG |
  | Generic: single pages | each page + bleed (bookA: 2445 × 1807) | three images | TIFF, PNG, JPEG |
  | FotoPrix web – Fotolibro 20x15 | 40 × 15 cm = **4724 × 1772** | white area 18.95 + 1.8 + spine + 1.8 + 18.95 cm × 15.3 cm (26 pages: **5020 × 1807**) | PNG, JPEG |
  | FotoPrix web – ProBook 21x21 | 42 × 20.2 cm = **4961 × 2386** | white area 20.05 + 1.8 + spine + 1.8 + 20.05 cm × 20.85 cm (50 pages: **5513 × 2463**) | PNG, JPEG |

  The FotoPrix covers are the **white area only** (no grey wrap band). Spine: Fotolibro 0.91 + 0.00347 × pages cm,
  ProBook 0.60 + 0.0475 × pages cm, rounded to 0.1 mm (or a fixed spine typed in the dialog).
- **Other shapes.** When the product's pages have another shape than the book's, the pages are mapped
  (export.md §5.2): **scale** when the shape is the same (the old FotoLibro Plus 20x15 spread with its 3 mm
  bleed is exactly 8:3, like 40 × 15 cm: scaled to 98 %, nothing cut, no margins), otherwise **adapt** (default:
  scaled to the height or width; photos and coloured shapes that touch the outer edges grow to the new edges and
  re-fit, never stretched; the rest gets the background colour), **fill** (cover, cut the overflow) or **fit**
  (show all, add bands). Covers are rearranged **by panel**: back cover, spine and front cover each keep their
  content, the spine content is centred on the new spine.
- **Cover as one image or three.** Three images (`00a_cover-back`, `00b_cover-spine`, `00c_cover-front`) are
  cut from the same cover image; by default the back and front include the 1.8 cm strip next to the spine, so
  the three side by side are exactly the one-image cover. *Panels without hinges* leaves those strips out.
- **Files.** `<book folder>/exports/<date>-<time>-<preset>/`: `00_cover…`, then the endpapers (generic presets),
  the double pages `NN_<spread>`, the added blank double pages `NN_blank-<i>`, and `export.yaml` (settings, the
  product sizes used, px/mm/cm of every file, sha256 of every file, the warnings the user confirmed). The files
  are written into a temporary folder and only renamed into place when everything is done; Stop or an error
  deletes it.

## How to use it

1. Open the book and click **Export for printing** in the top bar (or click
   **Export** on a book on the start page). The product is chosen from the book: a FotoLibro Plus 20x15 book gets the FotoPrix Fotolibro
   20x15 preset, a ProBook gets the FotoPrix ProBook 21x21 preset, anything else "Generic: spreads with bleed".

   ![Settings](screenshots/m4-settings.png)

2. Change what you need: file format, dpi, cover layout, endpapers, the page-shape mode and extra blank double
   pages. **Measurements** holds every product number (in cm); change one if a test upload in the provider's
   editor shows a difference. **Reset to the preset's values** undoes your changes. The last settings are
   remembered per book.

   ![Measurements](screenshots/m4-measurements.png)

3. Click **Check**. Pliego lists what it found in plain words, in three groups: *Must be fixed* (export blocked),
   *Please check* (you tick "I have read the warnings") and *Good to know*. Some findings have a one-click fix,
   for example **Add 10 blank double pages at the end** when the book is shorter than the product allows.
   Small pictures show every image with the provider's hatched safety areas, folds, cuts and logo zone; click
   one (or a finding) to see it larger.

   ![Check](screenshots/m4-check.png)

   ![A double page mapped with "adapt": the full-bleed photo grows to the new edges](screenshots/m4-preview-adapt.png)

   ![Three-image cover: the red lines are the cuts, the orange box is the FotoPrix logo zone](screenshots/m4-cover-three.png)

4. Click **Export**. A bar shows which image is being made; **Stop** asks first and deletes the unfinished
   files.

   ![Progress](screenshots/m4-progress.png)

5. The result lists the files with their pixel and cm sizes, the folder, **Open folder** (only when Pliego runs
   on your own computer) and **Download ZIP** (always), says which double page each file is and, for a
   three-image cover, where each piece goes. Earlier exports are listed under the settings, with **Delete**.

   ![Result](screenshots/m4-result.png)

(The screenshots use the calibration sample books in `projects\_samples`, not personal photos.)

## Using the FotoPrix presets

- In FotoPrix web choose the product with the same name (Fotolibro 20x15 *Tapa dura laminada mate*, or ProBook
  21x21 *Tapa Dura laminada mate*) and the page count shown in Pliego's check ("26 pages").
- Upload the files in their order: `01_…` is the first double page. For the cover, use `00_cover.png` as the
  whole white area, or, if FotoPrix asks for the parts, drag `00a_cover-back`, `00b_cover-spine` and
  `00c_cover-front` onto their places.
- **Page count.** Fotolibro 20x15 takes 26 to 170 pages, ProBook 21x21 40 to 60. A shorter book gets the fix
  "Add N blank double pages at the end" (in the book's background colour); the spine is computed for the new
  page count.
- **Endpapers.** FotoPrix web has no endpaper pages, so they are left out by default (a warning says so when
  they hold photos or text). "As double pages of the book" exports each as a double page with one white half;
  each adds 2 pages.
- **Logo zone.** FotoPrix prints its logo at the bottom centre of the back cover; anything there is reported.
- **Check with "Vista Previa" before ordering.** The FotoPrix numbers are ruler readings from its web editor
  (about ±1 mm). If the preview shows a difference, correct the number under **Measurements** and export again.

## What was checked on the real books (2026-12-17)

All exports were made **through the browser**, the way a user does it: headless Edge driven over DevTools
(`<workspace>\work\export\real\drive.py`) opened the book, clicked **Export for printing**, chose the preset
and options, clicked **Check**, applied the fix, ticked the confirmation, clicked **Export**, waited for the
result and clicked **Download ZIP**. Every folder was then re-read by `go run ./internal/devtools/exportcheck`,
which parses each file byte by byte independently of the writer.

| book | preset and options | files | time | result |
|---|---|---|---|---|
| bookA (FotoLibro Plus 20x15, 20 p.) | Fotolibro 20x15, PNG, one-image cover, fix "Add 3 blank double pages" | 14: cover 5020 × 1807, 10 spreads + 3 blanks 4724 × 1772 | 13 s | all checks pass, ZIP equal to the folder |
| bookA | same, three-image cover, 3 blank pages typed in | 16: 2451 / 118 / 2451 × 1807 + 13 | 7 s | the three pieces side by side equal the one-image cover pixel for pixel (9 071 140 px); spreads byte-identical to the first export |
| 2024 (ProBook 19x19, 50 p.) | ProBook 21x21, PNG, adapt | 26: cover 5513 × 2463, 25 spreads 4961 × 2386 | 61 s | all checks pass |
| 2024 | ProBook 21x21, JPEG, three-image cover without hinges | 28: 2368 / 351 / 2368 × 2463 + 25 | 19 s | JPEG q100 4:4:4; vs the PNG export max 5 levels, mean 0.2; the pieces sit at 0 / 2581 / 3145 px of the one-image cover |
| 2024 | ProBook 21x21, JPEG, **600 dpi** | 26: cover 11027 × 4925, spreads 9921 × 4772 | 65 s | all checks pass; page never paused more than 16 ms |
| BookC (FotoLibro Plus 20x15) | Generic: spreads with bleed, TIFF | 13: cover 5232 × 1949, endpapers and spreads 4819 × 1807 | 9 s | uncompressed TIFF, 300/1 dpi, ICC |
| T17_opacity (sample) | Generic: spreads with bleed + single pages, PNG, **server mode** (token) | 23 (`-left` / `-right` 2315 × 2315) | 7 s | no Open folder button, folder shown as `exports/…`, ZIP works |
| 2024 | Stop after 4 s | – | – | "No files were kept"; no `.tmp-*` folder left |

Checked for every file: pixel size = `round(mm × dpi / 25.4)` (half up) for whole images and the cut positions
for pieces; dpi metadata (PNG `pHYs` 11811 px/m at 300 dpi, 23622 at 600; JPEG JFIF density; TIFF X/YResolution
with ResolutionUnit inch); PNG chunk CRCs, order, `sRGB` + `gAMA` + `cHRM` and no `iCCP`; JPEG baseline, all
quantisation values 1, sampling 0x11 for the three components, ICC profile; TIFF tags (uncompressed RGB 8-8-8,
ICC tag, strip sizes); full decode of every image; sha256 and byte count against `export.yaml`; no unlisted
files; no temp folders; the ZIP holds exactly the files plus `export.yaml`, PNG/JPEG stored, the rest deflated.

**Files = what the browser draws.** Rows of the exported bookA files were compared with `renderBand` run in the page
on the same plan (`band.py`): the cover and spreads s01 and s05 are **identical** when the band starts at the same
row as in the export. A band cut at another row (s05 rows 1000–1300) differs in 126 of 4.25 million samples by
1 level (the anti-aliasing differences recorded in export.md §13.6).

**Visual check.** Scaled copies of every export (`<workspace>\work\export\check\`) were compared with the
FotoLibro composites of milestone 2 (`<workspace>\work\importer\verify\vis\cmp\`): bookA, 2024 and BookC
covers, spreads and endpapers match (same texts, fonts, photos, masks and shadows; the covers rearranged by
panel with the spine text centred on the new spine). No rendering defect was found.

## Fixed during integration

The Go side and the browser side were built in parallel against export.md; joined, they worked end to end on the
first real run (the JSON shapes, error codes and the `n` / `number` numbering agreed). Fixed after looking at the
real exports:

- **Measurements showed the spine growth per page rounded away**: the cm fields had 3 decimals, so the Fotolibro
  0.0347 mm per page showed as 0.003 cm (ProBook 0.475 mm as 0.048). Now 6 decimals, and the measurement fields
  accept any decimal (a `step` mismatch could block the Check button through the browser's form validation).
- The result list showed cm computed back from pixels (46.7 × 20.8 cm at 600 dpi); it now shows the product's
  nominal size from the plan (46.68 × 20.85 cm).
- Plain-language messages: "Add 1 blank double page" (was "pages"), "1 photo or shape … was extended", and a
  cover element cut into all three images now "reaches over the spine into the back and front covers" instead
  of "crosses from the back cover into the front cover".
- Single-page exports say that each double page is cut into a left and a right page.
- The development mock stays out of the production path: `web/dev/` is only served with `--dev-web`, and the
  app loads it only with `?mock`.

## Fixed after verification (2026-12-19)

Three independent verifiers (output files, user experience, code review) reported 25 findings. Each was
reproduced first (Go regression tests in `internal/export/hardening_test.go` and
`internal/server/exports_hardening_test.go`, browser tests in `web/test/export-test.js`, a canvas probe in Edge, the
real exports), then fixed at the root:

- **Robustness (Go).** The "one export per book" check compares the book folder, not the pid text: on Windows
  `/api/projects/EXPORT-PB19` started a second export of the same book and deleted the first one's temp folder.
  Temp folders of crashed or killed exports are removed when Pliego starts and when the dialog lists earlier
  exports, never those of a running job. One band upload per export at a time (a parallel upload is refused before
  its memory is taken), and no integer overflow in the row check. Edited measurements can no longer produce
  infinite sizes (spine rounding step at least 0.01 mm, logo zone finite); such settings are a plain 400, never
  an empty answer that blocked the book for 10 minutes. A three-image cover whose spine is narrower than one
  pixel is now an error in the check ("The spine (0 mm) is too narrow to be its own image…") instead of a failed
  export after every row was sent.
- **Closed or reloaded tab.** The dialog stops its export at once when the tab is closed or reloaded (the
  browser also asks first), so the book is not blocked and nothing is left behind. If another export of the book
  is still running, the dialog offers **Stop the other export and start this one**.
- **The checks measure what is drawn.** "Split between the images" and "on the fold next to the spine" were
  decided on element boxes: on bookA the spine photo (a white frame around the "66"), the spine text and the front
  title were reported although nothing visible crossed a cut or a fold. The browser now re-draws each such element
  with and without it and keeps the finding only when visible pixels cross; the exported bookA cover has ink only
  between 208.1 and 216.7 mm, inside the 1 cm spine (207.5–217.5), and these findings are gone.
- **Where each file goes.** Every image is labelled with its place in the product ("Double page 2 (pages 3-4)",
  counting added blank pages and endpapers exported as pages) on the previews, in the file list and in
  `export.yaml` (`label`). The file names stay `NN_<spread>` as decided. A three-image cover gets a small drawing
  and one line per piece: "Back cover and the 1.8 cm strip next to the spine: from the left edge of the cover,
  21.85 cm wide", "Spine: from 21.85 cm, 2.98 cm wide", "Front cover and …: from 24.83 cm to the right edge".
  The result says to upload the N images and that `export.yaml` is Pliego's record, not a picture.
- **Piece sizes.** A cover piece follows the cuts of the one cover image, so the ProBook spine is 351 px for its
  nominal 29.8 mm (a lone 29.8 mm would round to 352 px). `export.yaml` now also writes each piece's
  `actual_mm` (29.718 mm), and export.md §6 explains why.
- **Messages.** "Ready to export" only when nothing needs a look ("Check before exporting: … (3 things to look
  at)" otherwise); page-count findings first; findings are grouped only when they say the same thing, and every
  place keeps its link ("in 6 places"); the size tile is shown for TIFF only (PNG/JPEG were overstated 7–45×); the
  progress says how many files the images make, "Keep this window open" (the dialog cannot be minimised), and the
  time left follows the last 20 seconds; a white strip left by a photo that ends at the old trim is given in mm
  with a pointer to "Adapt"; a missing font says to install it and press Check again ("Pliego's standard font"
  instead of "Go"); the zoom legend shows only the guides the image has and outlines no longer stick out.
- **Settings.** A live line under the blank pages and in Measurements shows what the settings give, from the
  server's plan ("With these settings: 26 pages · spine 1 cm · cover 42.5 × 15.3 cm (5020 × 1807 px) · double
  pages 40 × 15 cm (4724 × 1772 px)"); an invalid number is named at once.
- **Earlier exports** say what sets them apart ("26 pages · cover in 3 images · +3 blank double pages") and can be
  **deleted** after a confirmation (`DELETE /api/projects/{pid}/exports/{name}`).
- **Previews = files.** The dialog's previews are drawn on the same kind of canvas as the files (an
  `OffscreenCanvas`) and copied: Edge anti-aliases a clipped photo edge differently on a visible canvas (probe:
  235,219,215 vs 228,207,202 on the same partial pixel), which made the viewer differ from the files on one pixel
  row or column along photo edges. The viewer itself keeps its canvas (export.md §12.8).
- The viewer's status bar says "Book size at 300 dpi" (it showed the book's own export setting as "Export TIFF
  300 dpi", which looked like FotoPrix's size); the start page's Export button is always visible.
- Two Checks started one after the other (Back, then Check again) could mix up their answers in the worker;
  worker messages now carry a request id.

Re-run after the fixes, through the browser (`drive.py`, real books, then `exportcheck`):

| book | preset and options | files | time | result |
|---|---|---|---|---|
| bookA | Fotolibro 20x15, PNG, fix "Add 3 blank double pages" | 14: cover 5020 × 1807, 13 × 4724 × 1772 | 8 s | all checks pass, ZIP = folder |
| bookA | same, three-image cover | 16: 2451 / 118 / 2451 × 1807 + 13 | 7 s | pieces side by side = the one-image cover (9 071 140 px); spreads identical to the run above; no split/fold findings left |
| 2024 | ProBook 21x21, PNG, adapt | 26: cover 5513 × 2463, 25 × 4961 × 2386 | 47 s | all checks pass; every file pixel-identical to the 2026-12-17 export; page pause ≤ 15 ms |
| 2024 | same, three-image cover | 28: 2581 / 351 / 2581 × 2463 + 25 | 47 s | pieces joined = one-image cover (13 578 519 px); `actual_mm` 29.718 for the spine |

Lifecycle on a scratch copy of the synthetic books (`<workspace>\work\export\fix\lifecycle.py`): a reload
during an export left the job `canceled` and no temp folder; an orphan job of the same book was stopped from the
dialog and the new export finished; an earlier export was deleted from the dialog.

## Hofmann presets (2026-12-19)

Two more product presets: **Hofmann – Álbum Cuadrado Grande 21x21** (inner 429 × 219 mm = 5067 × 2587 px; cover
436.1 × 219 mm = 5151 × 2587 px at 24 pages) and **Hofmann – Álbum Apaisado Mediano 20x15** (409 × 159 mm =
4831 × 1878 px; cover 416.1 × 159 mm = 4915 × 1878 px at 24 pages). 24–160 pages, step 2; 4.5 mm bleed on every
side, no gutter, no hinges, spine 5.0 + 0.089 × pages mm; barcode keep-free zone at the bottom right of the back
cover; PNG (default) or JPEG. The sizes are **estimated** from screenshots of Hofmann's editor (±1 mm) and the
dialog says so; check with Hofmann's "Vista previa" before ordering. Source: `docs/kb/provider-hofmann.md`.
Checked through the HTTP API on copies of bookA (20x15, +2 blank double pages → 24 pages, 3-piece cover
2416 + 83 + 2416 = 4915 px) and 2024 (21x21, 50 pages, cover 5179 × 2587): `exportcheck` ALL OK.
## Known gaps

- **FotoPrix numbers are not confirmed by an upload yet** (export.md §14): a test upload with "Vista Previa"
  should confirm the white-area sizes, the ProBook page height (20.2 vs 21 cm), the page step and the spine
  rounding. All of them are editable in the dialog.
- The dialog's small previews and the zoomed view are drawn from the viewer's JPEG display images at screen
  quality, so they can differ from the files below one pixel. The files themselves are drawn from lossless
  images at full size.
- The viewer (not the export dialog) draws on the browser's visible canvas, which anti-aliases clipped photo edges
  differently: it can differ from the files on one pixel row or column along a photo edge (export.md §12.8).
- `logo_zone` and `hinges_dropped` (warnings) are still decided on element boxes, on purpose: a warning that is too
  cautious is safer than a missing one. Only the two "Good to know" findings are re-measured on the pixels.
- In fill and scale modes a photo that ends exactly at the old trim keeps the old white bleed strip (about 3 mm);
  the check says so with the width and points to "Adapt" (which extends it where the shape leaves room). Neither
  real book has such a photo.
- "Open folder" was tested by the API tests and in server mode (no button), not by clicking it on this desktop
  (it starts Explorer on the folder).
- The screenshots in `docs/screenshots/m4-*.png` were taken before the 2026-12-19 fixes (labels, piece lines,
  titles and the Delete action are not in them).
- No headless `pliego export` command: export needs the browser renderer (ADR-009).
- The page `step` for FotoPrix and whether FotoPrix products have endpaper pages are unknown (default: leave
  them out).

## How to test

```sh
cd pliego
go vet ./... && go test ./...
go run ./internal/devtools/webtest                 # from PowerShell (Edge restarts itself under Git Bash)
go build -o bin/pliego.exe ./cmd/pliego
# re-check a finished export folder (sizes, dpi, formats, sha256, ZIP, joined cover pieces, scaled copies):
go run ./internal/devtools/exportcheck -zip X.zip -cover ONE/00_cover.png -thumbs OUT PROJECT/exports/FOLDER
# plans of the real books against export.md §7 (read-only):
PLIEGO_REAL_PROJECTS=<workspace>/projects go test ./internal/export -run TestReal -v
```

Browser runs (PowerShell, scripts in `<workspace>\work\export\real\`): `start.ps1 -Port N -Root DIR` starts
Pliego in desktop mode and prints its URL; `python -I drive.py URL PID TAG '{"preset":…,"format":"png",
"cover":"three","fix":true,"zip":true}'` drives the dialog and prints what it saw; `band.py` renders rows in the
page for the pixel comparison. Stop the server by its PID afterwards.
