package store_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/domain"
	"github.com/afdalwahyu/newborn-tracker/internal/store"
)

// newStoreForBirth is newStore with a chosen birth time, so schedule fixtures
// (TestBaby, a late toddler) do not depend on the default Alta profile.
func newStoreForBirth(t *testing.T, birth time.Time) *store.Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	st, err := store.Open(context.Background(), path, store.Options{
		Location:        jakarta,
		MaxBackfill:     30 * 24 * time.Hour,
		FutureTolerance: 10 * time.Minute,
		Now:             func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.UpsertParents(context.Background(), []store.ParentSeed{
		{WaID: "628111@s.whatsapp.net", DisplayName: "Parent One", Role: "father"},
		{WaID: "628222@s.whatsapp.net", DisplayName: "Parent Two", Role: "mother"},
	}); err != nil {
		t.Fatalf("seed parents: %v", err)
	}
	name := "TestBaby"
	if _, err := st.CreateBaby(context.Background(), domain.BabyInput{Name: &name, BirthAt: &birth}, nil); err != nil {
		t.Fatalf("create baby: %v", err)
	}
	return st
}

func doseStatus(t *testing.T, res store.StatusResult, code string, doseNo int) store.DoseStatus {
	t.Helper()
	for _, d := range res.Doses {
		if d.VaccineCode == code && d.DoseNo == doseNo {
			return d
		}
	}
	t.Fatalf("dose %s#%d not found", code, doseNo)
	return store.DoseStatus{}
}

func nullInt(t *testing.T, db *sql.DB, q string, args ...any) *int {
	t.Helper()
	var v sql.NullInt64
	if err := db.QueryRow(q, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	if !v.Valid {
		return nil
	}
	i := int(v.Int64)
	return &i
}

// TestSeedSchedulesAreComplete checks the transcription: exact row counts, every
// (vaccine_code, dose_no) present, the key age bands, and a source on every row.
func TestSeedSchedulesAreComplete(t *testing.T) {
	st := newStore(t)
	db := st.DB()

	kemenkes := []string{
		"hepb#0", "bcg#1",
		"bopv#1", "bopv#2", "bopv#3", "bopv#4",
		"dpthbhibipv#1", "dpthbhibipv#2", "dpthbhibipv#3",
		"pcv#1", "pcv#2", "rv#1", "rv#2", "rv#3",
		"mr#1", "je#1", "pcv#3", "dpthib#4", "mr#2",
	}
	idai := []string{
		"hepb#0", "bcg#1", "bopv#1", "bopv#2", "bopv#3", "bopv#4",
		"ipv#1", "ipv#2", "dpt#1", "dpt#2", "dpt#3", "dpt#4",
		"pcv#1", "pcv#2", "pcv#3", "pcv#4", "rv#1", "rv#2", "rv#3",
		"mr#1", "mr#2", "je#1", "je#2",
		"influenza#1", "varicella#1", "hepa#1", "hepa#2", "typhoid#1",
		"dengue#1", "dengue#2", "mmr#1", "mmr#2",
	}
	for _, tc := range []struct {
		schedule string
		want     []string
	}{
		{"kemenkes_2024_amended_2026", kemenkes},
		{"idai_2027", idai},
	} {
		rows, err := db.Query(`SELECT vaccine_code, dose_no FROM ref_vaccine_dose WHERE schedule_id = ?`, tc.schedule)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for rows.Next() {
			var code string
			var dose int
			if err := rows.Scan(&code, &dose); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			got[code+"#"+itoa(dose)] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		want := map[string]bool{}
		for _, k := range tc.want {
			want[k] = true
			if !got[k] {
				t.Errorf("%s: missing %s", tc.schedule, k)
			}
		}
		for k := range got {
			if !want[k] {
				t.Errorf("%s: unexpected row %s", tc.schedule, k)
			}
		}
		if len(got) != len(tc.want) {
			t.Errorf("%s: %d rows, want %d", tc.schedule, len(got), len(tc.want))
		}
	}

	// Default schedule and source provenance.
	var def string
	if err := db.QueryRow(`SELECT id FROM ref_schedule_version WHERE is_default = 1`).Scan(&def); err != nil {
		t.Fatal(err)
	}
	if def != "kemenkes_2024_amended_2026" {
		t.Errorf("default schedule = %s", def)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM ref_source`); n != 18 {
		t.Errorf("ref_source count = %d, want 18", n)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM ref_vaccine_dose WHERE TRIM(source_ref) = ''`); n != 0 {
		t.Errorf("%d schedule rows have an empty source_ref", n)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM ref_vaccine_dose d
		LEFT JOIN ref_schedule_version v ON v.id = d.schedule_id
		LEFT JOIN ref_source s ON s.id = v.source_id WHERE s.id IS NULL`); n != 0 {
		t.Errorf("%d schedule rows have no source row", n)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM ref_catchup_rule WHERE TRIM(source_ref) = ''`); n != 0 {
		t.Errorf("%d catch-up rows have an empty source_ref", n)
	}
	// IPV is seeded as a catch-up rule from the annex even though the routine
	// Kemenkes schedule absorbs it into hexavalent (no standalone ipv dose row).
	if n := countRows(t, db, `SELECT COUNT(*) FROM ref_catchup_rule r
		WHERE r.vaccine_code <> 'ipv' AND NOT EXISTS (SELECT 1 FROM ref_vaccine_dose d
			WHERE d.schedule_id = r.schedule_id AND d.vaccine_code = r.vaccine_code)`); n != 0 {
		t.Errorf("%d catch-up rules name a vaccine absent from their schedule", n)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM ref_catchup_rule WHERE schedule_id = 'kemenkes_2024_amended_2026'`); n != 9 {
		t.Errorf("kemenkes catch-up rules = %d, want 9", n)
	}

	type band struct {
		id                     string
		minD, minM, maxD, maxM *int
		optional               bool
		programme              bool
	}
	bands := []band{
		{"k-hb-0", ptrInt(0), nil, ptrInt(1), nil, false, true},
		{"k-bcg-1", nil, ptrInt(1), nil, nil, false, true},
		{"k-bopv-1", ptrInt(0), ptrInt(1), nil, ptrInt(1), false, true},
		{"k-bopv-2", nil, ptrInt(2), nil, nil, false, true},
		{"k-bopv-3", nil, ptrInt(3), nil, nil, false, true},
		{"k-bopv-4", nil, ptrInt(4), nil, nil, false, true},
		{"k-hexa-1", nil, ptrInt(2), nil, nil, false, true},
		{"k-hexa-2", nil, ptrInt(3), nil, nil, false, true},
		{"k-hexa-3", nil, ptrInt(4), nil, nil, false, true},
		{"k-pcv-1", nil, ptrInt(2), nil, nil, false, true},
		{"k-pcv-2", nil, ptrInt(3), nil, nil, false, true},
		{"k-pcv-3", nil, ptrInt(12), nil, nil, false, true},
		{"k-dpthib-4", nil, ptrInt(18), nil, nil, false, true},
		{"k-rv-1", nil, ptrInt(2), nil, nil, false, true},
		{"k-rv-2", nil, ptrInt(3), nil, nil, false, true},
		{"k-rv-3", nil, ptrInt(4), nil, nil, false, true},
		{"k-mr-1", nil, ptrInt(9), nil, nil, false, true},
		{"k-mr-2", nil, ptrInt(18), nil, nil, false, true},
		{"k-je-1", nil, ptrInt(10), nil, nil, true, true},
		{"i-hb-0", ptrInt(0), nil, ptrInt(1), nil, false, false},
		{"i-bcg-1", nil, ptrInt(0), nil, ptrInt(1), false, false},
		{"i-bopv-1", nil, ptrInt(0), nil, nil, false, false},
		{"i-ipv-1", nil, ptrInt(4), nil, nil, false, false},
		{"i-ipv-2", nil, ptrInt(9), nil, nil, false, false},
		{"i-dpt-1", nil, ptrInt(2), nil, nil, false, false},
		{"i-dpt-4", nil, ptrInt(18), nil, nil, false, false},
		{"i-pcv-1", nil, ptrInt(2), nil, nil, false, false},
		{"i-pcv-2", nil, ptrInt(4), nil, nil, false, false},
		{"i-pcv-3", nil, ptrInt(6), nil, nil, false, false},
		{"i-pcv-4", nil, ptrInt(12), nil, ptrInt(15), false, false},
		{"i-rv-1", nil, ptrInt(2), nil, nil, false, false},
		{"i-rv-2", nil, ptrInt(4), nil, nil, false, false},
		{"i-rv-3", nil, ptrInt(6), nil, nil, false, false},
		{"i-mr-1", nil, ptrInt(9), nil, nil, false, false},
		{"i-mr-2", nil, ptrInt(15), nil, ptrInt(18), false, false},
		{"i-influenza-1", nil, ptrInt(6), nil, nil, true, false},
		{"i-varicella-1", nil, ptrInt(12), nil, nil, true, false},
		{"i-hepa-1", nil, ptrInt(12), nil, nil, true, false},
		{"i-hepa-2", nil, ptrInt(18), nil, nil, true, false},
		{"i-typhoid-1", nil, ptrInt(24), nil, nil, true, false},
		{"i-dengue-1", nil, ptrInt(48), nil, nil, true, false},
		{"i-dengue-2", nil, ptrInt(51), nil, nil, true, false},
		{"i-mmr-1", nil, ptrInt(9), nil, nil, true, false},
		{"i-mmr-2", nil, ptrInt(15), nil, ptrInt(18), true, false},
	}
	for _, b := range bands {
		var opt, prog int
		err := db.QueryRow(`SELECT optional, programme FROM ref_vaccine_dose WHERE id = ?`, b.id).Scan(&opt, &prog)
		if err != nil {
			t.Fatalf("%s: %v", b.id, err)
		}
		if (opt != 0) != b.optional || (prog != 0) != b.programme {
			t.Errorf("%s: optional=%d programme=%d, want optional=%v programme=%v", b.id, opt, prog, b.optional, b.programme)
		}
		for _, f := range []struct {
			col  string
			want *int
		}{
			{"age_min_days", b.minD},
			{"age_min_months", b.minM},
			{"age_max_days", b.maxD},
			{"age_max_months", b.maxM},
		} {
			got := nullInt(t, db, `SELECT `+f.col+` FROM ref_vaccine_dose WHERE id = ?`, b.id)
			if (got == nil) != (f.want == nil) || (got != nil && *got != *f.want) {
				t.Errorf("%s.%s = %v, want %v", b.id, f.col, fmtIntPtr(got), fmtIntPtr(f.want))
			}
		}
	}

	// Catch-up bounds that must be exact.
	checkRule := func(code string, minInt, maxDays, maxMonths, maxDoses *int) {
		t.Helper()
		row := db.QueryRow(`SELECT min_interval_days, max_age_days, max_age_months, max_doses
			FROM ref_catchup_rule WHERE schedule_id = 'kemenkes_2024_amended_2026' AND vaccine_code = ?`, code)
		var mi, md, mm, mx sql.NullInt64
		if err := row.Scan(&mi, &md, &mm, &mx); err != nil {
			t.Fatalf("catch-up %s: %v", code, err)
		}
		for _, f := range []struct {
			name string
			got  sql.NullInt64
			want *int
		}{
			{"min_interval_days", mi, minInt},
			{"max_age_days", md, maxDays},
			{"max_age_months", mm, maxMonths},
			{"max_doses", mx, maxDoses},
		} {
			if (f.want == nil) != !f.got.Valid || (f.want != nil && int(f.got.Int64) != *f.want) {
				t.Errorf("catch-up %s %s = %v, want %v", code, f.name, f.got, fmtIntPtr(f.want))
			}
		}
	}
	checkRule("bcg", nil, nil, ptrInt(11), ptrInt(1))
	checkRule("bopv", ptrInt(28), nil, nil, ptrInt(4))
	checkRule("ipv", ptrInt(120), nil, nil, ptrInt(2))
	checkRule("dpthbhibipv", ptrInt(28), nil, nil, ptrInt(3))
	checkRule("dpthib", nil, nil, nil, ptrInt(1))
	checkRule("mr", nil, nil, nil, ptrInt(2))
	checkRule("pcv", nil, nil, nil, ptrInt(3))
	checkRule("rv", ptrInt(28), ptrInt(212), nil, ptrInt(3))
	checkRule("je", nil, nil, nil, ptrInt(1))

	// The RANCANGAN caveat must be stored on the Kemenkes version, not lost.
	var notes string
	if err := db.QueryRow(`SELECT notes FROM ref_schedule_version WHERE id = 'kemenkes_2024_amended_2026'`).Scan(&notes); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(notes, "RANCANGAN") {
		t.Errorf("Kemenkes schedule notes do not record the RANCANGAN caveat: %q", notes)
	}
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var b []byte
	for v > 0 {
		b = append([]byte{byte('0' + v%10)}, b...)
		v /= 10
	}
	return string(b)
}

func fmtIntPtr(p *int) string {
	if p == nil {
		return "nil"
	}
	return itoa(*p)
}

// TestTestBabyScheduleFixture pins the phase 2 acceptance fixture: birth
// 2026-11-21T12:57+07:00, schedule evaluated on 2026-12-18.
func TestTestBabyScheduleFixture(t *testing.T) {
	birth := time.Date(2026, 11, 21, 12, 57, 0, 0, jakarta)
	st := newStoreForBirth(t, birth)
	asOf := time.Date(2026, 12, 18, 12, 0, 0, 0, jakarta)
	res, err := st.GetImmunizationStatus(context.Background(), "", "", asOf)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if res.Schedule.ID != "kemenkes_2024_amended_2026" {
		t.Fatalf("default schedule = %s", res.Schedule.ID)
	}
	if res.AsOf != "2026-12-18" || res.BirthDate != "2026-11-21" {
		t.Errorf("as_of=%s birth_date=%s", res.AsOf, res.BirthDate)
	}

	hb0 := doseStatus(t, res, "hepb", 0)
	if hb0.DueDate != "2026-11-21" || hb0.WindowEnd != "2026-11-22" {
		t.Errorf("HB-0 due=%s window_end=%s, want 2026-11-21 / 2026-11-22", hb0.DueDate, hb0.WindowEnd)
	}
	if hb0.Status != "overdue" && hb0.Status != "given" {
		t.Errorf("HB-0 status = %s, want overdue (or given)", hb0.Status)
	}
	if hb0.CatchUp != nil {
		t.Errorf("HB-0 has no catch-up rule, yet a hint was invented: %+v", hb0.CatchUp)
	}

	for _, code := range []string{"bcg", "bopv"} {
		d := doseStatus(t, res, code, 1)
		if d.DueDate != "2026-12-21" || d.Status != "not_yet_due" {
			t.Errorf("%s#1 due=%s status=%s, want 2026-12-21 not_yet_due", code, d.DueDate, d.Status)
		}
	}
	if res.NextDueDate != "2026-12-21" {
		t.Errorf("next_due_date = %s, want 2026-12-21", res.NextDueDate)
	}
	gotNext := map[string]bool{}
	for _, d := range res.NextDue {
		gotNext[d.VaccineCode+"#"+itoa(d.DoseNo)] = true
	}
	if len(gotNext) != 2 || !gotNext["bcg#1"] || !gotNext["bopv#1"] {
		t.Errorf("next_due = %+v, want bcg#1 and bopv#1 on 2026-12-21", gotNext)
	}

	pcv3 := doseStatus(t, res, "pcv", 3)
	if pcv3.DueDate != "2027-11-21" {
		t.Errorf("PCV3 due = %s, want 2027-11-21", pcv3.DueDate)
	}
	for _, d := range []store.DoseStatus{doseStatus(t, res, "mr", 2), doseStatus(t, res, "dpthib", 4)} {
		if d.DueDate != "2028-05-21" {
			t.Errorf("%s#%d due = %s, want 2028-05-21", d.VaccineCode, d.DoseNo, d.DueDate)
		}
	}

	// JE is programme=1 but optional=1 (endemic only): listed separately and
	// never mixed into next_due.
	je := doseStatus(t, res, "je", 1)
	if je.Status != "optional" || !je.Optional {
		t.Errorf("JE = %+v, want optional", je)
	}
	foundJE := false
	for _, d := range res.Optional {
		if d.VaccineCode == "je" {
			foundJE = true
		}
	}
	if !foundJE {
		t.Error("JE missing from the optional list")
	}
	for _, d := range res.NextDue {
		if d.VaccineCode == "je" {
			t.Error("optional JE leaked into next_due")
		}
	}
	if len(res.Overdue) != 1 || res.Overdue[0].VaccineCode != "hepb" {
		t.Errorf("overdue = %+v, want only HB-0", res.Overdue)
	}
}

// Recording a dose flips its status to given; an identical retry is a
// duplicate. An unmapped code is stored with off_schedule=true.
func TestRecordImmunizationFlipsStatusAndDedupes(t *testing.T) {
	birth := time.Date(2026, 11, 21, 12, 57, 0, 0, jakarta)
	st := newStoreForBirth(t, birth)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-IMM1")
	at := time.Date(2026, 11, 21, 14, 0, 0, 0, jakarta)

	asOf := time.Date(2026, 12, 18, 12, 0, 0, 0, jakarta)
	before, err := st.GetImmunizationStatus(ctx, "", "", asOf)
	if err != nil {
		t.Fatal(err)
	}
	if doseStatus(t, before, "hepb", 0).Status != "overdue" {
		t.Fatalf("HB-0 before recording is not overdue")
	}

	in := domain.ImmunizationInput{
		VaccineCode: "hepb", DoseNo: 0, Facility: "RS Bunda", BatchNo: "HB-01", Route: "Intramuskular",
		Provider: "Bidan Sari", Note: "lahir normal",
	}
	res, err := st.RecordImmunization(ctx, store.RecordOptions{
		Actor: a, OccurredAt: at, OccurredAtExplicit: true, Now: fixedNow,
	}, in)
	if err != nil {
		t.Fatalf("record immunization: %v", err)
	}
	if res.Duplicate {
		t.Fatal("first record flagged duplicate")
	}
	im := res.Event.Immunization
	if im == nil || im.VaccineCode != "hepb" || im.DoseNo != 0 || im.OffSchedule {
		t.Fatalf("immunization detail wrong: %+v", im)
	}
	if im.ScheduleID == nil || *im.ScheduleID != "kemenkes_2024_amended_2026" {
		t.Errorf("schedule_id = %v", im.ScheduleID)
	}
	if im.Facility == nil || *im.Facility != "RS Bunda" || im.BatchNo == nil || *im.BatchNo != "HB-01" {
		t.Errorf("facility/batch not stored: %+v", im)
	}
	if res.Event.Note == nil || *res.Event.Note != "lahir normal" {
		t.Errorf("note not stored: %v", res.Event.Note)
	}

	retry, err := st.RecordImmunization(ctx, store.RecordOptions{
		Actor: a, OccurredAt: at, OccurredAtExplicit: true, Now: fixedNow,
	}, in)
	if err != nil {
		t.Fatal(err)
	}
	if !retry.Duplicate || retry.Event.EventID != res.Event.EventID {
		t.Fatalf("retry created a second event: %s vs %s duplicate=%v",
			res.Event.EventID, retry.Event.EventID, retry.Duplicate)
	}

	after, err := st.GetImmunizationStatus(ctx, "", "", asOf)
	if err != nil {
		t.Fatal(err)
	}
	hb0 := doseStatus(t, after, "hepb", 0)
	if hb0.Status != "given" || hb0.Given == nil || hb0.Given.EventID != res.Event.EventID {
		t.Fatalf("HB-0 after recording = %+v", hb0)
	}
	if hb0.Given.Facility == nil || *hb0.Given.Facility != "RS Bunda" || len(hb0.Given.Doses) != 1 || hb0.Given.Doses[0] != 0 {
		t.Errorf("given info incomplete: %+v", hb0.Given)
	}
	if len(after.Overdue) != 0 {
		t.Errorf("HB-0 still in overdue list: %+v", after.Overdue)
	}

	// Off-schedule dose: an unknown vaccine code is stored, not rejected.
	offA := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-IMM2")
	off, err := st.RecordImmunization(ctx, store.RecordOptions{
		Actor: offA, OccurredAt: fixedNow.Add(-time.Hour), OccurredAtExplicit: true, Now: fixedNow,
	}, domain.ImmunizationInput{VaccineCode: "yellow_fever", DoseNo: 1})
	if err != nil {
		t.Fatalf("off-schedule record: %v", err)
	}
	if off.Event.Immunization == nil || !off.Event.Immunization.OffSchedule {
		t.Fatalf("unknown vaccine should be off_schedule: %+v", off.Event.Immunization)
	}
	// A known code with the wrong dose number is also off-schedule.
	off2, err := st.RecordImmunization(ctx, store.RecordOptions{
		Actor:      actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-IMM3"),
		OccurredAt: fixedNow.Add(-time.Hour), OccurredAtExplicit: true, Now: fixedNow,
	}, domain.ImmunizationInput{VaccineCode: "mr", DoseNo: 9})
	if err != nil {
		t.Fatal(err)
	}
	if !off2.Event.Immunization.OffSchedule {
		t.Error("mr dose 9 is not on the schedule and should be off_schedule")
	}

	// Invalid input is rejected by domain validation.
	if _, err := st.RecordImmunization(ctx, store.RecordOptions{
		Actor: offA, OccurredAt: fixedNow.Add(-time.Hour), OccurredAtExplicit: true, Now: fixedNow,
	}, domain.ImmunizationInput{VaccineCode: "", DoseNo: 0}); err == nil {
		t.Error("empty vaccine_code was accepted")
	}
	if _, err := st.RecordImmunization(ctx, store.RecordOptions{
		Actor: offA, OccurredAt: fixedNow.Add(-time.Hour), OccurredAtExplicit: true, Now: fixedNow,
	}, domain.ImmunizationInput{VaccineCode: "Hep B", DoseNo: 0}); err == nil {
		t.Error("non-slug vaccine_code was accepted")
	}
	if _, err := st.RecordImmunization(ctx, store.RecordOptions{
		Actor: offA, OccurredAt: fixedNow.Add(-time.Hour), OccurredAtExplicit: true, Now: fixedNow,
	}, domain.ImmunizationInput{VaccineCode: "hepb", DoseNo: -1}); err == nil {
		t.Error("negative dose_no was accepted")
	}
}

// A day containing an immunization event still summarizes correctly and lists
// the dose under immunizations.
func TestDailySummaryWithImmunization(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-SUMIMM")
	at := time.Date(2026, 11, 22, 9, 0, 0, 0, jakarta)
	if _, err := st.RecordImmunization(ctx, store.RecordOptions{
		Actor: a, OccurredAt: at, OccurredAtExplicit: true, Now: fixedNow,
	}, domain.ImmunizationInput{VaccineCode: "bcg", DoseNo: 1, Facility: "Puskesmas"}); err != nil {
		t.Fatalf("record: %v", err)
	}
	sum, err := st.DailySummary(ctx, "2026-11-22")
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if sum.EventCount != 1 || !sum.DataQuality.HasRecords {
		t.Errorf("event_count=%d has_records=%v", sum.EventCount, sum.DataQuality.HasRecords)
	}
	if sum.Immunizations.Count != 1 || len(sum.Immunizations.Items) != 1 {
		t.Fatalf("immunization summary = %+v", sum.Immunizations)
	}
	item := sum.Immunizations.Items[0]
	if item.VaccineCode != "bcg" || item.DoseNo != 1 || item.OffSchedule {
		t.Errorf("immunization item = %+v", item)
	}
	if len(sum.Timeline) != 1 || !strings.Contains(sum.Timeline[0].Summary, "bcg dose 1") {
		t.Errorf("timeline = %+v", sum.Timeline)
	}
	if sum.Feeding.Attempts != 0 || sum.Diaper.Total != 0 {
		t.Errorf("feeding/diaper totals changed: %+v %+v", sum.Feeding, sum.Diaper)
	}
}

// correct_event works for kind immunization (nested payload, note, reason,
// before/after JSON) and void still hides the event and un-marks the dose.
func TestCorrectAndVoidImmunization(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-CIMM1")
	at := time.Date(2026, 11, 22, 9, 0, 0, 0, jakarta)
	created, err := st.RecordImmunization(ctx, store.RecordOptions{
		Actor: a, OccurredAt: at, OccurredAtExplicit: true, Now: fixedNow,
	}, domain.ImmunizationInput{VaccineCode: "bcg", DoseNo: 1, Facility: "Puskesmas"})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Event.EventID

	corrector := actor(t, st, "628222@s.whatsapp.net", "120@g.us", "group", "MSG-CIMM2")
	fixed := domain.ImmunizationInput{
		VaccineCode: "bcg", DoseNo: 1, Facility: "Posyandu Melati", BatchNo: "BCG-77", Route: "Intrakutan", Site: "lengan kanan", Provider: "Bidan",
	}
	note := "salah tulis fasilitas"
	updated, err := st.CorrectEvent(ctx, store.RecordOptions{Actor: corrector, Now: fixedNow}, id,
		store.Correction{Immunization: &fixed, Note: &note, Reason: "puskesmas sebenarnya posyandu"})
	if err != nil {
		t.Fatalf("correct: %v", err)
	}
	if updated.Event.Revision != 2 {
		t.Fatalf("revision = %d, want 2", updated.Event.Revision)
	}
	im := updated.Event.Immunization
	if im == nil || im.Facility == nil || *im.Facility != "Posyandu Melati" || im.BatchNo == nil || *im.BatchNo != "BCG-77" {
		t.Fatalf("immunization not corrected: %+v", im)
	}
	if updated.Event.Note == nil || *updated.Event.Note != note {
		t.Errorf("note not corrected: %v", updated.Event.Note)
	}
	revs, err := st.Revisions(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) != 1 || revs[0].ChangedByName != "Parent Two" || !strings.Contains(string(revs[0].Before), "Puskesmas") ||
		!strings.Contains(string(revs[0].After), "Posyandu Melati") {
		t.Fatalf("revision history wrong: %+v", revs)
	}
	audit, err := st.AuditTrail(ctx, "event", id)
	if err != nil {
		t.Fatal(err)
	}
	if len(audit) != 2 {
		t.Fatalf("audit rows = %d, want 2", len(audit))
	}

	// Void still works and the dose is no longer reported as given.
	asOf := time.Date(2026, 11, 22, 12, 0, 0, 0, jakarta)
	if _, err := st.CorrectEvent(ctx, store.RecordOptions{Actor: a, Now: fixedNow}, id,
		store.Correction{Void: true, Reason: "salah bayi"}); err != nil {
		t.Fatalf("void: %v", err)
	}
	ev, err := st.GetEvent(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Status != "void" || ev.Immunization == nil {
		t.Errorf("voided event = %+v", ev)
	}
	active, total, err := st.QueryEvents(ctx, store.QueryFilter{
		From: fixedNow.Add(-24 * time.Hour), To: fixedNow.Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if total != 0 || len(active) != 0 {
		t.Errorf("voided event still active: total=%d", total)
	}
	res, err := st.GetImmunizationStatus(ctx, "", "", asOf)
	if err != nil {
		t.Fatal(err)
	}
	if d := doseStatus(t, res, "bcg", 1); d.Status == "given" || d.Given != nil {
		t.Errorf("voided dose still reported as given: %+v", d)
	}
}

// A late dose inside the official catch-up window gets a hint with the last
// dose + minimum interval and the continue-not-restart principle; a dose past
// the catch-up maximum age is missed with no invented hint.
func TestCatchUpComputedForOverdueDose(t *testing.T) {
	birth := time.Date(2026, 8, 1, 8, 0, 0, 0, jakarta)
	st := newStoreForBirth(t, birth)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-CU1")
	givenAt := time.Date(2026, 10, 30, 9, 0, 0, 0, jakarta)
	if _, err := st.RecordImmunization(ctx, store.RecordOptions{
		Actor: a, OccurredAt: givenAt, OccurredAtExplicit: true, Now: fixedNow,
	}, domain.ImmunizationInput{VaccineCode: "bopv", DoseNo: 1}); err != nil {
		t.Fatalf("record bopv1: %v", err)
	}
	res, err := st.GetImmunizationStatus(ctx, "", "", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	b2 := doseStatus(t, res, "bopv", 2)
	if b2.DueDate != "2026-10-01" || b2.WindowEnd != "2026-11-01" || b2.Status != "overdue" {
		t.Fatalf("bOPV2 = %+v, want due 2026-10-01 window 2026-11-01 overdue", b2)
	}
	if b2.CatchUp == nil || !b2.CatchUp.Available || !b2.CatchUp.ContinueNotRestart {
		t.Fatalf("bOPV2 catch-up = %+v", b2.CatchUp)
	}
	if b2.CatchUp.MinIntervalDays == nil || *b2.CatchUp.MinIntervalDays != 28 {
		t.Errorf("min_interval_days = %v, want 28", b2.CatchUp.MinIntervalDays)
	}
	if b2.CatchUp.Basis == "" || !strings.Contains(b2.CatchUp.Basis, "section 7") {
		t.Errorf("basis = %q", b2.CatchUp.Basis)
	}
	// Last bOPV was 2026-10-30; +28 days = 2026-11-27, after today (11-22).
	if b2.CatchUp.EarliestNextDate != "2026-11-27" {
		t.Errorf("earliest_next_date = %s, want 2026-11-27", b2.CatchUp.EarliestNextDate)
	}

	// A child past the BCG catch-up ceiling (11 months) is missed, with no
	// catch-up hint at all.
	oldBirth := time.Date(2025, 1, 1, 8, 0, 0, 0, jakarta)
	old := newStoreForBirth(t, oldBirth)
	oldRes, err := old.GetImmunizationStatus(ctx, "", "", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	bcg := doseStatus(t, oldRes, "bcg", 1)
	if bcg.Status != "missed" || bcg.CatchUp != nil {
		t.Errorf("BCG past max age = %+v", bcg)
	}
	rv3 := doseStatus(t, oldRes, "rv", 3)
	if rv3.Status != "missed" || rv3.CatchUp != nil {
		t.Errorf("RV3 past 212 days = %+v", rv3)
	}
}

// The IDAI schedule is available as a separate schedule with optional vaccines.
func TestIDAIComparisonSchedule(t *testing.T) {
	birth := time.Date(2026, 11, 21, 12, 57, 0, 0, jakarta)
	st := newStoreForBirth(t, birth)
	res, err := st.GetImmunizationStatus(context.Background(), "idai_2027", "", time.Date(2026, 12, 18, 12, 0, 0, 0, jakarta))
	if err != nil {
		t.Fatal(err)
	}
	if res.Schedule.ID != "idai_2027" || res.Schedule.Source.Title == "" || res.Schedule.Source.URL == "" {
		t.Errorf("schedule metadata = %+v", res.Schedule)
	}
	if len(res.Optional) != 11 {
		t.Errorf("optional doses = %d, want 11", len(res.Optional))
	}
	// IDAI PCV booster is at 12-15 months; MR dose 2 at 15-18.
	if d := doseStatus(t, res, "pcv", 4); d.DueDate != "2027-11-21" || d.WindowEnd != "2028-02-21" {
		t.Errorf("IDAI PCV4 = %s..%s, want 2027-11-21..2028-02-21", d.DueDate, d.WindowEnd)
	}
	if d := doseStatus(t, res, "mr", 2); d.DueDate != "2028-02-21" || d.WindowEnd != "2028-05-21" {
		t.Errorf("IDAI MR2 = %s..%s, want 2028-02-21..2028-05-21", d.DueDate, d.WindowEnd)
	}
	if _, err := st.GetImmunizationStatus(context.Background(), "nope", "", fixedNow); err == nil {
		t.Error("unknown schedule should be an error")
	}
}
