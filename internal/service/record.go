package service

import (
	"context"

	"github.com/afdalwahyu/newborn-tracker/internal/domain"
	"github.com/afdalwahyu/newborn-tracker/internal/store"
)

// RecordFeeding stores one feeding event (idempotent on the message key).
func (s *Service) RecordFeeding(ctx context.Context, opt store.RecordOptions, in domain.FeedingInput) (store.RecordResult, error) {
	return s.st.RecordFeeding(ctx, opt, in)
}

// RecordDiaper stores one diaper event.
func (s *Service) RecordDiaper(ctx context.Context, opt store.RecordOptions, in domain.DiaperInput) (store.RecordResult, error) {
	return s.st.RecordDiaper(ctx, opt, in)
}

// RecordMeasurement stores one growth measurement event.
func (s *Service) RecordMeasurement(ctx context.Context, opt store.RecordOptions, in domain.MeasurementInput) (store.RecordResult, error) {
	return s.st.RecordMeasurement(ctx, opt, in)
}

// RecordImmunization stores one vaccine dose.
func (s *Service) RecordImmunization(ctx context.Context, opt store.RecordOptions, in domain.ImmunizationInput) (store.RecordResult, error) {
	return s.st.RecordImmunization(ctx, opt, in)
}

// RecordMilestone stores one observed milestone.
func (s *Service) RecordMilestone(ctx context.Context, opt store.RecordOptions, in domain.MilestoneInput) (store.RecordResult, error) {
	return s.st.RecordMilestone(ctx, opt, in)
}

// RecordCheckup stores one checkup event. Unlike the other event kinds a
// checkup must carry an explicit occurred_at, because the visit date is the
// record; a zero time is rejected instead of silently becoming "now".
func (s *Service) RecordCheckup(ctx context.Context, opt store.RecordOptions, in domain.CheckupInput) (store.RecordResult, error) {
	if opt.OccurredAt.IsZero() {
		return store.RecordResult{}, &domain.ValidationError{
			Field:   "occurred_at",
			Code:    "required",
			Message: "occurred_at is required for a checkup record",
		}
	}
	return s.st.RecordCheckup(ctx, opt, in)
}

// CorrectEvent amends or voids an event and returns the new revision history.
func (s *Service) CorrectEvent(ctx context.Context, opt store.RecordOptions, eventID string, c store.Correction) (store.RecordResult, []store.Revision, error) {
	res, err := s.st.CorrectEvent(ctx, opt, eventID, c)
	if err != nil {
		return store.RecordResult{}, nil, err
	}
	revisions, err := s.st.Revisions(ctx, res.Event.EventID)
	if err != nil {
		return store.RecordResult{}, nil, err
	}
	return res, revisions, nil
}
