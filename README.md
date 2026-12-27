# Pliego

**A free, provider-independent photobook editor.** Make a photobook in your browser, then export print-ready
images for any print shop. Pliego also opens the books you made with FotoPrix **FotoLibro**, the discontinued
Windows app, without losing a single photo.

- **Your photos stay untouched.** Pliego keeps every photo as the original file, byte for byte. A book is a
  plain folder: your photos plus small YAML text files (one per double page, in millimetres).
- **Print anywhere.** Export one print-resolution image per double page (and the cover) as TIFF, PNG or
  quality-100 JPEG. There are presets for FotoPrix and Hofmann, and generic ones for any shop.
- **Easy for everyone.** Everything happens in the browser with plain words. No command line is needed.
  The interface is in **Catalan** (default) and **English**.
- **One small program.** A single Go executable for Windows, Linux and macOS, with the web interface built in.

| Start screen | New photobook |
|---|---|
| ![Start screen](docs/screenshots/readme-start.png) | ![New photobook dialog](docs/screenshots/readme-new-book.png) |

![Editing a double page: a polaroid frame with a handwritten caption, and the Masks and frames tab](docs/screenshots/readme-polaroid-caption.png)

*All screenshots use the synthetic sample book in `testdata/`.*

## What you can do

- **Create a photobook.** Choose a size and a page count: FotoPrix Fotolibro 20x15 or ProBook 21x21,
  Hofmann 21x21 or 20x15, the old FotoLibro sizes, or your own. You can also tell Pliego whether the first and
  last pages are single pages (endpapers).
- **Open your FotoLibro books.** Import a `.PhA` file (read only, never changed). The original photos are
  kept, and FotoLibro's own pictures of each item are kept as a fallback.
- **Edit freely.**
  - Move, resize and rotate items, with magnetic guides.
  - Move and zoom a photo inside its frame.
  - Text editing right on the page (fonts, sizes, bold/italic, colours, alignment).
  - Page background colours.
  - Add, delete and reorder double pages.
  - Undo and redo everything.
  - Everything saves by itself.
- **Photos.**
  - Drag photos from a folder, or import a shared album from your own
    [LibrePhotos](https://github.com/LibrePhotos/librephotos) server, with original resolution after signing in.
  - The Photos tab sorts photos by **shot date** or **name**, and can show only the ones not used yet.
- **Make photos look good.**
  - Brightness, contrast, saturation, colour balance, black & white, sepia, Auto, borders and shadows.
  - **Masks**: rounded corners, circle, heart, star, soft edges, stamp and more.
  - **Polaroid frames** in white, cream or black, with a caption on the bottom strip that moves with the photo.
- **Layouts.** Save the arrangement of any page as a layout and reuse it. 14 starter layouts are included.
  Your own layouts are listed first.
- **Export for printing.** **Check** first:
  - Pliego lists problems in plain words, for example blurry photos, empty frames, missing fonts, text in the
    fold or under the provider's logo, or too few pages.
  - Many problems have one-click fixes.
  - Small pictures show every image with the provider's cut and fold lines.
  
  The cover can be one image, or three images (back, spine and front) for editors that want separate files.

| Layouts | Export check |
|---|---|
| ![Layouts tab](docs/screenshots/readme-layouts.png) | ![Export check](docs/screenshots/readme-export.png) |

## Getting started

1. Download `Pliego-Setup-<version>.exe` from [Releases](https://github.com/jdmasa/pliego/releases) and run it
   (no administrator rights needed; Windows may warn that it is not signed: *More info* → *Run anyway*, see
   [below](#windows-protected-your-pc)), then
   start **Pliego** from the Start menu. Pliego tells you when a new version is out. Or build it (see below) and
   double-click `pliego-desktop.exe`. Pliego opens in its
   own window (Windows, using the Microsoft Edge WebView2 Runtime that comes with Windows 10 and 11). Closing
   the window saves your changes and stops Pliego. `pliego.exe` is the same program in a browser tab, with a
   console window that must stay open; use it on other systems or if you prefer the browser.
2. Click **Fotollibre nou** (*New photobook*), or **Importa de FotoLibro** (*Import from FotoLibro*) to bring
   in an old book. To switch the language, use **Idioma / Language** at the top right.
3. Add photos, arrange them, then click **Exporta per imprimir** (*Export for printing*). The images are saved
   in `exports/` inside the book's folder, or as a ZIP download. Upload them to your print shop, and check its
   preview before ordering.

Books are kept in a projects folder:

- a `projects` folder next to `pliego.exe`, or `Pliego` in your home folder;
- or any folder you choose with `--root`.

Only one browser window can change a book at a time; a second one shows it read-only.

### "Windows protected your PC"?

When you run the installer, Windows may show a blue window saying it protected your PC. This is expected:
Pliego is free and not yet *signed* (a paid certificate that tells Windows who made the program), and it is
still new, so Windows does not know it yet. Click **More info**, then **Run anyway**. You only need to do this
once per version. Every release is built automatically by GitHub from the public source code, and
`SHA256SUMS.txt` on the release page lets you check that your download is the published file.

**Català.** En executar l'instal·lador, és possible que el Windows mostri una finestra blava que diu que ha
protegit l'ordinador. És normal: Pliego és gratuït, encara no està *signat* (un certificat de pagament que diu
al Windows qui ha fet el programa) i és nou, així que el Windows encara no el coneix. Fes clic a l'enllaç
d'informació (*More info*) i després al botó per executar-lo igualment (*Run anyway*). Només cal fer-ho un cop
per versió.

**Español.** Al ejecutar el instalador, es posible que Windows muestre una ventana azul que dice «Windows
protegió su PC». Es normal: Pliego es gratuito, todavía no está *firmado* (un certificado de pago que le dice
a Windows quién ha hecho el programa) y es nuevo, así que Windows aún no lo conoce. Haz clic en **Más
información** y después en **Ejecutar de todas formas**. Solo hay que hacerlo una vez por versión.

### On a server

`pliego serve --root /srv/pliego --listen :8080 --token-file token.txt` serves the same interface to other
computers. FotoLibro books are uploaded from the browser.

## For developers

```sh
go build -o bin/pliego.exe ./cmd/pliego      # Go 1.25; no Node/npm needed
go build -ldflags "-H=windowsgui -X main.windowDefault=1" -o bin/pliego-desktop.exe ./cmd/pliego   # the window app
go vet ./... && go test ./...
go run ./internal/devtools/webtest           # browser checks in headless Edge/Chrome
bin/pliego.exe --root SCRATCH_DIR --library SCRATCH_DIR/library   # try it on scratch copies
```

```sh
pliego import BOOK.PhA [OUT_DIR]             # import a FotoLibro book from the command line
pliego check path/to/book                    # validate a book folder
go run ./internal/devtools/exportcheck -zip FILE.zip BOOK/exports/FOLDER   # re-check a finished export
```

**Architecture:**

- A Go HTTP server with a JSON API.
- The browser does all the drawing: one Canvas 2D renderer for the editor, the previews and the export, so
  what you see is what is printed. Go encodes the files.
- The UI is plain JavaScript ES modules, embedded in the binary.

**Where to read next:**

- [AGENTS.md](AGENTS.md): how to work on the code, the rules that are easy to break, the layout of the repo.
- [docs/](docs/): contracts and decisions.
  - [project-format.md](docs/project-format.md): the book folder and YAML format.
  - [architecture.md](docs/architecture.md): packages, API, rendering.
  - [editor.md](docs/editor.md): the editor.
  - [export.md](docs/export.md): print export and presets.
  - [i18n.md](docs/i18n.md): languages and the Catalan glossary.
  - [decisions.md](docs/decisions.md): architecture decision records.
  - Feature notes: [layouts](docs/layouts.md), [backgrounds](docs/backgrounds.md), [masks and polaroid
    frames](docs/masks.md), [photo adjustments](docs/photo-adjustments.md), [text editing](docs/text-editing.md),
    [LibrePhotos](docs/librephotos.md), [start screen](docs/start-screen.md).
- [docs/kb/](docs/kb/README.md): the knowledge base from reverse-engineering FotoLibro.
  - The `.PhA` file format, the layout library and the UI.
  - Provider measurements, and the reference decoder in Python.
- [docs/roadmap.md](docs/roadmap.md): what comes next, starting with a desktop app (Wails + WebView2).

## Status

| Milestone | Contents | Status |
|---|---|---|
| M1 | Read-only viewer | done |
| M2 | `.PhA` importer (web and CLI) | done, including downloading missing fonts from Google Fonts ([docs/fonts.md](docs/fonts.md)) |
| M3 | Editor: saving, editing, photos, pages, rich text, layouts, backgrounds, adjustments, masks, polaroid frames, photo sorting | done |
| M4 | Print export (TIFF/PNG/JPEG, FotoPrix and Hofmann presets, preflight) | done |
| i18n | Catalan (default) and English, browser and server | done |
| Next | Desktop app, cliparts, background images | see [roadmap](docs/roadmap.md) |

Provider sizes were measured in the providers' web editors (about ±1 mm; the Hofmann sizes are estimates).
Always check your export with the provider's own preview before ordering.

## License

Pliego is free software under the [GNU General Public License v3.0](LICENSE): you may use, study, share and
change it, and versions you distribute must stay under the same license with their source code.
`internal/export/jpeg444/` is a modified copy of Go's `image/jpeg` encoder and keeps its BSD license.

## Disclaimer

Pliego is an independent project. It is not affiliated with FotoPrix, Hofmann or LibrePhotos. "FotoLibro",
"FotoPrix" and "Hofmann" are names of their respective owners, used only to describe compatibility. The `.PhA`
format notes in `docs/kb/` were made for interoperability, so that people can keep their own books.
