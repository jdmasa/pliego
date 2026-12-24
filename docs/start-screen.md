# Start screen and "New photobook"

The start screen is about the editor: **New photobook** is the main (blue) button, every book is a card that opens
in the editor (the card's **Export** button stays), and **Import from FotoLibro (.PhA)…** is a small secondary
button. With no books, the empty state offers **New photobook** first and the import as a text link.

## Drop highlight

Dragging a file over the window shows the "Drop the FotoLibro book" overlay, and only then. `web/js/ui/drag-watch.js`
has a small state machine (`DragState`): files only; enter/leave depth; cleared by `drop`, `dragend`, Escape, window
blur, a leave outside the window, and by 1 s without a `dragover` (browsers do not always send `dragleave`). Tested in
`web/test/start-test.js`.

## New photobook

Dialog (`web/js/ui/new-book.js`): title, size, number of pages (`GET /api/book-formats`, `POST /api/projects`;
Go: `internal/newbook`, `internal/server/newbook.go`). Works in desktop and server mode.

- **Sizes.** Provider products come from `internal/export/presets.yaml` (target `product`): FotoPrix Fotolibro 20x15
  and ProBook 21x21, Hofmann Cuadrado Grande 21x21 and Apaisado Mediano 20x15. The page size is chosen so the export
  preset maps 1:1 (scale mode, k = 1, nothing cut); `product.name` makes Export suggest that preset. Also the old
  FotoLibro sizes (Plus 20x15, ProBook 19x19, as the importer writes them) and **Custom size** (width × height in
  cm, 5–60; bleed 3 mm, a cover 6 mm larger, no endpapers).
- **Pages.** Even, within the product's min/max/step; the default is the minimum (custom: 20).
- **Result.** A new folder under the projects root named from the title (same rule as the importer; a taken name
  gets `-2`, `-3`, …; nothing is overwritten) with `book.yaml` (white background), a cover and endpapers when the
  format has them, and blank double pages. `book.yaml` is written last; the folder is removed if anything fails, and
  the new book must pass the same check as `pliego check`. The editor then opens on it.
- **Security.** `POST` needs `X-Pliego-Request` and a same-origin `Origin`; the title is 1–120 characters without
  control characters; the folder name is checked to stay inside the root.
- **Endpapers.** A checkbox "First and last page are single pages (endpapers)", set to what the chosen size uses
  (on for the old FotoLibro sizes and Hofmann, off for FotoPrix and Custom), with the hint "Hofmann and FotoLibro
  use a single page after the cover and before the back cover." The request carries `endpapers` (true/false; left
  out = the format's default). For Hofmann the page count is the shop's: 24 pages = 1 + 11 double pages + 1, so with
  the checkbox on the book has 22 inner pages (the product's page range is then left out of `book.yaml`, because the
  model counts only the double pages). The same switch works later on an existing book: editor.md §9.5.

## Delete a book

Each card has a small trash button (top left; shown on hover and on keyboard focus, always on touch screens).
It opens "Delete “<title>”?" with Cancel / Delete: *The book is moved to the Pliego trash folder, your photos stay
in it. You can get it back from <projects folder>\.trash.* (Server mode does not show the path.) After it, a message
says “<title>” was moved to the Pliego trash, and the list is drawn again. Code: `web/js/ui/delete-book.js`,
`DELETE /api/projects/{pid}`, `edit.Manager.DeleteProject`, `internal/server/edit.go`.

- **Nothing is erased.** The folder is moved to `<projects folder>/.trash/<name>-<yyyymmdd-hhmmss>` (`-2`, `-3` if
  that name exists). The book list ignores `.trash` (folder names starting with a dot are never projects).
- **Safe.** The name must be a direct child folder of the projects root with a `book.yaml` (no `..`, no path
  separators, no links to elsewhere); the root and `.trash` itself are refused. A book that another window is
  editing (a live session or lock) is refused with "This book is open in another window", unless the request names
  that same session; that session ends only once the move worked (a failed move keeps the editor's lock), and
  every open window of the book gets `book-deleted` (editor.md §6.4) and goes back to the start screen. A folder
  without `book.yaml` is "not found" and stays. A very long folder name is cut to 200 characters in the trash name.
  In server mode a failed move answers without the server's paths.
  `POST`-style protection as the other writes: `X-Pliego-Request` and a same-origin `Origin`. Works in server mode too.
- **Getting a book back.** Close Pliego (or leave the book list), then move the folder out of `.trash` into the
  projects folder and rename it to the book's name (drop the `-<date>-<time>` ending); it shows up again at the next
  reload. There is no "Restore" button and no list of the trash yet.
