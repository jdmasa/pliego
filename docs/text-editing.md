# Editing text on the page

Status: implemented 2026-12-24 (editor.md §14). Replaces the plain-text dialog as the way to edit text; the dialog
stays as a fallback.

## What the user does

- **Start:** double-click a text box, press **Enter** with it selected, or click **Edit text…** in Properties. A new
  text box (**T** or **Add text box**) starts editing at once with "Your text" selected, so typing replaces it.
- **Type** where the text is, at its size and rotation, at the current zoom. The caret, mouse and keyboard selection,
  IME input, spell check and the usual keys (arrows, Home/End, Ctrl+arrows, Shift to select, Ctrl+A) work as in any
  text field.
- **Enter** starts a new paragraph. **Shift+Enter** is a line break inside the paragraph (a soft break). **Tab**
  types a tab.
- **Format** with the toolbar over the box, or the shortcuts:

  | control | does |
  |---|---|
  | Font list | font of the selection (the book's fonts first, then all fonts; a font missing on this computer shows "(missing)") |
  | Size | size in points of the selection (4–400) |
  | **B** / *I* / U, Ctrl+B / Ctrl+I / Ctrl+U | bold / italic / underline on or off |
  | Colour | 12 swatches and **Custom…** (any colour) |
  | Align buttons | left / centre / right / justified, for every paragraph the selection touches |
  | **Plain text…** | ends editing and opens the plain-text dialog |
  | **Done**, Esc, Ctrl+Enter, a click outside | ends editing |

  With text selected, a change applies to the selection (runs are split at its ends). With only a caret it applies
  to the next text typed there; moving the caret forgets it.
- **Undo:** while editing, Ctrl+Z / Ctrl+Y undo and redo inside the text. When editing ends, the whole edit is **one
  undo step** of the book ("Undo Edit text"; for a new box "Undo Add text box", which removes the box). A new box
  left empty gets "Your text" back.
- **Copy / Cut / Paste:** copies plain text (and bold/italic for a paste back into Pliego). Pasting from anywhere
  keeps only the characters, the paragraphs and bold/italic; the pasted text takes the font, size and colour of the
  place it lands.
- Properties still changes the whole box (font, size, styles, colour, alignment, background) when not editing.

## How it works

- **Overlay over the canvas** (`web/js/editor/text-edit.js`). A `contenteditable` element is placed in the canvas'
  scrolling area at the box's position, size, padding, vertical alignment and rotation (CSS `rotate`, same centre as
  the renderer), and follows zoom and scrolling. It mirrors the model: one `<div>` per paragraph (alignment, indents,
  space before/after), one `<span>` per run with the run's registered font face (`pf-<id>`, so the same glyphs as
  the canvas), size, colour, underline/strike, letter spacing and highlight; line height from the same font metrics
  as format §9.6. Soft breaks are `\n` in `white-space: pre-wrap`.
- **The canvas leaves the box's text out while it is edited** (`render/text.js` `setEditingText`, checked in
  `renderer.js`), so the user sees one text, not two; the box's background and border stay. When editing ends, the
  canvas renderer draws the result: what the canvas shows is what is exported (ADR-009). Line breaks in the overlay
  come from the browser and match the canvas closely but not always exactly (the canvas follows WPTools' rules);
  the canvas is the reference.
- **The model is the truth** (`web/js/editor/text-model.js`, pure functions, tested). `beforeinput` is cancelled
  and applied to the paragraphs (insert, delete using the browser's target range, paragraph break, soft break),
  then the overlay is rebuilt from the model and the caret put back (`text-edit-dom.js` maps DOM positions ↔ model
  offsets). Only IME composition changes the DOM directly; it is read back (`readDom`) when it ends. Formatting
  splits runs at the selection ends and merges neighbouring runs with the same style.
- **Imported text is kept**: paragraphs and runs that are not touched keep their object identity, an edited run
  keeps every key it had (Komika Text, letter spacing, unknown `x-` keys), paragraphs keep `indent`, `list`, spacing.
  A session that changes nothing gives back the very same paragraphs, so nothing is saved. When editing ends, a
  changed paragraph takes the style of most of its characters as its `style`, so the writer (editor.md §4.5.1)
  writes only the runs that differ and uses the simple form when there is no formatting left.
- **Saving:** one `ElementsChange` when editing ends; the normal autosave writes only that spread, and the text
  compaction writes only that box's lines.
- **Fonts:** choosing a family not used by the book loads its faces first (`Editor.ensureFamily`); a family that is
  missing on this computer is listed with "(missing)" and appears in Problems / Fonts like any missing font.

## Limits

- Lists (`list: bullet/number`) are kept but their markers are not shown in the overlay (the canvas shows them).
- Letter spacing in the overlay is also added after the last character of a line.
- Strike-through and highlight are kept and shown but have no toolbar button (Properties does not have them either).
