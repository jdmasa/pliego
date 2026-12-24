# Backgrounds

Plain-colour backgrounds for double pages, single pages and the cover. Background images, gradients and patterns
come later (see §6).

## 1. The Backgrounds tab

The drawer at the bottom has a **Backgrounds** tab (`web/js/editor/drawer-backgrounds.js`):

- **Left column:** the colour of the chosen part, the **target** (Double page / Left page / Right page on a double
  page; Whole cover / Back cover / Spine / Front cover on a wrap cover; This page on endpapers), **Apply to all
  pages…**, **Use as book default…** and the book's current default colour.
- **Recent:** the last 12 colours you used, most recent first.
- **In this book:** the plain colours the book's backgrounds already use, most used first. This helps with imported
  books.
- **Palette:** 24 colours: whites and creams, greys and black, soft pastels and a few deep tones.
- **Custom colour:** a colour wheel and a hex field. The field takes `#rgb` or `#rrggbb`, with or without `#`, in
  any case. Anything else shows "Type a colour like #f4e9d8 or #fff." and changes nothing. Alpha is refused because
  backgrounds are opaque.

![The Backgrounds tab](screenshots/backgrounds-tab.png)
![A page in its own colour](screenshots/backgrounds-page-colour.png)

Clicking a swatch colours the chosen target of the current spread. You can also drag a swatch onto a page or a cover
panel. With nothing selected, the Properties panel shows the spread's background (one swatch, or one for each page or
panel when they differ). Each swatch opens the same palette, recent colours and hex field.

## 2. What is saved

The project format already had everything needed (project-format.md §5.6), so it is unchanged:

| action | file | YAML |
|---|---|---|
| colour the double page / whole cover | that spread | `background: "#dcefe2"` (omitted when it equals the book default) |
| colour one page | that spread | `background: {left: "#dcefe2", right: "#a5533a"}` |
| colour one cover panel (wrap covers) | `cover.yaml` | `background: {back: …, spine: …, front: …}` |
| apply to all pages | every spread whose colour changes | as above |
| use as book default | `book.yaml` | `defaults: {background: "#f6efdf"}` |

- A split whose parts end up in the same colour is written as one colour again.
- Spreads that already have the colour are left out of the command, so their files are not written. Untouched spreads
  of an imported book stay byte-identical (checked in the real run: only `spreads/s03.yaml` changed).
- Per-panel colours exist only on **wrap** covers. The save validation refuses a split on other covers, so the tab
  offers only "Whole cover" there.
- Items (photos, text, cliparts) never change.

## 3. The book default

`defaults.background` is the colour of every page that has no colour of its own (format §5.6), so **Use as book
default…** changes new pages **and** the existing pages that use the default. The question says how many parts of
the book are affected. Pages with their own colour keep it. Only `book.yaml` is saved. The server sends every spread
with the default already filled in, so in memory the spreads showing the old default are updated too, without being
saved (their files say nothing and keep saying nothing). See ADR-025.

## 4. Undo and saving

Every action is **one** undo step through the editor history: one spread, one page, all pages (one step for every
spread together) or the book default. Saving uses the normal autosave and write API with revisions (editor.md §4).
Undoing "Apply to all pages" writes the previous colour back into those files.

## 5. Recent colours

Recent colours are kept **per user, in this browser** (`localStorage`, key `pliego.recentColours`, up to 12) and are
shared by every book. They are not stored in the project, so books stay free of UI state. They are not stored in the
user library either, which would need a new library API. A colour counts as used when it is applied, including
through Apply to all and the book default.

## 6. Rendering, export and later work

The canvas renderer paints the background (`render/fill.js`, `paintBackground`). The editor, the thumbnails, the
preview and the print export all use that same renderer. When an export canvas is larger than the spread (the
"adapt"/fit mappings, export.md §5.6), each part reaches to the outer edge of the export canvas, so the new colour fills the bands too.
`web/test/backgrounds-test.js` checks this. A real FotoPrix export showed the two page colours in the PNG
corners and across the page.

Extension points for images, patterns and gradients:
- `withFill()`, `changesFor()` and `backgroundCommand()` in `editor/backgrounds.js` take any Fill object, not only
  colours.
- `BackgroundsTab.applyFill(fill, target)` is the entry for new sections. Add a section in `draw()` that lists
  library images and calls it, and its drag MIME next to `COLOUR_MIME`.
- The renderer already draws image, pattern and gradient fills (format §5.6).
