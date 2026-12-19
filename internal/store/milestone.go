package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/domain"
	"github.com/afdalwahyu/newborn-tracker/internal/milestone"
)

// Milestone is the milestone-specific projection of an event.
type Milestone struct {
	MilestoneCode string  `json:"milestone_code"`
	ObservedBy    string  `json:"observed_by"`
	AchievedAt    *string `json:"achieved_at,omitempty"`
}

// MilestoneStatusResult is the milestone checklist view for one child.
type MilestoneStatusResult = milestone.Result

func milestoneFingerprint(in domain.MilestoneInput, achieved string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "milestone_code=%s;observed_by=%s", in.MilestoneCode, in.ObservedBy)
	if achieved != "" {
		b.WriteString(";achieved_at=" + achieved)
	}
	if note := strings.TrimSpace(in.Note); note != "" {
		b.WriteString(";note=" + note)
	}
	return b.String()
}

// localDate formats t as the calendar date in the household timezone. Stored
// dates, idempotency fingerprints and validation all go through this so a UTC
// timestamp near midnight cannot validate as one local date and store another.
func (s *Store) localDate(t time.Time) string {
	return t.In(s.loc).Format("2006-01-02")
}

// requireMilestoneCode rejects a milestone code that is not in ref_milestone.
func (s *Store) requireMilestoneCode(ctx context.Context, code string) error {
	var ref int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ref_milestone WHERE code = ?`, code).Scan(&ref); err != nil {
		return fmt.Errorf("check ref_milestone %s: %w", code, err)
	}
	if ref == 0 {
		return &domain.ValidationError{Field: "milestone_code", Code: "not_found",
			Message: fmt.Sprintf("unknown milestone_code %q; read the available codes from get_milestone_status", code)}
	}
	return nil
}

// milestoneConflict returns the first active milestone event holding code,
// optionally excluding excludeEventID (the event being corrected).
func (s *Store) milestoneConflict(ctx context.Context, code, excludeEventID string) (string, bool, error) {
	q := `SELECT e.id FROM events e JOIN milestone m ON m.event_id = e.id
		WHERE m.milestone_code = ? AND e.status = 'active'`
	args := []any{code}
	if excludeEventID != "" {
		q += ` AND e.id <> ?`
		args = append(args, excludeEventID)
	}
	q += ` ORDER BY e.occurred_at, e.id LIMIT 1`
	var existingID string
	err := s.db.QueryRowContext(ctx, q, args...).Scan(&existingID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("find milestone conflict for %s: %w", code, err)
	}
	return existingID, true, nil
}

// RecordMilestone stores one observed milestone event through the same event,
// idempotency and audit machinery as the other record kinds. A duplicate
// milestone_code for the same child is refused with a conflict pointing at the
// existing event; amend it with correct_event instead.
func (s *Store) RecordMilestone(ctx context.Context, opt RecordOptions, in domain.MilestoneInput) (RecordResult, error) {
	in = domain.NormalizeMilestone(in)
	if err := domain.ValidateMilestone(in); err != nil {
		return RecordResult{}, err
	}
	if opt.OccurredAt.IsZero() {
		opt.OccurredAt = opt.Now
	}
	if err := s.validateOccurredAt(opt.OccurredAt); err != nil {
		return RecordResult{}, &domain.ValidationError{Field: "occurred_at", Code: "out_of_range", Message: err.Error()}
	}
	baby, err := s.GetBaby(ctx)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return RecordResult{}, fmt.Errorf("%w: no baby profile yet — create it before recording events", ErrConflict)
		}
		return RecordResult{}, err
	}

	if err := s.validateOccurredAtNotBeforeBirth(opt.OccurredAt, baby.BirthAt); err != nil {
		return RecordResult{}, err
	}
	if err := s.validateAchievedAt(in.AchievedAt, baby, opt.Now); err != nil {
		return RecordResult{}, err
	}
	achieved := ""
	if in.AchievedAt != nil {
		achieved = s.localDate(*in.AchievedAt)
	}
	if err := s.requireMilestoneCode(ctx, in.MilestoneCode); err != nil {
		return RecordResult{}, err
	}

	var occurredForKey *time.Time
	if in.AchievedAt != nil {
		occurredForKey = in.AchievedAt
	}
	key := idempotencyKey(domain.KindMilestone, opt.Actor.MessageID, occurredForKey, milestoneFingerprint(in, achieved))
	if existing, ok, err := s.eventByIdempotencyKey(ctx, key); err != nil {
		return RecordResult{}, err
	} else if ok {
		return RecordResult{Event: existing, Duplicate: true}, nil
	}

	if existingID, ok, err := s.milestoneConflict(ctx, in.MilestoneCode, ""); err != nil {
		return RecordResult{}, err
	} else if ok {
		return RecordResult{}, fmt.Errorf("%w: milestone %s is already recorded for this child (event %s); use correct_event to amend it instead of recording it twice",
			ErrConflict, in.MilestoneCode, existingID)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RecordResult{}, fmt.Errorf("begin milestone transaction: %w", err)
	}
	defer tx.Rollback()

	now := s.now()
	eventID := newID()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO events (id, baby_id, kind, occurred_at, recorded_at, recorded_by,
			source_chat_id, source_chat_type, source_message_id, idempotency_key, status,
			revision, note, created_at, updated_at)
		 VALUES (?,?,?,?,?,?,?,?,?,?, 'active', 1, ?, ?, ?)`,
		eventID, baby.ID, string(domain.KindMilestone), formatTime(opt.OccurredAt), formatTime(now),
		opt.Actor.Parent.ID, opt.Actor.ChatID, opt.Actor.ChatType, opt.Actor.MessageID, key,
		nullStr(&in.Note), formatTime(now), formatTime(now)); err != nil {
		if isUniqueViolation(err) {
			// The insert failed; roll back explicitly before the retry lookup.
			// The rollback error itself is not actionable once tx is aborted.
			_ = tx.Rollback()
			if existing, ok, e := s.eventByIdempotencyKey(ctx, key); e == nil && ok {
				return RecordResult{Event: existing, Duplicate: true}, nil
			}
		}
		return RecordResult{}, fmt.Errorf("insert event: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO milestone (event_id, milestone_code, observed_by, achieved_at, note) VALUES (?,?,?,?,?)`,
		eventID, in.MilestoneCode, in.ObservedBy, nullEmpty(achieved), nullStr(&in.Note)); err != nil {
		return RecordResult{}, fmt.Errorf("insert milestone: %w", err)
	}
	if err := insertAudit(ctx, tx, now, "record_milestone", "event", eventID, &opt.Actor, map[string]any{
		"occurred_at":    formatTime(opt.OccurredAt),
		"milestone_code": in.MilestoneCode,
		"observed_by":    in.ObservedBy,
		"achieved_at":    achieved,
		"event_kind":     "milestone",
	}); err != nil {
		return RecordResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return RecordResult{}, fmt.Errorf("commit milestone transaction: %w", err)
	}

	ev, err := s.GetEvent(ctx, eventID)
	if err != nil {
		return RecordResult{}, fmt.Errorf("load recorded milestone event %s: %w", eventID, err)
	}
	return RecordResult{Event: ev}, nil
}

// GetMilestoneStatus computes the checklist for the child at asOf. sourceSet
// filters to one source_set (any seeded value; "cdc" is an alias for
// "cdc2022"; "all" or "*" means no filter). When sourceSet is empty the pack's
// milestone members provide the filter; pack=all merges every seeded source.
func (s *Store) GetMilestoneStatus(ctx context.Context, asOf time.Time, sourceSet, pack string, includeUpcoming bool) (MilestoneStatusResult, error) {
	if asOf.IsZero() {
		asOf = s.now()
	}
	baby, err := s.GetBaby(ctx)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return MilestoneStatusResult{}, fmt.Errorf("%w: no baby profile yet — create one before reading milestones", ErrNotFound)
		}
		return MilestoneStatusResult{}, fmt.Errorf("get baby for milestone status: %w", err)
	}
	sourceSets, err := s.resolveMilestoneSourceSets(ctx, sourceSet, pack)
	if err != nil {
		return MilestoneStatusResult{}, err
	}
	items, err := s.loadRefMilestones(ctx, sourceSets)
	if err != nil {
		return MilestoneStatusResult{}, fmt.Errorf("load milestone references: %w", err)
	}
	recorded, err := s.loadRecordedMilestones(ctx)
	if err != nil {
		return MilestoneStatusResult{}, fmt.Errorf("load recorded milestones: %w", err)
	}
	sources, err := s.loadMilestoneSources(ctx, sourceSets)
	if err != nil {
		return MilestoneStatusResult{}, fmt.Errorf("load milestone sources: %w", err)
	}
	return milestone.Compute(milestone.Input{
		BirthAt:            baby.BirthAt,
		GestationalAgeDays: baby.GestationalAgeDays,
		Location:           s.loc,
		AsOf:               asOf,
		Items:              items,
		Recorded:           recorded,
		IncludeUpcoming:    includeUpcoming,
		Sources:            sources,
	}), nil
}

func (s *Store) loadRefMilestones(ctx context.Context, sourceSets []string) ([]milestone.Item, error) {
	q := `SELECT code, source_set, age_months, domain, text_orig, text_id, is_screening, source_ref, notes
		FROM ref_milestone`
	var args []any
	if len(sourceSets) > 0 {
		q += ` WHERE source_set IN (` + placeholders(len(sourceSets)) + `)`
		args = stringArgs(sourceSets)
	}
	q += ` ORDER BY age_months, code`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query ref_milestone: %w", err)
	}
	defer rows.Close()
	var out []milestone.Item
	for rows.Next() {
		var (
			it          milestone.Item
			textID      sql.NullString
			isScreening int
			notes       sql.NullString
		)
		if err := rows.Scan(&it.Code, &it.SourceSet, &it.AgeMonths, &it.Domain, &it.TextOrig,
			&textID, &isScreening, &it.SourceRef, &notes); err != nil {
			return nil, fmt.Errorf("scan ref_milestone: %w", err)
		}
		it.TextID = strPtr(textID)
		it.IsScreening = isScreening != 0
		it.Notes = strPtr(notes)
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate ref_milestone: %w", err)
	}
	return out, nil
}

func (s *Store) loadRecordedMilestones(ctx context.Context) ([]milestone.Recorded, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT e.id, e.occurred_at, m.milestone_code, m.observed_by, m.achieved_at, COALESCE(m.note, e.note)
		 FROM events e JOIN milestone m ON m.event_id = e.id
		 WHERE e.kind = 'milestone' AND e.status = 'active'
		 ORDER BY e.occurred_at, e.id`)
	if err != nil {
		return nil, fmt.Errorf("query recorded milestones: %w", err)
	}
	defer rows.Close()
	var out []milestone.Recorded
	for rows.Next() {
		var (
			r        milestone.Recorded
			occurred string
			achieved sql.NullString
			note     sql.NullString
		)
		if err := rows.Scan(&r.EventID, &occurred, &r.MilestoneCode, &r.ObservedBy, &achieved, &note); err != nil {
			return nil, fmt.Errorf("scan recorded milestone: %w", err)
		}
		t, err := parseTime(occurred)
		if err != nil {
			return nil, fmt.Errorf("parse milestone occurred_at %q: %w", occurred, err)
		}
		r.OccurredAt = t.In(s.loc)
		r.AchievedAt = strPtr(achieved)
		r.Note = strPtr(note)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate recorded milestones: %w", err)
	}
	return out, nil
}

func (s *Store) loadMilestoneSources(ctx context.Context, sourceSets []string) ([]milestone.SourceInfo, error) {
	q := `SELECT DISTINCT s.id, s.title, COALESCE(s.url, '')
		FROM ref_milestone r JOIN ref_source s ON s.id = r.ref_source_id`
	var args []any
	if len(sourceSets) > 0 {
		q += ` WHERE r.source_set IN (` + placeholders(len(sourceSets)) + `)`
		args = stringArgs(sourceSets)
	}
	q += ` ORDER BY s.id`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query milestone sources: %w", err)
	}
	defer rows.Close()
	out := []milestone.SourceInfo{}
	for rows.Next() {
		var si milestone.SourceInfo
		if err := rows.Scan(&si.ID, &si.Title, &si.URL); err != nil {
			return nil, fmt.Errorf("scan milestone source: %w", err)
		}
		out = append(out, si)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate milestone sources: %w", err)
	}
	return out, nil
}
