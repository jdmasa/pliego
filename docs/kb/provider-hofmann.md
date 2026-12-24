# Provider: Hofmann (web editor) — estimated from screenshots

**Status (2026-12-19):** implemented as Pliego export presets `hofmann-cuadrado-21x21` and `hofmann-apaisado-20x15` (app/docs/export.md §3.3–3.4), marked as estimated in the dialog. Sizes still unconfirmed (see Open questions).

Products, both hardcover (tapa dura), 24–160 pages:
- **Álbum de Fotos Cuadrado Grande 21 x 21 cm** (price shown at 160 pages: 185,23 €)
- **Álbum Apaisado Mediano 20 x 15 cm** (price shown at 160 pages: 163,27 €)

Source: 8 screenshots of the Hofmann web editor (user, 2026-12-19): cover and inner double page, at 24 and 160 pages, for both products. **The editor shows no rulers.** The sizes below are derived from pixel ratios and are consistent across all 8 screenshots, but they are estimates (about ±1 mm) until a test order or a Hofmann spec confirms them. The user drags the exported images into Hofmann's editor, so the **aspect ratio** matters most; the screenshots give it to about ±0.3 %.

## Model (both products)

- **Bleed b ≈ 4.5 mm on every side.** In the editor the dotted outer line is the canvas edge and the dashed line about 4.5 mm inside it is the cut line.
- **Inner double page** = (2 × page width + 2b) × (page height + 2b). It is the same at 24 and 160 pages. There is no separate gutter band; the editor only shades the fold. Page 1 and the last page face the covers (single pages), then double pages 2/3, 4/5, …
- **Cover** = one canvas: back (Contraportada, left) + spine + front (Anteportada, right), each panel = page width + b, height = page height + 2b. **No hinge strips** (unlike FotoPrix).
- **Spine** (the same for both products at the same page count): ≈ 0.71 cm at 24 pages, ≈ 1.92 cm at 160 pages → **spine ≈ 0.50 + 0.0089 × pages cm**.
- A barcode sits at the bottom right of the back cover (about 2.5 × 1 cm, about 1.5 cm above the bottom cut, near the spine). Keep that zone free. The spine has a vertical text placeholder.

## Sizes at 300 dpi

| Product | Inner double page | Cover at 24 pages | Cover at 160 pages |
|---|---|---|---|
| 21x21 | 42.9 × 21.9 cm (5067 × 2587 px) | 43.61 × 21.9 cm (5151 × 2587 px) | 44.82 × 21.9 cm (5294 × 2587 px) |
| 20x15 | 40.9 × 15.9 cm (4831 × 1878 px) | 41.61 × 15.9 cm (4915 × 1878 px) | 42.82 × 15.9 cm (5057 × 1878 px) |

## Measurements (screen px)

| Screenshot | Canvas w × h | Ratio | Notes |
|---|---|---|---|
| 21x21 inner, 24 p | 1214 × 619 | 1.961 | dashed cut line ≈ 13 px inside |
| 21x21 inner, 160 p | 1213 × 619 | 1.960 | |
| 20x15 inner, 24 p | 1497 × 582 | 2.572 | dashed line ≈ 16–17 px inside |
| 20x15 inner, 160 p | 1496 × 582 | 2.570 | |
| 21x21 cover, 24 p | 1230 × 617 | spine 20, panels 605 / 605 | |
| 21x21 cover, 160 p | 1265 × 618 | spine 54, panels 605 / 606 | |
| 20x15 cover, 24 p | 1497 × 574 | spine 26, panels 735 / 736 | different zoom |
| 20x15 cover, 160 p | 1497 × 559 | spine 68, panels 714 / 715 | different zoom |

Derivation: (40 + 2b)/(15 + 2b) = 2.572 gives b = 0.45 cm; (42 + 2b)/(21 + 2b) = 1.961 gives b = 0.43 cm. The dashed-line insets (13 px at 28.3 px/cm; 16.5 px at 36.6 px/cm) also give 0.45 cm. Cover panels at those scales are 21.0 + b and 20.0 + b. The spine-to-height ratios of both products differ by the same factor (1.39) at both page counts, so the spine is common to both.

## Fit with the user's books

- 2023, 2024 (ProBook 19x19, 50 pages) → Hofmann 21x21: square to square; inner aspect 1.96 vs the old 1.97 spread → near-uniform scaling.
- bookA, BookB, BookC (FotoLibro Plus 20x15, 20 pages) → Hofmann 20x15: old spread with bleed 40.8 × 15.3 (2.667) vs 40.9 × 15.9 (2.572), about 3.6 % taller → "adapt" mode. Minimum 24 pages, so 4 more pages are needed (FotoPrix needs 6).

## Open questions

- Confirm the sizes (a test order, or a Hofmann spec sheet).
- Accepted upload formats ("Subir fotos").
- Whether Hofmann keeps a safety margin inside the cut line (none is drawn).
