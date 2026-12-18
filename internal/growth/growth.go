// Package growth computes WHO Child Growth Standards z-scores and percentile
// curves from the bundled LMS tables. It is descriptive, never diagnostic: it
// reports a position against the reference and the WHO cut-off it falls under,
// never a label like "stunted" or "faltering".
package growth

import (
	"fmt"
	"math"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/growthdata"
)

const (
	// Reference names the standards used for every z-score.
	Reference = "WHO Child Growth Standards (2006 weight/length/BMI; 2007 head circumference)"

	// MonthDays is the WHO month convention used for reporting only.
	MonthDays = 30.4375

	// PretermCutoffDays is 37w0d: below this the corrected age is used.
	PretermCutoffDays = 259
	// TermDays is 40w0d, the expected date of delivery used for correction.
	TermDays = 280
	// CorrectedAgeMaxDays is 24 months (730.5 days): correction stops after this.
	CorrectedAgeMaxDays = 730.5
	// WeightForHeightFromDays: under 2 years the length-based table is used.
	WeightForHeightFromDays = 730

	correctionNote = "Corrected age used for a preterm birth (GA < 37w0d) until 24 months chronological. " +
		"This is common practice; WHO sets no stopping rule for correction."
)

// Indicator names used in results and chart requests.
const (
	WeightForAge    = "weight_for_age"
	LengthForAge    = "length_for_age"
	BMIForAge       = "bmi_for_age"
	HeadForAge      = "head_for_age"
	WeightForLength = "weight_for_length"
	WeightForHeight = "weight_for_height"
)

// ChartPercentiles are the z-scores WHO percentiles curves are drawn at:
// 3rd, 15th, 50th, 85th, 97th.
var ChartPercentiles = []struct {
	Z          float64
	Percentile int
}{
	{-1.8808, 3},
	{-1.0364, 15},
	{0, 50},
	{1.0364, 85},
	{1.8808, 97},
}

// Input is one measurement with the child facts needed to place it.
type Input struct {
	Sex                 string // male | female | unknown | ""
	BirthAt             time.Time
	GestationalAgeDays  *int
	OccurredAt          time.Time
	WeightG             *int
	LengthMM            *int
	HeadCircumferenceMM *int
	Location            *time.Location
}

// Indicator is one computed position against the reference.
type Indicator struct {
	Indicator      string   `json:"indicator"`
	Label          string   `json:"label"`
	Unit           string   `json:"unit"`
	Value          *float64 `json:"value,omitempty"`
	Z              *float64 `json:"z,omitempty"`
	Percentile     *float64 `json:"percentile,omitempty"`
	Bounded        bool     `json:"bounded_beyond_3sd,omitempty"`
	Classification string   `json:"classification,omitempty"`
	NotComputed    string   `json:"not_computed,omitempty"`
	Reference      string   `json:"reference,omitempty"`
	AgeDaysUsed    *int     `json:"age_days_used,omitempty"`
	IndexUsed      *int     `json:"index_used,omitempty"`
}

// Assessment is the full growth picture for one measurement.
type Assessment struct {
	Reference      string      `json:"reference"`
	Sex            string      `json:"sex"`
	AgeDays        int         `json:"age_days"`
	AgeDaysUsed    int         `json:"age_days_used"`
	CorrectedAge   bool        `json:"corrected_age"`
	CorrectionDays int         `json:"correction_days,omitempty"`
	Notes          []string    `json:"notes"`
	Indicators     []Indicator `json:"indicators"`
}

// ZScore applies the WHO LMS formula with the ±3 SD linear extension. It
// returns the z-score and whether the value lay beyond ±3 SD (and was therefore
// linearly extended rather than computed with the plain LMS formula).
func ZScore(y float64, lms growthdata.LMS) (float64, bool) {
	L, M, S := lms.L, lms.M, lms.S
	var zind float64
	if math.Abs(L) < 1e-9 {
		zind = math.Log(y/M) / S
	} else {
		zind = (math.Pow(y/M, L) - 1) / (L * S)
	}
	sd := func(theta float64) float64 {
		if math.Abs(L) < 1e-9 {
			return M * math.Exp(S*theta)
		}
		return M * math.Pow(1+L*S*theta, 1/L)
	}
	switch {
	case zind > 3:
		return 3 + (y-sd(3))/(sd(3)-sd(2)), true
	case zind < -3:
		return -3 + (y-sd(-3))/(sd(-2)-sd(-3)), true
	}
	return zind, false
}

// ValueAtZ inverts the LMS formula: the measurement at z for a reference row.
// Used to draw the reference percentile curves.
func ValueAtZ(z float64, lms growthdata.LMS) float64 {
	if math.Abs(lms.L) < 1e-9 {
		return lms.M * math.Exp(lms.S*z)
	}
	return lms.M * math.Pow(1+lms.L*lms.S*z, 1/lms.L)
}

// Percentile converts a z-score with the normal CDF. It is labelled as derived
// from z wherever it is shown.
func Percentile(z float64) float64 {
	return 100 * 0.5 * math.Erfc(-z/math.Sqrt2)
}

// classify describes the position against the WHO cut-offs without naming a
// diagnosis.
func classify(z float64) string {
	switch {
	case z < -3:
		return "below -3 SD (WHO cut-off)"
	case z < -2:
		return "below -2 SD (WHO cut-off)"
	case z > 3:
		return "above +3 SD (WHO cut-off)"
	case z > 2:
		return "above +2 SD (WHO cut-off)"
	default:
		return "between -2 and +2 SD"
	}
}

// localDate truncates a time to its calendar date in loc.
func localDate(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

// AgeDays is the local-date difference between two instants (birth date and
// measurement date). Birth time of day matters only for the first 24 hours.
func AgeDays(birthAt, at time.Time, loc *time.Location) int {
	if loc == nil {
		loc = time.UTC
	}
	return int(localDate(at, loc).Sub(localDate(birthAt, loc)).Hours() / 24)
}

// CorrectedAgeDays returns the age used for reference lookup and whether a
// correction was applied.
func CorrectedAgeDays(ageDays int, gestationalAgeDays *int) (used int, corrected bool, correctionDays int) {
	if gestationalAgeDays == nil || *gestationalAgeDays >= PretermCutoffDays || float64(ageDays) >= CorrectedAgeMaxDays {
		return ageDays, false, 0
	}
	c := TermDays - *gestationalAgeDays
	return ageDays - c, true, c
}

// Assess computes every indicator that the inputs support. Missing inputs get an
// explicit not_computed reason instead of a carried-forward or guessed value.
func Assess(in Input) Assessment {
	loc := in.Location
	if loc == nil {
		loc = time.UTC
	}
	ageDays := AgeDays(in.BirthAt, in.OccurredAt, loc)
	used, corrected, correctionDays := CorrectedAgeDays(ageDays, in.GestationalAgeDays)
	out := Assessment{
		Reference:      Reference,
		Sex:            in.Sex,
		AgeDays:        ageDays,
		AgeDaysUsed:    used,
		CorrectedAge:   corrected,
		CorrectionDays: correctionDays,
		Notes:          []string{},
		Indicators:     []Indicator{},
	}
	if corrected {
		out.Notes = append(out.Notes, correctionNote)
	}
	sexOK := in.Sex == "male" || in.Sex == "female"
	sexReason := "sex not recorded"
	if in.Sex == "unknown" {
		sexReason = "sex recorded as unknown"
	}

	// Every indicator needs a usable age and sex.
	baseReason := ""
	switch {
	case ageDays < 0:
		baseReason = "measurement date is before birth date"
	case !sexOK:
		baseReason = sexReason
	case used < 0:
		baseReason = "corrected age is before day 0"
	}

	add := func(ind Indicator) {
		if baseReason != "" {
			ind.NotComputed = baseReason
		}
		out.Indicators = append(out.Indicators, ind)
	}
	ageIdx := used
	ageUsedCopy := ageIdx

	// weight-for-age
	{
		ind := Indicator{Indicator: WeightForAge, Label: "weight-for-age", Unit: "kg", Reference: "WHO 2006",
			AgeDaysUsed: intPtr(ageUsedCopy)}
		if baseReason != "" {
			add(ind)
		} else if in.WeightG == nil {
			ind.NotComputed = "weight not recorded"
			add(ind)
		} else {
			v := float64(*in.WeightG) / 1000
			ind.Value = &v
			if lms, ok := growthdata.Lookup(WeightForAge, in.Sex, ageIdx); ok {
				z, bounded := ZScore(v, lms)
				ind.Z, ind.Bounded = &z, bounded
				p := Percentile(z)
				ind.Percentile = &p
				ind.Classification = classify(z)
				ind.IndexUsed = intPtr(ageIdx)
			} else {
				ind.NotComputed = fmt.Sprintf("age %d days is outside the WHO table (0-1856 days)", ageIdx)
			}
			add(ind)
		}
	}

	// length/height-for-age
	{
		ind := Indicator{Indicator: LengthForAge, Label: "length/height-for-age", Unit: "cm", Reference: "WHO 2006",
			AgeDaysUsed: intPtr(ageUsedCopy)}
		if baseReason != "" {
			add(ind)
		} else if in.LengthMM == nil {
			ind.NotComputed = "length not recorded"
			add(ind)
		} else {
			v := float64(*in.LengthMM) / 10
			ind.Value = &v
			if lms, ok := growthdata.Lookup(LengthForAge, in.Sex, ageIdx); ok {
				z, bounded := ZScore(v, lms)
				ind.Z, ind.Bounded = &z, bounded
				p := Percentile(z)
				ind.Percentile = &p
				ind.Classification = classify(z)
				ind.IndexUsed = intPtr(ageIdx)
			} else {
				ind.NotComputed = fmt.Sprintf("age %d days is outside the WHO table (0-1856 days)", ageIdx)
			}
			add(ind)
		}
	}

	// bmi-for-age
	{
		ind := Indicator{Indicator: BMIForAge, Label: "BMI-for-age", Unit: "kg/m2", Reference: "WHO 2006",
			AgeDaysUsed: intPtr(ageUsedCopy)}
		if baseReason != "" {
			add(ind)
		} else if in.WeightG == nil || in.LengthMM == nil {
			ind.NotComputed = "needs both weight and length at the same visit"
			add(ind)
		} else {
			m := float64(*in.LengthMM) / 1000
			v := (float64(*in.WeightG) / 1000) / (m * m)
			ind.Value = &v
			if lms, ok := growthdata.Lookup(BMIForAge, in.Sex, ageIdx); ok {
				z, bounded := ZScore(v, lms)
				ind.Z, ind.Bounded = &z, bounded
				p := Percentile(z)
				ind.Percentile = &p
				ind.Classification = classify(z)
				ind.IndexUsed = intPtr(ageIdx)
			} else {
				ind.NotComputed = fmt.Sprintf("age %d days is outside the WHO table (0-1856 days)", ageIdx)
			}
			add(ind)
		}
	}

	// head circumference-for-age
	{
		ind := Indicator{Indicator: HeadForAge, Label: "head-circumference-for-age", Unit: "cm", Reference: "WHO 2007",
			AgeDaysUsed: intPtr(ageUsedCopy)}
		if baseReason != "" {
			add(ind)
		} else if in.HeadCircumferenceMM == nil {
			ind.NotComputed = "head circumference not recorded"
			add(ind)
		} else {
			v := float64(*in.HeadCircumferenceMM) / 10
			ind.Value = &v
			if lms, ok := growthdata.Lookup(HeadForAge, in.Sex, ageIdx); ok {
				z, bounded := ZScore(v, lms)
				ind.Z, ind.Bounded = &z, bounded
				p := Percentile(z)
				ind.Percentile = &p
				ind.Classification = classify(z)
				ind.IndexUsed = intPtr(ageIdx)
			} else {
				ind.NotComputed = fmt.Sprintf("age %d days is outside the WHO table (0-1856 days)", ageIdx)
			}
			add(ind)
		}
	}

	// weight-for-length (< 24 months) or weight-for-height (>= 24 months)
	{
		name, label := WeightForLength, "weight-for-length"
		if ageDays >= WeightForHeightFromDays {
			name, label = WeightForHeight, "weight-for-height"
		}
		ind := Indicator{Indicator: name, Label: label, Unit: "kg", Reference: "WHO 2006"}
		if baseReason != "" {
			add(ind)
		} else if in.WeightG == nil || in.LengthMM == nil {
			ind.NotComputed = "needs both weight and length at the same visit"
			add(ind)
		} else {
			v := float64(*in.WeightG) / 1000
			ind.Value = &v
			idx := *in.LengthMM // WHO table grid is 0.1 cm = 1 mm
			if lms, ok := growthdata.Lookup(name, in.Sex, idx); ok {
				z, bounded := ZScore(v, lms)
				ind.Z, ind.Bounded = &z, bounded
				p := Percentile(z)
				ind.Percentile = &p
				ind.Classification = classify(z)
				ind.IndexUsed = intPtr(idx)
			} else {
				ind.NotComputed = fmt.Sprintf("length %d mm is outside the WHO %s table", idx, name)
			}
			add(ind)
		}
	}

	return out
}

// ChartRequest asks for the reference curves and the child's points for one
// chart indicator.
type ChartRequest struct {
	Indicator string // weight | length | head | bmi
	Sex       string
	FromDay   int
	ToDay     int
	StepDays  int
	Points    []ChartPoint
}

// ChartPoint is one measured value placed on a chart. Day is the age used for
// the reference lookup (corrected age when Corrected is true).
type ChartPoint struct {
	EventID    string   `json:"event_id,omitempty"`
	OccurredAt string   `json:"occurred_at,omitempty"`
	Day        int      `json:"day"`
	AgeDays    int      `json:"age_days,omitempty"`
	Value      *float64 `json:"value,omitempty"`
	Z          *float64 `json:"z,omitempty"`
	Percentile *float64 `json:"percentile,omitempty"`
	Corrected  bool     `json:"corrected_age,omitempty"`
}

// CurveSeries is one reference percentile curve.
type CurveSeries struct {
	Percentile int          `json:"percentile"`
	Z          float64      `json:"z"`
	Points     []ChartPoint `json:"points"`
}

// ChartIndicator maps a chart name to the day-indexed WHO table and unit.
func ChartIndicator(name string) (table, label, unit string, ok bool) {
	switch name {
	case "weight":
		return WeightForAge, "weight-for-age", "kg", true
	case "length":
		return LengthForAge, "length/height-for-age", "cm", true
	case "head":
		return HeadForAge, "head-circumference-for-age", "cm", true
	case "bmi":
		return BMIForAge, "BMI-for-age", "kg/m2", true
	}
	return "", "", "", false
}

// Curves returns the WHO percentile curves for a day-indexed chart indicator.
func Curves(indicator, sex string, fromDay, toDay, stepDays int) ([]CurveSeries, error) {
	if sex != "male" && sex != "female" {
		return nil, fmt.Errorf("sex must be male or female for growth curves")
	}
	if _, ok := growthdata.TableFor(indicator, sex); !ok {
		return nil, fmt.Errorf("no WHO table for %s/%s", indicator, sex)
	}
	if stepDays <= 0 {
		stepDays = 7
	}
	if fromDay < 0 {
		fromDay = 0
	}
	if toDay > 1856 || toDay <= fromDay {
		toDay = 1856
	}
	out := make([]CurveSeries, 0, len(ChartPercentiles))
	for _, pc := range ChartPercentiles {
		series := CurveSeries{Percentile: pc.Percentile, Z: pc.Z, Points: []ChartPoint{}}
		for day := fromDay; day <= toDay; day += stepDays {
			lms, ok := growthdata.Lookup(indicator, sex, day)
			if !ok {
				break
			}
			v := ValueAtZ(pc.Z, lms)
			series.Points = append(series.Points, ChartPoint{Day: day, Value: &v})
		}
		out = append(out, series)
	}
	return out, nil
}

func intPtr(v int) *int { return &v }

// MeasurementPoint is one stored measurement passed to BuildChart.
type MeasurementPoint struct {
	EventID             string
	OccurredAt          time.Time
	WeightG             *int
	LengthMM            *int
	HeadCircumferenceMM *int
}

// ChartResult is the payload for a growth chart: measured points plus the WHO
// percentile curves. Available=false carries the reason (usually missing sex).
type ChartResult struct {
	Available bool          `json:"available"`
	Reason    string        `json:"reason,omitempty"`
	Indicator string        `json:"indicator,omitempty"`
	Table     string        `json:"table,omitempty"`
	Label     string        `json:"label,omitempty"`
	Unit      string        `json:"unit,omitempty"`
	Sex       string        `json:"sex,omitempty"`
	Reference string        `json:"reference,omitempty"`
	FromDay   int           `json:"from_day,omitempty"`
	ToDay     int           `json:"to_day,omitempty"`
	Points    []ChartPoint  `json:"points,omitempty"`
	Curves    []CurveSeries `json:"curves,omitempty"`
	Note      string        `json:"note,omitempty"`
}

// BuildChart assembles a growth chart for one indicator. It never invents a
// sex: without male or female in the profile the chart is unavailable.
func BuildChart(indicator, sex string, birthAt time.Time, gestationalAgeDays *int, loc *time.Location,
	ms []MeasurementPoint, fromDay, toDay int) ChartResult {
	if loc == nil {
		loc = time.UTC
	}
	name := indicator
	if name == "" {
		name = "weight"
	}
	table, label, unit, ok := ChartIndicator(name)
	if !ok {
		return ChartResult{Available: false, Reason: "indicator must be one of weight, length, head, bmi", Indicator: name}
	}
	if sex != "male" && sex != "female" {
		return ChartResult{Available: false, Indicator: name,
			Reason: "sex not recorded in the profile; WHO growth charts are sex-specific. Record it with `newborn profile update --sex male|female`."}
	}
	points := make([]ChartPoint, 0, len(ms))
	for _, m := range ms {
		as := Assess(Input{
			Sex: sex, BirthAt: birthAt, GestationalAgeDays: gestationalAgeDays, OccurredAt: m.OccurredAt,
			WeightG: m.WeightG, LengthMM: m.LengthMM, HeadCircumferenceMM: m.HeadCircumferenceMM, Location: loc,
		})
		pt := ChartPoint{
			EventID:    m.EventID,
			OccurredAt: m.OccurredAt.In(loc).Format(time.RFC3339),
			Day:        as.AgeDaysUsed,
			AgeDays:    as.AgeDays,
			Corrected:  as.CorrectedAge,
		}
		var indName string
		switch name {
		case "weight":
			indName = WeightForAge
			if m.WeightG != nil {
				v := float64(*m.WeightG) / 1000
				pt.Value = &v
			}
		case "length":
			indName = LengthForAge
			if m.LengthMM != nil {
				v := float64(*m.LengthMM) / 10
				pt.Value = &v
			}
		case "head":
			indName = HeadForAge
			if m.HeadCircumferenceMM != nil {
				v := float64(*m.HeadCircumferenceMM) / 10
				pt.Value = &v
			}
		case "bmi":
			indName = BMIForAge
			if m.WeightG != nil && m.LengthMM != nil {
				cm := float64(*m.LengthMM) / 1000
				v := (float64(*m.WeightG) / 1000) / (cm * cm)
				pt.Value = &v
			}
		}
		for _, ind := range as.Indicators {
			if ind.Indicator == indName {
				pt.Z = ind.Z
				pt.Percentile = ind.Percentile
				break
			}
		}
		if pt.Value != nil {
			points = append(points, pt)
		}
	}
	if fromDay < 0 {
		fromDay = 0
	}
	if toDay <= fromDay || toDay > 1856 {
		toDay = 1856
	}
	curves, err := Curves(table, sex, fromDay, toDay, 30)
	if err != nil {
		return ChartResult{Available: false, Indicator: name, Reason: err.Error()}
	}
	return ChartResult{
		Available: true,
		Indicator: name,
		Table:     table,
		Label:     label,
		Unit:      unit,
		Sex:       sex,
		Reference: Reference,
		FromDay:   fromDay,
		ToDay:     toDay,
		Points:    points,
		Curves:    curves,
		Note: "Reference curves are the WHO Child Growth Standards; points are recorded measurements only. " +
			"Percentiles are derived from z. Corrected age is plotted at the corrected day when corrected_age is true.",
	}
}
