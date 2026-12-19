package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/afdalwahyu/newborn-tracker/internal/domain"
	"github.com/afdalwahyu/newborn-tracker/internal/present"
	"github.com/afdalwahyu/newborn-tracker/internal/service"
	"github.com/afdalwahyu/newborn-tracker/internal/store"
)

// ---------------------------------------------------------------------------
// Argument shapes
// ---------------------------------------------------------------------------

type amountArg struct {
	Kind     string   `json:"kind"`
	AmountML *float64 `json:"amount_ml"`
	Notes    *string  `json:"notes"`
}

type feedingArg struct {
	Mode            string      `json:"mode"`
	BreastSide      *string     `json:"breast_side"`
	DurationMin     *int        `json:"duration_min"`
	TransferStatus  *string     `json:"transfer_status"`
	LatchObserved   *bool       `json:"latch_observed"`
	SwallowObserved *bool       `json:"swallow_observed"`
	Observations    *string     `json:"observations"`
	Amounts         []amountArg `json:"amounts"`
	OccurredAt      *string     `json:"occurred_at"`
	Note            *string     `json:"note"`
}

type diaperArg struct {
	Classification string  `json:"classification"`
	OccurredAt     *string `json:"occurred_at"`
	Note           *string `json:"note"`
}

type measurementArg struct {
	WeightG             *int    `json:"weight_g"`
	LengthMM            *int    `json:"length_mm"`
	HeadCircumferenceMM *int    `json:"head_circumference_mm"`
	OccurredAt          *string `json:"occurred_at"`
	Note                *string `json:"note"`
}

func (a measurementArg) toDomain() domain.MeasurementInput {
	in := domain.MeasurementInput{
		WeightG:             a.WeightG,
		LengthMM:            a.LengthMM,
		HeadCircumferenceMM: a.HeadCircumferenceMM,
	}
	if a.Note != nil {
		in.Note = *a.Note
	}
	return in
}

type immunizationArg struct {
	VaccineCode string  `json:"vaccine_code"`
	DoseNo      int     `json:"dose_no"`
	OccurredAt  *string `json:"occurred_at"`
	Facility    *string `json:"facility"`
	BatchNo     *string `json:"batch_no"`
	Route       *string `json:"route"`
	Site        *string `json:"site"`
	Provider    *string `json:"provider"`
	Note        *string `json:"note"`
}

func (a immunizationArg) toDomain() domain.ImmunizationInput {
	in := domain.ImmunizationInput{
		VaccineCode: a.VaccineCode,
		DoseNo:      a.DoseNo,
	}
	if a.Facility != nil {
		in.Facility = *a.Facility
	}
	if a.BatchNo != nil {
		in.BatchNo = *a.BatchNo
	}
	if a.Route != nil {
		in.Route = *a.Route
	}
	if a.Site != nil {
		in.Site = *a.Site
	}
	if a.Provider != nil {
		in.Provider = *a.Provider
	}
	if a.Note != nil {
		in.Note = *a.Note
	}
	return in
}

type milestoneArg struct {
	MilestoneCode string  `json:"milestone_code"`
	AchievedAt    *string `json:"achieved_at"`
	ObservedBy    *string `json:"observed_by"`
	Note          *string `json:"note"`
}

type checkupArg struct {
	CheckupCode string  `json:"checkup_code"`
	OccurredAt  *string `json:"occurred_at"`
	Facility    *string `json:"facility"`
	Note        *string `json:"note"`
}

func decodeArgs(req mcp.CallToolRequest, target any) *toolError {
	raw := req.GetArguments()
	b, err := json.Marshal(raw)
	if err != nil {
		return &toolError{Code: "invalid_argument", Message: "arguments could not be read as JSON"}
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	if err := dec.Decode(target); err != nil {
		return &toolError{Code: "invalid_argument", Message: "arguments do not match the tool schema: " + err.Error()}
	}
	return nil
}

func (a feedingArg) toDomain() domain.FeedingInput {
	in := domain.FeedingInput{
		Mode:            domain.FeedingMode(a.Mode),
		DurationMin:     a.DurationMin,
		LatchObserved:   a.LatchObserved,
		SwallowObserved: a.SwallowObserved,
	}
	if a.BreastSide != nil {
		side := domain.BreastSide(*a.BreastSide)
		in.BreastSide = &side
	}
	if a.TransferStatus != nil {
		in.TransferStatus = domain.TransferStatus(*a.TransferStatus)
	}
	if a.Observations != nil {
		in.Observations = *a.Observations
	}
	if a.Note != nil {
		in.Note = *a.Note
	}
	for _, am := range a.Amounts {
		out := domain.AmountInput{Kind: domain.AmountKind(am.Kind), AmountML: am.AmountML}
		if am.Notes != nil {
			out.Notes = *am.Notes
		}
		in.Amounts = append(in.Amounts, out)
	}
	return in
}

// ---------------------------------------------------------------------------
// record_feeding
// ---------------------------------------------------------------------------

func (s *Server) handleRecordFeeding(ctx context.Context, c *caller, req mcp.CallToolRequest) (any, *toolError) {
	var args feedingArg
	if te := decodeArgs(req, &args); te != nil {
		return nil, te
	}
	occurred, err := present.ParseOccurredAt(derefString(args.OccurredAt), s.svc.Location(), c.now)
	if err != nil {
		return nil, toToolError(err)
	}
	res, err := s.svc.RecordFeeding(ctx, store.RecordOptions{
		Actor: c.actor, OccurredAt: occurred, OccurredAtExplicit: explicit(args.OccurredAt), Now: c.now,
	}, args.toDomain())
	if err != nil {
		return nil, toToolError(err)
	}
	return map[string]any{
		"duplicate": res.Duplicate,
		"event":     res.Event,
		"message":   confirmation(res),
	}, nil
}

// ---------------------------------------------------------------------------
// record_diaper
// ---------------------------------------------------------------------------

func (s *Server) handleRecordDiaper(ctx context.Context, c *caller, req mcp.CallToolRequest) (any, *toolError) {
	var args diaperArg
	if te := decodeArgs(req, &args); te != nil {
		return nil, te
	}
	occurred, err := present.ParseOccurredAt(derefString(args.OccurredAt), s.svc.Location(), c.now)
	if err != nil {
		return nil, toToolError(err)
	}
	in := domain.DiaperInput{Classification: domain.DiaperClass(args.Classification)}
	if args.Note != nil {
		in.Note = *args.Note
	}
	res, err := s.svc.RecordDiaper(ctx, store.RecordOptions{
		Actor: c.actor, OccurredAt: occurred, OccurredAtExplicit: explicit(args.OccurredAt), Now: c.now,
	}, in)
	if err != nil {
		return nil, toToolError(err)
	}
	return map[string]any{
		"duplicate": res.Duplicate,
		"event":     res.Event,
		"message":   confirmation(res),
	}, nil
}

// ---------------------------------------------------------------------------
// record_measurement
// ---------------------------------------------------------------------------

func (s *Server) handleRecordMeasurement(ctx context.Context, c *caller, req mcp.CallToolRequest) (any, *toolError) {
	var args measurementArg
	if te := decodeArgs(req, &args); te != nil {
		return nil, te
	}
	occurred, err := present.ParseOccurredAt(derefString(args.OccurredAt), s.svc.Location(), c.now)
	if err != nil {
		return nil, toToolError(err)
	}
	res, err := s.svc.RecordMeasurement(ctx, store.RecordOptions{
		Actor: c.actor, OccurredAt: occurred, OccurredAtExplicit: explicit(args.OccurredAt), Now: c.now,
	}, args.toDomain())
	if err != nil {
		return nil, toToolError(err)
	}
	return map[string]any{
		"duplicate": res.Duplicate,
		"event":     res.Event,
		"message":   confirmation(res),
	}, nil
}

// ---------------------------------------------------------------------------
// record_immunization
// ---------------------------------------------------------------------------

func (s *Server) handleRecordImmunization(ctx context.Context, c *caller, req mcp.CallToolRequest) (any, *toolError) {
	var args immunizationArg
	if te := decodeArgs(req, &args); te != nil {
		return nil, te
	}
	occurred, err := present.ParseOccurredAt(derefString(args.OccurredAt), s.svc.Location(), c.now)
	if err != nil {
		return nil, toToolError(err)
	}
	res, err := s.svc.RecordImmunization(ctx, store.RecordOptions{
		Actor: c.actor, OccurredAt: occurred, OccurredAtExplicit: explicit(args.OccurredAt), Now: c.now,
	}, args.toDomain())
	if err != nil {
		return nil, toToolError(err)
	}
	offSchedule := res.Event.Immunization != nil && res.Event.Immunization.OffSchedule
	return map[string]any{
		"duplicate":    res.Duplicate,
		"event":        res.Event,
		"message":      confirmation(res),
		"matched":      !offSchedule,
		"off_schedule": offSchedule,
	}, nil
}

// ---------------------------------------------------------------------------
// get_immunization_status
// ---------------------------------------------------------------------------

func (s *Server) handleImmunizationStatus(ctx context.Context, c *caller, req mcp.CallToolRequest) (any, *toolError) {
	var args struct {
		ScheduleID *string `json:"schedule_id"`
		Pack       *string `json:"pack"`
		AsOf       *string `json:"as_of"`
	}
	if te := decodeArgs(req, &args); te != nil {
		return nil, te
	}
	asOf, err := present.ParseAsOf(derefString(args.AsOf), s.svc.Location(), c.now)
	if err != nil {
		return nil, toToolError(err)
	}
	res, err := s.svc.GetImmunizationStatus(ctx, derefString(args.ScheduleID), derefString(args.Pack), asOf)
	if err != nil {
		return nil, toToolError(err)
	}
	return res, nil
}

func confirmation(res store.RecordResult) string {
	who := res.Event.RecordedBy.DisplayName
	at := res.Event.OccurredAt.Format("15:04")
	if res.Duplicate {
		return fmt.Sprintf("This message was already recorded (event %s, %s at %s) — nothing was added twice.",
			res.Event.EventID, res.Event.Kind, at)
	}
	if res.Event.Status == "void" {
		return fmt.Sprintf("Recorded by %s at %s and currently void.", who, at)
	}
	return fmt.Sprintf("Recorded %s by %s at %s (event %s).", res.Event.Kind, who, at, res.Event.EventID)
}

// ---------------------------------------------------------------------------
// record_milestone / get_milestone_status
// ---------------------------------------------------------------------------

func (s *Server) handleRecordMilestone(ctx context.Context, c *caller, req mcp.CallToolRequest) (any, *toolError) {
	var args milestoneArg
	if te := decodeArgs(req, &args); te != nil {
		return nil, te
	}
	in := domain.MilestoneInput{MilestoneCode: args.MilestoneCode}
	if args.ObservedBy != nil {
		in.ObservedBy = *args.ObservedBy
	}
	if args.Note != nil {
		in.Note = *args.Note
	}
	if args.AchievedAt != nil && strings.TrimSpace(*args.AchievedAt) != "" {
		t, err := present.ParseAchievedDate(*args.AchievedAt, s.svc.Location())
		if err != nil {
			return nil, toToolError(err)
		}
		in.AchievedAt = &t
	}
	res, err := s.svc.RecordMilestone(ctx, store.RecordOptions{
		Actor: c.actor, Now: c.now,
	}, in)
	if err != nil {
		return nil, toToolError(err)
	}
	return map[string]any{
		"duplicate": res.Duplicate,
		"event":     res.Event,
		"message":   confirmation(res),
	}, nil
}

func (s *Server) handleMilestoneStatus(ctx context.Context, c *caller, req mcp.CallToolRequest) (any, *toolError) {
	var args struct {
		AsOf            *string `json:"as_of"`
		IncludeUpcoming *bool   `json:"include_upcoming"`
		Source          *string `json:"source"`
		Pack            *string `json:"pack"`
	}
	if te := decodeArgs(req, &args); te != nil {
		return nil, te
	}
	asOf, err := present.ParseAsOf(derefString(args.AsOf), s.svc.Location(), c.now)
	if err != nil {
		return nil, toToolError(err)
	}
	include := true
	if args.IncludeUpcoming != nil {
		include = *args.IncludeUpcoming
	}
	res, err := s.svc.GetMilestoneStatus(ctx, asOf, derefString(args.Source), derefString(args.Pack), include)
	if err != nil {
		return nil, toToolError(err)
	}
	return res, nil
}

// ---------------------------------------------------------------------------
// record_checkup / get_checkup_status
// ---------------------------------------------------------------------------

func (s *Server) handleRecordCheckup(ctx context.Context, c *caller, req mcp.CallToolRequest) (any, *toolError) {
	var args checkupArg
	if te := decodeArgs(req, &args); te != nil {
		return nil, te
	}
	var occurred time.Time
	if raw := strings.TrimSpace(derefString(args.OccurredAt)); raw != "" {
		t, err := present.ParseOccurredAt(raw, s.svc.Location(), c.now)
		if err != nil {
			return nil, toToolError(err)
		}
		occurred = t
	}
	in := domain.CheckupInput{CheckupCode: args.CheckupCode}
	if args.Facility != nil {
		in.Facility = *args.Facility
	}
	if args.Note != nil {
		in.Note = *args.Note
	}
	res, err := s.svc.RecordCheckup(ctx, store.RecordOptions{
		Actor: c.actor, OccurredAt: occurred, OccurredAtExplicit: true, Now: c.now,
	}, in)
	if err != nil {
		return nil, toToolError(err)
	}
	return map[string]any{
		"duplicate": res.Duplicate,
		"event":     res.Event,
		"message":   confirmation(res),
	}, nil
}

func (s *Server) handleCheckupStatus(ctx context.Context, c *caller, req mcp.CallToolRequest) (any, *toolError) {
	var args struct {
		AsOf         *string `json:"as_of"`
		IncludeWeigh *bool   `json:"include_weigh"`
		Source       *string `json:"source"`
		Pack         *string `json:"pack"`
	}
	if te := decodeArgs(req, &args); te != nil {
		return nil, te
	}
	asOf, err := present.ParseAsOf(derefString(args.AsOf), s.svc.Location(), c.now)
	if err != nil {
		return nil, toToolError(err)
	}
	includeWeigh := args.IncludeWeigh != nil && *args.IncludeWeigh
	res, err := s.svc.GetCheckupStatus(ctx, asOf, derefString(args.Source), derefString(args.Pack), includeWeigh)
	if err != nil {
		return nil, toToolError(err)
	}
	return res, nil
}

// ---------------------------------------------------------------------------
// get_guidance
// ---------------------------------------------------------------------------

func (s *Server) handleGuidance(ctx context.Context, c *caller, req mcp.CallToolRequest) (any, *toolError) {
	var args struct {
		AsOf   *string `json:"as_of"`
		Source *string `json:"source"`
		Pack   *string `json:"pack"`
	}
	if te := decodeArgs(req, &args); te != nil {
		return nil, te
	}
	asOf, err := present.ParseAsOf(derefString(args.AsOf), s.svc.Location(), c.now)
	if err != nil {
		return nil, toToolError(err)
	}
	res, err := s.svc.GetGuidance(ctx, asOf, derefString(args.Source), derefString(args.Pack))
	if err != nil {
		return nil, toToolError(err)
	}
	return res, nil
}

// ---------------------------------------------------------------------------
// get_due_timeline
// ---------------------------------------------------------------------------

func (s *Server) handleDueTimeline(ctx context.Context, c *caller, req mcp.CallToolRequest) (any, *toolError) {
	var args struct {
		AsOf  *string `json:"as_of"`
		Limit *int    `json:"limit"`
		Pack  *string `json:"pack"`
	}
	if te := decodeArgs(req, &args); te != nil {
		return nil, te
	}
	asOf, err := present.ParseAsOf(derefString(args.AsOf), s.svc.Location(), c.now)
	if err != nil {
		return nil, toToolError(err)
	}
	limit := 0
	if args.Limit != nil {
		limit = *args.Limit
	}
	res, err := s.svc.GetDueTimeline(ctx, asOf, derefString(args.Pack), limit)
	if err != nil {
		return nil, toToolError(err)
	}
	return res, nil
}

// ---------------------------------------------------------------------------
// get_daily_summary
// ---------------------------------------------------------------------------

func (s *Server) handleDailySummary(ctx context.Context, c *caller, req mcp.CallToolRequest) (any, *toolError) {
	var args struct {
		Date *string `json:"date"`
	}
	if te := decodeArgs(req, &args); te != nil {
		return nil, te
	}
	sum, err := s.svc.GetDailySummary(ctx, derefString(args.Date))
	if err != nil {
		return nil, toToolError(err)
	}
	return sum, nil
}

// ---------------------------------------------------------------------------
// query_events
// ---------------------------------------------------------------------------

func (s *Server) handleQueryEvents(ctx context.Context, c *caller, req mcp.CallToolRequest) (any, *toolError) {
	var args struct {
		FromDate    *string `json:"from_date"`
		ToDate      *string `json:"to_date"`
		Kind        *string `json:"kind"`
		Limit       *int    `json:"limit"`
		Offset      *int    `json:"offset"`
		IncludeVoid *bool   `json:"include_void"`
	}
	if te := decodeArgs(req, &args); te != nil {
		return nil, te
	}
	res, err := s.svc.QueryEvents(ctx, service.QueryEventsRequest{
		FromDate:    derefString(args.FromDate),
		ToDate:      derefString(args.ToDate),
		Kind:        derefString(args.Kind),
		Limit:       args.Limit,
		Offset:      args.Offset,
		IncludeVoid: args.IncludeVoid != nil && *args.IncludeVoid,
		Now:         c.now,
	})
	if err != nil {
		return nil, toToolError(err)
	}
	return res, nil
}

// ---------------------------------------------------------------------------
// correct_event
// ---------------------------------------------------------------------------

func (s *Server) handleCorrectEvent(ctx context.Context, c *caller, req mcp.CallToolRequest) (any, *toolError) {
	var args struct {
		EventID      string           `json:"event_id"`
		Reason       string           `json:"reason"`
		Void         *bool            `json:"void"`
		OccurredAt   *string          `json:"occurred_at"`
		Feeding      *feedingArg      `json:"feeding"`
		Diaper       *diaperArg       `json:"diaper"`
		Measurement  *measurementArg  `json:"measurement"`
		Immunization *immunizationArg `json:"immunization"`
		Milestone    *milestoneArg    `json:"milestone"`
		Checkup      *checkupArg      `json:"checkup"`
		Note         *string          `json:"note"`
	}
	if te := decodeArgs(req, &args); te != nil {
		return nil, te
	}

	corr := store.Correction{Reason: args.Reason, Note: args.Note}
	if args.Void != nil {
		corr.Void = *args.Void
	}
	if args.OccurredAt != nil && strings.TrimSpace(*args.OccurredAt) != "" {
		at, err := present.ParseOccurredAt(*args.OccurredAt, s.svc.Location(), c.now)
		if err != nil {
			return nil, toToolError(err)
		}
		corr.OccurredAt = &at
	}
	if args.Feeding != nil {
		in := args.Feeding.toDomain()
		corr.Feeding = &in
		if args.Feeding.Note != nil && corr.Note == nil {
			corr.Note = args.Feeding.Note
		}
	}
	if args.Diaper != nil {
		corr.Diaper = &domain.DiaperInput{
			Classification: domain.DiaperClass(args.Diaper.Classification),
		}
		if args.Diaper.Note != nil && corr.Note == nil {
			corr.Note = args.Diaper.Note
		}
	}
	if args.Measurement != nil {
		in := args.Measurement.toDomain()
		corr.Measurement = &in
		if args.Measurement.Note != nil && corr.Note == nil {
			corr.Note = args.Measurement.Note
		}
	}
	if args.Immunization != nil {
		in := args.Immunization.toDomain()
		corr.Immunization = &in
		if args.Immunization.Note != nil && corr.Note == nil {
			corr.Note = args.Immunization.Note
		}
	}
	if args.Milestone != nil {
		in := domain.MilestoneInput{MilestoneCode: args.Milestone.MilestoneCode}
		if args.Milestone.ObservedBy != nil {
			in.ObservedBy = *args.Milestone.ObservedBy
		}
		if args.Milestone.AchievedAt != nil && strings.TrimSpace(*args.Milestone.AchievedAt) != "" {
			t, err := present.ParseAchievedDate(*args.Milestone.AchievedAt, s.svc.Location())
			if err != nil {
				return nil, toToolError(err)
			}
			in.AchievedAt = &t
		}
		if args.Milestone.Note != nil {
			in.Note = *args.Milestone.Note
		}
		corr.Milestone = &in
		if args.Milestone.Note != nil && corr.Note == nil {
			corr.Note = args.Milestone.Note
		}
	}
	if args.Checkup != nil {
		in := domain.CheckupInput{CheckupCode: args.Checkup.CheckupCode}
		if args.Checkup.Facility != nil {
			in.Facility = *args.Checkup.Facility
		}
		if args.Checkup.Note != nil {
			in.Note = *args.Checkup.Note
		}
		corr.Checkup = &in
		if args.Checkup.Note != nil && corr.Note == nil {
			corr.Note = args.Checkup.Note
		}
	}

	res, revisions, err := s.svc.CorrectEvent(ctx, store.RecordOptions{Actor: c.actor, Now: c.now}, args.EventID, corr)
	if err != nil {
		return nil, toToolError(err)
	}
	return map[string]any{
		"duplicate": res.Duplicate,
		"event":     res.Event,
		"revision":  res.Event.Revision,
		"history":   revisions,
		"message": fmt.Sprintf("Correction saved by %s. The previous version is kept in the audit history; the record is now revision %d.",
			res.Event.RecordedBy.DisplayName, res.Event.Revision),
	}, nil
}

// ---------------------------------------------------------------------------
// get_baby_profile
// ---------------------------------------------------------------------------

func (s *Server) handleBabyProfile(ctx context.Context, c *caller, req mcp.CallToolRequest) (any, *toolError) {
	out, err := s.svc.GetBabyProfile(ctx, c.now)
	if err != nil {
		return nil, toToolError(err)
	}
	return out, nil
}

// explicit reports whether the caller actually supplied a timestamp, which decides
// whether it joins the idempotency key (an omitted time must stay retry-stable).
func explicit(p *string) bool {
	return p != nil && strings.TrimSpace(*p) != ""
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// ---------------------------------------------------------------------------
// assess_growth
// ---------------------------------------------------------------------------

func (s *Server) handleAssessGrowth(ctx context.Context, c *caller, req mcp.CallToolRequest) (any, *toolError) {
	var args struct {
		EventID string `json:"event_id"`
	}
	if te := decodeArgs(req, &args); te != nil {
		return nil, te
	}
	out, err := s.svc.AssessGrowth(ctx, args.EventID)
	if err != nil {
		return nil, toToolError(err)
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// get_growth_chart
// ---------------------------------------------------------------------------

func (s *Server) handleGrowthChart(ctx context.Context, c *caller, req mcp.CallToolRequest) (any, *toolError) {
	var args struct {
		Indicator string `json:"indicator"`
		FromDay   *int   `json:"from_day"`
		ToDay     *int   `json:"to_day"`
	}
	if te := decodeArgs(req, &args); te != nil {
		return nil, te
	}
	res, err := s.svc.GetGrowthChart(ctx, service.GrowthChartRequest{
		Indicator: args.Indicator,
		FromDay:   args.FromDay,
		ToDay:     args.ToDay,
	})
	if err != nil {
		return nil, toToolError(err)
	}
	return res, nil
}
