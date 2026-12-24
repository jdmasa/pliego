package importer

import (
	"os"
	"path/filepath"
	"sort"
)

// Product is what the importer knows about a FotoLibro product and cover
// (library-format.md §6: DB Products, Covers, Backsizes).
type Product struct {
	ID        int
	Name      string // "Fotolibro Plus 20x15"
	CoverName string // "Tapa Acolchada"
	// Backsizes: spine width in px per page count, for (cover, product).
	Backsizes map[int]int
	From      string // "FotoLibro.db" or "built-in table"
	DBPath    string
}

// FullName is the product name as FotoLibro's window title shows it.
func (p *Product) FullName() string {
	if p == nil || p.Name == "" {
		return ""
	}
	if p.CoverName != "" {
		return p.Name + ", " + p.CoverName
	}
	return p.Name
}

// builtinProducts covers the products of the user's books when FotoLibro.db
// is not available (values copied from the DB, library-format.md §6).
var builtinProducts = map[[2]int]Product{
	{38, 7}:  {ID: 38, Name: "Fotolibro Plus 20x15", CoverName: "Tapa Acolchada", Backsizes: map[int]int{20: 110, 40: 150, 60: 190}},
	{7, 33}:  {ID: 7, Name: "ProBook 19x19", CoverName: "Tapa Acolchada", Backsizes: map[int]int{20: 170, 30: 210, 40: 250, 50: 290, 60: 330}},
	{531, 0}: {ID: 531, Name: "Album infantil 20x15"},
	{148, 0}: {ID: 148, Name: "Puzzle 13x18 cm (40 piezas)"},
}

// DefaultDBPaths lists where FotoLibro keeps its database on this machine.
func DefaultDBPaths() []string {
	var out []string
	if p := os.Getenv("PLIEGO_FOTOLIBRO_DB"); p != "" {
		out = append(out, p)
	}
	if a := os.Getenv("APPDATA"); a != "" {
		out = append(out, filepath.Join(a, "FotoPrix", "FotoLibro", "FotoLibro.db"))
	}
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
		if p := os.Getenv(env); p != "" {
			out = append(out, filepath.Join(p, "FotoPrix", "FotoLibro", "FotoLibro.db"))
		}
	}
	return out
}

// LookupProduct finds a product and cover, first in FotoLibro.db (the first
// readable path), then in the built-in table. It returns nil when unknown.
func LookupProduct(productID, coverID int, dbPaths []string) (*Product, string) {
	var warn string
	for _, path := range dbPaths {
		if path == "" {
			continue
		}
		if _, err := os.Stat(path); err != nil {
			continue
		}
		p, err := productFromDB(path, productID, coverID)
		if err != nil {
			warn = "FotoLibro.db could not be read (" + err.Error() + "); built-in product values were used"
			continue
		}
		if p != nil {
			return p, ""
		}
	}
	if p, ok := builtinProducts[[2]int{productID, coverID}]; ok {
		p.From = "built-in table"
		return &p, warn
	}
	if p, ok := builtinProducts[[2]int{productID, 0}]; ok {
		p.From = "built-in table"
		return &p, warn
	}
	return nil, warn
}

func productFromDB(path string, productID, coverID int) (*Product, error) {
	db, err := openSQLite(path)
	if err != nil {
		return nil, err
	}
	products, err := db.rows("Products")
	if err != nil {
		return nil, err
	}
	strs := map[int64]string{}
	if rows, err := db.rows("StringResources"); err == nil {
		// The row whose ID is the StringResource is the base (Spanish) text;
		// translations point to it through Parent.
		for _, r := range rows {
			id, _ := asInt(r["ID"])
			strs[id] = asString(r["Value"])
		}
	}
	name := func(r map[string]any) string {
		if sr, ok := asInt(r["StringResource"]); ok {
			if s := strs[sr]; s != "" {
				return s
			}
		}
		return asString(r["Name"])
	}
	var p *Product
	for _, r := range products {
		if id, _ := asInt(r["ID"]); int(id) == productID {
			p = &Product{ID: productID, Name: name(r), Backsizes: map[int]int{}, From: "FotoLibro.db", DBPath: path}
			break
		}
	}
	if p == nil {
		return nil, nil
	}
	if covers, err := db.rows("Covers"); err == nil {
		for _, r := range covers {
			if id, _ := asInt(r["ID"]); int(id) == coverID && coverID != 0 {
				p.CoverName = name(r)
			}
		}
	}
	if bs, err := db.rows("Backsizes"); err == nil {
		for _, r := range bs {
			c, _ := asInt(r["Cover"])
			pr, _ := asInt(r["Product"])
			n, _ := asInt(r["NumberOfPages"])
			v, ok := asInt(r["Value"])
			if int(c) == coverID && int(pr) == productID && ok {
				p.Backsizes[int(n)] = int(v)
			}
		}
	}
	return p, nil
}

// SpineRule describes the spine for book.yaml: a linear {base, per_page} rule
// (px) when the table is exactly linear, otherwise the table itself.
type SpineRule struct {
	Linear        bool
	BasePx        float64
	PerPagePx     float64
	Table         map[int]int
	MatchesActual bool // the rule gives the file's BackSize at its page count
}

// SpineFromBacksizes fits the Backsizes table. pages and backSize are the
// book's page count and Album.BackSize (px).
func SpineFromBacksizes(table map[int]int, pages, backSize int) (SpineRule, bool) {
	if len(table) == 0 {
		return SpineRule{}, false
	}
	keys := make([]int, 0, len(table))
	for k := range table {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	r := SpineRule{Table: table}
	if len(keys) >= 2 {
		n0, n1 := keys[0], keys[len(keys)-1]
		slope := float64(table[n1]-table[n0]) / float64(n1-n0)
		base := float64(table[n0]) - slope*float64(n0)
		linear := true
		for _, k := range keys {
			if v := base + slope*float64(k); v < float64(table[k])-1e-9 || v > float64(table[k])+1e-9 {
				linear = false
			}
		}
		if linear {
			r.Linear, r.BasePx, r.PerPagePx = true, base, slope
			v := base + slope*float64(pages)
			r.MatchesActual = v > float64(backSize)-1e-6 && v < float64(backSize)+1e-6
			return r, true
		}
	}
	r.MatchesActual = table[pages] == backSize
	return r, true
}
