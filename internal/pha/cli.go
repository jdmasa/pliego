package pha

import (
	"bufio"
	"flag"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const cliUsage = `usage: pliego pha-dump [options] FILE.PhA
  Decodes a FotoLibro .PhA (read-only) and prints the same JSON model as
  "pha_dump.py pages".
options:
  --release R    current (default) | max | base | N
  --no-markup    omit raw WPTools markup
  -o FILE        write the JSON to FILE instead of stdout
  --records      print the record table instead of JSON
  --extract DIR  also write the view's images to DIR: layer renders and sheet
                 thumbnails as PNG (TIFF renders also as .tif), originals and
                 masks byte for byte
`

// RunCLI implements "pliego pha-dump". It returns a process exit code.
func RunCLI(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("pha-dump", flag.ContinueOnError)
	fl.SetOutput(stderr)
	fl.Usage = func() { fmt.Fprint(stderr, cliUsage) }
	rel := fl.String("release", "current", "release view")
	noMarkup := fl.Bool("no-markup", false, "omit raw markup")
	out := fl.String("o", "", "output file")
	records := fl.Bool("records", false, "print the record table")
	extract := fl.String("extract", "", "extract images to DIR")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	if fl.NArg() != 1 {
		fl.Usage()
		return 2
	}
	r, err := ParseRelease(*rel)
	if err != nil {
		fmt.Fprintln(stderr, "pha-dump:", err)
		return 2
	}
	f, err := Open(fl.Arg(0))
	if err != nil {
		fmt.Fprintln(stderr, "pha-dump:", err)
		return 1
	}
	w := stdout
	var of *os.File
	if *out != "" {
		of, err = os.Create(*out)
		if err != nil {
			fmt.Fprintln(stderr, "pha-dump:", err)
			return 1
		}
		defer of.Close()
		w = of
	}
	bw := bufio.NewWriter(w)
	if *records {
		f.writeRecords(bw, r)
	} else if err := f.WritePagesJSON(bw, r, DumpOptions{NoMarkup: *noMarkup}); err != nil {
		fmt.Fprintln(stderr, "pha-dump:", err)
		return 1
	}
	if err := bw.Flush(); err != nil {
		fmt.Fprintln(stderr, "pha-dump:", err)
		return 1
	}
	if *extract != "" {
		n, err := f.extract(*extract, r)
		if err != nil {
			fmt.Fprintln(stderr, "pha-dump:", err)
			return 1
		}
		fmt.Fprintf(stderr, "pha-dump: wrote %d files to %s\n", n, *extract)
	}
	return 0
}

func (f *File) writeRecords(w io.Writer, r Release) {
	layout := "packed"
	if f.Paged {
		layout = "paged"
	}
	fmt.Fprintf(w, "file        : %s\nsize        : %d (0x%x)\nFileVersion : %d\nunk_0x0C    : %d\nunk_0x10    : %d (max release present %d)\nlayout      : %s\nrelease view: %s\n\n",
		f.Path, f.Size, f.Size, f.FileVersion, f.Unk0C, f.Unk10, f.MaxRelease, layout, f.ViewLabel(r))
	fmt.Fprintf(w, "%5s %-12s %-5s %3s %6s %3s %-17s %3s %11s %11s  %s\n", "#", "offset", "kind", "sel", "id", "rel",
		"class", "ver", "size", "used", "summary")
	for i := range f.Records {
		rec := &f.Records[i]
		o := f.objects[i]
		sel, used, sum := "", "", ""
		if !rec.IsFree() && f.Select(r, rec.ID) == rec {
			sel = "*"
		}
		if o != nil {
			used = fmt.Sprint(o.Consumed)
			sum = summary(o)
		} else if rec.IsTombstone() {
			sum = "tombstone"
		}
		fmt.Fprintf(w, "%5d 0x%010x %-5s %3s %6d %3d %-17s %3d %11d %11s  %s\n", rec.Index, rec.Offset, rec.Kind(), sel,
			rec.ID, rec.Release, fmt.Sprintf("%d:%s", rec.Class, rec.Class.String()), rec.Version, rec.Size, used, sum)
		if o != nil && o.TailNonZero > 0 {
			hx := o.TailHex
			if len(hx) > 96 {
				hx = hx[:96]
			}
			fmt.Fprintf(w, "%5s   unk_tail (%d non-zero bytes after decoded fields): %s\n", "", o.TailNonZero, hx)
		}
	}
	if len(f.Problems) == 0 {
		fmt.Fprintln(w, "integrity: OK - record chain covers the file exactly")
	} else {
		fmt.Fprintln(w, "integrity:", strings.Join(f.Problems, "; "))
	}
}

func summary(o *Object) string {
	if o.DecodeError != "" {
		return "DECODE ERROR: " + o.DecodeError
	}
	fs := o.Fields
	switch {
	case o.Album != nil:
		a := o.Album
		return fmt.Sprintf("product=%d %dx%d mm %d dpi %dx%d px pages=%d spine=%d sheets->%d", a.ID, a.HorzSizeMM,
			a.VertSizeMM, a.PixelsPerInch, a.Width, a.Height, a.NumberOfPages, a.BackSize, a.Sheets)
	case o.Sheet != nil:
		s := o.Sheet
		return fmt.Sprintf("%dx%d bleed=%d thumb=%dx%d pages->%d layers->%d flags=%d bg=%s", s.Width, s.Height,
			s.BleedLeft, s.Thumbnail.Width(), s.Thumbnail.Height(), s.Pages, s.Layers, s.Flags, s.AlphaColor)
	case o.Page != nil:
		p := o.Page
		return fmt.Sprintf("Number=%d rect=(%d,%d,%d,%d) Category=%d", p.Number, p.Left, p.Top, p.Right, p.Bottom, p.Category)
	case o.Class().IsList():
		return fmt.Sprintf("n=%d %v", len(o.List), o.List)
	case o.Layer != nil:
		l := o.Layer
		s := fmt.Sprintf("%q rect=(%d,%d,%d,%d) %dx%d rot=%d flags=0x%X bmp=%d", l.Name, l.Left, l.Top, l.Right,
			l.Bottom, l.Width, l.Height, l.Rotation, l.Flags, l.Bitmap.Format)
		if l.Bitmap.Info.HasSize() {
			s += fmt.Sprintf("(%dx%d)", l.Bitmap.Width(), l.Bitmap.Height())
		}
		if l.FrameBox != nil {
			s += fmt.Sprintf(" FrameRef=%d Trim=%v", l.FrameBox.FrameRef, fs.Rect("Trim"))
		}
		if l.BarCode != nil {
			s += fmt.Sprintf(" Value=%q", l.BarCode.Value)
		}
		return s
	case o.ImageData != nil:
		return fmt.Sprintf("FileType=%d len=%d magic=%s", o.ImageData.FileType, o.ImageData.Data.Length, o.ImageData.Info.Magic)
	}
	return ""
}

func (f *File) extract(dir string, r Release) (int, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	n := 0
	writePNG := func(name string, b Bitmap) error {
		data, err := f.ReadBlob(b.Blob())
		if err != nil {
			return err
		}
		if Sniff(data) == "TIFF" {
			if err := os.WriteFile(filepath.Join(dir, name+".tif"), data, 0o644); err != nil {
				return err
			}
			n++
		}
		img, err := DecodeImageBytes(data)
		if err != nil {
			return err
		}
		out, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			return err
		}
		defer out.Close()
		if err := png.Encode(out, img); err != nil {
			return err
		}
		n++
		return out.Close()
	}
	b := f.Book(r)
	for _, sp := range b.Spreads {
		if sp.Sheet != nil && !sp.Sheet.Thumbnail.Empty() {
			if err := writePNG(fmt.Sprintf("s%02d_thumb_%d", sp.Index, sp.ID), sp.Sheet.Thumbnail); err != nil {
				return n, err
			}
		}
		for _, el := range sp.Elements {
			if el.Layer == nil {
				continue
			}
			if !el.Layer.Bitmap.Empty() {
				if err := writePNG(fmt.Sprintf("s%02d_z%02d_%s%d", sp.Index, el.Z, el.Class, el.ID), el.Layer.Bitmap); err != nil {
					return n, fmt.Errorf("element %d: %w", el.ID, err)
				}
			}
			if el.Mask != nil && el.Mask.Stream.Length > 0 {
				if err := f.writeBlob(filepath.Join(dir, fmt.Sprintf("mask%d_%s", el.MaskObject.ID(), baseName(el.Mask.Name))), el.Mask.Stream); err != nil {
					return n, err
				}
				n++
			}
		}
	}
	for _, o := range b.ImageDataObjects() {
		if o.ImageData.Data.Length == 0 {
			continue
		}
		if err := f.writeBlob(filepath.Join(dir, fmt.Sprintf("original%d%s", o.ID(), o.ImageData.Ext())), o.ImageData.Data); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, `\/`); i >= 0 {
		p = p[i+1:]
	}
	if p == "" {
		return "mask.bin"
	}
	return p
}

func (f *File) writeBlob(path string, b Blob) error {
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := f.CopyBlob(out, b); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
