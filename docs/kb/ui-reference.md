# FotoLibro UI Reference (from screenshots, 2026-12-13)

Screenshots: [screenshots/](screenshots/). All taken with `bookA.PhA` open.

## 1. Main window anatomy (`main.png`)

```
┌──────────────────────────────────────────────────────────────────────────────┐
│ Title: "<Product name>, <Cover type> - <file path>"                          │
│ Menu: Archivo · Editar · Ver · Opciones · Ayuda                              │
│ Toolbar: New · Open · Save · Save-as/Export · Fit · Zoom− [slider] Zoom+ ·   │
│          (disabled) · Undo · Redo · Full-screen preview                      │
├──────────┬───────────────────────────────────────────────────────────────────┤
│NAVEGACIÓN│ [IMAGEN tool palette]                                             │
│ Tapas    │ [CAPAS palette]          ┌───────────── spread ─────────────┐    │
│ G.Delant.│  (floating, dockable)    │  left page   ┆   right page      │    │
│ Pág 1-2  │                          │              ┆ (dashed = fold)   │    │
│ Pág 3-4  │                          └──────────────────────────────────┘    │
│ ...      │                                                                   │
│ DESPLAZAR│                                                                   │
├──────────┴───────────────────────────────────────────────────────────────────┤
│ Nº PÁGINAS [20▾]  |◀ ◀ [1-2] ▶ ▶|  PAGINACIÓN [Ninguna▾]  ORIENTACIÓN [Horiz.▾] 🗑│
│ ☰  [+ Imágenes]  Plantillas  Fondos  Cliparts  Máscaras   (bottom drawer tabs)│
└──────────────────────────────────────────────────────────────────────────────┘
```

- **Left sidebar "Navegación"**: one thumbnail per **spread**, in order: `Tapas` (full cover spread: back + spine + front), `G.Delantera` (front endpaper/guard), `Página 1-2`, `Página 3-4`, … Current spread highlighted red. "Desplazar" ▲▼ scrolls.
- **Canvas**: a single spread at a time, with a dashed vertical line at the fold. The whole canvas is the work area, with a drop shadow around the spread.
- **Status bar**: page count dropdown (20), spread navigation (first/prev/[current]/next/last), **Paginación** (page numbering style: "Ninguna" = none), **Orientación** (Horizontal), trash (delete page/spread).
- **Bottom drawer** (tabs open a resource browser, see §4).

## 2. Floating palettes

**IMAGEN** (applies to the selected photo frame):

| Row | Tools (left→right, best guess from icons) |
|---|---|
| 1 | Select (arrow) · Pan photo inside frame (hand) · Help |
| 2 | Rotate left · Rotate right · Reset rotation |
| 3 | Background colour/fill · Colour effects · Open image editor (see §3) |
| 4 | Zoom in (inside frame) · Zoom out · Reset zoom |
| 5 | Fit photo to frame · Fill frame with photo |

**CAPAS** (layers / elements):
- Move · Delete
- Add **clipart** (star) · Add **text** (A) · Add **mask** (heart)
- `rotación` dial (numeric, 0 = none)
- `opacidad` dial (**0–255**, so opacity is stored as a byte)

Selected element: dashed bounding box with 8 resize handles plus a centre handle (`main-with-text-selected.png`). A small red dot appears beside the selected item on the left page; its purpose is unclear (possibly a low-resolution warning or an anchor).

## 3. Dialogs

### Editar Imagen (`selected-image-editor.png`)
Opened from the IMAGEN palette. Full-screen preview on the left, accordion of sections on the right:
- **Corrección de color**: presets Blanco/negro, Negativo, Sepia; sliders cyan↔rojo, magenta↔verde, amarillo↔azul, brillo, contraste, saturación (all centred at 0)
- **Añadir borde**
- **Girar/Voltear** (rotate/flip)
- **Encuadre** (crop)
- **Corrección ojos rojos** (red-eye)
- **Filtros/Efectos**
- Buttons: Restaurar (reset), Aceptar, Cancelar

> Open question for the importer: are these adjustments stored as **parameters** (non-destructive) or **baked into the stored pixels**? → add a test project (adjust brightness only, then diff).

### Edición de Texto (`text-editor-when-double-clicking.png`)
Opened by double-clicking a text box. A WPTools rich-text editor:
- Font family dropdown (shows **Komika Text**), size (48), colour, **B I U S**, a highlighted "N" toggle (probably "normal"/reset), bullets, numbering, indent ±, cut/copy/paste, **align left/centre/right/justify**
- Horizontal ruler in cm (0–17) and a vertical ruler; the text box is edited at its real size
- Colour picker (rainbow swatch) on the left
- Cancelar / Aceptar

This matches the `<!WPTools_Format>` markup found in the files: rich text with per-run font, size and colour, and paragraph alignment.

## 4. Bottom drawer resource browsers

All share one pattern: **category list on the left**, **thumbnail grid** on the right, **thumbnail-size slider** bottom-left, and a small blue ⬇ marker on each item (probably "not yet downloaded / download on use", which matters for whether full-size assets exist locally).

| Tab | Categories seen | Notes |
|---|---|---|
| **Plantillas** (layouts) | Por nº de fotos · De una página · De dos páginas · **Todas** · Libre | Layout thumbnails show red slots = photo frames. Single-page and double-page layouts |
| **Fondos** (backgrounds) | Tapas · Colores · Degradados · Texturas · Dibujos · Motivos · Libres | Textured/patterned backgrounds |
| **Cliparts** | Predeterminados · Bocadillos · Carnaval · Navidad · San Valentín · Comunión · Animales · Flores · Corazones · … | Transparent PNG-like stickers |
| **Máscaras** | Predeterminados · Horizontales · Verticales · Aniversario · Carnaval · Comunión · San Valentín · Animales · … | Soft-edge vignettes, ovals, torn edges: alpha masks applied to photos |

## 5. Full-screen preview (`full-screen-preview-with-nav-buttons.png`)
"Vista previa": shows one spread at a time with no chrome; bottom bar has first/prev, `PÁGINA [Tapas]`, next/last, and a zoom slider.

## 6. Ground truth from `bookA.PhA` (use to validate the importer)

| Item | Value |
|---|---|
| Product | **Fotolibro Plus 20x15, Tapa Acolchada** (padded cover), landscape |
| Pages | 20 (spreads: Tapas, G.Delantera, Página 1-2 … 19-20, probably plus a back endpaper) |
| Paginación | Ninguna |
| Cover (`Tapas`) | Front: text "SUMMER HOLIDAYS" (Komika-style font). **Spine**: same text rotated 90° and a "66" candles clipart. Back: FotoPrix barcode "2579050036" (provider artefact, do not import) |
| Página 1-2 | Left: illustrated portrait photo (bottom part cropped by the page edge?), rotation 0, opacity 255. Right: text box "A L'BOOKA LI AGRADA..." in **Komika Text 48 pt, bold**, black, left-aligned |
| Página 15-16 | Orange "Felicitats" banner image (matches `fotos_bookA\08_beach.jpg`) |

Source images for this book are in `<FotoLibro projects>\fotos_bookA\` (JPG + XCF), useful to check whether the .PhA embeds originals or resized copies.

## 7. Implications for the new editor

Keep (it worked well):
- Spread-at-a-time canvas with a visible fold, a spread thumbnail strip on the left, and cover/endpapers as first-class spreads
- A bottom drawer with category + thumbnail browsers for Layouts / Backgrounds / Cliparts / Masks, plus a user "Images" tab
- Contextual palettes: frame tools (pan/zoom/fit/fill/rotate inside frame) and element tools (rotation, opacity)
- An inline rich-text editor with the real font, size, colour, B/I/U, alignment
- A non-destructive image editor (colour correction, B/W/sepia, crop, flip, border)
- Full-screen preview

Improve:
- Rotation and opacity as numeric inputs plus sliders (the dial controls are hard to use precisely)
- Text editing directly on the canvas instead of in a modal dialog
- Snapping/alignment guides, bleed and safe-area overlay, low-resolution warnings with a clear explanation
- Drag and drop from the OS file manager; multi-select; copy/paste between spreads
- No provider artefacts (barcode, logo, order cart)
