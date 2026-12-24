# Milestone 3a: the editor, first half

Pliego now edits books in the browser and saves them by itself. This is the first half of the editor. Text editing
on the page itself, layouts, backgrounds, cliparts, masks and the image editor come in part 2 (M3b). The contract is
[editor.md](editor.md), and its §14 lists what changed while it was built.

## What the editor does

- **Saving.** A change is saved about 2 seconds after the last one, and also when you leave the book, export it or
  press Ctrl+S. The top bar shows **Saving…**, then **Saved**. If a save fails it shows **Not saved – Retry** in red
  and keeps trying. An edit is never lost without a message.
  - Saves are atomic (a temporary file, then a rename). Only the YAML lines of the edited items change.
  - Unknown keys and `x-` keys are kept. Saving an unedited book leaves every file byte for byte the same.
- **One window edits a book.** A second window or tab opens it **read-only** and offers **Edit here instead**.
- **Outside changes.** If a book file is changed outside Pliego (for example by hand), the page reloads by itself.
  If you had unsaved changes on that double page, Pliego asks which version to keep.
- **Items on the page:**
  - Select: click, Shift/Ctrl+click, or drag a rubber band.
  - Move and resize: drag the item, or one of its 8 handles. Photos keep their shape.
  - Rotate: drag the round handle (Shift = 15° steps).
  - Arrow keys nudge the selection.
  - Magenta guides snap to page edges, the fold, centres, the safe area and other items.
  - Also: z-order, lock, duplicate, delete, copy and paste (to other double pages and other books), and unlimited
    undo/redo. One drag is one undo step.
- **Properties panel:**
  - Position and size in cm, rotation, opacity, lock.
  - For text boxes: font, size, bold/italic/underline, colour, alignment and background of the whole box.
  - Double-click a text box to fix a typo. The fonts and colours of the existing words stay.
- **Photo frames:** move the photo in its frame (double-click or Enter, then drag; the wheel zooms), Zoom slider and
  %, Fill, Show the whole photo, rotate 90°, flip, and remove the photo (the frame stays).
- **Photos:**
  - Add them by dropping files from a folder onto the window, or with **Add photos**. The original bytes are stored
    unchanged in `images/`.
  - A duplicate is reported and not stored twice. HEIC is refused with a clear message (save it as JPEG first).
  - The **Photos** tab marks each photo used or unused. Drag a tile onto the page to make a new frame, or onto a frame
    to replace its photo.
- **Double pages:**
  - Add after the current one, or several at once from the page count in the bottom bar.
  - Delete (it asks first; undo brings it back).
  - Reorder by dragging in the list on the left.
  - The page count and the cover spine follow.

## User flow

1. Open a book from the start page. Editing starts at once; the status pill says **Saved**.
2. Click a photo: handles appear, and Properties shows its position, size, rotation, opacity and the Photo tools.

   ![A selected photo frame and its properties](screenshots/m3a-select-photo.png)
3. Double-click the photo (or press Enter) to move it inside its frame. Drag to pan, and use the wheel to zoom.
   Press Enter or Esc to finish.

   ![Moving the photo inside its frame](screenshots/m3a-crop-mode.png)
4. Click a text box. Change its font, size or colour in Properties, or double-click it to fix a typo.

   ![Text box properties](screenshots/m3a-text-properties.png)
   ![The plain-text edit dialog](screenshots/m3a-text-dialog.png)
5. Drag over an empty place to select several items.

   ![Rubber-band selection](screenshots/m3a-multi-select.png)
6. Click the page count in the bottom bar to add double pages. For example, add 3 to bring a 20-page Fotolibro to
   the 26 pages FotoPrix needs.

   ![The pages panel](screenshots/m3a-pages.png)
7. Click **Export for printing**. Pliego saves first, so the export is what you see.

These screenshots come from the calibration sample books only.

## Keyboard shortcuts

Every toolbar button's tooltip also shows its shortcut.

| keys | action |
|---|---|
| Ctrl+Z / Ctrl+Y (Ctrl+Shift+Z) | Undo / Redo |
| Ctrl+S | Save now |
| Ctrl+C / Ctrl+X / Ctrl+V | Copy / Cut / Paste |
| Ctrl+D | Duplicate |
| Delete, Backspace | Delete |
| Ctrl+A | Select all |
| Esc | Leave "move photo in frame" / cancel the drag / select nothing |
| Tab, Shift+Tab | Next / previous item |
| Arrow keys | Move the selected items 1 mm (Shift 10 mm, Alt 0.1 mm). With nothing selected they do nothing while editing |
| Page Up / Page Down | Previous / next double page |
| Ctrl+] / Ctrl+[ | Forward / Backward |
| Ctrl+Shift+] / Ctrl+Shift+[ | Bring to front / Send to back |
| Ctrl+Shift+L | Lock / Unlock |
| Enter, double-click | Edit text (text box) / move photo in frame (photo) |
| T / P | Add text box / Add photo frame |
| Alt while dragging | No snapping (Alt+drag inside a selected photo pans it) |
| Shift while resizing / rotating | Other shape rule / 15° steps |
| Alt+↑ / Alt+↓ in the list on the left | Move the double page earlier / later |

## What was verified

All runs used scratch copies in `<workspace>\work\editor\root\` (bookA, 2024, T01_photo, T05_text,
T17_opacity), with the embedded production build (`bin/pliego.exe --root …`). The browser was headless Edge, driven
over DevTools with real mouse and keyboard events. HTML5 drag and drop was simulated with `DragEvent` +
`DataTransfer` in the page. The books in `<workspace>\projects` were only read. The drivers are in
`<workspace>\work\editor\int\`.

**bookA (`drive_bookA.py`, 67/67 checks passed):**
- On photo e176: moved by dragging, resized from a corner (the shape is kept), rotation 4° and opacity 80 % typed in
  Properties. The rotation handle with Shift snapped to 15°; undo put it back.
- Move photo in frame: the wheel zoomed and a drag panned. Zoom 150 % typed, then flipped.
- Replaced the photo by dragging a tile from the Photos tab onto the frame. Properties showed the new file.
- Dropped a generated calibration PNG from "the computer" onto the page. It was uploaded byte for byte and placed in
  a new frame.
- Fixed the typo "AGRADA" → "AGRADEN" in the dialog; the Komika Text font was kept.
- Changed that box's size and colour, then its font (to Arial and back).
- Added a text box with T and typed text into it.
- Dragged it 0.8 mm off e428's left edge: the smart guide snapped the edges together. Shift+click selected both.
- Copied it, went to pages 3-4 and pasted it there.
- Send to back, bring to front, lock (a drag does not move it, and it stays selected), unlock, delete.
- Undo 6 steps, then redo 3. Nothing else on the spread changed.
- Added 3 double pages from the pages panel: 20 → 26 pages. The book's spine went from 11 to 12.2 mm
  (7 + 0.2 × 26).
- Reordered s02 after s03 by dragging it in the list.
- After reloading the page, s01, s02 and s03 were identical to the state before the reload. The order and the 26
  pages were kept, and the edit session came back.

**The saved YAML of bookA**, compared with the original copy:
- `book.yaml`: the order and three new entries, each with a refreshed `# pages a-b` comment.
- `s01.yaml`: only the lines of e176 (`x`, `y`, `w`, `h`, `rotation`, `opacity`, `src`, and the `baked.bbox`
  position), e428 (`text`, `size`, `color`), and the two new items.
- `s11`–`s13`: new 2-line files.
- The other 12 files are byte-identical. The `x-pha` keys are intact.

Replacing a photo resets its crop (zoom, focus and flip), as editor.md §11.5 says.

**2024 (`drive_2024.py`, 30/30 checks passed in the first run; 32/32 in the re-run after the fixes):**
- Saving every spread of 2024 (28 spreads) and of the three samples without changes left every file byte-identical.
- Worked examples 5.5, 5.6 and 5.7 produced exactly the diffs in editor.md §5:
  - 5.5 (s05 before s02): only the `book.yaml` order lines changed.
  - 5.6 (an uploaded photo dropped onto e512): one `src:` line changed.
  - 5.7: e514 "Poblenou." → "Poblenou!" changed one line. In e518, "troba..." → "troba…" changed one run line; the
    italic run was kept.
- A second browser opened read-only, with a banner and disabled tools. **Edit here instead** took the book over. The
  first window became read-only and said why; it took the book back afterwards (`drive_lock.py`, 10/10 passed).
- An outside edit of `s03.yaml` reloaded the double page by itself. An outside edit made while a nudge was still
  unsaved showed the "changed somewhere else" question; **Keep my version** saved both changes.
- With the server stopped, a nudge showed **Not saved – Retry** and stayed that way.

**Export (M4) of the edited bookA** with the FotoPrix web Fotolibro 20x15 preset:
- 26 pages; no padding warning.
- 16 files (7.2 MB) in 7–13 s.
- The check says "The spine is 1.00 cm (for 26 pages)". FotoPrix's own rule is 9.1 + 0.0347 × pages, so the spine
  went from 9.8 mm at 20 pages to 10.0 mm at 26.
- `01_s01.png` shows the edits:
  - the replaced photo, rotated, at 80 % and clipped by its frame;
  - the red, smaller "A L'BOOKA LI AGRADEN...";
  - the calibration photo and the new text.

  The editor showed the same.

**Gates:** go vet, gofmt, go test, webtest (255 passed at the time; 261 after the fixes) and the build all pass.

## Review fixes (19 Dec 2026)

Three independent reviews found problems; each was reproduced first, then fixed with a regression test where
practical (editor.md §14, "review"). What changed for the user:

- **Saving is safer.**
  - A page file that another program holds open for a moment (antivirus, cloud sync) no longer shows a false "changed
    somewhere else" question. Pliego waits briefly and tries again by itself.
  - A file with a second YAML document (`---`) is refused as a mistake; a save never cuts it short.
  - A duplicated browser tab opens read-only. Leaving a book and opening it again at once keeps the edit session.
  - When a page is reloaded because it changed elsewhere, the undo steps for that page are cleared (you are told), so
    Undo can't bring back old content.
  - A resize waiting for the "Change this item?" question is never saved before you answer.
  - Text made only of line breaks saves correctly. Pasting from a book with a missing photo pastes the rest.
  - Restoring a deleted double page without its trash copy keeps the file's comment lines.
  - Closing Pliego (Ctrl+C or the window) releases the books; the lock of a Pliego that was killed is free at once.
- **Pliego closed and started again.** Desktop mode now uses the address `127.0.0.1:47815` whenever it is free, so a
  page left open and its rescue copy belong to the next start. The status tooltip says Pliego was started again; once
  the new Pliego window is open in the same browser, the old window saves by itself (checked in `drive_2024.py`).
- **Screens and words.**
  - The projects screen no longer shows the "Drop the FotoLibro book" card all the time (a CSS name clash).
  - Move photo in frame shows a hint bar with **Done**, and draws the hidden part of the photo dimmed.
  - Two selected photo frames can be swapped with **Swap photos**; **Show in Photos** finds a frame's photo in the
    Photos tab.
  - Properties shows the Photo or Text tools first, and never scrolls sideways.
  - Problems and the page-count advice use plain words ("Only for your information: FotoLibro sold this product with
    20 to 60 pages…"); file names and codes are only in tooltips. The spine shown in the status bar explains that the
    export uses the print shop's own spine size.
  - Arrow keys only move items while editing; Page Up / Page Down change the double page.
  - Dropped photos go inside the safe area, near the drop point and over as little as possible; several photos are
    laid out as a grid. Messages appear at the top centre while editing.
  - Dates are in English; the problem badge no longer covers the resize handle.

Re-run after the fixes on fresh scratch copies: `drive_bookA.py` 67/67, `drive_2024.py` 32/32 (two new restart checks),
`drive_lock.py` 10/10, `drive_docs.py` 3/3; bookA diff: only the edited lines, 12 files byte-identical; 2024 diff:
exactly editor.md §5.5–5.7, 25 files byte-identical; export of the edited bookA: 16 files (7.2 MB) in 12 s, `01_s01.png`
shows every edit. Webtest 261 passed; the real-book Go tests (no-op, one-element edits, 122 text goldens) pass.

## Known gaps

- On-page rich-text editing, layouts, backgrounds, cliparts, masks, the image editor and Google Fonts are M3b.
- Hand-written YAML files lose their blank lines and comment alignment on their first *changed* save. Imported
  books change only the edited lines, and an unedited save is a no-op (editor.md §4.6, §15).
- **Desktop restart while editing.** A page left open saves by itself once the new Pliego window has been opened
  in the same browser (the new sign-in is shared). If port 47815 was busy, the new start uses another port and the
  old page cannot save; its rescue copy is then only offered at the old address. A server-side rescue is follow-up
  work.
- Export file names stay `NN_<sid>` after a reorder (`09_s10.png`): a user decision (export.md §10).
- Swapping photos by dragging one frame onto another is not there; use **Swap photos** with both frames selected.
- Smooth dragging (30 frames a second or more) on the busiest 2024 spread was not measured.
- Resizing snaps to guides only when the item is not rotated. Changing W/H in Properties keeps the top-left of the
  unrotated box, so the centre of a rotated item moves.
- Dragging photo files from Explorer and dragging Photos tiles were tested with simulated drag events in the page,
  not with an operating-system drag.
- A live (not baked) item keeps its imported `baked` picture. When it is resized or its photo is replaced, `baked.bbox`
  keeps the old size, as the format says (§6.4). Nothing draws it unless `render: baked`.
- The first export attempt during testing stopped at "image 3 of 14", and the browser connection closed after 30
  minutes. Three more exports of the same book finished in 7–13 s. The problem could not be reproduced.

## Start screen and new books

Added after the editor: the start screen puts **New photobook** first and the FotoLibro import second, the drop
highlight no longer gets stuck, and a new book can be created in the browser. See [start-screen.md](start-screen.md).
`web/dev/mock-api.js` has no `/api/book-formats` or `POST /api/projects`: the dialog needs the real server.

## Single first and last page, and deleting a book

- **Endpapers on or off** (editor.md §9.5): the editor's **Book settings** (top bar) turns the single first and last
  page (endpapers) on or off on an existing book through `POST …/endpapers` (revisions, session lock, files go to and
  come back from `.cache/deleted`); New photobook has the same checkbox, on by default for Hofmann and the old
  FotoLibro sizes. The Hofmann export presets now export them as single pages (export.md §5.4, §13.6): the default
  is `page`, `skip` stays an option; FotoPrix is unchanged.
- **Delete a book** (start-screen.md): a trash button on each card moves the folder to `<projects folder>/.trash`
  after a confirmation; refused while another window edits it. Nothing is erased.

## Layouts (start of M3b)

The drawer's **Layouts** tab and **Save as layout…** are described in [layouts.md](layouts.md): a layout is the
structure (frames and text boxes as fractions of the page, styles, placeholder text) of a page, double page or cover,
kept in the user library (`--library` / `PLIEGO_LIBRARY`, default `%AppData%\pliego\library`) and applied with one undo
step, refilling the photos already on the page. 14 starter layouts are built in. Masks are not part of a layout yet.
