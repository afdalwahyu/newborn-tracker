package milestone_test

import (
	"strings"
	"testing"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/milestone"
)

var jakarta = mustLoad("Asia/Jakarta")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

func date(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, jakarta)
}

func items() []milestone.Item {
	return []milestone.Item{
		{Code: "cdc:02m:01", SourceSet: "cdc2022", AgeMonths: 2, Domain: "social_emotional", TextOrig: "two month A", TextID: ptr("dua bulan A"), SourceRef: "ref"},
		{Code: "cdc:02m:02", SourceSet: "cdc2022", AgeMonths: 2, Domain: "language_communication", TextOrig: "two month B", TextID: ptr("dua bulan B"), SourceRef: "ref"},
		{Code: "cdc:04m:01", SourceSet: "cdc2022", AgeMonths: 4, Domain: "cognitive", TextOrig: "four month A", TextID: ptr("empat bulan A"), SourceRef: "ref"},
	}
}

func ptr(s string) *string { return &s }

func statusOf(res milestone.Result, code string) (milestone.ItemStatus, bool) {
	for _, it := range res.Items {
		if it.Code == code {
			return it, true
		}
	}
	return milestone.ItemStatus{}, false
}

// Band boundary: exactly 2 months is not_observed; the day before is upcoming
// (inside the 30-day window); past items stay listed in later bands.
func TestBandBoundaryAndUpcoming(t *testing.T) {
	birth := date(2026, 1, 15)
	base := milestone.Input{BirthAt: birth, Location: jakarta, Items: items(), IncludeUpcoming: true, UpcomingWindowDays: 30}

	// 2026-03-14 is one day before the 2-month band (2026-03-15): upcoming.
	in := base
	in.AsOf = date(2026, 3, 14)
	res := milestone.Compute(in)
	it, ok := statusOf(res, "cdc:02m:01")
	if !ok || it.Status != milestone.StatusUpcoming {
		t.Fatalf("day before 2m: %+v (ok=%v), want upcoming", it, ok)
	}
	if res.Counts[milestone.StatusUpcoming] != 2 {
		t.Fatalf("upcoming count = %d, want 2", res.Counts[milestone.StatusUpcoming])
	}

	// Exactly 2 months: not_observed.
	in.AsOf = date(2026, 3, 15)
	res = milestone.Compute(in)
	it, ok = statusOf(res, "cdc:02m:01")
	if !ok || it.Status != milestone.StatusNotObserved {
		t.Fatalf("exactly 2m: %+v (ok=%v), want not_observed", it, ok)
	}
	if res.Age.Months != 2 {
		t.Fatalf("age months = %d, want 2", res.Age.Months)
	}

	// Day after: still not_observed; past items are not dropped.
	in.AsOf = date(2026, 3, 16)
	res = milestone.Compute(in)
	if it, _ = statusOf(res, "cdc:02m:02"); it.Status != milestone.StatusNotObserved {
		t.Fatalf("day after 2m status = %s, want not_observed", it.Status)
	}

	// At 4 months the 2-month items remain listed as not_observed.
	in.AsOf = date(2026, 5, 15)
	res = milestone.Compute(in)
	if it, ok = statusOf(res, "cdc:02m:01"); !ok || it.Status != milestone.StatusNotObserved {
		t.Fatalf("2m item dropped or changed at 4m: %+v (ok=%v)", it, ok)
	}
	if it, ok = statusOf(res, "cdc:04m:01"); !ok || it.Status != milestone.StatusNotObserved {
		t.Fatalf("4m item at 4m: %+v (ok=%v)", it, ok)
	}

	// IncludeUpcoming=false omits the upcoming band.
	in.AsOf = date(2026, 3, 14)
	in.IncludeUpcoming = false
	res = milestone.Compute(in)
	if _, ok := statusOf(res, "cdc:02m:01"); ok {
		t.Fatal("upcoming item kept when IncludeUpcoming=false")
	}
}

// Corrected age applies for GA < 37w0d until the existing 24-month cutoff
// (day count >= 730.5 stops correction), and is a labelled secondary field.
func TestCorrectedAgeCutoff(t *testing.T) {
	birth := date(2025, 1, 1)
	ga := 32 * 7 // 32w0d, preterm
	in := milestone.Input{
		BirthAt: birth, GestationalAgeDays: &ga, Location: jakarta,
		Items: items(), IncludeUpcoming: true,
	}

	// 23 months chronological: corrected age is present and smaller.
	in.AsOf = date(2025, 1, 1).AddDate(0, 0, 700) // 700 days < 730.5
	res := milestone.Compute(in)
	if !res.Age.CorrectedAge || res.Age.CorrectedAgeDays == nil || res.Age.CorrectedAgeMonths == nil {
		t.Fatalf("expected corrected age at 700 days: %+v", res.Age)
	}
	if *res.Age.CorrectedAgeDays >= res.Age.Days {
		t.Fatalf("corrected days %d must be less than chronological %d", *res.Age.CorrectedAgeDays, res.Age.Days)
	}
	if res.Age.CorrectedAgeLabel == "" {
		t.Fatal("corrected age is not labelled")
	}

	// 730 days is still below the 730.5 helper cutoff: correction remains.
	in.AsOf = date(2025, 1, 1).AddDate(0, 0, 730)
	res = milestone.Compute(in)
	if !res.Age.CorrectedAge {
		t.Fatalf("at 730 days expected corrected age (helper cutoff 730.5), got %+v", res.Age)
	}

	// 731 days: past the cutoff, correction stops.
	in.AsOf = date(2025, 1, 1).AddDate(0, 0, 731)
	res = milestone.Compute(in)
	if res.Age.CorrectedAge || res.Age.CorrectedAgeDays != nil {
		t.Fatalf("expected corrected age to stop at 731 days: %+v", res.Age)
	}

	// Term baby: never corrected.
	term := 38*7 + 3
	in.AsOf = date(2025, 3, 1)
	in.GestationalAgeDays = &term
	res = milestone.Compute(in)
	if res.Age.CorrectedAge {
		t.Fatalf("term baby corrected: %+v", res.Age)
	}
}

// Leap-day birth uses the documented AddMonths rule: 2028-02-29 + 12 months is
// 2029-03-01, so the 12-month anniversary is 2029-03-01.
func TestLeapDayBirth(t *testing.T) {
	birth := date(2028, 2, 29)
	if got := milestone.AddMonths(birth, 12).Format("2006-01-02"); got != "2029-03-01" {
		t.Fatalf("AddMonths(2028-02-29, 12) = %s, want 2029-03-01", got)
	}
	if got := milestone.CompletedMonths(birth, date(2029, 2, 28)); got != 11 {
		t.Fatalf("completed months on 2029-02-28 = %d, want 11", got)
	}
	if got := milestone.CompletedMonths(birth, date(2029, 3, 1)); got != 12 {
		t.Fatalf("completed months on 2029-03-01 = %d, want 12", got)
	}

	its := []milestone.Item{
		{Code: "cdc:12m:01", SourceSet: "cdc2022", AgeMonths: 12, Domain: "cognitive", TextOrig: "12m", TextID: ptr("12 bln"), SourceRef: "ref"},
	}
	base := milestone.Input{BirthAt: birth, Location: jakarta, Items: its, IncludeUpcoming: true}
	base.AsOf = date(2029, 2, 28)
	res := milestone.Compute(base)
	it, ok := statusOf(res, "cdc:12m:01")
	if !ok || it.Status != milestone.StatusUpcoming {
		t.Fatalf("day before 12m anniversary: %+v (ok=%v), want upcoming", it, ok)
	}
	base.AsOf = date(2029, 3, 1)
	res = milestone.Compute(base)
	it, ok = statusOf(res, "cdc:12m:01")
	if !ok || it.Status != milestone.StatusNotObserved {
		t.Fatalf("12m anniversary: %+v (ok=%v), want not_observed", it, ok)
	}
}

// Observed wins over not_observed/upcoming and carries the recorded details.
func TestObservedItem(t *testing.T) {
	birth := date(2026, 1, 15)
	in := milestone.Input{
		BirthAt: birth, Location: jakarta, Items: items(), IncludeUpcoming: true,
		AsOf: date(2026, 3, 15),
		Recorded: []milestone.Recorded{{
			EventID: "ev1", MilestoneCode: "cdc:02m:01",
			OccurredAt: time.Date(2026, 3, 15, 9, 0, 0, 0, jakarta),
			AchievedAt: ptr("2026-03-14"), ObservedBy: "parent", Note: ptr("at home"),
		}},
	}
	res := milestone.Compute(in)
	it, ok := statusOf(res, "cdc:02m:01")
	if !ok || it.Status != milestone.StatusObserved || it.Observed == nil {
		t.Fatalf("observed item: %+v (ok=%v)", it, ok)
	}
	if it.Observed.EventID != "ev1" || it.Observed.AchievedAt == nil || *it.Observed.AchievedAt != "2026-03-14" {
		t.Fatalf("observation details wrong: %+v", it.Observed)
	}
	if res.Counts[milestone.StatusObserved] != 1 || res.Counts[milestone.StatusNotObserved] != 1 {
		t.Fatalf("counts = %+v", res.Counts)
	}
}

// The API vocabulary is descriptive only: these exact status strings exist.
func TestStatusVocabulary(t *testing.T) {
	if milestone.StatusObserved != "observed" || milestone.StatusNotObserved != "not_observed" || milestone.StatusUpcoming != "upcoming" {
		t.Fatal("status enum changed")
	}
	bad := []string{"delayed", "delay", "terlambat", "stunted", "retardasi", "gangguan"}
	for _, b := range bad {
		if b == milestone.StatusObserved || b == milestone.StatusNotObserved || b == milestone.StatusUpcoming {
			t.Fatalf("diagnostic word %q used as status", b)
		}
	}
}

// Tracker-authored wording is a bilingual pair from one place: the English
// label is the payload default and the Indonesian label is its `_id` sibling.
func TestBilingualLabels(t *testing.T) {
	birth := date(2026, 1, 15)
	res := milestone.Compute(milestone.Input{
		BirthAt: birth, Location: jakarta, AsOf: date(2026, 3, 20), Items: items(),
	})
	if res.StatusText != milestone.NotObservedTextEN {
		t.Errorf("status_text = %q, want %q", res.StatusText, milestone.NotObservedTextEN)
	}
	if res.StatusTextID != milestone.NotObservedTextID {
		t.Errorf("status_text_id = %q, want %q", res.StatusTextID, milestone.NotObservedTextID)
	}
	if res.StatusText == res.StatusTextID {
		t.Errorf("status_text equals status_text_id: %q", res.StatusText)
	}
	if len(res.Notes) == 0 || len(res.Notes) != len(res.NotesID) {
		t.Fatalf("notes/notes_id lengths = %d/%d, want equal and non-zero", len(res.Notes), len(res.NotesID))
	}
	for i := range res.Notes {
		if strings.Contains(res.Notes[i], "belum terlihat") {
			t.Errorf("english note %d carries the Indonesian label: %q", i, res.Notes[i])
		}
		if strings.TrimSpace(res.NotesID[i]) == "" {
			t.Errorf("notes_id[%d] is empty", i)
		}
	}
}
