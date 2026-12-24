# FotoLibro resource library: formats, fonts and database

Last revised 2026-12-13 (final pass: mask storage corrected from bookA.PhA, font scan completed).

**Sources:** `work\library\` (notes.md, layout_dump.py, fonts_scan.py, db_*.txt) and `work\exe\notes.md` §5-6. I re-checked the layout format with `docs/kb/tools/pha_dump.py layout`: all 22 local layout/cover files decode to the last byte (leftover 0).

**Confidence tags:**
- **[confirmed]**: checked on 2 or more independent files.
- **[likely]**: limited evidence.
- **[hypothesis]**: a guess.

**Path abbreviations:**
- `AD` = `%USERPROFILE%\AppData\Roaming\FotoPrix\FotoLibro`
- `PF` = `C:\Program Files\FotoPrix\FotoLibro`

> **Bottom line for the importer.** The full-size library (masks, cliparts, backgrounds, most layouts) is **not on this machine**. It was downloaded on demand from the now-dead FotoPrix server. Locally there are mostly ≤300 px `.thumb` previews. A `.PhA` project already contains every pixel it needs: a cached render for each layer and the original photos. **An importer must not depend on the library.** The library is useful only as a style reference and as a source of fonts.

---

## 1. Inventory

| folder | content | format | full-size data local? |
|---|---|---|---|
| `AD\Layouts\<style>\` | 589 files | `<name>` = AB#24kfd layout binary (only 20 present: Album infantil 02..12, Cover1, GD01, GT01, ProBook PB001, PB013, PB014, PB02, T001, T003) plus `<name>.thumb` | 20 of 17,201 DB entries |
| `AD\Covers\<product>\` | `Cover3` + `Cover3.thumb` for ProBook20x20 and FotoLibroPlus20x15 | AB#24kfd v11 | yes (2) |
| `AD\Styles\<product>\*.xml` | 12 style definitions | XML (§3) | yes |
| `AD\Templates\` | 3 product templates | `.PhA`, packed (see file-format.md) | yes |
| `AD\Backgrounds\` | 225 files | `.thumb` + 1 colour `.xml` | no (3,979 in DB) |
| `AD\Masks\` | 776 files | `.thumb` only | no (1,874 in DB) |
| `AD\ClipArts\` | 645 files | `.thumb` only | no (1,508 in DB) |
| `AD\Fonts\` | 387 files (292 ttf, 94 otf, 1 ttc with 2 faces) | standard fonts | yes |
| `AD\FotoLibro.db` | 12.6 MB, 45 tables | SQLite (§6) | yes |
| `AD\ProductMasks\Covers\Cover131..135.png` | cover product masks | PNG | yes |
| `AD\Colors\`, `AD\images\` | merchandise colour photos, catalogue UI images | jpg/png | not relevant |
| `PF\Fonts\` | 26 fonts (OpenSans, Oswald, Roboto) | ttf | yes |
| `PF\Frames\` | wall-frame products: `frame0N.xml/.png/.thumb`, `PhotoFrame30x40\<ID>.xml` | XML + PNG | yes, not photobook |
| `PF\Assistant\*.xml` | background/texture/colour pickers, auto-correction presets | XML | yes |
| `PF\FotoLibro.db` | 11.8 MB seed copy, same 45 tables | SQLite | |

Cache/, tmp/, DB\Data and DB\Pict are empty. **[confirmed]**

---

## 2. Layout and cover binaries (`AB#24kfd`)

Little-endian, byte-packed Delphi stream. `str` = i32 length + cp1252 bytes. The exe reader is `TLayoutReader.LoadFromStream` (VA 0x111F730); it accepts FVersion 1..14.

### 2.1 Header

| off | v11 (ProBook layouts, Covers) | v14 (Album infantil) | tag |
|---|---|---|---|
| 0x00 | `AB#24kfd` | same | [confirmed] |
| 0x08 | u32 FVersion = 11 | 14 | [confirmed] |
| 0x0C | u32 FLen = 0 | 0 | [confirmed] value. Name from exe [likely]; never non-zero locally |
| 0x10 | u32 FCheckSum = 0 | 0 | same as FLen |
| 0x14 | u32 unk = 0 | 0 | [confirmed] value |
| 0x18 | str Name (`""`, `"PB02"`, `"T001"`) | str (always "") | [confirmed] |
| then | i32 HORZSIZE_mm, VERTSIZE_mm (0,0 = generic; Covers 415×196, 450×156), i32 dpiX, dpiY (254) | — | [confirmed] |
| | i32 Width, Height (0.1 mm) | i32 Width, Height, i32 dpi (254) | [confirmed] |
| | u32 AlphaColor (background, TColor) | same | [likely] |
| | i32 unk (=1) | i32 unk (=0) | [confirmed] value |
| | u8, u8 unk (00 01 generic layouts, 00 00 covers) | 00 00 | [confirmed] value |
| | i32 pageCount, then pageCount × {i32 L,T,R,B; i32 kind} | same | [confirmed] |
| | i32 elementCount | same | [confirmed] |

- **Page kinds** use the same codes as `.PhA` `Page.Category` and Style XML `Category`: 1 front cover, 2 back cover, 3 front endpaper / first single page ("G.Delantera"), 4 inner page, 5 back endpaper / last single page ("G.Trasera"), 0 one-piece cover. **[confirmed]**
  - Cover3 (ProBook): back = kind 2 at 0..1990, front = kind 1 at 2160..4150.
  - GD01 = kind 3, GT01 = kind 5.
  - FLP Cover3 = kind 0.

### 2.2 Element record

| field | type | notes | tag |
|---|---|---|---|
| kind | u8 | 0x82 photo slot, 0x83 text, 0x84 barcode, 0x85 image/overlay (0x80 always set) | [confirmed] 22 files |
| Name | str | "", a resource path (`Layouts\Album infantil\GT01.png`), or a placeholder (`%BACK%`, `%LOGO%`, `%ENVELOPENUMBER%`, `%COVERFRAME01%`) | [confirmed] |
| rect | 4×i32 | L,T,R,B in 0.1 mm; negative values = bleed (−30/−60) | [confirmed] |
| AlphaColor | u32 | TColor 0x00BBGGRR | [likely] |
| Transparency | i32 | 255 everywhere | [confirmed] value |
| Rotation | i32 | degrees; 90 on spine `%BACK%`/`%LOGO%` | [confirmed] |
| Flags | u32 | **same bits as `.PhA` layer Flags** (exe: TLLayer getters are identical). 0x3D, 0x224/0x225 (StayOnBottom + Visible + Selectable [+InvalidContent]: background photo slot), 0x260 (StayOnBottom + Background + Visible), 0x22 (Locked + Visible: overlay), 0xA2/0xA4/0xA5 (fixed cover items) | [likely] |
| extra | u8 | v14 only, always 0 | [confirmed] value |

Kind-specific tails:
- **photo 0x82**:
  - 32 bytes. All zero except byte +20 = 1. Probably TLFrameBox Border/Trim/AutoRotate/ImageRotation/ImageFillFlag defaults. **[hypothesis]**
  - `str` pre-filled image (TIFF/JPEG/PNG), e.g. Cover1 background `01.jpg` stored as a 6.3 MB TIFF.
  - i32 0, i32 MaskFileType (10003 when masked = DB `FrameMasks.FileType` `.mask`), 2×i32, `str` mask blob (§2.3).
  - [confirmed] structure / [hypothesis] the 32 bytes
- **text 0x83**:
  - 4×i32 inner margins (0/5/60).
  - `str` FontName ("Tahoma", "Verdana").
  - u32 FontColor (0xFF000008 = clWindowText).
  - i32 FontHeight (Delphi `Font.Height`; negative = px).
  - 2×u8.
  - `str` WPTools markup (same dialect as `.PhA`, file-format.md §9).
  - u8 trailer (=1).
  - [confirmed]
- **image 0x85**: u32 0, `str` image (RGBA PNG overlay, or empty for a `%LOGO%` placeholder). **[confirmed]**
- **barcode 0x84**: 38 bytes (00FFFFFF, 6, 8/3, 3, 2.0 … matching the `.PhA` TBarCodeBox fields), then `str` value ("B1234567890C"). **[likely]**

Stacking order = element order, first at the bottom. The full-spread overlay PNG comes after the photo slots, and its alpha is 0 over the photo windows (`02`: pixel (600,400) = (255,255,255,0)). **[likely]**

Text boxes: in layout files `GlobalPageFormat` paperw/paperh are twips and equal the box size (box 1102×94 → 6248×533 twips; GD01 1880 → 10658). **[confirmed]** for layouts. In user projects they go stale after a resize (bookA.PhA: only 4 of 12 boxes agree), so never use them for project geometry (file-format.md §9).

### 2.3 `.mask@AB` blob (photo-slot mask)

Layout:
- `".mask@AB"`, u32 version = 3, i32 W, i32 H, i32 unk = 1
- 4×i32 inner rect, 4×i32 outline rect
- i32 imageCount = 2, then imageCount × {i32 kind (=8 PNG), `str` PNG}

The two images:
- image 0 = RGBA frame/border artwork;
- image 1 = 8-bit grayscale clip mask (white = photo visible).

This was seen on 2 masks in `Album infantil\Cover1` (`%COVERFRAME01/02%`). **[likely]**

**How a mask is stored in a `.PhA` (corrected after `bookA.PhA`).** The FrameBoxMask stream is **the library mask file itself, byte for byte**, and `FileType` gives its format. **[likely]** (one sample)
- The only real sample, `bookA.PhA` object 483 @0x130D6000 (used by FrameBox 454), has Name `…\FotoLibro\Masks\H\Mascara07H.tif`, FileType 1, and a 380,824-byte stream. The stream is a plain little-endian TIFF (3000×2000, 8-bit grayscale, LZW, Photoshop metadata; white = visible), **not** a `.mask@AB` container.
- Its SHA-256 (a0450a98…9b22) equals the DB `FileResources` row 41501 `Masks\H\Mascara07H.tif` (FileSize 380,824). The full-size `.tif` is not on this PC (only `Masks\H\Mascara07H.thumb`, 4,308 B, and `Masks\V\Mascara07.thumb`), but the project carries its own copy.
- The DB mask library holds 815 `.mask` (FileType 10003) and 122 `.tif` files. For a `.mask` resource the stream is presumably the `.mask` file, and that file is presumably the container above (the exe's `TLayerMask`: FileVersion, Width, Height, Flags, FrameRect, BoundsRect, BitmapMargins, ImageCount, Bitmap, Alpha). **[hypothesis]**, no sample (test T08b in `test-plan.md`).
- The earlier statement here, that the `.PhA` FrameBoxMask stream is "probably the same container" as `.mask@AB`, is withdrawn for TIFF masks.

### 2.4 Canvas facts [confirmed]

- Album infantil inner spread: 4020×1470 (2 × 2010×1470, kind 4). The overlay PNG is 4080×1530 at (−30,−30), which gives 1 px = 0.1 mm plus 3 mm bleed (DB `Products.Bleed` = 30).
- Spine = gap between the back and front cover pages = DB `Backsizes.Value`:
  - ProBook20x20 Cover3: 2160 − 1990 = 170 = Backsizes(cover 33, product 7, 20 pages).
  - Album infantil Cover1: 2210 − 2100 = 110 = Backsizes(cover 128, product 531, 20 pages).

### 2.5 Decoding

```
python docs/kb/tools/pha_dump.py layout "AD\Layouts\Album infantil\02" [--extract OUTDIR]
```

This prints JSON and writes embedded images and mask PNGs.

---

## 3. XML files

### 3.1 `AD\Styles\<product>\<style>.xml` (12 files): root `<Style>`

**Attributes:**
- `ID` (= DB Styles.ID).
- `Name` (a literal, or `{n}` = StringResources.ID, e.g. {15042} "Wedding Gold").
- `Ratio`/`RatioMin`/`RatioMax`/`RatioPer`.
- `NumberOfPages`, `NumberOfFrames`, `FixNumberOfPages`, `FixNumberOfFrames`.
- `Category` ("4" or "3,4").
- `Motor` ("v2").
- `Color`/`BorderColor` (`$RRGGBB`), `Border`, `Flags`, `StyleID`.

**Lists:**
- `<Layouts Random=..>`: `<Item [ID=] File="Layouts\.." Category="3|4|5" [ImageBoxCount=n]/>`. Category = page kind; ImageBoxCount = number of photo slots.
- `<Covers>`: `<Item File="Layouts\..\TD001" Cover="33" Category="2,1"/>`. Cover = DB Covers.ID; Category "2,1" = back page, front page.
- `<Backgrounds Random Average>`: `<Item File [Type="Brush|Image"] [Name]/>`.
- `<Masks>`: `<Item File="Masks\H\Mascara02H.tif"/>`.
- `<Required>`: resources to download.

[confirmed] (`work\library\xml_schemas.txt`)

| style file | ID | items | layout binaries present |
|---|---|---|---|
| Album infantil\Default2 | 245 | 13 | 13 |
| FotoLibroPlus20x15\{Black Modern, Blue Modern, Brown Kraft, Elegance, Free, Green Kraft, Orange, White Pure} | 61-68 | 51 each | 0 |
| ProBook20x20\Free | 148 | 92 | 0 |
| ProBook20x20\Wedding Gold / Wedding Silver | 149 / 150 | 164 / 170 | 0 |

### 3.2 Background colour

`AD\Backgrounds\Colors\color14.xml`:

```
<Color><Type>Color</Type><Value>$fefefe</Value></Color>
```

A plain colour background is just an XML reference; the DB lists 61 of them. **[confirmed]** (1 local file + DB)

### 3.3 `PF\Assistant\BackgroundAssistant.xml`

- `<Backgrounds>`, `<Textures>`, `<Backs>` and `<Colors>`, each holding `<Item ID File [Name="{n}"] [Type="Brush"] [Flags] [Transparency] [Bleed]>`.
- Colours use `Value="$rrggbb"`.
- `Presets.xml` holds 12 auto-correction profiles, which are irrelevant for import.

### 3.4 `PF\Frames\` (wall frames, not photobooks)

- `frame0N.xml`: `<Frame><Type/><Bastidor/>[<Brocha File/><OffsetX/><OffsetY/>]`.
- `PhotoFrame30x40\<ID>.xml`: `ID, Name` ("Marco negro"), `HORZSIZE/VERTSIZE` (mm), `HORZRES/VERTRES`, `LOGPIXELSX/Y` = 254, `PHYSICALWIDTH/HEIGHT` (0.1 mm), `PHYSICALOFFSETX/Y`, `Bleed*` (50).
- These are GDI `GetDeviceCaps` names, and they independently confirm the 254-dpi unit. **[confirmed]**

---

## 4. `.thumb` previews

A `.thumb` is a plain image file with another extension. **[confirmed]** (`work\library\thumb_info.txt`)

| folder | formats | size |
|---|---|---|
| Layouts | 380 JPEG, 189 RGB LZW-TIFF | 156 px wide (some 297) |
| Masks | 682 RGBA LZW-TIFF (ExtraSamples 1 or 2), 93 grayscale JPEG, 1 RGB JPEG | ≤300 px |
| ClipArts | 607 RGBA LZW-TIFF, 35 JPEG, 3 RGB TIFF | ≤267 px |
| Backgrounds | 223 JPEG, 1 TIFF | ≤300 px |
| Covers | JPEG 180×128 | |
| PF\Frames | JPEG | 50-100 px |

They are previews only; never treat them as print data.

`pha_dump.py` contains a stdlib TIFF decoder (LZW, PackBits, Deflate) that can turn them into PNGs (`tiff_decode`).

---

## 5. Masks, cliparts, backgrounds: what an importer can do

- **Full-size files: none locally** (searched AD, PF, Cache, tmp, DB\*). DB `FileResources` lists them with size and a 32-byte hash:
  - `.mask` (815), `.clip` (508), `.back` (1,769), `.patt`, `.tif`, `.png`.
  - DB FileType codes: 10003 `.mask`, 10004 `.back`, 10005 `.clip`, 1 TIFF, 8 PNG.
  - **[confirmed]**
- Masks: `bookA.PhA` uses one (`Masks\H\Mascara07H.tif`), and the project embeds the full-size file (§2.3; file-format.md §5.11). **[likely]**
- Cliparts, backgrounds, decorative frames: no readable `.PhA` uses any of them in any release, so their in-project encoding is known only from exe code: BrushBox 16, GradientBox 15, ImageBox 11, Frame 12 (file-format.md §5.12). **[confirmed]** that no sample exists. In bookA.PhA the "66" candles and the "Felicitats" banner, which look like cliparts, are ordinary user JPEGs in photo frames.
- **Import strategy:** use each layer's cached render (TIEBITMAPRAW or TIFF) from the `.PhA` as the visual. Keep the resource name for reference, if present. For masks, the embedded stream also lets the new editor re-apply the mask non-destructively.

---

## 6. FotoLibro.db (SQLite, 45 tables)

There are two copies:
- `AD\FotoLibro.db`: live, Mar 2025.
- `PF\FotoLibro.db`: seed copy.

They differ only in Dealers (10,801 vs 1,439 rows) and Customers (1 vs 0).

The full schema and row counts are in `work\library\db_schema.txt`. `work\library\dbcopy\appdata_FotoLibro.db` contains the user's Customers row; delete it when no longer needed.

| table | rows | use for import | tag |
|---|---|---|---|
| Products | 385 | `HORZSIZE/VERTSIZE` mm, `Width/Height` px, `PixelsPerInch` 254, `Bleed` (30), `NumberOfPagesMin/Max/Mul`, `Template`. `.PhA` Album.ID = Products.ID (7 "ProBook 19x19" 190×190 20/60/10; 38 "FotoLibro Plus 20x15" 201×147 20/60/20; 531 "Album infantil 20x15" 20/32/2; 148 "Puzzle 13x18 cm (40 piezas)") | [confirmed] |
| Covers | 120 | `Width, Height, Bleed, Layout, CoverType` (1 hard, 2 soft, 3 padded…). Album.CoverID → Covers.ID (7 = 2100×1530; 33 = 1990×1960, bleed 60) | [confirmed] |
| Backsizes | 237 | **spine width** per (Cover, Product, NumberOfPages) in px (0.1 mm). (33,7): 20→170, 30→210, 40→250, 50→290, 60→330. (7,38): 20→110, 40→150, 60→190. (128,531): 20→110 … 60→190. Equals Album.BackSize | [confirmed] |
| Layouts | 8,712 | `Width/Height`, `NumberOfPages`, `NumberOfLayers` (≈ element count; undercounts Album infantil by 1), `Pages` BLOB (N×LTRB i32), `Categories` BLOB (N×i32 page kinds), `FileResource`, `Thumbnail` | [confirmed] |
| Pages | 536 | page roles per product (−1/−2 "Tapas", −3 "G.Delantera", −4 "G.Trasera") | [confirmed] |
| Styles / ProductsStyles | 246 / 238 | styles per product (= Styles XML) | [confirmed] |
| FrameMasks / ClipArts / Backgrounds | 937 / 816 / 1,992 | catalogue with FileType and full-size Width/Height | [confirmed] |
| FileResources / FilesDependencies | 32,984 / 39,655 | resource catalogue (path, size, hash). The hash is SHA-256 of the file: row 41501 `Masks\H\Mascara07H.tif` matches the copy embedded in bookA.PhA | [confirmed] (catalogue); hash = SHA-256 [likely] (one match) |
| StringResources | 20,431 | UI strings; base row Spanish (3082), translations in 1031/1033/1036/2070; `{n}` in XML = ID | [confirmed] |
| PageNumberFormats / PageNumberStyles | 9 / 3 | page-number templates ("Página %1 de %2") | [likely] |
| PaperSizes, ProductMasks, CanvasFrames, LeafletFolds, Colors | | other products | — |
| Params | 2 | Version 26, Release 161 | [confirmed] |

---

## 7. Fonts

`work\library\fonts_map.csv` holds 911 font faces with their name-table entries:

| source | faces |
|---|---|
| AD\Fonts | 388 |
| PF\Fonts | 26 |
| C:\Windows\Fonts | 469 |
| per-user `%LOCALAPPDATA%\Microsoft\Windows\Fonts` | 28 |

The DB font catalogue (413) = AD\Fonts + PF\Fonts.

### 7.1 Fonts used (WPTools `CharFont` references; `work\library\used_fonts.csv`)

| font | user projects (style refs) | library / templates | local file | status |
|---|---|---|---|---|
| **Nexa Heavy** | 2023.PhA 148, 2024.PhA 99, 2024.bak 3 | — | **only** `%USERPROFILE%\AppData\Local\Microsoft\Windows\Fonts\Nexa-Heavy.ttf` (ID1 "Nexa Heavy", ID16 "Nexa", ID17 "Heavy") | **not a FotoLibro font; the migration must copy it** |
| Komika Text | BookB.PhA 91, BookC.PhA 29, bookA.PhA (all 12 text boxes, bold) | — | `AD\Fonts\KOMTXT__.ttf` (+ `KOMTXTB_` bold, I, BI variants) | FotoLibro font; bundle the bold face too |
| Arial | 2023 2, 2024 1, 2024.bak 2, BookB 4, BookC 2 (+216 StandardFont defaults) | templates, covers | Windows | system |
| Verdana | 2024.PhA 2, 2024.bak 1 | templates, covers, Album infantil | Windows | system |
| Tahoma | 2024.bak 1 | ProBook T001/T003, FLP template | Windows | system |
| SF Comic Script | — | Album infantil layouts | `AD\Fonts\SF Comic Script.ttf` | FotoLibro font |
| WingDings | — | Covers\FotoLibroPlus20x15\Cover3 | Windows | system |

- **Missing fonts: none on this machine.** **[confirmed]** for all 7 readable projects (bookA.PhA scanned in the final pass: only Komika Text, plus Arial as StandardFont / empty paragraphs). BookD has no text.
- Projects use bold (`CharStyleON:1`) and in BookB possibly bold italic (`CharStyleON:3`), so bundle the matching faces (`AD\Fonts\KOMTXTB_.ttf`, `KOMTXTBI.ttf`; the folder has 9 `KOMTXT*` files), not only the regular file.
- To list a project's fonts, use `pha_dump.py pages FILE` and read `text.fonts` (family, sizes, variants). Before the final pass that list missed boxes whose `<cs>` definition precedes the first `<div>` (e.g. 34 of 42 boxes in 2023.PhA); this is fixed. A raw markup scan (`work\library\fonts_scan.py`, `work\verify\fonts.py`) gives the same family list.
- Font names are never split across records: `harFont:` count = `CharFont:` count in 2024.PhA (168), BookC (45) and 2024.bak (12). **[confirmed]**
- **Migration advice:** bundle every font referenced by a project into the new project folder, resolved via `fonts_map.csv` (family name → file). At minimum: Nexa Heavy, Komika Text (4 files) and SF Comic Script if layouts are reused. Check the font licences before redistributing.
