package service_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/domain"
	"github.com/afdalwahyu/newborn-tracker/internal/service"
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

func newService(t *testing.T) (*service.Service, *store.Store) {
	t.Helper()
	sex := domain.Sex("male")
	return newServiceWithSex(t, &sex)
}

func newServiceWithSex(t *testing.T, sex *domain.Sex) (*service.Service, *store.Store) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "service.db")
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
	svc := service.New(st)

	if _, err := svc.UpsertParents(context.Background(), []store.ParentSeed{
		{WaID: "628111@s.whatsapp.net", DisplayName: "Parent One", Role: "father"},
		{WaID: "628222@s.whatsapp.net", DisplayName: "Parent Two", Role: "mother"},
	}); err != nil {
		t.Fatalf("seed parents: %v", err)
	}
	name := "Alta"
	birth := time.Date(2026, 11, 18, 21, 40, 0, 0, jakarta)
	weight := 3100
	length := 490
	head := 340
	ga := 38*7 + 3
	if _, err := svc.InitBabyProfile(context.Background(), domain.BabyInput{
		Name: &name, BirthAt: &birth, BirthWeightG: &weight, BirthLengthMM: &length,
		HeadCircumferenceMM: &head, GestationalAgeDays: &ga, Sex: sex,
	}, nil); err != nil {
		t.Fatalf("create baby: %v", err)
	}
	return svc, st
}

func actor(t *testing.T, svc *service.Service, waID, chatType, messageID string) store.Actor {
	t.Helper()
	p, err := svc.LookupParent(context.Background(), waID)
	if err != nil {
		t.Fatalf("lookup parent %s: %v", waID, err)
	}
	chatID := "dm-1"
	if chatType == "group" {
		chatID = "120@g.us"
	}
	return store.Actor{Parent: p, ChatID: chatID, ChatType: chatType, MessageID: messageID}
}

func ptrInt(v int) *int { return &v }

// The service exposes every reference/pack-driven status read directly, with
// no MCP or CLI in the loop.
func TestServiceStatusReads(t *testing.T) {
	svc, _ := newService(t)
	ctx := context.Background()
	asOf := time.Date(2027, 2, 18, 0, 0, 0, 0, jakarta)

	imm, err := svc.GetImmunizationStatus(ctx, "", "", asOf)
	if err != nil {
		t.Fatalf("immunization status: %v", err)
	}
	if imm.Schedule.ID != "kemenkes_2024_amended_2026" {
		t.Errorf("default schedule = %q, want kemenkes_2024_amended_2026", imm.Schedule.ID)
	}
	if len(imm.Doses) == 0 {
		t.Error("immunization status returned no doses")
	}

	ms, err := svc.GetMilestoneStatus(ctx, asOf, "", "", true)
	if err != nil {
		t.Fatalf("milestone status: %v", err)
	}
	if len(ms.Sources) == 0 || len(ms.Items) == 0 {
		t.Errorf("milestone status empty: sources=%d items=%d", len(ms.Sources), len(ms.Items))
	}

	ck, err := svc.GetCheckupStatus(ctx, asOf, "", "", false)
	if err != nil {
		t.Fatalf("checkup status: %v", err)
	}
	if len(ck.Checkups) == 0 {
		t.Error("checkup status returned no rows")
	}

	gd, err := svc.GetGuidance(ctx, asOf, "", "")
	if err != nil {
		t.Fatalf("guidance: %v", err)
	}
	if len(gd.Topics) == 0 {
		t.Error("guidance returned no topics")
	}

	tl, err := svc.GetDueTimeline(ctx, asOf, "", 5)
	if err != nil {
		t.Fatalf("due timeline: %v", err)
	}
	if len(tl.Items) > 5 || len(tl.Items) == 0 {
		t.Errorf("due timeline items = %d, want 1..5", len(tl.Items))
	}
}

// Unknown packs surface as field-scoped ValidationError from the service layer.
func TestServiceUnknownPackIsValidationError(t *testing.T) {
	svc, _ := newService(t)
	ctx := context.Background()
	asOf := time.Date(2027, 2, 18, 0, 0, 0, 0, jakarta)

	if _, err := svc.GetImmunizationStatus(ctx, "", "does_not_exist", asOf); err == nil {
		t.Fatal("unknown pack accepted by GetImmunizationStatus")
	} else {
		ve, ok := domain.AsValidationError(err)
		if !ok {
			t.Fatalf("error = %v (%T), want *domain.ValidationError", err, err)
		}
		if ve.Field != "pack" {
			t.Errorf("validation field = %q, want pack", ve.Field)
		}
	}

	if _, err := svc.GetGuidance(ctx, asOf, "", "does_not_exist"); err == nil {
		t.Fatal("unknown pack accepted by GetGuidance")
	} else if _, ok := domain.AsValidationError(err); !ok {
		t.Fatalf("GetGuidance error = %v (%T), want *domain.ValidationError", err, err)
	}

	if _, err := svc.GetGrowthChart(ctx, service.GrowthChartRequest{Indicator: "bogus"}); err == nil {
		t.Fatal("invalid growth indicator accepted")
	} else if ve, ok := domain.AsValidationError(err); !ok || ve.Field != "indicator" {
		t.Fatalf("growth indicator error = %v (%T), want indicator ValidationError", err, err)
	}
}

func TestServiceRecordRoundTripCorrectionAndSummary(t *testing.T) {
	svc, _ := newService(t)
	ctx := context.Background()
	who := actor(t, svc, "628111@s.whatsapp.net", "group", "MSG-SVC-F1")

	feedIn := domain.FeedingInput{
		Mode: domain.ModeBreastfeeding, DurationMin: ptrInt(12),
		SwallowObserved: boolPtr(true), TransferStatus: domain.TransferEffective,
	}
	feedOpt := store.RecordOptions{
		Actor: who, OccurredAt: fixedNow, OccurredAtExplicit: true, Now: fixedNow,
	}
	feed, err := svc.RecordFeeding(ctx, feedOpt, feedIn)
	if err != nil {
		t.Fatalf("record feeding: %v", err)
	}
	if feed.Duplicate || feed.Event.EventID == "" {
		t.Fatalf("first feeding result wrong: %+v", feed)
	}
	again, err := svc.RecordFeeding(ctx, feedOpt, feedIn)
	if err != nil {
		t.Fatalf("replay feeding: %v", err)
	}
	if !again.Duplicate || again.Event.EventID != feed.Event.EventID {
		t.Errorf("replay = duplicate:%v id:%s, want duplicate of %s", again.Duplicate, again.Event.EventID, feed.Event.EventID)
	}

	if _, err := svc.RecordDiaper(ctx, store.RecordOptions{
		Actor:      actor(t, svc, "628222@s.whatsapp.net", "group", "MSG-SVC-D1"),
		OccurredAt: fixedNow, OccurredAtExplicit: true, Now: fixedNow,
	}, domain.DiaperInput{Classification: domain.DiaperWet}); err != nil {
		t.Fatalf("record diaper: %v", err)
	}
	if _, err := svc.RecordMeasurement(ctx, store.RecordOptions{
		Actor: who, OccurredAt: fixedNow, OccurredAtExplicit: true, Now: fixedNow,
	}, domain.MeasurementInput{
		WeightG: ptrInt(4500), LengthMM: ptrInt(550), HeadCircumferenceMM: ptrInt(380),
	}); err != nil {
		t.Fatalf("record measurement: %v", err)
	}
	if _, err := svc.RecordImmunization(ctx, store.RecordOptions{
		Actor: who, OccurredAt: fixedNow, OccurredAtExplicit: true, Now: fixedNow,
	}, domain.ImmunizationInput{VaccineCode: "hepb", DoseNo: 0}); err != nil {
		t.Fatalf("record immunization: %v", err)
	}
	achieved := time.Date(2026, 11, 22, 0, 0, 0, 0, jakarta)
	if _, err := svc.RecordMilestone(ctx, store.RecordOptions{
		Actor: who, Now: fixedNow,
	}, domain.MilestoneInput{MilestoneCode: "cdc:02m:01", AchievedAt: &achieved, ObservedBy: "parent"}); err != nil {
		t.Fatalf("record milestone: %v", err)
	}

	// A checkup without occurred_at is rejected by the service.
	if _, err := svc.RecordCheckup(ctx, store.RecordOptions{
		Actor: who, Now: fixedNow,
	}, domain.CheckupInput{CheckupCode: "kemenkes_kn1"}); err == nil {
		t.Fatal("checkup without occurred_at accepted")
	} else if ve, ok := domain.AsValidationError(err); !ok || ve.Field != "occurred_at" {
		t.Fatalf("checkup missing occurred_at error = %v (%T), want occurred_at ValidationError", err, err)
	}
	checkupRes, err := svc.RecordCheckup(ctx, store.RecordOptions{
		Actor: who, OccurredAt: fixedNow, OccurredAtExplicit: true, Now: fixedNow,
	}, domain.CheckupInput{CheckupCode: "kemenkes_kn1", Facility: "Puskesmas"})
	if err != nil {
		t.Fatalf("record checkup: %v", err)
	}
	if checkupRes.Event.Kind != "checkup" {
		t.Errorf("checkup kind = %q", checkupRes.Event.Kind)
	}

	sum, err := svc.GetDailySummary(ctx, "2026-11-22")
	if err != nil {
		t.Fatalf("daily summary: %v", err)
	}
	if sum.EventCount != 6 {
		t.Errorf("summary event_count = %d, want 6", sum.EventCount)
	}
	if sum.Feeding.Attempts != 1 || sum.Feeding.EffectiveSessions != 1 {
		t.Errorf("summary feeding = %+v", sum.Feeding)
	}
	if sum.Diaper.Wet != 1 || sum.Diaper.Total != 1 {
		t.Errorf("summary diaper = %+v", sum.Diaper)
	}
	if sum.Measurement.Count != 1 || sum.Immunizations.Count != 1 {
		t.Errorf("summary measurement/immunization = %+v / %+v", sum.Measurement, sum.Immunizations)
	}
	if len(sum.Timeline) != sum.EventCount {
		t.Errorf("summary timeline rows = %d, want %d", len(sum.Timeline), sum.EventCount)
	}

	q, err := svc.QueryEvents(ctx, service.QueryEventsRequest{
		FromDate: "2026-11-22", ToDate: "2026-11-22", Kind: "all", Now: fixedNow,
	})
	if err != nil {
		t.Fatalf("query events: %v", err)
	}
	if q.TotalMatching != 6 || q.Returned != 6 || q.HasMore {
		t.Errorf("query result = total:%d returned:%d has_more:%v", q.TotalMatching, q.Returned, q.HasMore)
	}
	if q.Kind != "all" || q.FromDate != "2026-11-22" || q.ToDate != "2026-11-22" || q.Timezone != "Asia/Jakarta" {
		t.Errorf("query metadata = %+v", q)
	}

	// Correction keeps history and bumps the revision.
	corrector := actor(t, svc, "628222@s.whatsapp.net", "group", "MSG-SVC-COR1")
	corrRes, revisions, err := svc.CorrectEvent(ctx, store.RecordOptions{Actor: corrector, Now: fixedNow},
		feed.Event.EventID, store.Correction{
			Reason: "duration was 20 minutes",
			Feeding: &domain.FeedingInput{
				Mode: domain.ModeBreastfeeding, DurationMin: ptrInt(20),
				SwallowObserved: boolPtr(true), TransferStatus: domain.TransferEffective,
			},
		})
	if err != nil {
		t.Fatalf("correct event: %v", err)
	}
	if corrRes.Event.Revision != 2 {
		t.Errorf("corrected revision = %d, want 2", corrRes.Event.Revision)
	}
	if len(revisions) != 1 {
		t.Errorf("revision history length = %d, want 1", len(revisions))
	}

	profile, err := svc.GetBabyProfile(ctx, fixedNow)
	if err != nil {
		t.Fatalf("baby profile: %v", err)
	}
	if profile["profile"] == nil {
		t.Error("profile is nil")
	}
	parents, _ := profile["authorized_parents"].([]map[string]any)
	if len(parents) != 2 {
		t.Errorf("authorized_parents = %d, want 2", len(parents))
	}
	if profile["timezone"] != "Asia/Jakarta" {
		t.Errorf("profile timezone = %v", profile["timezone"])
	}

	exp, err := svc.Export(ctx, service.ExportRequest{
		Format: "json", From: "2026-11-22", To: "2026-11-22", Now: fixedNow,
	})
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if exp.EventCount != 6 || !strings.Contains(string(exp.Data), `"event_count": 6`) {
		t.Errorf("export = count %d, data %q", exp.EventCount, string(exp.Data))
	}
}

func TestServiceGrowthAssessmentAndChart(t *testing.T) {
	svc, _ := newService(t)
	ctx := context.Background()
	who := actor(t, svc, "628111@s.whatsapp.net", "dm", "MSG-SVC-G1")
	at := time.Date(2026, 11, 22, 9, 0, 0, 0, jakarta)
	rec, err := svc.RecordMeasurement(ctx, store.RecordOptions{
		Actor: who, OccurredAt: at, OccurredAtExplicit: true, Now: at,
	}, domain.MeasurementInput{
		WeightG: ptrInt(4500), LengthMM: ptrInt(550), HeadCircumferenceMM: ptrInt(380),
	})
	if err != nil {
		t.Fatalf("record measurement: %v", err)
	}

	out, err := svc.AssessGrowth(ctx, "")
	if err != nil {
		t.Fatalf("assess growth: %v", err)
	}
	if out["assessment"] == nil {
		t.Fatalf("assessment is nil: %#v", out)
	}
	if out["event_id"] != rec.Event.EventID {
		t.Errorf("assess event_id = %v, want %s", out["event_id"], rec.Event.EventID)
	}
	if out["measurement_count"] != 1 {
		t.Errorf("measurement_count = %v, want 1", out["measurement_count"])
	}
	if _, err := svc.AssessGrowth(ctx, "does-not-exist"); err == nil {
		t.Fatal("missing measurement event accepted")
	} else {
		var nfe *service.NotFoundError
		if !errors.As(err, &nfe) {
			t.Fatalf("error = %v (%T), want *service.NotFoundError", err, err)
		}
	}

	chart, err := svc.GetGrowthChart(ctx, service.GrowthChartRequest{Indicator: "weight"})
	if err != nil {
		t.Fatalf("growth chart: %v", err)
	}
	if !chart.Available {
		t.Fatalf("chart unavailable: %+v", chart)
	}
	if len(chart.Points) != 1 || len(chart.Curves) != 5 {
		t.Errorf("chart points/curves = %d/%d, want 1/5", len(chart.Points), len(chart.Curves))
	}
}

// Without a recorded sex the chart says it is unavailable instead of picking one.
func TestServiceGrowthChartRefusesWithoutSex(t *testing.T) {
	svc, _ := newServiceWithSex(t, nil)
	chart, err := svc.GetGrowthChart(context.Background(), service.GrowthChartRequest{Indicator: "weight"})
	if err != nil {
		t.Fatalf("growth chart: %v", err)
	}
	if chart.Available {
		t.Fatalf("chart should be unavailable without sex: %+v", chart)
	}
	if chart.Reason == "" {
		t.Error("no reason given for unavailable chart")
	}
}

func boolPtr(b bool) *bool { return &b }
