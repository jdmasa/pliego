# Fonts

How Pliego finds the fonts a book uses, and how a missing font is downloaded.

## Where fonts come from

For each family a book uses, Pliego looks in this order (architecture §5.1, `internal/fonts`):

1. the book's own `fonts/` folder;
2. the fonts installed on this computer (and FotoPrix's font folder);
3. a metric-compatible substitute (Arial → Liberation Sans, …);
4. Pliego's standard font (the embedded Go fonts).

A family found only in steps 3–4 is **missing**: the Fonts tab marks it, the Problems tab and the export check
warn (`missing_font`), and its text is drawn with the stand-in font.

Fonts installed on this computer are copied into `fonts/` when the book is saved, except the core Windows fonts
(`internal/edit/fonts.go`), so the book looks the same on another computer.

## Downloading a missing font (Google Fonts, then Font Squirrel)

In the editor, **Fonts tab → Download the font** next to a missing family. Pliego looks on Google Fonts first,
then on Font Squirrel.

- `POST /api/projects/{pid}/fonts/fetch {family}` → `201 {family, files, added, source}`
  (`internal/server/fontfetch.go`). It needs the book's edit session; a request without it is refused before
  anything is downloaded.
- **Font Squirrel** is asked when Google does not have the family (or cannot be reached)
  (`internal/fonts/squirrel.go`). It lists only fonts that are free for commercial use and has a public API:
  `GET https://www.fontsquirrel.com/api/familyinfo/<family-urlname>` (an empty list = unknown family), then
  `GET https://www.fontsquirrel.com/fonts/download/<family-urlname>`, a ZIP (at most 32 MB).
  - Only `.ttf`/`.otf` files are taken from the ZIP, never its paths; each must parse as a font of the family.
  - A download can bundle related families (*Komika Text* comes with *Komika Text Tight* and others): only the
    files of exactly the asked family are kept, or, when there are none, those whose family starts with its name.
  - Files are named `<Family-Name>-<Style>.<ext>` from Font Squirrel's style names.
  - The `LICENSES.md` row says "Font Squirrel, https://www.fontsquirrel.com/fonts/… (free for commercial use, see
    https://www.fontsquirrel.com/license/…)".
  - This brings back FotoLibro's *Komika* fonts (Komika Text: regular, italic, bold, bold italic).
- **dafont.com is not used:** it has no API (the site declined app integration), and many of its fonts are free for
  personal use only, so each licence would need checking.

### Google Fonts details
- The server asks `https://fonts.googleapis.com/css2?family=<Family>:ital,wght@0,400;0,700;1,400;1,700` with a
  non-browser User-Agent (`Pliego/<version>`), so Google answers with TrueType URLs. A family without some of those
  styles answers 400, so fewer are asked (`:wght@400;700`, `:ital@0;1`, then the plain family)
  (`internal/fonts/google.go`).
- Only files on `https://fonts.gstatic.com/` are downloaded (at most 16 MB each). Each must parse as a font of that
  family.
- They are stored as `fonts/<Family-Name>-<Regular|Bold|Italic|BoldItalic>.ttf`. A file that is already there is
  never overwritten. Each new file gets a row in `fonts/LICENSES.md`: "Google Fonts, https://fonts.google.com/specimen/…
  (open-source licence (SIL OFL or Apache 2.0, see the specimen page))" (`internal/edit/fontfetch.go`).
- The editor then reloads the project's font list, loads the new faces and redraws; the family's status becomes
  *project*.
- **Privacy:** only the family name is sent (to Google, then Font Squirrel), and only when you click the button.
- **Limits:** only fonts on Google Fonts (about 1,800 free families) or Font Squirrel (all free for commercial
  use). Other fonts answer "the font … is not on Google Fonts or Font Squirrel": install those on the computer.

## Tests

- `internal/server/fontfetch_test.go`: a fake Google Fonts server (CSS answer, 400 for unavailable styles, the Go
  fonts as TrueType files): files written, `LICENSES.md` rows, a second download adds nothing, status becomes
  *project*, a Font Squirrel ZIP (only the font file kept), unknown and invalid names, and the edit-session check (also in the CSRF list of `edit_test.go`).
- `internal/fonts/google_live_test.go` asks the real sites (Google: Open Sans 4 files, Lobster 1; Font Squirrel: Komika Text 4; unknown names):
  `PLIEGO_LIVE=1 go test ./internal/fonts -run Live`.
- Checked 2026-12-26 in the desktop window on a scratch book: Lobster on a text box → missing → Download → the file
  and licence row are in the book, the status is *project* and the text is drawn in Lobster.
