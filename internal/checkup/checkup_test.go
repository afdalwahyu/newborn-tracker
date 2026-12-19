package checkup_test

import (
	"strings"
	"testing"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/checkup"
)

var jakarta = mustLoad("Asia/Jakarta")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

func ptrInt(v int) *int { return &v }

func hourRef(code string, min, max int) checkup.Ref {
	return checkup.Ref{Code: code, SourceSet: "buku_kia_2024", WindowMode: checkup.WindowModeHours,
		Kind: "visit", Title: code,
		AgeMonths: ptrInt(0), AgeMinHours: ptrInt(min), AgeMaxHours: ptrInt(max),
		SourceRef: "ref", Source: checkup.SourceInfo{ID: "S", Title: "Source"}}
}

func monthRef(code, kind string, min, max *int) checkup.Ref {
	return checkup.Ref{Code: code, SourceSet: "buku_kia_2024", WindowMode: checkup.WindowModeMonths,
		Kind: kind, Title: code,
		AgeMinMonths: min, AgeMaxMonths: max, SourceRef: "ref", Source: checkup.SourceInfo{ID: "S", Title: "Source"}}
}

func bfRef(code string, age int) checkup.Ref {
	return checkup.Ref{Code: code, SourceSet: "bright_futures_2025", WindowMode: checkup.WindowModeTracker,
		Kind: "visit", Title: code,
		AgeMonths: ptrInt(age), SourceRef: "ref", Source: checkup.SourceInfo{ID: "S_BF", Title: "BF"}}
}

func rowByCode(t *testing.T, res checkup.Result, code string) checkup.Status {
	t.Helper()
	for _, c := range res.Checkups {
		if c.Code == code {
			return c
		}
	}
	t.Fatalf("checkup %s not in result", code)
	return checkup.Status{}
}

// Hour windows follow the source: KN1 6-48 h, KN2 72-168 h, KN3 192-672 h,
// SHK 48-72 h, inclusive at both ends.
func TestHourWindowBoundaries(t *testing.T) {
	birth := time.Date(2026, 11, 21, 12, 0, 0, 0, jakarta)
	refs := []checkup.Ref{
		hourRef("kemenkes_kn1", 6, 48),
		hourRef("kemenkes_kn2", 72, 168),
		hourRef("kemenkes_kn3", 192, 672),
		{Code: "kemenkes_shk", SourceSet: "buku_kia_2024", WindowMode: checkup.WindowModeHours,
			Kind: "screening", Title: "shk",
			AgeMonths: ptrInt(0), AgeMinHours: ptrInt(48), AgeMaxHours: ptrInt(72), SourceRef: "ref"},
	}
	at := func(hours, mins int) time.Time {
		return birth.Add(time.Duration(hours)*time.Hour + time.Duration(mins)*time.Minute)
	}
	eval := func(t time.Time) checkup.Result {
		return checkup.Compute(checkup.Input{BirthAt: birth, Location: jakarta, AsOf: t, Refs: refs})
	}

	cases := []struct {
		name string
		at   time.Time
		code string
		want string
	}{
		{"KN1 1 min before open", at(5, 59), "kemenkes_kn1", checkup.StatusUpcoming},
		{"KN1 opens at 6 h", at(6, 0), "kemenkes_kn1", checkup.StatusWindowOpen},
		{"KN1 last instant 48 h", at(48, 0), "kemenkes_kn1", checkup.StatusWindowOpen},
		{"KN1 closed after 48 h", at(48, 1), "kemenkes_kn1", checkup.StatusNotRecorded},
		{"KN2 before 72 h", at(71, 59), "kemenkes_kn2", checkup.StatusUpcoming},
		{"KN2 opens 72 h", at(72, 0), "kemenkes_kn2", checkup.StatusWindowOpen},
		{"KN2 last instant 168 h", at(168, 0), "kemenkes_kn2", checkup.StatusWindowOpen},
		{"KN2 closed after 168 h", at(168, 1), "kemenkes_kn2", checkup.StatusNotRecorded},
		{"KN3 before 192 h", at(191, 59), "kemenkes_kn3", checkup.StatusUpcoming},
		{"KN3 opens 192 h", at(192, 0), "kemenkes_kn3", checkup.StatusWindowOpen},
		{"KN3 last instant 672 h", at(672, 0), "kemenkes_kn3", checkup.StatusWindowOpen},
		{"KN3 closed after 672 h", at(672, 1), "kemenkes_kn3", checkup.StatusNotRecorded},
		{"SHK opens 48 h", at(48, 0), "kemenkes_shk", checkup.StatusWindowOpen},
		{"SHK last instant 72 h", at(72, 0), "kemenkes_shk", checkup.StatusWindowOpen},
		{"SHK closed after 72 h", at(72, 1), "kemenkes_shk", checkup.StatusNotRecorded},
	}
	for _, c := range cases {
		res := eval(c.at)
		got := rowByCode(t, res, c.code).Status
		if got != c.want {
			t.Errorf("%s: %s status = %s, want %s", c.name, c.code, got, c.want)
		}
		if rowByCode(t, res, c.code).WindowSource != checkup.WindowSourceSource {
			t.Errorf("%s: window_source = %s, want source_window", c.name, rowByCode(t, res, c.code).WindowSource)
		}
	}
}

// Month windows are half-open [min, max).
func TestMonthWindowHalfOpen(t *testing.T) {
	birth := time.Date(2026, 1, 15, 0, 0, 0, 0, jakarta)
	refs := []checkup.Ref{
		monthRef("kemenkes_vita_6m", "supplement", ptrInt(6), ptrInt(12)),
		monthRef("kemenkes_deworm_12m", "supplement", ptrInt(12), ptrInt(60)),
	}
	eval := func(y int, m time.Month, d int) checkup.Result {
		return checkup.Compute(checkup.Input{
			BirthAt: birth, Location: jakarta,
			AsOf: time.Date(y, m, d, 0, 0, 0, 0, jakarta), Refs: refs,
		})
	}

	if s := rowByCode(t, eval(2026, 7, 14), "kemenkes_vita_6m").Status; s != checkup.StatusUpcoming {
		t.Errorf("day before 6m = %s, want upcoming", s)
	}
	if s := rowByCode(t, eval(2026, 7, 15), "kemenkes_vita_6m").Status; s != checkup.StatusWindowOpen {
		t.Errorf("6m start = %s, want window_open", s)
	}
	if s := rowByCode(t, eval(2027, 1, 14), "kemenkes_vita_6m").Status; s != checkup.StatusWindowOpen {
		t.Errorf("last day of month window = %s, want window_open", s)
	}
	res := eval(2027, 1, 15)
	if s := rowByCode(t, res, "kemenkes_vita_6m").Status; s != checkup.StatusNotRecorded {
		t.Errorf("date at max boundary = %s, want not_recorded", s)
	}
	if s := rowByCode(t, res, "kemenkes_deworm_12m").Status; s != checkup.StatusWindowOpen {
		t.Errorf("next window at same date = %s, want window_open", s)
	}
}

// Bright Futures: due at the visit age (bf_3_5d at birth + 72 h), open until
// the next Bright Futures visit, labelled tracker_convention. Even with hour
// fields on bf_3_5d, it is not a buku_kia source window.
func TestBrightFuturesDueUntilNext(t *testing.T) {
	birth := time.Date(2026, 1, 15, 10, 0, 0, 0, jakarta)
	bf35Ref := bfRef("bf_3_5d", 0)
	bf35Ref.AgeMinHours = ptrInt(72)
	bf35Ref.AgeMaxHours = ptrInt(120)
	refs := []checkup.Ref{
		bfRef("bf_newborn", 0),
		bf35Ref,
		bfRef("bf_1m", 1),
		bfRef("bf_2m", 2),
	}
	eval := func(t time.Time) checkup.Result {
		return checkup.Compute(checkup.Input{BirthAt: birth, Location: jakarta, AsOf: t, Refs: refs})
	}

	// At birth the newborn visit is due and is the next visit; 3-5d is upcoming
	// (due birth + 72 h = 2026-01-18 10:00), not prematurely due.
	res := eval(birth)
	nb := rowByCode(t, res, "bf_newborn")
	if nb.Status != checkup.StatusDue || nb.WindowSource != checkup.WindowSourceTracker {
		t.Fatalf("newborn at birth: %+v, want due/tracker_convention", nb)
	}
	if nb.WindowEnd != "2026-01-18" {
		t.Errorf("newborn window_end = %q, want 2026-01-18 (3-5d due date)", nb.WindowEnd)
	}
	if res.Next == nil || res.Next.Code != "bf_newborn" {
		t.Fatalf("next at birth = %+v, want bf_newborn", res.Next)
	}
	early := rowByCode(t, res, "bf_3_5d")
	if early.Status != checkup.StatusUpcoming || early.WindowSource != checkup.WindowSourceTracker {
		t.Errorf("3-5d at birth = %+v, want upcoming/tracker_convention", early)
	}
	if early.WindowStart != "2026-01-18" || early.WindowStartAt != "" || early.WindowEndAt != "" {
		t.Errorf("3-5d at birth window fields = start %q start_at %q end_at %q, want date-only 2026-01-18",
			early.WindowStart, early.WindowStartAt, early.WindowEndAt)
	}

	// 24 h after birth: newborn still due; 3-5d upcoming.
	res = eval(birth.Add(24 * time.Hour))
	if s := rowByCode(t, res, "bf_newborn").Status; s != checkup.StatusDue {
		t.Errorf("newborn at 24h = %s, want due", s)
	}
	if s := rowByCode(t, res, "bf_3_5d").Status; s != checkup.StatusUpcoming {
		t.Errorf("3-5d at 24h = %s, want upcoming", s)
	}

	// 48 h later: still newborn due.
	res = eval(birth.Add(48 * time.Hour))
	if s := rowByCode(t, res, "bf_newborn").Status; s != checkup.StatusDue {
		t.Errorf("newborn at 48h = %s, want due", s)
	}

	// On day 3 (birth + 72 h, local date 2026-01-18): 3-5d is due and open
	// until the 1-month visit; the newborn window has closed.
	res = eval(birth.Add(72 * time.Hour))
	if s := rowByCode(t, res, "bf_newborn").Status; s != checkup.StatusNotRecorded {
		t.Errorf("newborn at 72h = %s, want not_recorded", s)
	}
	bf35 := rowByCode(t, res, "bf_3_5d")
	if bf35.Status != checkup.StatusDue || bf35.WindowSource != checkup.WindowSourceTracker {
		t.Errorf("3-5d at 72h = %+v, want due/tracker_convention", bf35)
	}
	if bf35.WindowStart != "2026-01-18" || bf35.WindowEnd != "2026-02-15" {
		t.Errorf("3-5d window = [%q,%q), want [2026-01-18,2026-02-15)", bf35.WindowStart, bf35.WindowEnd)
	}
	if bf35.WindowStartAt != "" || bf35.WindowEndAt != "" {
		t.Errorf("3-5d emitted hour timestamps: %q %q", bf35.WindowStartAt, bf35.WindowEndAt)
	}

	// 24 h later (96 h): 3-5d still due.
	res = eval(birth.Add(96 * time.Hour))
	if s := rowByCode(t, res, "bf_3_5d").Status; s != checkup.StatusDue {
		t.Errorf("3-5d at 96h = %s, want due", s)
	}

	// 1-month visit due from its age until the 2-month visit (2026-03-15).
	if s := rowByCode(t, eval(time.Date(2026, 2, 20, 0, 0, 0, 0, jakarta)), "bf_1m").Status; s != checkup.StatusDue {
		t.Errorf("1m at Feb 20 = %s, want due", s)
	}
	if s := rowByCode(t, eval(time.Date(2026, 3, 14, 0, 0, 0, 0, jakarta)), "bf_1m").Status; s != checkup.StatusDue {
		t.Errorf("1m day before next visit = %s, want due", s)
	}
	res = eval(time.Date(2026, 3, 15, 0, 0, 0, 0, jakarta))
	if s := rowByCode(t, res, "bf_1m").Status; s != checkup.StatusNotRecorded {
		t.Errorf("1m at next visit date = %s, want not_recorded", s)
	}
	if s := rowByCode(t, res, "bf_2m").Status; s != checkup.StatusDue {
		t.Errorf("2m at its due date = %s, want due", s)
	}
}

// KPSP screening rows derive their window from the next KPSP screening age; the
// last in-scope band (60 m) closes at 66 months, the next Permenkes age.
func TestKPSPDerivedWindowClosesAtNextBand(t *testing.T) {
	birth := time.Date(2026, 1, 15, 10, 0, 0, 0, jakarta)
	kpspRef := func(code string, age int) checkup.Ref {
		return checkup.Ref{Code: code, SourceSet: "buku_kia_2024", WindowMode: checkup.WindowModeTracker,
			Kind: "screening", Title: code,
			AgeMonths: ptrInt(age), SourceRef: "ref", Source: checkup.SourceInfo{ID: "S_KPSP", Title: "KPSP"}}
	}
	refs := []checkup.Ref{
		kpspRef("kemenkes_kpsp_54m", 54),
		kpspRef("kemenkes_kpsp_60m", 60),
	}
	refs[1].CloseAtMonths = ptrInt(66)
	eval := func(y int, m time.Month, d int) checkup.Result {
		return checkup.Compute(checkup.Input{
			BirthAt: birth, Location: jakarta,
			AsOf: time.Date(y, m, d, 0, 0, 0, 0, jakarta), Refs: refs,
		})
	}

	// At 55 months the 54-month screen is open until the 60-month screen (2031-01-15).
	res := eval(2030, 8, 15)
	row54 := rowByCode(t, res, "kemenkes_kpsp_54m")
	if row54.Status != checkup.StatusWindowOpen || row54.WindowSource != checkup.WindowSourceTracker {
		t.Fatalf("kpsp 54m at 55m = %+v, want window_open/tracker_convention", row54)
	}
	if row54.WindowEnd != "2031-01-15" {
		t.Errorf("kpsp 54m window_end = %q, want 2031-01-15", row54.WindowEnd)
	}

	// At 60 months the 60-month screen is open until 66 months (2031-07-15).
	res = eval(2031, 1, 15)
	row60 := rowByCode(t, res, "kemenkes_kpsp_60m")
	if row60.Status != checkup.StatusWindowOpen || row60.WindowSource != checkup.WindowSourceTracker {
		t.Fatalf("kpsp 60m at 60m = %+v, want window_open/tracker_convention", row60)
	}
	if row60.WindowEnd != "2031-07-15" {
		t.Errorf("kpsp 60m window_end = %q, want 2031-07-15 (66 months)", row60.WindowEnd)
	}

	// At 66 months it closes to not_recorded.
	res = eval(2031, 7, 15)
	if s := rowByCode(t, res, "kemenkes_kpsp_60m").Status; s != checkup.StatusNotRecorded {
		t.Errorf("kpsp 60m at 66m = %s, want not_recorded", s)
	}
}

// Evidence events in the window never mark a checkup done.
func TestEvidenceNeverCompletes(t *testing.T) {
	birth := time.Date(2026, 11, 21, 12, 0, 0, 0, jakarta)
	refs := []checkup.Ref{hourRef("kemenkes_kn1", 6, 48)}
	evidence := []checkup.EvidenceEvent{{
		EventID: "imm1", Kind: "immunization", Summary: "immunization hepb dose 0",
		OccurredAt: birth.Add(20 * time.Hour),
	}, {
		EventID: "meas1", Kind: "measurement", Summary: "measurement weight 3200g",
		OccurredAt: birth.Add(30 * time.Hour),
	}}
	res := checkup.Compute(checkup.Input{
		BirthAt: birth, Location: jakarta, AsOf: birth.Add(24 * time.Hour),
		Refs: refs, Evidence: evidence,
	})
	row := rowByCode(t, res, "kemenkes_kn1")
	if row.Status != checkup.StatusWindowOpen {
		t.Fatalf("evidence changed status to %s", row.Status)
	}
	if len(row.Evidence) != 2 {
		t.Fatalf("evidence count = %d, want 2", len(row.Evidence))
	}

	// Only a recorded checkup event completes it.
	res = checkup.Compute(checkup.Input{
		BirthAt: birth, Location: jakarta, AsOf: birth.Add(24 * time.Hour),
		Refs: refs, Evidence: evidence,
		Recorded: []checkup.Record{{
			EventID: "chk1", CheckupCode: "kemenkes_kn1",
			OccurredAt: birth.Add(12 * time.Hour), Facility: ptrStr("Puskesmas"),
		}},
	})
	row = rowByCode(t, res, "kemenkes_kn1")
	if row.Status != checkup.StatusDone || row.Recorded == nil || row.Recorded.EventID != "chk1" {
		t.Fatalf("recorded checkup row = %+v, want done", row)
	}
}

func ptrStr(s string) *string { return &s }

// A closed window with no record is not_recorded, never done.
func TestNotRecordedAfterWindowClose(t *testing.T) {
	birth := time.Date(2026, 11, 21, 12, 0, 0, 0, jakarta)
	refs := []checkup.Ref{hourRef("kemenkes_kn1", 6, 48)}
	res := checkup.Compute(checkup.Input{
		BirthAt: birth, Location: jakarta, AsOf: birth.Add(72 * time.Hour), Refs: refs,
	})
	row := rowByCode(t, res, "kemenkes_kn1")
	if row.Status != checkup.StatusNotRecorded {
		t.Fatalf("status = %s, want not_recorded", row.Status)
	}
	if res.Counts[checkup.StatusDone] != 0 {
		t.Fatal("missing checkup counted as done")
	}
}

// Next selection skips weigh rows unless include_weigh; otherwise it picks the
// earliest window_open/due/upcoming, falling back to not_recorded.
func TestNextSelectionAndWeighExclusion(t *testing.T) {
	birth := time.Date(2026, 11, 21, 12, 0, 0, 0, jakarta)
	refs := []checkup.Ref{
		hourRef("kemenkes_kn1", 6, 48),
		monthRef("kemenkes_weigh_00", "weigh", ptrInt(0), ptrInt(1)),
		bfRef("bf_1m", 1),
	}
	asOf := birth.Add(60 * time.Hour) // KN1 closed, weigh month 0 open, bf_1m upcoming
	res := checkup.Compute(checkup.Input{
		BirthAt: birth, Location: jakarta, AsOf: asOf, Refs: refs, IncludeWeigh: false,
	})
	if res.Next == nil || res.Next.Code != "bf_1m" {
		t.Fatalf("next without weigh = %+v, want bf_1m", res.Next)
	}
	for _, c := range res.Checkups {
		if c.Kind == "weigh" {
			t.Fatal("weigh row included when include_weigh=false")
		}
	}
	res = checkup.Compute(checkup.Input{
		BirthAt: birth, Location: jakarta, AsOf: asOf, Refs: refs, IncludeWeigh: true,
	})
	if res.Next == nil || res.Next.Code != "kemenkes_weigh_00" {
		t.Fatalf("next with weigh = %+v, want kemenkes_weigh_00", res.Next)
	}
}

// Hour-based source windows expose exact RFC3339 instants alongside the
// date-only fields, in the child's location.
func TestHourWindowTimestampInstants(t *testing.T) {
	birth := time.Date(2026, 11, 18, 21, 40, 0, 0, jakarta)
	refs := []checkup.Ref{
		hourRef("kemenkes_kn1", 6, 48),
		monthRef("kemenkes_vita_6m", "supplement", ptrInt(6), ptrInt(12)),
	}
	res := checkup.Compute(checkup.Input{
		BirthAt: birth, Location: jakarta, AsOf: birth.Add(24 * time.Hour), Refs: refs,
	})
	kn1 := rowByCode(t, res, "kemenkes_kn1")
	if kn1.DueDate != "2026-11-19" || kn1.WindowStart != "2026-11-19" || kn1.WindowEnd != "2026-11-20" {
		t.Errorf("KN1 date fields = due %q start %q end %q", kn1.DueDate, kn1.WindowStart, kn1.WindowEnd)
	}
	if kn1.WindowStartAt != "2026-11-19T03:40:00+07:00" {
		t.Errorf("KN1 window_start_at = %q, want 2026-11-19T03:40:00+07:00", kn1.WindowStartAt)
	}
	if kn1.WindowEndAt != "2026-11-20T21:40:00+07:00" {
		t.Errorf("KN1 window_end_at = %q, want 2026-11-20T21:40:00+07:00", kn1.WindowEndAt)
	}
	month := rowByCode(t, res, "kemenkes_vita_6m")
	if month.WindowStartAt != "" || month.WindowEndAt != "" {
		t.Errorf("month window emitted hour timestamps: %q %q", month.WindowStartAt, month.WindowEndAt)
	}
}

// Hour source windows apply only to buku_kia_2024 rows; Bright Futures rows
// carrying hour fields still use tracker_convention.
func TestBukuKIAHourWindowsOnly(t *testing.T) {
	birth := time.Date(2026, 11, 18, 21, 40, 0, 0, jakarta)
	bf35 := bfRef("bf_3_5d", 0)
	bf35.AgeMinHours = ptrInt(72)
	bf35.AgeMaxHours = ptrInt(120)
	refs := []checkup.Ref{
		hourRef("kemenkes_kn1", 6, 48),
		bf35,
	}
	res := checkup.Compute(checkup.Input{
		BirthAt: birth, Location: jakarta, AsOf: birth.Add(96 * time.Hour), Refs: refs,
	})
	kn1 := rowByCode(t, res, "kemenkes_kn1")
	if kn1.WindowSource != checkup.WindowSourceSource || kn1.WindowStartAt == "" || kn1.WindowEndAt == "" {
		t.Errorf("buku KIA KN1 = source %q start_at %q end_at %q, want source_window with instants",
			kn1.WindowSource, kn1.WindowStartAt, kn1.WindowEndAt)
	}
	bf := rowByCode(t, res, "bf_3_5d")
	if bf.WindowSource != checkup.WindowSourceTracker {
		t.Errorf("BF bf_3_5d window_source = %q, want tracker_convention", bf.WindowSource)
	}
	if bf.WindowStartAt != "" || bf.WindowEndAt != "" {
		t.Errorf("BF bf_3_5d emitted hour timestamps: %q %q", bf.WindowStartAt, bf.WindowEndAt)
	}
}

// Tracker-authored wording is a bilingual pair from one place: status labels
// via StatusText and the result notes/notes_id arrays.
func TestBilingualStatusTextAndNotes(t *testing.T) {
	for _, s := range []string{
		checkup.StatusDone, checkup.StatusWindowOpen, checkup.StatusDue,
		checkup.StatusUpcoming, checkup.StatusNotRecorded,
	} {
		en, id := checkup.StatusText(s)
		if en == "" || id == "" || id == s {
			t.Errorf("StatusText(%q) = (%q, %q), want an English label and a distinct Indonesian label", s, en, id)
		}
	}
	if en, id := checkup.StatusText("unknown_state"); en != "unknown_state" || id != "unknown_state" {
		t.Errorf("StatusText(unknown) = (%q, %q), want the key echoed", en, id)
	}
	if en, id := checkup.StatusText(checkup.StatusNotRecorded); en != checkup.NotRecordedTextEN || id != checkup.NotRecordedTextID {
		t.Errorf("StatusText(not_recorded) = (%q, %q), want the shared constants", en, id)
	}

	birth := time.Date(2026, 11, 18, 21, 40, 0, 0, jakarta)
	bf35 := bfRef("bf_3_5d", 0)
	bf35.AgeMinHours = ptrInt(72)
	bf35.AgeMaxHours = ptrInt(120)
	res := checkup.Compute(checkup.Input{
		BirthAt: birth, Location: jakarta, AsOf: birth.Add(96 * time.Hour),
		Refs: []checkup.Ref{hourRef("kemenkes_kn1", 6, 48), bf35},
	})
	if len(res.Notes) == 0 || len(res.Notes) != len(res.NotesID) {
		t.Fatalf("notes/notes_id lengths = %d/%d, want equal and non-zero", len(res.Notes), len(res.NotesID))
	}
	for i := range res.NotesID {
		if strings.TrimSpace(res.NotesID[i]) == "" {
			t.Errorf("notes_id[%d] is empty", i)
		}
	}
	for _, n := range res.NotesID {
		if strings.Contains(n, "tracker_convention") && strings.Contains(n, "close_at_months") {
			return
		}
	}
	t.Errorf("notes_id missing the tracker-convention note: %v", res.NotesID)
}

// Window rules come from the row's window_mode, not its source_set: a synthetic
// new source_set declaring window_mode 'hours' gets a source_window hour
// window with RFC3339 instants.
func TestDataDrivenHourWindowForNewSourceSet(t *testing.T) {
	birth := time.Date(2026, 11, 18, 21, 40, 0, 0, jakarta)
	ref := checkup.Ref{
		Code: "custom_hour_item", SourceSet: "custom_new_set",
		WindowMode: checkup.WindowModeHours, Kind: "visit", Title: "Custom hour item",
		AgeMinHours: ptrInt(24), AgeMaxHours: ptrInt(60),
		SourceRef: "ref", Source: checkup.SourceInfo{ID: "S_CUSTOM", Title: "Custom"},
	}
	refs := []checkup.Ref{ref}
	eval := func(at time.Time) checkup.Result {
		return checkup.Compute(checkup.Input{BirthAt: birth, Location: jakarta, AsOf: at, Refs: refs})
	}

	if s := rowByCode(t, eval(birth.Add(23*time.Hour+59*time.Minute)), ref.Code).Status; s != checkup.StatusUpcoming {
		t.Errorf("1 min before open = %s, want upcoming", s)
	}
	res := eval(birth.Add(24 * time.Hour))
	row := rowByCode(t, res, ref.Code)
	if row.Status != checkup.StatusWindowOpen || row.WindowSource != checkup.WindowSourceSource {
		t.Errorf("at open = status %s source %s, want window_open/source_window", row.Status, row.WindowSource)
	}
	if row.WindowStartAt != "2026-11-19T21:40:00+07:00" || row.WindowEndAt != "2026-11-21T09:40:00+07:00" {
		t.Errorf("hour instants = %q %q, want 2026-11-19T21:40:00+07:00 2026-11-21T09:40:00+07:00",
			row.WindowStartAt, row.WindowEndAt)
	}
	if s := rowByCode(t, eval(birth.Add(60*time.Hour)), ref.Code).Status; s != checkup.StatusWindowOpen {
		t.Errorf("last inclusive instant = %s, want window_open", s)
	}
	if s := rowByCode(t, eval(birth.Add(60*time.Hour+time.Minute)), ref.Code).Status; s != checkup.StatusNotRecorded {
		t.Errorf("1 min after close = %s, want not_recorded", s)
	}
}

// close_at_months closes the final tracker row of a schedule without a code
// name check.
func TestTrackerCloseAtMonthsField(t *testing.T) {
	birth := time.Date(2026, 1, 15, 10, 0, 0, 0, jakarta)
	ref := checkup.Ref{
		Code: "custom_last_item", SourceSet: "custom_visit_set",
		WindowMode: checkup.WindowModeTracker, Kind: "visit", Title: "Custom last visit",
		AgeMonths: ptrInt(60), CloseAtMonths: ptrInt(72),
		SourceRef: "ref", Source: checkup.SourceInfo{ID: "S_CUSTOM", Title: "Custom"},
	}
	refs := []checkup.Ref{ref}
	eval := func(y int, m time.Month, d int) checkup.Result {
		return checkup.Compute(checkup.Input{
			BirthAt: birth, Location: jakarta,
			AsOf: time.Date(y, m, d, 0, 0, 0, 0, jakarta), Refs: refs,
		})
	}
	res := eval(2031, 1, 15)
	row := rowByCode(t, res, ref.Code)
	if row.Status != checkup.StatusDue || row.WindowSource != checkup.WindowSourceTracker {
		t.Fatalf("custom last item at 60m = %+v, want due/tracker_convention", row)
	}
	if row.WindowEnd != "2032-01-15" {
		t.Errorf("window_end = %q, want 2032-01-15 (72 months)", row.WindowEnd)
	}
	if s := rowByCode(t, eval(2032, 1, 15), ref.Code).Status; s != checkup.StatusNotRecorded {
		t.Errorf("at close_at_months = %s, want not_recorded", s)
	}
}
