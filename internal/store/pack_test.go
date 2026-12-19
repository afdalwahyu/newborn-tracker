package store_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/domain"
	"github.com/afdalwahyu/newborn-tracker/internal/store"
)

// openPackStore opens a temp database with an optional configured active pack
// (NEWBORN_PACK) and the standard parents + baby fixture.
func openPackStore(t *testing.T, activePack string) *store.Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pack.db")
	st, err := store.Open(context.Background(), path, store.Options{
		Location:        jakarta,
		MaxBackfill:     30 * 24 * time.Hour,
		FutureTolerance: 10 * time.Minute,
		Now:             func() time.Time { return fixedNow },
		ReferencePack:   activePack,
	})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.UpsertParents(context.Background(), []store.ParentSeed{
		{WaID: "628111@s.whatsapp.net", DisplayName: "Parent One", Role: "father"},
	}); err != nil {
		t.Fatalf("seed parents: %v", err)
	}
	createBaby(t, st)
	return st
}

func insertPack(t *testing.T, st *store.Store, id, label string, isDefault bool, members map[string]string) {
	t.Helper()
	def := 0
	if isDefault {
		def = 1
	}
	if _, err := st.DB().Exec(`INSERT INTO ref_pack (id, label, is_default) VALUES (?,?,?)`, id, label, def); err != nil {
		t.Fatalf("insert ref_pack %s: %v", id, err)
	}
	for domainName, key := range members {
		if _, err := st.DB().Exec(`INSERT INTO ref_pack_member (pack_id, domain, ref_key) VALUES (?,?,?)`,
			id, domainName, key); err != nil {
			t.Fatalf("insert ref_pack_member %s/%s: %v", id, domainName, err)
		}
	}
}

func insertDemoUSPack(t *testing.T, st *store.Store) {
	t.Helper()
	insertPack(t, st, "us_demo", "US demo — IDAI imm, CDC milestones, Bright Futures", false, map[string]string{
		"immunization": "idai_2027",
		"milestone":    "cdc2022",
		"checkup":      "bright_futures_2025",
		"guidance":     "S_AAP_SLEEP",
	})
}

func wantValidationError(t *testing.T, err error, field string) *domain.ValidationError {
	t.Helper()
	if err == nil {
		t.Fatalf("expected an invalid_argument error on %s, got nil", field)
	}
	ve, ok := domain.AsValidationError(err)
	if !ok {
		t.Fatalf("error = %v (%T), want *domain.ValidationError", err, err)
	}
	if ve.Field != field {
		t.Errorf("error field = %q, want %q (%v)", ve.Field, field, err)
	}
	return ve
}

// The seeded default pack (indonesia_default) is the active pack when no pack
// argument and no NEWBORN_PACK is supplied.
func TestReferencePackDefaultSelection(t *testing.T) {
	st := openPackStore(t, "")
	ctx := context.Background()
	asOf := time.Date(2027, 2, 18, 0, 0, 0, 0, jakarta)

	// Immunisation: kemenkes_2024_amended_2026.
	imm, err := st.GetImmunizationStatus(ctx, "", "", asOf)
	if err != nil {
		t.Fatalf("immunization status: %v", err)
	}
	if imm.Schedule.ID != "kemenkes_2024_amended_2026" {
		t.Errorf("default schedule = %q, want kemenkes_2024_amended_2026", imm.Schedule.ID)
	}

	// Milestones: kpsp only (10 items in the 3-month band), no CDC rows.
	ms, err := st.GetMilestoneStatus(ctx, asOf, "", "", false)
	if err != nil {
		t.Fatalf("milestone status: %v", err)
	}
	if len(ms.Items) != 10 {
		t.Errorf("default milestone items = %d, want 10 (kpsp 3-month band)", len(ms.Items))
	}
	for _, it := range ms.Items {
		if it.SourceSet != "kpsp" {
			t.Fatalf("default milestone pack leaked source_set %q (%s)", it.SourceSet, it.Code)
		}
	}
	if len(ms.Sources) != 1 || ms.Sources[0].ID != "S_KPSP" {
		t.Errorf("default milestone sources = %+v, want only S_KPSP", ms.Sources)
	}

	// Checkups: buku_kia_2024 only (21 non-weigh rows, 81 with weigh).
	ck, err := st.GetCheckupStatus(ctx, asOf, "", "", false)
	if err != nil {
		t.Fatalf("checkup status: %v", err)
	}
	if len(ck.Checkups) != 21 {
		t.Errorf("default checkup rows = %d, want 21 (buku_kia_2024)", len(ck.Checkups))
	}
	for _, c := range ck.Checkups {
		if c.SourceSet != "buku_kia_2024" {
			t.Errorf("default checkup pack leaked source_set %q (%s)", c.SourceSet, c.Code)
		}
	}
	weigh, err := st.GetCheckupStatus(ctx, asOf, "", "", true)
	if err != nil {
		t.Fatalf("default checkup status with weigh: %v", err)
	}
	if len(weigh.Checkups) != 81 {
		t.Errorf("default checkup rows with weigh = %d, want 81", len(weigh.Checkups))
	}

	// Guidance: the default pack's member is '*', so every seeded source is
	// eligible; at 1 month that is 5 cards drawn from several sources.
	g, err := st.GetGuidance(ctx, asOf, "", "")
	if err != nil {
		t.Fatalf("guidance: %v", err)
	}
	if len(g.Cards) != 5 {
		t.Errorf("default guidance cards at 1 month = %d, want 5", len(g.Cards))
	}
	sources := map[string]bool{}
	for _, c := range g.Cards {
		sources[c.Source.ID] = true
	}
	if len(sources) < 2 {
		t.Errorf("default guidance '*' should draw from several sources, got %v", sources)
	}

	// pack=all on guidance is the same unfiltered result.
	gAll, err := st.GetGuidance(ctx, asOf, "", "all")
	if err != nil {
		t.Fatalf("guidance pack=all: %v", err)
	}
	if len(gAll.Cards) != len(g.Cards) {
		t.Errorf("guidance pack=all cards = %d, default = %d; '*' should equal all", len(gAll.Cards), len(g.Cards))
	}

	// Across ages, the default '*' guidance member reaches all 12 seeded cards.
	seen := map[int]bool{}
	for _, at := range []time.Time{
		time.Date(2026, 11, 18, 12, 0, 0, 0, jakarta),
		time.Date(2027, 5, 18, 12, 0, 0, 0, jakarta),
		time.Date(2028, 5, 18, 12, 0, 0, 0, jakarta),
		time.Date(2028, 11, 18, 12, 0, 0, 0, jakarta),
	} {
		res, err := st.GetGuidance(ctx, at, "", "")
		if err != nil {
			t.Fatalf("guidance at %s: %v", at.Format("2006-01-02"), err)
		}
		for _, c := range res.Cards {
			seen[c.ID] = true
		}
	}
	if len(seen) != 12 {
		t.Errorf("default guidance pack reaches %d distinct cards across ages, want 12", len(seen))
	}
}

// An explicit pack id selects that pack for every domain; pack=all merges the
// seeded sources; an explicit source/schedule always wins over the pack.
func TestReferencePackExplicitPackAndAll(t *testing.T) {
	st := openPackStore(t, "")
	insertDemoUSPack(t, st)
	ctx := context.Background()
	asOf := time.Date(2027, 2, 18, 0, 0, 0, 0, jakarta)

	// Explicit pack us_demo.
	imm, err := st.GetImmunizationStatus(ctx, "", "us_demo", asOf)
	if err != nil {
		t.Fatalf("us_demo immunization: %v", err)
	}
	if imm.Schedule.ID != "idai_2027" {
		t.Errorf("us_demo schedule = %q, want idai_2027", imm.Schedule.ID)
	}
	ms, err := st.GetMilestoneStatus(ctx, asOf, "", "us_demo", false)
	if err != nil {
		t.Fatalf("us_demo milestones: %v", err)
	}
	if len(ms.Items) != 11 {
		t.Errorf("us_demo milestone items = %d, want 11 (cdc2022 2-month band)", len(ms.Items))
	}
	for _, it := range ms.Items {
		if it.SourceSet != "cdc2022" {
			t.Fatalf("us_demo milestone leaked source_set %q", it.SourceSet)
		}
	}
	ck, err := st.GetCheckupStatus(ctx, asOf, "", "us_demo", false)
	if err != nil {
		t.Fatalf("us_demo checkups: %v", err)
	}
	if len(ck.Checkups) != 15 {
		t.Errorf("us_demo checkup rows = %d, want 15 (bright_futures_2025)", len(ck.Checkups))
	}
	for _, c := range ck.Checkups {
		if c.SourceSet != "bright_futures_2025" {
			t.Fatalf("us_demo checkup leaked source_set %q", c.SourceSet)
		}
	}
	gd, err := st.GetGuidance(ctx, asOf, "", "us_demo")
	if err != nil {
		t.Fatalf("us_demo guidance: %v", err)
	}
	if len(gd.Cards) != 2 {
		t.Errorf("us_demo guidance cards at 1 month = %d, want 2 (sleep)", len(gd.Cards))
	}
	for _, c := range gd.Cards {
		if c.Source.ID != "S_AAP_SLEEP" {
			t.Fatalf("us_demo guidance leaked source %q", c.Source.ID)
		}
	}

	// pack=all merges every seeded source.
	msAll, err := st.GetMilestoneStatus(ctx, asOf, "", "all", false)
	if err != nil {
		t.Fatalf("all milestones: %v", err)
	}
	if len(msAll.Items) != 11+10 {
		t.Errorf("pack=all milestone items = %d, want %d", len(msAll.Items), 11+10)
	}
	sets := map[string]int{}
	for _, it := range msAll.Items {
		sets[it.SourceSet]++
	}
	if sets["cdc2022"] != 11 || sets["kpsp"] != 10 {
		t.Errorf("pack=all milestone sets = %v, want cdc2022=11 kpsp=10", sets)
	}
	ckAll, err := st.GetCheckupStatus(ctx, asOf, "", "all", false)
	if err != nil {
		t.Fatalf("all checkups: %v", err)
	}
	if len(ckAll.Checkups) != 36 {
		t.Errorf("pack=all checkup rows = %d, want 36", len(ckAll.Checkups))
	}
	ckSets := map[string]int{}
	for _, c := range ckAll.Checkups {
		ckSets[c.SourceSet]++
	}
	if ckSets["buku_kia_2024"] != 21 || ckSets["bright_futures_2025"] != 15 {
		t.Errorf("pack=all checkup sets = %v, want buku_kia_2024=21 bright_futures_2025=15", ckSets)
	}
	// pack=all on immunization means the DB default schedule (one at a time).
	immAll, err := st.GetImmunizationStatus(ctx, "", "all", asOf)
	if err != nil {
		t.Fatalf("all immunization: %v", err)
	}
	if immAll.Schedule.ID != "kemenkes_2024_amended_2026" {
		t.Errorf("pack=all immunization schedule = %q, want default kemenkes_2024_amended_2026", immAll.Schedule.ID)
	}

	// Explicit arguments win over the pack.
	if imm, err = st.GetImmunizationStatus(ctx, "kemenkes_2024_amended_2026", "us_demo", asOf); err != nil {
		t.Fatalf("explicit schedule over pack: %v", err)
	} else if imm.Schedule.ID != "kemenkes_2024_amended_2026" {
		t.Errorf("explicit schedule over pack = %q", imm.Schedule.ID)
	}
	if ms, err = st.GetMilestoneStatus(ctx, asOf, "kpsp", "us_demo", false); err != nil {
		t.Fatalf("explicit milestone source over pack: %v", err)
	} else {
		for _, it := range ms.Items {
			if it.SourceSet != "kpsp" {
				t.Fatalf("explicit milestone source over pack leaked %q", it.SourceSet)
			}
		}
	}
	if ms, err = st.GetMilestoneStatus(ctx, asOf, "all", "us_demo", false); err != nil {
		t.Fatalf("explicit all source over pack: %v", err)
	} else if len(ms.Items) != 11+10 {
		t.Errorf("explicit source=all over pack items = %d, want %d", len(ms.Items), 11+10)
	}
	if ck, err = st.GetCheckupStatus(ctx, asOf, "buku_kia_2024", "us_demo", false); err != nil {
		t.Fatalf("explicit checkup source over pack: %v", err)
	} else if len(ck.Checkups) != 21 {
		t.Errorf("explicit checkup source over pack rows = %d, want 21", len(ck.Checkups))
	}
	if gd, err = st.GetGuidance(ctx, asOf, "S_WHO_IYCF", "us_demo"); err != nil {
		t.Fatalf("explicit guidance source over pack: %v", err)
	} else if len(gd.Cards) != 1 || gd.Cards[0].Source.ID != "S_WHO_IYCF" {
		t.Errorf("explicit guidance source over pack cards = %+v", gd.Cards)
	}
}

// NEWBORN_PACK (Store Options.ReferencePack) changes the active pack; unknown
// packs and sources fail with a clear invalid_argument error listing the valid
// values.
func TestReferencePackConfiguredActiveAndUnknownErrors(t *testing.T) {
	st := openPackStore(t, "us_demo")
	insertDemoUSPack(t, st)
	ctx := context.Background()
	asOf := time.Date(2027, 2, 18, 0, 0, 0, 0, jakarta)

	// Omitted pack/domain filter follows the configured active pack.
	ms, err := st.GetMilestoneStatus(ctx, asOf, "", "", false)
	if err != nil {
		t.Fatalf("configured active pack milestones: %v", err)
	}
	if len(ms.Items) != 11 || ms.Items[0].SourceSet != "cdc2022" {
		t.Errorf("configured active pack milestone items = %d (first %q), want 11 cdc2022", len(ms.Items), ms.Items[0].SourceSet)
	}
	ck, err := st.GetCheckupStatus(ctx, asOf, "", "", false)
	if err != nil {
		t.Fatalf("configured active pack checkups: %v", err)
	}
	if len(ck.Checkups) != 15 {
		t.Errorf("configured active pack checkup rows = %d, want 15", len(ck.Checkups))
	}
	imm, err := st.GetImmunizationStatus(ctx, "", "", asOf)
	if err != nil {
		t.Fatalf("configured active pack immunization: %v", err)
	}
	if imm.Schedule.ID != "idai_2027" {
		t.Errorf("configured active pack schedule = %q, want idai_2027", imm.Schedule.ID)
	}
	gd, err := st.GetGuidance(ctx, asOf, "", "")
	if err != nil {
		t.Fatalf("configured active pack guidance: %v", err)
	}
	if len(gd.Cards) != 2 {
		t.Errorf("configured active pack guidance cards = %d, want 2", len(gd.Cards))
	}

	// Unknown pack is rejected on every status surface.
	ve := wantValidationError(t, errFromMilestonePack(st, ctx, asOf), "pack")
	if !strings.Contains(ve.Message, "unknown reference pack") || !strings.Contains(ve.Message, "indonesia_default") || !strings.Contains(ve.Message, "us_demo") {
		t.Errorf("unknown pack message = %q, want the valid pack ids listed", ve.Message)
	}
	if _, err := st.GetImmunizationStatus(ctx, "", "nope", asOf); err == nil {
		t.Error("GetImmunizationStatus accepted unknown pack")
	} else if ve := wantValidationError(t, err, "pack"); !strings.Contains(ve.Message, "all") {
		t.Errorf("immunization unknown pack message = %q, want the all hint", ve.Message)
	}
	if _, err := st.GetCheckupStatus(ctx, asOf, "", "nope", false); err == nil {
		t.Error("GetCheckupStatus accepted unknown pack")
	} else {
		wantValidationError(t, err, "pack")
	}
	if _, err := st.GetGuidance(ctx, asOf, "", "nope"); err == nil {
		t.Error("GetGuidance accepted unknown pack")
	} else {
		wantValidationError(t, err, "pack")
	}

	// Unknown explicit sources are rejected with the valid values listed.
	ve = wantValidationError(t, errFromMilestoneSource(st, ctx, asOf), "source")
	if !strings.Contains(ve.Message, "cdc2022") || !strings.Contains(ve.Message, "kpsp") {
		t.Errorf("unknown milestone source message = %q, want valid source sets listed", ve.Message)
	}
	if _, err := st.GetCheckupStatus(ctx, asOf, "bogus", "", false); err == nil {
		t.Error("GetCheckupStatus accepted unknown source")
	} else if ve := wantValidationError(t, err, "source"); !strings.Contains(ve.Message, "buku_kia_2024") || !strings.Contains(ve.Message, "bright_futures_2025") {
		t.Errorf("unknown checkup source message = %q, want valid source sets listed", ve.Message)
	}
	if _, err := st.GetGuidance(ctx, asOf, "S_BOGUS", ""); err == nil {
		t.Error("GetGuidance accepted unknown source")
	} else if ve := wantValidationError(t, err, "source"); !strings.Contains(ve.Message, "S_WHO_IYCF") {
		t.Errorf("unknown guidance source message = %q, want valid source ids listed", ve.Message)
	}
}

func errFromMilestonePack(st *store.Store, ctx context.Context, asOf time.Time) error {
	_, err := st.GetMilestoneStatus(ctx, asOf, "", "nope", true)
	return err
}

func errFromMilestoneSource(st *store.Store, ctx context.Context, asOf time.Time) error {
	_, err := st.GetMilestoneStatus(ctx, asOf, "bogus", "", true)
	return err
}

// A configured active pack that does not exist fails clearly instead of
// silently falling back to every source.
func TestReferencePackUnknownConfiguredActiveErrors(t *testing.T) {
	st := openPackStore(t, "missing_pack")
	_, err := st.GetMilestoneStatus(context.Background(), time.Date(2026, 12, 18, 0, 0, 0, 0, jakarta), "", "", true)
	ve := wantValidationError(t, err, "pack")
	if !strings.Contains(ve.Message, "missing_pack") {
		t.Errorf("unknown configured pack message = %q, want it to name missing_pack", ve.Message)
	}
}
