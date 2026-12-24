# FotoPrix web editor: target products for export

Status: **measured from screenshots** of the user's FotoPrix web editor (2026-12-16), read off the editor's cm rulers. Precision about ±1 mm. The values are meant for the export presets in Pliego and must stay editable in the export dialog. Confirm them with a test upload and the editor's "Vista Previa" before ordering.

## Upload constraints
- Accepted image formats: **.png, .jpeg, .jpg, .heic**. No TIFF. Default for these presets: **PNG** (lossless), with JPEG at maximum quality (4:4:4) as an option for smaller files.
- Inner pages are **double-page canvases** with a hatched bleed band. The cover is **one canvas**: back cover, spine and front cover, surrounded by a grey wrap area.
- The editor allows up to 600 photos per project.
- FotoPrix prints its red **"fotoprix" logo** at the bottom centre of the back cover.

## Products the user will order
| Product | Pages | For books |
|---|---|---|
| Fotolibro 20x15, Tapa dura laminada mate | 26 to 170 | bookA, BookB, BookC (20 pages: need at least 6 more) |
| ProBook 21x21, Tapa Dura laminada mate | 40 to 60 | 2023, 2024 (19x19, 50 pages) |

## Fotolibro 20x15, Tapa dura laminada mate (measured at 26 pages)

### Inner double page
- Canvas: **40.0 × 15.0 cm**, which is 4724 × 1772 px at 300 dpi.
- The hatched band is about **0.5 cm** on the outer edges (top, bottom, left, right). In the centre there is a **1.0 cm** hatched gutter (0.5 cm each side of the fold). Keep text and faces out of the hatched areas.
- Mapping from the old FotoLibro Plus 20x15 books: the old spread **including its 3 mm bleed** is 40.8 × 15.3 cm, which has exactly the same aspect ratio as 40 × 15 (8 : 3). Export the old spread with bleed, scaled by 40/40.8 = 0.980, to fill the canvas exactly. Nothing is cropped and no margins are added.

### Cover (one image)
Measured left to right on the white area, in cm from its left edge:

| Part | From | To | Width |
|---|---|---|---|
| back panel | 0 | 18.95 | ≈ 19.0 |
| hinge (fold line area) | 18.95 | 20.75 | ≈ 1.8 |
| spine | 20.75 | 21.75 | ≈ 1.0 (at 26 pages) |
| hinge | 21.75 | 23.55 | ≈ 1.8 |
| front panel | 23.55 | 42.5 | ≈ 19.0 |

- White area: **42.5 × 15.3 cm**.
- Grey wrap around it, with the corners cut: **2.0 cm** above and below, **3.0 cm** left and right. Total with wrap: **48.5 × 19.3 cm**, which is 5728 × 2280 px at 300 dpi. Without wrap: 5020 × 1807 px.
- FotoPrix logo: back panel, horizontally centred (about 9.3 to 11.4 cm), about 13.8 to 14.5 cm from the top of the white area.
- **Spine growth** (second screenshot at **170 pages**): white area **43.0 × 15.3 cm**. Back panel 18.95, hinge 1.8, **spine 1.5**, hinge 1.8, front panel 19.0. Panels, hinges and height do not change; only the spine grows: **1.0 cm at 26 pages → 1.5 cm at 170 pages**. Linear model: spine ≈ 0.91 cm + 0.00347 cm × pages (about 0.035 mm per page). FotoPrix may round to steps, so the preset computes the value but the dialog lets the user override it.
- **The outer cover sheet has a fixed size**, as on the ProBook: 26 pages: 42.5 + 2 × 3.0 = 48.5 cm; 170 pages: 43.0 + 2 × 2.75 = 48.5 cm. The side wrap absorbs the spine growth. So the Fotolibro 20x15 cover canvas including wrap is **≈ 48.5 × 19.3 cm at any page count** (5728 × 2280 px), with the white area centred in it. (Kept for reference only; the wrap is not exported.)
- **User decision (2026-12-16): the cover image does NOT include the grey wrap.** Export exactly the white area (back panel + hinges + spine + hinges + front panel); FotoPrix handles the wrap itself. Fotolibro 20x15: **42.5 × 15.3 cm at 26 pages** (5020 × 1807 px), **43.0 × 15.3 cm at 170 pages**. The width = 38.0 + 3.6 + spine(pages) cm.
- Mapping from the old FotoLibro Plus 20x15 cover (bookA: about 43.1 × 15.3 cm without bleed, spine 1.1 cm at 20 pages): place elements **by panel**. Pliego's `on: back|spine|front` keeps each element at its offset from its own panel. The background colour fills the rest. Elements touching an outer cover edge grow to the new outer edge of the white area (photos re-cover-fit, nothing stretched).

## ProBook 21x21, Tapa Dura laminada mate (measured at 60 pages)

### Inner double page
- Canvas: **42.0 × 20.2 cm**, which is 4961 × 2386 px at 300 dpi. The height was measured twice at about 20.2, not 21: confirm it with a test upload.
- The hatched band is about **0.4 cm** on the outer edges. There is **no hatched gutter**, only a fold line at 21.0 cm: ProBook pages are lay-flat.
- Mapping from the old ProBook 19x19 books: the old spread with its 3 mm bleed is 38.6 × 19.6 cm (aspect 1.97); the new canvas has aspect 2.08. So the shape differs by about 5%. Export modes:
  - **adapt (default):** scale to the height (×1.031). Elements touching the left or right outer edge grow to the new edge (photos re-cover-fit, losing about 0.5 cm top and bottom on a full-spread photo). Everything else keeps its place, and the background colour fills the rest.
  - **fill:** scale to the width (×1.088); about 0.55 cm is cut at the top and bottom.
  - **fit:** scale to the height; bands of background colour are added left and right.

### Cover (one image)
| Part | From | To | Width |
|---|---|---|---|
| back panel | 0 | 20.05 | ≈ 20.05 |
| hinge | 20.05 | 21.85 | ≈ 1.8 |
| spine | 21.85 | 25.3 | ≈ 3.45 (at 60 pages) |
| hinge | 25.3 | 27.15 | ≈ 1.8 |
| front panel | 27.15 | 47.2 | ≈ 20.05 |

- White area **47.2 × 20.9 cm** at 60 pages. Grey wrap: **1.7 cm** above and below, about **3.3 cm** at the sides.
- FotoPrix logo: back panel, horizontally centred (about 9.9 to 11.9 cm), about 19.4 to 20.1 cm from the top of the white area.
- **Spine growth [measured at 40 and 60 pages]:** at 40 pages the white area is 46.2 × 20.85 cm, with back panel 20.0, hinge 1.8, **spine 2.5**, hinge 1.8 and front panel 20.1. At 60 pages the spine is 3.45. Linear model: **spine ≈ 0.60 cm + 0.0475 cm × pages**, which gives **≈ 3.0 cm at 50 pages** (2023, 2024). **Confirmed** by a 50-page screenshot: white area 46.7 cm, spine 2.98 cm (21.8 → 24.8), side wrap 3.6 cm, total 53.86 cm. This matches the old FotoLibro ProBook rule (9 mm + 0.4 mm/page = 29 mm at 50). Make it overridable in the dialog.
- **The outer cover sheet has a fixed size** (the white area plus the grey wrap): 40 pages: 46.2 + 2 × 3.8 = 53.8 cm; 60 pages: 47.2 + 2 × 3.35 = 53.9 cm. The side wrap gets narrower as the spine grows. Height with wrap: 20.85 + 2 × 1.7 = 24.25 cm. So the ProBook 21x21 cover canvas including wrap is **≈ 53.85 × 24.25 cm at any page count**, which is 6360 × 2864 px at 300 dpi. The white area is centred in it. (Kept for reference only; the wrap is not exported.) **Export size (white area only): 46.7 × 20.85 cm at 50 pages** (exactly 46.68 cm with the 29.8 mm spine, i.e. 5513 × 2463 px at 300 dpi; the ruler reading 46.7 cm would be 5516). The width = 43.7 + spine(pages) cm, i.e. 2 × 20.05 panels + 2 × 1.8 hinges + spine.

## Cover export layouts (user requirement, 2026-12-16)
The export dialog offers two cover layouts, for every preset:
1. **One image**: the whole white area (back + hinges + spine + hinges + front). This is the default for the FotoPrix presets.
2. **Three images**: `cover-back`, `cover-spine` and `cover-front`, so the user can drag and drop each one wherever it belongs in the provider's editor.
   - By default the back and front images include their adjacent hinge (fold area): back = back panel + hinge, front = hinge + front panel. The spine image is the spine only. Then the three images placed side by side reproduce the one-image cover exactly.
   - Option: "panels without hinges" (back panel, spine and front panel only). Hinge content is dropped from the images and the dialog says so.
   - Elements that cross a cut line (e.g. a photo spanning the spine) are rendered as part of the full cover and then cut, so each piece shows its part. The preflight lists such elements so the user knows they will be split.
   - File names: `00a_cover-back.png`, `00b_cover-spine.png`, `00c_cover-front.png`; export.yaml records each piece's size in cm and px and its position on the full cover.
