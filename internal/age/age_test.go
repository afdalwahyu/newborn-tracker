package age_test

import (
	"testing"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/age"
)

func date(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func TestAddMonthsLeapDay(t *testing.T) {
	birth := date(2028, 2, 29)
	if got := age.AddMonths(birth, 12).Format("2006-01-02"); got != "2029-03-01" {
		t.Fatalf("AddMonths(2028-02-29, 12) = %s, want 2029-03-01", got)
	}
}

func TestCompletedMonthsBoundaries(t *testing.T) {
	birth := date(2026, 1, 15)
	cases := []struct {
		asOf time.Time
		want int
	}{
		{date(2026, 1, 14), -1},
		{date(2026, 1, 15), 0},
		{date(2026, 2, 14), 0},
		{date(2026, 2, 15), 1},
		{date(2026, 3, 14), 1},
		{date(2026, 3, 15), 2},
	}
	for _, c := range cases {
		if got := age.CompletedMonths(birth, c.asOf); got != c.want {
			t.Errorf("CompletedMonths(%s, %s) = %d, want %d",
				birth.Format("2006-01-02"), c.asOf.Format("2006-01-02"), got, c.want)
		}
	}

	leap := date(2028, 2, 29)
	if got := age.CompletedMonths(leap, date(2029, 2, 28)); got != 11 {
		t.Errorf("leap completed months on 2029-02-28 = %d, want 11", got)
	}
	if got := age.CompletedMonths(leap, date(2029, 3, 1)); got != 12 {
		t.Errorf("leap completed months on 2029-03-01 = %d, want 12", got)
	}
}

func TestLocalDate(t *testing.T) {
	loc := time.FixedZone("+07", 7*60*60)
	instant := time.Date(2026, 11, 18, 18, 0, 0, 0, time.UTC) // 2026-11-19 01:00 +07
	got := age.LocalDate(instant, loc)
	if got.Format("2006-01-02") != "2026-11-19" {
		t.Fatalf("LocalDate date = %s, want 2026-11-19", got.Format("2006-01-02"))
	}
	if got.Hour() != 0 || got.Minute() != 0 || got.Second() != 0 || got.Location() != loc {
		t.Fatalf("LocalDate = %v, want local midnight in %v", got, loc)
	}
}
