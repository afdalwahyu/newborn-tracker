// Package checkup computes a child's checkup/schedule status from reference
// rows and recorded checkup events. It is pure Go: no database, no clock, no
// network.
//
// Status vocabulary is descriptive, never accusatory:
//
//	done | window_open | due | upcoming | not_recorded
//
// done comes ONLY from a recorded checkup event. Other recorded events that
// fall in the window (immunisation, measurement) are reported as evidence and
// never complete a checkup. A closed window with no record is not_recorded
// ("tidak ada catatan; bila sudah dilakukan, catat"), never done and never
// silently overdue.
//
// Windows are data-driven by each row's window_mode: "hours" uses
// age_min_hours/age_max_hours measured from the birth instant with inclusive
// endpoints; "months" uses a half-open [age_min_months, age_max_months) month
// window; "tracker" (default/empty) carries no source window: it is due at the
// nominal age (birth + age_min_hours when set, else age_min_months, else
// age_months, else birth), open until the next scheduled item of the same
// source set and kind or close_at_months when set, labelled window_source
// "tracker_convention". Rows with window_mode "hours" or "months" are labelled
// "source_window".
//
// Compute requires AsOf; a zero AsOf returns a zero Result (no wall-clock
// fallback — callers supply the evaluation instant).
package checkup

import (
	"sort"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/age"
)

// Status values are the stable JSON enum.
const (
	StatusDone        = "done"
	StatusWindowOpen  = "window_open"
	StatusDue         = "due"
	StatusUpcoming    = "upcoming"
	StatusNotRecorded = "not_recorded"
)

// Window source labels.
const (
	WindowSourceSource  = "source_window"
	WindowSourceTracker = "tracker_convention"
)

// NotRecordedTextEN/NotRecordedTextID are the parent-facing wording for a
// closed window with no record. English is the payload default; the Indonesian
// text is the `_id` sibling the CLI and parent replies show.
const (
	NotRecordedTextEN = "no record; record it if it happened"
	NotRecordedTextID = "tidak ada catatan; bila sudah dilakukan, catat"
)

// StatusText returns the English and Indonesian parent-facing wording for a
// checkup status key. The status key stays the machine enum; these labels are
// what the CLI and replies show.
func StatusText(status string) (en, id string) {
	switch status {
	case StatusDone:
		return "recorded", "tercatat"
	case StatusWindowOpen:
		return "window open", "masa kontrol berlangsung"
	case StatusDue:
		return "due now (tracker convention)", "saatnya kontrol (konvensi pelacak)"
	case StatusUpcoming:
		return "upcoming", "akan datang"
	case StatusNotRecorded:
		return NotRecordedTextEN, NotRecordedTextID
	default:
		return status, status
	}
}

// SourceInfo names the reference document behind a checkup row.
type SourceInfo struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url,omitempty"`
}

// Window modes declared by ref_checkup.window_mode.
const (
	WindowModeHours   = "hours"
	WindowModeMonths  = "months"
	WindowModeTracker = "tracker"
)

// Ref is one reference checkup row (ref_checkup).
type Ref struct {
	Code          string
	SourceSet     string
	WindowMode    string
	CloseAtMonths *int
	Kind          string
	Title         string
	TitleEn       *string
	AgeMonths     *int
	AgeMinMonths  *int
	AgeMaxMonths  *int
	AgeMinHours   *int
	AgeMaxHours   *int
	WhatEn        *string
	WhatID        *string
	WhyEn         *string
	WhyID         *string
	Optional      bool
	SexScope      *string
	SeasonMonths  *string
	SourceRef     string
	Notes         *string
	Source        SourceInfo
	// ApplicableIf holds parsed condition tokens from ref_checkup.applicable_if
	// (empty when the row applies unconditionally).
	ApplicableIf []string
}

// Record is one active recorded checkup event.
type Record struct {
	EventID     string
	CheckupCode string
	OccurredAt  time.Time
	Facility    *string
	Note        *string
}

// EvidenceEvent is a recorded component event (immunisation or measurement)
// that happened inside a checkup window. It is evidence only, never completion.
type EvidenceEvent struct {
	EventID    string
	Kind       string
	Summary    string
	OccurredAt time.Time
}

// Evidence is a component event inside a checkup window.
type Evidence struct {
	EventID    string `json:"event_id"`
	Kind       string `json:"kind"`
	Summary    string `json:"summary"`
	OccurredAt string `json:"occurred_at"`
}

// RecordedInfo is the recorded checkup attached to a done row.
type RecordedInfo struct {
	EventID    string  `json:"event_id"`
	OccurredAt string  `json:"occurred_at"`
	Facility   *string `json:"facility,omitempty"`
	Note       *string `json:"note,omitempty"`
}

// Status is one computed checkup row.
type Status struct {
	Code          string        `json:"code"`
	SourceSet     string        `json:"source_set"`
	Kind          string        `json:"kind"`
	Title         string        `json:"title"`
	TitleEn       *string       `json:"title_en,omitempty"`
	AgeMonths     *int          `json:"age_months,omitempty"`
	DueDate       string        `json:"due_date"`
	WindowStart   string        `json:"window_start"`
	WindowEnd     string        `json:"window_end,omitempty"`
	WindowStartAt string        `json:"window_start_at,omitempty"`
	WindowEndAt   string        `json:"window_end_at,omitempty"`
	WindowSource  string        `json:"window_source"`
	Status        string        `json:"status"`
	UpcomingSoon  bool          `json:"upcoming_soon,omitempty"`
	Optional      bool          `json:"optional"`
	SexScope      *string       `json:"sex_scope,omitempty"`
	SeasonMonths  *string       `json:"season_months,omitempty"`
	WhatEn        *string       `json:"what_en,omitempty"`
	WhatID        *string       `json:"what_id,omitempty"`
	WhyEn         *string       `json:"why_en,omitempty"`
	WhyID         *string       `json:"why_id,omitempty"`
	SourceRef     string        `json:"source_ref"`
	Source        SourceInfo    `json:"source"`
	Recorded      *RecordedInfo `json:"recorded,omitempty"`
	Evidence      []Evidence    `json:"evidence"`
	Notes         *string       `json:"notes,omitempty"`
	// ApplicableIf is omitted when the row applies unconditionally.
	ApplicableIf []string `json:"applicable_if,omitempty"`
}

// Result is the schedule view for one child at one date.
type Result struct {
	AsOf         string         `json:"as_of"`
	BirthDate    string         `json:"birth_date"`
	BirthAt      string         `json:"birth_at"`
	IncludeWeigh bool           `json:"include_weigh"`
	Counts       map[string]int `json:"counts"`
	Next         *Status        `json:"next,omitempty"`
	Checkups     []Status       `json:"checkups"`
	Notes        []string       `json:"notes"`
	NotesID      []string       `json:"notes_id"`
}

// Input is everything Compute needs.
type Input struct {
	BirthAt      time.Time
	Location     *time.Location
	AsOf         time.Time
	Refs         []Ref
	Recorded     []Record
	Evidence     []EvidenceEvent
	IncludeWeigh bool
}

type window struct {
	start          time.Time
	end            time.Time // zero = open-ended
	due            time.Time
	source         string
	hourBased      bool
	derived        bool
	derivedVisitor bool
}

// Compute derives the status of every reference row.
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
	birthDate := age.LocalDate(birth, loc)
	asOfDate := age.LocalDate(now, loc)

	recByCode := map[string]Record{}
	for _, r := range in.Recorded {
		cur, ok := recByCode[r.CheckupCode]
		if !ok || r.OccurredAt.After(cur.OccurredAt) {
			recByCode[r.CheckupCode] = r
		}
	}

	// Base due instant/date for every ref, used to derive the next visit for
	// tracker-convention rows.
	dueByCode := map[string]time.Time{}
	for _, r := range in.Refs {
		dueByCode[r.Code] = baseDue(r, birth, birthDate, loc)
	}

	out := Result{
		AsOf:         asOfDate.Format("2006-01-02"),
		BirthDate:    birthDate.Format("2006-01-02"),
		BirthAt:      birth.In(loc).Format(time.RFC3339),
		IncludeWeigh: in.IncludeWeigh,
		Counts: map[string]int{
			StatusDone: 0, StatusWindowOpen: 0, StatusDue: 0,
			StatusUpcoming: 0, StatusNotRecorded: 0,
		},
		Checkups: []Status{},
		Notes:    []string{},
		NotesID:  []string{},
	}

	seenTracker := false
	var rows []Status
	for _, r := range in.Refs {
		if r.Kind == "weigh" && !in.IncludeWeigh {
			continue
		}
		w := deriveWindow(r, in.Refs, dueByCode, birth, birthDate, loc)
		if w.source == WindowSourceTracker {
			seenTracker = true
		}
		recipient := Status{
			Code:         r.Code,
			SourceSet:    r.SourceSet,
			Kind:         r.Kind,
			Title:        r.Title,
			TitleEn:      r.TitleEn,
			AgeMonths:    r.AgeMonths,
			DueDate:      w.due.In(loc).Format("2006-01-02"),
			WindowStart:  w.start.In(loc).Format("2006-01-02"),
			WindowSource: w.source,
			Optional:     r.Optional,
			SexScope:     r.SexScope,
			SeasonMonths: r.SeasonMonths,
			WhatEn:       r.WhatEn,
			WhatID:       r.WhatID,
			WhyEn:        r.WhyEn,
			WhyID:        r.WhyID,
			SourceRef:    r.SourceRef,
			Source:       r.Source,
			Evidence:     []Evidence{},
			Notes:        r.Notes,
			ApplicableIf: r.ApplicableIf,
		}
		if !w.end.IsZero() {
			recipient.WindowEnd = w.end.In(loc).Format("2006-01-02")
		}
		if w.hourBased {
			recipient.WindowStartAt = w.start.In(loc).Format(time.RFC3339)
			if !w.end.IsZero() {
				recipient.WindowEndAt = w.end.In(loc).Format(time.RFC3339)
			}
		}

		if rec, ok := recByCode[r.Code]; ok {
			recipient.Status = StatusDone
			recipient.Recorded = &RecordedInfo{
				EventID:    rec.EventID,
				OccurredAt: rec.OccurredAt.In(loc).Format(time.RFC3339),
				Facility:   rec.Facility,
				Note:       rec.Note,
			}
		} else {
			recipient.Status, recipient.UpcomingSoon = statusAt(now, asOfDate, w, r.Kind, loc)
		}

		recipient.Evidence = evidenceInWindow(w, in.Evidence, loc)
		rows = append(rows, recipient)
	}

	// Deterministic order by window start, then code.
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].WindowStart != rows[j].WindowStart {
			return rows[i].WindowStart < rows[j].WindowStart
		}
		return rows[i].Code < rows[j].Code
	})
	for _, r := range rows {
		out.Counts[r.Status]++
	}
	out.Checkups = rows
	out.Next = selectNext(rows)

	if seenTracker {
		out.Notes = append(out.Notes,
			"Rows without a source window use tracker_convention: due at the nominal age (age_min_hours when set), open until the next scheduled item of the same source set and kind, or until close_at_months when set.")
		out.NotesID = append(out.NotesID,
			"Baris tanpa rentang dari sumber memakai tracker_convention: dijadwalkan pada usia nominal (age_min_hours bila diisi), terbuka sampai jadwal berikutnya dari sumber dan jenis yang sama, atau sampai close_at_months bila diisi.")
	}
	out.Notes = append(out.Notes,
		"done comes only from a recorded checkup event. Immunisation and measurement events inside a window are listed as evidence and never complete a checkup.",
		"Rows whose window_mode is 'hours' get an inclusive hour-based source window from the birth instant (window_start_at/window_end_at); rows whose window_mode is 'months' get a half-open month source window; rows with no source window stay tracker_convention.",
		"A closed window with no record is not_recorded: '"+NotRecordedTextID+"'. It does not mean the visit did not happen.")
	out.NotesID = append(out.NotesID,
		"Status selesai hanya berasal dari catatan kontrol. Imunisasi dan pengukuran di dalam rentang waktu hanya menjadi bukti dan tidak menyelesaikan kontrol.",
		"Baris dengan window_mode 'hours' memakai rentang jam sumber inklusif sejak saat lahir (window_start_at/window_end_at); baris dengan window_mode 'months' memakai rentang bulan sumber setengah terbuka; baris tanpa rentang sumber tetap memakai tracker_convention.",
		"Masa kontrol yang sudah tertutup tanpa catatan berstatus not_recorded: '"+NotRecordedTextID+"'. Ini tidak berarti kontrol tersebut tidak dilakukan.")
	return out
}

func baseDue(r Ref, birth, birthDate time.Time, loc *time.Location) time.Time {
	switch r.WindowMode {
	case WindowModeHours:
		if r.AgeMinHours != nil {
			return birth.Add(time.Duration(*r.AgeMinHours) * time.Hour)
		}
	case WindowModeMonths:
		if r.AgeMinMonths != nil {
			return age.AddMonths(birthDate, *r.AgeMinMonths)
		}
	}
	// Tracker convention (default/empty) and fallback for a source-window row
	// with missing bounds: age_min_hours wins so tracker rows with hour bounds
	// are not prematurely due at birth, then month bounds, then nominal age.
	if r.AgeMinHours != nil {
		return birth.Add(time.Duration(*r.AgeMinHours) * time.Hour)
	}
	if r.AgeMinMonths != nil {
		return age.AddMonths(birthDate, *r.AgeMinMonths)
	}
	if r.AgeMonths != nil {
		return age.AddMonths(birthDate, *r.AgeMonths)
	}
	return birthDate
}

func deriveWindow(r Ref, refs []Ref, dueByCode map[string]time.Time, birth, birthDate time.Time, loc *time.Location) window {
	switch r.WindowMode {
	case WindowModeHours:
		// Inclusive hour-based source window.
		if r.AgeMinHours != nil && r.AgeMaxHours != nil {
			start := birth.Add(time.Duration(*r.AgeMinHours) * time.Hour)
			end := birth.Add(time.Duration(*r.AgeMaxHours) * time.Hour)
			return window{start: start, end: end, due: start, source: WindowSourceSource, hourBased: true}
		}
	case WindowModeMonths:
		// Half-open month-based source window [min, max).
		if r.AgeMinMonths != nil && r.AgeMaxMonths != nil {
			start := age.AddMonths(birthDate, *r.AgeMinMonths)
			end := age.AddMonths(birthDate, *r.AgeMaxMonths)
			return window{start: start, end: end, due: start, source: WindowSourceSource}
		}
	}
	// Tracker convention: due at nominal age, open until the next scheduled
	// item of the same source set and kind, or close_at_months when set.
	due := baseDue(r, birth, birthDate, loc)
	var end time.Time
	for _, other := range refs {
		if other.Code == r.Code || other.SourceSet != r.SourceSet || other.Kind != r.Kind {
			continue
		}
		od := dueByCode[other.Code]
		if od.After(due) && (end.IsZero() || od.Before(end)) {
			end = od
		}
	}
	if end.IsZero() && r.CloseAtMonths != nil {
		end = age.AddMonths(birthDate, *r.CloseAtMonths)
	}
	return window{start: due, end: end, due: due, source: WindowSourceTracker, derived: true, derivedVisitor: r.Kind == "visit"}
}

func statusAt(now, asOfDate time.Time, w window, kind string, loc *time.Location) (string, bool) {
	if w.hourBased {
		if now.Before(w.start) {
			return StatusUpcoming, w.start.Sub(now) <= 14*24*time.Hour
		}
		if !now.After(w.end) {
			return StatusWindowOpen, false
		}
		return StatusNotRecorded, false
	}
	if w.derived {
		dueDate := age.LocalDate(w.due, loc)
		if asOfDate.Before(dueDate) {
			return StatusUpcoming, dueDate.Sub(asOfDate) <= 14*24*time.Hour
		}
		if w.end.IsZero() || asOfDate.Before(age.LocalDate(w.end, loc)) {
			if w.derivedVisitor {
				return StatusDue, false
			}
			return StatusWindowOpen, false
		}
		return StatusNotRecorded, false
	}
	// Explicit month window.
	if asOfDate.Before(w.start) {
		return StatusUpcoming, w.start.Sub(asOfDate) <= 14*24*time.Hour
	}
	if asOfDate.Before(w.end) {
		return StatusWindowOpen, false
	}
	return StatusNotRecorded, false
}

func evidenceInWindow(w window, events []EvidenceEvent, loc *time.Location) []Evidence {
	out := []Evidence{}
	if len(events) == 0 {
		return out
	}
	for _, ev := range events {
		at := ev.OccurredAt.In(loc)
		in := false
		if w.hourBased {
			in = !at.Before(w.start) && !at.After(w.end)
		} else {
			d := age.LocalDate(at, loc)
			if !d.Before(age.LocalDate(w.start, loc)) && (w.end.IsZero() || d.Before(age.LocalDate(w.end, loc))) {
				in = true
			}
		}
		if in {
			out = append(out, Evidence{
				EventID:    ev.EventID,
				Kind:       ev.Kind,
				Summary:    ev.Summary,
				OccurredAt: at.Format(time.RFC3339),
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].OccurredAt != out[j].OccurredAt {
			return out[i].OccurredAt < out[j].OccurredAt
		}
		return out[i].EventID < out[j].EventID
	})
	return out
}

// selectNext returns the earliest checkup that is window_open, due or upcoming;
// when none is open/ahead it falls back to the earliest not_recorded row.
func selectNext(rows []Status) *Status {
	rank := func(s string) int {
		switch s {
		case StatusWindowOpen:
			return 0
		case StatusDue:
			return 1
		case StatusUpcoming:
			return 2
		case StatusNotRecorded:
			return 3
		default:
			return 9
		}
	}
	var best *Status
	bestRank := 9
	for i := range rows {
		r := rank(rows[i].Status)
		if r >= 9 {
			continue
		}
		if best == nil || r < bestRank || (r == bestRank && rows[i].WindowStart < best.WindowStart) {
			best = &rows[i]
			bestRank = r
		}
	}
	return best
}
