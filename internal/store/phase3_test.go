package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/domain"
	"github.com/afdalwahyu/newborn-tracker/internal/store"
)

// TestSeedPhase3ReferenceData pins the transcription: row counts, age bands,
// traceability, source hashes and the absence of diagnostic label words.
func TestSeedPhase3ReferenceData(t *testing.T) {
	st := newStore(t)
	db := st.DB()

	for _, tc := range []struct {
		query string
		want  int
	}{
		{`SELECT COUNT(*) FROM ref_milestone`, 159 + 138},
		{`SELECT COUNT(*) FROM ref_milestone WHERE source_set = 'cdc2022'`, 159},
		{`SELECT COUNT(*) FROM ref_milestone WHERE source_set = 'kpsp'`, 138},
		{`SELECT COUNT(DISTINCT age_months) FROM ref_milestone WHERE source_set = 'cdc2022'`, 12},
		{`SELECT COUNT(DISTINCT age_months) FROM ref_milestone WHERE source_set = 'kpsp'`, 14},
		{`SELECT COUNT(*) FROM ref_milestone WHERE source_set = 'kpsp' AND age_months = 42`, 9},
		{`SELECT COUNT(*) FROM ref_milestone WHERE source_set = 'kpsp' AND age_months = 48`, 9},
		{`SELECT COUNT(*) FROM ref_milestone WHERE source_set = 'kpsp' AND age_months NOT IN (42, 48)`, 120},
		{`SELECT SUM(is_screening) FROM ref_milestone`, 0},
		{`SELECT COUNT(*) FROM ref_milestone WHERE source_set = 'cdc2022' AND (text_id IS NULL OR TRIM(text_id) = '')`, 0},
		{`SELECT COUNT(*) FROM ref_milestone WHERE source_set = 'kpsp' AND text_id IS NOT NULL`, 0},
		{`SELECT COUNT(*) FROM ref_checkup`, 96},
		{`SELECT COUNT(*) FROM ref_checkup WHERE source_set = 'bright_futures_2025' AND kind = 'visit'`, 15},
		{`SELECT COUNT(*) FROM ref_checkup WHERE source_set = 'buku_kia_2024' AND kind = 'visit'`, 3},
		{`SELECT COUNT(*) FROM ref_checkup WHERE kind = 'screening'`, 15},
		{`SELECT COUNT(*) FROM ref_checkup WHERE kind = 'supplement'`, 3},
		{`SELECT COUNT(*) FROM ref_checkup WHERE kind = 'weigh'`, 60},
		{`SELECT COUNT(*) FROM ref_checkup WHERE code = 'bf_3_5d' AND age_min_hours = 72 AND age_max_hours = 120`, 1},
		{`SELECT COUNT(*) FROM ref_checkup WHERE code LIKE 'kemenkes_kpsp_%' AND ref_source_id <> 'S_KPSP'`, 0},
		{`SELECT COUNT(*) FROM ref_guidance`, 13},
		{`SELECT COUNT(DISTINCT topic) FROM ref_guidance`, 5},
		{`SELECT COUNT(*) FROM ref_source`, 18},
		{`SELECT COUNT(*) FROM ref_milestone WHERE TRIM(source_ref) = ''`, 0},
		{`SELECT COUNT(*) FROM ref_checkup WHERE TRIM(source_ref) = ''`, 0},
		{`SELECT COUNT(*) FROM ref_guidance WHERE TRIM(source_ref) = ''`, 0},
		{`SELECT COUNT(*) FROM ref_milestone r LEFT JOIN ref_source s ON s.id = r.ref_source_id WHERE s.id IS NULL`, 0},
		{`SELECT COUNT(*) FROM ref_checkup r LEFT JOIN ref_source s ON s.id = r.ref_source_id WHERE s.id IS NULL`, 0},
		{`SELECT COUNT(*) FROM ref_guidance g LEFT JOIN ref_source s ON s.id = g.ref_source_id WHERE s.id IS NULL`, 0},
		{`SELECT COUNT(*) FROM ref_source WHERE id <> 'S_CDC' AND id <> 'S_KPSP' AND sha256 IS NOT NULL`, 0},
		{`SELECT COUNT(*) FROM ref_source WHERE id IN ('S_CDC','S_KPSP','S_BF2025','S_KIA2024','S_WHO_IYCF','S_AAP_SLEEP','S_AAP_ORAL','S_AAP_BF','S_IDAI_VITD','S_IDAI_IRON','S_WHO_GROWTH') AND (TRIM(title) = '' OR TRIM(url) = '' OR TRIM(retrieved_at) = '')`, 0},
	} {
		if got := countRows(t, db, tc.query); got != tc.want {
			t.Errorf("%s = %d, want %d", tc.query, got, tc.want)
		}
	}

	for _, sc := range []struct{ id, sha string }{
		{"S_CDC", "bf617448653f24b2b96a2762721c5c0719ecc36958778a61efb682459ff94652"},
		{"S_KPSP", "00af4f0e085132b0fde36409e07121821b0891a990f8c2d9ad82aa1b9792ccaf"},
	} {
		var sha string
		if err := db.QueryRow(`SELECT sha256 FROM ref_source WHERE id = ?`, sc.id).Scan(&sha); err != nil {
			t.Fatalf("source %s: %v", sc.id, err)
		}
		if sha != sc.sha {
			t.Errorf("%s sha256 = %s, want %s", sc.id, sha, sc.sha)
		}
	}

	// No diagnostic label words in any reference text.
	words := []string{"delay", "terlambat", "keterlambatan", "stunted", "retardasi", "gangguan"}
	check := func(name, query string) {
		rows, err := db.Query(query)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		defer rows.Close()
		for rows.Next() {
			var key, text string
			if err := rows.Scan(&key, &text); err != nil {
				t.Fatalf("%s scan: %v", name, err)
			}
			lower := strings.ToLower(text)
			for _, w := range words {
				if strings.Contains(lower, w) {
					t.Errorf("%s %s contains diagnostic word %q: %s", name, key, w, text)
				}
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	check("ref_milestone", `SELECT code, COALESCE(text_orig,'')||' '||COALESCE(text_id,'')||' '||domain||' '||COALESCE(notes,'') FROM ref_milestone`)
	check("ref_checkup", `SELECT code, COALESCE(title,'')||' '||COALESCE(title_en,'')||' '||COALESCE(what_en,'')||' '||COALESCE(what_id,'')||' '||COALESCE(why_en,'')||' '||COALESCE(why_id,'')||' '||COALESCE(notes,'') FROM ref_checkup`)
	check("ref_guidance", `SELECT CAST(id AS TEXT), COALESCE(text_id,'')||' '||COALESCE(text_en,'')||' '||COALESCE(conflict_note,'') FROM ref_guidance`)
}

func TestRecordMilestoneStatusAndCorrection(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-MS1")
	at := time.Date(2026, 11, 21, 9, 0, 0, 0, jakarta)
	in := domain.MilestoneInput{
		MilestoneCode: "cdc:02m:01",
		AchievedAt:    &at,
		ObservedBy:    "clinician",
		Note:          "terlihat saat kontrol",
	}
	res, err := st.RecordMilestone(ctx, store.RecordOptions{Actor: a, Now: fixedNow}, in)
	if err != nil {
		t.Fatalf("record milestone: %v", err)
	}
	ev := res.Event
	if ev.Kind != "milestone" || ev.Milestone == nil || ev.Milestone.MilestoneCode != "cdc:02m:01" ||
		ev.Milestone.ObservedBy != "clinician" || ev.Milestone.AchievedAt == nil || *ev.Milestone.AchievedAt != "2026-11-21" {
		t.Fatalf("milestone event wrong: %+v", ev)
	}
	if ev.Note == nil || *ev.Note != "terlihat saat kontrol" {
		t.Fatalf("note not stored: %+v", ev.Note)
	}

	// Identical retry is a duplicate, not a conflict.
	dup, err := st.RecordMilestone(ctx, store.RecordOptions{Actor: a, Now: fixedNow}, in)
	if err != nil {
		t.Fatalf("duplicate retry: %v", err)
	}
	if !dup.Duplicate || dup.Event.EventID != ev.EventID {
		t.Fatalf("duplicate retry created a second row: %+v", dup)
	}

	// A second message for the same code conflicts and points at the event.
	a2 := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-MS2")
	if _, err := st.RecordMilestone(ctx, store.RecordOptions{Actor: a2, Now: fixedNow}, in); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second milestone for same code error = %v, want ErrConflict", err)
	}

	// achieved_at bounds.
	beforeBirth := time.Date(2026, 11, 17, 0, 0, 0, 0, jakarta)
	future := time.Date(2026, 12, 1, 0, 0, 0, 0, jakarta)
	for _, tc := range []struct {
		name string
		at   *time.Time
	}{
		{"before birth", &beforeBirth},
		{"future", &future},
	} {
		_, err := st.RecordMilestone(ctx, store.RecordOptions{Actor: a2, Now: fixedNow},
			domain.MilestoneInput{MilestoneCode: "cdc:04m:01", AchievedAt: tc.at})
		ve, ok := domain.AsValidationError(err)
		if !ok || ve.Field != "achieved_at" || ve.Code != "out_of_range" {
			t.Errorf("%s: error = %v, want achieved_at out_of_range", tc.name, err)
		}
	}
	_, err = st.RecordMilestone(ctx, store.RecordOptions{Actor: a2, Now: fixedNow},
		domain.MilestoneInput{MilestoneCode: "cdc:99m:99"})
	if ve, ok := domain.AsValidationError(err); !ok || ve.Field != "milestone_code" {
		t.Errorf("unknown code error = %v, want milestone_code validation error", err)
	}

	// Audit row exists under record_milestone.
	if n := countRows(t, st.DB(), `SELECT COUNT(*) FROM audit_log WHERE action = 'record_milestone' AND entity_id = '`+ev.EventID+`'`); n != 1 {
		t.Errorf("record_milestone audit rows = %d, want 1", n)
	}

	// Correction path keeps history and changes observed_by/note/achieved_at.
	corrNote := "dikoreksi"
	corr, err := st.CorrectEvent(ctx, store.RecordOptions{Actor: a2, Now: fixedNow}, ev.EventID, store.Correction{
		Milestone: &domain.MilestoneInput{MilestoneCode: "cdc:02m:01", ObservedBy: "parent", Note: corrNote},
		Note:      &corrNote,
		Reason:    "pengamat sebenarnya orang tua",
	})
	if err != nil {
		t.Fatalf("correct milestone: %v", err)
	}
	if corr.Event.Revision != 2 || corr.Event.Milestone.ObservedBy != "parent" || corr.Event.Milestone.AchievedAt != nil {
		t.Fatalf("corrected milestone wrong: %+v", corr.Event.Milestone)
	}
	if corr.Event.Note == nil || *corr.Event.Note != "dikoreksi" {
		t.Fatalf("corrected note wrong: %+v", corr.Event.Note)
	}
	var detailNote string
	if err := st.DB().QueryRow(`SELECT COALESCE(note, '') FROM milestone WHERE event_id = ?`, corr.Event.EventID).Scan(&detailNote); err != nil {
		t.Fatalf("read milestone detail note: %v", err)
	}
	if detailNote != "dikoreksi" {
		t.Fatalf("milestone detail note = %q, want dikoreksi", detailNote)
	}

	// Status marks the item observed with the corrected observer. The active
	// pack in this database is indonesia_default (kpsp only), so the CDC item
	// is visible through the explicit source filter or pack=all.
	asOf := time.Date(2027, 2, 18, 0, 0, 0, 0, jakarta)
	status, err := st.GetMilestoneStatus(ctx, asOf, "cdc2022", "", true)
	if err != nil {
		t.Fatalf("milestone status: %v", err)
	}
	found := false
	for _, it := range status.Items {
		if it.Code == "cdc:02m:01" {
			found = true
			if it.Status != "observed" || it.Observed == nil || it.Observed.ObservedBy != "parent" {
				t.Fatalf("observed item wrong: %+v", it)
			}
		}
	}
	if !found {
		t.Fatal("cdc:02m:01 missing from status")
	}
	if len(status.Sources) == 0 || status.Sources[0].Title == "" {
		t.Fatalf("sources not joined: %+v", status.Sources)
	}

	// Default (active pack) returns only kpsp rows: no CDC items, no observation.
	def, err := st.GetMilestoneStatus(ctx, asOf, "", "", true)
	if err != nil {
		t.Fatalf("default milestone status: %v", err)
	}
	if def.Counts["observed"] != 0 {
		t.Fatalf("default pack picked up CDC observation: %+v", def.Counts)
	}
	for _, it := range def.Items {
		if it.SourceSet != "kpsp" {
			t.Fatalf("default pack leaked %s", it.SourceSet)
		}
	}
	if len(def.Sources) != 1 || def.Sources[0].ID != "S_KPSP" {
		t.Fatalf("default pack sources = %+v, want only S_KPSP", def.Sources)
	}

	// pack=all merges both seeded source sets and sees the CDC observation.
	all, err := st.GetMilestoneStatus(ctx, asOf, "", "all", true)
	if err != nil {
		t.Fatalf("all-pack milestone status: %v", err)
	}
	if all.Counts["observed"] != 1 {
		t.Fatalf("pack=all observed = %d, want 1", all.Counts["observed"])
	}
	sets := map[string]bool{}
	for _, it := range all.Items {
		sets[it.SourceSet] = true
	}
	if !sets["cdc2022"] || !sets["kpsp"] {
		t.Fatalf("pack=all source sets = %v, want cdc2022 and kpsp", sets)
	}

	// Source filter: kpsp only.
	kpsp, err := st.GetMilestoneStatus(ctx, asOf, "kpsp", "", true)
	if err != nil {
		t.Fatalf("kpsp status: %v", err)
	}
	if kpsp.Counts["observed"] != 0 {
		t.Fatalf("kpsp status picked up CDC observation: %+v", kpsp.Counts)
	}
	for _, it := range kpsp.Items {
		if it.SourceSet != "kpsp" {
			t.Fatalf("kpsp filter leaked %s", it.SourceSet)
		}
	}

	// The cdc alias maps to cdc2022.
	alias, err := st.GetMilestoneStatus(ctx, asOf, "cdc", "", true)
	if err != nil {
		t.Fatalf("cdc alias status: %v", err)
	}
	if len(alias.Items) == 0 {
		t.Fatal("cdc alias returned no items")
	}
	for _, it := range alias.Items {
		if it.SourceSet != "cdc2022" {
			t.Fatalf("cdc alias leaked %s", it.SourceSet)
		}
	}
}

func TestRecordCheckupStatusEvidenceAndWeigh(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-CHK1")

	// Baby Alta born 2026-11-18 21:40 WIB. KN1 window is 6-48 h later.
	immAt := time.Date(2026, 11, 19, 9, 0, 0, 0, jakarta)
	if _, err := st.RecordImmunization(ctx, store.RecordOptions{Actor: a, OccurredAt: immAt, OccurredAtExplicit: true, Now: fixedNow},
		domain.ImmunizationInput{VaccineCode: "hepb", DoseNo: 0}); err != nil {
		t.Fatalf("record immunization: %v", err)
	}

	// Inside KN1's window: still window_open, with the immunization as evidence.
	asOf := time.Date(2026, 11, 19, 12, 0, 0, 0, jakarta)
	// Default (active pack indonesia_default) returns buku_kia_2024 only: 21
	// non-weigh rows and no Bright Futures rows.
	res, err := st.GetCheckupStatus(ctx, asOf, "", "", false)
	if err != nil {
		t.Fatalf("checkup status: %v", err)
	}
	if len(res.Checkups) != 21 {
		t.Errorf("default checkups = %d, want 21 (buku_kia_2024, weigh excluded)", len(res.Checkups))
	}
	foundKN1 := false
	for _, c := range res.Checkups {
		if c.SourceSet != "buku_kia_2024" {
			t.Errorf("default pack leaked %s (%s)", c.SourceSet, c.Code)
		}
		if c.Code == "kemenkes_kn1" {
			foundKN1 = true
			if c.Status != "window_open" {
				t.Errorf("KN1 inside window = %s, want window_open", c.Status)
			}
			if len(c.Evidence) != 1 || c.Evidence[0].Kind != "immunization" {
				t.Errorf("KN1 evidence = %+v, want the hepb immunization", c.Evidence)
			}
			if c.Recorded != nil {
				t.Errorf("KN1 reported recorded without a checkup event: %+v", c.Recorded)
			}
		}
		if c.Source.Title == "" || c.SourceRef == "" {
			t.Errorf("%s missing source line", c.Code)
		}
	}
	if !foundKN1 {
		t.Fatal("kemenkes_kn1 missing from default checkups")
	}

	// pack=all merges both seeded source sets: 36 non-weigh rows.
	allRes, err := st.GetCheckupStatus(ctx, asOf, "", "all", false)
	if err != nil {
		t.Fatalf("all-pack checkup status: %v", err)
	}
	if len(allRes.Checkups) != 36 {
		t.Errorf("pack=all checkups = %d, want 36 (weigh excluded)", len(allRes.Checkups))
	}
	bfNewborn, bf35, bfRows := false, false, 0
	for _, c := range allRes.Checkups {
		if c.SourceSet == "bright_futures_2025" {
			bfRows++
		}
		if c.Code == "bf_newborn" && c.WindowSource == "tracker_convention" {
			bfNewborn = true
		}
		if c.Code == "bf_3_5d" && c.WindowSource == "tracker_convention" {
			bf35 = true
		}
	}
	if !bfNewborn || !bf35 || bfRows != 15 {
		t.Fatalf("pack=all missing Bright Futures rows: bfNewborn=%v bf35=%v rows=%d", bfNewborn, bf35, bfRows)
	}

	// Explicit source filter selects one source_set.
	bfOnly, err := st.GetCheckupStatus(ctx, asOf, "bright_futures_2025", "", false)
	if err != nil {
		t.Fatalf("bright_futures_2025 status: %v", err)
	}
	if len(bfOnly.Checkups) != 15 {
		t.Errorf("source=bright_futures_2025 rows = %d, want 15", len(bfOnly.Checkups))
	}
	for _, c := range bfOnly.Checkups {
		if c.SourceSet != "bright_futures_2025" {
			t.Fatalf("source filter leaked %s", c.SourceSet)
		}
	}

	// After the window closes with no record: not_recorded, never done.
	closed, err := st.GetCheckupStatus(ctx, fixedNow, "", "", false)
	if err != nil {
		t.Fatalf("closed status: %v", err)
	}
	for _, c := range closed.Checkups {
		if c.Code == "kemenkes_kn1" {
			if c.Status != "not_recorded" {
				t.Fatalf("KN1 after window close = %s, want not_recorded", c.Status)
			}
		}
	}

	// include_weigh with pack=all returns all 96 rows; the default pack returns
	// the 81 Buku KIA rows (21 non-weigh + 60 monthly weighing).
	weigh, err := st.GetCheckupStatus(ctx, asOf, "", "all", true)
	if err != nil {
		t.Fatalf("include weigh: %v", err)
	}
	if len(weigh.Checkups) != 96 {
		t.Errorf("pack=all checkups with weigh = %d, want 96", len(weigh.Checkups))
	}
	weighDefault, err := st.GetCheckupStatus(ctx, asOf, "", "", true)
	if err != nil {
		t.Fatalf("default include weigh: %v", err)
	}
	if len(weighDefault.Checkups) != 81 {
		t.Errorf("default checkups with weigh = %d, want 81", len(weighDefault.Checkups))
	}

	// Recording KN1 makes it done; identical retry is a duplicate.
	chkAt := time.Date(2026, 11, 19, 10, 0, 0, 0, jakarta)
	cres, err := st.RecordCheckup(ctx, store.RecordOptions{Actor: a, OccurredAt: chkAt, OccurredAtExplicit: true, Now: fixedNow},
		domain.CheckupInput{CheckupCode: "kemenkes_kn1", Facility: "Puskesmas"})
	if err != nil {
		t.Fatalf("record checkup: %v", err)
	}
	if cres.Event.Kind != "checkup" || cres.Event.Checkup == nil || cres.Event.Checkup.CheckupCode != "kemenkes_kn1" ||
		cres.Event.Checkup.Facility == nil || *cres.Event.Checkup.Facility != "Puskesmas" {
		t.Fatalf("checkup event wrong: %+v", cres.Event)
	}
	dup, err := st.RecordCheckup(ctx, store.RecordOptions{Actor: a, OccurredAt: chkAt, OccurredAtExplicit: true, Now: fixedNow},
		domain.CheckupInput{CheckupCode: "kemenkes_kn1", Facility: "Puskesmas"})
	if err != nil || !dup.Duplicate || dup.Event.EventID != cres.Event.EventID {
		t.Fatalf("checkup duplicate retry: %+v err=%v", dup, err)
	}
	a2 := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-CHK2")
	if _, err := st.RecordCheckup(ctx, store.RecordOptions{Actor: a2, OccurredAt: chkAt, OccurredAtExplicit: true, Now: fixedNow},
		domain.CheckupInput{CheckupCode: "kemenkes_kn1"}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second checkup for same code error = %v, want ErrConflict", err)
	}

	done, err := st.GetCheckupStatus(ctx, asOf, "", "", false)
	if err != nil {
		t.Fatalf("done status: %v", err)
	}
	for _, c := range done.Checkups {
		if c.Code == "kemenkes_kn1" {
			if c.Status != "done" || c.Recorded == nil || c.Recorded.EventID != cres.Event.EventID {
				t.Fatalf("KN1 after record = %+v, want done", c)
			}
			if len(c.Evidence) != 1 {
				t.Errorf("evidence should still be reported separately: %+v", c.Evidence)
			}
		}
	}
	if n := countRows(t, st.DB(), `SELECT COUNT(*) FROM audit_log WHERE action = 'record_checkup'`); n != 1 {
		t.Errorf("record_checkup audit rows = %d, want 1", n)
	}

	// Correction updates facility/note and keeps history.
	corrected, err := st.CorrectEvent(ctx, store.RecordOptions{Actor: a2, Now: fixedNow}, cres.Event.EventID, store.Correction{
		Checkup: &domain.CheckupInput{CheckupCode: "kemenkes_kn1", Facility: "Klinik", Note: "koreksi"},
		Reason:  "salah fasilitas",
	})
	if err != nil {
		t.Fatalf("correct checkup: %v", err)
	}
	if corrected.Event.Revision != 2 || corrected.Event.Checkup.Facility == nil || *corrected.Event.Checkup.Facility != "Klinik" {
		t.Fatalf("corrected checkup wrong: %+v", corrected.Event.Checkup)
	}
}

// The daily summary/timeline includes milestone and checkup events without
// counting them as feeding, diaper or immunisation.
func TestSummaryTreatsMilestoneAndCheckupAsNeither(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-SUM1")
	if _, err := st.RecordMilestone(ctx, store.RecordOptions{Actor: a, Now: fixedNow},
		domain.MilestoneInput{MilestoneCode: "cdc:02m:01"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordCheckup(ctx, store.RecordOptions{Actor: a, OccurredAt: fixedNow.Add(-time.Hour), OccurredAtExplicit: true, Now: fixedNow},
		domain.CheckupInput{CheckupCode: "kemenkes_kn1"}); err != nil {
		t.Fatal(err)
	}
	sum, err := st.DailySummary(ctx, "2026-11-22")
	if err != nil {
		t.Fatal(err)
	}
	if sum.EventCount != 2 || len(sum.Timeline) != 2 {
		t.Fatalf("event_count=%d timeline=%d, want 2/2", sum.EventCount, len(sum.Timeline))
	}
	if sum.Feeding.Attempts != 0 || sum.Diaper.Total != 0 || sum.Immunizations.Count != 0 {
		t.Fatalf("milestone/checkup leaked into counters: feeding=%d diaper=%d imm=%d",
			sum.Feeding.Attempts, sum.Diaper.Total, sum.Immunizations.Count)
	}
	if !strings.Contains(sum.Timeline[0].Summary, "checkup") && !strings.Contains(sum.Timeline[1].Summary, "checkup") {
		t.Fatalf("timeline has no checkup line: %+v", sum.Timeline)
	}
	if !strings.Contains(sum.Timeline[0].Summary, "milestone") && !strings.Contains(sum.Timeline[1].Summary, "milestone") {
		t.Fatalf("timeline has no milestone line: %+v", sum.Timeline)
	}
}

func TestGetGuidanceAgeSelectionAndSources(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()

	res0, err := st.GetGuidance(ctx, time.Date(2026, 11, 18, 12, 0, 0, 0, jakarta), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if res0.AgeMonths != 0 {
		t.Fatalf("age_months at birth = %d, want 0", res0.AgeMonths)
	}
	topics0 := map[string]int{}
	for _, g := range res0.Topics {
		topics0[g.Topic] = len(g.Cards)
	}
	if topics0["feeding"] != 1 || topics0["sleep"] != 2 || topics0["oral"] != 1 || topics0["vitamin_d"] != 1 {
		t.Fatalf("topics at birth = %+v", topics0)
	}
	if topics0["iron"] != 0 {
		t.Fatalf("iron card matched at birth: %+v", topics0)
	}
	for _, c := range res0.Cards {
		if c.Source.Title == "" || c.Source.URL == "" || c.SourceRef == "" {
			t.Errorf("card %d missing source: %+v", c.ID, c.Source)
		}
	}

	// At 6 months: feeding switches to the complementary-food card, iron starts,
	// two oral cards match.
	res6, err := st.GetGuidance(ctx, time.Date(2027, 5, 18, 12, 0, 0, 0, jakarta), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if res6.AgeMonths != 6 {
		t.Fatalf("age_months = %d, want 6", res6.AgeMonths)
	}
	topics6 := map[string]int{}
	var ironConflict, feedingID2 bool
	for _, g := range res6.Topics {
		topics6[g.Topic] = len(g.Cards)
		for _, c := range g.Cards {
			if c.Topic == "iron" && c.ConflictNote != nil && *c.ConflictNote != "" {
				ironConflict = true
			}
			if c.Topic == "feeding" && strings.Contains(c.TextID, "makanan") {
				feedingID2 = true
			}
		}
	}
	if topics6["feeding"] != 1 || topics6["iron"] != 2 || topics6["oral"] != 2 {
		t.Fatalf("topics at 6 months = %+v", topics6)
	}
	if !ironConflict || !feedingID2 {
		t.Fatalf("expected iron conflict note and complementary feeding card: conflict=%v feeding=%v", ironConflict, feedingID2)
	}

	// Vitamin D switches from the [0,13) card to the [13,60) card at 12/13 months.
	vdCounts := func(at time.Time) (low, high int) {
		res, err := st.GetGuidance(ctx, at, "", "")
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range res.Cards {
			if c.Topic != "vitamin_d" {
				continue
			}
			switch {
			case c.AgeMinMonths == 0 && c.AgeMaxMonths != nil && *c.AgeMaxMonths == 13:
				low++
			case c.AgeMinMonths == 13 && c.AgeMaxMonths != nil && *c.AgeMaxMonths == 60:
				high++
			}
		}
		return low, high
	}
	if low, high := vdCounts(time.Date(2027, 11, 18, 12, 0, 0, 0, jakarta)); low != 1 || high != 0 {
		t.Errorf("vitamin D at 12 months: [0,13)=%d [13,60)=%d, want 1/0", low, high)
	}
	if low, high := vdCounts(time.Date(2027, 12, 18, 12, 0, 0, 0, jakarta)); low != 0 || high != 1 {
		t.Errorf("vitamin D at 13 months: [0,13)=%d [13,60)=%d, want 0/1", low, high)
	}
}

// correct_event validates codes, once-per-child uniqueness and the birth bound
// for all event kinds.
func TestCorrectEventValidation(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-CV1")
	a2 := actor(t, st, "628222@s.whatsapp.net", "120@g.us", "group", "MSG-CV2")
	at := time.Date(2026, 11, 21, 9, 0, 0, 0, jakarta)

	ev1, err := st.RecordMilestone(ctx, store.RecordOptions{Actor: a, Now: fixedNow},
		domain.MilestoneInput{MilestoneCode: "cdc:02m:01", AchievedAt: &at})
	if err != nil {
		t.Fatalf("record milestone 1: %v", err)
	}
	ev2, err := st.RecordMilestone(ctx, store.RecordOptions{Actor: a2, Now: fixedNow},
		domain.MilestoneInput{MilestoneCode: "cdc:04m:01"})
	if err != nil {
		t.Fatalf("record milestone 2: %v", err)
	}

	// Unknown milestone_code on correction is a validation error, not an FK failure.
	_, err = st.CorrectEvent(ctx, store.RecordOptions{Actor: a, Now: fixedNow}, ev1.Event.EventID, store.Correction{
		Milestone: &domain.MilestoneInput{MilestoneCode: "cdc:99m:99"},
		Reason:    "kode salah",
	})
	if ve, ok := domain.AsValidationError(err); !ok || ve.Field != "milestone_code" || ve.Code != "not_found" {
		t.Errorf("unknown milestone_code correction error = %v, want milestone_code/not_found", err)
	}

	// Changing to a code another active event already holds conflicts and names it.
	_, err = st.CorrectEvent(ctx, store.RecordOptions{Actor: a, Now: fixedNow}, ev1.Event.EventID, store.Correction{
		Milestone: &domain.MilestoneInput{MilestoneCode: "cdc:04m:01"},
		Reason:    "pindah kode",
	})
	if !errors.Is(err, store.ErrConflict) || !strings.Contains(err.Error(), ev2.Event.EventID) {
		t.Errorf("duplicate milestone_code correction error = %v, want ErrConflict naming %s", err, ev2.Event.EventID)
	}

	// Corrections cannot move occurred_at before birth for any kind.
	beforeBirth := time.Date(2026, 11, 17, 12, 0, 0, 0, jakarta)
	_, err = st.CorrectEvent(ctx, store.RecordOptions{Actor: a, Now: fixedNow}, ev1.Event.EventID, store.Correction{
		OccurredAt: &beforeBirth,
		Reason:     "salah tanggal",
	})
	if ve, ok := domain.AsValidationError(err); !ok || ve.Field != "occurred_at" || ve.Code != "out_of_range" {
		t.Errorf("before-birth occurred_at correction error = %v, want occurred_at/out_of_range", err)
	}

	c1, err := st.RecordCheckup(ctx, store.RecordOptions{Actor: a, OccurredAt: at, OccurredAtExplicit: true, Now: fixedNow},
		domain.CheckupInput{CheckupCode: "kemenkes_kn1"})
	if err != nil {
		t.Fatalf("record checkup 1: %v", err)
	}
	c2, err := st.RecordCheckup(ctx, store.RecordOptions{Actor: a2, OccurredAt: at, OccurredAtExplicit: true, Now: fixedNow},
		domain.CheckupInput{CheckupCode: "kemenkes_kn2"})
	if err != nil {
		t.Fatalf("record checkup 2: %v", err)
	}
	if _, err := st.CorrectEvent(ctx, store.RecordOptions{Actor: a, Now: fixedNow}, c1.Event.EventID, store.Correction{
		Checkup: &domain.CheckupInput{CheckupCode: "kemenkes_kn2"},
		Reason:  "pindah kode",
	}); !errors.Is(err, store.ErrConflict) || !strings.Contains(err.Error(), c2.Event.EventID) {
		t.Errorf("duplicate checkup_code correction error = %v, want ErrConflict naming %s", err, c2.Event.EventID)
	}
}
