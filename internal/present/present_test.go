package present_test

import (
	"errors"
	"testing"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/present"
)

var jakarta = mustLoad("Asia/Jakarta")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

var fixedNow = time.Date(2026, 11, 22, 10, 0, 0, 0, jakarta)

func TestParseAsOf(t *testing.T) {
	t.Run("empty means now", func(t *testing.T) {
		got, err := present.ParseAsOf("", jakarta, fixedNow)
		if err != nil || !got.Equal(fixedNow) {
			t.Fatalf("got %v, %v; want now %v", got, err, fixedNow)
		}
	})
	t.Run("local date", func(t *testing.T) {
		got, err := present.ParseAsOf("2027-02-18", jakarta, fixedNow)
		if err != nil {
			t.Fatal(err)
		}
		want := time.Date(2027, 2, 18, 0, 0, 0, 0, jakarta)
		if !got.Equal(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
	t.Run("local date-time", func(t *testing.T) {
		got, err := present.ParseAsOf("2027-02-18 08:30", jakarta, fixedNow)
		if err != nil {
			t.Fatal(err)
		}
		want := time.Date(2027, 2, 18, 8, 30, 0, 0, jakarta)
		if !got.Equal(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
	t.Run("invalid is a field-scoped parse error", func(t *testing.T) {
		_, err := present.ParseAsOf("not-a-date", jakarta, fixedNow)
		var pe *present.ParseError
		if !errors.As(err, &pe) {
			t.Fatalf("err = %v (%T), want *present.ParseError", err, err)
		}
		if pe.Field != "as_of" {
			t.Errorf("field = %q, want as_of", pe.Field)
		}
	})
}

func TestParseOccurredAt(t *testing.T) {
	if got, err := present.ParseOccurredAt("", jakarta, fixedNow); err != nil || !got.Equal(fixedNow) {
		t.Fatalf("empty = %v, %v; want now", got, err)
	}
	got, err := present.ParseOccurredAt("03:10", jakarta, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 11, 22, 3, 10, 0, 0, jakarta)
	if !got.Equal(want) {
		t.Fatalf("time-only = %v, want %v", got, want)
	}
	_, err = present.ParseOccurredAt("nope", jakarta, fixedNow)
	var pe *present.ParseError
	if !errors.As(err, &pe) || pe.Field != "occurred_at" || pe.Hint == "" {
		t.Fatalf("invalid = %v, want occurred_at ParseError with hint", err)
	}
}

func TestParseAchievedDate(t *testing.T) {
	got, err := present.ParseAchievedDate("2026-12-10", jakarta)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 10, 0, 0, 0, 0, jakarta)
	if !got.Equal(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	got, err = present.ParseAchievedDate("2026-12-10 15:04", jakarta)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Equal(want) {
		t.Fatalf("date-time = %v, want midnight %v", got, want)
	}
	_, err = present.ParseAchievedDate("bad", jakarta)
	var pe *present.ParseError
	if !errors.As(err, &pe) || pe.Field != "achieved_at" {
		t.Fatalf("invalid = %v, want achieved_at ParseError", err)
	}
}

func TestPresentationLabels(t *testing.T) {
	if got := present.CapFirst("belum terlihat"); got != "Belum terlihat" {
		t.Errorf("CapFirst = %q", got)
	}
	if got := present.CapFirst(""); got != "" {
		t.Errorf("CapFirst empty = %q", got)
	}
	if got := present.ApplicableSuffixID(nil); got != "" {
		t.Errorf("ApplicableSuffixID nil = %q", got)
	}
	if got := present.ApplicableSuffixID([]string{"hexavalent_available"}); got != " (berlaku bila: heksavalen tersedia)" {
		t.Errorf("ApplicableSuffixID = %q", got)
	}
	if got := present.DueDomainID("checkup"); got != "Kontrol" {
		t.Errorf("DueDomainID checkup = %q", got)
	}
	if got := present.DueDomainID("other"); got != "other" {
		t.Errorf("DueDomainID other = %q", got)
	}
	if got := present.GuidanceTopicID("iron"); got != "Zat besi" {
		t.Errorf("GuidanceTopicID iron = %q", got)
	}
	if got := present.FormatLocalAt("2026-12-10T02:00:00Z", jakarta); got != "2026-12-10 09:00" {
		t.Errorf("FormatLocalAt = %q", got)
	}
	if got := present.FormatLocalAt("raw", jakarta); got != "raw" {
		t.Errorf("FormatLocalAt fallback = %q", got)
	}
}
