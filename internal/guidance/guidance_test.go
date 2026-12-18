package guidance_test

import (
	"testing"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/guidance"
)

var jakarta = mustLoad("Asia/Jakarta")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

func ptrInt(v int) *int { return &v }

func cards() []guidance.Card {
	return []guidance.Card{
		{ID: 1, Topic: "feeding", AgeMinMonths: 0, AgeMaxMonths: ptrInt(6), TextID: "ASI 0-6", SourceRef: "who", Source: guidance.SourceInfo{ID: "S_WHO", Title: "WHO"}},
		{ID: 2, Topic: "feeding", AgeMinMonths: 6, AgeMaxMonths: ptrInt(24), TextID: "MPASI 6-24", SourceRef: "who"},
		{ID: 3, Topic: "feeding", AgeMinMonths: 24, TextID: "keluarga 24+", SourceRef: "who"},
		{ID: 4, Topic: "sleep", AgeMinMonths: 0, AgeMaxMonths: ptrInt(12), TextID: "tidur 1", SourceRef: "aap"},
		{ID: 5, Topic: "sleep", AgeMinMonths: 0, AgeMaxMonths: ptrInt(12), TextID: "tidur 2", SourceRef: "aap"},
		{ID: 6, Topic: "iron", AgeMinMonths: 6, AgeMaxMonths: ptrInt(12), TextID: "besi 6-12", SourceRef: "aap"},
	}
}

func computeAt(months int) guidance.Result {
	birth := time.Date(2026, 1, 1, 0, 0, 0, 0, jakarta)
	asOf := birth.AddDate(0, months, 0)
	return guidance.Compute(guidance.Input{
		BirthAt: birth, Location: jakarta, AsOf: asOf, Cards: cards(),
	})
}

func topicCounts(res guidance.Result) map[string]int {
	out := map[string]int{}
	for _, g := range res.Topics {
		out[g.Topic] = len(g.Cards)
	}
	return out
}

func TestAgeEdgesHalfOpen(t *testing.T) {
	// Day before 6 months is still completed month 5: only the 0-6 feeding card
	// and the 0-12 sleep cards match.
	birth := time.Date(2026, 1, 1, 0, 0, 0, 0, jakarta)
	asOf := birth.AddDate(0, 6, -1)
	res := guidance.Compute(guidance.Input{BirthAt: birth, Location: jakarta, AsOf: asOf, Cards: cards()})
	if res.AgeMonths != 5 {
		t.Fatalf("age months = %d, want 5", res.AgeMonths)
	}
	c := topicCounts(res)
	if c["feeding"] != 1 || c["sleep"] != 2 || c["iron"] != 0 {
		t.Fatalf("at 5 months topics = %+v", c)
	}

	// Exactly 6 months: feeding [0,6) ends and [6,24) starts; iron starts.
	res = computeAt(6)
	c = topicCounts(res)
	if c["feeding"] != 1 || c["iron"] != 1 || c["sleep"] != 2 {
		t.Fatalf("at 6 months topics = %+v", c)
	}
	if res.Cards[0].ID == 1 {
		t.Fatal("ended feeding card still returned at 6 months")
	}
	for _, card := range res.Cards {
		if card.Topic == "feeding" && card.ID != 2 {
			t.Fatalf("unexpected feeding card at 6 months: %+v", card)
		}
	}

	// At 12 months sleep [0,12) and iron [6,12) end; feeding [6,24) remains.
	res = computeAt(12)
	c = topicCounts(res)
	if c["sleep"] != 0 || c["iron"] != 0 || c["feeding"] != 1 {
		t.Fatalf("at 12 months topics = %+v", c)
	}

	// At 24 months the open-ended feeding card applies.
	res = computeAt(24)
	c = topicCounts(res)
	if c["feeding"] != 1 || res.Cards[0].ID != 3 {
		t.Fatalf("at 24 months feeding = %+v", res.Cards)
	}
	// Open-ended stays open far later.
	res = computeAt(100)
	if len(res.Cards) != 1 || res.Cards[0].ID != 3 {
		t.Fatalf("at 100 months cards = %+v", res.Cards)
	}
}

func TestMultipleCardsPerTopicAndSourceLine(t *testing.T) {
	res := computeAt(3)
	c := topicCounts(res)
	if c["sleep"] != 2 {
		t.Fatalf("sleep cards at 3 months = %d, want 2", c["sleep"])
	}
	if len(res.Topics) != 2 {
		t.Fatalf("topic groups = %d, want 2 (feeding, sleep)", len(res.Topics))
	}
	for _, card := range res.Cards {
		if card.SourceRef == "" {
			t.Errorf("card %d has no source_ref", card.ID)
		}
	}
	if res.Cards[0].Source.Title == "" {
		t.Error("shared source info was not carried through")
	}
}
