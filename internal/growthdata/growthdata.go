// Package growthdata carries the bundled WHO Child Growth Standards LMS tables.
//
// The data lives in tables.json (embedded at build time) together with its
// provenance metadata: the S_WHO_GROWTH source row and the 12 source workbook
// names, row counts and sha256 hashes. The exported API is unchanged from the
// previous generated Go tables.
//
// Tables is loaded and parsed once at package initialisation. A parse failure
// can only be a corrupted build artifact or a broken data file, so init panics
// with a clear message instead of exposing an error path to callers.
package growthdata

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

// LMS is one reference row: the Box-Cox power L, median M and coefficient
// of variation S used by the WHO LMS z-score formula.
type LMS struct {
	L, M, S float64
}

// Table is one indicator's reference table for one sex.
// Index axis: "day" (Start is age in days, step 1) or "length_mm"
// (Start is length in millimetres, step 1 mm = 0.1 cm, matching WHO's
// table grid). Rows[i] is the LMS row for index Start+i.
type Table struct {
	Indicator string
	Sex       string
	Index     string
	Start     int
	Rows      []LMS
}

type sourceMeta struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Publisher   string `json:"publisher"`
	Issued      string `json:"issued"`
	URL         string `json:"url"`
	Licence     string `json:"licence"`
	RetrievedAt string `json:"retrieved_at"`
}

type workbookMeta struct {
	File   string `json:"file"`
	Rows   int    `json:"rows"`
	SHA256 string `json:"sha256"`
}

type tableData struct {
	Indicator string       `json:"indicator"`
	Sex       string       `json:"sex"`
	Index     string       `json:"index"`
	Start     int          `json:"start"`
	Rows      [][3]float64 `json:"rows"`
}

type dataFile struct {
	Source    sourceMeta           `json:"source"`
	Workbooks []workbookMeta       `json:"workbooks"`
	Tables    map[string]tableData `json:"tables"`
}

//go:embed tables.json
var tablesJSON []byte

// Tables is the full reference set, keyed "<indicator>/<sex>".
var Tables map[string]Table

func init() {
	var raw dataFile
	if err := json.Unmarshal(tablesJSON, &raw); err != nil {
		panic(fmt.Sprintf("growthdata: parse embedded tables.json: %v", err))
	}
	if raw.Source.ID == "" || len(raw.Workbooks) == 0 || len(raw.Tables) == 0 {
		panic("growthdata: embedded tables.json is missing source, workbook or table metadata")
	}
	tables := make(map[string]Table, len(raw.Tables))
	for key, t := range raw.Tables {
		if len(t.Rows) == 0 {
			panic(fmt.Sprintf("growthdata: table %q has no rows", key))
		}
		rows := make([]LMS, len(t.Rows))
		for i, r := range t.Rows {
			rows[i] = LMS{L: r[0], M: r[1], S: r[2]}
		}
		tables[key] = Table{
			Indicator: t.Indicator,
			Sex:       t.Sex,
			Index:     t.Index,
			Start:     t.Start,
			Rows:      rows,
		}
	}
	Tables = tables
}

func key(indicator, sex string) string { return indicator + "/" + sex }

// Lookup returns the LMS row at index for indicator and sex.
func Lookup(indicator, sex string, index int) (LMS, bool) {
	t, ok := Tables[key(indicator, sex)]
	if !ok {
		return LMS{}, false
	}
	i := index - t.Start
	if i < 0 || i >= len(t.Rows) {
		return LMS{}, false
	}
	return t.Rows[i], true
}

// TableFor returns the whole table for an indicator and sex.
func TableFor(indicator, sex string) (Table, bool) {
	t, ok := Tables[key(indicator, sex)]
	return t, ok
}
