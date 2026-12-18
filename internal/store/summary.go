package store

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/domain"
)

// AmountTotal aggregates one supplementation kind. KnownTotalML is nil when no
// record carried a measured amount — that is different from 0 ml.
type AmountTotal struct {
	Records      int      `json:"records"`
	KnownCount   int      `json:"known_amount_records"`
	UnknownCount int      `json:"unknown_amount_records"`
	KnownTotalML *float64 `json:"known_total_ml"`
}

// FeedingSummary is the feeding part of a daily summary.
type FeedingSummary struct {
	Attempts                  int                    `json:"attempts"`
	BreastfeedingAttempts     int                    `json:"breastfeeding_attempts"`
	EffectiveSessions         int                    `json:"effective_breastfeeding_sessions"`
	UncertainSessions         int                    `json:"uncertain_breastfeeding_sessions"`
	UnknownTransferSessions   int                    `json:"breastfeeding_sessions_with_unknown_transfer"`
	BreastMinutesKnownTotal   *int                   `json:"breast_minutes_known_total"`
	BreastMinutesUnknownCount int                    `json:"breast_minutes_unknown_records"`
	BottleFeeds               int                    `json:"bottle_feeds"`
	Amounts                   map[string]AmountTotal `json:"amounts"`
	SupplementKnownTotalML    *float64               `json:"supplement_known_total_ml"`
	SupplementUnknownRecords  int                    `json:"supplement_unknown_amount_records"`
}

// DiaperSummary is the diaper part of a daily summary.
//
// StoolRecords counts every change that involves stool, and it does not require
// a stool classification: a change left as "unknown" whose note says BAB counts
// too (the parents' own wording is the observation). StoolFromNote reports how
// many of those came from the note alone, so the number never silently upgrades
// a description into a class.
type DiaperSummary struct {
	Total         int `json:"total"`
	Wet           int `json:"wet"`
	Meconium      int `json:"meconium"`
	Transitional  int `json:"transitional"`
	Mixed         int `json:"mixed"`
	Unknown       int `json:"unknown"`
	StoolRecords  int `json:"stool_records"`
	StoolFromNote int `json:"stool_records_from_note"`
}

// MeasurementSummary is the growth part of a daily summary: how many
// measurement events were recorded that day, and the latest of them.
type MeasurementSummary struct {
	Count  int          `json:"count"`
	Latest *Measurement `json:"latest"`
}

// ImmunizationItem is one immunization line in the daily summary.
type ImmunizationItem struct {
	EventID     string    `json:"event_id"`
	OccurredAt  time.Time `json:"occurred_at"`
	VaccineCode string    `json:"vaccine_code"`
	DoseNo      int       `json:"dose_no"`
	OffSchedule bool      `json:"off_schedule"`
}

// ImmunizationSummary is the immunisation part of a daily summary: the count
// and the list of doses recorded that local day.
type ImmunizationSummary struct {
	Count int                `json:"count"`
	Items []ImmunizationItem `json:"items"`
}

// TimelineEntry is one line of the chronological day view.
type TimelineEntry struct {
	At         time.Time `json:"at"`
	Kind       string    `json:"kind"`
	EventID    string    `json:"event_id"`
	Summary    string    `json:"summary"`
	RecordedBy string    `json:"recorded_by"`
	Revision   int       `json:"revision"`
}

// DataQuality makes missing data explicit instead of silently showing zeros.
type DataQuality struct {
	HasRecords         bool     `json:"has_records"`
	Missing            []string `json:"missing"`
	AdequacyAssessment string   `json:"adequacy_assessment"`
	Note               string   `json:"note"`
}

// Summary is the daily summary payload.
type Summary struct {
	Date          string              `json:"date"`
	Timezone      string              `json:"timezone"`
	GeneratedAt   time.Time           `json:"generated_at"`
	RangeStart    time.Time           `json:"range_start"`
	RangeEnd      time.Time           `json:"range_end"`
	EventCount    int                 `json:"event_count"`
	FirstEvent    *time.Time          `json:"first_event_at"`
	LastEvent     *time.Time          `json:"last_event_at"`
	Feeding       FeedingSummary      `json:"feeding"`
	Diaper        DiaperSummary       `json:"diaper"`
	Measurement   MeasurementSummary  `json:"measurement"`
	Immunizations ImmunizationSummary `json:"immunizations"`
	Timeline      []TimelineEntry     `json:"timeline"`
	DataQuality   DataQuality         `json:"data_quality"`
}

const adequacyNote = "Counts describe recorded events only. Zero means nothing was recorded for that category — " +
	"it does not prove nothing happened. This tracker does not assess whether the baby is adequately fed; " +
	"that is a clinical judgement for your paediatric team."

// DailySummary aggregates one local calendar day.
func (s *Store) DailySummary(ctx context.Context, date string) (Summary, error) {
	start, end, day, err := dayRange(date, s.loc, s.now())
	if err != nil {
		return Summary{}, &domain.ValidationError{Field: "date", Code: "invalid_value", Message: err.Error()}
	}

	// Limit -1: aggregate every event of the day. The 200-row page limit is for
	// query_events clients, not for computing the day's totals.
	events, total, err := s.QueryEvents(ctx, QueryFilter{
		From: start, To: end, Kind: "", Limit: -1, Offset: 0, IncludeVoid: false,
	})
	if err != nil {
		return Summary{}, err
	}

	sum := Summary{
		Date:        day,
		Timezone:    s.loc.String(),
		GeneratedAt: s.now().In(s.loc),
		RangeStart:  start.In(s.loc),
		RangeEnd:    end.In(s.loc),
		EventCount:  total,
		Timeline:    []TimelineEntry{},
		Feeding: FeedingSummary{
			Amounts: map[string]AmountTotal{},
		},
		Immunizations: ImmunizationSummary{Items: []ImmunizationItem{}},
	}

	for _, ev := range events {
		at := ev.OccurredAt.In(s.loc)
		if sum.FirstEvent == nil || at.Before(*sum.FirstEvent) {
			t := at
			sum.FirstEvent = &t
		}
		if sum.LastEvent == nil || at.After(*sum.LastEvent) {
			t := at
			sum.LastEvent = &t
		}
		sum.Timeline = append(sum.Timeline, TimelineEntry{
			At:         at,
			Kind:       ev.Kind,
			EventID:    ev.EventID,
			Summary:    describe(ev),
			RecordedBy: ev.RecordedBy.DisplayName,
			Revision:   ev.Revision,
		})
		switch domain.Kind(ev.Kind) {
		case domain.KindFeeding:
			accumulateFeeding(&sum.Feeding, ev)
		case domain.KindDiaper:
			accumulateDiaper(&sum.Diaper, ev)
		case domain.KindMeasurement:
			if ev.Measurement != nil {
				sum.Measurement.Count++
				// Events arrive in chronological order, so the last one wins.
				m := *ev.Measurement
				sum.Measurement.Latest = &m
			}
		case domain.KindImmunization:
			if ev.Immunization != nil {
				sum.Immunizations.Count++
				sum.Immunizations.Items = append(sum.Immunizations.Items, ImmunizationItem{
					EventID:     ev.EventID,
					OccurredAt:  at,
					VaccineCode: ev.Immunization.VaccineCode,
					DoseNo:      ev.Immunization.DoseNo,
					OffSchedule: ev.Immunization.OffSchedule,
				})
			}
		case domain.KindMilestone, domain.KindCheckup:
			// Development/prevention events are neither feeding, diaper nor
			// immunisation; they appear in the timeline but never in the
			// feeding/diaper/immunisation counters.
		}
	}

	// Deterministic ordering for the map-backed amounts (JSON marshals maps
	// sorted, but the known/unknown totals need a stable walk).
	kinds := make([]string, 0, len(sum.Feeding.Amounts))
	for k := range sum.Feeding.Amounts {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)

	sum.DataQuality = buildDataQuality(sum)
	return sum, nil
}

func accumulateFeeding(f *FeedingSummary, ev Event) {
	if ev.Feeding == nil {
		return
	}
	f.Attempts++
	switch domain.FeedingMode(ev.Feeding.Mode) {
	case domain.ModeBreastfeeding, domain.ModeBreastfeedingAndBottle:
		f.BreastfeedingAttempts++
		switch domain.TransferStatus(ev.Feeding.TransferStatus) {
		case domain.TransferEffective:
			f.EffectiveSessions++
		case domain.TransferUncertain:
			f.UncertainSessions++
		default:
			f.UnknownTransferSessions++
		}
		if ev.Feeding.DurationMin != nil {
			if f.BreastMinutesKnownTotal == nil {
				f.BreastMinutesKnownTotal = new(int)
			}
			*f.BreastMinutesKnownTotal += *ev.Feeding.DurationMin
		} else {
			f.BreastMinutesUnknownCount++
		}
	}
	if len(ev.Feeding.Amounts) > 0 {
		f.BottleFeeds++
	}
	for _, a := range ev.Feeding.Amounts {
		t := f.Amounts[a.Kind]
		t.Records++
		if a.AmountML != nil {
			t.KnownCount++
			if t.KnownTotalML == nil {
				t.KnownTotalML = new(float64)
			}
			*t.KnownTotalML += *a.AmountML
			if f.SupplementKnownTotalML == nil {
				f.SupplementKnownTotalML = new(float64)
			}
			*f.SupplementKnownTotalML += *a.AmountML
		} else {
			t.UnknownCount++
			f.SupplementUnknownRecords++
		}
		f.Amounts[a.Kind] = t
	}
}

func accumulateDiaper(d *DiaperSummary, ev Event) {
	if ev.Diaper == nil {
		return
	}
	d.Total++
	cls := domain.DiaperClass(ev.Diaper.Classification)
	switch cls {
	case domain.DiaperWet:
		d.Wet++
	case domain.DiaperMeconium:
		d.Meconium++
	case domain.DiaperTransitional:
		d.Transitional++
	case domain.DiaperMixed:
		d.Mixed++
	default:
		d.Unknown++
	}
	if cls.IsStool() {
		d.StoolRecords++
	} else if cls == domain.DiaperUnknown && noteSignalsStool(ev.Note) {
		// The class is an observation, but an undescribed change ("unknown") is
		// the only slot for a mature stool, so the parent's own wording still
		// counts as BAB. The classification itself is left untouched.
		d.StoolRecords++
		d.StoolFromNote++
	}
}

// stoolWords are the words a parent actually uses for stool. Whole-token only,
// so "BAK" and words that merely contain these letters never match.
var stoolWords = map[string]bool{
	"BAB": true, "PUP": true, "POOP": true, "STOOL": true, "FESES": true, "KOTORAN": true,
}

// negations immediately before a stool word flip its meaning ("tidak BAB").
var negations = map[string]bool{
	"TIDAK": true, "TDK": true, "TAK": true, "BELUM": true, "TANPA": true, "GAK": true, "NO": true,
}

// noteSignalsStool reports whether the note describes stool. It is a reading of
// the parent's sentence, not an inference from the baby's age.
func noteSignalsStool(note *string) bool {
	if note == nil {
		return false
	}
	upper := strings.ToUpper(*note)
	// "BAB (-)" is the parents' shorthand for no stool.
	if strings.Contains(upper, "(-)") {
		return false
	}
	words := strings.FieldsFunc(upper, func(r rune) bool {
		return (r < 'A' || r > 'Z') && (r < '0' || r > '9')
	})
	for i, w := range words {
		if !stoolWords[w] {
			continue
		}
		if i > 0 && negations[words[i-1]] {
			continue
		}
		return true
	}
	return false
}

func buildDataQuality(sum Summary) DataQuality {
	dq := DataQuality{
		HasRecords:         sum.EventCount > 0,
		Missing:            []string{},
		AdequacyAssessment: "not_provided",
		Note:               adequacyNote,
	}
	if sum.EventCount == 0 {
		dq.Missing = append(dq.Missing, "no events recorded for this day")
		return dq
	}
	if sum.Feeding.Attempts == 0 {
		dq.Missing = append(dq.Missing, "no feeding records for this day")
	}
	if sum.Diaper.Total == 0 {
		dq.Missing = append(dq.Missing, "no diaper records for this day")
	}
	if sum.Feeding.SupplementUnknownRecords > 0 {
		dq.Missing = append(dq.Missing, fmt.Sprintf(
			"%d supplement record(s) have no measured amount", sum.Feeding.SupplementUnknownRecords))
	}
	if sum.Feeding.BreastMinutesUnknownCount > 0 {
		dq.Missing = append(dq.Missing, fmt.Sprintf(
			"%d breastfeeding record(s) have no duration", sum.Feeding.BreastMinutesUnknownCount))
	}
	return dq
}

// describe renders a short, factual one-line description of an event.
func describe(ev Event) string {
	switch domain.Kind(ev.Kind) {
	case domain.KindFeeding:
		if ev.Feeding == nil {
			return "feeding"
		}
		f := ev.Feeding
		parts := ""
		switch domain.FeedingMode(f.Mode) {
		case domain.ModeBreastfeeding:
			parts = "breastfeeding"
		case domain.ModeBottle:
			parts = "bottle feed"
		default:
			parts = "breastfeeding + bottle"
		}
		if f.BreastSide != nil && *f.BreastSide != "unknown" {
			parts += " (" + *f.BreastSide + ")"
		}
		if f.DurationMin != nil {
			parts += fmt.Sprintf(" %dm", *f.DurationMin)
		}
		switch domain.TransferStatus(f.TransferStatus) {
		case domain.TransferEffective:
			parts += ", transfer effective (observed)"
		case domain.TransferUncertain:
			parts += ", transfer uncertain"
		}
		for _, a := range f.Amounts {
			if a.AmountML == nil {
				parts += fmt.Sprintf(", %s amount unknown", a.Kind)
			} else {
				parts += fmt.Sprintf(", %s %.1fml", a.Kind, *a.AmountML)
			}
		}
		if ev.Status == "void" {
			parts += " [void]"
		}
		return parts
	case domain.KindDiaper:
		if ev.Diaper == nil {
			return "diaper"
		}
		out := "diaper " + ev.Diaper.Classification
		if ev.Diaper.Classification == string(domain.DiaperUnknown) && noteSignalsStool(ev.Note) {
			out += ", BAB (catatan)"
		}
		if ev.Status == "void" {
			out += " [void]"
		}
		return out
	case domain.KindMeasurement:
		if ev.Measurement == nil {
			return "measurement"
		}
		m := ev.Measurement
		parts := "measurement"
		first := true
		add := func(s string) {
			if first {
				parts += " " + s
				first = false
			} else {
				parts += ", " + s
			}
		}
		if m.WeightG != nil {
			add(fmt.Sprintf("weight %dg", *m.WeightG))
		}
		if m.LengthMM != nil {
			add(fmt.Sprintf("length %dmm", *m.LengthMM))
		}
		if m.HeadCircumferenceMM != nil {
			add(fmt.Sprintf("head %dmm", *m.HeadCircumferenceMM))
		}
		if ev.Status == "void" {
			parts += " [void]"
		}
		return parts
	case domain.KindImmunization:
		if ev.Immunization == nil {
			return "immunization"
		}
		out := fmt.Sprintf("immunization %s dose %d", ev.Immunization.VaccineCode, ev.Immunization.DoseNo)
		if ev.Immunization.OffSchedule {
			out += " (off-schedule)"
		}
		if ev.Status == "void" {
			out += " [void]"
		}
		return out
	case domain.KindMilestone:
		if ev.Milestone == nil {
			return "milestone"
		}
		out := "milestone " + ev.Milestone.MilestoneCode
		if ev.Milestone.AchievedAt != nil && *ev.Milestone.AchievedAt != "" {
			out += " (achieved " + *ev.Milestone.AchievedAt + ")"
		}
		if ev.Status == "void" {
			out += " [void]"
		}
		return out
	case domain.KindCheckup:
		if ev.Checkup == nil {
			return "checkup"
		}
		out := "checkup " + ev.Checkup.CheckupCode
		if ev.Status == "void" {
			out += " [void]"
		}
		return out
	}
	return ev.Kind
}
