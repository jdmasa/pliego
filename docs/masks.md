# Masks (shaped photo frames)

A **mask** gives a photo frame a shape: rounded corners, a circle, a heart, soft edges, a stamp edge… The photo
still moves and zooms inside the frame as usual. Masks imported from FotoLibro books keep working unchanged.

## For the user

- **Masks tab** (bottom drawer): 15 built-in masks in four groups: *Corners* (rounded corners small / normal / large,
  pill), *Shapes* (circle, oval, heart, star, hexagon), *Soft* (soft edges, vignette oval) and *Edges* (scalloped,
  stamp, wavy, brush). The previews take the shape of the selected frame.
- Select one or more photo frames and **click a mask**, or **drag a mask onto a frame**. **No mask** takes it off.
  Each click or drop is **one undo step** (Ctrl+Z). Empty frames can have a mask too (the placeholder shows the shape).
- **Properties** (right panel, photo frame): the *Mask* row shows the current mask with **Change…** (opens the Masks
  tab) and **Remove**.
- **Moving the photo inside the shape:** double-click the frame (crop mode) or Alt+drag, and the zoom slider, as
  for any frame.
- **Border:** a frame with a mask has no border (format rule, problem `border_with_mask`). When you put a mask on a
  frame that has a border, Pliego says so, and the Properties row shows a note; the border comes back when the mask
  is removed. The **shadow** follows the shape.
- **Layouts:** "Save as layout…" keeps the built-in masks (see below).
- **Export:** the export is drawn by the same renderer, so masked photos print exactly as shown.

A circle, heart, star and hexagon keep their proportions and sit in the middle of the frame; the other masks fill the
frame. Masks are drawn for the frame's shape.

**Resizing:** when a frame with a built-in mask or frame changes shape (a resize handle, or W/H in Properties), Pliego
draws the files for the new shape (`reshaped()` in `web/js/editor/reshape.js`), stores them, and puts them on the
photo. Until they are stored (a moment) the old file is shown stretched. The redraw joins the resize's undo step, so
one Ctrl+Z undoes both. A uniform scale keeps the same files (they are named by aspect ratio). Imported FotoLibro
masks and overlays are never redrawn; they stretch with the frame, like every mask in the format.

## How masks are stored (format §5.2, ADR-026)

The format stores a mask as an **image file in the book, stretched to the frame** (`mask: assets/masks/…`, white =
visible; a file with transparency uses its alpha). There is no vector mask or photo corner radius in the format, and
none was added: built-in masks are image files like imported ones, so any reader of the format draws them.

- A built-in mask is drawn in the browser (`web/js/editor/masks.js`) at the frame's aspect ratio, longest side
  **1024 px**, the other side rounded to 8 px, white shape on black.
- It is sent to `POST /api/projects/{pid}/masks?name=pliego-<id>-<W>x<H>.png`; the server decodes it and stores an
  **8-bit greyscale PNG** at `assets/masks/pliego-<id>-<W>x<H>.png` (re-encoded from the pixels: only plain grey
  images are ever written).
- **Stable names and dedupe:** the same mask at the same frame shape always gives the same file name. A name that is
  already in the book is reused and never overwritten, so the path the editor computes is the path in the YAML, and
  frames of the same shape share one file (bookA: a heart on two 4:3 frames → one `pliego-heart-1024x768.png`, ~10 KB).
- The file is stored **before** the change is made, so the change and its undo never point at a missing file. Undo
  does not delete the file (like photos, unused files stay in the book).
- Ids are part of file names and layouts: an id always draws the same shape; a changed design gets a new id.

Imported FotoLibro masks (`assets/masks/Mascara07H.tif`, the original stream byte for byte) are not touched; the
Properties panel shows their file name. FotoLibro's own mask library cannot be offered: only its thumbnails are on
the computer (library-format §2.3/§5).

### API

`POST /api/projects/{pid}/masks?name=<name>` with the PNG bytes as the body. Needs the edit session, the
`X-Pliego-Request` header and a same-origin `Origin`, like every write.

| answer | when |
|---|---|
| `201 {path, created: true}` | stored |
| `200 {path, created: false}` | a file with that name is already in the book (kept as it is) |
| `400 bad_request` | the name is not `pliego-<id>-<W>x<H>.png` (lower-case id, 16 to 2048 px a side, at most 80 characters); never a path |
| `413 too_large` | more than 4 MB |
| `422 damaged` | not a PNG, or its size differs from the name |
| `423 locked` | no edit session |

Code: `internal/edit/masks.go` (tests `masks_test.go`: storing, grey output, alpha masks, reuse without overwrite,
name traversal, limits, session), `internal/server/edit.go`.

## Layouts

A layout keeps a built-in mask by id: `mask: builtin:heart` (and `mask_invert: true` when set) on the photo item
(`internal/library` validates `builtin:<id>`). When the layout is applied, the mask is drawn for the new frame's shape,
stored in the book, then the layout goes on the page (one undo step). An unknown id is ignored.

A mask that is a file of the book (an imported FotoLibro mask) is **not** kept: a layout never refers to a file of a
book, and copying those files into the user library is not done (see [layouts.md](layouts.md)).

## Code

| file | what |
|---|---|
| `web/js/editor/masks.js` | the catalogue, file names, drawing (previews and mask images), `maskChange` (one undo step) |
| `web/js/editor/drawer-masks.js` | the Masks tab, drag and drop onto frames, `applyMask`, `ensureMasks`, the Properties row |
| `web/js/render/renderer.js` | unchanged mask drawing; an empty masked frame shows its placeholder in the mask's shape |
| `web/js/editor/layouts.js`, `drawer-layouts.js` | layouts keep `builtin:<id>` and store the file before applying |
| `web/test/masks-test.js` | names, previews of every shape, apply / remove / undo, layouts, a masked render |

## Polaroid frames

The **Frames** group at the top of the **Masks and frames** tab puts a print-like card around a photo:

| id | look |
|---|---|
| `polaroid` | white card, even sides and top, wide bottom (5.5 % / 20 % of the frame's shorter side) |
| `polaroid-cream` | the same in cream |
| `polaroid-black` | the same in black |
| `instant-square` | white card, all four borders equal (7 %) |

- A frame is a photo's `overlay` (format §5.2): an RGBA PNG drawn over the photo, stretched to the box.
  - The browser draws it at the frame's aspect (longest side 2048 px).
  - It is stored with `POST /api/projects/{pid}/overlays?name=pliego-<id>-<W>x<H>.png` as
    `assets/overlays/<name>`. Like masks, the server re-encodes the pixels, reuses a file that is already
    there and never overwrites one.
- The photo fills the whole box and shows through the card's window. A thin shade along the window edge
  mimics a real print.
- Choosing a frame adds a soft shadow if the photo has none. **No frame** removes the frame, and the shadow
  too if it is still the one the frame added.
- Frames and masks combine (the mask cuts the photo, the card is drawn on top).
- An overlay from an imported FotoLibro book is replaced only when you choose a frame. **No frame** leaves it.
- Each change is one undo step. Click a frame with photo frames selected, or drag it onto a frame.
- **Layouts:** a layout keeps a built-in frame by id (`frame: builtin:polaroid-cream`); applying it redraws the
  card for the new frame's shape and stores the file before the change. Imported overlays are dropped (a layout
  never refers to a file of a book).
- **Resizing:** the card is redrawn for the new shape and the caption moves to the new strip (see "Resizing" above).
- **Code:**
  - `web/js/editor/overlays.js`: catalogue, drawing, `frameChange`;
  - `drawer-masks.js`: the tab, `applyFrame`, `ensureOverlays`;
  - `internal/edit/masks.go`: `StoreOverlay`;
  - `web/test/overlays-test.js`.

## Captions

A photo can carry a `caption` (format §5.2): text printed on its frame, typically the polaroid's wide bottom strip.

- Choosing a polaroid frame gives the photo an empty caption fitted to the card's bottom strip. The size fills
  about half the strip. The ink is dark on light cards and light on the black card.
- **Properties → Caption:** type the text (Ctrl+Enter or a click outside applies it), and choose the font
  (handwriting fonts such as Ink Free or Segoe Print are suggested; empty = the book's font), the size in pt, the
  colour and the alignment. Each change is one undo step.
- **Shrink to fit:** the chosen size is the largest size. Text that needs more lines than the strip holds, or a
  word wider than the strip, is drawn smaller (half-point steps, down to 4 pt; below that it overflows). The stored
  size does not change, so shorter text or a bigger frame brings the full size back (`fitCaption` in the renderer).
- The caption belongs to the photo: it moves, rotates and resizes with it, and the export prints it exactly as
  shown. It is drawn after the card, and the mask does not cut it.
- Choosing another frame keeps the text, font, size and alignment, moves the box to the new card's strip, and
  changes the ink only if it was still the default. **No frame** removes the caption with the card (undo brings
  it back).
- **Layouts:** a layout keeps the caption's style with its frame (`caption: {font, size, color, align}`, size
  scaled like font sizes) but never the text: applying it gives an empty caption in that style.
- **Code:**
  - `captionElement` in `web/js/render/renderer.js` turns the caption into a text element in the photo's
    space;
  - `captionFor` / `captionBox` in `web/js/editor/overlays.js`;
  - `captionSection` in `drawer-masks.js`;
  - Go: `model.Caption`, decoding in `model/spread.go`, `edit/validate.go` and `edit/compact.go`.

## Not done

- Masks on cliparts (`type: image`), inverted masks from the tab, and user mask files (a "load your own mask").
