// Package immunization computes a child's immunisation schedule status from
// versioned reference rows and recorded immunisation events. It is pure Go: no
// database, no clock, no network. The store loads the reference rows and the
// recorded events, then this package derives due dates, windows and catch-up
// hints.
//
// Rules that matter clinically:
//   - due dates are calendar-based: local birth date + calendar months
//     (time.AddDate(0, m, 0)) or + whole days, never an average month length;
//   - a late dose is continued, never restarted (IDAI S16/S17);
//   - when no official catch-up rule exists the response says so by omitting
//     the hint instead of inventing an interval;
//   - the returned status enum is one of given | due | overdue | not_yet_due |
//     optional | missed. Any Indonesian wording ("terlewat") belongs to the
//     presentation layer, not here.
package immunization

import (
	"sort"
	"time"
)

// Status values. These are the stable JSON enum.
const (
	StatusGiven     = "given"
	StatusDue       = "due"
	StatusOverdue   = "overdue"
	StatusNotYetDue = "not_yet_due"
	StatusOptional  = "optional"
	StatusMissed    = "missed"
)

// SourceInfo names the guideline document behind a schedule version.
type SourceInfo struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url,omitempty"`
}

// ScheduleInfo is the version metadata echoed with every result.
type ScheduleInfo struct {
	ID            string     `json:"id"`
	Label         string     `json:"label"`
	EffectiveFrom string     `json:"effective_from,omitempty"`
	Source        SourceInfo `json:"source"`
	Notes         *string    `json:"notes,omitempty"`
}

// Dose is one reference schedule row (ref_vaccine_dose).
type Dose struct {
	ID           string
	VaccineCode  string
	DoseNo       int
	AgeMinDays   *int
	AgeMinMonths *int
	AgeMaxDays   *int
	AgeMaxMonths *int
	AgeLabel     string
	Programme    bool
	Optional     bool
	Route        string
	DoseText     string
	SourceRef    string
	Notes        *string
	// ApplicableIf holds parsed condition tokens from ref_vaccine_dose.applicable_if
	// (empty when the row applies unconditionally).
	ApplicableIf []string
}

// CatchUpRule is one official catch-up row (ref_catchup_rule). Nil bounds mean
// the source does not state that bound; they are never guessed.
type CatchUpRule struct {
	VaccineCode     string
	MinIntervalDays *int
	MaxAgeDays      *int
	MaxAgeMonths    *int
	MaxDoses        *int
	SourceRef       string
	Notes           *string
}

// Given is one active recorded immunisation event.
type Given struct {
	EventID     string
	OccurredAt  time.Time
	VaccineCode string
	DoseNo      int
	Facility    *string
	BatchNo     *string
}

// Input is everything Compute needs.
type Input struct {
	BirthAt  time.Time
	Location *time.Location
	AsOf     time.Time
	Schedule ScheduleInfo
	Doses    []Dose
	Rules    []CatchUpRule
	Given    []Given
}

// GivenInfo is the recorded event that satisfies a dose.
type GivenInfo struct {
	EventID    string    `json:"event_id"`
	OccurredAt time.Time `json:"occurred_at"`
	Facility   *string   `json:"facility,omitempty"`
	BatchNo    *string   `json:"batch_no,omitempty"`
	// Doses lists every dose number recorded for this vaccine_code, so a caller
	// can see the series position without a second query.
	Doses []int `json:"doses"`
}

// CatchUp is the catch-up hint attached to an overdue/missed dose. A nil hint
// means no official catch-up rule applies (or its maximum age has passed).
type CatchUp struct {
	Available          bool    `json:"available"`
	MinIntervalDays    *int    `json:"min_interval_days,omitempty"`
	MaxAgeDays         *int    `json:"max_age_days,omitempty"`
	MaxAgeMonths       *int    `json:"max_age_months,omitempty"`
	Basis              string  `json:"basis"`
	ContinueNotRestart bool    `json:"continue_not_restart"`
	EarliestNextDate   string  `json:"earliest_next_date"`
	Notes              *string `json:"notes,omitempty"`
}

// DoseStatus is the computed state of one scheduled dose.
type DoseStatus struct {
	ID          string     `json:"id"`
	VaccineCode string     `json:"vaccine_code"`
	DoseNo      int        `json:"dose_no"`
	AgeLabel    string     `json:"age_label"`
	DueDate     string     `json:"due_date"`
	WindowEnd   string     `json:"window_end"`
	Status      string     `json:"status"`
	Programme   bool       `json:"programme"`
	Optional    bool       `json:"optional"`
	Route       string     `json:"route,omitempty"`
	DoseText    string     `json:"dose_text,omitempty"`
	SourceRef   string     `json:"source_ref"`
	Notes       *string    `json:"notes,omitempty"`
	Given       *GivenInfo `json:"given,omitempty"`
	CatchUp     *CatchUp   `json:"catch_up,omitempty"`
	// ApplicableIf is omitted when the row applies unconditionally.
	ApplicableIf []string `json:"applicable_if,omitempty"`
}

// StatusResult is the full schedule view for one child at one date.
type StatusResult struct {
	Schedule    ScheduleInfo `json:"schedule"`
	AsOf        string       `json:"as_of"`
	BirthDate   string       `json:"birth_date"`
	GeneratedAt time.Time    `json:"generated_at"`
	// NextDue holds every non-given, non-optional dose at the earliest upcoming
	// due date (several vaccines share 1 month, 2 months, ...). Empty when none.
	NextDue     []DoseStatus `json:"next_due"`
	NextDueDate string       `json:"next_due_date,omitempty"`
	// Overdue carries late doses (status overdue or missed); the status field
	// still distinguishes a catch-up-eligible dose from a truly missed one.
	Overdue  []DoseStatus `json:"overdue"`
	Optional []DoseStatus `json:"optional"`
	Doses    []DoseStatus `json:"doses"`
	Notes    []string     `json:"notes,omitempty"`
}

// AddMonths adds calendar months to a date using Go's AddDate rule. Go
// normalises month overflow: 31 January + 1 month becomes 3 March (or 2 March
// in a leap year) because 31 February does not exist. The tracker documents and
// tests this rule rather than inventing an end-of-month clamp, so a due date is
// always a real, reproducible calendar date.
func AddMonths(date time.Time, months int) time.Time {
	return date.AddDate(0, months, 0)
}

// DueDate returns the local birth date plus the dose's minimum age. Calendar
// months take precedence when both are set: bOPV dose 1 prints "0-1 bulan", so
// age_min_days=0 records the earliest day while age_min_months=1 is the
// scheduled due date (research section 2.4 puts bOPV1 at the 1-month visit).
// Doses bounded only in days (HB-0 <24 h) use the day field.
func DueDate(birthDate time.Time, ageDays, ageMonths *int) time.Time {
	switch {
	case ageMonths != nil:
		return AddMonths(birthDate, *ageMonths)
	case ageDays != nil:
		return birthDate.AddDate(0, 0, *ageDays)
	default:
		return birthDate
	}
}

func maxAgeDate(birthDate time.Time, days, months *int) *time.Time {
	switch {
	case days != nil:
		d := birthDate.AddDate(0, 0, *days)
		return &d
	case months != nil:
		d := AddMonths(birthDate, *months)
		return &d
	default:
		return nil
	}
}

// Compute derives the status of every dose in the schedule.
func Compute(in Input) StatusResult {
	loc := in.Location
	if loc == nil {
		loc = time.UTC
	}
	birth := in.BirthAt.In(loc)
	birthDate := time.Date(birth.Year(), birth.Month(), birth.Day(), 0, 0, 0, 0, loc)
	asOf := in.AsOf.In(loc)
	asOfDate := time.Date(asOf.Year(), asOf.Month(), asOf.Day(), 0, 0, 0, 0, loc)

	// Index given events by vaccine_code and by (code, dose_no). When more than
	// one active row exists (for example after an uncorrected duplicate), the
	// latest occurrence is the one reported.
	givenByVaccine := map[string][]Given{}
	givenByDose := map[string]Given{}
	for _, g := range in.Given {
		givenByVaccine[g.VaccineCode] = append(givenByVaccine[g.VaccineCode], g)
		key := doseKey(g.VaccineCode, g.DoseNo)
		if cur, ok := givenByDose[key]; !ok || g.OccurredAt.After(cur.OccurredAt) {
			givenByDose[key] = g
		}
	}
	for _, list := range givenByVaccine {
		sort.Slice(list, func(i, j int) bool { return list[i].OccurredAt.Before(list[j].OccurredAt) })
	}
	dosesByVaccine := map[string][]Dose{}
	for _, d := range in.Doses {
		dosesByVaccine[d.VaccineCode] = append(dosesByVaccine[d.VaccineCode], d)
	}
	for _, list := range dosesByVaccine {
		sort.Slice(list, func(i, j int) bool { return list[i].DoseNo < list[j].DoseNo })
	}
	rulesByVaccine := map[string]CatchUpRule{}
	for _, r := range in.Rules {
		rulesByVaccine[r.VaccineCode] = r
	}

	dueByDoseKey := map[string]time.Time{}
	for _, d := range in.Doses {
		dueByDoseKey[doseKey(d.VaccineCode, d.DoseNo)] = DueDate(birthDate, d.AgeMinDays, d.AgeMinMonths)
	}

	out := StatusResult{
		Schedule:  in.Schedule,
		AsOf:      asOfDate.Format("2006-01-02"),
		BirthDate: birthDate.Format("2006-01-02"),
		NextDue:   []DoseStatus{},
		Overdue:   []DoseStatus{},
		Optional:  []DoseStatus{},
		Doses:     []DoseStatus{},
	}
	if len(in.Rules) == 0 {
		out.Notes = append(out.Notes, "No catch-up rules are seeded for this schedule; late doses are not given an invented interval.")
	}

	for _, d := range in.Doses {
		due := dueByDoseKey[doseKey(d.VaccineCode, d.DoseNo)]
		rule, hasRule := rulesByVaccine[d.VaccineCode]
		windowEnd := doseWindowEnd(birthDate, d, dosesByVaccine[d.VaccineCode], dueByDoseKey, rule, hasRule)
		var maxAge *time.Time
		if hasRule {
			maxAge = maxAgeDate(birthDate, rule.MaxAgeDays, rule.MaxAgeMonths)
		}

		ds := DoseStatus{
			ID:           d.ID,
			VaccineCode:  d.VaccineCode,
			DoseNo:       d.DoseNo,
			AgeLabel:     d.AgeLabel,
			DueDate:      due.Format("2006-01-02"),
			WindowEnd:    windowEnd.Format("2006-01-02"),
			Programme:    d.Programme,
			Optional:     d.Optional,
			Route:        d.Route,
			DoseText:     d.DoseText,
			SourceRef:    d.SourceRef,
			Notes:        d.Notes,
			ApplicableIf: d.ApplicableIf,
		}

		if g, ok := givenByDose[doseKey(d.VaccineCode, d.DoseNo)]; ok {
			ds.Status = StatusGiven
			ds.Given = &GivenInfo{
				EventID:    g.EventID,
				OccurredAt: g.OccurredAt.In(loc),
				Facility:   g.Facility,
				BatchNo:    g.BatchNo,
				Doses:      doseNumbers(givenByVaccine[d.VaccineCode]),
			}
		} else if d.Optional {
			// Optional vaccines are reported separately with their own due date
			// and never mixed into the due/overdue lists.
			ds.Status = StatusOptional
		} else {
			switch {
			case asOfDate.Before(due):
				ds.Status = StatusNotYetDue
			case !asOfDate.After(windowEnd):
				ds.Status = StatusDue
			case hasRule && maxAge != nil && asOfDate.After(*maxAge):
				// Past the window and past the official catch-up maximum age:
				// the dose can no longer be given on this schedule.
				ds.Status = StatusMissed
			default:
				// Past the window while still catch-up-able (or with no catch-up
				// rule at all). The design text mentions "no catch-up rule" under
				// missed; the conservative reading taken here is that a dose with
				// no official ceiling is late (overdue) and still worth giving
				// (continue, never restart), with no invented interval. The TestBaby
				// fixture (HB-0 at 2026-12-18, no hepB catch-up row) requires
				// overdue rather than missed.
				ds.Status = StatusOverdue
			}
		}

		if (ds.Status == StatusOverdue || ds.Status == StatusMissed) && hasRule {
			maxPassed := maxAge != nil && asOfDate.After(*maxAge)
			if !maxPassed {
				ds.CatchUp = buildCatchUp(rule, givenByVaccine[d.VaccineCode], asOfDate, loc)
			}
		}

		out.Doses = append(out.Doses, ds)
		if ds.Optional {
			out.Optional = append(out.Optional, ds)
		}
		if ds.Status == StatusOverdue || ds.Status == StatusMissed {
			out.Overdue = append(out.Overdue, ds)
		}
	}

	sortStatuses := func(s []DoseStatus) {
		sort.SliceStable(s, func(i, j int) bool {
			if s[i].DueDate != s[j].DueDate {
				return s[i].DueDate < s[j].DueDate
			}
			if s[i].VaccineCode != s[j].VaccineCode {
				return s[i].VaccineCode < s[j].VaccineCode
			}
			return s[i].DoseNo < s[j].DoseNo
		})
	}
	sortStatuses(out.Doses)
	sortStatuses(out.Overdue)
	sortStatuses(out.Optional)

	// Next due: the earliest due date among non-given, non-optional doses that
	// are due or not yet due; every dose at that date is returned.
	nextDate := ""
	for _, ds := range out.Doses {
		if ds.Optional || ds.Given != nil {
			continue
		}
		if ds.Status != StatusDue && ds.Status != StatusNotYetDue {
			continue
		}
		if nextDate == "" || ds.DueDate < nextDate {
			nextDate = ds.DueDate
		}
	}
	if nextDate != "" {
		out.NextDueDate = nextDate
		for _, ds := range out.Doses {
			if ds.Optional || ds.Given != nil {
				continue
			}
			if (ds.Status == StatusDue || ds.Status == StatusNotYetDue) && ds.DueDate == nextDate {
				out.NextDue = append(out.NextDue, ds)
			}
		}
	}
	return out
}

// doseWindowEnd applies the documented precedence: explicit age_max, then the
// next dose of the same vaccine in the same schedule, then the catch-up maximum
// age, then one calendar month after the due date.
func doseWindowEnd(birthDate time.Time, d Dose, sameVaccine []Dose, dueByKey map[string]time.Time, rule CatchUpRule, hasRule bool) time.Time {
	if end := maxAgeDate(birthDate, d.AgeMaxDays, d.AgeMaxMonths); end != nil {
		return *end
	}
	for _, next := range sameVaccine {
		if next.DoseNo > d.DoseNo {
			if due, ok := dueByKey[doseKey(next.VaccineCode, next.DoseNo)]; ok {
				return due
			}
		}
	}
	if hasRule {
		if end := maxAgeDate(birthDate, rule.MaxAgeDays, rule.MaxAgeMonths); end != nil {
			return *end
		}
	}
	return AddMonths(dueByKey[doseKey(d.VaccineCode, d.DoseNo)], 1)
}

func buildCatchUp(rule CatchUpRule, sameVaccine []Given, asOfDate time.Time, loc *time.Location) *CatchUp {
	cu := &CatchUp{
		Available:          true,
		MinIntervalDays:    rule.MinIntervalDays,
		MaxAgeDays:         rule.MaxAgeDays,
		MaxAgeMonths:       rule.MaxAgeMonths,
		Basis:              rule.SourceRef,
		ContinueNotRestart: true,
		Notes:              rule.Notes,
	}
	earliest := asOfDate
	if len(sameVaccine) > 0 && rule.MinIntervalDays != nil {
		last := sameVaccine[len(sameVaccine)-1].OccurredAt.In(loc)
		lastDate := time.Date(last.Year(), last.Month(), last.Day(), 0, 0, 0, 0, loc)
		candidate := lastDate.AddDate(0, 0, *rule.MinIntervalDays)
		if candidate.After(earliest) {
			earliest = candidate
		}
	}
	cu.EarliestNextDate = earliest.Format("2006-01-02")
	return cu
}

func doseKey(code string, doseNo int) string {
	return code + "#" + itoa(doseNo)
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func doseNumbers(list []Given) []int {
	seen := map[int]bool{}
	out := []int{}
	for _, g := range list {
		if !seen[g.DoseNo] {
			seen[g.DoseNo] = true
			out = append(out, g.DoseNo)
		}
	}
	sort.Ints(out)
	return out
}
