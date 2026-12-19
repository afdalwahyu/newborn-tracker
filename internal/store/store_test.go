package store_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/domain"
	"github.com/afdalwahyu/newborn-tracker/internal/store"
)

var jakarta = mustLoad("Asia/Jakarta")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

// fixedNow is a Saturday morning in Jakarta, 2026-11-22 10:00 WIB.
var fixedNow = time.Date(2026, 11, 22, 10, 0, 0, 0, jakarta)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	st, err := store.Open(context.Background(), path, store.Options{
		Location:        jakarta,
		MaxBackfill:     30 * 24 * time.Hour,
		FutureTolerance: 10 * time.Minute,
		Now:             func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	_, err = st.UpsertParents(context.Background(), []store.ParentSeed{
		{WaID: "628111@s.whatsapp.net", DisplayName: "Parent One", Role: "father"},
		{WaID: "628222@s.whatsapp.net", DisplayName: "Parent Two", Role: "mother",
			AltWaIDs: []string{"100000000000002@lid"}},
	})
	if err != nil {
		t.Fatalf("seed parents: %v", err)
	}
	createBaby(t, st)
	return st
}

func createBaby(t *testing.T, st *store.Store) {
	t.Helper()
	name := "Alta"
	birth := time.Date(2026, 11, 18, 21, 40, 0, 0, jakarta)
	weight := 3100
	ga := 38*7 + 3
	if _, err := st.CreateBaby(context.Background(), domain.BabyInput{
		Name: &name, BirthAt: &birth, BirthWeightG: &weight, GestationalAgeDays: &ga,
	}, nil); err != nil {
		t.Fatalf("create baby: %v", err)
	}
}

func actor(t *testing.T, st *store.Store, waID, chatID, chatType, messageID string) store.Actor {
	t.Helper()
	p, err := st.LookupParent(context.Background(), waID)
	if err != nil {
		t.Fatalf("lookup parent %s: %v", waID, err)
	}
	return store.Actor{Parent: p, ChatID: chatID, ChatType: chatType, MessageID: messageID}
}

func feedingInput(mode domain.FeedingMode, opts ...func(*domain.FeedingInput)) domain.FeedingInput {
	in := domain.FeedingInput{Mode: mode, TransferStatus: domain.TransferUnknown}
	for _, o := range opts {
		o(&in)
	}
	return in
}

func ptrFloat(v float64) *float64 { return &v }
func ptrInt(v int) *int           { return &v }
func ptrStr(v string) *string     { return &v }
func ptrBool(v bool) *bool        { return &v }

func TestRecordFeedingAndDiaperAreSharedBetweenParents(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()

	byFather := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-F1")
	res, err := st.RecordFeeding(ctx, store.RecordOptions{Actor: byFather, OccurredAt: fixedNow, Now: fixedNow},
		feedingInput(domain.ModeBreastfeeding, func(in *domain.FeedingInput) {
			in.BreastSide = sidePtr(domain.SideLeft)
			in.DurationMin = ptrInt(15)
			in.SwallowObserved = ptrBool(true)
			in.TransferStatus = domain.TransferEffective
		}))
	if err != nil {
		t.Fatalf("record feeding: %v", err)
	}
	if res.Duplicate {
		t.Fatal("first record must not be flagged duplicate")
	}

	byMother := actor(t, st, "628222@s.whatsapp.net", "120@g.us", "group", "MSG-M1")
	if _, err := st.RecordDiaper(ctx, store.RecordOptions{Actor: byMother, OccurredAt: fixedNow, Now: fixedNow},
		domain.DiaperInput{Classification: domain.DiaperWet}); err != nil {
		t.Fatalf("record diaper: %v", err)
	}

	// Either parent reads the same shared history.
	events, total, err := st.QueryEvents(ctx, store.QueryFilter{
		From: fixedNow.Add(-time.Hour), To: fixedNow.Add(time.Hour), Limit: 10,
	})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if total != 2 || len(events) != 2 {
		t.Fatalf("expected 2 shared events, got total=%d len=%d", total, len(events))
	}
	kinds := map[string]string{}
	for _, e := range events {
		kinds[e.Kind] = e.RecordedBy.DisplayName
	}
	if kinds["feeding"] != "Parent One" || kinds["diaper"] != "Parent Two" {
		t.Fatalf("attribution wrong: %#v", kinds)
	}
}

func sidePtr(s domain.BreastSide) *domain.BreastSide { return &s }

func TestDuplicateMessageDoesNotCreateSecondEvent(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-DUP")

	in := feedingInput(domain.ModeBottle, func(f *domain.FeedingInput) {
		f.Amounts = []domain.AmountInput{{Kind: domain.AmountFormula, AmountML: ptrFloat(40)}}
	})
	first, err := st.RecordFeeding(ctx, store.RecordOptions{Actor: a, OccurredAt: fixedNow, Now: fixedNow}, in)
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	second, err := st.RecordFeeding(ctx, store.RecordOptions{Actor: a, OccurredAt: fixedNow, Now: fixedNow}, in)
	if err != nil {
		t.Fatalf("second record: %v", err)
	}
	if !second.Duplicate || second.Event.EventID != first.Event.EventID {
		t.Fatalf("expected duplicate of %s, got %s duplicate=%v",
			first.Event.EventID, second.Event.EventID, second.Duplicate)
	}
	_, total, err := st.QueryEvents(ctx, store.QueryFilter{From: fixedNow.Add(-time.Hour), To: fixedNow.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 {
		t.Fatalf("duplicate created %d events, want 1", total)
	}
}

// One chat message often reports several events. Keying idempotency on
// (kind, message id) alone silently dropped the second one.
func TestTwoDifferentDiapersInOneMessageBothRecorded(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-MULTI")

	first := fixedNow.Add(-3 * time.Hour)
	second := fixedNow.Add(-30 * time.Minute)
	for _, ev := range []struct {
		at  time.Time
		cls domain.DiaperClass
	}{
		{first, domain.DiaperMeconium},
		{second, domain.DiaperWet},
	} {
		if _, err := st.RecordDiaper(ctx, store.RecordOptions{
			Actor: a, OccurredAt: ev.at, OccurredAtExplicit: true, Now: fixedNow,
		}, domain.DiaperInput{Classification: ev.cls}); err != nil {
			t.Fatalf("record %s: %v", ev.cls, err)
		}
	}
	_, total, err := st.QueryEvents(ctx, store.QueryFilter{From: fixedNow.Add(-24 * time.Hour), To: fixedNow.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 {
		t.Fatalf("one message with two diaper events stored %d rows, want 2", total)
	}
}

// The dedupe that matters: a retried tool call must not double-record, even when
// the caller supplied an explicit time.
func TestRetryWithSameExplicitTimeDedupes(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "dm-1", "dm", "MSG-RETRY")
	at := fixedNow.Add(-2 * time.Hour)

	first, err := st.RecordDiaper(ctx, store.RecordOptions{Actor: a, OccurredAt: at, OccurredAtExplicit: true, Now: fixedNow},
		domain.DiaperInput{Classification: domain.DiaperWet})
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.RecordDiaper(ctx, store.RecordOptions{Actor: a, OccurredAt: at, OccurredAtExplicit: true, Now: fixedNow},
		domain.DiaperInput{Classification: domain.DiaperWet})
	if err != nil {
		t.Fatal(err)
	}
	if !second.Duplicate || second.Event.EventID != first.Event.EventID {
		t.Fatalf("retry created a second row: %s vs %s", first.Event.EventID, second.Event.EventID)
	}
}

// An omitted time must not enter the key: the server clock differs on every
// attempt, so including it would defeat dedupe for "baru ganti popok".
func TestRetryWithoutExplicitTimeDedupes(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "dm-1", "dm", "MSG-NOW")

	later := fixedNow.Add(90 * time.Second)
	if _, err := st.RecordDiaper(ctx, store.RecordOptions{Actor: a, Now: fixedNow},
		domain.DiaperInput{Classification: domain.DiaperUnknown}); err != nil {
		t.Fatal(err)
	}
	second, err := st.RecordDiaper(ctx, store.RecordOptions{Actor: a, Now: later},
		domain.DiaperInput{Classification: domain.DiaperUnknown})
	if err != nil {
		t.Fatal(err)
	}
	if !second.Duplicate {
		t.Fatal("a retry 90s later created a second row")
	}
}

func TestFeedingAndDiaperInSameMessageBothSucceed(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "dm-1", "dm", "MSG-ONE")

	if _, err := st.RecordFeeding(ctx, store.RecordOptions{Actor: a, OccurredAt: fixedNow, Now: fixedNow},
		feedingInput(domain.ModeBreastfeeding)); err != nil {
		t.Fatalf("feeding: %v", err)
	}
	if _, err := st.RecordDiaper(ctx, store.RecordOptions{Actor: a, OccurredAt: fixedNow, Now: fixedNow},
		domain.DiaperInput{Classification: domain.DiaperMixed}); err != nil {
		t.Fatalf("diaper with same message id must still be recorded: %v", err)
	}
}

func TestUnknownAmountIsDistinctFromZero(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()

	a := actor(t, st, "628111@s.whatsapp.net", "dm-1", "dm", "MSG-AMT1")
	unknown, err := st.RecordFeeding(ctx, store.RecordOptions{Actor: a, OccurredAt: fixedNow, Now: fixedNow},
		feedingInput(domain.ModeBottle, func(in *domain.FeedingInput) {
			in.Amounts = []domain.AmountInput{{Kind: domain.AmountExpressedBM, AmountML: nil}}
		}))
	if err != nil {
		t.Fatalf("record unknown amount: %v", err)
	}
	if unknown.Event.Feeding.Amounts[0].AmountML != nil {
		t.Fatal("unknown amount must stay nil")
	}

	b := actor(t, st, "628111@s.whatsapp.net", "dm-1", "dm", "MSG-AMT2")
	zero, err := st.RecordFeeding(ctx, store.RecordOptions{Actor: b, OccurredAt: fixedNow, Now: fixedNow},
		feedingInput(domain.ModeBottle, func(in *domain.FeedingInput) {
			in.Amounts = []domain.AmountInput{{Kind: domain.AmountFormula, AmountML: ptrFloat(0)}}
		}))
	if err != nil {
		t.Fatalf("record zero amount: %v", err)
	}
	if zero.Event.Feeding.Amounts[0].AmountML == nil || *zero.Event.Feeding.Amounts[0].AmountML != 0 {
		t.Fatal("zero amount must round-trip as 0, not nil")
	}

	sum, err := st.DailySummary(ctx, "2026-11-22")
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if got := sum.Feeding.Amounts[string(domain.AmountExpressedBM)]; got.UnknownCount != 1 || got.KnownCount != 0 {
		t.Fatalf("expressed milk totals wrong: %#v", got)
	}
	if got := sum.Feeding.Amounts[string(domain.AmountFormula)]; got.KnownCount != 1 || got.KnownTotalML == nil || *got.KnownTotalML != 0 {
		t.Fatalf("formula totals wrong: %#v", got)
	}
	if sum.Feeding.SupplementKnownTotalML == nil || *sum.Feeding.SupplementKnownTotalML != 0 {
		t.Fatalf("known supplement total should be 0 (measured), got %#v", sum.Feeding.SupplementKnownTotalML)
	}
	if sum.Feeding.SupplementUnknownRecords != 1 {
		t.Fatalf("expected 1 unknown amount record, got %d", sum.Feeding.SupplementUnknownRecords)
	}
}

func TestDurationIsNotTreatedAsIntake(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "dm-1", "dm", "MSG-DUR")

	if _, err := st.RecordFeeding(ctx, store.RecordOptions{Actor: a, OccurredAt: fixedNow, Now: fixedNow},
		feedingInput(domain.ModeBreastfeeding, func(in *domain.FeedingInput) {
			in.DurationMin = ptrInt(25)
		})); err != nil {
		t.Fatalf("record: %v", err)
	}
	sum, err := st.DailySummary(ctx, "2026-11-22")
	if err != nil {
		t.Fatal(err)
	}
	if sum.Feeding.SupplementKnownTotalML != nil {
		t.Fatalf("a breastfeed duration must not produce a volume, got %v", *sum.Feeding.SupplementKnownTotalML)
	}
	if sum.Feeding.BreastMinutesKnownTotal == nil || *sum.Feeding.BreastMinutesKnownTotal != 25 {
		t.Fatalf("duration total wrong: %#v", sum.Feeding.BreastMinutesKnownTotal)
	}
	if sum.Feeding.EffectiveSessions != 0 || sum.Feeding.UnknownTransferSessions != 1 {
		t.Fatalf("transfer status inferred from duration: %#v", sum.Feeding)
	}
}

func TestCorrectionPreservesHistoryAndAudit(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-C1")

	res, err := st.RecordFeeding(ctx, store.RecordOptions{Actor: a, OccurredAt: fixedNow, Now: fixedNow},
		feedingInput(domain.ModeBottle, func(in *domain.FeedingInput) {
			in.Amounts = []domain.AmountInput{{Kind: domain.AmountFormula, AmountML: ptrFloat(30)}}
		}))
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	eventID := res.Event.EventID

	corrector := actor(t, st, "628222@s.whatsapp.net", "120@g.us", "group", "MSG-C2")
	fixed := feedingInput(domain.ModeBottle, func(in *domain.FeedingInput) {
		in.Amounts = []domain.AmountInput{{Kind: domain.AmountFormula, AmountML: ptrFloat(45)}}
	})
	updated, err := st.CorrectEvent(ctx, store.RecordOptions{Actor: corrector, Now: fixedNow}, eventID,
		store.Correction{Feeding: &fixed, Reason: "typed 30, the bottle was 45ml"})
	if err != nil {
		t.Fatalf("correct: %v", err)
	}
	if updated.Event.Revision != 2 {
		t.Fatalf("expected revision 2, got %d", updated.Event.Revision)
	}
	if got := *updated.Event.Feeding.Amounts[0].AmountML; got != 45 {
		t.Fatalf("amount not corrected: %v", got)
	}

	revs, err := st.Revisions(ctx, eventID)
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) != 1 {
		t.Fatalf("expected 1 revision, got %d", len(revs))
	}
	if revs[0].ChangedByName != "Parent Two" || revs[0].Reason == "" {
		t.Fatalf("revision not attributed: %#v", revs[0])
	}
	if string(revs[0].Before) == "" || string(revs[0].After) == "" {
		t.Fatal("revision must keep before and after snapshots")
	}

	audit, err := st.AuditTrail(ctx, "event", eventID)
	if err != nil {
		t.Fatal(err)
	}
	if len(audit) != 2 { // record + correct
		t.Fatalf("expected 2 audit rows, got %d", len(audit))
	}

	// The original record must still exist - corrections never delete.
	_, total, err := st.QueryEvents(ctx, store.QueryFilter{From: fixedNow.Add(-time.Hour), To: fixedNow.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 {
		t.Fatalf("correction changed the event count: %d", total)
	}
}

func TestVoidCorrectionHidesEventByDefault(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "dm-1", "dm", "MSG-V1")

	res, err := st.RecordDiaper(ctx, store.RecordOptions{Actor: a, OccurredAt: fixedNow, Now: fixedNow},
		domain.DiaperInput{Classification: domain.DiaperMeconium})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if _, err := st.CorrectEvent(ctx, store.RecordOptions{Actor: a, Now: fixedNow}, res.Event.EventID,
		store.Correction{Void: true, Reason: "recorded on the wrong baby app, no diaper happened"}); err != nil {
		t.Fatalf("void: %v", err)
	}

	active, total, err := st.QueryEvents(ctx, store.QueryFilter{
		From: fixedNow.Add(-time.Hour), To: fixedNow.Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if total != 0 || len(active) != 0 {
		t.Fatalf("voided event still visible: %d", total)
	}
	all, totalAll, err := st.QueryEvents(ctx, store.QueryFilter{
		From: fixedNow.Add(-time.Hour), To: fixedNow.Add(time.Hour), IncludeVoid: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if totalAll != 1 || all[0].Status != "void" {
		t.Fatalf("voided event missing from include_void view: %#v", all)
	}
}

func TestCorrectionWithoutReasonIsRejected(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "dm-1", "dm", "MSG-V2")

	res, err := st.RecordDiaper(ctx, store.RecordOptions{Actor: a, OccurredAt: fixedNow, Now: fixedNow},
		domain.DiaperInput{Classification: domain.DiaperWet})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.CorrectEvent(ctx, store.RecordOptions{Actor: a, Now: fixedNow}, res.Event.EventID,
		store.Correction{Void: true})
	if err == nil {
		t.Fatal("correction without a reason must be rejected")
	}
}

func TestDailySummarySeparatesMissingFromZero(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()

	empty, err := st.DailySummary(ctx, "2026-11-19")
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if empty.DataQuality.HasRecords {
		t.Fatal("a day without records must report has_records=false")
	}
	if len(empty.DataQuality.Missing) == 0 {
		t.Fatal("a day without records must list what is missing")
	}
	if empty.DataQuality.AdequacyAssessment != "not_provided" {
		t.Fatalf("tracker must not assess adequacy, got %q", empty.DataQuality.AdequacyAssessment)
	}

	a := actor(t, st, "628111@s.whatsapp.net", "dm-1", "dm", "MSG-S1")
	if _, err := st.RecordDiaper(ctx, store.RecordOptions{Actor: a, OccurredAt: fixedNow, Now: fixedNow},
		domain.DiaperInput{Classification: domain.DiaperWet}); err != nil {
		t.Fatal(err)
	}
	partial, err := st.DailySummary(ctx, "2026-11-22")
	if err != nil {
		t.Fatal(err)
	}
	if !partial.DataQuality.HasRecords {
		t.Fatal("day with a diaper record must report has_records=true")
	}
	if partial.Feeding.Attempts != 0 {
		t.Fatalf("expected zero feeding attempts, got %d", partial.Feeding.Attempts)
	}
	found := false
	for _, m := range partial.DataQuality.Missing {
		if m == "no feeding records for this day" {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing feeding data not flagged: %#v", partial.DataQuality.Missing)
	}
	if partial.Diaper.Wet != 1 {
		t.Fatalf("wet count wrong: %d", partial.Diaper.Wet)
	}
}

func TestDailySummaryCountsDiapersAndTimeline(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628222@s.whatsapp.net", "120@g.us", "group", "MSG-D1")

	morning := time.Date(2026, 11, 22, 2, 0, 0, 0, jakarta)
	noon := time.Date(2026, 11, 22, 8, 30, 0, 0, jakarta)
	for i, cls := range []domain.DiaperClass{domain.DiaperMeconium, domain.DiaperWet, domain.DiaperMixed} {
		at := morning
		if i > 0 {
			at = noon
		}
		// Distinct message ids: one WhatsApp message must not create two diapers.
		rec := a
		rec.MessageID = fmt.Sprintf("MSG-D1-%d", i)
		if _, err := st.RecordDiaper(ctx, store.RecordOptions{Actor: rec, OccurredAt: at, Now: fixedNow},
			domain.DiaperInput{Classification: cls}); err != nil {
			t.Fatal(err)
		}
	}

	sum, err := st.DailySummary(ctx, "2026-11-22")
	if err != nil {
		t.Fatal(err)
	}
	if sum.Diaper.Total != 3 || sum.Diaper.Wet != 1 || sum.Diaper.Meconium != 1 || sum.Diaper.Mixed != 1 {
		t.Fatalf("diaper totals wrong: %#v", sum.Diaper)
	}
	if sum.Diaper.StoolRecords != 2 {
		t.Fatalf("stool records should be meconium+mixed=2, got %d", sum.Diaper.StoolRecords)
	}
	if len(sum.Timeline) != 3 {
		t.Fatalf("timeline length %d", len(sum.Timeline))
	}
	if sum.Timeline[0].At.After(sum.Timeline[2].At) {
		t.Fatal("timeline is not chronological")
	}
	if sum.FirstEvent == nil || !sum.FirstEvent.Equal(morning) {
		t.Fatalf("first event wrong: %v", sum.FirstEvent)
	}
}

func TestStoolCountsFromNoteWhenClassificationUnknown(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628222@s.whatsapp.net", "120@g.us", "group", "MSG-STOOL")

	cases := []struct {
		msg  string
		at   time.Time
		note string
	}{
		{"MSG-STOOL-1", time.Date(2026, 11, 22, 4, 30, 0, 0, jakarta), "BAB, warna kuning"},
		{"MSG-STOOL-2", time.Date(2026, 11, 22, 5, 16, 0, 0, jakarta), "BAB (warna/konsistensi tidak disebut)"},
		{"MSG-STOOL-3", time.Date(2026, 11, 22, 9, 0, 0, 0, jakarta), "tidak BAB, hanya BAK"},
		{"MSG-STOOL-4", time.Date(2026, 11, 22, 7, 0, 0, 0, jakarta), "ganti popok"},
		{"MSG-STOOL-5", time.Date(2026, 11, 22, 8, 0, 0, 0, jakarta), "BAB (-), BAK (+)"},
	}
	for _, c := range cases {
		rec := a
		rec.MessageID = c.msg
		if _, err := st.RecordDiaper(ctx, store.RecordOptions{Actor: rec, OccurredAt: c.at, Now: fixedNow},
			domain.DiaperInput{Classification: domain.DiaperUnknown, Note: c.note}); err != nil {
			t.Fatal(err)
		}
	}

	sum, err := st.DailySummary(ctx, "2026-11-22")
	if err != nil {
		t.Fatal(err)
	}
	// Two notes describe stool; "tidak BAB", a bare change and "BAB (-)" do not.
	if sum.Diaper.StoolRecords != 2 || sum.Diaper.StoolFromNote != 2 {
		t.Fatalf("stool should be 2 (all from note), got %#v", sum.Diaper)
	}
	if sum.Diaper.Unknown != 5 {
		t.Fatalf("classification must stay unknown for all five, got %#v", sum.Diaper)
	}
}

func TestUnknownParentIsRejected(t *testing.T) {
	st := newStore(t)
	if _, err := st.LookupParent(context.Background(), "628999@s.whatsapp.net"); !errors.Is(err, store.ErrUnknownSender) {
		t.Fatalf("expected ErrUnknownSender, got %v", err)
	}
}

func TestDeactivatedParentIsRejected(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	if err := st.SetParentActive(ctx, "628222@s.whatsapp.net", false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.LookupParent(ctx, "628222@s.whatsapp.net"); !errors.Is(err, store.ErrInactive) {
		t.Fatalf("expected ErrInactive, got %v", err)
	}
}

func TestOccurredAtWindowIsEnforced(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "dm-1", "dm", "MSG-T1")

	future := fixedNow.Add(2 * time.Hour)
	if _, err := st.RecordDiaper(ctx, store.RecordOptions{Actor: a, OccurredAt: future, Now: fixedNow},
		domain.DiaperInput{Classification: domain.DiaperWet}); err == nil {
		t.Fatal("expected future timestamps to be rejected")
	}
	ancient := fixedNow.AddDate(0, 0, -60)
	if _, err := st.RecordDiaper(ctx, store.RecordOptions{Actor: a, OccurredAt: ancient, Now: fixedNow},
		domain.DiaperInput{Classification: domain.DiaperWet}); err == nil {
		t.Fatal("expected timestamps beyond the backfill window to be rejected")
	}
}

func TestGestationalAgeParsing(t *testing.T) {
	cases := map[string]int{"38w3d": 269, "38w": 266, "38+3": 269, "40": 280}
	for raw, want := range cases {
		got, err := store.ParseGestationalAge(raw)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if got != want {
			t.Fatalf("%s = %d, want %d", raw, got, want)
		}
	}
	if _, err := store.ParseGestationalAge("abc"); err == nil {
		t.Fatal("expected parse error")
	}
	if got := store.FormatGestationalAge(269); got != "38w3d" {
		t.Fatalf("format = %q", got)
	}
}

func TestMigrationsAreIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		st, err := store.Open(ctx, path, store.Options{Location: jakarta})
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		v, err := st.SchemaVersion(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if v != 10 {
			t.Fatalf("expected schema version 10, got %d", v)
		}
		st.Close()
	}
}

// A parent who appears as a phone JID in one chat and a LID in another must
// resolve to the same single parent row.
func TestParentAliasResolvesToSameParent(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	byPN, err := st.LookupParent(ctx, "628222@s.whatsapp.net")
	if err != nil {
		t.Fatal(err)
	}
	byLID, err := st.LookupParent(ctx, "100000000000002@lid")
	if err != nil {
		t.Fatalf("alias lookup failed: %v", err)
	}
	if byPN.ID != byLID.ID {
		t.Fatalf("alias resolved to a different parent: %s vs %s", byPN.ID, byLID.ID)
	}
	if _, err := st.LookupParent(ctx, "19390498919226@lid"); !errors.Is(err, store.ErrUnknownSender) {
		t.Fatal("prefix-like identifiers must not match")
	}
}
