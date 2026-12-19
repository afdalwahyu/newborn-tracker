package service

import (
	"context"
	"strings"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/domain"
	"github.com/afdalwahyu/newborn-tracker/internal/growth"
	"github.com/afdalwahyu/newborn-tracker/internal/store"
)

// AssessGrowth computes descriptive WHO z-scores for one measurement event (or
// the latest measurement when eventID is empty).
func (s *Service) AssessGrowth(ctx context.Context, eventID string) (map[string]any, error) {
	baby, err := s.st.GetBaby(ctx)
	if err != nil {
		return nil, err
	}
	recs, err := s.st.ListMeasurements(ctx)
	if err != nil {
		return nil, err
	}
	var rec *store.MeasurementRecord
	if eventID != "" {
		for i := range recs {
			if recs[i].EventID == eventID {
				rec = &recs[i]
				break
			}
		}
		if rec == nil {
			return nil, &NotFoundError{Message: "no measurement event has that event_id."}
		}
	} else if len(recs) > 0 {
		rec = &recs[len(recs)-1]
	}
	if rec == nil {
		return map[string]any{
			"assessment": nil,
			"message":    "No measurement events recorded yet. Record one with record_measurement first.",
		}, nil
	}
	in := growthInput(baby, rec.OccurredAt, rec.Measurement, s.st.Location())
	return map[string]any{
		"assessment":        growth.Assess(in),
		"event_id":          rec.EventID,
		"occurred_at":       rec.OccurredAt,
		"measurement":       rec.Measurement,
		"measurement_count": len(recs),
		"note": "Z-scores and cut-offs are descriptive positions against the WHO reference, not a diagnosis. " +
			"Percentiles are derived from z.",
	}, nil
}

func growthInput(baby store.Baby, at time.Time, m store.Measurement, loc *time.Location) growth.Input {
	in := growth.Input{
		BirthAt:             baby.BirthAt,
		GestationalAgeDays:  baby.GestationalAgeDays,
		OccurredAt:          at,
		WeightG:             m.WeightG,
		LengthMM:            m.LengthMM,
		HeadCircumferenceMM: m.HeadCircumferenceMM,
		Location:            loc,
	}
	if baby.Sex != nil {
		in.Sex = *baby.Sex
	}
	return in
}

// GrowthChartRequest is the adapter-neutral form of the chart arguments.
type GrowthChartRequest struct {
	Indicator string
	FromDay   *int
	ToDay     *int
}

// GetGrowthChart assembles the WHO percentile curves and the child's measured
// points for one indicator.
func (s *Service) GetGrowthChart(ctx context.Context, req GrowthChartRequest) (growth.ChartResult, error) {
	name := strings.ToLower(strings.TrimSpace(req.Indicator))
	if name == "" {
		name = "weight"
	}
	if _, _, _, ok := growth.ChartIndicator(name); !ok {
		return growth.ChartResult{}, &domain.ValidationError{
			Field:   "indicator",
			Code:    "invalid_value",
			Message: "indicator must be one of weight, length, head, bmi",
		}
	}
	baby, err := s.st.GetBaby(ctx)
	if err != nil {
		return growth.ChartResult{}, err
	}
	recs, err := s.st.ListMeasurements(ctx)
	if err != nil {
		return growth.ChartResult{}, err
	}
	ms := make([]growth.MeasurementPoint, 0, len(recs))
	for _, r := range recs {
		ms = append(ms, growth.MeasurementPoint{
			EventID: r.EventID, OccurredAt: r.OccurredAt,
			WeightG: r.Measurement.WeightG, LengthMM: r.Measurement.LengthMM,
			HeadCircumferenceMM: r.Measurement.HeadCircumferenceMM,
		})
	}
	fromDay, toDay := 0, 1856
	if req.FromDay != nil {
		fromDay = *req.FromDay
	}
	if req.ToDay != nil {
		toDay = *req.ToDay
	}
	sex := ""
	if baby.Sex != nil {
		sex = *baby.Sex
	}
	return growth.BuildChart(name, sex, baby.BirthAt, baby.GestationalAgeDays, s.st.Location(), ms, fromDay, toDay), nil
}
