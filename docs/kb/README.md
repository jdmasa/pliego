# Knowledge base: FotoPrix FotoLibro, reverse-engineered

FotoPrix FotoLibro was a Windows photobook editor (Delphi) whose books are `.PhA` files. FotoPrix stopped
supporting it. These notes were written while working out how its files are built, so that people can open
their own books in Pliego. Pliego's importer (`internal/pha`, `internal/importer`) follows them. They are
written for interoperability only.

Real books are named by aliases here (`bookA` … `bookD`, `2023`, `2024`); their content is not included.
Calibration files (`T00_empty.PhA`, `T01_photo.PhA`, …) were made with the test plan below from synthetic
calibration images.

| File | What it covers |
|---|---|
| [file-format.md](file-format.md) | **The `.PhA` format.** Delphi `TObjectStorage` container, record table and releases (edit history), classes and fields, units (0.1 mm, 254 dpi), rotation (counter-clockwise), crop maths, WPTools rich text, embedded images, masks, baked rasters. §16 lists the status of every field; start there. |
| [library-format.md](library-format.md) | FotoLibro's local library: layouts, masks, backgrounds, cliparts, fonts, and the SQLite catalogue. Only ~20 layouts were installed locally; the rest were downloaded on demand. |
| [ui-reference.md](ui-reference.md) | FotoLibro's editor UI, the model for Pliego's screens (drawers, inspector, page strip, shortcuts). |
| [test-plan.md](test-plan.md) | The step-by-step plan used to make calibration files in FotoLibro (one change per file, then a binary diff), and its results. |
| [provider-fotoprix-web.md](provider-fotoprix-web.md) | FotoPrix web editor measurements: Fotolibro 20x15 and ProBook 21x21 canvas, bleed, spine formula, logo zone, accepted files. Source of the FotoPrix export presets. |
| [provider-hofmann.md](provider-hofmann.md) | Hofmann measurements (estimated from editor screenshots, ±1 mm): Álbum Cuadrado Grande 21x21 and Apaisado Mediano 20x15, spine formula, endpaper pages. |
| [tools/pha_dump.py](tools/pha_dump.py) | The reference decoder (Python 3, stdlib only): `info`, `pages` (JSON model), `images`, `layout`. |
| [tools/pha_diff.py](tools/pha_diff.py) | Object-level diff of two `.PhA` files, used with the test plan. |

Paths such as `<FotoLibro projects>`, `<workspace>` and `%USERPROFILE%` stand for the folders on the machine
where the notes were written.

- **Adding a provider:** measure its web editor the way the two provider notes do, write a
  `provider-<name>.md`, then add presets to `internal/export/presets.yaml` (see `docs/export.md` §3).
- **Something new in a `.PhA` file:** update `file-format.md` §16 first, then the importer.
