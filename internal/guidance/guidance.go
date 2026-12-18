// Package guidance selects parent-facing guidance cards for the child's age.
// It is pure Go: no database, no clock, no network.
//
// Ages are completed calendar months and the card windows are half-open
// [age_min_months, age_max_months); a nil max is open-ended. Several cards may
// match the same topic (for example safe sleep has two), and a source line is
// always carried through from the reference row.
//
// Compute requires AsOf; a zero AsOf returns a zero Result (no wall-clock
// fallback — callers supply the evaluation instant).
package guidance

import (
	"sort"
	"time"
)

// SourceInfo names the reference document behind a card.
type SourceInfo struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url,omitempty"`
}

// Card is one reference guidance row (ref_guidance).
type Card struct {
	ID           int        `json:"id"`
	Topic        string     `json:"topic"`
	AgeMinMonths int        `json:"age_min_months"`
	AgeMaxMonths *int       `json:"age_max_months"`
	TextID       string     `json:"text_id"`
	TextEn       *string    `json:"text_en,omitempty"`
	SourceRef    string     `json:"source_ref"`
	ConflictNote *string    `json:"conflict_note,omitempty"`
	Source       SourceInfo `json:"source"`
}

// TopicGroup collects the matching cards for one topic.
type TopicGroup struct {
	Topic string `json:"topic"`
	Cards []Card `json:"cards"`
}

// Result is the guidance view for one age.
type Result struct {
	AsOf      string       `json:"as_of"`
	BirthDate string       `json:"birth_date"`
	AgeMonths int          `json:"age_months"`
	Topics    []TopicGroup `json:"topics"`
	Cards     []Card       `json:"cards"`
	Notes     []string     `json:"notes"`
}

// Input is everything Compute needs.
type Input struct {
	BirthAt  time.Time
	Location *time.Location
	AsOf     time.Time
	Cards    []Card
}

// AddMonths adds calendar months using Go's AddDate rule (the documented
// tracker convention; see internal/immunization).
func AddMonths(date time.Time, months int) time.Time {
	return date.AddDate(0, months, 0)
}

func localDate(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

// CompletedMonths is the number of whole calendar months between two local
// dates, using the AddMonths boundary rule.
func CompletedMonths(birthDate, asOfDate time.Time) int {
	if asOfDate.Before(birthDate) {
		return -1
	}
	n := 0
	for !AddMonths(birthDate, n+1).After(asOfDate) {
		n++
		if n > 300 {
			break
		}
	}
	return n
}

// Matches reports whether a card applies at the given age in completed months.
func Matches(c Card, ageMonths int) bool {
	if ageMonths < c.AgeMinMonths {
		return false
	}
	if c.AgeMaxMonths != nil && ageMonths >= *c.AgeMaxMonths {
		return false
	}
	return true
}

// Compute selects the cards matching the child's age in completed calendar
// months, grouped by topic and also returned as a flat list (ordered by id).
func Compute(in Input) Result {
	loc := in.Location
	if loc == nil {
		loc = time.UTC
	}
	now := in.AsOf
	if now.IsZero() {
		return Result{}
	}
	birthDate := localDate(in.BirthAt, loc)
	asOfDate := localDate(now, loc)
	ageMonths := CompletedMonths(birthDate, asOfDate)
	if ageMonths < 0 {
		ageMonths = 0
	}

	out := Result{
		AsOf:      asOfDate.Format("2006-01-02"),
		BirthDate: birthDate.Format("2006-01-02"),
		AgeMonths: ageMonths,
		Topics:    []TopicGroup{},
		Cards:     []Card{},
		Notes: []string{
			"Guidance cards are age-filtered parent information from the cited sources; they are not a diagnosis or a prescription. Cards marked with a conflict_note record a difference between professional and national-programme guidance.",
		},
	}

	byTopic := map[string][]Card{}
	for _, c := range in.Cards {
		if !Matches(c, ageMonths) {
			continue
		}
		out.Cards = append(out.Cards, c)
		byTopic[c.Topic] = append(byTopic[c.Topic], c)
	}
	sort.SliceStable(out.Cards, func(i, j int) bool { return out.Cards[i].ID < out.Cards[j].ID })

	topics := make([]string, 0, len(byTopic))
	for t := range byTopic {
		topics = append(topics, t)
	}
	sort.Strings(topics)
	for _, t := range topics {
		cards := byTopic[t]
		sort.SliceStable(cards, func(i, j int) bool { return cards[i].ID < cards[j].ID })
		out.Topics = append(out.Topics, TopicGroup{Topic: t, Cards: cards})
	}
	return out
}
