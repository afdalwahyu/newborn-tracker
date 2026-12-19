package service

import (
	"context"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/store"
	"github.com/afdalwahyu/newborn-tracker/internal/timeline"
)

// GetImmunizationStatus evaluates the active or requested schedule at asOf.
func (s *Service) GetImmunizationStatus(ctx context.Context, scheduleID, pack string, asOf time.Time) (store.StatusResult, error) {
	return s.st.GetImmunizationStatus(ctx, scheduleID, pack, asOf)
}

// GetMilestoneStatus evaluates the milestone checklist at asOf.
func (s *Service) GetMilestoneStatus(ctx context.Context, asOf time.Time, sourceSet, pack string, includeUpcoming bool) (store.MilestoneStatusResult, error) {
	return s.st.GetMilestoneStatus(ctx, asOf, sourceSet, pack, includeUpcoming)
}

// GetCheckupStatus evaluates the checkup schedule at asOf.
func (s *Service) GetCheckupStatus(ctx context.Context, asOf time.Time, sourceSet, pack string, includeWeigh bool) (store.CheckupStatusResult, error) {
	return s.st.GetCheckupStatus(ctx, asOf, sourceSet, pack, includeWeigh)
}

// GetGuidance selects age-matched guidance cards at asOf.
func (s *Service) GetGuidance(ctx context.Context, asOf time.Time, source, pack string) (store.GuidanceResult, error) {
	return s.st.GetGuidance(ctx, asOf, source, pack)
}

// GetDueTimeline merges immunisation, checkups and milestone bands for asOf.
func (s *Service) GetDueTimeline(ctx context.Context, asOf time.Time, pack string, limit int) (timeline.Result, error) {
	return s.st.GetDueTimeline(ctx, asOf, pack, limit)
}
