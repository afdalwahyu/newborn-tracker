package store_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/domain"
	"github.com/afdalwahyu/newborn-tracker/internal/store"
)

// buildV3 creates a schema-3 database populated with the same shape as the live
// data: one baby, one parent, a feeding event with an amount, a diaper event,
// and a revision row. It is the fixture the empty-DB migration test never had.
func buildV3(t *testing.T, path string) {
	t.Helper()
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()

	for _, name := range []string{"0001_init.sql", "0002_query_indexes.sql", "0003_parent_aliases.sql"} {
		b, err := os.ReadFile(filepath.Join("migrations", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if _, err := raw.Exec(string(b)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := raw.Exec(q, args...); err != nil {
			t.Fatalf("seed %q: %v", q, err)
		}
	}
	mustExec(`CREATE TABLE schema_migrations (
		version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)`)
	for v, n := range map[int]string{1: "0001_init.sql", 2: "0002_query_indexes.sql", 3: "0003_parent_aliases.sql"} {
		mustExec(`INSERT INTO schema_migrations (version, name, applied_at) VALUES (?,?,?)`,
			v, n, "2026-11-22T00:00:00.000Z")
	}
	ts := "2026-11-22T01:00:00.000Z"
	mustExec(`INSERT INTO baby (id, name, birth_at, birth_weight_g, birth_length_mm, gestational_age_days,
		delivery_mode, revision, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		"baby1", "Alta", "2026-11-18T14:40:00.000Z", 3100, 490, 269, "cesarean", 1, ts, ts)
	mustExec(`INSERT INTO parents (id, wa_id, alt_wa_ids, display_name, role, active, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?)`, "parent1", "628111@s.whatsapp.net", "[]", "Parent One", "father", 1, ts, ts)

	// Event 1: feeding with one amount and a revision.
	mustExec(`INSERT INTO events (id, baby_id, kind, occurred_at, recorded_at, recorded_by, source_chat_id,
		source_chat_type, source_message_id, idempotency_key, status, revision, note, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		"ev-feed", "baby1", "feeding", ts, ts, "parent1", "chat1", "group", "m1", "key-feed", "active", 2, nil, ts, ts)
	mustExec(`INSERT INTO feeding (event_id, mode, breast_side, breast_duration_min, transfer_status,
		latch_observed, swallow_observed, observations) VALUES (?,?,?,?,?,?,?,?)`,
		"ev-feed", "breastfeeding", "left", 12, "unknown", nil, nil, nil)
	mustExec(`INSERT INTO feeding_amount (id, event_id, kind, amount_ml, notes) VALUES (?,?,?,?,?)`,
		"amt1", "ev-feed", "formula", 30.0, nil)
	mustExec(`INSERT INTO event_revisions (id, event_id, revision, changed_at, changed_by, reason,
		source_message_id, before_json, after_json) VALUES (?,?,?,?,?,?,?,?,?)`,
		"rev1", "ev-feed", 1, ts, "parent1", "typo", "m2", "{}", "{}")

	// Event 2: diaper.
	mustExec(`INSERT INTO events (id, baby_id, kind, occurred_at, recorded_at, recorded_by, source_chat_id,
		source_chat_type, source_message_id, idempotency_key, status, revision, note, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		"ev-diaper", "baby1", "diaper", ts, ts, "parent1", "chat1", "group", "m3", "key-diaper", "active", 1, nil, ts, ts)
	mustExec(`INSERT INTO diaper (event_id, classification) VALUES (?,?)`, "ev-diaper", "wet")
}

func countRows(t *testing.T, db *sql.DB, q string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(q).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

// TestMigratePopulatedV3KeepsEveryRow is the regression test for F1: a table
// rebuild with foreign_keys=ON fires ON DELETE CASCADE on the child tables, so
// the old 0004 silently emptied feeding/feeding_amount/diaper (and rolled back).
func TestMigratePopulatedV3KeepsEveryRow(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "v3.db")
	buildV3(t, path)

	snapDir := filepath.Join(dir, "backups")
	st, err := store.Open(context.Background(), path, store.Options{
		Location:                    jakarta,
		Now:                         func() time.Time { return fixedNow },
		PreMigrateSnapshotDir:       snapDir,
		PreMigrateSnapshotRetention: 7,
	})
	if err != nil {
		t.Fatalf("migrate populated v3: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	db := st.DB()

	ver, err := st.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ver < 4 {
		t.Fatalf("schema version = %d, want >= 4", ver)
	}
	for _, tc := range []struct {
		query string
		want  int
	}{
		{`SELECT COUNT(*) FROM events`, 2},
		{`SELECT COUNT(*) FROM feeding`, 1},
		{`SELECT COUNT(*) FROM feeding_amount`, 1},
		{`SELECT COUNT(*) FROM diaper`, 1},
		{`SELECT COUNT(*) FROM event_revisions`, 1},
		{`SELECT COUNT(*) FROM baby`, 1},
		{`SELECT COUNT(*) FROM parents`, 1},
		{`SELECT COUNT(*) FROM event_kind`, 6},
		{`SELECT COUNT(*) FROM chat_type`, 3},
	} {
		if got := countRows(t, db, tc.query); got != tc.want {
			t.Errorf("%s = %d, want %d", tc.query, got, tc.want)
		}
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign_key_check reported %d problem(s) after migration", n)
	}
	// FK enforcement must be back on for normal operation on the same connection.
	var fk int
	if err := db.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil {
		t.Fatal(err)
	}
	if fk != 1 {
		t.Fatalf("PRAGMA foreign_keys = %d after migration, want 1", fk)
	}
	// A dangling child insert must be rejected.
	if _, err := db.Exec(`INSERT INTO diaper (event_id, classification) VALUES ('nope','wet')`); err == nil {
		t.Fatal("FK enforcement is not active after migration")
	}

	// The code path that failed before: recording a measurement on the migrated DB.
	at := fixedNow.Add(-time.Minute)
	res, err := st.RecordMeasurement(ctx, store.RecordOptions{
		Actor: store.Actor{
			Parent: store.Parent{ID: "parent1", Role: "father"},
			ChatID: "chat1", ChatType: "group", MessageID: "m-measure",
		},
		OccurredAt: at, OccurredAtExplicit: true, Now: fixedNow,
	}, domain.MeasurementInput{WeightG: ptrInt(3200)})
	if err != nil {
		t.Fatalf("record measurement after migration: %v", err)
	}
	if res.Event.Measurement == nil || res.Event.Measurement.WeightG == nil || *res.Event.Measurement.WeightG != 3200 {
		t.Fatalf("measurement not stored: %+v", res.Event)
	}

	// A pre-migration snapshot of the populated DB was taken before the migration.
	entries, err := os.ReadDir(snapDir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		if len(e.Name()) > 11 && e.Name()[:11] == "premigrate-" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no premigrate- snapshot in %s: %v", snapDir, entries)
	}
}

// buildV5 turns a populated v3 fixture into a populated v5 database by applying
// migrations 0004 and 0005 the way the runner does (foreign keys off, then
// recorded in schema_migrations), so migration 0006 can be tested on the real
// pre-phase-2 shape.
func buildV5(t *testing.T, path string) {
	t.Helper()
	buildV3(t, path)
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	for i, name := range []string{"0004_measurements.sql", "0005_child_profile.sql"} {
		b, err := os.ReadFile(filepath.Join("migrations", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if _, err := raw.Exec(string(b)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
		if _, err := raw.Exec(`INSERT INTO schema_migrations (version, name, applied_at) VALUES (?,?,?)`,
			4+i, name, "2026-11-22T00:00:00.000Z"); err != nil {
			t.Fatalf("record schema_migrations %d: %v", 4+i, err)
		}
	}
}

// TestMigratePopulatedV5AddsImmunization is the phase 2 migration test: on a
// populated v5 database, migration 0006 applies without losing any row, the
// foreign-key check is clean, the schema reaches version 6 and the immunization
// event kind is registered.
func TestMigratePopulatedV5AddsImmunization(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "v5.db")
	buildV5(t, path)

	st, err := store.Open(context.Background(), path, store.Options{
		Location:                    jakarta,
		Now:                         func() time.Time { return fixedNow },
		PreMigrateSnapshotDir:       filepath.Join(dir, "backups"),
		PreMigrateSnapshotRetention: 7,
	})
	if err != nil {
		t.Fatalf("migrate populated v5: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	db := st.DB()

	ver, err := st.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ver != 14 {
		t.Fatalf("schema version = %d, want 14", ver)
	}
	for _, tc := range []struct {
		query string
		want  int
	}{
		{`SELECT COUNT(*) FROM events`, 2},
		{`SELECT COUNT(*) FROM feeding`, 1},
		{`SELECT COUNT(*) FROM feeding_amount`, 1},
		{`SELECT COUNT(*) FROM diaper`, 1},
		{`SELECT COUNT(*) FROM event_revisions`, 1},
		{`SELECT COUNT(*) FROM baby`, 1},
		{`SELECT COUNT(*) FROM parents`, 1},
		{`SELECT COUNT(*) FROM event_kind`, 6},
		{`SELECT COUNT(*) FROM event_kind WHERE kind = 'immunization'`, 1},
		{`SELECT COUNT(*) FROM ref_schedule_version`, 2},
		{`SELECT COUNT(*) FROM ref_vaccine_dose WHERE schedule_id = 'kemenkes_2024_amended_2026'`, 19},
		{`SELECT COUNT(*) FROM ref_vaccine_dose WHERE schedule_id = 'idai_2027'`, 32},
		{`SELECT COUNT(*) FROM ref_catchup_rule`, 9},
		{`SELECT COUNT(*) FROM immunization`, 0},
		{`SELECT COUNT(*) FROM ref_pack`, 1},
		{`SELECT COUNT(*) FROM ref_pack_member`, 4},
	} {
		if got := countRows(t, db, tc.query); got != tc.want {
			t.Errorf("%s = %d, want %d", tc.query, got, tc.want)
		}
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign_key_check reported %d problem(s) after migration", n)
	}
	// Recording an immunisation on the migrated database works and writes detail.
	res, err := st.RecordImmunization(ctx, store.RecordOptions{
		Actor: store.Actor{
			Parent:    store.Parent{ID: "parent1", Role: "father"},
			ChatID:    "chat1",
			ChatType:  "group",
			MessageID: "m-immunize",
		},
		OccurredAt: fixedNow.Add(-time.Minute), OccurredAtExplicit: true, Now: fixedNow,
	}, domain.ImmunizationInput{VaccineCode: "hepb", DoseNo: 0, Facility: "Puskesmas"})
	if err != nil {
		t.Fatalf("record immunization after migration: %v", err)
	}
	if res.Event.Immunization == nil || res.Event.Immunization.VaccineCode != "hepb" || res.Event.Immunization.DoseNo != 0 {
		t.Fatalf("immunization not stored: %+v", res.Event)
	}
	if res.Event.Immunization.OffSchedule {
		t.Fatal("HB-0 should match the default schedule")
	}
}

// buildV6 turns a populated v5 fixture into a populated v6 database by applying
// migration 0006 the way the runner does (foreign keys off, then recorded in
// schema_migrations), so 0007 can be tested on the real pre-phase-3 shape.
func buildV6(t *testing.T, path string) {
	t.Helper()
	buildV5(t, path)
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	b, err := os.ReadFile(filepath.Join("migrations", "0006_immunization.sql"))
	if err != nil {
		t.Fatalf("read 0006: %v", err)
	}
	if _, err := raw.Exec(string(b)); err != nil {
		t.Fatalf("apply 0006: %v", err)
	}
	if _, err := raw.Exec(`INSERT INTO schema_migrations (version, name, applied_at) VALUES (6, '0006_immunization.sql', '2026-11-22T00:00:00.000Z')`); err != nil {
		t.Fatalf("record schema_migrations 6: %v", err)
	}
}

// TestMigratePopulatedV6AddsPhase3 is the phase 3 migration test: on a
// populated v6 database, migration 0007 keeps every existing row, reaches schema
// 7, leaves foreign_key_check clean, seeds all four reference sets and records
// a pre-migration snapshot.
func TestMigratePopulatedV6AddsPhase3(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "v6.db")
	buildV6(t, path)

	snapDir := filepath.Join(dir, "backups")
	st, err := store.Open(context.Background(), path, store.Options{
		Location:                    jakarta,
		Now:                         func() time.Time { return fixedNow },
		PreMigrateSnapshotDir:       snapDir,
		PreMigrateSnapshotRetention: 7,
	})
	if err != nil {
		t.Fatalf("migrate populated v6: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	db := st.DB()
	ver, err := st.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ver != 14 {
		t.Fatalf("schema version = %d, want 14", ver)
	}
	for _, tc := range []struct {
		query string
		want  int
	}{
		{`SELECT COUNT(*) FROM events`, 2},
		{`SELECT COUNT(*) FROM feeding`, 1},
		{`SELECT COUNT(*) FROM feeding_amount`, 1},
		{`SELECT COUNT(*) FROM diaper`, 1},
		{`SELECT COUNT(*) FROM event_revisions`, 1},
		{`SELECT COUNT(*) FROM baby`, 1},
		{`SELECT COUNT(*) FROM parents`, 1},
		{`SELECT COUNT(*) FROM event_kind`, 6},
		{`SELECT COUNT(*) FROM event_kind WHERE kind = 'milestone' AND category = 'development'`, 1},
		{`SELECT COUNT(*) FROM event_kind WHERE kind = 'checkup' AND category = 'prevention'`, 1},
		{`SELECT COUNT(*) FROM ref_milestone WHERE source_set = 'cdc2022'`, 159},
		{`SELECT COUNT(*) FROM ref_milestone WHERE source_set = 'kpsp'`, 138},
		{`SELECT COUNT(*) FROM ref_checkup`, 96},
		{`SELECT COUNT(*) FROM ref_guidance`, 13},
		{`SELECT COUNT(*) FROM ref_source`, 18},
		{`SELECT COUNT(*) FROM milestone`, 0},
		{`SELECT COUNT(*) FROM checkup`, 0},
		{`SELECT COUNT(*) FROM ref_pack`, 1},
		{`SELECT COUNT(*) FROM ref_pack_member`, 4},
	} {
		if got := countRows(t, db, tc.query); got != tc.want {
			t.Errorf("%s = %d, want %d", tc.query, got, tc.want)
		}
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign_key_check reported %d problem(s) after migration", n)
	}
	entries, err := os.ReadDir(snapDir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		if len(e.Name()) > 11 && e.Name()[:11] == "premigrate-" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no premigrate- snapshot in %s", snapDir)
	}

	// Recording a milestone and a checkup on the migrated database works.
	mres, err := st.RecordMilestone(ctx, store.RecordOptions{
		Actor: store.Actor{Parent: store.Parent{ID: "parent1", Role: "father"}, ChatID: "chat1", ChatType: "group", MessageID: "m-ms"},
		Now:   fixedNow,
	}, domain.MilestoneInput{MilestoneCode: "cdc:02m:01"})
	if err != nil {
		t.Fatalf("record milestone after migration: %v", err)
	}
	if mres.Event.Milestone == nil || mres.Event.Milestone.MilestoneCode != "cdc:02m:01" {
		t.Fatalf("milestone not stored: %+v", mres.Event)
	}
	cres, err := st.RecordCheckup(ctx, store.RecordOptions{
		Actor:      store.Actor{Parent: store.Parent{ID: "parent1", Role: "father"}, ChatID: "chat1", ChatType: "group", MessageID: "m-chk"},
		OccurredAt: fixedNow.Add(-time.Hour), OccurredAtExplicit: true, Now: fixedNow,
	}, domain.CheckupInput{CheckupCode: "kemenkes_kn1"})
	if err != nil {
		t.Fatalf("record checkup after migration: %v", err)
	}
	if cres.Event.Checkup == nil || cres.Event.Checkup.CheckupCode != "kemenkes_kn1" {
		t.Fatalf("checkup not stored: %+v", cres.Event)
	}
}

// buildV9 turns a populated v6 fixture into a populated v9 database by applying
// migrations 0007-0009 the way the runner does (foreign keys off, then recorded
// in schema_migrations), so 0010 can be tested on the real pre-pack shape.
func buildV9(t *testing.T, path string) {
	t.Helper()
	buildV6(t, path)
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	for i, name := range []string{"0007_milestones_checkups.sql", "0008_phase3_data_fixes.sql", "0009_phase3_conflict_note_text.sql"} {
		b, err := os.ReadFile(filepath.Join("migrations", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if _, err := raw.Exec(string(b)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
		if _, err := raw.Exec(`INSERT INTO schema_migrations (version, name, applied_at) VALUES (?,?,?)`,
			7+i, name, "2026-11-22T00:00:00.000Z"); err != nil {
			t.Fatalf("record schema_migrations %d: %v", 7+i, err)
		}
	}
}

// TestMigratePopulatedV9AddsReferencePacks is the migration test for 0010: on a
// populated v9 database the pack tables are created and seeded, existing rows
// are untouched, the foreign-key check is clean and a snapshot is written.
func TestMigratePopulatedV9AddsReferencePacks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "v9.db")
	buildV9(t, path)

	snapDir := filepath.Join(dir, "backups")
	st, err := store.Open(context.Background(), path, store.Options{
		Location:                    jakarta,
		Now:                         func() time.Time { return fixedNow },
		PreMigrateSnapshotDir:       snapDir,
		PreMigrateSnapshotRetention: 7,
	})
	if err != nil {
		t.Fatalf("migrate populated v9: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	db := st.DB()
	ver, err := st.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ver != 14 {
		t.Fatalf("schema version = %d, want 14", ver)
	}
	for _, tc := range []struct {
		query string
		want  int
	}{
		{`SELECT COUNT(*) FROM events`, 2},
		{`SELECT COUNT(*) FROM ref_milestone WHERE source_set = 'cdc2022'`, 159},
		{`SELECT COUNT(*) FROM ref_milestone WHERE source_set = 'kpsp'`, 138},
		{`SELECT COUNT(*) FROM ref_checkup`, 96},
		{`SELECT COUNT(*) FROM ref_guidance`, 13},
		{`SELECT COUNT(*) FROM ref_source`, 18},
		{`SELECT COUNT(*) FROM ref_pack`, 1},
		{`SELECT COUNT(*) FROM ref_pack_member`, 4},
	} {
		if got := countRows(t, db, tc.query); got != tc.want {
			t.Errorf("%s = %d, want %d", tc.query, got, tc.want)
		}
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign_key_check reported %d problem(s) after migration", n)
	}

	var label string
	var isDefault int
	if err := db.QueryRow(`SELECT label, is_default FROM ref_pack WHERE id = 'indonesia_default'`).Scan(&label, &isDefault); err != nil {
		t.Fatalf("read seeded pack: %v", err)
	}
	if isDefault != 1 {
		t.Errorf("indonesia_default is_default = %d, want 1", isDefault)
	}
	if label != "Indonesia — Kemenkes + KPSP + Buku KIA" {
		t.Errorf("indonesia_default label = %q", label)
	}
	wantMembers := map[string]string{
		"immunization": "kemenkes_2024_amended_2026",
		"milestone":    "kpsp",
		"checkup":      "buku_kia_2024",
		"guidance":     "*",
	}
	rows, err := db.Query(`SELECT domain, ref_key FROM ref_pack_member WHERE pack_id = 'indonesia_default'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	gotMembers := map[string]string{}
	for rows.Next() {
		var domain, key string
		if err := rows.Scan(&domain, &key); err != nil {
			t.Fatal(err)
		}
		gotMembers[domain] = key
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for domain, want := range wantMembers {
		if gotMembers[domain] != want {
			t.Errorf("ref_pack_member[%s] = %q, want %q", domain, gotMembers[domain], want)
		}
	}

	entries, err := os.ReadDir(snapDir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		if len(e.Name()) > 11 && e.Name()[:11] == "premigrate-" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no premigrate- snapshot in %s", snapDir)
	}
}

// buildV10 turns a populated v9 fixture into a populated v10 database by
// applying migration 0010 the way the runner does (foreign keys off, then
// recorded in schema_migrations), so 0011 can be tested on the real pre-window
// shape.
func buildV10(t *testing.T, path string) {
	t.Helper()
	buildV9(t, path)
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	b, err := os.ReadFile(filepath.Join("migrations", "0010_reference_packs.sql"))
	if err != nil {
		t.Fatalf("read 0010: %v", err)
	}
	if _, err := raw.Exec(string(b)); err != nil {
		t.Fatalf("apply 0010: %v", err)
	}
	if _, err := raw.Exec(`INSERT INTO schema_migrations (version, name, applied_at) VALUES (10, '0010_reference_packs.sql', '2026-11-22T00:00:00.000Z')`); err != nil {
		t.Fatalf("record schema_migrations 10: %v", err)
	}
}

// TestMigratePopulatedV10AddsCheckupWindowMode is the migration test for 0011:
// on a populated v10 database the window_mode/close_at_months columns are added
// and backfilled to reproduce the previous hard-coded behaviour exactly, the
// row count is unchanged and the consistency checks hold.
func TestMigratePopulatedV10AddsCheckupWindowMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "v10.db")
	buildV10(t, path)

	st, err := store.Open(context.Background(), path, store.Options{
		Location:                    jakarta,
		Now:                         func() time.Time { return fixedNow },
		PreMigrateSnapshotDir:       filepath.Join(dir, "backups"),
		PreMigrateSnapshotRetention: 7,
	})
	if err != nil {
		t.Fatalf("migrate populated v10: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	db := st.DB()
	ver, err := st.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ver != 14 {
		t.Fatalf("schema version = %d, want 14", ver)
	}
	for _, tc := range []struct {
		query string
		want  int
	}{
		{`SELECT COUNT(*) FROM events`, 2},
		{`SELECT COUNT(*) FROM ref_checkup`, 96},
		{`SELECT COUNT(*) FROM ref_checkup WHERE window_mode = 'hours'`, 4},
		{`SELECT COUNT(*) FROM ref_checkup WHERE window_mode = 'hours' AND code IN ('kemenkes_kn1','kemenkes_kn2','kemenkes_kn3','kemenkes_shk')`, 4},
		{`SELECT COUNT(*) FROM ref_checkup WHERE window_mode = 'months'`, 63},
		{`SELECT COUNT(*) FROM ref_checkup WHERE window_mode = 'tracker'`, 29},
		{`SELECT COUNT(*) FROM ref_checkup WHERE code = 'kemenkes_kpsp_60m' AND close_at_months = 66`, 1},
		{`SELECT COUNT(*) FROM ref_checkup WHERE code = 'bf_5y' AND close_at_months = 72`, 1},
		{`SELECT COUNT(*) FROM ref_checkup WHERE close_at_months IS NOT NULL`, 2},
		{`SELECT COUNT(*) FROM ref_checkup WHERE code = 'bf_3_5d' AND window_mode = 'tracker' AND age_min_hours = 72 AND age_max_hours = 120`, 1},
		{`SELECT COUNT(*) FROM ref_checkup WHERE window_mode = 'hours' AND (age_min_hours IS NULL OR age_max_hours IS NULL)`, 0},
		{`SELECT COUNT(*) FROM ref_checkup WHERE window_mode = 'months' AND (age_min_months IS NULL OR age_max_months IS NULL)`, 0},
	} {
		if got := countRows(t, db, tc.query); got != tc.want {
			t.Errorf("%s = %d, want %d", tc.query, got, tc.want)
		}
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign_key_check reported %d problem(s) after migration", n)
	}
	if _, err := db.Exec(`UPDATE ref_checkup SET window_mode = 'bogus' WHERE code = 'bf_1m'`); err == nil {
		t.Error("DB accepted an invalid window_mode value; CHECK constraint missing")
	}
}

// buildV11 turns a populated v10 fixture into a populated v11 database by
// applying migration 0011 the way the runner does (foreign keys off, then
// recorded in schema_migrations), so 0012 can be tested on the real
// pre-growth-source shape.
func buildV11(t *testing.T, path string) {
	t.Helper()
	buildV10(t, path)
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	b, err := os.ReadFile(filepath.Join("migrations", "0011_checkup_window_mode.sql"))
	if err != nil {
		t.Fatalf("read 0011: %v", err)
	}
	if _, err := raw.Exec(string(b)); err != nil {
		t.Fatalf("apply 0011: %v", err)
	}
	if _, err := raw.Exec(`INSERT INTO schema_migrations (version, name, applied_at) VALUES (11, '0011_checkup_window_mode.sql', '2026-11-22T00:00:00.000Z')`); err != nil {
		t.Fatalf("record schema_migrations 11: %v", err)
	}
}

// buildV12 turns a populated v11 fixture into a populated v12 database by
// applying migration 0012 the way the runner does (foreign keys off, then
// recorded in schema_migrations), so 0013 can be tested on the real
// pre-provenance shape.
func buildV12(t *testing.T, path string) {
	t.Helper()
	buildV11(t, path)
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	b, err := os.ReadFile(filepath.Join("migrations", "0012_growth_source.sql"))
	if err != nil {
		t.Fatalf("read 0012: %v", err)
	}
	if _, err := raw.Exec(string(b)); err != nil {
		t.Fatalf("apply 0012: %v", err)
	}
	if _, err := raw.Exec(`INSERT INTO schema_migrations (version, name, applied_at) VALUES (12, '0012_growth_source.sql', '2026-11-22T00:00:00.000Z')`); err != nil {
		t.Fatalf("record schema_migrations 12: %v", err)
	}
}

// buildV13 turns a populated v12 fixture into a populated v13 database by
// applying migration 0013 the way the runner does (foreign keys off, then
// recorded in schema_migrations), so 0014 can be tested on the real
// pre-applicability shape.
func buildV13(t *testing.T, path string) {
	t.Helper()
	buildV12(t, path)
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	b, err := os.ReadFile(filepath.Join("migrations", "0013_provenance_fields.sql"))
	if err != nil {
		t.Fatalf("read 0013: %v", err)
	}
	if _, err := raw.Exec(string(b)); err != nil {
		t.Fatalf("apply 0013: %v", err)
	}
	if _, err := raw.Exec(`INSERT INTO schema_migrations (version, name, applied_at) VALUES (13, '0013_provenance_fields.sql', '2026-11-22T00:00:00.000Z')`); err != nil {
		t.Fatalf("record schema_migrations 13: %v", err)
	}
}

// TestMigratePopulatedV12AddsProvenance is the migration test for 0013: a
// populated v12 database upgrades cleanly (the runner also applies 0014, so the
// final version is 14), every reference row gets a non-empty source_locator,
// source_ref prose is preserved verbatim, S_KPSP.url becomes the canonical
// IPANI copy, the NULL-hash sources gain the explicit reason clause, the FK
// check stays clean and a pre-migration snapshot is made.
func TestMigratePopulatedV12AddsProvenance(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "v12.db")
	buildV12(t, path)

	sourceRefs := func(db *sql.DB) map[string]string {
		out := map[string]string{}
		for _, spec := range []struct {
			table, pk string
		}{
			{"ref_milestone", "code"},
			{"ref_checkup", "code"},
			{"ref_guidance", "id"},
		} {
			rows, err := db.Query(`SELECT ` + spec.pk + `, source_ref FROM ` + spec.table)
			if err != nil {
				t.Fatalf("read %s.source_ref before migration: %v", spec.table, err)
			}
			for rows.Next() {
				var key, ref string
				if err := rows.Scan(&key, &ref); err != nil {
					rows.Close()
					t.Fatal(err)
				}
				out[spec.table+"/"+key] = ref
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			rows.Close()
		}
		return out
	}

	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	before := sourceRefs(raw)
	raw.Close()
	if len(before) != 297+96+12 {
		t.Fatalf("pre-migration source_ref rows = %d, want 405", len(before))
	}

	snapDir := filepath.Join(dir, "backups")
	st, err := store.Open(context.Background(), path, store.Options{
		Location:                    jakarta,
		Now:                         func() time.Time { return fixedNow },
		PreMigrateSnapshotDir:       snapDir,
		PreMigrateSnapshotRetention: 7,
	})
	if err != nil {
		t.Fatalf("migrate populated v12: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	db := st.DB()
	ver, err := st.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ver != 14 {
		t.Fatalf("schema version = %d, want 14", ver)
	}
	for _, tc := range []struct {
		query string
		want  int
	}{
		{`SELECT COUNT(*) FROM ref_milestone`, 297},
		{`SELECT COUNT(*) FROM ref_checkup`, 96},
		{`SELECT COUNT(*) FROM ref_guidance`, 13},
		{`SELECT COUNT(*) FROM ref_milestone WHERE TRIM(source_locator) = ''`, 0},
		{`SELECT COUNT(*) FROM ref_checkup WHERE TRIM(source_locator) = ''`, 0},
		{`SELECT COUNT(*) FROM ref_guidance WHERE TRIM(source_locator) = ''`, 0},
		{`SELECT COUNT(*) FROM ref_source WHERE sha256 IS NOT NULL`, 2},
		{`SELECT COUNT(*) FROM ref_source WHERE sha256 IS NULL AND notes LIKE '%sha256 NULL — no fetched source file was hashed:%'`, 16},
		{`SELECT COUNT(*) FROM ref_source WHERE id = 'S_KPSP' AND url = 'https://www.ipani.org/wp-content/uploads/2018/02/PMK-No.-66-ttg-Pemantauan-Tumbuh-Kembang-Anak.pdf'`, 1},
		{`SELECT COUNT(*) FROM ref_source WHERE id = 'S_KPSP' AND notes LIKE '%platform.who.int%' AND notes LIKE '%mirror%'`, 1},
	} {
		if got := countRows(t, db, tc.query); got != tc.want {
			t.Errorf("%s = %d, want %d", tc.query, got, tc.want)
		}
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign_key_check reported %d problem(s) after migration", n)
	}

	after := sourceRefs(db)
	if len(after) != len(before)+1 {
		t.Fatalf("source_ref rows after migration = %d, want %d (existing rows plus card 13)", len(after), len(before)+1)
	}
	for key, want := range before {
		if got := after[key]; got != want {
			t.Errorf("%s source_ref changed: got %q, want %q", key, got, want)
		}
	}
	if _, ok := after["ref_guidance/13"]; !ok {
		t.Error("ref_guidance/13 missing after migrations")
	}

	for _, tc := range []struct {
		table, pk, key, want string
	}{
		{"ref_milestone", "code", "cdc:02m:01", "2 bulan, Social/Emotional, butir 1 (hal. 1)"},
		{"ref_milestone", "code", "kpsp:03m:01", "Lampiran KPSP, umur 3 bulan, butir 1 (hal. 172)"},
		{"ref_checkup", "code", "bf_newborn", "research/us-cdc-aap.md §1"},
		{"ref_guidance", "id", "1", "research/who-growth-and-feeding.md §5"},
	} {
		var locator string
		if err := db.QueryRow(`SELECT source_locator FROM `+tc.table+` WHERE `+tc.pk+` = ?`, tc.key).Scan(&locator); err != nil {
			t.Fatalf("read locator %s/%s: %v", tc.table, tc.key, err)
		}
		if locator != tc.want {
			t.Errorf("%s %s source_locator = %q, want %q", tc.table, tc.key, locator, tc.want)
		}
	}

	entries, err := os.ReadDir(snapDir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		if len(e.Name()) > 11 && e.Name()[:11] == "premigrate-" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no premigrate- snapshot in %s", snapDir)
	}
}

// TestMigratePopulatedV13AddsApplicabilityAndIDAIron is the migration test for
// 0014: a populated v13 database upgrades cleanly to schema 14, existing rows
// are preserved, the new applicable_if columns default to ” and get the
// documented tags, S_IDAI_IRON and guidance card 13 are present, the FK check
// stays clean and a pre-migration snapshot is made.
func TestMigratePopulatedV13AddsApplicabilityAndIDAIron(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "v13.db")
	buildV13(t, path)

	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	var beforeGuidance, beforeSources, beforeCheckups, beforeDoses int
	for _, q := range []struct {
		query string
		dst   *int
	}{
		{`SELECT COUNT(*) FROM ref_guidance`, &beforeGuidance},
		{`SELECT COUNT(*) FROM ref_source`, &beforeSources},
		{`SELECT COUNT(*) FROM ref_checkup`, &beforeCheckups},
		{`SELECT COUNT(*) FROM ref_vaccine_dose`, &beforeDoses},
	} {
		if err := raw.QueryRow(q.query).Scan(q.dst); err != nil {
			raw.Close()
			t.Fatalf("%s: %v", q.query, err)
		}
	}
	var beforeCard1, beforeSourceRef string
	if err := raw.QueryRow(`SELECT text_id, source_ref FROM ref_guidance WHERE id = 1`).Scan(&beforeCard1, &beforeSourceRef); err != nil {
		raw.Close()
		t.Fatalf("read existing card 1: %v", err)
	}
	raw.Close()
	if beforeGuidance != 12 || beforeSources != 17 || beforeCheckups != 96 || beforeDoses != 51 {
		t.Fatalf("unexpected v13 fixture counts: guidance=%d sources=%d checkups=%d doses=%d",
			beforeGuidance, beforeSources, beforeCheckups, beforeDoses)
	}

	snapDir := filepath.Join(dir, "backups")
	st, err := store.Open(context.Background(), path, store.Options{
		Location:                    jakarta,
		Now:                         func() time.Time { return fixedNow },
		PreMigrateSnapshotDir:       snapDir,
		PreMigrateSnapshotRetention: 7,
	})
	if err != nil {
		t.Fatalf("migrate populated v13: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	db := st.DB()
	ver, err := st.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ver != 14 {
		t.Fatalf("schema version = %d, want 14", ver)
	}
	for _, tc := range []struct {
		query string
		want  int
	}{
		{`SELECT COUNT(*) FROM ref_source`, 18},
		{`SELECT COUNT(*) FROM ref_guidance`, 13},
		{`SELECT COUNT(*) FROM ref_checkup`, 96},
		{`SELECT COUNT(*) FROM ref_vaccine_dose`, 51},
		{`SELECT COUNT(*) FROM ref_guidance WHERE applicable_if = ''`, 10},
		{`SELECT COUNT(*) FROM ref_guidance WHERE applicable_if = 'idai_only,prescriber_dependent'`, 3},
		{`SELECT COUNT(*) FROM ref_checkup WHERE applicable_if = 'district_prevalence'`, 1},
		{`SELECT COUNT(*) FROM ref_checkup WHERE applicable_if <> '' AND code <> 'kemenkes_deworm_12m'`, 0},
		{`SELECT COUNT(*) FROM ref_vaccine_dose WHERE applicable_if = 'hexavalent_available' AND id IN ('k-hexa-1','k-hexa-2','k-hexa-3')`, 3},
		{`SELECT COUNT(*) FROM ref_vaccine_dose WHERE applicable_if = 'hexavalent_fallback' AND id = 'k-dpthib-4'`, 1},
		{`SELECT COUNT(*) FROM ref_vaccine_dose WHERE applicable_if <> ''`, 4},
		{`SELECT COUNT(*) FROM ref_source WHERE id = 'S_IDAI_IRON' AND TRIM(title) <> '' AND TRIM(publisher) <> '' AND TRIM(issued) <> '' AND TRIM(url) <> '' AND TRIM(license) <> '' AND TRIM(retrieved_at) <> ''`, 1},
		{`SELECT COUNT(*) FROM ref_source WHERE id = 'S_IDAI_IRON' AND sha256 IS NULL AND notes LIKE '%sha256 NULL — no fetched source file was hashed:%'`, 1},
		{`SELECT COUNT(*) FROM ref_guidance WHERE id = 13 AND topic = 'iron' AND age_min_months = 4 AND age_max_months = 24 AND ref_source_id = 'S_IDAI_IRON'`, 1},
		{`SELECT COUNT(*) FROM ref_guidance WHERE id = 13 AND TRIM(text_id) <> '' AND TRIM(text_en) <> '' AND TRIM(conflict_note) <> '' AND TRIM(conflict_note_id) <> '' AND TRIM(source_locator) = 'research/indonesia-guidelines.md §8.5' AND applicable_if = 'idai_only,prescriber_dependent'`, 1},
		{`SELECT COUNT(*) FROM ref_guidance WHERE id = 13 AND text_id LIKE '%2 mg/kg/hari%' AND text_id LIKE '%3 mg/kg/hari%' AND text_id LIKE '%15 mg/hari%'`, 1},
		{`SELECT COUNT(*) FROM ref_source WHERE id = 'S_IDAI_IRON' AND url = 'https://www.idai.or.id/wp-content/uploads/2013/02/Rekomendasi-IDAI_Suplemen-Zat-Besi.pdf'`, 1},
	} {
		if got := countRows(t, db, tc.query); got != tc.want {
			t.Errorf("%s = %d, want %d", tc.query, got, tc.want)
		}
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign_key_check reported %d problem(s) after migration", n)
	}

	var afterCard1, afterSourceRef string
	if err := db.QueryRow(`SELECT text_id, source_ref FROM ref_guidance WHERE id = 1`).Scan(&afterCard1, &afterSourceRef); err != nil {
		t.Fatalf("read migrated card 1: %v", err)
	}
	if afterCard1 != beforeCard1 || afterSourceRef != beforeSourceRef {
		t.Errorf("existing card 1 changed during 0014: text_id %q->%q, source_ref %q->%q",
			beforeCard1, afterCard1, beforeSourceRef, afterSourceRef)
	}

	entries, err := os.ReadDir(snapDir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		if len(e.Name()) > 11 && e.Name()[:11] == "premigrate-" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no premigrate- snapshot in %s", snapDir)
	}
}

// TestMigratePopulatedV11AddsGrowthSource is the migration test for 0012: on a
// populated v11 database the data-only migration adds the S_WHO_GROWTH
// provenance row without touching existing reference rows; the runner also
// applies 0013 and 0014, reaching schema 14, keeps foreign_key_check clean and
// records a pre-migration snapshot.
func TestMigratePopulatedV11AddsGrowthSource(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "v11.db")
	buildV11(t, path)

	snapDir := filepath.Join(dir, "backups")
	st, err := store.Open(context.Background(), path, store.Options{
		Location:                    jakarta,
		Now:                         func() time.Time { return fixedNow },
		PreMigrateSnapshotDir:       snapDir,
		PreMigrateSnapshotRetention: 7,
	})
	if err != nil {
		t.Fatalf("migrate populated v11: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	db := st.DB()
	ver, err := st.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ver != 14 {
		t.Fatalf("schema version = %d, want 14", ver)
	}
	for _, tc := range []struct {
		query string
		want  int
	}{
		{`SELECT COUNT(*) FROM events`, 2},
		{`SELECT COUNT(*) FROM ref_source`, 18},
		{`SELECT COUNT(*) FROM ref_source WHERE id = 'S_WHO_GROWTH'`, 1},
		{`SELECT COUNT(*) FROM ref_source WHERE id = 'S_WHO_GROWTH' AND sha256 IS NULL`, 1},
		{`SELECT COUNT(*) FROM ref_milestone`, 297},
		{`SELECT COUNT(*) FROM ref_checkup`, 96},
		{`SELECT COUNT(*) FROM ref_guidance`, 13},
		{`SELECT COUNT(*) FROM ref_pack`, 1},
		{`SELECT COUNT(*) FROM ref_pack_member`, 4},
	} {
		if got := countRows(t, db, tc.query); got != tc.want {
			t.Errorf("%s = %d, want %d", tc.query, got, tc.want)
		}
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign_key_check reported %d problem(s) after migration", n)
	}
	var title, url, notes string
	if err := db.QueryRow(`SELECT title, url, notes FROM ref_source WHERE id = 'S_WHO_GROWTH'`).Scan(&title, &url, &notes); err != nil {
		t.Fatalf("read growth source row: %v", err)
	}
	if title == "" || url == "" || notes == "" {
		t.Fatalf("S_WHO_GROWTH incomplete: title=%q url=%q notes=%q", title, url, notes)
	}
	entries, err := os.ReadDir(snapDir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		if len(e.Name()) > 11 && e.Name()[:11] == "premigrate-" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no premigrate- snapshot in %s", snapDir)
	}
}

// The numeric bounds enforced by SQLite must match internal/domain: SQL was
// looser than the domain validators (F2), so a future bypass could store a
// measurement the domain would reject.
func TestMeasurementBoundsMatchDomain(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-BOUNDS")

	res, err := st.RecordMeasurement(ctx, store.RecordOptions{Actor: a, OccurredAt: fixedNow, Now: fixedNow},
		domain.MeasurementInput{WeightG: ptrInt(3200), LengthMM: ptrInt(500), HeadCircumferenceMM: ptrInt(350)})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Event.EventID
	cases := []struct {
		col  string
		bad  int
		good int
	}{
		{"weight_g", 30001, 30000},
		{"weight_g", 299, 300},
		{"length_mm", 1501, 1500},
		{"length_mm", 149, 150},
		{"head_circumference_mm", 701, 700},
		{"head_circumference_mm", 149, 150},
	}
	for _, c := range cases {
		if _, err := st.DB().Exec(`UPDATE measurement SET `+c.col+` = ? WHERE event_id = ?`, c.bad, id); err == nil {
			t.Errorf("DB accepted %s=%d, domain rejects it", c.col, c.bad)
		}
		if _, err := st.DB().Exec(`UPDATE measurement SET `+c.col+` = ? WHERE event_id = ?`, c.good, id); err != nil {
			t.Errorf("DB rejected %s=%d: %v", c.col, c.good, err)
		}
	}
	// Domain and SQL agree at the failing bound.
	if err := domain.ValidateMeasurement(domain.MeasurementInput{HeadCircumferenceMM: ptrInt(701)}); err == nil {
		t.Error("domain accepted head_circumference_mm=701")
	}
}

// Durable deactivation (F8): the next process start re-seeds NEWBORN_PARENTS
// and must not silently reactivate a parent the operator deactivated.
func TestParentDeactivationSurvivesReseed(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	wa := "628222@s.whatsapp.net"

	if err := st.SetParentActive(ctx, wa, false); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	if _, err := st.LookupParent(ctx, wa); err == nil {
		t.Fatal("deactivated parent still resolves")
	}
	// Simulate the next process start.
	if _, err := st.UpsertParents(ctx, []store.ParentSeed{
		{WaID: "628111@s.whatsapp.net", DisplayName: "Parent One", Role: "father"},
		{WaID: wa, DisplayName: "Parent Two", Role: "mother", AltWaIDs: []string{"100000000000002@lid"}},
	}); err != nil {
		t.Fatalf("reseed: %v", err)
	}
	if _, err := st.LookupParent(ctx, wa); err == nil {
		t.Fatal("reseed reactivated a deactivated parent")
	}
	// Explicit reactivation works.
	if err := st.SetParentActive(ctx, wa, true); err != nil {
		t.Fatalf("reactivate: %v", err)
	}
	if _, err := st.LookupParent(ctx, wa); err != nil {
		t.Fatalf("reactivated parent does not resolve: %v", err)
	}
}

// An empty note is "not recorded": stored as NULL, never ” (F6).
func TestEmptyNoteStoredAsNull(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-NULLNOTE")

	res, err := st.RecordDiaper(ctx, store.RecordOptions{Actor: a, OccurredAt: fixedNow, Now: fixedNow},
		domain.DiaperInput{Classification: domain.DiaperWet, Note: "   "})
	if err != nil {
		t.Fatal(err)
	}
	if res.Event.Note != nil {
		t.Fatalf("blank note stored as %q, want NULL", *res.Event.Note)
	}
	var nonNull int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM events WHERE id = ? AND note IS NOT NULL`, res.Event.EventID).Scan(&nonNull); err != nil {
		t.Fatal(err)
	}
	if nonNull != 0 {
		t.Fatal("events.note is not NULL for a blank note")
	}
}

// Local mode with an explicit time now keys on content (F5).
func TestLocalModeExplicitTimeDedupes(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	at := fixedNow.Add(-time.Hour)
	// An actor with no message id is what the local (trusted stdio) caller builds.
	noMsg := actor(t, st, "628111@s.whatsapp.net", "local", "local", "")

	first, err := st.RecordDiaper(ctx, store.RecordOptions{Actor: noMsg, OccurredAt: at, OccurredAtExplicit: true, Now: fixedNow},
		domain.DiaperInput{Classification: domain.DiaperWet})
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.RecordDiaper(ctx, store.RecordOptions{Actor: noMsg, OccurredAt: at, OccurredAtExplicit: true, Now: fixedNow},
		domain.DiaperInput{Classification: domain.DiaperWet})
	if err != nil {
		t.Fatal(err)
	}
	if !second.Duplicate || second.Event.EventID != first.Event.EventID {
		t.Fatalf("local-mode retry created a second row (%s vs %s)", first.Event.EventID, second.Event.EventID)
	}
}
