#!/usr/bin/env python3
"""pha_dump.py - consolidated, read-only decoder for FotoPrix FotoLibro files.

Standard library only.  Input files are opened read-only (mmap ACCESS_READ); a
whole file is never read into memory, so 2 GB projects are fine.  Nothing is
written except the output directory given to `images` / `layout --extract`.

usage
  python pha_dump.py info   FILE.PhA [--release current|max|base|N]
        preamble + every record (offset, kind, sel = chosen by the view, id, release,
        class:version, size, summary) + view-vs-release-1 diff + integrity / tree checks.

  Release view (all subcommands): default 'current' = for every object the copy with the
  highest ReleaseNumber <= preamble +0x10; a class-0 tombstone there means "deleted".
  Release 1 is the OLDEST copy, not the saved state (proved on bookA.PhA, see file-format.md 11).
  python pha_dump.py pages  FILE.PhA [--release ...] [--no-markup] [-o out.json]
        JSON: album header, spreads in book order, pages, z-ordered elements with
        geometry (px and mm), rotation, flags, crop (Trim), linked original image,
        text (WPTools markup, runs with effective font/size/colour/bold/italic, fonts),
        mask objects, unknown fields as unk_*.
  python pha_dump.py images FILE.PhA OUTDIR [--release ...] [--no-pixels]
        [--no-thumbs] [--all-releases] [--free] [--opaque-rgb]
        extract every bitmap: ImageEn RAW -> PNG, TIFF -> .tif + decoded PNG,
        JPEG/PNG originals copied byte-for-byte; OUTDIR/index.csv describes all
        (column 'selected' = 1 when the record is the one the release view uses).
  python pha_dump.py layout LAYOUTFILE [--extract DIR] [--no-markup]
        JSON decode of an AB#24kfd layout / cover file.

Format summary (authoritative spec: docs/kb/file-format.md)
  .PhA = Delphi TObjectStorage: 20-byte preamble ("AB#3aZ10", u32 FileVersion,
  u32 unk_0x0C, u32 unk_0x10) followed by a chain of records reaching EOF exactly.
  Record header: u32 ObjectNumber, u32 ReleaseNumber, u16 ClassID, u16 Version,
  u32 Size, then Size bytes (payload + zero padding in paged files).
  Free extent: id=0, release=0, class=0.  Tombstone: id!=0, class=0.
  Field orders come from FotoLibro.exe writer/reader code (see work\\exe\\).
"""
import argparse
import csv
import hashlib
import html
import json
import mmap
import os
import re
import struct
import sys
import zlib

PHA_MAGIC = b'AB#3aZ10'
LAYOUT_MAGIC = b'AB#24kfd'

CLASS_NAMES = {
    0: 'none', 1: 'Album', 2: 'Sheet', 3: 'Page', 4: 'FrameBox', 5: 'RTFBox', 6: 'BarCodeBox',
    7: 'SheetList', 8: 'PageList', 9: 'LayerList', 10: 'ImageData', 11: 'ImageBox', 12: 'Frame',
    14: 'FrameBoxMask', 15: 'GradientBox', 16: 'BrushBox', 18: 'CalendarBox', 19: 'LayerShadow',
    20: 'ProductMaskBox',
}
LIST_CLASSES = (7, 8, 9)
LAYER_CLASSES = (4, 5, 6, 11, 15, 16, 18, 20)

LAYER_FLAG_BITS = [(0x01, 'InvalidContent'), (0x02, 'Locked'), (0x04, 'Selectable'), (0x08, 'Movable'),
                   (0x10, 'Resizable'), (0x20, 'Visible'), (0x40, 'Background'), (0x80, 'StayOnTop'),
                   (0x200, 'StayOnBottom')]
PAGE_CATEGORY = {1: 'front cover', 2: 'back cover', 3: 'first single page (front endpaper side)',
                 4: 'inner page', 5: 'last single page (back endpaper side)', 0: 'one-piece cover'}
BITMAP_FMT = {0: 'none', 1: 'ImageEnIO stream (TIFF/PNG)', 3: 'JPEG', 8: 'PNG', 10001: 'TIEBITMAPRAW'}

# ----------------------------------------------------------------------------- schemas
# Field orders from FotoLibro.exe (work\exe\record_orders.txt). Each schema is keyed by
# the lowest object Version that uses it; the reader picks the highest key <= Version.
# Types: i32 u32 color i16 bool f64 str bytes rect point bitmap ref flags font
ALBUM = {
    5: 'ID HORZSIZE VERTSIZE PixelsPerInch PixelsPerInchY Width Height NumberOfPages unk_bool:bool '
       'PageNumberFirst PageNumberLast NumberOfPagesMin NumberOfPagesMax NumberOfPagesMul '
       'unk_a unk_b unk_c unk_d unk_e Sheets:ref',
    6: 'ID HORZSIZE VERTSIZE PixelsPerInch PixelsPerInchY Width Height NumberOfPages unk_bool:bool '
       'PageNumberFirst PageNumberLast NumberOfPagesMin NumberOfPagesMax NumberOfPagesMul '
       'unk_a unk_b unk_c unk_d unk_e CoverID BackSize Sheets:ref',
    7: 'ID HORZSIZE VERTSIZE PixelsPerInch PixelsPerInchY Width Height NumberOfPages PageNumberFirst '
       'PageNumberLast NumberOfPagesMin NumberOfPagesMax NumberOfPagesMul CoverID BackSize Sheets:ref',
    8: 'ID HORZSIZE VERTSIZE PixelsPerInch PixelsPerInchY Width Height NumberOfPages PageNumberFirst '
       'PageNumberLast NumberOfPagesMin NumberOfPagesMax NumberOfPagesMul CoverID BackSize StyleID Sheets:ref',
    10: 'ID HORZSIZE VERTSIZE PixelsPerInch PixelsPerInchY Width Height NumberOfPages PageNumberFirst '
        'PageNumberLast NumberOfPagesMin NumberOfPagesMax NumberOfPagesMul CoverID BackSize StyleID '
        'RequestImageEnhancement Sheets:ref',
    11: 'ID HORZSIZE VERTSIZE PixelsPerInch PixelsPerInchY Width Height PageNumberFirst PageNumberLast '
        'NumberOfPagesMin NumberOfPagesMax NumberOfPagesMul StyleID RequestImageEnhancement BackSize CoverID '
        'ColorID CanvasFrameID PaperSurface NumberOfPages Sheets:ref',
    12: 'ID HORZSIZE VERTSIZE PixelsPerInch PixelsPerInchY Width Height PageNumberFirst PageNumberLast '
        'NumberOfPagesMin NumberOfPagesMax NumberOfPagesMul StyleID RequestImageEnhancement BackSize CoverID '
        'ColorID CanvasFrameID FoldID PaperSurface NumberOfPages Sheets:ref',
    13: 'ID HORZSIZE VERTSIZE PixelsPerInch PixelsPerInchY Width Height PageNumberFirst PageNumberLast '
        'NumberOfPagesMin NumberOfPagesMax NumberOfPagesMul StyleID RequestImageEnhancement BackSize CoverID '
        'ColorID CanvasFrameID FoldID PaperSize PaperSurface NumberOfPages Sheets:ref',
    14: 'ID HORZSIZE VERTSIZE PixelsPerInch PixelsPerInchY Width Height PageNumberFirst PageNumberLast '
        'NumberOfPagesMin NumberOfPagesMax NumberOfPagesMul StyleID RequestImageEnhancement BackSize PaperSize '
        'CoverID ColorID CanvasFrameID FoldID OptionA PaperSurface NumberOfPages Sheets:ref',
}
SHEET = {
    5: 'Width Height AlphaColor:color BleedLeft Thumbnail:bitmap Flags:u32 Pages:ref Layers:ref',
    6: 'Width Height AlphaColor:color unk_i32 BleedLeft BleedTop BleedRight BleedBottom Thumbnail:bitmap '
       'Flags:u32 Pages:ref Layers:ref',
    7: 'Width Height AlphaColor:color unk_i32 BleedLeft BleedTop BleedRight BleedBottom Rotation '
       'Thumbnail:bitmap Flags:u32 Pages:ref Layers:ref',
    8: 'Width Height PixelFormat AlphaColor:color BleedLeft BleedTop BleedRight BleedBottom Rotation '
       'Thumbnail:bitmap Flags:u32 Pages:ref Layers:ref',
    10: 'Width Height PixelFormat AlphaColor:color BleedLeft BleedTop BleedRight BleedBottom Rotation '
        'QuantityRequested ImageFillFlag PrintAspectRatioPAR Thumbnail:bitmap Flags:u32 Pages:ref Layers:ref',
    14: 'Width Height PixelsPerInch PixelFormat AlphaColor:color BleedLeft BleedTop BleedRight BleedBottom '
        'Rotation QuantityRequested ImageFillFlag PrintAspectRatioPAR Thumbnail:bitmap Flags:u32 Pages:ref '
        'Layers:ref',
}
PAGE = {
    5: 'Number Left Top Right Bottom Category Flags:u32',
    7: 'Number Left Top Right Bottom Rotation PageNumberPosition PageNumberAlignment PageNumberFormat:str '
       'Font:font Category Flags:u32',
    8: 'Number Left Top Right Bottom MarginLeft MarginTop MarginRight MarginBottom Rotation '
       'PageNumberPosition PageNumberAlignment PageNumberFormat:str Font:font Category Flags:u32',
}
LAYER = {
    5: 'Name:str Left Top Right Bottom Rotation AlphaColor:color Transparency RenderOperation Bitmap:bitmap '
       'Flags:flags Modified:bool',
    7: 'Name:str Left Top Right Bottom Width Height Rotation AlphaColor:color Transparency RenderOperation '
       'Bitmap:bitmap Flags:flags Modified:bool',
    9: 'Name:str Left Top Right Bottom Width Height Rotation AlphaColor:color Transparency RenderOperation '
       'Bitmap:bitmap Flags:flags Shadow:ref Modified:bool',
}
SUBCLASS = {
    4: {5: 'FrameRef:ref Mask:ref Border Trim:rect FrameAutoRotate:bool FrameRotation ImageFillFlag Red Green '
           'Blue Contrast Saturation Monocrome:bool Negative:bool LowResInfo TrimInfo:bool',
        10: 'FrameRef:ref Mask:ref Border Trim:rect FrameAutoRotate:bool FrameRotation ImageFillFlag Red Green '
            'Blue Contrast Saturation Monocrome:bool Negative:bool RequestImageEnhancement LowResInfo '
            'TrimInfo:bool'},
    5: {5: 'MarginLeft MarginTop MarginRight MarginBottom Alignment Data:bytes unk_rotation Transparent:bool',
        9: 'MarginLeft MarginTop MarginRight MarginBottom Alignment Data:bytes unk_rotation Transparent:bool '
           'PageCount'},
    6: {5: 'Angle AlphaBackground:color BandWidth Barcode:i16 Checksum:bool AlphaColorBar:color LineWidth '
           'Ratio:f64 Slope:i16 Space:point Transparent:bool Value:str'},
    11: {5: 'Image:ref'},
    16: {5: 'Brush:bitmap'},
    18: {5: ''},
    20: {5: 'BitmapMargins:rect'},
}
OTHER = {
    10: {0: 'FileType Data:bytes'},
    12: {0: 'FileName:str FileType Stream:ref Width Height'},
    14: {0: 'Name:str FileType Stream:bytes'},
    19: {0: 'AlphaColor:color Angle Distance Radius Transparency Visible:bool'},
}


def _parse_schema(s):
    out = []
    for tok in s.split():
        name, _, typ = tok.partition(':')
        out.append((name, typ or 'i32'))
    return out


def pick(schemas, ver):
    keys = [k for k in schemas if k <= ver]
    return schemas[max(keys)] if keys else schemas[min(schemas)]


class Short(Exception):
    pass


class Reader:
    """Bounded little-endian reader over a buffer/mmap (absolute offsets)."""

    def __init__(self, buf, start, end):
        self.b, self.p, self.start, self.end = buf, start, start, end

    def need(self, n):
        if n < 0 or self.p + n > self.end:
            raise Short('read of %d bytes at 0x%x passes end 0x%x' % (n, self.p, self.end))

    def unpack(self, fmt):
        n = struct.calcsize(fmt)
        self.need(n)
        v = struct.unpack_from('<' + fmt, self.b, self.p)
        self.p += n
        return v

    def i32(self):
        return self.unpack('i')[0]

    def u32(self):
        return self.unpack('I')[0]

    def u8(self):
        return self.unpack('B')[0]

    def blob(self):
        n = self.i32()
        if n < 0:
            raise Short('negative length %d at 0x%x' % (n, self.p - 4))
        self.need(n)
        off = self.p
        self.p += n
        return off, n

    def string(self):
        off, n = self.blob()
        if n > 1 << 20:
            raise Short('string too long (%d) at 0x%x' % (n, off - 4))
        return bytes(self.b[off:off + n]).decode('cp1252', 'replace')

    def read(self, typ):
        if typ == 'i32':
            return self.i32()
        if typ in ('u32', 'ref'):
            return self.u32()
        if typ == 'color':
            return '0x%08X' % self.u32()
        if typ == 'flags':
            return self.u32()
        if typ == 'i16':
            return self.unpack('h')[0]
        if typ == 'bool':
            return self.u8()
        if typ == 'f64':
            return self.unpack('d')[0]
        if typ == 'str':
            return self.string()
        if typ == 'bytes':
            off, n = self.blob()
            return {'offset': off, 'length': n}
        if typ == 'rect':
            return list(self.unpack('4i'))
        if typ == 'point':
            return list(self.unpack('2i'))
        if typ == 'font':
            ver, charset, color, size = self.unpack('4i')
            name = self.string()
            orient, pitch, style = self.unpack('3i')
            return {'FontVersion': ver, 'Charset': charset, 'Color': '0x%08X' % (color & 0xFFFFFFFF),
                    'Size': size, 'Name': name, 'Orientation': orient, 'Pitch': pitch, 'Style': style}
        if typ == 'bitmap':
            fmt = self.u32()
            size = self.i32()
            if size < 0:
                raise Short('negative bitmap size at 0x%x' % (self.p - 4))
            self.need(size)
            off = self.p
            self.p += size
            return bitmap_info(self.b, fmt, off, size)
        raise ValueError(typ)

    def schema(self, spec, out):
        for name, typ in _parse_schema(spec):
            out[name] = self.read(typ)
        return out


# ----------------------------------------------------------------------------- bitmaps
def bitmap_info(b, fmt, off, size):
    d = {'fmt': fmt, 'fmt_name': BITMAP_FMT.get(fmt, 'unknown'), 'size': size, 'offset': off}
    if size == 0:
        return d
    head = bytes(b[off:off + min(size, 0x60)])
    if fmt == 10001 and head[:12] == b'TIEBITMAPRAW' and size >= 0x4B:
        w, h = struct.unpack_from('<II', head, 0x14)
        pf = head[0x1C]
        d.update(width=w, height=h, pixel_format=pf, unk_hdr_0x1D_0x4A=head[0x1D:0x4B].hex())
        if pf == 5:
            stride = (w * 3 + 3) & ~3
            pend = off + 0x4B + stride * h
            if pend < off + size:
                ha = b[pend]
                d['has_alpha'] = ha
                if ha == 1:
                    lastb = pend + 1 + ((w + 3) & ~3) * h
                    if lastb < off + size:
                        d['alpha_all_opaque_flag'] = b[lastb]
                exp = 0x4B + stride * h + 1 + ((1 + ((w + 3) & ~3) * h) if ha == 1 else 0)
                d['length_formula_ok'] = (exp == size)
    else:
        d['magic'] = sniff(head)
        if d['magic'] == 'JPEG' or d['magic'] == 'PNG' or d['magic'] == 'TIFF':
            dims = image_dims(b, off, size, d['magic'])
            d.update(dims)
    return d


def sniff(head):
    if head[:3] == b'\xff\xd8\xff':
        return 'JPEG'
    if head[:8] == b'\x89PNG\r\n\x1a\n':
        return 'PNG'
    if head[:4] in (b'II*\x00', b'MM\x00*'):
        return 'TIFF'
    if head[:12] == b'TIEBITMAPRAW':
        return 'TIEBITMAPRAW'
    if head[:8] == b'.mask@AB':
        return 'MASK@AB'
    if head[:2] == b'BM':
        return 'BMP?'
    return head[:8].hex()


def image_dims(b, off, size, magic):
    try:
        if magic == 'PNG':
            w, h, bd, ct = struct.unpack_from('>IIBB', b, off + 16)
            return {'width': w, 'height': h, 'png_bitdepth': bd, 'png_colortype': ct}
        if magic == 'JPEG':
            return jpeg_info(b, off, size)
        if magic == 'TIFF':
            bo = '<' if bytes(b[off:off + 2]) == b'II' else '>'
            ifd = struct.unpack_from(bo + 'I', b, off + 4)[0]
            if ifd + 2 > size:
                return {}
            n = struct.unpack_from(bo + 'H', b, off + ifd)[0]
            if ifd + 2 + 12 * n > size:
                return {}
            r = {}
            for k in range(n):
                tag, typ, cnt = struct.unpack_from(bo + 'HHI', b, off + ifd + 2 + 12 * k)
                vo = off + ifd + 2 + 12 * k + 8
                v = struct.unpack_from(bo + ('H' if typ == 3 else 'I'), b, vo)[0]
                if tag == 256:
                    r['width'] = v
                elif tag == 257:
                    r['height'] = v
                elif tag == 259:
                    r['tiff_compression'] = v
                elif tag == 277:
                    r['tiff_spp'] = v
            return r
    except (struct.error, IndexError):
        return {}
    return {}


def jpeg_info(b, off, size):
    info, i, end = {}, off + 2, off + size
    while i + 4 <= end and b[i] == 0xFF:
        m = b[i + 1]
        if m == 0xFF:
            i += 1
            continue
        ln = struct.unpack_from('>H', b, i + 2)[0]
        if m == 0xE1 and bytes(b[i + 4:i + 10]) == b'Exif\0\0':
            info.update(exif_info(bytes(b[i + 10:i + 2 + ln])))
        if m in (0xC0, 0xC1, 0xC2):
            _, h, w = struct.unpack_from('>BHH', b, i + 4)
            info.update(width=w, height=h, jpeg_sof='progressive' if m == 0xC2 else 'baseline')
            break
        if m == 0xDA:
            break
        i += 2 + ln
    return info


def exif_info(t):
    out = {}
    try:
        bo = '<' if t[:2] == b'II' else '>'

        def ents(o):
            k = struct.unpack_from(bo + 'H', t, o)[0]
            return [struct.unpack_from(bo + 'HHI4s', t, o + 2 + 12 * j) for j in range(k)]

        for tag, typ, cnt, val in ents(struct.unpack_from(bo + 'I', t, 4)[0]):
            if tag == 0x112:
                out['exif_orientation'] = struct.unpack_from(bo + 'H', val)[0]
            elif tag == 0x8769:
                for t2, ty2, c2, v2 in ents(struct.unpack_from(bo + 'I', val)[0]):
                    if t2 == 0x9003:
                        o = struct.unpack_from(bo + 'I', v2)[0]
                        out['exif_datetime'] = t[o:o + c2].rstrip(b'\0').decode('latin1')
    except (struct.error, IndexError, UnicodeDecodeError):
        pass
    return out


# ----------------------------------------------------------------------------- PNG / TIFF
def _chunk(t, d):
    return struct.pack('>I', len(d)) + t + d + struct.pack('>I', zlib.crc32(t + d) & 0xFFFFFFFF)


def write_png(path, w, h, rows, ch):
    """rows: iterable of h byte strings of w*ch bytes."""
    ct = {1: 0, 2: 4, 3: 2, 4: 6}[ch]
    comp = zlib.compressobj(6)
    parts = []
    for r in rows:
        parts.append(comp.compress(b'\x00' + r))
    parts.append(comp.flush())
    with open(path, 'wb') as f:
        f.write(b'\x89PNG\r\n\x1a\n')
        f.write(_chunk(b'IHDR', struct.pack('>IIBBBBB', w, h, 8, ct, 0, 0, 0)))
        f.write(_chunk(b'IDAT', b''.join(parts)))
        f.write(_chunk(b'IEND', b''))


def raw_rows(b, off, w, h, has_alpha, force_rgb=False):
    """Decode TIEBITMAPRAW pixel area (BGR rows, stride (3w+3)&~3) -> (rows, channels)."""
    stride = (w * 3 + 3) & ~3
    pix = off + 0x4B
    astride = (w + 3) & ~3
    abase = pix + stride * h + 1
    use_alpha = has_alpha == 1 and not force_rgb
    if use_alpha:
        # skip alpha if it is fully opaque (saves space, identical image)
        opaque = all(bytes(b[abase + y * astride: abase + y * astride + w]).count(255) == w for y in range(h))
        if opaque:
            use_alpha = False
    rows = []
    for y in range(h):
        row = bytearray(b[pix + y * stride: pix + y * stride + w * 3])
        row[0::3], row[2::3] = row[2::3], row[0::3]
        if use_alpha:
            a = b[abase + y * astride: abase + y * astride + w]
            rgba = bytearray(w * 4)
            rgba[0::4] = row[0::3]
            rgba[1::4] = row[1::3]
            rgba[2::4] = row[2::3]
            rgba[3::4] = a
            row = rgba
        rows.append(bytes(row))
    return rows, (4 if use_alpha else 3)


def packbits(src, expected):
    out = bytearray()
    i, n = 0, len(src)
    while i < n and len(out) < expected:
        c = src[i]
        i += 1
        if c < 128:
            out += src[i:i + c + 1]
            i += c + 1
        elif c > 128:
            out += bytes([src[i]]) * (257 - c)
            i += 1
    return out


def lzw_decode(data):
    """TIFF LZW (MSB-first, early change)."""
    out = bytearray()
    table = [bytes([i]) for i in range(256)] + [b'', b'']
    bits, nbits, pos, prev = 0, 0, 0, None
    width = 9
    n = len(data)
    while True:
        while nbits < width and pos < n:
            bits = (bits << 8) | data[pos]
            pos += 1
            nbits += 8
        if nbits < width:
            break
        code = (bits >> (nbits - width)) & ((1 << width) - 1)
        nbits -= width
        if code == 257:
            break
        if code == 256:
            table = table[:258]
            width = 9
            prev = None
            continue
        if prev is None:
            entry = table[code]
        elif code < len(table):
            entry = table[code]
            table.append(prev + entry[:1])
        else:
            entry = prev + prev[:1]
            table.append(entry)
        out += entry
        prev = entry
        if len(table) + 1 >= (1 << width) and width < 12:
            width += 1
    return bytes(out)


def tiff_decode(buf):
    """Strip TIFFs, 8-bit chunky, compression 1/5/8/32773. Returns (w, h, spp, pixels) or None."""
    bo = '<' if buf[:2] == b'II' else '>'
    off = struct.unpack_from(bo + 'I', buf, 4)[0]
    n = struct.unpack_from(bo + 'H', buf, off)[0]
    tags = {}
    for k in range(n):
        tag, typ, cnt = struct.unpack_from(bo + 'HHI', buf, off + 2 + 12 * k)
        vo = off + 2 + 12 * k + 8
        sz = {1: 1, 2: 1, 3: 2, 4: 4, 5: 8}.get(typ, 1) * cnt
        if sz > 4:
            vo = struct.unpack_from(bo + 'I', buf, vo)[0]
        if typ == 3:
            tags[tag] = list(struct.unpack_from(bo + 'H' * cnt, buf, vo))
        elif typ == 4:
            tags[tag] = list(struct.unpack_from(bo + 'I' * cnt, buf, vo))
    w, h = tags[256][0], tags[257][0]
    spp = tags.get(277, [1])[0]
    bps = tags.get(258, [8])[0]
    comp = tags.get(259, [1])[0]
    if bps != 8 or tags.get(284, [1])[0] != 1 or spp not in (1, 2, 3, 4) or comp not in (1, 5, 8, 32773):
        return None
    rps = tags.get(278, [h])[0]
    rl = w * spp
    out = bytearray()
    for i, (o, c) in enumerate(zip(tags[273], tags[279])):
        rows = min(rps, h - i * rps)
        seg = buf[o:o + c]
        if comp == 32773:
            seg = packbits(seg, rows * rl)
        elif comp == 8:
            seg = zlib.decompress(seg)
        elif comp == 5:
            seg = lzw_decode(seg)
        out += seg[:rows * rl]
    if tags.get(317, [1])[0] == 2:
        for y in range(h):
            r = y * rl
            for x in range(spp, rl):
                out[r + x] = (out[r + x] + out[r + x - spp]) & 255
    return w, h, spp, bytes(out)


# ----------------------------------------------------------------------------- WPTools
WPSTY = re.compile(r'(\w+):((?:&#39;|\')?[^;\]]*?(?:&#39;|\')?);')


def parse_wpsty(s):
    d = {}
    for k, v in WPSTY.findall(s):
        v = html.unescape(v).strip("'")
        d[k] = v
    return d


CHARSTYLE_BITS = [(1, 'bold'), (2, 'italic'), (4, 'underline'), (8, 'strikeout')]  # Delphi TFontStyle order


def _int(s, default=None):
    s = (s or '').strip()
    return int(s) if s.lstrip('-').isdigit() else default


def effective_style(base, st):
    """Merge StandardFont (base) with a character style -> font, size_pt, color, bold/italic/underline/strikeout.
    CharStyleON bits: 1 bold (confirmed on bookA 428/429/447 vs screenshot), 2 italic, 4 underline,
    8 strikeout (Delphi fsBold..fsStrikeOut order; bits 2-8 are a hypothesis). CharStyleMask says which bits
    the style sets; bits outside the mask are left at the base value (off)."""
    e = dict(base or {})
    e.update(st or {})
    out = {}
    if e.get('CharFont'):
        out['font'] = e['CharFont']
    sz = _int(e.get('CharFontSize'))
    if sz is not None:
        out['size_pt'] = sz / 100
    if e.get('CharColor'):
        out['color'] = e['CharColor']
    on = _int(e.get('CharStyleON'), 0)
    mask = _int(e.get('CharStyleMask'))
    bits = on & mask if mask is not None else on
    for b, n in CHARSTYLE_BITS:
        out[n] = bool(bits & b)
    return out


def _variant(eff):
    v = ' '.join(n for n in ('bold', 'italic') if eff.get(n))
    return v or 'regular'


def parse_wptools(text):
    """Return dict: version, paper (twips), standard font, paragraphs with runs, fonts used.

    Run style resolution: all <cs nr=N wpsty=[[...]]/> definitions are collected first (document order,
    so definitions placed before the first <div> are known); inside a <div> the current style starts as the
    div's cs=N and <c nr=N/> switches it.  Each run gets 'style' (raw cs dict or None) and 'effective'
    (StandardFont overlaid with that style; see effective_style)."""
    res = {}
    m = re.match(r'<!WPTools_Format V=(\d+)/>', text)
    res['wptools_version'] = int(m.group(1)) if m else None
    m = re.search(r'<GlobalPageFormat wpcss="([^"]*)"', text)
    if m:
        gp = dict(kv.split(':', 1) for kv in m.group(1).split(';') if ':' in kv)
        res['page_format'] = gp
        for k in ('paperw', 'paperh'):
            if k in gp and gp[k].lstrip('-').isdigit():
                res[k + '_twips'] = int(gp[k])
    m = re.search(r'<StandardFont wpcss="([^"]*)"', text)
    if m:
        res['standard_font'] = parse_wpsty(m.group(1) + ';')
    std = res.get('standard_font', {})
    styles = {}
    paras = []
    fonts = {}
    body = text.split('</stylesheet>', 1)[-1]
    # pass 1: every character-style definition, wherever it appears (fixes <cs> placed before the first <div>)
    for sm in re.finditer(r'<cs nr=(\d+) wpsty=\[\[(.*?)\]\]/>', text):
        styles.setdefault(int(sm.group(1)), parse_wpsty(sm.group(2)))
    for pm in re.finditer(r'<div([^>]*)>(.*?)</div>', body, re.S):
        attrs, inner = pm.group(1), pm.group(2)
        pst = re.search(r'wpsty=\[\[(.*?)\]\]', attrs)
        para = {'style': parse_wpsty(pst.group(1)) if pst else {}, 'runs': []}
        cs = re.search(r'\bcs=(\d+)', attrs)
        div_style = styles.get(int(cs.group(1))) if cs else None
        cur = div_style
        pos = 0
        for tm in re.finditer(r'<cs nr=(\d+) wpsty=\[\[(.*?)\]\]/>|<c nr=(\d+)/>|<br/>|<[^>]+>', inner):
            txt = inner[pos:tm.start()]
            if txt:
                para['runs'].append({'text': html.unescape(txt), 'style': cur})
            pos = tm.end()
            if tm.group(1):
                styles[int(tm.group(1))] = parse_wpsty(tm.group(2))
            elif tm.group(3):
                cur = styles.get(int(tm.group(3)), div_style)
            elif tm.group(0) == '<br/>':
                para['runs'].append({'text': '\n', 'style': cur})
        txt = inner[pos:]
        if txt:
            para['runs'].append({'text': html.unescape(txt), 'style': cur})
        for r in para['runs']:
            eff = effective_style(std, r['style'])
            r['effective'] = eff
            f = eff.get('font')
            if f and r['text'].strip():
                e = fonts.setdefault(f, [set(), set()])
                if eff.get('size_pt') is not None:
                    e[0].add(eff['size_pt'])
                e[1].add(_variant(eff))
        paras.append(para)
    res['char_styles'] = {str(k): v for k, v in sorted(styles.items())}
    res['paragraphs'] = paras
    res['plain_text'] = '\n'.join(''.join(r['text'] for r in p['runs']) for p in paras)
    res['fonts'] = [{'font': f, 'sizes_pt': sorted(sz), 'variants': sorted(var)}
                    for f, (sz, var) in sorted(fonts.items())]
    return res


# ----------------------------------------------------------------------------- container
class Rec:
    __slots__ = ('idx', 'off', 'id', 'rel', 'cls', 'ver', 'size')

    def __init__(self, idx, off, rid, rel, cls, ver, size):
        self.idx, self.off, self.id, self.rel, self.cls, self.ver, self.size = idx, off, rid, rel, cls, ver, size

    @property
    def body(self):
        return self.off + 16

    @property
    def end(self):
        return self.off + 16 + self.size

    @property
    def kind(self):
        if self.id == 0 and self.rel == 0 and self.cls == 0:
            return 'free'
        if self.cls == 0:
            return 'tomb'
        return 'live' if self.rel == 1 else 'rel%d' % self.rel


class PhA:
    def __init__(self, path):
        self.path = path
        self.f = open(path, 'rb')
        self.size = os.fstat(self.f.fileno()).st_size
        if self.size < 0x14:
            raise ValueError('file too small')
        self.mm = mmap.mmap(self.f.fileno(), 0, access=mmap.ACCESS_READ)
        if self.mm[:8] != PHA_MAGIC:
            raise ValueError('bad magic %r (expected AB#3aZ10)' % bytes(self.mm[:8]))
        self.file_version, self.unk_0x0C, self.unk_0x10 = struct.unpack_from('<3I', self.mm, 8)
        self.problems = []
        self.records = self._walk()
        self.by_id = {}
        for r in self.records:
            if r.kind != 'free':
                self.by_id.setdefault(r.id, []).append(r)
        for v in self.by_id.values():
            v.sort(key=lambda r: r.rel)
        self.paged = all((r.end % 4096) == 0 for r in self.records) if self.records else False
        self.max_release = max((r.rel for r in self.records), default=0)
        self.release = 'current'

    def close(self):
        self.mm.close()
        self.f.close()

    def _walk(self):
        recs, off, mm, n = [], 0x14, self.mm, self.size
        while off + 16 <= n:
            rid, rel, cv, sz = struct.unpack_from('<4I', mm, off)
            if off + 16 + sz > n:
                self.problems.append('record at 0x%x size 0x%x runs past EOF 0x%x' % (off, sz, n))
                break
            recs.append(Rec(len(recs), off, rid, rel, cv & 0xFFFF, cv >> 16, sz))
            off += 16 + sz
        if off != n and not self.problems:
            self.problems.append('chain ends at 0x%x but file size is 0x%x' % (off, n))
        return recs

    def get(self, oid):
        """Object for id under the selected release view (None if absent / tombstoned)."""
        lst = self.by_id.get(oid)
        if not lst:
            return None
        if self.release == 'base':
            r = next((x for x in lst if x.rel == 1), None)
        elif self.release == 'max':
            r = lst[-1]
        else:
            lim = self.release_limit()
            cand = [x for x in lst if x.rel <= lim]
            r = cand[-1] if cand else None
        if r is None or r.cls == 0:
            return None
        return r

    def release_limit(self):
        """'current' (default) = highest ReleaseNumber <= preamble +0x10 (FReleaseNumbersAssigned); when +0x10
        is 0 (template PB) every release counts.  bookA.PhA showed that release 1 is the OLDEST copy and the
        highest release is what FotoLibro displays (file-format.md section 11)."""
        if self.release == 'current':
            return self.unk_0x10 if self.unk_0x10 >= 1 else self.max_release
        if self.release == 'max':
            return self.max_release
        if self.release == 'base':
            return 1
        return int(self.release)

    def view(self):
        return {i: self.get(i) for i in self.by_id if self.get(i) is not None}

    def view_label(self):
        if self.release == 'current':
            return 'current (highest release <= %d)' % self.release_limit()
        return str(self.release)

    # -------------------------------------------------------------- record decoding
    def decode(self, r):
        """Decode one record -> dict of fields (in file order).  Never raises."""
        d = {}
        rd = Reader(self.mm, r.body, r.end)
        try:
            c, v = r.cls, r.ver
            if c == 1:
                rd.schema(pick(ALBUM, v), d)
            elif c == 2:
                rd.schema(pick(SHEET, v), d)
            elif c == 3:
                rd.schema(pick(PAGE, v), d)
            elif c in LIST_CLASSES:
                cnt = rd.u32()
                if cnt > (r.size - 4) // 4:
                    raise Short('list count %d too large' % cnt)
                d['Count'] = cnt
                d['Items'] = list(rd.unpack('%dI' % cnt)) if cnt else []
            elif c in LAYER_CLASSES:
                rd.schema(pick(LAYER, v), d)
                sub = SUBCLASS.get(c)
                if sub is not None:
                    rd.schema(pick(sub, v), d)
                elif c == 15 and v >= 13:
                    # TGradientBox, current writer (code only, no sample): Count, (Position, AlphaColor)*, Direction
                    cnt = rd.i32()
                    if not 0 <= cnt <= 1000:
                        raise Short('gradient count %d implausible' % cnt)
                    d['Count'] = cnt
                    d['Stops'] = [{'Position': rd.i32(), 'AlphaColor': '0x%08X' % rd.u32()} for _ in range(cnt)]
                    d['Direction'] = rd.i32()
                else:
                    d['unk_subclass_hex'] = bytes(self.mm[rd.p:min(rd.p + 256, r.end)]).hex()
                    rd.p = r.end
            elif c in OTHER:
                rd.schema(pick(OTHER[c], v), d)
            else:
                d['unk_payload_hex'] = bytes(self.mm[r.body:min(r.body + 256, r.end)]).hex()
                rd.p = r.end
        except Short as e:
            d['decode_error'] = str(e)
        # what is left after the decoded fields?
        d['_consumed'] = rd.p - r.body
        left = r.end - rd.p
        if left > 0:
            win = bytes(self.mm[rd.p:rd.p + min(left, 65536)])
            nz = len(win.rstrip(b'\x00'))
            if nz:
                d['unk_tail_hex'] = win[:min(nz, 128)].hex()
                d['unk_tail_nonzero_len'] = nz
        return d


def flag_names(v):
    return [n for b, n in LAYER_FLAG_BITS if v & b] + (['unk_bits_0x%X' % (v & ~0x2FF)] if v & ~0x2FF else [])


def mm_of(px, ppi):
    return round(px * 25.4 / ppi, 2) if ppi else None


def visible_window(trim, src_w, src_h, frame_w, frame_h):
    """Centred cover-fit of the frame aspect inside Trim (or the whole image when Trim == 0).
    Trim R/B are inclusive.  Model from work\\pages\\notes.md section 6 (verified by image matching)."""
    if not (src_w and src_h and frame_w and frame_h):
        return None
    if any(trim):
        L, T, R, B = trim
    else:
        L, T, R, B = 0, 0, src_w - 1, src_h - 1
    cw, ch = R - L + 1, B - T + 1
    if cw <= 0 or ch <= 0:
        return None
    fa = frame_w / frame_h
    if cw / ch > fa:
        vh, vw = ch, ch * fa
    else:
        vw, vh = cw, cw / fa
    cx, cy = L + cw / 2, T + ch / 2
    return [round(cx - vw / 2, 1), round(cy - vh / 2, 1), round(cx + vw / 2, 1), round(cy + vh / 2, 1)]


def summary(p, r, d):
    c = r.cls
    if r.kind == 'free':
        return ''
    if c == 0:
        return 'tombstone'
    if 'decode_error' in d:
        return 'DECODE ERROR: ' + d['decode_error']
    if c == 1:
        return 'product=%s %sx%s mm %s dpi %sx%s px pages=%s spine=%s sheets->%s' % (
            d.get('ID'), d.get('HORZSIZE'), d.get('VERTSIZE'), d.get('PixelsPerInch'), d.get('Width'),
            d.get('Height'), d.get('NumberOfPages'), d.get('BackSize'), d.get('Sheets'))
    if c == 2:
        t = d.get('Thumbnail', {})
        return '%sx%s bleed=%s thumb=%sx%s pages->%s layers->%s flags=%s' % (
            d.get('Width'), d.get('Height'), d.get('BleedLeft'), t.get('width'), t.get('height'),
            d.get('Pages'), d.get('Layers'), d.get('Flags'))
    if c == 3:
        return 'Number=%s rect=(%s,%s,%s,%s) Category=%s' % (d.get('Number'), d.get('Left'), d.get('Top'),
                                                          d.get('Right'), d.get('Bottom'), d.get('Category'))
    if c in LIST_CLASSES:
        return 'n=%d [%s]' % (d['Count'], ','.join(str(i) for i in d['Items'][:40]) + (
            ',...' if d['Count'] > 40 else ''))
    if c in LAYER_CLASSES:
        b = d.get('Bitmap', {})
        s = '%r rect=(%s,%s,%s,%s) %sx%s rot=%s flags=0x%X bmp=%s' % (
            d.get('Name'), d.get('Left'), d.get('Top'), d.get('Right'), d.get('Bottom'), d.get('Width'),
            d.get('Height'), d.get('Rotation'), d.get('Flags', 0), b.get('fmt'))
        if 'width' in b:
            s += '(%sx%s)' % (b['width'], b['height'])
        if c == 4:
            s += ' FrameRef=%s Trim=%s' % (d.get('FrameRef'), d.get('Trim'))
        if c == 6:
            s += ' Value=%r' % d.get('Value')
        return s
    if c == 10:
        dd = d.get('Data', {})
        head = bytes(p.mm[dd.get('offset', 0):dd.get('offset', 0) + 16]) if dd else b''
        return 'FileType=%s len=%s magic=%s' % (d.get('FileType'), dd.get('length'), sniff(head))
    return ''


# ----------------------------------------------------------------------------- info
def cmd_info(args):
    p = PhA(args.file)
    p.release = args.release
    out = sys.stdout
    pr = lambda *a: print(*a, file=out)
    pr('file        : %s' % p.path)
    pr('size        : %d (0x%x)' % (p.size, p.size))
    pr('magic       : %s' % PHA_MAGIC.decode())
    pr('FileVersion : %d   (+0x08)' % p.file_version)
    pr('unk_0x0C    : %d   (+0x0C; 1 in every paged project, 2 in the 3 packed templates; meaning unknown)' % p.unk_0x0C)
    pr('unk_0x10    : %d   (+0x10; equals the highest ReleaseNumber in every paged file; max present = %d)' % (
        p.unk_0x10, p.max_release))
    pr('layout      : %s' % ('paged (every record ends on a 4096-byte boundary)' if p.paged else 'packed'))
    pr('release view: %s' % p.view_label())
    pr('')
    pr('%5s %-12s %-5s %3s %6s %3s %-17s %3s %11s %11s  %s' % ('#', 'offset', 'kind', 'sel', 'id', 'rel', 'class',
                                                              'ver', 'size', 'used', 'summary'))
    stats = {}
    for r in p.records:
        if r.kind == 'free':
            d = {}
        else:
            d = p.decode(r)
        used = d.get('_consumed', '')
        sel = '*' if r.kind != 'free' and p.get(r.id) is r else ''
        pr('%5d 0x%010x %-5s %3s %6d %3d %-17s %3d %11d %11s  %s' % (
            r.idx, r.off, r.kind, sel, r.id, r.rel, '%d:%s' % (r.cls, CLASS_NAMES.get(r.cls, '?')), r.ver, r.size,
            used, summary(p, r, d)))
        if 'unk_tail_hex' in d and r.kind != 'free':
            pr('%5s   unk_tail (%d non-zero bytes after decoded fields): %s' % ('', d['unk_tail_nonzero_len'],
                                                                           d['unk_tail_hex'][:96]))
        k = (r.kind if r.kind in ('free', 'tomb') else 'object')
        s = stats.setdefault(k, [0, 0])
        s[0] += 1
        s[1] += 16 + r.size
    pr('')
    pr('records: %d; ' % len(p.records) + '; '.join('%s %d (%d bytes)' % (k, v[0], v[1]) for k, v in sorted(stats.items())))
    cv = {}
    for r in p.view().values():
        cv[(r.cls, r.ver)] = cv.get((r.cls, r.ver), 0) + 1
    pr('objects in view by class:version: ' + ', '.join('%s:v%d=%d' % (CLASS_NAMES.get(c, c), v, n)
                                                         for (c, v), n in sorted(cv.items())))
    multi = {i: l for i, l in p.by_id.items() if len(l) > 1}
    if multi:
        pr('objects with several releases:')
        for i in sorted(multi):
            pr('   id %d: %s' % (i, ', '.join('rel %d %s@0x%x' % (r.rel, CLASS_NAMES.get(r.cls, '?'), r.off)
                                             for r in multi[i])))
    # how much does the selected view differ from release 1?
    saved = p.release
    p.release = 'base'
    base = p.view()
    p.release = saved
    cur = p.view()
    only_cur = sorted(set(cur) - set(base))
    only_base = sorted(set(base) - set(cur))
    changed = sorted(i for i in set(cur) & set(base) if cur[i] is not base[i])
    pr('view vs release 1: %d objects use a newer copy, %d exist only in the view (%s), %d only in release 1 (%s)' % (
        len(changed), len(only_cur), ','.join(map(str, only_cur[:30])) or '-', len(only_base),
        ','.join(map(str, only_base[:30])) or '-'))
    t = build_tree(p)
    pr('tree: root SheetList id %s, %d sheets, %d pages, %d layers; missing refs: %s; unreferenced: %s' % (
        t['root'], len(t['sheets']), t['npages'], t['nlayers'], t['missing'] or 'none',
        ', '.join('%d(%s)' % (i, CLASS_NAMES.get(c, '?')) for i, c in t['unreferenced']) or 'none'))
    pr('integrity: %s' % ('; '.join(p.problems) if p.problems else 'OK - record chain covers the file exactly'))
    p.close()


def build_tree(p):
    v = p.view()
    album = next((r for r in v.values() if r.cls == 1), None)
    ad = p.decode(album) if album else {}
    root = ad.get('Sheets') if ad.get('Sheets') in v else next((i for i, r in v.items() if r.cls == 7), None)
    seen, missing = set(), []

    def ref(i):
        if i:
            seen.add(i)
            if i not in v:
                missing.append(i)
        return v.get(i)

    if album:
        seen.add(album.id)
    sheets, npages, nlayers = [], 0, 0
    rl = ref(root)
    for sid in (p.decode(rl).get('Items', []) if rl else []):
        s = ref(sid)
        if not s:
            continue
        sd = p.decode(s)
        pl, ll = ref(sd.get('Pages')), ref(sd.get('Layers'))
        pages = p.decode(pl).get('Items', []) if pl else []
        layers = p.decode(ll).get('Items', []) if ll else []
        for i in pages:
            ref(i)
        for i in layers:
            lr = ref(i)
            if lr:
                ld = p.decode(lr)
                for k in ('FrameRef', 'Mask', 'Shadow', 'Image'):
                    if ld.get(k):
                        ref(ld[k])
                        if k == 'Mask':
                            m = v.get(ld[k])
                            if m:
                                md = p.decode(m)
                                if md.get('Stream') and isinstance(md['Stream'], int):
                                    ref(md['Stream'])
        npages += len(pages)
        nlayers += len(layers)
        sheets.append(sid)
    unref = sorted((i, r.cls) for i, r in v.items() if i not in seen)
    return {'album': album, 'album_fields': ad, 'root': root, 'sheets': sheets, 'npages': npages,
            'nlayers': nlayers, 'missing': sorted(set(missing)), 'unreferenced': unref}


# ----------------------------------------------------------------------------- pages
def clean(d, drop=('_consumed',)):
    return {k: v for k, v in d.items() if k not in drop}


def cmd_pages(args):
    p = PhA(args.file)
    p.release = args.release
    v = p.view()
    t = build_tree(p)
    ad = t['album_fields']
    ppi = ad.get('PixelsPerInch') or 254
    res = {
        'file': p.path,
        'preamble': {'magic': PHA_MAGIC.decode(), 'FileVersion': p.file_version, 'unk_0x0C': p.unk_0x0C,
                     'unk_0x10': p.unk_0x10, 'layout': 'paged' if p.paged else 'packed'},
        'release_view': p.view_label(),
        'max_release_present': p.max_release,
        'album': dict(id=t['album'].id, offset=t['album'].off, version=t['album'].ver, **clean(ad)) if t['album'] else None,
        'units': {'pixels_per_inch': ppi, 'px_per_mm': round(ppi / 25.4, 4),
                  'note': 'all geometry is in sheet pixels at PixelsPerInch; 254 dpi = 0.1 mm per px'},
        'spreads': [],
    }
    used_by = {}
    rootl = v.get(t['root'])
    for si, sid in enumerate(p.decode(rootl).get('Items', []) if rootl else []):
        s = v.get(sid)
        if not s:
            res['spreads'].append({'index': si, 'id': sid, 'error': 'missing'})
            continue
        sd = p.decode(s)
        sp = {'index': si, 'id': sid, 'offset': s.off, 'version': s.ver}
        for k, val in clean(sd).items():
            sp[k] = val
        sp['size_mm'] = [mm_of(sd.get('Width', 0), ppi), mm_of(sd.get('Height', 0), ppi)]
        sp['pages'] = []
        pl = v.get(sd.get('Pages'))
        for pid in (p.decode(pl).get('Items', []) if pl else []):
            pr_ = v.get(pid)
            if not pr_:
                sp['pages'].append({'id': pid, 'error': 'missing'})
                continue
            pd = p.decode(pr_)
            pg = {'id': pid, 'offset': pr_.off, 'version': pr_.ver}
            pg.update(clean(pd))
            pg['category_name'] = PAGE_CATEGORY.get(pd.get('Category'))
            pg['rect_mm'] = [mm_of(pd.get(k, 0), ppi) for k in ('Left', 'Top', 'Right', 'Bottom')]
            sp['pages'].append(pg)
        sp['elements'] = []
        ll = v.get(sd.get('Layers'))
        for z, eid in enumerate(p.decode(ll).get('Items', []) if ll else []):
            er = v.get(eid)
            if not er:
                sp['elements'].append({'id': eid, 'z': z, 'error': 'missing'})
                continue
            ed = p.decode(er)
            el = {'id': eid, 'z': z, 'offset': er.off, 'class': er.cls, 'class_name': CLASS_NAMES.get(er.cls),
                  'version': er.ver}
            el.update(clean(ed))
            if 'Flags' in ed:
                el['Flags_hex'] = '0x%X' % ed['Flags']
                el['Flags_names'] = flag_names(ed['Flags'])
            L, T, R, B = (ed.get(k, 0) for k in ('Left', 'Top', 'Right', 'Bottom'))
            w, h = ed.get('Width', R - L), ed.get('Height', B - T)
            el['geometry'] = {
                'bbox_px': [L, T, R, B], 'center_px': [(L + R) / 2, (T + B) / 2], 'size_px': [w, h],
                'rotation_deg': ed.get('Rotation', 0),
                'bbox_mm': [mm_of(x, ppi) for x in (L, T, R, B)],
                'center_mm': [mm_of((L + R) / 2, ppi), mm_of((T + B) / 2, ppi)],
                'size_mm': [mm_of(w, ppi), mm_of(h, ppi)],
            }
            if ed.get('Name') == '%PRODUCTMASK%':
                # HAB id 8: Width/Height (300x217) = bitmap size, bbox 2079x1476 = drawn size
                el['geometry']['note'] = ('product mask: Width/Height is the bitmap size, not the frame size; '
                                          'the bitmap is stretched to the bbox')
            if er.cls == 4:
                fr = v.get(ed.get('FrameRef'))
                if ed.get('FrameRef'):
                    used_by.setdefault(ed['FrameRef'], []).append(eid)
                if fr and fr.cls == 10:
                    fd = p.decode(fr)
                    dd = fd.get('Data', {})
                    head = bytes(p.mm[dd['offset']:dd['offset'] + 16]) if dd.get('length') else b''
                    img = {'id': fr.id, 'FileType': fd.get('FileType'), 'data_offset': dd.get('offset'),
                           'data_length': dd.get('length'), 'magic': sniff(head)}
                    if dd.get('length'):
                        img.update(image_dims(p.mm, dd['offset'], dd['length'], img['magic']))
                    el['original_image'] = img
                    el['crop'] = {'Trim': ed.get('Trim'), 'ImageFillFlag': ed.get('ImageFillFlag'),
                                  'visible_src_window': visible_window(ed.get('Trim', [0] * 4), img.get('width'),
                                                                       img.get('height'), w, h),
                                  'note': 'visible window = centred cover-fit of frame aspect inside Trim '
                                          '(inclusive R/B) or the whole image when Trim is all zero; '
                                          'EXIF orientation not applied'}
                elif ed.get('FrameRef'):
                    el['original_image'] = {'id': ed['FrameRef'], 'error': 'missing or not ImageData'}
                if ed.get('Mask'):
                    m = v.get(ed['Mask'])
                    if m:
                        md = p.decode(m)
                        mo = dict(id=ed['Mask'], offset=m.off, version=m.ver, **clean(md))
                        st = md.get('Stream')
                        if isinstance(st, dict) and st.get('length'):
                            mg = sniff(bytes(p.mm[st['offset']:st['offset'] + 16]))
                            mo['stream_magic'] = mg
                            mo.update({'stream_' + k: val for k, val in
                                       image_dims(p.mm, st['offset'], st['length'], mg).items()})
                        mo['note'] = ('Stream = the library mask file byte for byte (bookA 483: Mascara07H.tif, '
                                      'FileType 1 = grayscale TIFF, white = visible), stretched to the frame '
                                      'Width x Height. The cached layer Bitmap already has the mask applied.')
                        el['mask_object'] = mo
                    else:
                        el['mask_object'] = {'id': ed['Mask'], 'error': 'missing'}
            if er.cls == 5 and ed.get('Data', {}).get('length'):
                dd = ed['Data']
                txt = bytes(p.mm[dd['offset']:dd['offset'] + dd['length']]).decode('cp1252', 'replace')
                el['text'] = parse_wptools(txt)
                if not args.no_markup:
                    el['text']['markup'] = txt
            if er.cls == 11 and ed.get('Image'):
                used_by.setdefault(ed['Image'], []).append(eid)
            if ed.get('Shadow'):
                sh = v.get(ed['Shadow'])
                el['shadow_object'] = dict(id=ed['Shadow'], **clean(p.decode(sh))) if sh else {'id': ed['Shadow'],
                                                                                            'error': 'missing'}
            sp['elements'].append(el)
        res['spreads'].append(sp)
    emb = []
    for i, r in sorted(v.items()):
        if r.cls == 10:
            fd = p.decode(r)
            dd = fd.get('Data', {})
            head = bytes(p.mm[dd['offset']:dd['offset'] + 16]) if dd.get('length') else b''
            e = {'id': i, 'offset': r.off, 'FileType': fd.get('FileType'), 'data_offset': dd.get('offset'),
                 'data_length': dd.get('length'), 'magic': sniff(head), 'used_by': used_by.get(i, [])}
            if dd.get('length'):
                e.update(image_dims(p.mm, dd['offset'], dd['length'], e['magic']))
            emb.append(e)
    res['embedded_files'] = emb
    res['summary'] = {'spreads': len(t['sheets']), 'pages': t['npages'], 'elements': t['nlayers'],
                      'missing_refs': t['missing'],
                      'unreferenced_objects': [{'id': i, 'class': CLASS_NAMES.get(c)} for i, c in t['unreferenced']]}
    res['multi_release_ids'] = {str(i): [{'release': r.rel, 'class': CLASS_NAMES.get(r.cls), 'offset': r.off}
                                         for r in l] for i, l in p.by_id.items() if len(l) > 1}
    res['problems'] = p.problems
    s = json.dumps(res, ensure_ascii=False, indent=1)
    if args.output:
        with open(args.output, 'w', encoding='utf-8') as f:
            f.write(s)
        print('wrote %s (%d spreads, %d pages, %d elements)' % (args.output, len(t['sheets']), t['npages'],
                                                                 t['nlayers']))
    else:
        sys.stdout.write(s + '\n')
    p.close()


# ----------------------------------------------------------------------------- images
SIGS = [(10001, b'TIEBITMAPRAW'), (3, b'\xff\xd8\xff'), (8, b'\x89PNG\r\n\x1a\n'), (1, b'II*\x00'),
        (1, b'MM\x00*')]


def scan_blobs(mm, start, end, total):
    """Signature scan for [u32 fmt][u32 len][magic] blobs inside [start,end) (used for free/stale space)."""
    found = []
    for fmt, mag in SIGS:
        q = mm.find(mag, start + 8, end)
        while q >= 0:
            f_, ln = struct.unpack_from('<Ii', mm, q - 8)
            if (f_ == fmt or (fmt == 1 and f_ in (1, 8)) or (fmt == 8 and f_ == 1)) and 0 < ln and q + ln <= total:
                found.append((q - 8, f_, ln, q))
            q = mm.find(mag, q + 1, end)
    found.sort()
    res, lim = [], -1
    for b in found:
        if b[0] >= lim:
            res.append(b)
            lim = b[3] + b[2]
    return res


def cmd_images(args):
    p = PhA(args.file)
    p.release = args.release
    os.makedirs(args.outdir, exist_ok=True)
    v = p.view()
    # which records to process
    if args.all_releases:
        recs = [r for r in p.records if r.kind not in ('free', 'tomb')]
    else:
        recs = sorted(v.values(), key=lambda r: r.off)
    # element metadata + who uses which original
    # names are taken from the referencing records themselves (not from the view), so that with
    # --all-releases an original referenced only by a non-selected release still gets its source path
    used_by, names = {}, {}
    for r in recs:
        if r.cls in LAYER_CLASSES:
            d = p.decode(r)
            for k in ('FrameRef', 'Image'):
                if d.get(k):
                    if r.id not in used_by.setdefault(d[k], []):
                        used_by[d[k]].append(r.id)
                    if d.get('Name'):
                        names.setdefault(d[k], set()).add(d['Name'])
    rows = []
    cols = ['out_file', 'role', 'state', 'selected', 'record_id', 'release', 'class', 'class_name', 'record_offset',
            'blob_offset', 'payload_offset', 'fmt', 'kind', 'stored_bytes', 'width', 'height', 'has_alpha',
            'alpha_all_opaque', 'element_name', 'bbox', 'size', 'rotation', 'frame_ref', 'trim', 'used_by',
            'source_path', 'exif_datetime', 'exif_orientation', 'md5', 'note']

    def emit(r, role, blob_off, fmt, size, payload_off, meta, state):
        row = {c: '' for c in cols}
        row.update(role=role, state=state, selected=int(r is not None and v.get(r.id) is r),
                   record_id=r.id if r else '', release=r.rel if r else '',
                   **{'class': r.cls if r else ''}, class_name=CLASS_NAMES.get(r.cls, '') if r else '',
                   record_offset='0x%X' % r.off if r else '', blob_offset='0x%X' % blob_off,
                   payload_offset='0x%X' % payload_off, fmt=fmt, stored_bytes=size)
        row.update(meta)
        head = bytes(p.mm[payload_off:payload_off + 16])
        kind = sniff(head)
        row['kind'] = kind
        row['md5'] = hashlib.md5(p.mm[payload_off:payload_off + size]).hexdigest()
        base = '%010X_%s%s_%s' % (r.off if r else blob_off, role, r.id if r else '', kind.lower()[:8])
        notes = []
        try:
            if kind == 'TIEBITMAPRAW':
                info = bitmap_info(p.mm, 10001, payload_off, size)
                row.update(width=info.get('width'), height=info.get('height'), has_alpha=info.get('has_alpha', ''),
                           alpha_all_opaque=info.get('alpha_all_opaque_flag', ''))
                if not info.get('length_formula_ok'):
                    notes.append('length formula mismatch')
                if info.get('pixel_format') != 5:
                    notes.append('pixel_format %s not decoded' % info.get('pixel_format'))
                elif not args.no_pixels:
                    rows_, ch = raw_rows(p.mm, payload_off, info['width'], info['height'], info.get('has_alpha'),
                                         force_rgb=args.opaque_rgb)
                    fn = base + '.png'
                    write_png(os.path.join(args.outdir, fn), info['width'], info['height'], rows_, ch)
                    row['out_file'] = fn
            elif kind in ('JPEG', 'PNG'):
                info = image_dims(p.mm, payload_off, size, kind)
                row.update(width=info.get('width', ''), height=info.get('height', ''),
                           exif_datetime=info.get('exif_datetime', ''),
                           exif_orientation=info.get('exif_orientation', ''))
                if kind == 'PNG':
                    row['has_alpha'] = int(info.get('png_colortype') in (4, 6))
                if not args.no_pixels:
                    fn = base + ('.jpg' if kind == 'JPEG' else '.png')
                    with open(os.path.join(args.outdir, fn), 'wb') as f:
                        f.write(p.mm[payload_off:payload_off + size])
                    row['out_file'] = fn
            elif kind == 'TIFF':
                info = image_dims(p.mm, payload_off, size, kind)
                row.update(width=info.get('width', ''), height=info.get('height', ''),
                           has_alpha=int(info.get('tiff_spp') in (2, 4)))
                if not args.no_pixels:
                    buf = bytes(p.mm[payload_off:payload_off + size])
                    fn = base + '.tif'
                    with open(os.path.join(args.outdir, fn), 'wb') as f:
                        f.write(buf)
                    row['out_file'] = fn
                    dec = tiff_decode(buf)
                    if dec:
                        w, h, spp, px = dec
                        rl = w * spp
                        write_png(os.path.join(args.outdir, base + '.png'), w, h,
                                  (px[y * rl:(y + 1) * rl] for y in range(h)), spp)
                        row['out_file'] += ' ' + base + '.png'
                    else:
                        notes.append('TIFF variant not decoded')
            else:
                if not args.no_pixels:
                    fn = base + '.bin'
                    with open(os.path.join(args.outdir, fn), 'wb') as f:
                        f.write(p.mm[payload_off:payload_off + size])
                    row['out_file'] = fn
                notes.append('unknown payload type')
        except Exception as ex:  # keep going on odd blobs
            notes.append('decode error: %s' % ex)
        row['note'] = ' '.join(x for x in [row.get('note', '')] + notes if x)
        rows.append(row)

    for r in recs:
        if r.cls == 2 and args.no_thumbs:
            continue
        d = p.decode(r)
        state = r.kind
        meta = {}
        if r.cls in LAYER_CLASSES:
            meta = dict(element_name=d.get('Name', ''),
                        bbox='%s,%s,%s,%s' % tuple(d.get(k, '') for k in ('Left', 'Top', 'Right', 'Bottom')),
                        size='%sx%s' % (d.get('Width', ''), d.get('Height', '')), rotation=d.get('Rotation', ''),
                        frame_ref=d.get('FrameRef', d.get('Image', '')),
                        trim=','.join(map(str, d['Trim'])) if 'Trim' in d else '')
        bms = []
        if r.cls == 2 and isinstance(d.get('Thumbnail'), dict):
            bms.append(('thumbnail', d['Thumbnail']))
        if r.cls in LAYER_CLASSES and isinstance(d.get('Bitmap'), dict):
            bms.append(('layer', d['Bitmap']))
        if r.cls == 16 and isinstance(d.get('Brush'), dict):
            bms.append(('brush', d['Brush']))
        for role, bm in bms:
            if bm.get('size'):
                emit(r, role, bm['offset'] - 8, bm['fmt'], bm['size'], bm['offset'], meta, state)
        if r.cls == 10 and d.get('Data', {}).get('length'):
            dd = d['Data']
            users = used_by.get(r.id, [])
            srcs = sorted(names.get(r.id, ()))
            emit(r, 'original', dd['offset'] - 8, d.get('FileType'), dd['length'], dd['offset'],
                 dict(used_by=' '.join(map(str, users)), source_path=' | '.join(srcs)), state)
        if r.cls == 14 and d.get('Stream', {}).get('length'):
            dd = d['Stream']
            emit(r, 'mask', dd['offset'] - 4, d.get('FileType'), dd['length'], dd['offset'],
                 dict(element_name=d.get('Name', '')), state)
        if 'decode_error' in d:
            rows.append({c: '' for c in cols} | {'role': 'error', 'record_id': r.id, 'record_offset': '0x%X' % r.off,
                                                 'note': d['decode_error']})
    if args.free:
        for r in p.records:
            if r.kind in ('free', 'tomb') or (not args.all_releases and r is not v.get(r.id)):
                for blob in scan_blobs(p.mm, r.body, r.end, p.size):
                    emit(r if r.kind != 'free' else None, 'stale' if r.kind != 'free' else 'free', blob[0], blob[1],
                         blob[2], blob[3], {'note': 'from %s extent at 0x%X' % (r.kind, r.off)}, r.kind)
    with open(os.path.join(args.outdir, 'index.csv'), 'w', newline='', encoding='utf-8') as f:
        w = csv.DictWriter(f, cols, extrasaction='ignore')
        w.writeheader()
        w.writerows(rows)
    by = {}
    for r in rows:
        by[r['role']] = by.get(r['role'], 0) + 1
    print('%s: %d images (%s) -> %s' % (p.path, len(rows), ', '.join('%s %d' % kv for kv in sorted(by.items())),
                                        args.outdir))
    p.close()


# ----------------------------------------------------------------------------- layout
LKINDS = {0x82: 'photo', 0x83: 'text', 0x84: 'barcode', 0x85: 'image'}


def parse_mask_blob(b, off, n):
    r = Reader(b, off, off + n)
    if bytes(b[off:off + 8]) != b'.mask@AB':
        return {'magic': bytes(b[off:off + 8]).hex()}
    r.p += 8
    d = {'magic': '.mask@AB', 'version': r.u32(), 'Width': r.i32(), 'Height': r.i32(), 'unk_i32': r.i32(),
         'inner_rect': list(r.unpack('4i')), 'outline_rect': list(r.unpack('4i'))}
    imgs = []
    for _ in range(r.i32()):
        kind = r.i32()
        o, ln = r.blob()
        imgs.append({'kind': kind, 'offset': o, 'length': ln, 'magic': sniff(bytes(b[o:o + 12])),
                     **image_dims(b, o, ln, sniff(bytes(b[o:o + 12])))})
    d['images'] = imgs
    d['leftover'] = off + n - r.p
    return d


def cmd_layout(args):
    sz = os.path.getsize(args.file)
    if sz > 100 * 1024 * 1024:
        raise SystemExit('layout file larger than 100 MB - refusing')
    with open(args.file, 'rb') as f:
        b = f.read()
    if b[:8] != LAYOUT_MAGIC:
        raise SystemExit('not an AB#24kfd layout file')
    r = Reader(b, 0, len(b))
    r.p = 8
    h = {'file': args.file, 'size': len(b), 'FVersion': r.u32(), 'FLen': r.u32(), 'FCheckSum': r.u32(),
         'unk_0x14': r.u32()}
    ver = h['FVersion']
    h['Name'] = r.string()
    if ver <= 11:
        h['HORZSIZE_mm'], h['VERTSIZE_mm'], h['PixelsPerInch'], h['PixelsPerInchY'] = r.unpack('4i')
        h['Width'], h['Height'] = r.unpack('2i')
    else:
        h['Width'], h['Height'], h['PixelsPerInch'] = r.unpack('3i')
    h['AlphaColor'] = '0x%08X' % r.u32()
    h['unk_i32_a'] = r.i32()
    h['unk_u8_a'], h['unk_u8_b'] = r.u8(), r.u8()
    pages = []
    for _ in range(r.i32()):
        L, T, R_, B = r.unpack('4i')
        k = r.i32()
        pages.append({'rect': [L, T, R_, B], 'kind': k, 'kind_name': PAGE_CATEGORY.get(k)})
    h['pages'] = pages
    els = []
    n = r.i32()
    for i in range(n):
        e = {'index': i, 'offset': r.p}
        k = r.u8()
        e['kind'] = LKINDS.get(k, '0x%02X' % k)
        e['kind_byte'] = k
        e['Name'] = r.string()
        e['rect'] = list(r.unpack('4i'))
        e['AlphaColor'] = '0x%08X' % r.u32()
        e['Transparency'] = r.i32()
        e['Rotation'] = r.i32()
        e['Flags'] = r.u32()
        e['Flags_names'] = flag_names(e['Flags'])
        if ver >= 14:
            e['unk_u8_v14'] = r.u8()
        if k == 0x82:
            e['unk_32_hex'] = bytes(r.unpack('32s')[0]).hex()
            o, ln = r.blob()
            e['image'] = {'offset': o, 'length': ln, 'magic': sniff(b[o:o + 12]) if ln else ''}
            e['unk_i32_a'] = r.i32()
            e['MaskFileType'] = r.i32()
            e['unk_i32_b'], e['unk_i32_c'] = r.i32(), r.i32()
            o, ln = r.blob()
            e['mask'] = parse_mask_blob(b, o, ln) if ln else None
        elif k == 0x83:
            e['Margins'] = list(r.unpack('4i'))
            e['FontName'] = r.string()
            e['FontColor'] = '0x%08X' % r.u32()
            e['FontHeight'] = r.i32()
            e['unk_u8_a'], e['unk_u8_b'] = r.u8(), r.u8()
            o, ln = r.blob()
            txt = b[o:o + ln].decode('cp1252', 'replace')
            e['text'] = parse_wptools(txt)
            if not args.no_markup:
                e['text']['markup'] = txt
            e['unk_u8_trailer'] = r.u8()
        elif k == 0x85:
            e['unk_u32'] = r.u32()
            o, ln = r.blob()
            e['image'] = {'offset': o, 'length': ln, 'magic': sniff(b[o:o + 12]) if ln else ''}
            if ln:
                e['image'].update(image_dims(b, o, ln, e['image']['magic']))
        elif k == 0x84:
            e['unk_38_hex'] = bytes(r.unpack('38s')[0]).hex()
            e['Value'] = r.string()
        else:
            e['error'] = 'unknown element kind; stopping'
            els.append(e)
            break
        els.append(e)
    h['elements'] = els
    h['consumed'] = r.p
    h['leftover'] = len(b) - r.p
    if args.extract:
        os.makedirs(args.extract, exist_ok=True)
        base = os.path.basename(os.path.dirname(args.file)) + '_' + os.path.basename(args.file)
        ext = {'PNG': 'png', 'JPEG': 'jpg', 'TIFF': 'tif'}
        for e in els:
            im = e.get('image')
            if im and im['length']:
                fn = os.path.join(args.extract, '%s_el%d.%s' % (base, e['index'], ext.get(im['magic'], 'bin')))
                with open(fn, 'wb') as f:
                    f.write(b[im['offset']:im['offset'] + im['length']])
            for j, mi in enumerate((e.get('mask') or {}).get('images', [])):
                fn = os.path.join(args.extract, '%s_el%d_mask%d.%s' % (base, e['index'], j,
                                                                       ext.get(mi['magic'], 'bin')))
                with open(fn, 'wb') as f:
                    f.write(b[mi['offset']:mi['offset'] + mi['length']])
    sys.stdout.write(json.dumps(h, ensure_ascii=False, indent=1) + '\n')


# ----------------------------------------------------------------------------- main
def main(argv=None):
    ap = argparse.ArgumentParser(description='FotoLibro .PhA / layout decoder (read-only)')
    sub = ap.add_subparsers(dest='cmd', required=True)

    def rel(a):
        a.add_argument('--release', default='current',
                       help="object release view: 'current' (default: highest release <= preamble +0x10, i.e. "
                            "the state FotoLibro shows), 'max', 'base' (release 1 = OLDEST copy), or N "
                            "(highest <= N)")

    a = sub.add_parser('info')
    a.add_argument('file')
    rel(a)
    a = sub.add_parser('pages')
    a.add_argument('file')
    a.add_argument('-o', '--output')
    a.add_argument('--no-markup', action='store_true', help='omit raw WPTools markup')
    rel(a)
    a = sub.add_parser('images')
    a.add_argument('file')
    a.add_argument('outdir')
    a.add_argument('--no-pixels', action='store_true', help='index.csv only')
    a.add_argument('--no-thumbs', action='store_true', help='skip sheet thumbnails')
    a.add_argument('--all-releases', action='store_true', help='also extract non-selected releases')
    a.add_argument('--free', action='store_true', help='signature-scan free extents/tombstones/old releases')
    a.add_argument('--opaque-rgb', action='store_true', help='always write RGB (drop alpha plane)')
    rel(a)
    a = sub.add_parser('layout')
    a.add_argument('file')
    a.add_argument('--extract')
    a.add_argument('--no-markup', action='store_true')
    args = ap.parse_args(argv)
    if getattr(args, 'release', 'current') not in ('current', 'base', 'max') and not str(args.release).isdigit():
        ap.error('--release must be current, base, max or a number')
    {'info': cmd_info, 'pages': cmd_pages, 'images': cmd_images, 'layout': cmd_layout}[args.cmd](args)


if __name__ == '__main__':
    main()
