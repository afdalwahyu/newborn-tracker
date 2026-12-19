package store_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/applicability"
	"github.com/afdalwahyu/newborn-tracker/internal/store"
)

// TestSeedApplicabilityTagsAndSurfacing checks that migration 0014's tags are
// seeded from the fixed vocabulary and carried through the three status tools
// (immunisation, checkups, guidance), and that card 13 (IDAI iron) appears in
// get_guidance from 4 months onward.
func TestSeedApplicabilityTagsAndSurfacing(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	db := st.DB()

	allowed := map[string]bool{}
	for _, tok := range applicability.Vocabulary() {
		allowed[tok] = true
	}
	for _, table := range []string{"ref_vaccine_dose", "ref_checkup", "ref_guidance"} {
		rows, err := db.Query(`SELECT DISTINCT applicable_if FROM ` + table + ` WHERE applicable_if <> ''`)
		if err != nil {
			t.Fatalf("read %s.applicable_if: %v", table, err)
		}
		for rows.Next() {
			var raw string
			if err := rows.Scan(&raw); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			for _, tok := range applicability.Parse(raw) {
				if !allowed[tok] {
					t.Errorf("%s has unknown applicable_if token %q", table, tok)
				}
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		rows.Close()
	}

	asOf := time.Date(2026, 12, 18, 12, 0, 0, 0, jakarta)
	imm, err := st.GetImmunizationStatus(ctx, "", "", asOf)
	if err != nil {
		t.Fatalf("immunization status: %v", err)
	}
	byID := map[string]store.DoseStatus{}
	for _, d := range imm.Doses {
		byID[d.ID] = d
	}
	for _, id := range []string{"k-hexa-1", "k-hexa-2", "k-hexa-3"} {
		if got := byID[id].ApplicableIf; !reflect.DeepEqual(got, []string{applicability.HexavalentAvailable}) {
			t.Errorf("%s applicable_if = %v, want [hexavalent_available]", id, got)
		}
	}
	if got := byID["k-dpthib-4"].ApplicableIf; !reflect.DeepEqual(got, []string{applicability.HexavalentFallback}) {
		t.Errorf("k-dpthib-4 applicable_if = %v, want [hexavalent_fallback]", got)
	}
	if got := byID["k-bcg-1"].ApplicableIf; len(got) != 0 {
		t.Errorf("untagged k-bcg-1 applicable_if = %v, want empty", got)
	}

	chk, err := st.GetCheckupStatus(ctx, asOf, "", "", false)
	if err != nil {
		t.Fatalf("checkup status: %v", err)
	}
	chkTags := map[string][]string{}
	for _, c := range chk.Checkups {
		chkTags[c.Code] = c.ApplicableIf
	}
	if got := chkTags["kemenkes_deworm_12m"]; !reflect.DeepEqual(got, []string{applicability.DistrictPrevalence}) {
		t.Errorf("kemenkes_deworm_12m applicable_if = %v, want [district_prevalence]", got)
	}
	if got := chkTags["kemenkes_kn1"]; len(got) != 0 {
		t.Errorf("untagged kemenkes_kn1 applicable_if = %v, want empty", got)
	}

	sixMonths := time.Date(2027, 5, 18, 12, 0, 0, 0, jakarta)
	g, err := st.GetGuidance(ctx, sixMonths, "", "")
	if err != nil {
		t.Fatalf("guidance at 6 months: %v", err)
	}
	var card13, card11, card2 bool
	for _, c := range g.Cards {
		switch c.ID {
		case 13:
			card13 = true
			if c.Topic != "iron" || c.Source.ID != "S_IDAI_IRON" {
				t.Errorf("card 13 topic/source = %q/%q, want iron/S_IDAI_IRON", c.Topic, c.Source.ID)
			}
			if c.TextID == "" || c.TextEn == nil || *c.TextEn == "" {
				t.Errorf("card 13 missing bilingual text: %+v", c)
			}
			if c.ConflictNote == nil || *c.ConflictNote == "" || c.ConflictNoteID == nil || *c.ConflictNoteID == "" {
				t.Errorf("card 13 missing conflict notes: %+v", c)
			}
			if !reflect.DeepEqual(c.ApplicableIf, []string{applicability.IDAIOnly, applicability.PrescriberDependent}) {
				t.Errorf("card 13 applicable_if = %v, want [idai_only prescriber_dependent]", c.ApplicableIf)
			}
		case 11:
			card11 = true
			if !reflect.DeepEqual(c.ApplicableIf, []string{applicability.IDAIOnly, applicability.PrescriberDependent}) {
				t.Errorf("card 11 applicable_if = %v, want [idai_only prescriber_dependent]", c.ApplicableIf)
			}
		case 2:
			card2 = true
			if len(c.ApplicableIf) != 0 {
				t.Errorf("untagged card 2 applicable_if = %v, want empty", c.ApplicableIf)
			}
		}
	}
	if !card13 {
		t.Fatal("IDAI iron card 13 missing from get_guidance at 6 months")
	}
	if !card11 || !card2 {
		t.Fatalf("expected cards 11 and 2 at 6 months: card11=%v card2=%v", card11, card2)
	}

	// Card 13 age window is half-open [4, 24).
	hasCard13 := func(at time.Time) bool {
		res, err := st.GetGuidance(ctx, at, "", "")
		if err != nil {
			t.Fatalf("guidance at %s: %v", at.Format("2006-01-02"), err)
		}
		for _, c := range res.Cards {
			if c.ID == 13 {
				return true
			}
		}
		return false
	}
	if hasCard13(time.Date(2027, 3, 17, 12, 0, 0, 0, jakarta)) {
		t.Error("card 13 matched before 4 months")
	}
	if !hasCard13(time.Date(2027, 3, 18, 12, 0, 0, 0, jakarta)) {
		t.Error("card 13 missing at 4 months")
	}
	if hasCard13(time.Date(2028, 11, 18, 12, 0, 0, 0, jakarta)) {
		t.Error("card 13 should not match at 24 months (half-open window)")
	}
}
