# Layouts (milestone 3b: the Layouts tab)

A **layout** is the structure of a page without its content: where the photo frames and text boxes are, how big
they are and how they look. Save one from any page of a book, then put it on another page, in this or another book
(even one with another page size). Pliego also ships a set of starter layouts.

## For the user

- **Save as layout…** (edit toolbar, or the button in the Layouts tab). Name it and choose what to save: *this double
  page*, *left page only*, *right page only* (double pages); *the cover (front panel)*; *this page* (single pages). Each
  choice says how many photo frames and text boxes it holds. A layout needs at least one.
- **Layouts tab** (bottom drawer, next to Photos): the layouts that fit the current spread, in groups *Double page*,
  *Single page* and *Cover*. Click a layout, or drag it onto the page, to use it. A single page layout goes on the
  page in the middle of the view (click) or under the mouse (drag).
- If the page already has frames or text, Pliego asks **Replace the empty frames and text on this page?**. Photos that
  were in frames move into the new frames; text you typed is not kept. The whole change is **one undo step** (Ctrl+Z).
- Your own layouts have a **⋯** button (or right-click): **Rename…** and **Delete…**. The starter layouts cannot be changed.

## What a layout keeps

| kept | not kept |
|---|---|
| photo frames and text boxes: position, size, rotation, order (z), opacity, locked | photos (`src`), crop, adjustments |
| border, shadow, photo `fit` and `fill` colour, **built-in masks** and **built-in frames** (polaroids, by id, see below) with the caption's style | the original text (a text box gets the placeholder “Your text”; a caption starts empty) |
| text style: font, size, colour, bold / italic / underline / strike, highlight, letter spacing, alignment, vertical alignment, line height, padding, box background | cliparts (`image`), shapes, the page background, hidden items |
| | **masks and overlays that are files of the book** (imported from FotoLibro): a layout never references a file of a book, so they are dropped (those frames become plain rectangles). Copying such files into the library is not done |

Only photo frames and text boxes inside the saved area are looked at (an item belongs to the area that holds its
centre; the bleed counts as inside). Element names, ids and `x-` keys are not saved.

## File format

One YAML file per layout, `<library>/layouts/<name>.yaml`:

```yaml
name: BookA page
kind: double              # double | single | cover
designed_for: {width: 402, height: 147}   # mm of the saved area
items:                    # first = bottom
  - type: photo
    x: 0.0383             # fractions of the area: left, top, width, height (0..1; bleed is a little outside)
    "y": 0.1041
    w: 0.3801
    h: 0.7796
    fit: fill
  - type: text
    x: 0.5649
    "y": 0.3721
    w: 0.3851
    h: 0.2333
    text: {placeholder: Your text, font: Komika Text, size: 48, color: "#000000ff", bold: true, align: left, valign: top, padding: [6, 6, 6, 6]}
```

Optional item keys: `rotation` (deg), `opacity`, `locked`, `border {width, color}` (mm), `shadow {x, y, blur, color}` (mm),
photo `fill`, photo `mask: builtin:<id>` and `mask_invert` (a built-in mask, [masks.md](masks.md)), photo
`frame: builtin:<id>` (a built-in frame) with `caption: {font, size, color, align}` (size in pt for `designed_for`; no
text; dropped without a frame); text `italic underline strike highlight letter_spacing line_height background`; an empty `font` means the
book's default font. Limits: name 60 characters, 40 items, 64 KB, 500 layouts, colours `#rrggbb[aa]`, fractions −0.5…1.5.

`kind` says what the area is: **double** = the whole trim of a double page, **single** = one page (a page of a double
page, or an endpaper), **cover** = the front cover (the front panel of a wrap cover; the whole piece of a one-piece cover).
The back cover and spine are not part of a cover layout because the spine width depends on the page count.

## How applying works

`web/js/editor/layouts.js` (pure, tested in `web/test/layouts-test.js`):

1. The target area is chosen from the layout kind and the spread (`applyArea`). A layout whose kind does not fit the
   spread (a double page layout on a cover) is not offered.
2. **Position**: `x = area.x + fx · area.width`, same for y, w, h. The aspect ratio of the target may differ from the
   source; the frames follow the area proportionally (they may get a different shape, never leave the area).
   Border width, shadow values, padding and font sizes are multiplied by `area.height / designed_for.height`.
3. **Replaced**: the photo frames and text boxes whose centre is in the area, except locked ones. Cliparts, shapes, other
   pages and locked items stay. The new items are added on top, with new ids (`eN`).
4. **Refill**: the photos of the replaced frames are collected in reading order, the new frames are sorted in reading
   order, and the *n*-th photo goes into the *n*-th frame (crop starts again). Reading order = rows from the top (tops within
   10 % of the page height are one row), then left to right. Photos without a frame stay in the book and show as *unused* in
   the Photos tab (a message says how many). Frames without a photo stay empty.
4b. **Masks**: a `builtin:<id>` mask becomes `assets/masks/pliego-<id>-<W>x<H>.png` for the new frame's shape; the
   files are stored in the book (`POST …/masks`) before the change is made. Unknown ids are ignored.
4c. **Frames**: a `builtin:<id>` frame becomes `assets/overlays/pliego-<id>-<W>x<H>.png` for the new shape (stored with
   `POST …/overlays` first), with an empty caption on the card's strip in the saved style. Unknown ids are ignored.
5. The result is one `ElementsChange` (`diffChange`), so Undo restores everything.

On a wrap cover the new items get `on: front` (the editor's usual re-anchoring).

## Where the files live

- **User library**: `os.UserConfigDir()/pliego/library/` (on Windows `%AppData%\pliego\library\`), `layouts/*.yaml`.
  Change it with `pliego --library DIR` or the environment variable `PLIEGO_LIBRARY` (the flag wins). Tests and
  scratch runs must always point it somewhere else.
- A deleted layout goes to `layouts/.trash/`.
- **Starter layouts** are built into the program (`internal/library/starter.go`: 6 double page, 6 single page, 2 cover
  layouts; ids `starter:…`). They are read-only and listed after your own layouts (yours come first in each group, by name).
- **Server mode**: the library belongs to the Pliego process (one folder per server user account's config dir, or the one
  given with `--library`); everybody using that server shares it, like they share the projects root.
- **Thumbnails** are not stored: the tab draws them in the browser (SVG) from the fractions.

## API

All under `/api/library/layouts` (cookie or bearer token like the rest; writes also need the `X-Pliego-Request` header and a
same-origin `Origin`, as for the other write endpoints).

| request | answer |
|---|---|
| `GET /api/library/layouts` | `{layouts: [...user, ...starters], unreadable: [file names], limits}` |
| `POST /api/library/layouts` layout JSON (`name, kind, designed_for, items`) | `201` the stored layout (`id` = the file name without `.yaml`). `422 invalid` (with `field`), `409 name_taken` (names are unique, case-insensitive, also against the starters), `409 full`, `413` |
| `PATCH /api/library/layouts/{id}` `{name}` | `200` the layout; same errors; `403 read_only` for a starter |
| `DELETE /api/library/layouts/{id}` | `200 {id}`; `403 read_only` for a starter; `404` |

The server makes the file name from the layout name (letters, digits, `-`, `_`; no dots, separators or Windows reserved
names) and never overwrites a file; a name that gives an existing file name gets `-2`, `-3`, …. The id is checked with the
same rules on read, so `..` and separators never reach the file system. Code: `internal/library` (tests: round trip, name
sanitising, traversal, validation, collisions, limits, unreadable files) and `internal/server/library.go`.

## Known gaps

- Masks and overlays that are files of the book are dropped (see above); built-in masks and frames are kept.
- The Cliparts tab is still “coming later”.
- There is no mock for `/api/library/…` in `web/dev/mock-api.js`: with `?mock` the Layouts tab shows an error message.
- Layout names cannot be duplicated; there is no folder structure or export/import of layouts besides copying the YAML files.
