// Package milestone computes a child's developmental milestone checklist
// status from reference items and recorded milestone events. It is pure Go: no
// database, no clock, no network.
//
// Wording rules: the only statuses are observed | not_observed | upcoming.
// "not_observed" is never renamed to delayed or any diagnostic word, no
// percentage score is computed, and a missed item stays in the list for later
// bands rather than being dropped. CDC items are a surveillance checklist and
// KPSP items are screening prompts stored as observed-or-not; neither produces
// a diagnosis here.
//
// Age bands use the chronological local date (birth date + calendar months).
// Corrected age is reported as a labelled secondary field when GA < 37w0d and
// chronological age < 24 months, using the same helper as growth.
//
// Compute requires AsOf; a zero AsOf returns a zero Result (no wall-clock
// fallback — callers supply the evaluation instant).
package milestone

import (
	"sort"
	"time"

	agepkg "github.com/afdalwahyu/newborn-tracker/internal/age"
	"github.com/afdalwahyu/newborn-tracker/internal/growth"
)

// Status values are the stable JSON enum.
const (
	StatusObserved    = "observed"
	StatusNotObserved = "not_observed"
	StatusUpcoming    = "upcoming"
)

// DefaultUpcomingWindowDays is how far before a band's expected age the items
// of the next band are surfaced as upcoming.
const DefaultUpcomingWindowDays = 30

// Bilingual wording for a not-recorded milestone item. The English text is the
// payload default; the Indonesian text is its `_id` sibling, the one the CLI
// and parent replies show. Keep both strings here and nowhere else.
const (
	NotObservedTextEN = "not yet seen — mention at the next checkup"
	NotObservedTextID = "belum terlihat — sampaikan saat kontrol berikutnya"
)

const correctedAgeNoteEN = "Corrected age is shown as a secondary field for a preterm birth " +
	"(GA < 37w0d) until 24 months chronological; status bands use chronological age."

const correctedAgeNoteID = "Usia koreksi ditampilkan sebagai field sekunder untuk kelahiran prematur " +
	"(GA < 37w0d) sampai 24 bulan kronologis; band status memakai usia kronologis."

const (
	milestoneNotesEN = "Milestones are a surveillance checklist and KPSP items are screening prompts; " +
		"this is not a diagnosis and no score is computed."
	notObservedNoteEN = "An item that is not recorded is shown as '" + NotObservedTextEN +
		"', not as a delayed development label."

	milestoneNotesID = "Milestone adalah daftar pemantauan dan KPSP adalah petunjuk skrining; " +
		"ini bukan diagnosis dan tidak ada skor yang dihitung."
	notObservedNoteID = "Item yang ditandai belum terlihat adalah pengingat untuk disampaikan " +
		"saat kontrol berikutnya, bukan label keterlambatan."
)

// SourceInfo names the reference document behind a set of items.
type SourceInfo struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url,omitempty"`
}

// Item is one reference milestone row (ref_milestone).
type Item struct {
	Code        string
	SourceSet   string
	AgeMonths   int
	Domain      string
	TextOrig    string
	TextID      *string
	IsScreening bool
	SourceRef   string
	Notes       *string
}

// Recorded is one active recorded milestone event joined with its detail row.
type Recorded struct {
	EventID       string
	MilestoneCode string
	OccurredAt    time.Time
	AchievedAt    *string
	ObservedBy    string
	Note          *string
	SourceSet     string
	AgeMonths     int
	TextOrig      string
	TextID        *string
	Domain        string
	SourceRef     string
}

// Observation is the recorded event attached to an observed item.
type Observation struct {
	EventID    string  `json:"event_id"`
	OccurredAt string  `json:"occurred_at"`
	AchievedAt *string `json:"achieved_at,omitempty"`
	ObservedBy string  `json:"observed_by"`
	Note       *string `json:"note,omitempty"`
}

// Age is the age block returned with the checklist. Chronological age drives
// the bands; corrected age is labelled and only present for preterm births
// under 24 months chronological.
type Age struct {
	Days               int    `json:"days"`
	Months             int    `json:"months"`
	CorrectedAge       bool   `json:"corrected_age"`
	CorrectedAgeDays   *int   `json:"corrected_age_days,omitempty"`
	CorrectedAgeMonths *int   `json:"corrected_age_months,omitempty"`
	CorrectionDays     *int   `json:"correction_days,omitempty"`
	CorrectedAgeLabel  string `json:"corrected_age_label,omitempty"`
	AgeBasis           string `json:"age_basis"`
}

// ItemStatus is one computed milestone row.
type ItemStatus struct {
	Code        string       `json:"code"`
	SourceSet   string       `json:"source_set"`
	AgeMonths   int          `json:"age_months"`
	Domain      string       `json:"domain"`
	TextOrig    string       `json:"text_orig"`
	TextID      *string      `json:"text_id,omitempty"`
	IsScreening bool         `json:"is_screening"`
	SourceRef   string       `json:"source_ref"`
	Status      string       `json:"status"`
	BandDueDate string       `json:"band_due_date"`
	Observed    *Observation `json:"observed,omitempty"`
	Notes       *string      `json:"notes,omitempty"`
}

// Result is the checklist view for one child at one date.
type Result struct {
	AsOf               string         `json:"as_of"`
	BirthDate          string         `json:"birth_date"`
	Age                Age            `json:"age"`
	UpcomingWindowDays int            `json:"upcoming_window_days"`
	StatusKey          string         `json:"status_key"`
	StatusText         string         `json:"status_text"`
	StatusTextID       string         `json:"status_text_id"`
	Counts             map[string]int `json:"counts"`
	Sources            []SourceInfo   `json:"sources"`
	Items              []ItemStatus   `json:"items"`
	Notes              []string       `json:"notes"`
	NotesID            []string       `json:"notes_id"`
}

// Input is everything Compute needs.
type Input struct {
	BirthAt            time.Time
	GestationalAgeDays *int
	Location           *time.Location
	AsOf               time.Time
	Items              []Item
	Recorded           []Recorded
	UpcomingWindowDays int
	IncludeUpcoming    bool
	Sources            []SourceInfo
}

// AddMonths adds calendar months using the shared internal/age rule.
func AddMonths(date time.Time, months int) time.Time {
	return agepkg.AddMonths(date, months)
}

// CompletedMonths is the number of whole calendar months between two local
// dates, using the shared internal/age boundary rule.
func CompletedMonths(birthDate, asOfDate time.Time) int {
	return agepkg.CompletedMonths(birthDate, asOfDate)
}

// Compute derives the checklist status for every supplied item. Recorded items
// are always shown as observed. Items whose band is due and not recorded are
// not_observed; items of the next band within the upcoming window are upcoming
// (omitted when IncludeUpcoming is false). Future bands further out are not
// listed yet.
func Compute(in Input) Result {
	loc := in.Location
	if loc == nil {
		loc = time.UTC
	}
	now := in.AsOf
	if now.IsZero() {
		return Result{}
	}
	birth := in.BirthAt.In(loc)
	birthDate := agepkg.LocalDate(birth, loc)
	asOfDate := agepkg.LocalDate(now, loc)
	window := in.UpcomingWindowDays
	if window == 0 {
		window = DefaultUpcomingWindowDays
	}

	ageDays := growth.AgeDays(birth, now, loc)
	months := agepkg.CompletedMonths(birthDate, asOfDate)
	used, corrected, correctionDays := growth.CorrectedAgeDays(ageDays, in.GestationalAgeDays)
	age := Age{
		Days:         ageDays,
		Months:       months,
		CorrectedAge: corrected,
		AgeBasis:     "chronological local date",
	}
	if corrected {
		cd := used
		cm := 0
		if correctionDays > 0 {
			shiftedBirth := birthDate.AddDate(0, 0, correctionDays)
			cm = agepkg.CompletedMonths(shiftedBirth, asOfDate)
			if cm < 0 {
				cm = 0
			}
		}
		age.CorrectedAgeDays = &cd
		age.CorrectedAgeMonths = &cm
		age.CorrectionDays = &correctionDays
		age.CorrectedAgeLabel = "corrected age (GA < 37w0d, until 24 months chronological)"
	}

	// Keep the latest active record per code.
	recByCode := map[string]Recorded{}
	for _, r := range in.Recorded {
		cur, ok := recByCode[r.MilestoneCode]
		if !ok || r.OccurredAt.After(cur.OccurredAt) {
			recByCode[r.MilestoneCode] = r
		}
	}

	// Determine the next future band (smallest band whose due date is after
	// asOfDate). Only that band can be "upcoming".
	type bandDue struct {
		months int
		due    time.Time
	}
	bands := map[int]time.Time{}
	for _, it := range in.Items {
		if _, ok := bands[it.AgeMonths]; !ok {
			bands[it.AgeMonths] = agepkg.AddMonths(birthDate, it.AgeMonths)
		}
	}
	nextBand := -1
	var nextDue time.Time
	for m, due := range bands {
		if due.After(asOfDate) {
			if nextBand == -1 || m < nextBand {
				nextBand = m
				nextDue = due
			}
		}
	}
	upcomingActive := nextBand >= 0 && !nextDue.After(asOfDate.AddDate(0, 0, window))
	upcomingDue := nextBand >= 0 && nextDue.After(asOfDate)

	out := Result{
		AsOf:               asOfDate.Format("2006-01-02"),
		BirthDate:          birthDate.Format("2006-01-02"),
		Age:                age,
		UpcomingWindowDays: window,
		StatusKey:          StatusNotObserved,
		StatusText:         NotObservedTextEN,
		StatusTextID:       NotObservedTextID,
		Counts: map[string]int{
			StatusObserved: 0, StatusNotObserved: 0, StatusUpcoming: 0,
		},
		Sources: in.Sources,
		Items:   []ItemStatus{},
		Notes:   []string{},
		NotesID: []string{},
	}
	if out.Sources == nil {
		out.Sources = []SourceInfo{}
	}
	if corrected {
		out.Notes = append(out.Notes, correctedAgeNoteEN)
		out.NotesID = append(out.NotesID, correctedAgeNoteID)
	}
	out.Notes = append(out.Notes, milestoneNotesEN, notObservedNoteEN)
	out.NotesID = append(out.NotesID, milestoneNotesID, notObservedNoteID)

	for _, it := range in.Items {
		due := bands[it.AgeMonths]
		row := ItemStatus{
			Code:        it.Code,
			SourceSet:   it.SourceSet,
			AgeMonths:   it.AgeMonths,
			Domain:      it.Domain,
			TextOrig:    it.TextOrig,
			TextID:      it.TextID,
			IsScreening: it.IsScreening,
			SourceRef:   it.SourceRef,
			BandDueDate: due.Format("2006-01-02"),
			Notes:       it.Notes,
		}
		if rec, ok := recByCode[it.Code]; ok {
			row.Status = StatusObserved
			row.Observed = &Observation{
				EventID:    rec.EventID,
				OccurredAt: rec.OccurredAt.In(loc).Format(time.RFC3339),
				AchievedAt: rec.AchievedAt,
				ObservedBy: rec.ObservedBy,
				Note:       rec.Note,
			}
		} else if !asOfDate.Before(due) {
			row.Status = StatusNotObserved
		} else if it.AgeMonths == nextBand && upcomingActive && upcomingDue {
			if !in.IncludeUpcoming {
				continue
			}
			row.Status = StatusUpcoming
		} else {
			continue
		}
		out.Counts[row.Status]++
		out.Items = append(out.Items, row)
	}

	sort.SliceStable(out.Items, func(i, j int) bool {
		if out.Items[i].AgeMonths != out.Items[j].AgeMonths {
			return out.Items[i].AgeMonths < out.Items[j].AgeMonths
		}
		return out.Items[i].Code < out.Items[j].Code
	})
	return out
}
