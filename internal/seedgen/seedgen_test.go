package seedgen_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afdalwahyu/newborn-tracker/internal/seedgen"
)

func writeEmptySeedDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"ref_source.json":   "[]",
		"packs.json":        `{"packs": [], "members": []}`,
		"immunization.json": `{"schedule_versions": [], "vaccine_doses": [], "catchup_rules": []}`,
		"milestones.json":   "[]",
		"checkups.json":     "[]",
		"guidance.json":     "[]",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return dir
}

func TestLoadRejectsMissingColumn(t *testing.T) {
	dir := writeEmptySeedDir(t)
	if err := os.WriteFile(filepath.Join(dir, "ref_source.json"), []byte(`[{"id":"S1"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := seedgen.Load(dir)
	if err == nil || !strings.Contains(err.Error(), "missing column") {
		t.Fatalf("Load error = %v, want missing column error", err)
	}
}

func TestLoadRejectsOutOfOrderRows(t *testing.T) {
	dir := writeEmptySeedDir(t)
	row := func(id string) string {
		return `{"id":"` + id + `","title":"T","publisher":null,"issued":null,"url":null,"license":null,"retrieved_at":null,"sha256":null,"notes":null}`
	}
	body := "[" + row("S2") + "," + row("S1") + "]"
	if err := os.WriteFile(filepath.Join(dir, "ref_source.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := seedgen.Load(dir)
	if err == nil || !strings.Contains(err.Error(), "primary-key order") {
		t.Fatalf("Load error = %v, want primary-key order error", err)
	}
}

func TestRenderQuotesAndNulls(t *testing.T) {
	data := &seedgen.Data{
		Sources: []seedgen.Row{{
			"id": "S'1", "title": "T", "publisher": nil, "issued": nil,
			"url": nil, "license": nil, "retrieved_at": nil, "sha256": nil, "notes": nil,
		}},
	}
	out, err := seedgen.Render(data)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	sql := string(out)
	if !strings.Contains(sql, "'S''1'") {
		t.Errorf("single quote not escaped in %s", sql)
	}
	if !strings.Contains(sql, "NULL") {
		t.Errorf("NULL literal missing in %s", sql)
	}
	if !strings.Contains(sql, "INSERT INTO ref_source") {
		t.Errorf("ref_source insert missing in %s", sql)
	}
}

func TestManifestSortedAndEmptyDirRejected(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"b.json", "a.json"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	manifest, err := seedgen.Manifest(dir)
	if err != nil {
		t.Fatalf("Manifest: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(manifest)), "\n")
	if len(lines) != 2 || !strings.HasSuffix(lines[0], "  a.json") || !strings.HasSuffix(lines[1], "  b.json") {
		t.Fatalf("manifest lines = %q", lines)
	}
	if _, err := seedgen.Manifest(t.TempDir()); err == nil {
		t.Fatal("Manifest on an empty directory succeeded")
	}
}
