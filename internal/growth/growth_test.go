package growth_test

import (
	"math"
	"testing"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/growth"
	"github.com/afdalwahyu/newborn-tracker/internal/growthdata"
)

func near(t *testing.T, name string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %.4f, want %.4f (±%g)", name, got, want, tol)
	}
}

func lms(t *testing.T, indicator, sex string, index int) growthdata.LMS {
	t.Helper()
	row, ok := growthdata.Lookup(indicator, sex, index)
	if !ok {
		t.Fatalf("no WHO row for %s/%s/%d", indicator, sex, index)
	}
	return row
}

// Published WHO values (expanded xlsx columns SD2/SD3), checked to ±0.02 z.
// The xlsx SD columns are rounded to 3 decimals, so an exact ±2.000 is not
// expected.
func TestZScoreMatchesPublishedSDLines(t *testing.T) {
	cases := []struct {
		name      string
		indicator string
		sex       string
		index     int
		sd2neg    float64
		sd2pos    float64
		sd3neg    float64
		sd3pos    float64
	}{
		{"wfa girls day 0", "weight_for_age", "female", 0, 2.395, 4.23, 2.033, 4.793},
		{"wfa boys day 730", "weight_for_age", "male", 730, 9.67, 15.272, 8.63, 17.128},
		{"wfa boys day 1856", "weight_for_age", "male", 1856, 14.175, 24.411, 12.459, 28.171},
		{"hcfa boys day 0", "head_for_age", "male", 0, 31.921, 37.002, 30.651, 38.273},
		{"lhfa girls day 365", "length_for_age", "female", 365, 68.856, 79.154, 66.281, 81.729},
		{"wfl boys 50 cm", "weight_for_length", "male", 500, 2.801, 3.999, 2.579, 4.403},
		{"wfh girls 65 cm", "weight_for_height", "female", 650, 6.071, 8.746, 5.583, 9.664},
	}
	for _, c := range cases {
		row := lms(t, c.indicator, c.sex, c.index)
		z, bounded := growth.ZScore(row.M, row)
		near(t, c.name+" median z", z, 0, 0.005)
		if bounded {
			t.Errorf("%s median flagged bounded", c.name)
		}
		z, _ = growth.ZScore(c.sd2neg, row)
		near(t, c.name+" SD2neg z", z, -2, 0.02)
		z, _ = growth.ZScore(c.sd2pos, row)
		near(t, c.name+" SD2pos z", z, 2, 0.02)
		// The published SD3 columns are rounded to 3 decimals, so the value can
		// land a hair beyond ±3 SD; only the value matters here.
		z, _ = growth.ZScore(c.sd3neg, row)
		near(t, c.name+" SD3neg z", z, -3, 0.02)
		z, _ = growth.ZScore(c.sd3pos, row)
		near(t, c.name+" SD3pos z", z, 3, 0.02)
	}
}

// Beyond ±3 SD the plain LMS formula is replaced by WHO's linear extension
// anchored on SD3 and the SD2-SD3 distance.
func TestZScoreBeyondThreeSDUsesLinearExtension(t *testing.T) {
	row := lms(t, "weight_for_age", "male", 730) // M 12.1482, SD3pos 17.128, SD2pos 15.272
	z, bounded := growth.ZScore(20.0, row)
	if !bounded {
		t.Fatal("20 kg at 730 days should be beyond +3 SD")
	}
	want := 3 + (20.0-17.128)/(17.128-15.272)
	near(t, "linear extension z", z, want, 0.005)

	z, bounded = growth.ZScore(8.0, row)
	if !bounded {
		t.Fatal("8 kg at 730 days should be below -3 SD")
	}
	wantNeg := -3 + (8.0-8.63)/(9.67-8.63)
	near(t, "negative linear extension z", z, wantNeg, 0.005)

	// Inside ±3 SD the plain LMS formula applies and bounded is false.
	z, bounded = growth.ZScore(16.5, row)
	if bounded {
		t.Fatal("16.5 kg is inside ±3 SD")
	}
	if z <= 2 || z >= 3 {
		t.Fatalf("16.5 kg z = %.3f, expected between 2 and 3", z)
	}
}

func date(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 12, 0, 0, 0, time.UTC) }

func ptrInt(v int) *int { return &v }

func indicator(t *testing.T, a growth.Assessment, name string) growth.Indicator {
	t.Helper()
	ind, ok := findIndicator(a, name)
	if !ok {
		t.Fatalf("indicator %s not present in %+v", name, a.Indicators)
	}
	return ind
}

func findIndicator(a growth.Assessment, name string) (growth.Indicator, bool) {
	for _, ind := range a.Indicators {
		if ind.Indicator == name {
			return ind, true
		}
	}
	return growth.Indicator{}, false
}

// A healthy term boy at exactly 730 days: the fixture values put every
// indicator near its median, and the length-based table switches at 24 months.
func TestAssessHealthyTermBoy(t *testing.T) {
	birth := date(2025, 1, 1)
	at := birth.AddDate(0, 0, 730)
	w, l, h := 12148, 877, 481 // g, mm, mm
	a := growth.Assess(growth.Input{
		Sex: "male", BirthAt: birth, OccurredAt: at,
		WeightG: &w, LengthMM: &l, HeadCircumferenceMM: &h,
	})
	if a.AgeDays != 730 || a.AgeDaysUsed != 730 || a.CorrectedAge {
		t.Fatalf("age: days=%d used=%d corrected=%v", a.AgeDays, a.AgeDaysUsed, a.CorrectedAge)
	}
	if a.Sex != "male" || a.Reference == "" {
		t.Fatalf("assessment header: %+v", a)
	}
	// weight-for-age: 12.148 kg against M 12.1482 -> z ~ 0
	wfa := indicator(t, a, growth.WeightForAge)
	if wfa.Z == nil {
		t.Fatalf("weight-for-age not computed: %+v", wfa)
	}
	near(t, "wfa z", *wfa.Z, 0, 0.01)
	if wfa.Classification != "between -2 and +2 SD" {
		t.Errorf("classification = %q", wfa.Classification)
	}
	if wfa.Percentile == nil || *wfa.Percentile < 49 || *wfa.Percentile > 51 {
		t.Errorf("median percentile = %v, want ~50", wfa.Percentile)
	}
	// At 730 days the height-based table is used.
	if got := indicator(t, a, growth.WeightForHeight); got.Z == nil {
		t.Errorf("weight-for-height missing at 730 days: %+v", got)
	}
	if got, ok := findIndicator(a, growth.WeightForLength); ok {
		t.Errorf("weight-for-length should not be present at 730 days: %+v", got)
	}
	// Under 24 months the length-based table is used.
	a2 := growth.Assess(growth.Input{
		Sex: "male", BirthAt: birth, OccurredAt: birth.AddDate(0, 0, 729),
		WeightG: &w, LengthMM: &l,
	})
	if got := indicator(t, a2, growth.WeightForLength); got.Z == nil {
		t.Errorf("weight-for-length missing at 729 days: %+v", got)
	}
	if got, ok := findIndicator(a2, growth.WeightForHeight); ok {
		t.Errorf("weight-for-height should not be present at 729 days: %+v", got)
	}
}

// Preterm: corrected age applies until 24 months chronological and is labelled.
func TestCorrectedAgeForPreterm(t *testing.T) {
	birth := date(2026, 1, 1)
	ga := 34 * 7 // 238 days, 34w0d -> correction 42 days
	at := birth.AddDate(0, 0, 100)
	a := growth.Assess(growth.Input{
		Sex: "female", BirthAt: birth, GestationalAgeDays: &ga, OccurredAt: at,
		WeightG: ptrInt(5000),
	})
	if !a.CorrectedAge || a.AgeDays != 100 || a.AgeDaysUsed != 58 || a.CorrectionDays != 42 {
		t.Fatalf("corrected age: %+v", a)
	}
	foundNote := false
	for _, n := range a.Notes {
		if n != "" && n[0] == 'C' {
			foundNote = true
		}
	}
	if !foundNote {
		t.Errorf("correction note missing: %v", a.Notes)
	}
	// Term baby: no correction.
	gaTerm := 39 * 7
	a = growth.Assess(growth.Input{Sex: "female", BirthAt: birth, GestationalAgeDays: &gaTerm, OccurredAt: at, WeightG: ptrInt(5000)})
	if a.CorrectedAge || a.AgeDaysUsed != 100 {
		t.Fatalf("term baby corrected: %+v", a)
	}
	// Preterm but older than 24 months: correction stops.
	ga = 238
	a = growth.Assess(growth.Input{Sex: "female", BirthAt: birth, GestationalAgeDays: &ga,
		OccurredAt: birth.AddDate(0, 0, 800), WeightG: ptrInt(11000)})
	if a.CorrectedAge || a.AgeDaysUsed != 800 {
		t.Fatalf("correction applied after 24 months: %+v", a)
	}
}

func TestMissingSexAndMissingInputsAreExplicit(t *testing.T) {
	birth := date(2026, 1, 1)
	for _, sex := range []string{"", "unknown"} {
		a := growth.Assess(growth.Input{Sex: sex, BirthAt: birth, OccurredAt: birth.AddDate(0, 0, 30),
			WeightG: ptrInt(4500), LengthMM: ptrInt(550)})
		for _, ind := range a.Indicators {
			if ind.Z != nil {
				t.Errorf("sex=%q but %s computed a z-score", sex, ind.Indicator)
			}
			if ind.NotComputed == "" {
				t.Errorf("sex=%q: %s has no not_computed reason", sex, ind.Indicator)
			}
		}
	}
	// Missing length: no WHZ/BMI, explicit reason; weight-for-age still computed.
	a := growth.Assess(growth.Input{Sex: "male", BirthAt: birth, OccurredAt: birth.AddDate(0, 0, 30), WeightG: ptrInt(4500)})
	if got := indicator(t, a, growth.WeightForAge); got.Z == nil {
		t.Error("weight-for-age should compute without length")
	}
	for _, name := range []string{growth.WeightForLength, growth.BMIForAge, growth.LengthForAge} {
		if got := indicator(t, a, name); got.Z != nil || got.NotComputed == "" {
			t.Errorf("%s: z=%v not_computed=%q", name, got.Z, got.NotComputed)
		}
	}
}

func TestOutOfTableLengthIsNotComputed(t *testing.T) {
	birth := date(2026, 1, 1)
	w, l := 4500, 1110 // 111 cm, beyond the 45-110 cm weight-for-length table
	a := growth.Assess(growth.Input{Sex: "male", BirthAt: birth, OccurredAt: birth.AddDate(0, 0, 30),
		WeightG: &w, LengthMM: &l})
	got := indicator(t, a, growth.WeightForLength)
	if got.Z != nil || got.NotComputed == "" {
		t.Fatalf("out-of-table length must not extrapolate: %+v", got)
	}
}

func TestCurvesCoverThePercentileSet(t *testing.T) {
	curves, err := growth.Curves(growth.WeightForAge, "female", 0, 1856, 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(curves) != 5 {
		t.Fatalf("got %d curves, want 5", len(curves))
	}
	if curves[2].Percentile != 50 || curves[0].Percentile != 3 || curves[4].Percentile != 97 {
		t.Fatalf("percentile order: %+v", []int{curves[0].Percentile, curves[2].Percentile, curves[4].Percentile})
	}
	// Median at birth for girls is the published M = 3.2322 kg.
	if v := curves[2].Points[0].Value; v == nil {
		t.Fatal("no median point at day 0")
	} else {
		near(t, "median birth weight girls", *v, 3.2322, 0.001)
	}
	if len(curves[0].Points) != len(curves[2].Points) {
		t.Fatal("curve series have different lengths")
	}
	if _, err := growth.Curves(growth.WeightForAge, "unknown", 0, 100, 7); err == nil {
		t.Error("curves computed without a usable sex")
	}
}
