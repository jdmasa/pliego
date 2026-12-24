# FotoLibro `.PhA` project file format (authoritative spec)

Last revised 2026-12-13 (final pass: adversarial verification on `bookA.PhA` applied; see section 13 items 8-12 for what changed). This version replaces the earlier block-based description.

**How this was built**
- Five investigations: container, pages, images, library and exe. Their scripts and notes are in `<workspace>\work\<key>\`.
- Field orders were recovered from the writer and reader code in `FotoLibro.exe` (Delphi RTTI plus call-site tracing). See `work\exe\notes.md` and `work\exe\record_orders.txt`.
- An independent adversarial pass (`work\verify\`, with its own record walker) and a completeness critic (`work\critic\`) re-tested every claim, mainly on `bookA.PhA`, which has a UI ground truth (`ui-reference.md` §6). The final re-run of the tool is in `work\finalize\`.
- The consolidated decoder `docs/kb/tools/pha_dump.py` implements everything below. Its byte-exact check:
  - In the 3 packed templates, every one of the 611 records decodes to exactly its stored `Size`.
  - In the paged projects, every record of 2024.bak, BookC, BookB, bookA, 2024.PhA, 2023.PhA and BookD decodes with only zero bytes left over.

**Start here if you are writing the importer:** section 16 (status per field), section 11 (which copy of each object to read), section 8.1 (render encodings), and `docs/kb/test-plan.md` (the FotoLibro tests that would close the remaining gaps).

**Confidence tags**
- **[confirmed]**: checked on 2 or more real photobook or template files, usually also backed by exe code.
- **[likely]**: one file only, exe code only, or consistent but not cross-checked.
- **[hypothesis]**: a guess.

**Citations** use `file @offset`, where offset is the file offset of a record header unless stated otherwise. Abbreviations:

| Short name | File |
|---|---|
| PB | `Templates\ProBook20x20.Pha` (FileVersion 7, packed) |
| FLP | `Templates\FotoLibroPlus20x15.Pha` (v10, packed) |
| P531 | `Templates\Product0531.PhA` (v14, packed) |
| BAK | `<FotoLibro projects>\2024.bak` |
| E2 | `BookC.PhA` |
| E1 | `BookB.PhA` |
| Y24 | `2024.PhA` |
| Y23 | `2023.PhA` |
| BOOKA | `bookA.PhA` (346,828,800 B; ground truth from screenshots in `ui-reference.md` §6) |
| HAB | `BookD.PhA` |

> **Caveat: `BookD.PhA` is a PUZZLE (DB product 148 "Puzzle 13x18 cm (40 piezas)"), not a photobook.** It uses 300 dpi, a v8 Album record and a `%PRODUCTMASK%` layer. Do not generalise from it. The old header table was derived mostly from it and is withdrawn (section 13).
>
> `bookA.PhA` became readable during this work and is now the best-checked file: it is the only project with 17 undo releases, a photo mask and screenshots of the live UI.

---

## 1. Big picture

FotoLibro (Delphi, ImageEn 3.0.4, WPTools 6) saves an album as a small object database called **`TObjectStorage`** (unit `ObjectStorage.pas`). The file is a chain of records, one per object. Objects refer to each other by object number. There is no directory: a reader walks the chain and builds an id → record index in memory. **[confirmed]**

```
Album (class 1, id 1)
 └─ Sheets ──► SheetList (class 7, usually id 2) = spreads in book order
      └─ Sheet (class 2) = one spread / physical sheet, with a 160-px thumbnail
           ├─ Pages  ──► PageList (class 8)  ──► Page (class 3) = page rectangle inside the sheet
           └─ Layers ──► LayerList (class 9) ──► layer objects, in z-order (first = bottom):
                 FrameBox (4, photo) ── FrameRef ──► ImageData (10) = original JPEG/PNG bytes
                                     ── Mask ──► FrameBoxMask (14) = library mask file (one sample: BOOKA 483)
                 RTFBox (5, text, WPTools markup)
                 BarCodeBox (6, %ENVELOPENUMBER%)
                 ImageBox (11, %LOGO% / %PRODUCTMASK% / clipart) ── Image ──► ImageData (10)
                 every layer ── Shadow ──► LayerShadow (19)          (no sample)
```

Every layer also stores a **cached render** of itself (an ImageEn bitmap at print resolution). That is why projects are huge.

---

## 2. Container

### 2.1 Preamble (20 bytes)

| off | type | field | values seen | tag / citation |
|---|---|---|---|---|
| 0x00 | char[8] | signature `AB#3aZ10` (`TObjectStorage.FSignature`) | all files | [confirmed] all 9 readable files |
| 0x08 | u32 | `FFileVersion` | 7 PB, 10 FLP, 14 everything else | [confirmed] |
| 0x0C | u32 | unk_0x0C: 1 in every paged project (BOOKA too), 2 in every packed template | (7,**2**,0) PB; (14,**1**,5) Y24; (14,**1**,17) BOOKA | [confirmed] the values; meaning [hypothesis]. Exe rewrites it with `set_Position(12)` in Save / FreeReleaseFromEx (VA 0x11407B9), which suggests a release number (`FReleaseNumber`), not a storage mode |
| 0x10 | u32 | unk_0x10: equals the highest ReleaseNumber present in every paged file (1 BAK/E2/HAB, 3 E1/Y23, 5 Y24, **17 BOOKA**); 0 (PB) or 2 (FLP, P531) in templates, whose records are all release 1 | | [confirmed] the values on 7 paged files; name `FReleaseNumbersAssigned` [hypothesis] (`set_Position(16)` at VA 0x113DF61). **The importer uses it as the release limit** (section 11) |
| 0x14 | | first record header | | [confirmed] |

### 2.2 Record header (16 bytes) = `TObjectStorageReleaseItem`

| off | type | field | tag |
|---|---|---|---|
| +0 | u32 | **ObjectNumber** (0 = free extent) | [confirmed] |
| +4 | u32 | **ReleaseNumber** (1 on most records; 0 on free extents; 2..17 on later edit states, see section 11) | [confirmed] |
| +8 | u16 | **ClassID** (section 4) | [confirmed] |
| +10 | u16 | **Version**: per-object serialization version (0, 7, 8, 10, 13, 14) | [confirmed] |
| +12 | u32 | **Size**: bytes that follow (payload + padding) | [confirmed] |

- The next header is at `off + 16 + Size`. The chain ends exactly at EOF in all 10 readable files (BOOKA: 162 records from 0x14 to EOF 346,828,800, checked by an independent walker `work\verify\walk.py`). **[confirmed]**
- ClassIDs seen in BOOKA: {0..11, 14}. Example BOOKA @0x130D6000: `e3010000 01000000 0e00 0a00 f0cf0500` = id 483, release 1, class 14, version 10, size 0x5CFF0.
- Exe `TObjectStorage.LoadFromFile` (VA 0x113C090) reads these 4 ints. It has error strings "Invalid ObjectNumber/ReleaseNumber/Version/ClassID/Size %d at %d", and Version and ClassID are checked against 0x8000.
- Example, E2 @0x2000: `02000000 01000000 07000000 f00f0000` = id 2, release 1, class 7, version 0, size 0xFF0.

### 2.3 Two physical layouts

| | packed | paged |
|---|---|---|
| used by | the 3 templates (`TCustomAlbumStorage.FSaveAsTemplate`) | all user projects and the .bak |
| record placement | back to back | every record fills a whole run of 4096-byte blocks |
| `Size` | exact payload length | capacity = `nblocks*4096 - 16`, zero padding after the payload |
| first record | at 0x14 | at 0x14, so its Size is `k*4096 - 0x24` (0x1FDC in BAK/E2/E1/BOOKA, 0xFDC in HAB) |
| tag | [confirmed] PB @0x14 size 0x40, @0x64 size 0x88; walk ends at 0x1399BE = file size | [confirmed] BAK, E2, E1, BOOKA, Y24, Y23, HAB; padding after the payload is zero in every live record (133/133 in BOOKA) |

- How a "save as template" chooses the packed layout was not tested. **[hypothesis]**

- The layout is **not** determined by FileVersion: P531 is v14 and packed. A reader should not need to know the layout, because walking by `Size` works for both. **[confirmed]**
- `pha_dump.py` reports "paged" when every record ends on a 4096 boundary.
- Continuation blocks have no header of their own, and records are not chained by block. **[confirmed]**

### 2.4 Free extents and tombstones

- **Free extent**: header `0,0,0,Size` (`TObjectStorage.WriteFreeBlock`, VA 0x11412F0). The old payload bytes stay in place (BOOKA @0x1092A000: 3,998 non-zero bytes in its first 4 KiB), so stale pixels can be recovered. The object header is overwritten, though, so stale objects cannot be identified by class (`work\critic\scan_free.py`). Adjacent free extents are always merged: no two are ever adjacent in BAK, E1, BOOKA, Y24 or Y23. **[confirmed]**
  - BAK @0x4000: a free extent of size 0x8FF0 that holds a stale copy of Sheet 5. The live copy is at @0x4F4000.
  - Y24 @0x14 and Y23 @0x14: free extents of size 0x2FDC. The Album record has moved to @0x1E373000.
- **Tombstone**: ObjectNumber ≠ 0, ClassID 0, ReleaseNumber ≥ 2. It marks the object as deleted from that release on. Example: Y24 id 895 has rel 2 = RTFBox @0x363000 and rel 3 = tombstone @0x381000. **[confirmed]** (same pattern in Y23 id 1142 and E1 id 494; BOOKA has none)
- No free list is stored on disk: the exe keeps `FFreeBlocks` in memory and has `PackFreeBlocks`. **[likely]**
- Free space never shrinks the file:

  | file | free extents | free bytes | file size |
  |---|---|---|---|
  | Y24 | 147 | 661,004,268 | 1.24 GB |
  | Y23 | 166 | ≈1.52 GB | 2.08 GB |
  | E1 | 43 | 202,510,336 | 338 MB |
  | BOOKA | 29 | 246,939,648 (71%) | 347 MB |
  | BAK | 4 | 3.3 MB | |
  | E2 | 0 | 0 | |

  [confirmed] via `pha_dump.py info`.

### 2.5 Reading algorithm

1. Read the preamble.
2. Starting at 0x14, read the 16-byte headers until EOF. That takes about 0.15 s even on the 2 GB file, which has about 800 records.
3. Index the records by `(ObjectNumber, ReleaseNumber)`.
4. Choose one record per object: **the highest ReleaseNumber ≤ preamble 0x10**; if that record is a tombstone, the object is deleted (section 11).
5. Start at the class-1 Album. `Album.Sheets` is the SheetList id (2 in every file).
6. Never assume an object's offset or that ids follow a rule: Sheet → PageList/LayerList ids are S-2/S-1 in old files and S+1/S+2 in P531. **[confirmed]**

---

## 3. Primitive encodings (`TObjectStorageWriter` / `Reader`)

| type | encoding | tag / citation |
|---|---|---|
| Integer, Cardinal, TColor, TAlphaColor | 4 bytes LE | [confirmed] |
| Boolean | **1 byte** | [confirmed] (byte-exact template decode) |
| SmallInt | 2 bytes | [confirmed] barcode P531 @0x82C6 |
| Double | 8 bytes IEEE | [confirmed] barcode Ratio = 2.0 |
| TRect | 4 × i32 L,T,R,B | [confirmed] |
| TPoint | 2 × i32 | [confirmed] |
| String | i32 byte length + **cp1252/ANSI** bytes, no terminator | [confirmed] E2 id 176 name contains `selecci\xF3n` |
| Bytes / Stream | i32 length + bytes | [confirmed] |
| object reference | u32 ObjectNumber, 0 = nil | [confirmed] |
| TFont | i32 FontVersion (=1), Charset, Color, Size (pt), String Name, Orientation, Pitch, Style | [confirmed] every Page: `1,1,0,10,"Arial",0,0,0` |
| TIEBitmap | u32 Format, i32 Size, Size bytes; empty = `fmt,0` (section 8) | [confirmed] |

---

## 4. Class IDs (`TCustomAlbumStorage.GetClassID`, VA 0x166EA30)

| ID | Delphi class | meaning | versions seen | tag |
|---|---|---|---|---|
| 1 | TAlbum | document header / product | 7 PB, 8 HAB, 10 FLP, 14 | [confirmed] |
| 2 | TSheet | spread (whole physical sheet) with thumbnail | 7, 10, 14 | [confirmed] |
| 3 | TPage | page rectangle inside a sheet | 7, 8 | [confirmed] |
| 4 | TFrameBox | photo frame | 7, 10, 13 | [confirmed] |
| 5 | TRTFBox | text box (WPTools) | 7, 10, 13 | [confirmed] |
| 6 | TBarCodeBox | barcode (`%ENVELOPENUMBER%`) | 7, 10, 13 | [confirmed] |
| 7 / 8 / 9 | TSheetList / TPageList / TLayerList | id lists | 0 | [confirmed] |
| 10 | TLayerImage | embedded original image file | 0 | [confirmed] |
| 11 | TImageBox | image layer (`%LOGO%`, `%PRODUCTMASK%`, clipart?) | 7, 10, 13 | [confirmed] |
| 12 | TFrame | decorative frame resource | — | class id from code; layout [hypothesis] |
| 14 | TFrameBoxMask | photo mask | 10 (BOOKA id 483) | [likely]: one real sample, decodes byte-exactly with the exe layout |
| 15 | TGradientBox | gradient background | — | class id from code; layout [hypothesis] |
| 16 | TBrushBox | pattern / brush background | — | class id from code; layout [hypothesis] |
| 18 | TCalendarBox | calendar | — | class id from code; layout [hypothesis] |
| 19 | TLayerShadow | drop shadow | — | class id from code; layout [hypothesis] |
| 20 | TProductMaskBox | product mask | — | class id from code; layout [hypothesis] (HAB's `%PRODUCTMASK%` is class 11) |

No class 12, 15, 16, 18, 19 or 20 record exists in any release of any of the 10 files.

IDs 13 and 17 are unused.

The current writer emits these versions: Album 14, Sheet 14, every layer 13, Shadow 13, FrameBoxMask 10, Page 8, lists/Frame/image 0 (BOOKA contains only these current versions). **Objects keep the version they were last written with.** BAK has v7 Sheets (9) and FrameBoxes (11) next to v14/v13 ones, and Y24/Y23 have 23 v7 Pages next to 31 v8 Pages. A decoder therefore needs the old layouts too: for each class, pick the highest layout version ≤ the record's Version. **[confirmed]**

---

## 5. Record layouts

All fields are i32 unless a type is given. "→ref" means an object reference.

### 5.1 Album (class 1)

v14, 24 ints = 96 bytes. **[confirmed]** P531 @0x14 (Size 96), E2 @0x14, BAK @0x14, Y24 @0x1E373000, BOOKA @0x14 (ID 38, 201×147 mm, 254 dpi, 2010×1470, 20/60/20, BackSize 110, CoverID 7, NumberOfPages 20, Sheets 2; identical to DB Products 38 "FotoLibro Plus 20x15" and to the window title "Fotolibro Plus 20x15, Tapa Acolchada").

| # | field | E2 | BAK | Y24 | meaning |
|---|---|---|---|---|---|
| 0 | ID | 38 | 7 | 7 | DB `Products.ID` [confirmed] (531 = P531 file name; 7 = "ProBook 19x19"; 38 = "FotoLibro Plus 20x15"; HAB 148 = Puzzle) |
| 1-2 | HORZSIZE, VERTSIZE | 201,147 | 190,190 | 190,190 | trimmed page size in mm [confirmed] (= DB Products) |
| 3-4 | PixelsPerInch, PixelsPerInchY | 254,254 | 254,254 | 254,254 | [confirmed]; HAB 300 |
| 5-6 | Width, Height | 2010,1470 | 1900,1900 | 1900,1900 | page size in px [confirmed] |
| 7-8 | PageNumberFirst, PageNumberLast | 1,0 | 1,0 | 1,0 | [likely] |
| 9-11 | NumberOfPagesMin/Max/Mul | 20,60,20 | 20,60,10 | 20,60,10 | [confirmed] = DB Products row |
| 12 | StyleID | 0 | 0 | 0 | [likely] |
| 13 | RequestImageEnhancement | 0 | 0 | 0 | [likely] |
| 14 | **BackSize** | 110 | 170 | 290 | **spine width in px** [confirmed] = gap between page −1 and page −2 = DB `Backsizes(CoverID, ID, NumberOfPages)` |
| 15 | PaperSize | 0 | 0 | 0 | [likely] |
| 16 | **CoverID** | 7 | 33 | 33 | DB `Covers.ID` [confirmed] (Cover 7 = 2100×1530, Cover 33 = 1990×1960 = cover page rects) |
| 17-21 | ColorID, CanvasFrameID, FoldID, OptionA, PaperSurface | 0… | 0… | 0… | [likely] names from exe |
| 22 | **NumberOfPages** | 20 | 20 | 50 | numbered inner pages, excluding the −3/−4 single pages [confirmed] |
| 23 | Sheets →ref | 2 | 2 | 2 | SheetList id [confirmed] |

Older layouts (from exe readers):
- **v7** (PB @0x14, 64 bytes, exact): `ID HORZ VERT PPI PPIY W H NumberOfPages PNFirst PNLast NPMin NPMax NPMul CoverID BackSize Sheets`. **[confirmed]**
- **v8** (HAB): v7 + StyleID before Sheets. **[confirmed]** (68 bytes)
- **v10** (FLP @0x14, 72 bytes, exact): v8 + RequestImageEnhancement. **[confirmed]**
- **v5 / v6 / v11 / v12 / v13**: see `pha_dump.py` ALBUM and `work\exe\record_orders.txt`. **[likely]**

The paged-file Album slot (0x1FDC bytes) is zero after byte 96. **[confirmed]** BAK, E2.

### 5.2 Lists (classes 7, 8, 9)

`u32 Count, Count × u32 ObjectNumber`. **[confirmed]**
- SheetList = book order. In E2 the user moved spread 52 (pages 7/8), and the page numbers follow the list order.
- LayerList = z-order (section 7.4).
- Example, E2 @0x2000: `n=13 [5,13,17,22,27,52,32,37,42,47,57,62,167]`.

### 5.3 Sheet (class 2), a spread

v14 **[confirmed]** (P531 @0x835B exact: 52 + 8 + 28396 + 12 = 28468; E2 @0x5000):

```
Width Height PixelsPerInch PixelFormat(5 = ie24RGB) AlphaColor(u32) BleedLeft BleedTop BleedRight BleedBottom
Rotation QuantityRequested ImageFillFlag PrintAspectRatioPAR Thumbnail:TIEBitmap Flags:u32 Pages→ref Layers→ref
```

- **v10** (FLP): the same without PixelsPerInch. **[confirmed]**
- **v7** (PB, BAK @0x10E000): `Width Height AlphaColor unk_i32(0) BleedL T R B Rotation Thumbnail Flags Pages Layers`. **[confirmed]** BAK id 16 = `3800,1900,0x00FFFFFF,0,30,30,30,30,0,[RAW 160x80],7,14,15`.

Field notes:
- Width/Height = the whole spread in px. A cover is back page + spine + front page; an inner spread is 2 × page width; the first and last sheets hold a single page on one half. **[confirmed]**
- Bleed in px: 60 on covers (= DB `Covers.Bleed`), 30 inside (3 mm at 254 dpi, = DB `Products.Bleed` 30). **[confirmed]** E2, E1, BOOKA, Y24, Y23, BAK, templates. The puzzle uses 12.
- AlphaColor: 0xFFFFFFFF or 0x00FFFFFF (white; all 13 BOOKA sheets); 0xFFFEFEFE on the Y24 and Y23 covers = library `Backgrounds\Colors\color14.xml` `$fefefe`. Probably the background colour. **[likely]** (never seen with a strong colour; test T06)
- Flags: 1 on the cover and the first/last single-page sheets, 7 on normal spreads (3 in some FLP sheets, 0 in two P531 sheets). Bit meanings are unknown (`TSheetFlags = set of 0..31`, no RTTI names). **[confirmed] values / [hypothesis] meaning**
- Thumbnail: TIEBITMAPRAW, 160 px wide, RGB with no alpha (160×57, 160×59, 160×76, 160×80). **[confirmed]**

### 5.4 Page (class 3)

v8 **[confirmed]** (P531 exact, E2 @0xC000):

```
Number Left Top Right Bottom MarginLeft MarginTop MarginRight MarginBottom Rotation PageNumberPosition
PageNumberAlignment PageNumberFormat:String("%1") Font:TFont Category Flags:u32
```

**v7** (PB @0x902C exact, BAK @0x15000) is the same **without the 4 margins**. The exe v7 reader lists a LogFont, but no LogFont bytes are present (PB decodes byte-exactly without it). **[confirmed]**

| field | meaning | tag |
|---|---|---|
| Number | −1 back cover, −2 front cover, −3 first single page, 1..N numbered pages, −4 last single page | [confirmed] all files |
| L,T,R,B | page rectangle inside the sheet, in sheet px | [confirmed] |
| Margins | 100 px (10 mm), probably a safe area | [likely] |
| Category | **1 front cover, 2 back cover, 3 first single page (front endpaper side), 4 inner page, 5 last single page.** Same codes as the layout-file page kinds and the Style XML `Category` | [confirmed] 8 files + library |
| PageNumberPosition/Alignment/Format/Font | page-number settings. Position 0 = none: BOOKA shows "Paginación: Ninguna" and every BOOKA Page has position 0, format `%1`, font Arial 10 | [confirmed] for 0 = none; other values [hypothesis] (DB PageNumberStyles: Centrada pos 2 align 0, Exterior pos 2 align 1; test T19) |
| Flags | 0 everywhere | [confirmed] value |

- Odd numbers sit on the left half of a spread, even numbers on the right. −3 is the right half of sheet 2; −4 is the left half of the last sheet. **[confirmed]**
- Book structure is always cover(−1,−2), (−3), (1,2) … (N−1,N), (−4). P531 has no cover. **[confirmed]**

| file | sheets | Album.NumberOfPages | page records | spine (BackSize) |
|---|---|---|---|---|
| PB | 33 | 60 | 64 | 330 |
| FLP | 33 | 60 | 64 | 190 |
| P531 | 18 | 32 | 34 | 0 (no cover) |
| BAK | 13 | 20 | 24 | 170 |
| E2 / E1 / BOOKA | 13 | 20 | 24 | 110 |
| Y24 / Y23 | 28 | 50 | 54 | 290 |

- Spine width: ProBook (Cover 33) = 90 + 4·NumberOfPages px (170 @20, 290 @50, 330 @60). FotoLibro Plus (Cover 7) = 70 + 2·NumberOfPages (110 @20, 190 @60). Both equal DB `Backsizes`. **[confirmed]**
- Cover page size comes from DB `Covers` (1990×1960 for a 190 mm book, 2100×1530 for 201×147). **[confirmed]**

### 5.5 Common layer part (classes 4, 5, 6, 11, 15, 16, 18, 20)

v9+ (records v10, v13) **[confirmed]** (FLP exact, E2 @0x2E1000, Y24):

```
Name:String Left Top Right Bottom Width Height Rotation AlphaColor:u32 Transparency RenderOperation
Bitmap:TIEBitmap Flags:u32 Shadow→ref Modified:Bool
```

**v7** (PB exact, BAK @0xAB000) is the same without `Shadow`. v5 also lacks Width/Height (code only). **[confirmed]** v7 / **[likely]** v5.

| field | meaning | tag |
|---|---|---|
| Name | photo: **original file path** on the author's PC (cp1252), e.g. E2 id 176 `C:\Users\<author>\Pictures\<folder>\IMG20200101120000.jpg`. Reserved layers: `%BACK%`, `%LOGO%`, `%ENVELOPENUMBER%`, `%PRODUCTMASK%`. Otherwise "" | [confirmed] |
| Left,Top,Right,Bottom | **axis-aligned bounding box** of the layer in sheet px; may extend past the sheet into the bleed (e.g. −30..3830) | [confirmed] |
| Width, Height | **unrotated** layer size in px. Exception: for a product-mask ImageBox (HAB `%PRODUCTMASK%`, id 8) Width/Height = 300×217 = its bitmap size, while the bbox is 2079×1476 | [confirmed] for photo, text and barcode layers |
| Rotation | degrees about the bbox centre; 0, 5, 10, 90 seen | [confirmed] |
| AlphaColor | 0xFFFFFFFF / 0x00FFFFFF / 0x00000000; probably the frame background | [likely] |
| Transparency | 255 everywhere (0..255, 255 = opaque per exe RTTI; the CAPAS "opacidad" dial is 0-255 and shows 255 for BOOKA 176) | [confirmed] value / [likely] meaning (test T17) |
| RenderOperation | 0 everywhere (TIERenderOperation ielNormal) | [confirmed] value |
| Bitmap | cached render of the layer (section 8) | [confirmed] |
| Flags | layer flag bits (section 7.5) | [confirmed] |
| Shadow | LayerShadow id; 0 in every sample, all releases, all files | [confirmed] value; non-zero case untested (T16) |
| Modified | 0 everywhere | [confirmed] value |

The bbox is the rotated w×h frame's bounding box:
- FLP id 188: 925×629 rotated 10° gives 1020.2×780.1; the stored bbox is 1020×780.
- FLP id 365: 900×1296 rotated 5° gives 1009.6×1369.5; stored 1010×1370.
- 90° layers store Width/Height swapped relative to the bbox (E2 id 425: bbox 320×1960, W×H 1960×320; BOOKA id 425 the same).
- **[confirmed]** (FLP id 188 @0x5BE4E, FLP id 365 @0xEB22B, E2 id 425 @0x1D42000, BAK %LOGO% @0xF000: bbox 60×183, W×H 183×60; no violation in E1, E2, BOOKA, Y24, Y23, BAK, FLP, PB)

To reconstruct a layer: centre = bbox centre, size = Width×Height, rotation = Rotation. Positive rotation is **counter-clockwise on screen**. **[confirmed] for 90°** on two files: the E2 id 425 and BOOKA id 425 rasters read bottom-to-top, and FotoLibro's own preview of BOOKA (`screenshots\full-screen-preview-with-nav-buttons.png`) shows the spine text reading bottom-to-top at sheet y ≈694..1051, where the BOOKA 425 render (rel 12) puts it (y 687..1057). The 5°/10° FLP frames are placeholders, so the sign is untested for small angles (test T03).

### 5.6 FrameBox part (class 4, photo frame), after the common part

v10+ (records v10, v13) **[confirmed]** (FLP exact, E2, E1, Y24, Y23):

```
FrameRef→ref(ImageData) Mask→ref(FrameBoxMask) Border Trim:TRect FrameAutoRotate:Bool FrameRotation ImageFillFlag
Red Green Blue Contrast Saturation Monocrome:Bool Negative:Bool RequestImageEnhancement LowResInfo TrimInfo:Bool
```

v5 layout (used by v7 records, PB exact, BAK id 172): the same **without RequestImageEnhancement**. **[confirmed]**

| field | values seen | meaning | tag |
|---|---|---|---|
| FrameRef | ImageData id (E2 176 → 479) | original photo | [confirmed] |
| Mask | 0, except BOOKA 454 → 483 (a class-14 FrameBoxMask @0x130D6000) | FrameBoxMask id | [likely] (one file only, but the reference resolves to a class-14 record and the render alpha matches the mask) |
| Border | 0 everywhere | border width? | [hypothesis] (test T15) |
| **Trim** | (0,0,0,0) or a rect such as E2 186 (286,0,4285,2999) | **crop in source-image px, R/B inclusive**; all zero = whole image (section 7.6) | [confirmed] |
| FrameAutoRotate, FrameRotation | 0 | image rotation inside the frame | [likely] |
| ImageFillFlag | 1 everywhere | fill mode (1 = cover-fill?) | [hypothesis] |
| Red, Green, Blue, Contrast, Saturation | 0; Y23 has one photo with 43,43,43, Contrast 4, TrimInfo 1 (this is the "2b 2b 2b 04" tail variant reported earlier) | colour adjustments | [confirmed] values / [likely] meaning |
| Monocrome, Negative | 0 | B&W / negative effects | [likely] |
| LowResInfo | 4 normally, 3 on 2 Y23 photos, 0 on empty frames, **1 on BOOKA 176** (a 420×468 px source stretched to 1528×1146 px, ≈70 dpi; probably the red dot in `main.png`) | resolution quality level, lower = worse | [likely] |
| TrimInfo | 0 mostly; 1 on Y23 once and on BOOKA 487/489, whose Trim extends past every image edge (zoom-out, e.g. 487 src 5120×3840, Trim (−579,−434,5699,4274)). But E2 has out-of-image Trims with TrimInfo 0 | | [hypothesis] (test T04) |

Empty placeholders have Name "", Flags 0x3D (InvalidContent set), Bitmap fmt 0 size 0, and FrameRef 0. **[confirmed]**

### 5.7 RTFBox part (class 5, text)

v9+ **[confirmed]** (FLP exact, E2 @0xE000 / id 172, BAK id 448):

```
MarginLeft MarginTop MarginRight MarginBottom Alignment Data:Bytes(WPTools markup) unk_rotation Transparent:Bool PageCount
```

The v5 layout (v7 records, PB exact) lacks PageCount. **[confirmed]**

- Margins: 0, 5 (spine text) or 60. Alignment, unk_rotation (the exe reader passes it to a Rotation setter): 0 everywhere, so the visible rotation is always the layer Rotation. Transparent: 1. PageCount: 1 (0 when empty). All 17 BOOKA RTFBox records (all releases) decode with no tail.
- **Fonts live only in Data** (section 9). `TRTFBox.FFont` is not serialized. **[confirmed]**

### 5.8 BarCodeBox part (class 6)

**[confirmed]** (P531 @0x82C6 exact, BAK @0x34000, E2):

```
Angle AlphaBackground:u32 BandWidth Barcode:i16 Checksum:Bool AlphaColorBar:u32 LineWidth Ratio:Double Slope:i16 Space:TPoint Transparent:Bool Value:String
```

- Values seen: 0, 0xFFFFFFFF, 6, 8 (3 in BOOKA), 0, 0xFF000000, 3, 2.0, 0, (0,0), 0.
- Value: P531 "1234567890" (template), BAK "B0123456789C", E2 "2506560036", BOOKA "2579050036" in the current release 15 (release 1 had "2578990036", release 13 "2579000036"). The value is rewritten during editing sessions, which makes it a handy marker of the release history.
- This is the print-lab envelope number. **Ignore it on import.**

### 5.9 ImageBox part (class 11)

`Image→ref(ImageData)` **[confirmed]** (PB/FLP exact, E2, BAK).
- `%LOGO%`: the common Bitmap is fmt 1 (TIFF). Its size is 0 in E2/Y24/E1/BOOKA (BOOKA id 9 @0xF000: v13, Image 0, rot 90, flags 0xA5), where the app supplies the logo. In BAK it holds a 60×183 PackBits RGBA TIFF, and Image = 447 → a 1500×600 PNG ImageData (BAK @0x1E4000).
- HAB `%PRODUCTMASK%` is also class 11 (flags 0x1A2), with a 300×217 TIFF and PNG ImageData 9.

### 5.10 ImageData (class 10)

`FileType:i32, Data:Bytes` = the **original image file, byte for byte**. **[confirmed]**
- FileType 3 = JPEG (E2 @0x5077000: `03000000 29d10700 ffd8ffe0…JFIF`).
- FileType 8 = PNG (BAK id 447, HAB ids 9 and 10).
- These match ImageEn `TIOFileType` (ioJPEG 3, ioPNG 8). [likely] for the names
- The original EXIF is preserved: E2 id 479 has DateTimeOriginal 2020:01:01 12:00:00, matching the file name IMG20200101120000.jpg. Each photo's FrameRef points to its own ImageData: 10/10 in E2, 65/65 in Y24, 11/11 in BOOKA, all distinct. **[confirmed]**
- **Not resized:** all 11 BOOKA ImageData payloads are md5-identical to the same-named files in `<FotoLibro projects>\fotos_bookA\` (including the 4.39 MB `IMG_20210424_151224.jpg`). **[confirmed]**
- The same source file used twice is stored twice: `06_COLOR.jpg` is ImageData 475 (rel 1, used by FrameBox 448) and 490 (rel 9, used by FrameBox 489). Deduplicate by hash on import.

### 5.11 FrameBoxMask (class 14) [likely]

v10: `Name:String FileType:i32 Stream:Bytes`. One sample, BOOKA id 483 @0x130D6000, decodes byte-exactly: 4+72 (Name) + 4 + 4 + 380,824 = 380,908 = used bytes.
- Name = the mask's path in the author's library: `C:\Users\<author>\AppData\Roaming\FotoPrix\FotoLibro\Masks\H\Mascara07H.tif`.
- FileType 1 = TIFF (ImageEn file type). Stream (@0x130D6064) = a little-endian 3000×2000 8-bit grayscale LZW TIFF with Photoshop metadata. **It is the library file byte for byte**: its SHA-256 (a0450a98…9b22) equals the hash of DB `FileResources` 41501 `Masks\H\Mascara07H.tif` (FileSize 380,824).
- Semantics: white = photo visible. The mask is stretched to the frame's Width×Height. The cached render of FrameBox 454 is an RGBA PackBits TIFF whose alpha equals the stretched mask (mean error 0.4/255, `work\critic\mask_check.py`).
- The DB mask library also has 815 `.mask` resources (FileType 10003). For those the stream is presumably the `.mask` file (`TLayerMask` per exe: FileVersion, Width, Height, Flags, FrameRect, BoundsRect, BitmapMargins, ImageCount, Bitmap, Alpha; perhaps the `.mask@AB` container of library-format.md §2.3). **[hypothesis]**, no sample.
- `pha_dump.py pages` reports the mask under `mask_object` (with `stream_magic` and dimensions); `images` extracts it as role `mask` (`.tif` + PNG).

### 5.12 Code-only classes (no sample in any file) [hypothesis]

The layouts below come from the exe writer code only and have never been checked against bytes.

| class | layout (current writer) |
|---|---|
| 12 Frame | `FileName:String FileType Stream→ref Width Height` |
| 15 GradientBox | layer + `Count, Count×(Position, AlphaColor), Direction` |
| 16 BrushBox | layer + `Brush:TIEBitmap` |
| 18 CalendarBox | layer only (calendar data not saved) |
| 19 LayerShadow | `AlphaColor Angle Distance Radius Transparency Visible:Bool` |
| 20 ProductMaskBox | layer + `BitmapMargins:TRect` |

`pha_dump.py` decodes these and dumps anything it cannot decode as `unk_*` hex.

---

## 6. Units and coordinates

- **Every coordinate is in sheet pixels at `Album.PixelsPerInch`.** All photobooks use 254 dpi, so **1 px = 0.1 mm exactly**. **[confirmed]**
  - Templates, BAK, E1, E2, Y23, Y24 all use 254; HAB (puzzle) uses 300.
  - DB `Products`, the layout files and `Frames\*.xml` (`LOGPIXELSX 254`) agree.
- Origin is the top-left of the sheet (spread); y points down. Page rects and layer bboxes share this space. **[confirmed]**
- The named products are smaller than their names: "20x20" = 190×190 mm, "20x15" = 201×147 mm. **[confirmed]** (DB Products)

## 7. Semantics

### 7.1 Spreads, covers, spine [confirmed]

- **Cover sheet** = back page (−1, Category 2) at x 0..CW, then spine `BackSize`, then front page (−2, Category 1). CW×CH = DB `Covers` size.
  - Example, Y24: 4270×1960 = 1990 + 290 + 1990.
  - Example, BOOKA: 4310×1530 = 2100 + 110 + 2100 (page −1 at 0..2100, page −2 at 2210..4310).
- The reserved spine text (`%BACK%`, RTFBox, rotation 90) and `%LOGO%` (rotation 90) are centred on the spine.
- **The visible spine title is not always `%BACK%`.** In BOOKA `%BACK%` is empty (Data length 0) and the title "SUMMER HOLIDAYS" is a separate unnamed RTFBox (id 425, rot 90, flags 0xBC, Komika Text 18 pt bold) that overhangs the spine (bbox 2078,−103..2398,1857). The spine also holds a user photo (FrameBox 489, the "66" candles). An importer must take every layer that lies on the spine, named or not. **[confirmed]** (BOOKA; E2's id 425 is the same pattern)
- **Inner sheets** = 2 × page width × page height (4020×1470, 3800×1900).

### 7.2 Thumbnails

Each Sheet carries a 160-px thumbnail rendered by FotoLibro. This is a useful ground truth for checking a re-render. **[confirmed]**

### 7.3 Cached layer renders

Every layer's Bitmap is its final look at print resolution: the photo already cropped, masked and resampled to the bbox size, the text already rendered. The importer can fall back to it when an effect cannot be reproduced. **[confirmed]**
- For rotated layers the raster is already rotated to the bbox size (BAK %BACK% bbox 60×1410, raster 60×1410; BOOKA 425 bbox 320×1960, raster 320×1960). **[confirmed]**
- Compositing the renders at their bboxes reproduces FotoLibro's sheet thumbnails: BOOKA spread 2 (layers 176 TIFF + 428 RAW) gives MAE 1.75 against the stored 160-px thumbnail vs 20.86 for a blank sheet; BOOKA cover 0.71, last sheet 0.80 (`work\verify\compose.py`). **[confirmed]**
- Exception (puzzle only): the HAB `%PRODUCTMASK%` bitmap is 300×217 for a 2079×1476 bbox and is scaled up when drawn.
- Masked photos: the render is RGBA with the mask already in the alpha (BOOKA 454).

### 7.4 Z-order

**LayerList order, first = bottom.** **[confirmed]**
- Y24 spread 21: element 529 (@0x12DBD000) is drawn over 519 (@0x24CD7000) in the thumbnail.
- Y24 spread 51: 592 (@0x21387000) over 589 (@0x7B52000).
- Numeric check (`work\verify\compose_raw.py`): compositing Y24 renders in list order vs reversed order against the stored thumbnail gives MAE 10.57 vs 16.91 (spread 9), 11.26 vs 11.96 (spread 3), 10.77 vs 11.50 (spread 11).
- BOOKA release 7 inserted the newly added frame 489 at the **start** of LayerList 4, i.e. at the bottom, under the spine text.
- Layout files show the same rule.
- How "bring to front / send to back" interacts with the StayOnTop (0x80) / StayOnBottom (0x200) flags is untested (test T18b).

### 7.5 Layer Flags (u32)

Bits from the `TLayer.get_*` getters (VA 0x1675840..0x1675BB0). **[confirmed]**

| bit | 0x01 | 0x02 | 0x04 | 0x08 | 0x10 | 0x20 | 0x40 | 0x80 | 0x200 |
|---|---|---|---|---|---|---|---|---|---|
| name | InvalidContent | Locked | Selectable | Movable | Resizable | Visible | Background | StayOnTop | StayOnBottom |

| value | bits | where seen |
|---|---|---|
| 0x3C | Selectable, Movable, Resizable, Visible | filled photo, normal text |
| 0x3D | 0x3C + InvalidContent | empty placeholder |
| 0xBC | 0x3C + StayOnTop | cover title text |
| 0xA5 / 0xA4 | fixed `%BACK%` / `%LOGO%` (not movable) | |
| 0xA2 | Locked, Visible, StayOnTop | barcode |
| 0x264 | Background + StayOnBottom | HAB photo |
| 0x1A2 | includes unknown bit 0x100 | HAB `%PRODUCTMASK%` |

BOOKA uses the same values (0x3C photos and text, 0xBC cover and spine titles, 0xA5 `%BACK%`/`%LOGO%`, 0xA2 barcodes, 0x3D for the empty frame 489 in rel 7/8). The bit names come from the exe; no lock/hide test was run, so the UI meaning of each bit is [likely].

### 7.6 Photo crop (FrameBox.Trim) [confirmed]

- Let C = Trim. If Trim is all zero, C = the whole image (0, 0, W−1, H−1). R and B are inclusive, and C has the source aspect ratio.
- The frame shows the **centred cover-fit of the frame aspect (Width/Height) inside C**. C may extend past the image edges, which is a pan; zoom = W / C.width.

```
cw=R-L+1; ch=B-T+1; fa=Width/Height
if cw/ch > fa: vh=ch; vw=ch*fa  else: vw=cw; vh=cw/fa
visible = centred on C's centre
```

- Verification: the cached render was matched against a decode of the original (`work\pages\match.py`). E2 186, 190, 456, 176 and 182, and Y24 812, match to within 1-6 px (table in `work\pages\notes.md` §6). `pha_dump.py pages` outputs this as `crop.visible_src_window`.
- Second-file check (BOOKA, progressive JPEGs, so by visual landmarks): FrameBox 182, Trim (−696,−879,2731,3447), window (−696,−0.7,2732,2569.7). The left hand at source (470,1851) is predicted at render (526,836) and seen at ≈(525,830); the right foot at source (1648,1660) is predicted at (1058,749) and seen at (1058,750). FrameBox 176 (zero Trim, portrait source in a landscape frame) shows the predicted centred cover-fit, window (0,76.5,420,391.5), which crops the bottom of the illustration. **[confirmed]**
- Whether the IMAGEN zoom/pan and the Editar Imagen "Encuadre" crop both write Trim is untested (tests T04a-c). ImageFillFlag is always 1 (fit vs fill untested, T04d).
- EXIF orientation ≠ 1 has not been tested: no file contains such a JPEG (BOOKA's are all 1 or untagged). **[hypothesis]**: the orientation is applied before the crop (test T22 with `samples\assets\calib_exif6.jpg`).

---

## 8. Images

### 8.1 TIEBitmap container (layer Bitmap, Sheet Thumbnail)

`u32 Format, i32 Size, data`. Format values (ImageEn file types):

| Format | meaning | tag |
|---|---|---|
| 0 | none | [confirmed] |
| 1 | TImageEnIO stream: seen as little-endian TIFF (`II*`), PackBits, RGB (3 samples) or RGBA (4 samples) | [confirmed] |
| 3 | JPEG | [confirmed] |
| 8 | PNG | [confirmed] |
| 10001 (0x2711) | ImageEn RAW `TIEBITMAPRAW` | [confirmed] |

**A reader must handle both RAW (10001) and TIFF (1) for every layer class.** Do not infer the encoding from the layer class or the size. **[confirmed]**
- Photos: E2, E1, Y24 and Y23 store every FrameBox render as RAW (up to 15.2 MB in Y23). But in BOOKA, 10 of the 11 FrameBox renders in the current view are PackBits TIFF (e.g. 176 @0xA9C5000, 1528×1146, RGB; 182, 1547×1160 = 844,322 B as TIFF, while E2's same-size id 182 is a 7.2 MB RAW). Masked 454 is RGBA TIFF. The one RAW is 489, added in a later release.
- The same object can switch encoding between releases: BOOKA 487 is TIFF 2040×1530 in rel 1, RAW 1709×1185 (8,105,477 B) in rel 2, TIFF 1787×1270 in rel 3.
- Text and barcodes: RAW when the RAW size would be below 4 MiB, TIFF above. This fits all files including BOOKA (442 and 443 are TIFF, as RAW they would be 4.84 / 4.31 MB; 429 is RAW at 3.85 MB) and exe `WriteTIEBitmap` `cmp eax,0x400000` (VA 0x1138A63). **[likely]** as a rule for text; the photo rule is unknown.
- The 60×183 `%LOGO%` in BAK is a TIFF.

### 8.2 TIEBITMAPRAW payload [confirmed]

All 436 bitmaps across 8 files have an identical header; the length formula holds for every one. BOOKA adds 26 more RAWs (all releases) with the same single `0x1D..0x4A` value and a valid length; their PNGs match FotoLibro's preview (no colour swap, no flip).

| off | content |
|---|---|
| 0x00 | `TIEBITMAPRAW` + 8 zero bytes |
| 0x14 | u32 width |
| 0x18 | u32 height |
| 0x1C | u8 pixel format (always 5 = ie24RGB) |
| 0x1D..0x4A | constant bytes: `00 00 01 00…` with u32 0x20 at 0x47 |
| 0x4B | pixel rows: **top-down, B,G,R order**, stride `(3w+3) & ~3` |
| then | u8 hasAlpha |
| if hasAlpha = 1 | 8-bit alpha plane, top-down, stride `(w+3) & ~3`, then u8 = 1 exactly when every alpha value is 255 |

- Size = `0x4B + stride·h + 1 [+ astride·h + 1]`.
- Photos carry a fully opaque alpha plane. Text renders are black RGB with the glyphs in the alpha plane. Thumbnails have no alpha.
- Example, E2 id 182: 1547×1160 = 7,182,797 bytes.
- Channel order and orientation were checked against FotoLibro's own thumbnails: error 8-24 versus 16-57 with red/blue swapped and 45-95 flipped (`work\images\check_thumb.py`).

### 8.3 What exists where

- Sheet thumbnails: RAW 160 px, no alpha (BOOKA: 160×57 cover, 160×59 inner).
- Photo layers: RAW **or** TIFF render plus the original JPEG/PNG in ImageData.
- Masked photo: RGBA render plus the original plus the FrameBoxMask stream (grayscale TIFF in BOOKA).
- Text: RAW or TIFF render plus WPTools.
- Barcode: RAW.
- `%LOGO%`: TIFF (often empty) plus an optional PNG ImageData.
- Templates contain only thumbnails (33 / 33 / 18). **[confirmed]**
- **No background image, clipart, decorative frame, gradient, brush or shadow object exists in any release of any readable file.** Their encoding is known only from exe code (section 5.12). User photos used as backgrounds or decorations are plain FrameBoxes (BOOKA 452 full-spread banner, 454 `Fondo_negro.jpg`, 489 the "66"). The page background is only `Sheet.AlphaColor`. **[confirmed]**

### 8.4 Extraction

```
python tools\pha_dump.py images FILE OUTDIR
```

- RAW is written as PNG, RGBA when the alpha plane is not fully opaque.
- TIFF is written as `.tif` plus a decoded PNG.
- JPEG and PNG originals are copied byte for byte.
- `index.csv` lists the role, ids, release, `selected` (1 = the copy the release view uses), offsets, dimensions, md5, the frame link, Trim, source path and EXIF.
- `--all-releases` also extracts the older copies; `--free` recovers stale images from free extents and old releases.

---

## 9. Text (WPTools 6 markup in RTFBox.Data) [confirmed]

Data is cp1252 text, for example:

```
<!WPTools_Format V=610/>            (518 in older objects)
<StandardFont wpcss="CharFont:'Arial';CharFontSize:1100;"/>
<GlobalPageFormat wpcss="landscape:0;paperw:10828;paperh:1814;margr:0;..."/>   (present in V=610)
<numberstyles></numberstyles><stylesheet></stylesheet>
<cs nr=1 wpsty=[[CharFont:&#39;Komika Text&#39;;CharFontSize:3600;CharColor:clBlack;]]/>
<div cs=1 wpsty=[[Alignment:1;]]><c nr=1/>LA FAMÍLIA DE LA MÈRIDA</div>
```

- `<cs nr=N wpsty=[[…]]/>` defines character style N. A definition can appear **before** the first `<div>` (BOOKA 434: `<cs nr=1 wpsty=[[CharFont:'Komika Text';CharFontSize:4800…]]/><div cs=1 …><c nr=1/>VEURE…`). `<c nr=N/>` switches the current run to style N; before the first `<c>`, the div's `cs=N` applies, and `StandardFont` is the base under every style. Each `<div>` is a paragraph. Entities are HTML (`&#39;`); `&#10;` is a soft line break inside a paragraph (BOOKA 447). **[confirmed]**
- Paragraph `Alignment`: absent or 0 = left (BOOKA 428, matching the screenshot), 1 = centre, 2 = right (BOOKA 447). The justify code is unknown. **[likely]** (test T05b)
- `CharFontSize` is in **1/100 pt** (3600 = 36 pt; BOOKA 428 has 4800 and the FotoLibro editor shows "48"). **[confirmed]**
- `CharColor` uses Delphi colour names (`clBlack`, `clWindowText`, `clWhite`, `clGray`). How a custom RGB colour is written is unknown (test T05). Other keys: `CharCharset`.
- **Bold/italic/underline/strikeout**: `CharStyleMask` says which style bits the run sets and `CharStyleON` which are on, in Delphi `TFontStyles` order: 1 bold, 2 italic, 4 underline, 8 strikeout. `CharStyleMask:15;CharStyleON:1` = bold: BOOKA 428 shows as bold Komika Text in the screenshot and the editor (and `AD\Fonts\KOMTXTB_.ttf` exists). Bit 1 = bold is **[likely]** (one file); the other bits are **[hypothesis]**. E1/E2 ids 442, 443, 446 use `CharStyleON:3` (bold + italic by this table); a glyph-slant measurement on their renders was inconclusive, because Komika Text is slanted anyway (`work\finalize\slant.py`). Test T05b.
- **`paperw`/`paperh` are unreliable; always use the layer Width/Height for geometry.** They are twips and sometimes equal the layer size × 1440/254 (E2 id 172: 1910×320 px → 10828×1814), but they go stale when a box is resized. Agreement of both values (`work\finalize\out\`): E1 13/14, E2 11/14, BAK 1/1, **BOOKA only 4/12** (current view). Mostly `paperh` disagrees: BOOKA 428 is 1548×343 px, but 7342×3487 twips = 1295×615 px. The cached renders are always Width×Height. **[confirmed]**
- Fonts used (from a markup scan):

  | font | files |
  |---|---|
  | Nexa Heavy | Y23, Y24, BAK |
  | Komika Text | E1, E2, BOOKA (all 12 BOOKA boxes; bold, sizes 18/20/36/48 pt) |
  | Arial, Verdana, Tahoma | various (often only as `StandardFont` or in empty paragraphs) |

  Nexa Heavy is not a FotoLibro font; see library-format.md §7.
- `pha_dump.py pages` returns `text.paragraphs[].runs[]` (text, the raw `style`, and `effective` = font, size_pt, color, bold, italic, underline, strikeout after the StandardFont/div/`<c>` resolution), `plain_text`, `fonts` (family, sizes, variants such as "bold") and the raw `markup`. Before the final pass the tool dropped `<cs>` definitions placed before the first `<div>` and so returned empty `fonts` for 1 BOOKA, 6 E1, 5 E2, 16 Y24 and 34 Y23 boxes (counts from `work\verify\fonts.py`). This is fixed: in the final re-run (templates, BAK, E2, E1, BOOKA) no box with text has an empty font list.

## 10. Reserved layer names (placeholders) [confirmed]

| name | class | where | meaning / import advice |
|---|---|---|---|
| `%BACK%` | 5 RTFBox, rot 90, flags 0xA5 | cover spine | spine text ("Inserte el texto del lomo aquí" in templates). **May be empty** (BOOKA): then the visible spine text is an unnamed rotated RTFBox (section 7.1). Import it only if it has text |
| `%LOGO%` | 11 ImageBox, rot 90 | spine bottom | FotoPrix logo; drop or replace |
| `%ENVELOPENUMBER%` | 6 BarCodeBox | back cover corner | lab envelope barcode; drop |
| `%PRODUCTMASK%` | 11 ImageBox | HAB (puzzle) only | product outline mask |

`%COVERFRAME01%` / `%LOCALPRODUCTCODE%` appear only in layout files and the exe.

## 11. Releases (edit history) and which copy to import

**Import rule [confirmed on BOOKA against the UI; consistent with E1, Y24, Y23]: for every object take the copy with the highest ReleaseNumber ≤ preamble 0x10. If that copy is a tombstone, the object is deleted.** This is `pha_dump.py --release current`, now the default. Release 1 is the **oldest** copy, not the saved state. (The previous version of this section said the opposite; see section 13 item 8.)

- Most records have ReleaseNumber 1. E1, Y24 and Y23 hold a few copies with release 2..5 plus tombstones; BOOKA holds releases 1..17 (header 0x10 = 17). Each later release stores only the objects that changed. **[confirmed]**
- Evidence that higher = newer and that the highest is what FotoLibro shows (BOOKA; the screenshots were taken at 16:41 and the file was last written at 16:48):

  | object | release 1 | later releases | FotoLibro screenshot |
  |---|---|---|---|
  | LayerList 4 (cover) | [8,9,172,174,425] | rel 7: [**489**,8,9,172,174,425] | the "66" candles photo is on the spine |
  | FrameBox 489 | absent | rel 7 empty frame (flags 0x3D); rel 8 moved; rel 9 photo 06_COLOR.jpg (ImageData 490, rel 9); rel 11 resized to 207×215 at (2054,1235) | present at that place |
  | RTFBox 447 | "ANIVERSARI DE PERE PARERA…", 28 pt | rel 4 "66è ANIVERSARI…"; rel 5 20 pt; rel 6 box 1853×312 | "66è…" |
  | RTFBox 425 (spine title) | bbox (2081,−219,2401,1741) | rel 12 (2078,−103,2398,1857) | text at sheet y ≈694..1051, matching rel 12 (y 687..1057), not rel 1 (116 px higher) |
  | BarCodeBox 169/174 | "2578990036" | rel 13 "2579000036", rel 15 "2579050036" | "2579050036" |
  | cover thumbnail (Sheet 5) | no "66" | rel 16 shows the "66" | |

  Envelope numbers only grow, which also orders the releases in time. Rel 1 → max differs in 9 objects plus 2 that exist only in later releases (489, 490); `pha_dump.py info` prints this as "view vs release 1".
- E1, Y24 and Y23: release 1 and the highest release give structurally identical trees (they differ only in re-rendered thumbnails, barcodes and a transient text box, Y24 id 895 rel 2, tombstoned in rel 3), so for those files the choice does not change the import.
- Undo/redo is not understood yet: whether undone edits stay in the file as higher releases (which would make "highest" wrong after an undo), whether unsaved edits are written, and how saving changes 0x0C/0x10 are open. The exe has `IsCurrentRelease`, `CanUndo`, `CanRedo` and `FreeReleaseFromEx`. **[hypothesis]** until tests H1-H4 in `test-plan.md` are done. If they show that 0x0C or 0x10 marks the current release after an undo, change `PhA.release_limit()` in `pha_dump.py`.
- `--release base` (release 1 only), `--release max` and `--release N` remain available for comparison.

## 12. Per-file facts

| file | FileVersion / layout | objects | notes |
|---|---|---|---|
| PB | 7 / packed | 204 records | all v7 objects, 34 empty frames, 33 thumbnails |
| FLP | 10 / packed | 316 | 146 empty frames; 9 rotated 5°/10° frames |
| P531 | 14 / packed | 91 | no cover, no layers except 1 barcode |
| BAK | 14 / paged | 85 + 4 free | contents [confirmed]: 13 sheets, 20 numbered pages, v7 empty frames sharing ids 5, 12, 16 … with the PB-based 2024 book, cover title "FAMILY / 2024" (Nexa Heavy), no photos, 1 PNG. **That is why it is 6.9 MB.** Not a usable backup of 2024.PhA. That it is an early snapshot written when the book was first saved (i.e. how and when FotoLibro writes `.bak` files) is [hypothesis]: testing it needs FotoLibro to write a new `.bak` |
| E2 | 14 / paged | 103, 0 free | 10 photos, 15 text boxes, compact |
| E1 | 14 / paged, release 3 | 112 + 43 free + 1 tombstone | 12 photos, 15 texts |
| BOOKA | 14 / paged, release 17 | 133 + 29 free | "Fotolibro Plus 20x15, Tapa Acolchada", 20 pages, 13 spreads. Current view: 11 photos (10 TIFF renders, 1 RAW), 12 text boxes (Komika Text bold), 1 mask, 2 barcodes. 347 MB = 246.9 MB free (71%) + 35.4 MB live FrameBox records + 27.4 MB RTFBox + 25.8 MB old-release copies + 9.7 MB JPEGs + 0.38 MB mask. Matches every item of the `ui-reference.md` §6 ground truth in the current view (section 11) |
| Y24 | 14 / paged, release 5 | 320 + 147 free | 65 photos, 39 texts. 1.24 GB = 661 MB free + 401 MB FrameBox renders + 109 MB JPEGs + 63 MB text renders |
| Y23 | 14 / paged, release 3 | | 66 photos, 42 texts. **Made from a copy of 2024.PhA** [confirmed]: 102 records sit at identical offsets with identical headers in both files, all 90 live ones among them have byte-identical first 64 KiB, and 188 ObjectNumbers are shared (Album @0x1E373000, SheetList @0x26BF6000 with the same 28 ids). Mtimes: Y24 2025-03-06, Y23 2025-04-05 |
| HAB | 14 / paged | 10 | puzzle; Album v8, 300 dpi |

## 13. Corrections to the previous version of this document (all disproven)

1. "4096-byte blocks, each starting with a sequence number". **Wrong.**
   - The u32 at a block start is the ObjectNumber of the record that starts there.
   - Continuation blocks have no header.
   - Templates are not block-aligned at all.
2. "Blocks 2-4 are index/tree nodes". **Wrong.** They are ordinary SheetList, PageList and LayerList records (or free extents).
3. "Header: +0x0C 5×u32 constants, +0x1C flags, +0x20 canvas unit, +0x24 canvas width mm …". **Wrong.**
   - 0x0C/0x10 are preamble fields.
   - 0x14..0x23 is the first record header: id 1, rel 1, `0x000E0001` = class 1 version 14, Size 0x1FDC.
   - The Album payload starts at 0x24: +0x24 = **product id** (7 or 148, not mm), +0x28/+0x2C = mm, +0x30/+0x34 = dpi, +0x38/+0x3C = page px.
   - The values "number of pages @0x40" and "number of images @0x64" were misreadings.
4. "Thumbnail at 0x4000 in all files". **Wrong.** BAK @0x4000 is a free extent holding a stale Sheet 5. Thumbnails live inside Sheet records.
5. "Raw RGB, rows padded by 3 bytes". **Corrected.**
   - The order is **B,G,R**. The old BMP export happened to be right, because BMP is BGR too.
   - The stride is `(3w+3)&~3`. That gives +3 bytes only when 3w ≡ 1 mod 4 (as in HAB's 2103 px).
   - The HAB "full-resolution page image" at file 0x130B7 is the cached render of FrameBox id 7: record @0x13000, TIEBITMAPRAW at 0x1306C, pixels at +0x4B.
6. "2023.PhA / 2024.PhA headers are corrupted" (an earlier work note). **Wrong.** Their 0x14 record is a free extent (0,0,0,0x2FDC) with stale bytes; the Album record was relocated to @0x1E373000 and is intact.
7. "`%LOGO%` / `%PRODUCTMASK%` are named slots holding TIFFs". **Refined.** They are ordinary layer records (class 11) whose Bitmap is a TIFF; they may also reference a PNG ImageData record.

Corrections from the final adversarial pass on `bookA.PhA` (claims of the previous version of THIS document):

8. "Import the release 1 copy; release 1 and the highest release give identical trees". **Wrong.** In BOOKA they differ in structure and content, and the highest release is what FotoLibro shows (section 11). The importer default is now the highest release ≤ header 0x10. With release 1, BOOKA loses the spine photo 489 and gets an old barcode, an old spine text position and old texts (ground-truth items BOOKA5, BOOKA6 and BOOKA7 fail).
9. "Photo (FrameBox) renders are always RAW". **Wrong.** BOOKA photo renders are mostly PackBits TIFF (RGB, RGBA when masked), and one object switches encoding between releases (section 8.1).
10. "`paperw`/`paperh` normally equal the layer size (100 of 110)". **Wrong as a rule.** BOOKA agrees in only 4 of 12 boxes. Use Width/Height (section 9).
11. "The FrameBoxMask stream is a `.mask` container (`.mask@AB`)". **Wrong for the one real sample.** BOOKA 483's stream is the library `Mascara07H.tif` byte for byte (grayscale TIFF, FileType 1). The `.mask` case is still unseen (section 5.11).
12. "Layer Width/Height is always the unrotated frame size". **Refined.** True for photos, text and barcodes; the puzzle's `%PRODUCTMASK%` stores its bitmap size instead (section 5.5).

Still correct from the old version:
- The magic.
- FileVersion 14 at 0x08.
- WPTools text with fonts.
- The 1/100-pt sizes.
- Photo source paths stored as layer names.
- PackBits RGBA TIFFs for the logo and product mask.
- HAB = 2079×1476 px at 300 dpi (176×125 mm).
- BAK = 1900×1900 px at 254 dpi.

Files extracted earlier under the old model are still valid images: `<Documents>\BookD_full_image.bmp`, `thumbnail_test.bmp`, `bak_thumbnail.bmp`, `logo_extracted.tif`, `productmask.tif`. Note that `bak_thumbnail.bmp` came from the stale free extent at 0x4000.

## 14. Open questions

All of these have a test in `docs/kb/test-plan.md`.
- Library resources inside a project: background images, gradients and brushes (T06, T07), cliparts (T09; expected ImageBox + ImageData), decorative frames (class 12; no UI entry found), shadows (class 19, T16), `.mask`-type masks (T08b). No sample exists.
- Undo/redo and saving: does an undo leave higher releases in the file, and what do 0x0C/0x10 mean exactly (H1-H4, T00b)?
- Photo adjustments: are Editar Imagen changes parameters (Red/Green/Blue/Contrast/Saturation/Monocrome/Negative) or baked pixels; flip, sepia, filters, red-eye (T11a-g, T12, T13, T14).
- Exact meaning of ImageFillFlag, TrimInfo, Border, FrameAutoRotate/FrameRotation, Sheet/Page Flags, layer AlphaColor, flag bit 0x100 (T04, T12b, T15).
- Text: custom RGB colours, italic/underline/strikeout bits, justify code (T05, T05b).
- Rotation sign for small angles; opacity values other than 255 (T03, T17).
- Page numbers other than "Ninguna" (T19).
- The crop with EXIF orientation ≠ 1 (T22).
- What rule picks RAW vs TIFF for photo renders (not needed for import).
- The barcode Barcode/BandWidth enum values (irrelevant for import).

## 15. Tool

```
python docs/kb/tools/pha_dump.py info   FILE            # preamble + record table + view-vs-release-1 diff + integrity/tree checks
python docs/kb/tools/pha_dump.py pages  FILE [-o x.json] # full JSON model (geometry px+mm, crop, text runs, masks, image refs)
python docs/kb/tools/pha_dump.py images FILE OUTDIR [--no-pixels] [--free] [--all-releases]
python docs/kb/tools/pha_dump.py layout LAYOUTFILE [--extract DIR]
python docs/kb/tools/pha_diff.py A.PhA B.PhA             # object-level diff of two projects (for test-plan.md)
#   info/pages/images take --release current (default) | max | base | N
```

- Standard library only; uses read-only mmap.
- A 2 GB project indexes in under 4 s.
- Fields it cannot decode are emitted as `unk_*`, and any non-zero bytes left after the decoded fields as `unk_tail_hex`.
- Final re-run (`work\finalize\run_all.py`, outputs in `work\finalize\out\`): `info`, `pages` (current and base views) and `images --all-releases` on PB, FLP, P531, BAK, E2, E1 and BOOKA, plus `info` on Y24 and Y23. Every run exits 0, with integrity OK, no missing or unreferenced objects, no `unk_tail` and no decode errors. `images` with pixels on BOOKA writes 50 images (13 thumbnails, 25 layer renders, 11 originals, 1 mask) in about 4 s. The BOOKA current view matches every item of the `ui-reference.md` §6 ground truth (`work\finalize\check_gt.py`).

## 16. Status for importer

What the importer (folder + YAML project) can rely on, per target-model field. **decoded** = layout and meaning known and checked on real files; **partial** = readable, but some meaning or some variants are untested; **unknown** = no sample. The "test" column refers to `docs/kb/test-plan.md`. Rule for anything partial or unknown: **use the layer's cached render** (section 7.3) as the visual and keep the raw fields for later.

| field | status | how to read it | gap / test |
|---|---|---|---|
| object selection (which copy) | partial | highest release ≤ header 0x10, tombstone = deleted (§11); matches the BOOKA UI | undo/redo behaviour: H1-H4, T00b |
| product, page size, dpi | decoded | Album ID → DB Products; HORZSIZE/VERTSIZE mm; Width/Height px; PixelsPerInch (254 → 1 px = 0.1 mm; compute mm from PPI) (§5.1, §6) | — |
| cover type, spine width | decoded | Album.CoverID → DB Covers; BackSize px = DB Backsizes (§5.1, §7.1) | changing the page count: T20 |
| bleed | decoded | Sheet.Bleed* px (60 cover, 30 inner) (§5.3) | — |
| spreads and page order | decoded | SheetList order; Page.Number/Category; odd left, even right; −3/−4 single pages (§5.2, §5.4) | — |
| page numbering | partial | PageNumberPosition 0 = none (BOOKA "Ninguna") | other styles: T19 |
| element type | partial | FrameBox 4 photo, RTFBox 5 text, BarCodeBox 6 (drop), ImageBox 11 (`%LOGO%`, drop), FrameBoxMask 14 | clipart, background image, gradient, brush, decorative frame, shadow: T06, T07, T09, T16 |
| position, size | decoded | centre = bbox centre, size = Width×Height, in sheet px; may extend into bleed (§5.5) | product-mask exception (puzzle only) |
| rotation | decoded | layer Rotation, degrees, positive = counter-clockwise; bbox = rotated rectangle around the unchanged centre. UI dial "30" is stored as **330** (= 30° clockwise on screen), confirmed by T03 render | image rotation inside the frame (FrameRotation): T12b |
| z-order | decoded | LayerList order, first = bottom (§7.4) | StayOnTop/StayOnBottom interplay: T18b |
| opacity | decoded | Transparency 0-255 (255 = opaque), the CAPAS "opacidad" dial value as is; applied when compositing, the cached render stays fully opaque (T17) | — |
| locked / movable / visible | decoded | Flags bits (§7.5); reserved items 0xA2/0xA5 | UI lock/hide not exercised |
| photo source | decoded | ImageData = original file byte for byte (dedupe by hash); layer Name = original path (§5.10) | — |
| photo crop / pan / zoom | partial | Trim + centred cover-fit (§7.6), verified on E2, Y24, BOOKA | Encuadre vs zoom/pan, ImageFillFlag, TrimInfo: T04a-e; EXIF orientation: T22 |
| photo colour / effects | partial | FrameBox Red/Green/Blue/Contrast/Saturation/Monocrome/Negative are read but their scale is unknown | T11a-g, T12, T13; until then use the render |
| photo mask | partial | FrameBox.Mask → FrameBoxMask; stream = library mask file (grayscale TIFF, white = visible) stretched to the frame (§5.11) | `.mask` (FileType 10003) variant: T08b |
| border | unknown | FrameBox.Border always 0 | T15 |
| shadow | unknown | Layer.Shadow always 0; class 19 layout from code only | T16 |
| text content and runs | decoded | WPTools markup: paragraphs, runs, soft breaks (§9); `pha_dump` `effective` per run | — |
| text font family / size | decoded | CharFont / CharFontSize (1/100 pt) over StandardFont | fonts must be bundled (library-format.md §7) |
| text bold / italic / underline | decoded (italic) / likely (others) | CharStyleON & CharStyleMask (15) = Delphi TFontStyles set: 1 bold, **2 italic [confirmed T05]**, 4 underline, 8 strikeout | bold/underline not exercised |
| text colour | partial | Delphi colour names (clRed etc.); palette red is stored as `clRed` (T05) | custom RGB value: not exercised |
| text alignment | partial | 0/absent left, 1 centre, 2 right | justify: T05b |
| text box geometry | decoded | layer Width/Height and Rotation; ignore paperw/paperh; RTFBox margins (60 px default for a new box) | — |
| text box background | decoded | RTFBox `Transparent` 1 = no background (default for new boxes); 0 = filled with the box AlphaColor (ARGB). In the user's books only `2024` box 557 ("Amigues :)") is opaque, white 0xFFFFFFFF | — |
| spine text | decoded | `%BACK%` if non-empty **and** any other layer on the spine (§7.1, §10) | — |
| background colour | partial | Sheet.AlphaColor [likely]; only white / $fefefe seen | T06, T06b (per page or per spread?) |
| background image / gradient / pattern | unknown | none in any file; photos used as backgrounds are plain FrameBoxes | T07, T07b |
| clipart | unknown | none in any file | T09 |
| placeholders (empty frames) | decoded | Name "", Flags 0x3D, no bitmap, FrameRef 0 | whether the applied layout id is stored: T21 |
| provider artefacts | decoded | `%ENVELOPENUMBER%` barcodes, `%LOGO%`: drop | — |

Most valuable test projects, in order (details in `test-plan.md` §4): **T00 + T00b** (baseline and what merely opening writes), **H1-H4** (save/undo; decides the release rule), **T06/T07** (backgrounds), **T09** (clipart), **T11a** (are adjustments parameters or baked), **T04a-e** (crop/zoom), **T15/T16** (border, shadow).

## 17. Updates from differential tests (see test-plan.md §8)

- **Sheet.AlphaColor = spread background colour (ARGB) [confirmed]** (T02: black 0xFF000000 → white 0xFFFEFEFE). FotoLibro copies it into the AlphaColor of the sheet's empty FrameBoxes and the %BACK% box.
- **Deleted reserved slot [confirmed]**: the element stays with Image=0, an empty bitmap and flag 0x01 InvalidContent (T02 %LOGO%). Skip such elements.
- **Trim [confirmed]**: [0,0,0,0] = automatic centred cover-fit of the whole source; otherwise a window in source px (any aspect ratio), drawn as a centred cover-fit into the frame. The IMAGEN zoom buttons write only Trim (T01, T04a).
- **FrameBox Red/Green/Blue [confirmed]**: additive per-channel offsets, out = clamp(in + value, 0, 255); "brillo" sets all three to the same value (T11a: 56). Stored as parameters; the original ImageData is untouched.
- **Saving does not create releases [confirmed]** (T01, H4: two saves, everything stays release 1). Opening without saving writes nothing (T00b).
- A dropped photo fills the existing placeholder frame (T01). New books get one empty full-spread FrameBox per inner spread.
- **Rotation [confirmed]** (T03): the CAPAS rotación dial set to 30 stores `Rotation = 330`; FotoLibro's render shows the photo turned **30° clockwise** on screen. So the stored value is counter-clockwise degrees (330 = −30). Width/Height stay the unrotated size (±1 px rounding: 3860×1960 → 3861×1959); L/T/R/B become the bbox of the rotated rectangle around the same centre (4323×3627 = 3861·cos30 + 1959·sin30 by 3861·sin30 + 1959·cos30). The cached render is the rotated photo at bbox size, with transparent corners.
- **Opacity [confirmed]** (T17): the opacidad dial set to 128 stores `Transparency = 128` (255 = opaque). The cached render is pixel-identical to the opaque one (only its container changed from TIFF to TIEBITMAPRAW, no alpha), so opacity is applied when compositing the page.
- **Text style and box [confirmed]** (T05, Arial 10, red, italic, "Hola"): run style `CharFont:'Arial'; CharFontSize:1000; CharStyleMask:15; CharStyleON:2; CharColor:clRed`. CharStyleON is the Delphi TFontStyles set, **2 = italic**. A new text box is 600×800 px at the top-left of the spread (−30,−30, in the bleed), margins 60 px, `Transparent = 1`, AlphaColor 0xFFFFFFFF, WPTools format V=610 with a GlobalPageFormat matching the box size in twips.
- **Text box background**: `Transparent` 1 = no fill (default), 0 = fill with AlphaColor (the user confirmed in the UI that a colour can be set). Real books: one opaque box, `2024` id 557, white.
