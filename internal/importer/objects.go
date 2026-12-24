package importer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"pliego/internal/pha"
	"pliego/internal/yamlio"
)

// writeObjects writes import/pha-objects.yaml (every decoded field of every
// object of the imported release view, format §8 layer 2) and
// import/records/ (verbatim bytes of records with undecoded bytes or an
// unknown class, layer 3).
func (im *imp) writeObjects() error {
	root := ymap()
	root.HeadComment = "Every decoded field of every object of " + im.opt.SourceName + " (release view: " +
		im.f.ViewLabel(im.opt.Release) + "). Field names follow file-format.md / pha_dump.py.\n" +
		"Blobs point at the files they were written to; WPTools markup is kept verbatim."
	yset(root, "pliego_import", yint(1))
	objs := ymap()
	recDir := filepath.Join(im.dir, "import", "records")
	nrec := 0
	for _, o := range im.book.View.Objects() {
		if err := im.canceled(); err != nil {
			return err
		}
		id := o.ID()
		m := ymap()
		cls := o.Class().String()
		if cls == "" {
			cls = fmt.Sprintf("class%d", o.Class())
		}
		yset(m, "class", ystr(cls))
		yset(m, "v", yint(int64(o.Version())))
		yset(m, "release", yint(int64(o.Record.Release)))
		yset(m, "offset", yint(o.Record.Offset))
		if s := im.objSpread[id]; s != "" {
			yset(m, "spread", ystr(s))
		}
		if e := im.objElement[id]; e != "" {
			yset(m, "element", ystr(e))
		}
		for _, p := range im.spreads {
			if p.sp.ID == id {
				yset(m, "spread", ystr(p.id))
			}
		}
		raw := ymap()
		for _, fld := range o.Fields {
			yset(raw, fld.Name, im.fieldNode(o, fld))
		}
		yset(m, "raw", raw)
		if o.DecodeError != "" {
			yset(m, "decode_error", ystr(o.DecodeError))
		}
		if o.TailNonZero > 0 {
			yset(m, "unk_tail_hex", ystr(o.TailHex))
			yset(m, "unk_tail_len", yint(o.TailLength))
		}
		if o.Layer != nil && o.Layer.RTFBox != nil && o.Layer.RTFBox.Markup != nil {
			mk := pha.DecodeCP1252(o.Layer.RTFBox.Markup)
			w := ymap()
			eol := "lf"
			if strings.Contains(mk, "\r\n") {
				eol = "crlf"
				mk = strings.ReplaceAll(mk, "\r\n", "\n")
			}
			yset(w, "eol", ystr(eol))
			yset(w, "encoding", ystr("cp1252"))
			yset(w, "markup", yliteral(mk))
			yset(m, "wptools", w)
		}
		if o.DecodeError != "" || o.TailNonZero > 0 || o.Class().String() == "" {
			data, err := im.f.RecordBytes(o.Record)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(recDir, 0o755); err != nil {
				return err
			}
			name := fmt.Sprintf("%d-c%dv%d.bin", id, o.Class(), o.Version())
			if err := os.WriteFile(filepath.Join(recDir, name), data, 0o644); err != nil {
				return err
			}
			yset(m, "record", ystr("import/records/"+name))
			nrec++
		}
		yset(objs, fmt.Sprint(id), m)
	}
	yset(root, "objects", objs)
	data, err := yamlio.Encode(root)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(im.dir, "import", "pha-objects.yaml"), data, 0o644)
}

// fieldNode converts one decoded field to YAML (format §8: integers stay
// integers, flags and colours become "0x…" strings, a TRect [L, T, R, B],
// blobs {size, file}).
func (im *imp) fieldNode(o *pha.Object, f pha.Field) *yaml.Node {
	id := o.ID()
	switch v := f.Value.(type) {
	case int32:
		return yint(int64(v))
	case int16:
		return yint(int64(v))
	case uint32:
		if f.Name == "Flags" {
			return yquoted(fmt.Sprintf("0x%08X", v))
		}
		return yint(int64(v))
	case pha.Color:
		return yquoted(v.String())
	case pha.Bool:
		return yint(int64(v))
	case float64:
		return ynum(v, 12)
	case string:
		return ystr(v)
	case pha.Rect:
		return yflowSeq(yint(int64(v[0])), yint(int64(v[1])), yint(int64(v[2])), yint(int64(v[3])))
	case pha.Point:
		return yflowSeq(yint(int64(v[0])), yint(int64(v[1])))
	case []uint32:
		s := yflowSeq()
		for _, x := range v {
			yappend(s, yint(int64(x)))
		}
		return s
	case []pha.GradientStop:
		s := yflowSeq()
		for _, x := range v {
			m := yflowMap()
			yset(m, "Position", yint(int64(x.Position)))
			yset(m, "AlphaColor", yquoted(x.AlphaColor.String()))
			yappend(s, m)
		}
		return s
	case pha.Font:
		m := yflowMap()
		yset(m, "Name", ystr(v.Name))
		yset(m, "Size", yint(int64(v.Size)))
		yset(m, "Style", yint(int64(v.Style)))
		yset(m, "Color", yquoted(fmt.Sprintf("0x%08X", v.Color)))
		yset(m, "Charset", yint(int64(v.Charset)))
		yset(m, "Pitch", yint(int64(v.Pitch)))
		yset(m, "Orientation", yint(int64(v.Orientation)))
		yset(m, "FontVersion", yint(int64(v.FontVersion)))
		return m
	case pha.Bitmap:
		m := yflowMap()
		yset(m, "fmt", yint(int64(v.Format)))
		yset(m, "size", yint(v.Size))
		if v.Info.Width > 0 {
			yset(m, "w", yint(int64(v.Info.Width)))
			yset(m, "h", yint(int64(v.Info.Height)))
		}
		var file string
		switch {
		case f.Name == "Thumbnail":
			file = im.thumbs[id]
		case f.Name == "Bitmap":
			file = im.baked[id]
		}
		if file != "" {
			yset(m, "file", ystr(file))
		} else if v.Size > 0 {
			yset(m, "offset", yint(v.Offset))
		}
		return m
	case pha.Blob:
		m := yflowMap()
		yset(m, "size", yint(v.Length))
		var fo *fileOut
		switch {
		case o.ImageData != nil && f.Name == "Data":
			fo = im.images[id]
			if fo == nil {
				fo = im.clips[id]
			}
		case o.Mask != nil && f.Name == "Stream":
			fo = im.masks[id]
		}
		if fo != nil {
			yset(m, "file", ystr(fo.Rel))
			yset(m, "sha256", ystr(fo.SHA256))
		} else if f.Name == "Data" && o.Layer != nil && o.Layer.RTFBox != nil {
			yset(m, "in", ystr("wptools.markup"))
		} else if v.Length > 0 {
			yset(m, "offset", yint(v.Offset))
		}
		return m
	}
	return ystr(fmt.Sprint(f.Value))
}
