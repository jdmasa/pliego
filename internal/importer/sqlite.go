package importer

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
)

// A minimal, read-only SQLite 3 table reader (stdlib only), enough to read
// a few small tables of FotoLibro.db (library-format.md §6): table b-trees,
// overflow pages, record decoding, INTEGER PRIMARY KEY as rowid. The file is
// read with os.ReadFile and never written. Indexes, WAL files and UTF-16
// databases are not supported (FotoLibro.db is UTF-8 without WAL).

type sqliteDB struct {
	data     []byte
	pageSize int
	usable   int
	tables   map[string]sqliteTable
}

type sqliteTable struct {
	root    int
	columns []string // declared order
	pk      int      // index of the INTEGER PRIMARY KEY column, -1 if none
}

func openSQLite(path string) (*sqliteDB, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(data) < 100 || string(data[:16]) != "SQLite format 3\x00" {
		return nil, errors.New("not an SQLite 3 database")
	}
	db := &sqliteDB{data: data, tables: map[string]sqliteTable{}}
	ps := int(binary.BigEndian.Uint16(data[16:]))
	if ps == 1 {
		ps = 65536
	}
	db.pageSize = ps
	db.usable = ps - int(data[20])
	if enc := binary.BigEndian.Uint32(data[56:]); enc > 1 {
		return nil, errors.New("UTF-16 databases are not supported")
	}
	rows, err := db.scan(1)
	if err != nil {
		return nil, fmt.Errorf("sqlite_master: %w", err)
	}
	for _, r := range rows {
		if len(r.vals) < 5 {
			continue
		}
		typ, _ := r.vals[0].(string)
		name, _ := r.vals[1].(string)
		root, _ := r.vals[3].(int64)
		sql, _ := r.vals[4].(string)
		if typ != "table" || root <= 0 {
			continue
		}
		cols, pk := parseColumns(sql)
		db.tables[strings.ToLower(name)] = sqliteTable{root: int(root), columns: cols, pk: pk}
	}
	return db, nil
}

// parseColumns reads column names (and the INTEGER PRIMARY KEY column) from a
// CREATE TABLE statement.
func parseColumns(sql string) ([]string, int) {
	i, j := strings.Index(sql, "("), strings.LastIndex(sql, ")")
	if i < 0 || j <= i {
		return nil, -1
	}
	var parts []string
	depth, start := 0, i+1
	for k := i + 1; k < j; k++ {
		switch sql[k] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, sql[start:k])
				start = k + 1
			}
		}
	}
	parts = append(parts, sql[start:j])
	var cols []string
	pk := -1
	for _, p := range parts {
		p = strings.TrimSpace(p)
		f := strings.Fields(p)
		if len(f) == 0 {
			continue
		}
		up := strings.ToUpper(f[0])
		if up == "PRIMARY" || up == "UNIQUE" || up == "CHECK" || up == "FOREIGN" || up == "CONSTRAINT" {
			continue
		}
		name := strings.Trim(f[0], "\"'`[]")
		if strings.Contains(strings.ToUpper(p), "INTEGER PRIMARY KEY") {
			pk = len(cols)
		}
		cols = append(cols, name)
	}
	return cols, pk
}

type sqliteRow struct {
	rowid int64
	vals  []any // nil, int64, float64, string, []byte
}

func (db *sqliteDB) page(n int) ([]byte, error) {
	off := (n - 1) * db.pageSize
	if n < 1 || off+db.pageSize > len(db.data) {
		return nil, fmt.Errorf("page %d out of range", n)
	}
	return db.data[off : off+db.pageSize], nil
}

// scan returns every row of the table b-tree rooted at page root.
func (db *sqliteDB) scan(root int) ([]sqliteRow, error) {
	var out []sqliteRow
	var walk func(pg, depth int) error
	walk = func(pg, depth int) error {
		if depth > 64 {
			return errors.New("b-tree too deep")
		}
		p, err := db.page(pg)
		if err != nil {
			return err
		}
		h := 0
		if pg == 1 {
			h = 100
		}
		typ := p[h]
		ncell := int(binary.BigEndian.Uint16(p[h+3:]))
		hdr := 8
		if typ == 0x05 {
			hdr = 12
		}
		for c := 0; c < ncell; c++ {
			ptr := int(binary.BigEndian.Uint16(p[h+hdr+2*c:]))
			if ptr >= len(p) {
				return errors.New("bad cell pointer")
			}
			switch typ {
			case 0x05: // interior table
				child := int(binary.BigEndian.Uint32(p[ptr:]))
				if err := walk(child, depth+1); err != nil {
					return err
				}
			case 0x0D: // leaf table
				row, err := db.leafCell(p, ptr)
				if err != nil {
					return err
				}
				out = append(out, row)
			default:
				return fmt.Errorf("unexpected page type 0x%02x", typ)
			}
		}
		if typ == 0x05 {
			return walk(int(binary.BigEndian.Uint32(p[h+8:])), depth+1)
		}
		return nil
	}
	err := walk(root, 0)
	return out, err
}

func varint(b []byte) (int64, int) {
	var v uint64
	for i := 0; i < 9 && i < len(b); i++ {
		if i == 8 {
			v = v<<8 | uint64(b[i])
			return int64(v), 9
		}
		v = v<<7 | uint64(b[i]&0x7f)
		if b[i]&0x80 == 0 {
			return int64(v), i + 1
		}
	}
	return int64(v), len(b)
}

func (db *sqliteDB) leafCell(p []byte, ptr int) (sqliteRow, error) {
	size, n := varint(p[ptr:])
	ptr += n
	rowid, n := varint(p[ptr:])
	ptr += n
	u := db.usable
	x := u - 35
	payload := make([]byte, 0, size)
	if int(size) <= x {
		if ptr+int(size) > len(p) {
			return sqliteRow{}, errors.New("cell overflows page")
		}
		payload = append(payload, p[ptr:ptr+int(size)]...)
	} else {
		m := ((u-12)*32/255 - 23)
		k := m + (int(size)-m)%(u-4)
		local := m
		if k <= x {
			local = k
		}
		if ptr+local+4 > len(p) {
			return sqliteRow{}, errors.New("cell overflows page")
		}
		payload = append(payload, p[ptr:ptr+local]...)
		next := int(binary.BigEndian.Uint32(p[ptr+local:]))
		for guard := 0; next != 0 && len(payload) < int(size); guard++ {
			if guard > 1<<20 {
				return sqliteRow{}, errors.New("overflow chain loop")
			}
			op, err := db.page(next)
			if err != nil {
				return sqliteRow{}, err
			}
			want := int(size) - len(payload)
			if want > u-4 {
				want = u - 4
			}
			payload = append(payload, op[4:4+want]...)
			next = int(binary.BigEndian.Uint32(op))
		}
	}
	vals, err := decodeRecord(payload)
	return sqliteRow{rowid: rowid, vals: vals}, err
}

func decodeRecord(b []byte) ([]any, error) {
	hsize, n := varint(b)
	if int(hsize) > len(b) {
		return nil, errors.New("bad record header")
	}
	var types []int64
	for p := n; p < int(hsize); {
		t, k := varint(b[p:])
		types = append(types, t)
		p += k
	}
	pos := int(hsize)
	out := make([]any, 0, len(types))
	need := func(k int) error {
		if pos+k > len(b) {
			return errors.New("record truncated")
		}
		return nil
	}
	for _, t := range types {
		switch {
		case t == 0:
			out = append(out, nil)
		case t >= 1 && t <= 6:
			k := []int{0, 1, 2, 3, 4, 6, 8}[t]
			if err := need(k); err != nil {
				return nil, err
			}
			var v int64
			for i := 0; i < k; i++ {
				v = v<<8 | int64(b[pos+i])
			}
			if b[pos]&0x80 != 0 { // sign-extend
				v -= 1 << (8 * uint(k))
			}
			pos += k
			out = append(out, v)
		case t == 7:
			if err := need(8); err != nil {
				return nil, err
			}
			out = append(out, math.Float64frombits(binary.BigEndian.Uint64(b[pos:])))
			pos += 8
		case t == 8:
			out = append(out, int64(0))
		case t == 9:
			out = append(out, int64(1))
		case t >= 12 && t%2 == 0:
			k := int(t-12) / 2
			if err := need(k); err != nil {
				return nil, err
			}
			out = append(out, append([]byte(nil), b[pos:pos+k]...))
			pos += k
		case t >= 13:
			k := int(t-13) / 2
			if err := need(k); err != nil {
				return nil, err
			}
			out = append(out, string(b[pos:pos+k]))
			pos += k
		default:
			return nil, fmt.Errorf("reserved serial type %d", t)
		}
	}
	return out, nil
}

// rows returns a table as maps keyed by column name (INTEGER PRIMARY KEY
// filled from the rowid).
func (db *sqliteDB) rows(table string) ([]map[string]any, error) {
	t, ok := db.tables[strings.ToLower(table)]
	if !ok {
		return nil, fmt.Errorf("no table %s", table)
	}
	raw, err := db.scan(t.root)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		m := map[string]any{}
		for i, c := range t.columns {
			var v any
			if i < len(r.vals) {
				v = r.vals[i]
			}
			if i == t.pk && v == nil {
				v = r.rowid
			}
			m[c] = v
		}
		out = append(out, m)
	}
	return out, nil
}

func asInt(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case float64:
		return int64(x), true
	}
	return 0, false
}

func asString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	}
	return ""
}
