// Package seedgen loads the reference seed JSON files and renders the
// canonical SQLite seed snapshot and sha256 manifest.
//
// The JSON files under seed/ are the source of truth for the current reference
// state. Schema migrations stay immutable; a seed change is made in JSON, the
// snapshot is regenerated with scripts/seedgen, and the drift test checks that a
// fresh database still matches the files.
package seedgen

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ColumnKind is the storage class a seed column is rendered as in SQLite SQL.
type ColumnKind int

const (
	KindText ColumnKind = iota
	KindInt
	KindReal
)

// Column is one table column in schema order.
type Column struct {
	Name string
	Kind ColumnKind
}

// TableSpec describes one reference table: its SQL name, columns in schema
// order and primary key columns in key order.
type TableSpec struct {
	Name       string
	Columns    []Column
	PrimaryKey []string
}

// Row is one seed row keyed by snake_case column name. NULL is a nil value;
// integers are int64, reals float64 and text strings.
type Row map[string]any

// Data is the parsed seed dataset, one slice per table in dependency order.
type Data struct {
	Sources          []Row
	ScheduleVersions []Row
	VaccineDoses     []Row
	CatchupRules     []Row
	Milestones       []Row
	Checkups         []Row
	Guidance         []Row
	Packs            []Row
	PackMembers      []Row
}

var tableSpecs = []TableSpec{
	{
		Name: "ref_source",
		Columns: []Column{
			{"id", KindText}, {"title", KindText}, {"publisher", KindText},
			{"issued", KindText}, {"url", KindText}, {"license", KindText},
			{"retrieved_at", KindText}, {"sha256", KindText}, {"notes", KindText},
		},
		PrimaryKey: []string{"id"},
	},
	{
		Name: "ref_schedule_version",
		Columns: []Column{
			{"id", KindText}, {"label", KindText}, {"effective_from", KindText},
			{"source_id", KindText}, {"is_default", KindInt}, {"notes", KindText},
		},
		PrimaryKey: []string{"id"},
	},
	{
		Name: "ref_vaccine_dose",
		Columns: []Column{
			{"id", KindText}, {"schedule_id", KindText}, {"vaccine_code", KindText},
			{"dose_no", KindInt}, {"age_min_days", KindInt}, {"age_min_months", KindInt},
			{"age_max_days", KindInt}, {"age_max_months", KindInt}, {"age_label", KindText},
			{"programme", KindInt}, {"optional", KindInt}, {"route", KindText},
			{"dose_text", KindText}, {"source_ref", KindText}, {"notes", KindText},
			{"applicable_if", KindText},
		},
		PrimaryKey: []string{"id"},
	},
	{
		Name: "ref_catchup_rule",
		Columns: []Column{
			{"id", KindInt}, {"schedule_id", KindText}, {"vaccine_code", KindText},
			{"min_interval_days", KindInt}, {"max_age_days", KindInt},
			{"max_age_months", KindInt}, {"max_doses", KindInt},
			{"source_ref", KindText}, {"notes", KindText},
		},
		PrimaryKey: []string{"id"},
	},
	{
		Name: "ref_milestone",
		Columns: []Column{
			{"code", KindText}, {"source_set", KindText}, {"age_months", KindInt},
			{"domain", KindText}, {"text_orig", KindText}, {"text_id", KindText},
			{"is_screening", KindInt}, {"source_ref", KindText}, {"notes", KindText},
			{"ref_source_id", KindText}, {"source_locator", KindText},
		},
		PrimaryKey: []string{"code"},
	},
	{
		Name: "ref_checkup",
		Columns: []Column{
			{"code", KindText}, {"source_set", KindText}, {"kind", KindText},
			{"title", KindText}, {"title_en", KindText}, {"age_months", KindInt},
			{"age_min_months", KindInt}, {"age_max_months", KindInt},
			{"age_min_hours", KindInt}, {"age_max_hours", KindInt},
			{"what_en", KindText}, {"what_id", KindText}, {"why_en", KindText},
			{"why_id", KindText}, {"optional", KindInt}, {"sex_scope", KindText},
			{"season_months", KindText}, {"source_ref", KindText}, {"notes", KindText},
			{"ref_source_id", KindText}, {"window_mode", KindText},
			{"close_at_months", KindInt}, {"source_locator", KindText},
			{"applicable_if", KindText},
		},
		PrimaryKey: []string{"code"},
	},
	{
		Name: "ref_guidance",
		Columns: []Column{
			{"id", KindInt}, {"topic", KindText}, {"age_min_months", KindInt},
			{"age_max_months", KindInt}, {"text_id", KindText}, {"text_en", KindText},
			{"source_ref", KindText}, {"conflict_note", KindText},
			{"ref_source_id", KindText}, {"conflict_note_id", KindText},
			{"source_locator", KindText}, {"applicable_if", KindText},
		},
		PrimaryKey: []string{"id"},
	},
	{
		Name: "ref_pack",
		Columns: []Column{
			{"id", KindText}, {"label", KindText}, {"is_default", KindInt},
		},
		PrimaryKey: []string{"id"},
	},
	{
		Name: "ref_pack_member",
		Columns: []Column{
			{"pack_id", KindText}, {"domain", KindText}, {"ref_key", KindText},
		},
		PrimaryKey: []string{"pack_id", "domain", "ref_key"},
	},
}

// TableSpecs returns the reference table specifications in dependency order.
func TableSpecs() []TableSpec {
	out := make([]TableSpec, len(tableSpecs))
	copy(out, tableSpecs)
	for i := range out {
		out[i].Columns = append([]Column(nil), tableSpecs[i].Columns...)
		out[i].PrimaryKey = append([]string(nil), tableSpecs[i].PrimaryKey...)
	}
	return out
}

// Rows returns the seed rows for one table name.
func (d *Data) Rows(table string) ([]Row, error) {
	switch table {
	case "ref_source":
		return d.Sources, nil
	case "ref_schedule_version":
		return d.ScheduleVersions, nil
	case "ref_vaccine_dose":
		return d.VaccineDoses, nil
	case "ref_catchup_rule":
		return d.CatchupRules, nil
	case "ref_milestone":
		return d.Milestones, nil
	case "ref_checkup":
		return d.Checkups, nil
	case "ref_guidance":
		return d.Guidance, nil
	case "ref_pack":
		return d.Packs, nil
	case "ref_pack_member":
		return d.PackMembers, nil
	default:
		return nil, fmt.Errorf("unknown reference table %q", table)
	}
}

type packsFile struct {
	Packs   []Row `json:"packs"`
	Members []Row `json:"members"`
}

type immunizationFile struct {
	ScheduleVersions []Row `json:"schedule_versions"`
	VaccineDoses     []Row `json:"vaccine_doses"`
	CatchupRules     []Row `json:"catchup_rules"`
}

// Load reads and validates the six seed JSON files in dir.
func Load(dir string) (*Data, error) {
	var sources []Row
	if err := readJSON(filepath.Join(dir, "ref_source.json"), &sources); err != nil {
		return nil, err
	}
	var packs packsFile
	if err := readJSON(filepath.Join(dir, "packs.json"), &packs); err != nil {
		return nil, err
	}
	var imm immunizationFile
	if err := readJSON(filepath.Join(dir, "immunization.json"), &imm); err != nil {
		return nil, err
	}
	var milestones []Row
	if err := readJSON(filepath.Join(dir, "milestones.json"), &milestones); err != nil {
		return nil, err
	}
	var checkups []Row
	if err := readJSON(filepath.Join(dir, "checkups.json"), &checkups); err != nil {
		return nil, err
	}
	var guidance []Row
	if err := readJSON(filepath.Join(dir, "guidance.json"), &guidance); err != nil {
		return nil, err
	}

	d := &Data{
		Sources:          sources,
		ScheduleVersions: imm.ScheduleVersions,
		VaccineDoses:     imm.VaccineDoses,
		CatchupRules:     imm.CatchupRules,
		Milestones:       milestones,
		Checkups:         checkups,
		Guidance:         guidance,
		Packs:            packs.Packs,
		PackMembers:      packs.Members,
	}
	for _, spec := range tableSpecs {
		rows, err := d.Rows(spec.Name)
		if err != nil {
			return nil, err
		}
		if err := validateRows(spec, rows); err != nil {
			return nil, fmt.Errorf("validate %s rows: %w", spec.Name, err)
		}
	}
	return d, nil
}

func readJSON(path string, dst any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("decode %s: trailing JSON data", path)
		}
		return fmt.Errorf("decode %s: trailing data: %w", path, err)
	}
	switch v := dst.(type) {
	case *[]Row:
		if err := normalizeSlice(v); err != nil {
			return fmt.Errorf("decode %s: %w", path, err)
		}
	case *packsFile:
		if err := normalizeSlice(&v.Packs); err != nil {
			return fmt.Errorf("decode %s: %w", path, err)
		}
		if err := normalizeSlice(&v.Members); err != nil {
			return fmt.Errorf("decode %s: %w", path, err)
		}
	case *immunizationFile:
		if err := normalizeSlice(&v.ScheduleVersions); err != nil {
			return fmt.Errorf("decode %s: %w", path, err)
		}
		if err := normalizeSlice(&v.VaccineDoses); err != nil {
			return fmt.Errorf("decode %s: %w", path, err)
		}
		if err := normalizeSlice(&v.CatchupRules); err != nil {
			return fmt.Errorf("decode %s: %w", path, err)
		}
	default:
		return fmt.Errorf("internal: unsupported decode target %T", dst)
	}
	return nil
}

func normalizeSlice(rows *[]Row) error {
	for i, r := range *rows {
		if r == nil {
			return fmt.Errorf("row %d is null, want object", i)
		}
		for k, v := range r {
			nv, err := normalizeValue(v)
			if err != nil {
				return fmt.Errorf("row %d column %q: %w", i, k, err)
			}
			r[k] = nv
		}
	}
	return nil
}

func normalizeValue(v any) (any, error) {
	switch x := v.(type) {
	case nil, string, bool:
		return x, nil
	case json.Number:
		s := x.String()
		if !strings.ContainsAny(s, ".eE") {
			i, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("integer %q: %w", s, err)
			}
			return i, nil
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, fmt.Errorf("number %q: %w", s, err)
		}
		return f, nil
	default:
		return nil, fmt.Errorf("unsupported value type %T", v)
	}
}

func validateRows(spec TableSpec, rows []Row) error {
	wantCols := map[string]Column{}
	for _, c := range spec.Columns {
		wantCols[c.Name] = c
	}
	for i, r := range rows {
		for name := range r {
			if _, ok := wantCols[name]; !ok {
				return fmt.Errorf("row %d has unexpected column %q", i, name)
			}
		}
		for _, c := range spec.Columns {
			v, ok := r[c.Name]
			if !ok {
				return fmt.Errorf("row %d is missing column %q", i, c.Name)
			}
			if v == nil {
				continue
			}
			switch c.Kind {
			case KindText:
				if _, ok := v.(string); !ok {
					return fmt.Errorf("row %d column %q: got %T, want string or null", i, c.Name, v)
				}
			case KindInt:
				switch v.(type) {
				case int64, bool:
				default:
					return fmt.Errorf("row %d column %q: got %T, want integer or null", i, c.Name, v)
				}
			case KindReal:
				switch v.(type) {
				case int64, float64:
				default:
					return fmt.Errorf("row %d column %q: got %T, want number or null", i, c.Name, v)
				}
			}
		}
	}
	for i := 1; i < len(rows); i++ {
		cmp, err := compareKeys(spec, rows[i-1], rows[i])
		if err != nil {
			return fmt.Errorf("row %d key: %w", i, err)
		}
		switch {
		case cmp > 0:
			return fmt.Errorf("row %d is out of primary-key order (previous %s, current %s)",
				i, keyString(spec, rows[i-1]), keyString(spec, rows[i]))
		case cmp == 0:
			return fmt.Errorf("row %d duplicates primary key %s", i, keyString(spec, rows[i]))
		}
	}
	return nil
}

func compareKeys(spec TableSpec, a, b Row) (int, error) {
	for _, name := range spec.PrimaryKey {
		c := columnByName(spec, name)
		av, aok := a[name]
		bv, bok := b[name]
		if !aok || !bok {
			return 0, fmt.Errorf("missing primary key column %q", name)
		}
		if av == nil || bv == nil {
			return 0, fmt.Errorf("primary key column %q is null", name)
		}
		switch c.Kind {
		case KindInt:
			ai, ok := intValue(av)
			if !ok {
				return 0, fmt.Errorf("primary key column %q is not an integer", name)
			}
			bi, ok := intValue(bv)
			if !ok {
				return 0, fmt.Errorf("primary key column %q is not an integer", name)
			}
			if ai < bi {
				return -1, nil
			}
			if ai > bi {
				return 1, nil
			}
		default:
			as, ok := av.(string)
			if !ok {
				return 0, fmt.Errorf("primary key column %q is not a string", name)
			}
			bs, ok := bv.(string)
			if !ok {
				return 0, fmt.Errorf("primary key column %q is not a string", name)
			}
			if as < bs {
				return -1, nil
			}
			if as > bs {
				return 1, nil
			}
		}
	}
	return 0, nil
}

func keyString(spec TableSpec, r Row) string {
	parts := make([]string, 0, len(spec.PrimaryKey))
	for _, name := range spec.PrimaryKey {
		parts = append(parts, fmt.Sprintf("%s=%v", name, r[name]))
	}
	return strings.Join(parts, ",")
}

func columnByName(spec TableSpec, name string) Column {
	for _, c := range spec.Columns {
		if c.Name == name {
			return c
		}
	}
	return Column{Name: name}
}

func intValue(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	default:
		return 0, false
	}
}

// Render produces the canonical SQLite seed snapshot in dependency order.
func Render(d *Data) ([]byte, error) {
	if d == nil {
		return nil, fmt.Errorf("render seed: nil data")
	}
	var b bytes.Buffer
	b.WriteString("-- Code generated by scripts/seedgen from seed/*.json — DO NOT EDIT.\n")
	b.WriteString("-- Canonical snapshot of the reference seed state; schema migrations remain immutable.\n")
	for _, spec := range tableSpecs {
		rows, err := d.Rows(spec.Name)
		if err != nil {
			return nil, err
		}
		if err := validateRows(spec, rows); err != nil {
			return nil, fmt.Errorf("render %s: %w", spec.Name, err)
		}
		if len(rows) == 0 {
			continue
		}
		colNames := make([]string, len(spec.Columns))
		for i, c := range spec.Columns {
			colNames[i] = c.Name
		}
		b.WriteString("\n")
		for i, r := range rows {
			vals := make([]string, len(spec.Columns))
			for j, c := range spec.Columns {
				lit, err := sqlLiteral(c, r[c.Name])
				if err != nil {
					return nil, fmt.Errorf("render %s row %d column %s: %w", spec.Name, i, c.Name, err)
				}
				vals[j] = lit
			}
			fmt.Fprintf(&b, "INSERT INTO %s (%s) VALUES (%s);\n",
				spec.Name, strings.Join(colNames, ", "), strings.Join(vals, ", "))
		}
	}
	return b.Bytes(), nil
}

func sqlLiteral(c Column, v any) (string, error) {
	if v == nil {
		return "NULL", nil
	}
	switch c.Kind {
	case KindText:
		s, ok := v.(string)
		if !ok {
			return "", fmt.Errorf("got %T, want string", v)
		}
		return "'" + strings.ReplaceAll(s, "'", "''") + "'", nil
	case KindInt:
		i, ok := intValue(v)
		if !ok {
			return "", fmt.Errorf("got %T, want integer", v)
		}
		return strconv.FormatInt(i, 10), nil
	case KindReal:
		switch x := v.(type) {
		case float64:
			return strconv.FormatFloat(x, 'g', -1, 64), nil
		case int64:
			return strconv.FormatInt(x, 10), nil
		default:
			return "", fmt.Errorf("got %T, want number", v)
		}
	default:
		return "", fmt.Errorf("unknown column kind %d", c.Kind)
	}
}

// Manifest computes the sorted sha256sum-format manifest of every *.json file
// in dir.
func Manifest(dir string) ([]byte, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, fmt.Errorf("glob %s/*.json: %w", dir, err)
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("manifest: no *.json files in %s", dir)
	}
	names := make([]string, len(paths))
	for i, p := range paths {
		names[i] = filepath.Base(p)
	}
	sort.Strings(names)
	var b bytes.Buffer
	for _, name := range names {
		content, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, fmt.Errorf("hash %s: %w", name, err)
		}
		sum := sha256.Sum256(content)
		fmt.Fprintf(&b, "%s  %s\n", hex.EncodeToString(sum[:]), name)
	}
	return b.Bytes(), nil
}
