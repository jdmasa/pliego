#!/usr/bin/env python3
r"""pha_diff.py - compare two FotoLibro .PhA files (or two release views) record by record.  Read-only.

usage
  python pha_diff.py A.PhA B.PhA                      match every record by (ObjectNumber, ReleaseNumber)
  python pha_diff.py A.PhA B.PhA --view max           compare the 'max' release view of both files (match by id)
  python pha_diff.py X.PhA X.PhA --view-a base --view-b max   what the undo releases changed inside one file
  python pha_diff.py A.PhA B.PhA --blocks             raw 4096-byte block diff (no decoding at all)
options
  --skip-class 6,2    ignore classes (6 = barcode, its envelope number may change on every open)
  --max-lines N       max raw-word lines printed per record (default 40)

Output
  * preamble differences (FileVersion, unk_0x0C, unk_0x10 = highest release)
  * objects only in A / only in B (with the pha_dump one-line summary)
  * for matched objects: every differing decoded field.  Fixed-size fields are also shown word by word:
      field  @A <file offset> B <file offset> (+<payload offset>)  hexA -> hexB  i32 a -> b  f32 a -> b [f64 a -> b]
    Blobs (bitmaps, embedded files, WPTools text) are compared by length + md5, with a short description.
    Bytes after the last decoded field (unk_tail) are diffed raw.
Uses the container + record logic of pha_dump.py (same folder).  If it cannot be imported, falls back to --blocks.
"""
import argparse
import hashlib
import math
import mmap
import os
import struct
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
try:
    import pha_dump as P
except Exception as e:  # pragma: no cover
    P = None
    _IMPORT_ERR = e

BLOB_TYPES = ('bitmap', 'bytes')
VAR_TYPES = ('str', 'font')


# ----------------------------------------------------------------------------- number formatting
def _f32(b):
    v = struct.unpack('<f', b)[0]
    return '%.6g' % v if math.isfinite(v) else str(v)


def _f64(b):
    v = struct.unpack('<d', b)[0]
    return '%.10g' % v if math.isfinite(v) else str(v)


def word_lines(label, mmA, offA, mmB, offB, n, rel0, maxl):
    """Compare n bytes word by word; return printable lines for differing 4-byte words."""
    out = []
    a = bytes(mmA[offA:offA + n])
    b = bytes(mmB[offB:offB + n])
    if a == b:
        return out
    for k in range(0, n, 4):
        wa, wb = a[k:k + 4], b[k:k + 4]
        if wa == wb:
            continue
        s = '    %-22s @A 0x%x B 0x%x (+0x%x)  %s -> %s' % (label + ('' if n <= 4 else '[+%d]' % k), offA + k, offB + k,
                                                          rel0 + k, wa.hex(), wb.hex())
        if len(wa) == 4 and len(wb) == 4:
            s += '  i32 %d -> %d  u32 0x%08x -> 0x%08x  f32 %s -> %s' % (
                struct.unpack('<i', wa)[0], struct.unpack('<i', wb)[0], struct.unpack('<I', wa)[0],
                struct.unpack('<I', wb)[0], _f32(wa), _f32(wb))
            if (rel0 + k) % 8 == 0 and k + 8 <= n:
                s += '  f64 %s -> %s' % (_f64(a[k:k + 8]), _f64(b[k:k + 8]))
            elif (rel0 + k) % 8 == 4 and k >= 4:
                s += '  (f64@-4 %s -> %s)' % (_f64(a[k - 4:k + 4]), _f64(b[k - 4:k + 4]))
        out.append(s)
        if len(out) >= maxl:
            out.append('    ... (more differences in %s truncated, raise --max-lines)' % label)
            break
    return out


# ----------------------------------------------------------------------------- block mode (no pha_dump)
def block_diff(pa, pb, maxl):
    with open(pa, 'rb') as fa, open(pb, 'rb') as fb:
        sa, sb = os.fstat(fa.fileno()).st_size, os.fstat(fb.fileno()).st_size
        print('sizes: A %d  B %d' % (sa, sb))
        ma = mmap.mmap(fa.fileno(), 0, access=mmap.ACCESS_READ) if sa else b''
        mb = mmap.mmap(fb.fileno(), 0, access=mmap.ACCESS_READ) if sb else b''
        n = min(sa, sb)
        ndiff = 0
        for o in range(0, n, 4096):
            m = min(4096, n - o)
            if ma[o:o + m] == mb[o:o + m]:
                continue
            ndiff += 1
            hA = struct.unpack_from('<4I', ma, o) if o + 16 <= sa else None
            hB = struct.unpack_from('<4I', mb, o) if o + 16 <= sb else None
            print('block 0x%x differs   first16 A %s  B %s' % (o, bytes(ma[o:o + 16]).hex(), bytes(mb[o:o + 16]).hex()))
            if hA and hB:
                print('    as record header (id, rel, class|ver<<16, size): A %s  B %s' % (hA, hB))
            for ln in word_lines('block', ma, o, mb, o, m, o, maxl):
                print(ln)
        if sa != sb:
            print('tail: %d bytes only in %s from 0x%x' % (abs(sa - sb), 'A' if sa > sb else 'B', n))
        print('%d differing blocks of %d compared' % (ndiff, (n + 4095) // 4096))


# ----------------------------------------------------------------------------- traced decoding
if P is not None:
    class _TReader(P.Reader):
        last = None

        def __init__(self, *a):
            super().__init__(*a)
            self.spans = []
            _TReader.last = self

        def schema(self, spec, out):
            for name, typ in P._parse_schema(spec):
                st = self.p
                out[name] = self.read(typ)
                self.spans.append((name, typ, st, self.p))
            return out

    P.Reader = _TReader  # PhA.decode looks the class up in the module namespace


def traced(p, r):
    d = p.decode(r)
    rd = _TReader.last
    spans = list(rd.spans) if rd is not None else []
    if r.cls in P.LIST_CLASSES and 'Items' in d:
        spans = [('Count', 'u32', r.body, r.body + 4)]
    consumed = d.get('_consumed', 0)
    return d, spans, consumed


def blob_desc(d):
    if isinstance(d, dict):
        bits = ['len=%s' % d.get('size', d.get('length'))]
        for k in ('fmt_name', 'magic', 'width', 'height'):
            if k in d:
                bits.append('%s=%s' % (k, d[k]))
        return ' '.join(bits)
    return repr(d)


def text_diff(pa, va, pb, vb):
    """WPTools markup: show plain text and the style/format tokens that differ."""
    import re
    out = []
    try:
        ta = bytes(pa.mm[va['offset']:va['offset'] + va['length']]).decode('cp1252', 'replace')
        tb = bytes(pb.mm[vb['offset']:vb['offset'] + vb['length']]).decode('cp1252', 'replace')
    except (KeyError, TypeError):
        return out
    xa, xb = P.parse_wptools(ta), P.parse_wptools(tb)
    if xa.get('plain_text') != xb.get('plain_text'):
        out.append('      text A %r' % xa.get('plain_text'))
        out.append('      text B %r' % xb.get('plain_text'))
    tok = re.compile(r'(\w+):((?:&#39;|\')?[^;\]"]*?(?:&#39;|\')?);')
    ka, kb = tok.findall(ta), tok.findall(tb)
    sa_, sb_ = set(ka), set(kb)
    gone = [k + ':' + v for k, v in ka if (k, v) not in sb_]
    new = [k + ':' + v for k, v in kb if (k, v) not in sa_]
    if gone:
        out.append('      style tokens only in A: %s' % ', '.join(dict.fromkeys(gone)))
    if new:
        out.append('      style tokens only in B: %s' % ', '.join(dict.fromkeys(new)))
    if not out:
        out.append('      (markup differs only in structure; compare with pha_dump.py pages)')
    return out


def nonzero_end(mm, start, end):
    win = bytes(mm[start:min(end, start + 65536)])
    return start + len(win.rstrip(b'\x00'))


def diff_pair(pa, ra, pb, rb, maxl):
    lines = []
    if (ra.cls, ra.ver) != (rb.cls, rb.ver):
        lines.append('    class:version %d:%d -> %d:%d' % (ra.cls, ra.ver, rb.cls, rb.ver))
    if ra.cls == 0 or rb.cls == 0:
        if ra.cls != rb.cls:
            lines.append('    tombstone status changed')
        return lines
    da, sa, ca = traced(pa, ra)
    db, sb, cb = traced(pb, rb)
    for k in ('decode_error',):
        if da.get(k) or db.get(k):
            lines.append('    %s: A %r  B %r' % (k, da.get(k), db.get(k)))
    # lists: semantic compare
    if ra.cls in P.LIST_CLASSES and ra.cls == rb.cls:
        ia, ib = da.get('Items', []), db.get('Items', [])
        if ia != ib:
            lines.append('    Items A %s' % ia)
            lines.append('    Items B %s' % ib)
            add = [i for i in ib if i not in ia]
            rem = [i for i in ia if i not in ib]
            if add:
                lines.append('      added %s' % add)
            if rem:
                lines.append('      removed %s' % rem)
            if not add and not rem:
                lines.append('      same members, order changed (z-order / book order)')
        return lines
    mapb = {s[0]: s for s in sb}
    last_a = last_b = None
    same_layout = [s[0] for s in sa] == [s[0] for s in sb]
    for name, typ, a0, a1 in sa:
        if name not in mapb:
            lines.append('    %-22s only in A (%r)' % (name, da.get(name)))
            continue
        _, _, b0, b1 = mapb[name]
        last_a, last_b = a1, b1
        va, vb = da.get(name), db.get(name)
        if typ in BLOB_TYPES:
            ha = hashlib.md5(pa.mm[a0:a1]).hexdigest()
            hb = hashlib.md5(pb.mm[b0:b1]).hexdigest()
            if ha != hb:
                lines.append('    %-22s blob changed: A %s md5 %s | B %s md5 %s' % (
                    name, blob_desc(va), ha[:12], blob_desc(vb), hb[:12]))
                if ra.cls == 5 and name == 'Data':
                    lines.extend(text_diff(pa, va, pb, vb))
            continue
        if typ in VAR_TYPES or (a1 - a0) != (b1 - b0):
            if va != vb:
                lines.append('    %-22s %r -> %r' % (name, va, vb))
            continue
        if bytes(pa.mm[a0:a1]) != bytes(pb.mm[b0:b1]):
            lines.append('    %-22s %r -> %r' % (name, va, vb))
            lines.extend(word_lines(name, pa.mm, a0, pb.mm, b0, a1 - a0, a0 - ra.body, maxl))
    for name, typ, b0, b1 in sb:
        if name not in {s[0] for s in sa}:
            lines.append('    %-22s only in B (%r)' % (name, db.get(name)))
    # raw diff of anything after the decoded fields (unk tail, undecoded classes)
    ta = ra.body + ca
    tb = rb.body + cb
    ea = nonzero_end(pa.mm, ta, ra.end)
    eb = nonzero_end(pb.mm, tb, rb.end)
    n = max(ea - ta, eb - tb)
    if n > 0:
        n = min(n, ra.end - ta, rb.end - tb)
        tl = word_lines('unk_tail', pa.mm, ta, pb.mm, tb, n, ca, maxl)
        if tl:
            lines.append('    bytes after decoded fields differ (A %d non-zero, B %d non-zero):' % (ea - ta, eb - tb))
            lines.extend(tl)
    if not same_layout and not lines:
        lines.append('    field layout differs (different versions)')
    if ra.size != rb.size and not lines:
        lines.append('    only the record capacity changed: Size %d -> %d' % (ra.size, rb.size))
    return lines


def view_map(p, view):
    if view == 'all':
        return {(r.id, r.rel): r for r in p.records if r.kind != 'free'}
    p.release = view
    return {(i, None): r for i, r in p.view().items()}


def label(p, r):
    try:
        return P.summary(p, r, p.decode(r))
    except Exception as e:  # never crash on a summary
        return 'summary failed: %s' % e


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument('a')
    ap.add_argument('b')
    ap.add_argument('--view', default=None, help="all (default: match by id+release) | current | base | max | N")
    ap.add_argument('--view-a', default=None)
    ap.add_argument('--view-b', default=None)
    ap.add_argument('--blocks', action='store_true', help='raw 4096-byte block diff')
    ap.add_argument('--skip-class', default='', help='comma list of class ids to ignore, e.g. 6')
    ap.add_argument('--max-lines', type=int, default=40)
    args = ap.parse_args(argv)
    if args.blocks or P is None:
        if P is None:
            print('pha_dump.py not importable (%s); using block mode' % _IMPORT_ERR)
        block_diff(args.a, args.b, args.max_lines)
        return
    skip = {int(x) for x in args.skip_class.split(',') if x.strip()}
    va = args.view_a or args.view or 'all'
    vb = args.view_b or args.view or 'all'
    if (va == 'all') != (vb == 'all'):
        ap.error("'all' cannot be combined with a release view")
    pa, pb = P.PhA(args.a), P.PhA(args.b)
    print('A: %s  (%d bytes, %s, view %s)' % (args.a, pa.size, 'paged' if pa.paged else 'packed', va))
    print('B: %s  (%d bytes, %s, view %s)' % (args.b, pb.size, 'paged' if pb.paged else 'packed', vb))
    for nm in ('file_version', 'unk_0x0C', 'unk_0x10'):
        x, y = getattr(pa, nm), getattr(pb, nm)
        print('preamble %-12s %s%s' % (nm, x, '' if x == y else ' -> %s   <-- differs' % y))
    for p, tag in ((pa, 'A'), (pb, 'B')):
        fr = [r for r in p.records if r.kind == 'free']
        rels = sorted({r.rel for r in p.records if r.kind != 'free'})
        print('%s: %d records, %d free extents (%d bytes), releases present %s%s' % (
            tag, len(p.records), len(fr), sum(16 + r.size for r in fr), rels,
            ('; PROBLEMS: ' + '; '.join(p.problems)) if p.problems else ''))
    ma, mb = view_map(pa, va), view_map(pb, vb)
    keyfmt = (lambda k: 'id %d rel %d' % k) if va == 'all' else (lambda k: 'id %d' % k[0])
    only_a = [k for k in sorted(ma) if k not in mb and ma[k].cls not in skip]
    only_b = [k for k in sorted(mb) if k not in ma and mb[k].cls not in skip]
    print('\n== only in A (%d) ==' % len(only_a))
    for k in only_a:
        r = ma[k]
        print('  %s %s v%d @0x%x  %s' % (keyfmt(k), P.CLASS_NAMES.get(r.cls, r.cls), r.ver, r.off, label(pa, r)))
    print('\n== only in B (%d) ==' % len(only_b))
    for k in only_b:
        r = mb[k]
        print('  %s %s v%d @0x%x  %s' % (keyfmt(k), P.CLASS_NAMES.get(r.cls, r.cls), r.ver, r.off, label(pb, r)))
    print('\n== changed objects ==')
    nchg = nsame = 0
    for k in sorted(set(ma) & set(mb)):
        ra, rb = ma[k], mb[k]
        if ra.cls in skip and rb.cls in skip:
            continue
        lines = diff_pair(pa, ra, pb, rb, args.max_lines)
        if lines:
            nchg += 1
            rr = '' if va == 'all' else ' (rel %d -> %d)' % (ra.rel, rb.rel)
            print('  %s %s v%d @A 0x%x  @B 0x%x%s  %s' % (keyfmt(k), P.CLASS_NAMES.get(rb.cls, rb.cls), rb.ver,
                                                     ra.off, rb.off, rr, label(pb, rb)[:110]))
            for ln in lines:
                print(ln)
        else:
            nsame += 1
    print('\nsummary: %d only in A, %d only in B, %d changed, %d identical (decoded fields + blob md5)' % (
        len(only_a), len(only_b), nchg, nsame))
    pa.close()
    pb.close()


if __name__ == '__main__':
    main()
