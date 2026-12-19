package store_test

import (
	"bytes"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/afdalwahyu/newborn-tracker/internal/seedgen"
)

// TestSeedFilesMatchFreshDatabase is the drift test: every row and every
// column of the nine reference tables produced by a fresh migrated database
// must match seed/*.json exactly, in both directions.
func TestSeedFilesMatchFreshDatabase(t *testing.T) {
	seedDir := filepath.Join("..", "..", "seed")
	data, err := seedgen.Load(seedDir)
	if err != nil {
		t.Fatalf("load seed files: %v", err)
	}
	st := newStore(t)
	db := st.DB()

	for _, spec := range seedgen.TableSpecs() {
		seedRows, err := data.Rows(spec.Name)
		if err != nil {
			t.Fatalf("seed rows for %s: %v", spec.Name, err)
		}
		if err := compareTableWithSeed(db, spec, seedRows); err != nil {
			t.Fatalf("seed drift in %s: %v", spec.Name, err)
		}
	}
}

func compareTableWithSeed(db *sql.DB, spec seedgen.TableSpec, seedRows []seedgen.Row) error {
	colNames := make([]string, len(spec.Columns))
	for i, c := range spec.Columns {
		colNames[i] = `"` + c.Name + `"`
	}
	rows, err := db.Query("SELECT " + strings.Join(colNames, ", ") + " FROM " + spec.Name)
	if err != nil {
		return fmt.Errorf("query table: %w", err)
	}
	defer rows.Close()

	dbRows := map[string]map[string]any{}
	for rows.Next() {
		vals := make([]any, len(spec.Columns))
		ptrs := make([]any, len(spec.Columns))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return fmt.Errorf("scan row: %w", err)
		}
		row := map[string]any{}
		for i, c := range spec.Columns {
			row[c.Name] = normalizeDBValue(c.Kind, vals[i])
		}
		key := rowKey(spec, row)
		if _, dup := dbRows[key]; dup {
			return fmt.Errorf("database has duplicate primary key %s", key)
		}
		dbRows[key] = row
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate rows: %w", err)
	}

	for _, seedRow := range seedRows {
		key := rowKey(spec, seedRow)
		dbRow, ok := dbRows[key]
		if !ok {
			return fmt.Errorf("row %s exists in seed file but not in database", key)
		}
		for _, c := range spec.Columns {
			sv := normalizeSeedValue(c.Kind, seedRow[c.Name])
			dv := dbRow[c.Name]
			if !reflect.DeepEqual(sv, dv) {
				return fmt.Errorf("row %s column %s: seed=%#v database=%#v", key, c.Name, sv, dv)
			}
		}
		delete(dbRows, key)
	}
	if len(dbRows) > 0 {
		keys := make([]string, 0, len(dbRows))
		for k := range dbRows {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return fmt.Errorf("database row %s (and %d more) missing from seed file", keys[0], len(keys)-1)
	}
	return nil
}

func TestSeedGrowthTableMetadata(t *testing.T) {
	seedDir := filepath.Join("..", "..", "seed")
	data, err := seedgen.Load(seedDir)
	if err != nil {
		t.Fatalf("load seed files: %v", err)
	}
	var source seedgen.Row
	for _, r := range data.Sources {
		if r["id"] == "S_WHO_GROWTH" {
			source = r
			break
		}
	}
	if source == nil {
		t.Fatal("seed/ref_source.json is missing S_WHO_GROWTH")
	}

	raw, err := os.ReadFile(filepath.Join("..", "growthdata", "tables.json"))
	if err != nil {
		t.Fatalf("read growthdata/tables.json: %v", err)
	}
	var meta struct {
		Source struct {
			ID          string `json:"id"`
			Title       string `json:"title"`
			Publisher   string `json:"publisher"`
			Issued      string `json:"issued"`
			URL         string `json:"url"`
			Licence     string `json:"licence"`
			RetrievedAt string `json:"retrieved_at"`
		} `json:"source"`
		Workbooks []struct {
			File   string `json:"file"`
			Rows   int    `json:"rows"`
			SHA256 string `json:"sha256"`
		} `json:"workbooks"`
		Tables map[string]json.RawMessage `json:"tables"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatalf("parse growthdata/tables.json: %v", err)
	}
	if meta.Source.ID != "S_WHO_GROWTH" {
		t.Errorf("growth metadata source id = %q, want S_WHO_GROWTH", meta.Source.ID)
	}
	checks := []struct {
		column string
		got    string
	}{
		{"title", meta.Source.Title},
		{"publisher", meta.Source.Publisher},
		{"issued", meta.Source.Issued},
		{"url", meta.Source.URL},
		{"license", meta.Source.Licence},
		{"retrieved_at", meta.Source.RetrievedAt},
	}
	for _, c := range checks {
		if c.got == "" {
			t.Errorf("growth metadata source.%s is empty", c.column)
		}
		if want, _ := source[c.column].(string); c.got != want {
			t.Errorf("growth metadata source.%s = %q, ref_source S_WHO_GROWTH has %q", c.column, c.got, want)
		}
	}
	if sha, ok := source["sha256"]; !ok || sha != nil {
		t.Errorf("ref_source S_WHO_GROWTH sha256 = %v, want NULL (per-workbook hashes live in tables.json)", sha)
	}
	if len(meta.Workbooks) != 12 {
		t.Fatalf("growth metadata has %d workbooks, want 12", len(meta.Workbooks))
	}
	seen := map[string]bool{}
	for _, w := range meta.Workbooks {
		if w.File == "" || w.Rows <= 0 {
			t.Errorf("workbook entry incomplete: %+v", w)
		}
		if seen[w.File] {
			t.Errorf("duplicate workbook entry %q", w.File)
		}
		seen[w.File] = true
		if b, err := hex.DecodeString(w.SHA256); err != nil || len(b) != 32 {
			t.Errorf("workbook %s sha256 = %q, want 64 hex characters", w.File, w.SHA256)
		}
	}
	if len(meta.Tables) != 12 {
		t.Errorf("growth metadata has %d LMS tables, want 12", len(meta.Tables))
	}
}

// TestSeedArtifactsMatchRegeneration is the byte test: the committed
// reference_seed.sql and SHA256SUMS must equal regeneration byte-for-byte.
func TestSeedArtifactsMatchRegeneration(t *testing.T) {
	seedDir := filepath.Join("..", "..", "seed")
	data, err := seedgen.Load(seedDir)
	if err != nil {
		t.Fatalf("load seed files: %v", err)
	}
	wantSQL, err := seedgen.Render(data)
	if err != nil {
		t.Fatalf("render seed SQL: %v", err)
	}
	gotSQL, err := os.ReadFile(filepath.Join(seedDir, "reference_seed.sql"))
	if err != nil {
		t.Fatalf("read reference_seed.sql: %v", err)
	}
	if !bytes.Equal(gotSQL, wantSQL) {
		t.Fatalf("seed/reference_seed.sql differs from regeneration: %s", describeFirstDiff(gotSQL, wantSQL))
	}

	wantManifest, err := seedgen.Manifest(seedDir)
	if err != nil {
		t.Fatalf("build manifest: %v", err)
	}
	gotManifest, err := os.ReadFile(filepath.Join(seedDir, "SHA256SUMS"))
	if err != nil {
		t.Fatalf("read SHA256SUMS: %v", err)
	}
	if !bytes.Equal(gotManifest, wantManifest) {
		t.Fatalf("seed/SHA256SUMS differs from regeneration: %s", describeFirstDiff(gotManifest, wantManifest))
	}
}

func describeFirstDiff(got, want []byte) string {
	n := len(got)
	if len(want) < n {
		n = len(want)
	}
	line := 1
	for i := 0; i < n; i++ {
		if got[i] != want[i] {
			return fmt.Sprintf("first difference at byte %d, line %d: got %q, want %q",
				i, line, snippet(got, i), snippet(want, i))
		}
		if got[i] == '\n' {
			line++
		}
	}
	return fmt.Sprintf("common prefix matches; lengths got=%d want=%d", len(got), len(want))
}

func snippet(b []byte, at int) string {
	end := at + 40
	if end > len(b) {
		end = len(b)
	}
	return strings.ReplaceAll(string(b[at:end]), "\n", "\\n")
}

func normalizeSeedValue(kind seedgen.ColumnKind, v any) any {
	if v == nil {
		return nil
	}
	switch kind {
	case seedgen.KindInt:
		switch x := v.(type) {
		case int64:
			return x
		case bool:
			if x {
				return int64(1)
			}
			return int64(0)
		default:
			return v
		}
	case seedgen.KindReal:
		switch x := v.(type) {
		case float64:
			return x
		case int64:
			return float64(x)
		default:
			return v
		}
	default:
		return v
	}
}

func normalizeDBValue(kind seedgen.ColumnKind, v any) any {
	if v == nil {
		return nil
	}
	if b, ok := v.([]byte); ok {
		v = string(b)
	}
	switch kind {
	case seedgen.KindText:
		return v
	case seedgen.KindInt:
		switch x := v.(type) {
		case int64:
			return x
		case float64:
			if x == float64(int64(x)) {
				return int64(x)
			}
		}
		return v
	case seedgen.KindReal:
		switch x := v.(type) {
		case float64:
			return x
		case int64:
			return float64(x)
		}
		return v
	default:
		return v
	}
}

func rowKey(spec seedgen.TableSpec, r map[string]any) string {
	parts := make([]string, 0, len(spec.PrimaryKey))
	for _, pk := range spec.PrimaryKey {
		parts = append(parts, fmt.Sprintf("%v", r[pk]))
	}
	return strings.Join(parts, "|")
}
