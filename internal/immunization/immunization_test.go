package immunization

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var jakarta = time.FixedZone("WIB", 7*3600)

func ptr(v int) *int { return &v }

func date(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, jakarta)
}

// Go's AddDate normalises month overflow: 31 January + 1 month is 3 March in a
// non-leap year (31 February does not exist) and 2 March in a leap year. The
// tracker documents this rule instead of inventing an end-of-month clamp.
func TestCalendarMonthArithmeticOverflow(t *testing.T) {
	cases := []struct {
		from   time.Time
		months int
		want   time.Time
	}{
		{date(2025, time.January, 31), 1, date(2025, time.March, 3)},
		{date(2024, time.January, 31), 1, date(2024, time.March, 2)},
		{date(2026, time.November, 21), 1, date(2026, time.December, 21)},
		{date(2026, time.November, 21), 18, date(2028, time.May, 21)},
		{date(2028, time.February, 29), 12, date(2029, time.March, 1)},
	}
	for _, c := range cases {
		got := DueDate(c.from, nil, ptr(c.months))
		if !got.Equal(c.want) {
			t.Errorf("DueDate(%s, +%dm) = %s, want %s",
				c.from.Format("2006-01-02"), c.months, got.Format("2006-01-02"), c.want.Format("2006-01-02"))
		}
	}
}

func TestDueDateDaysAndMonthsPrecedence(t *testing.T) {
	birth := date(2026, time.November, 21)
	if got := DueDate(birth, ptr(0), nil); !got.Equal(birth) {
		t.Errorf("zero days = %s, want birth date", got.Format("2006-01-02"))
	}
	if got := DueDate(birth, ptr(1), nil); !got.Equal(date(2026, time.November, 22)) {
		t.Errorf("one day = %s, want 2026-11-22", got.Format("2006-01-02"))
	}
	// bOPV dose 1 stores age_min_days=0 (earliest) plus age_min_months=1 (the
	// scheduled 1-month visit); months take precedence for the due date.
	if got := DueDate(birth, ptr(0), ptr(1)); !got.Equal(date(2026, time.December, 21)) {
		t.Errorf("days+months = %s, want 2026-12-21", got.Format("2006-01-02"))
	}
}

func testSchedule() ScheduleInfo {
	return ScheduleInfo{ID: "test", Label: "Test schedule"}
}

func findDose(t *testing.T, res StatusResult, code string, doseNo int) DoseStatus {
	t.Helper()
	for _, d := range res.Doses {
		if d.VaccineCode == code && d.DoseNo == doseNo {
			return d
		}
	}
	t.Fatalf("dose %s#%d not found in %+v", code, doseNo, res.Doses)
	return DoseStatus{}
}

func TestStatusesAndNextDue(t *testing.T) {
	birth := date(2026, time.November, 21)
	doses := []Dose{
		{ID: "a-0", VaccineCode: "a", DoseNo: 0, AgeMinDays: ptr(0), AgeMaxDays: ptr(1), AgeLabel: "< 24 jam", Programme: true, SourceRef: "src"},
		{ID: "a-1", VaccineCode: "a", DoseNo: 1, AgeMinMonths: ptr(1), AgeLabel: "1 bulan", Programme: true, SourceRef: "src"},
		{ID: "b-1", VaccineCode: "b", DoseNo: 1, AgeMinMonths: ptr(2), AgeLabel: "2 bulan", Programme: true, SourceRef: "src"},
		{ID: "c-1", VaccineCode: "c", DoseNo: 1, AgeMinMonths: ptr(3), AgeLabel: "3 bulan", Optional: true, SourceRef: "src"},
	}
	rules := []CatchUpRule{
		{VaccineCode: "a", MaxAgeMonths: ptr(11), SourceRef: "catchup-a"},
		{VaccineCode: "b", MinIntervalDays: ptr(28), SourceRef: "catchup-b"},
	}

	// Newborn same day: a#0 is due (window open through tomorrow), a#1 not yet.
	res := Compute(Input{
		BirthAt: birth, Location: jakarta, AsOf: birth.Add(2 * time.Hour),
		Schedule: testSchedule(), Doses: doses, Rules: rules,
	})
	if d := findDose(t, res, "a", 0); d.Status != StatusDue || d.DueDate != "2026-11-21" || d.WindowEnd != "2026-11-22" {
		t.Errorf("a#0 newborn = %+v", d)
	}
	if d := findDose(t, res, "a", 1); d.Status != StatusNotYetDue || d.DueDate != "2026-12-21" {
		t.Errorf("a#1 newborn = %+v", d)
	}
	if d := findDose(t, res, "c", 1); d.Status != StatusOptional {
		t.Errorf("optional dose = %+v", d)
	}
	// Optional doses never appear in next_due.
	for _, d := range res.NextDue {
		if d.VaccineCode == "c" {
			t.Error("optional dose leaked into next_due")
		}
	}
	if res.NextDueDate != "2026-11-21" || len(res.NextDue) != 1 || res.NextDue[0].VaccineCode != "a" {
		t.Errorf("next_due = %s %+v", res.NextDueDate, res.NextDue)
	}

	// At 2.5 months a#0 is past its 1-day window and inside the catch-up max
	// age (11 months) -> overdue with a hook, even though no minimum interval is
	// stated. a#1 is past its window (next dose due at 2 months) -> overdue.
	asOf := birth.AddDate(0, 2, 15)
	res = Compute(Input{
		BirthAt: birth, Location: jakarta, AsOf: asOf,
		Schedule: testSchedule(), Doses: doses, Rules: rules,
	})
	if d := findDose(t, res, "a", 0); d.Status != StatusOverdue || d.CatchUp == nil || !d.CatchUp.Available {
		t.Errorf("a#0 overdue = %+v", d)
	}
	// b#1 is due and its catch-up rule has no maximum age: when it goes past
	// the window it stays overdue with a catch-up hint, never missed.
	resLate := Compute(Input{
		BirthAt: birth, Location: jakarta, AsOf: birth.AddDate(0, 8, 0),
		Schedule: testSchedule(), Doses: doses, Rules: rules,
	})
	if d := findDose(t, resLate, "b", 1); d.Status != StatusOverdue || d.CatchUp == nil || !d.CatchUp.ContinueNotRestart {
		t.Errorf("b#1 late = %+v", d)
	}
	// a#0 past 11 months is missed and carries no invented catch-up hint.
	resMissed := Compute(Input{
		BirthAt: birth, Location: jakarta, AsOf: birth.AddDate(0, 12, 0),
		Schedule: testSchedule(), Doses: doses, Rules: rules,
	})
	if d := findDose(t, resMissed, "a", 0); d.Status != StatusMissed || d.CatchUp != nil {
		t.Errorf("a#0 missed = %+v", d)
	}
}

func TestGivenDoseAndCatchUpEarliestNextDate(t *testing.T) {
	birth := date(2026, time.January, 1)
	doses := []Dose{
		{ID: "p-1", VaccineCode: "polio", DoseNo: 1, AgeMinMonths: ptr(0), AgeLabel: "Lahir", Programme: true, SourceRef: "s"},
		{ID: "p-2", VaccineCode: "polio", DoseNo: 2, AgeMinMonths: ptr(2), AgeLabel: "2 bulan", Programme: true, SourceRef: "s"},
		{ID: "p-3", VaccineCode: "polio", DoseNo: 3, AgeMinMonths: ptr(3), AgeLabel: "3 bulan", Programme: true, SourceRef: "s"},
	}
	rules := []CatchUpRule{{VaccineCode: "polio", MinIntervalDays: ptr(28), MaxDoses: ptr(4), SourceRef: "KMK annex 7 (polio)"}}
	given := []Given{{
		EventID: "ev-1", OccurredAt: time.Date(2026, 3, 20, 9, 0, 0, 0, jakarta),
		VaccineCode: "polio", DoseNo: 1,
	}}
	asOf := date(2026, 4, 15)
	res := Compute(Input{
		BirthAt: birth, Location: jakarta, AsOf: asOf,
		Schedule: testSchedule(), Doses: doses, Rules: rules, Given: given,
	})
	if d := findDose(t, res, "polio", 1); d.Status != StatusGiven || d.Given == nil || d.Given.EventID != "ev-1" {
		t.Errorf("given dose = %+v", d)
	}
	d2 := findDose(t, res, "polio", 2)
	if d2.Status != StatusOverdue {
		t.Fatalf("polio#2 status = %s, want overdue", d2.Status)
	}
	if d2.CatchUp == nil {
		t.Fatal("no catch-up hint on overdue dose with a rule")
	}
	cu := d2.CatchUp
	if !cu.Available || !cu.ContinueNotRestart {
		t.Errorf("catch-up flags = %+v", cu)
	}
	if cu.MinIntervalDays == nil || *cu.MinIntervalDays != 28 {
		t.Errorf("min interval = %v", cu.MinIntervalDays)
	}
	// Last dose 2026-03-20 + 28 days = 2026-04-17, which is after today (04-15).
	if cu.EarliestNextDate != "2026-04-17" {
		t.Errorf("earliest next = %s, want 2026-04-17", cu.EarliestNextDate)
	}
	if cu.Basis != "KMK annex 7 (polio)" {
		t.Errorf("basis = %q", cu.Basis)
	}
	// The result tells the caller to continue, never to restart: the only
	// restart-related field is continue_not_restart=true and no text says
	// "restart the series".
	b, _ := json.Marshal(res)
	lower := strings.ToLower(string(b))
	if strings.Contains(lower, "restart the") || strings.Contains(lower, "ulang dari awal") {
		t.Errorf("result contains a restart instruction: %s", b)
	}

	// When the interval has already elapsed the earliest next date is today.
	resLater := Compute(Input{
		BirthAt: birth, Location: jakarta, AsOf: date(2026, 6, 1),
		Schedule: testSchedule(), Doses: doses, Rules: rules, Given: given,
	})
	d2 = findDose(t, resLater, "polio", 2)
	if d2.CatchUp == nil || d2.CatchUp.EarliestNextDate != "2026-06-01" {
		t.Errorf("elapsed interval earliest = %+v", d2.CatchUp)
	}
}
