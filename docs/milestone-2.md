# Milestone 2: FotoLibro import (status 2026-12-16)

Pliego imports FotoPrix FotoLibro books (`.PhA` files) into Pliego project folders. The editor still opens books
read-only; editing is milestone 3.

## What the importer does

- **Reads the `.PhA` read-only** (`internal/pha`, a Go port of `tools/pha_dump.py`; its JSON output equals
  pha_dump's on all samples and real books). It uses the "current" release, which is what FotoLibro shows.
- **Photos are kept byte for byte.** Each original photo goes to `images/<name from the author's path>` unchanged.
  A file used twice is stored once (sha256), and every written file is re-hashed against the `.PhA` bytes. Masks
  go to `assets/masks/`, also byte for byte.
- **Live, editable elements** where every field's meaning is confirmed (project-format.md §8.1):
  - position, size and rotation (FotoLibro's counter-clockwise degrees become Pliego's clockwise ones);
  - opacity, and the crop (Trim) as lossless zoom/focus;
  - FrameBox Red/Green/Blue as additive `adjust.red/green/blue`;
  - texts with fonts, sizes, Delphi style bits and colour names, paragraph alignment and paragraph indents;
  - box padding and text-box fill;
  - spread backgrounds, the spine text and the cover panels.
- **FotoLibro's own picture** (`render: baked`, from the layer's cached render) is used for anything not yet
  calibrated, with a plain reason in `import/report.yaml`. Examples: Contrast/Saturation, EXIF-rotated photos,
  frame borders, shadows, unknown paragraph settings.
- **Dropped and listed:**
  - the FotoPrix logo and the envelope barcodes;
  - an empty spine text;
  - FotoLibro's template prompts that were never typed over (a text box still flagged InvalidContent: "Inserte
    el texto del lomo aquí", "Título / Nombre / Empresa").
- **Fonts:** FotoPrix and per-user fonts are copied into `fonts/` with `LICENSES.md`, system fonts are referenced,
  and missing families are reported (their texts are baked).
- **Provenance:** `import/pha-objects.yaml` (every decoded field and the verbatim markup), `import/baked/`,
  `import/thumbs/` and `import/report.yaml`. The report has a plain-language `summary`, per-element results and
  the `pliego check` result with its warnings (`check.items`).
- **Safety:**
  - Output is built in a hidden temporary folder and renamed into place at the end.
  - Replacing a project keeps the old folder until the new one is in place. If the old folder cannot be deleted
    (a file in it is open), the import still succeeds and a later import removes the leftover.
  - Panics, from bugs or hostile files, become failed imports, never a crashed server.
  - File and folder names always pass `pliego check`.
  - Non-photobook products (BookD.PhA, a puzzle) are refused with a plain message.

## How to run it

- **For users:** double-click `pliego.exe`. On the start page, click **Import FotoLibro book (.PhA)** or drop a
  `.PhA` onto the page. Name the project, then watch the upload and the five steps. **Stop** asks inside the
  dialog and then says what really happened. The result screen lists what was kept, what uses FotoLibro's
  picture, what was removed and what is worth checking (for example a low-resolution photo).
- **Command line:**
  `pliego import [--release current|max|base|N] [--force] [--title T] [--root DIR] [--quiet] FILE.PhA [OUT_DIR]`.
  Exit code 0 = imported with no check errors, 1 = failed, 2 = usage. An `OUT_DIR` whose name Pliego could not
  list (for example `Con.Familia`) is refused with a suggestion.
- **Projects root:** `--root`, else `$PLIEGO_ROOT`, else a `projects` folder next to `pliego.exe`, else a
  `projects` folder one or two levels up that holds a `.pliego-root` file (here `<workspace>\projects`), else
  `<home>/Pliego`.

## Import of the real books (2026-12-16, `pliego import --force`, into `<workspace>\projects`)

| Book | Product | Spreads / pages | Photos (files) | Texts | Baked | Removed | `pliego check` |
|---|---|---|---|---|---|---|---|
| bookA | Fotolibro Plus 20x15 | 13 / 20 | 11 (10), 1 mask | 12 | 0 | empty %BACK%, logo, 2 barcodes | 0 errors, 1 warning: photo e176 at 70 dpi |
| 2023 | ProBook 19x19 | 28 / 50 | 66 (66) | 42 | 1: e1136, FotoLibro contrast setting | logo, 2 barcodes | 0 errors, 0 warnings |
| 2024 | ProBook 19x19 | 28 / 50 | 65 (65) | 39 | 0 | logo, 2 barcodes | 0 errors, 0 warnings |
| BookB | Fotolibro Plus 20x15 | 13 / 20 | 12 (12) | 14 | 0 | empty %BACK%, logo, 2 barcodes | 0 errors, 0 warnings |
| BookC | Fotolibro Plus 20x15 | 13 / 20 | 10 (10) | 14 | 0 | empty %BACK%, logo, 2 barcodes | 0 errors, 0 warnings |

**Calibration samples** (`<workspace>\projects\_samples`): T01_photo, T02_noblack, T03_rot30, T04a_zoom,
T05_text, T11a_bright and T17_opacity all pass with 0 errors and 0 warnings. Each drops the logo, the two barcodes
and the two template prompts. Test-plan §8 values check out:
- T03: rotation 30, box −3, −2.9, 386.1 × 195.9.
- T04a: zoom 1.1086.
- T11a: adjust 56/56/56.
- T17: opacity 0.502.
- T02: background `#fefefe`.
- T05: "Hola" in Arial 10, italic, red.

**Photos:** every file in every project's `images/` is byte-identical to its ImageData in the `.PhA`. This was
checked independently with `pha_dump.py` offsets and Python sha256
(`<workspace>\work\importer\fix\verify_photos.py`). Every distinct embedded photo is present, except the
FotoPrix logo picture in the samples, which is dropped on purpose. In bookA, all 11 photos also match the files in
`fotos_bookA`.

**Texts:** for every text box in the five books, the paragraphs the app loads back from the YAML equal FotoLibro's
paragraphs, in count and in text (real-book test `checkParagraphs`).

## Fixed after the independent review (2026-12-16)

- **Text YAML round trip:** yaml.v3 silently changed some literal blocks. 2023 e776 lost its leading empty line,
  and 2023 e606/e894 and 2024 e595 gained an empty last paragraph. The simple form is now used only when it
  re-reads exactly; otherwise the text is written as a list.
- **Line spacing:** the text layout now adds the font's GDI external leading, which WPTools includes. Nexa Heavy
  14 pt has a 7.49 mm pitch, as in FotoLibro's render (before: 6.40 mm).
- **Paragraph spaces:** spaces at the end of a centred or right-aligned paragraph count in its last line (bookA
  e429 now lines up with FotoLibro's render).
- **Paragraph indents:** WPTools IndentLeft/Right/First and SpaceBefore/After are imported (2024 "Amigues :)" is
  inset 12.7 mm, as in FotoLibro). Other paragraph settings make the importer use FotoLibro's picture.
- **Template prompts** are dropped (see above).
- **Stop button:** it used to say "Nothing was added" while the book was in fact imported. The question is now
  asked inside the dialog. The browser's own job id lets Stop cancel even an upload still arriving, and the
  outcome is read from the server.
- **Robustness:**
  - long or odd names no longer crash the import or produce names the validator rejects;
  - corrupt render headers and hostile TIFF sizes no longer panic or allocate gigabytes;
  - the upload temp file is always removed;
  - a replace whose old folder cannot be deleted no longer reports failure;
  - TIFF/PNG photo orientation is detected (via `media.Probe`), so rotated photos use FotoLibro's picture.
- **Default projects root:** an unrelated `projects` folder above the executable is no longer adopted.
- **Result screen wording:** "11 photos (10 different files)"; no promise of editing while the editor is
  read-only; the check warnings are shown.

## Known gaps and deferred items

- **Centring of wrapped lines** (deferred: needs more samples). WPTools places a centred line that ends at a wrap
  point 4-6 mm left of where a plain centring of its words would put it:
  - bookA e429 line 1: line start 12.4 mm, against 18.6 mm without the break space and 16.4 mm with it;
  - bookA e443 line 1 starts exactly at the content edge.

  One break space explains only 2.2 mm of this, so the rule is unknown. Lines that end a paragraph are exact.
  Measuring more wrapped centred lines (BookC, 2024) against `import/baked/` should give the rule.
- **Right alignment and paragraph-end spaces:** only the centred case is measured (bookA e429). The right-aligned
  rule is by analogy: bookA e447 has a space before a soft break, which still hangs.
- **Text vertical position:** the first line's baseline is at padding + usWinAscent, which matches 2024 e557 and
  e823. Text boxes with `valign` other than top have no sample.
- **Uncalibrated FotoLibro features stay baked:** Contrast, Saturation, Monocrome, Negative, EXIF orientation ≠ 1
  (T22), frame rotation, borders, shadows, page numbers (T19), cliparts (T09), gradients and brushes.
- **A damaged cached render** (thumbnail or layer render) fails the whole import with a plain "damaged" message.
  Skipping just that picture would be friendlier.
- **Font download** (Google Fonts) is not built; missing families are only listed. None are missing here.
- **Template prompts:** whether FotoLibro itself prints them is unverified (no order export available). They are
  dropped because the flag marks them as unfilled.
- **Import jobs** live in memory: one runs at a time, and finished jobs are forgotten after an hour.
- **Report example:** project-format.md §12 still shows an older report layout; §8.1 describes the current one.

## How to test

```
go vet ./...
go test ./...                                        # samples from <workspace>\samples (PLIEGO_PHA_SAMPLES)
PLIEGO_REAL_BOOKS="<FotoLibro projects>" go test ./internal/importer ./internal/pha
go run ./internal/devtools/webtest                   # browser checks, incl. line gap and centring
go build -o bin/pliego.exe ./cmd/pliego
```
