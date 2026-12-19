package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/applicability"
	"github.com/afdalwahyu/newborn-tracker/internal/checkup"
	"github.com/afdalwahyu/newborn-tracker/internal/domain"
)

// Checkup is the checkup-specific projection of an event.
type Checkup struct {
	CheckupCode string  `json:"checkup_code"`
	Facility    *string `json:"facility,omitempty"`
}

// CheckupStatusResult is the checkup schedule view for one child.
type CheckupStatusResult = checkup.Result

func checkupFingerprint(in domain.CheckupInput) string {
	var b strings.Builder
	fmt.Fprintf(&b, "checkup_code=%s", in.CheckupCode)
	if v := strings.TrimSpace(in.Facility); v != "" {
		b.WriteString(";facility=" + v)
	}
	if v := strings.TrimSpace(in.Note); v != "" {
		b.WriteString(";note=" + v)
	}
	return b.String()
}

// validateOccurredAtNotBeforeBirth rejects an occurrence timestamp earlier than
// the baby's birth time, using the same message for record and correction.
func (s *Store) validateOccurredAtNotBeforeBirth(occurredAt, birthAt time.Time) error {
	if occurredAt.Before(birthAt) {
		return &domain.ValidationError{Field: "occurred_at", Code: "out_of_range",
			Message: fmt.Sprintf("occurred_at %s is before the birth time %s",
				occurredAt.In(s.loc).Format(time.RFC3339), birthAt.In(s.loc).Format(time.RFC3339))}
	}
	return nil
}

// requireCheckupCode rejects a checkup code that is not in ref_checkup.
func (s *Store) requireCheckupCode(ctx context.Context, code string) error {
	var ref int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ref_checkup WHERE code = ?`, code).Scan(&ref); err != nil {
		return fmt.Errorf("check ref_checkup %s: %w", code, err)
	}
	if ref == 0 {
		return &domain.ValidationError{Field: "checkup_code", Code: "not_found",
			Message: fmt.Sprintf("unknown checkup_code %q; read the available codes from get_checkup_status", code)}
	}
	return nil
}

// checkupConflict returns the first active checkup event holding code,
// optionally excluding excludeEventID (the event being corrected).
func (s *Store) checkupConflict(ctx context.Context, code, excludeEventID string) (string, bool, error) {
	q := `SELECT e.id FROM events e JOIN checkup c ON c.event_id = e.id
		WHERE c.checkup_code = ? AND e.status = 'active'`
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
		return "", false, fmt.Errorf("find checkup conflict for %s: %w", code, err)
	}
	return existingID, true, nil
}

// RecordCheckup stores one recorded checkup/schedule item. It mirrors
// RecordImmunization: same idempotency, validation and audit pattern. A second
// active record for the same checkup_code is refused with a conflict pointing
// at the existing event; use correct_event instead.
func (s *Store) RecordCheckup(ctx context.Context, opt RecordOptions, in domain.CheckupInput) (RecordResult, error) {
	in = domain.NormalizeCheckup(in)
	if err := domain.ValidateCheckup(in); err != nil {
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
	if err := s.requireCheckupCode(ctx, in.CheckupCode); err != nil {
		return RecordResult{}, err
	}

	var occurredForKey *time.Time
	if opt.OccurredAtExplicit {
		occurredForKey = &opt.OccurredAt
	}
	key := idempotencyKey(domain.KindCheckup, opt.Actor.MessageID, occurredForKey, checkupFingerprint(in))
	if existing, ok, err := s.eventByIdempotencyKey(ctx, key); err != nil {
		return RecordResult{}, err
	} else if ok {
		return RecordResult{Event: existing, Duplicate: true}, nil
	}

	if existingID, ok, err := s.checkupConflict(ctx, in.CheckupCode, ""); err != nil {
		return RecordResult{}, err
	} else if ok {
		return RecordResult{}, fmt.Errorf("%w: checkup %s is already recorded for this child (event %s); use correct_event to amend it instead of recording it twice",
			ErrConflict, in.CheckupCode, existingID)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RecordResult{}, fmt.Errorf("begin checkup transaction: %w", err)
	}
	defer tx.Rollback()

	now := s.now()
	eventID := newID()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO events (id, baby_id, kind, occurred_at, recorded_at, recorded_by,
			source_chat_id, source_chat_type, source_message_id, idempotency_key, status,
			revision, note, created_at, updated_at)
		 VALUES (?,?,?,?,?,?,?,?,?,?, 'active', 1, ?, ?, ?)`,
		eventID, baby.ID, string(domain.KindCheckup), formatTime(opt.OccurredAt), formatTime(now),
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
		`INSERT INTO checkup (event_id, checkup_code, facility, note) VALUES (?,?,?,?)`,
		eventID, in.CheckupCode, nullStr(strPtrOrNil(in.Facility)), nullStr(&in.Note)); err != nil {
		return RecordResult{}, fmt.Errorf("insert checkup: %w", err)
	}
	if err := insertAudit(ctx, tx, now, "record_checkup", "event", eventID, &opt.Actor, map[string]any{
		"occurred_at":  formatTime(opt.OccurredAt),
		"checkup_code": in.CheckupCode,
		"event_kind":   "checkup",
	}); err != nil {
		return RecordResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return RecordResult{}, fmt.Errorf("commit checkup transaction: %w", err)
	}

	ev, err := s.GetEvent(ctx, eventID)
	if err != nil {
		return RecordResult{}, fmt.Errorf("load recorded checkup event %s: %w", eventID, err)
	}
	return RecordResult{Event: ev}, nil
}

// GetCheckupStatus computes the checkup schedule for the child at asOf.
// sourceSet filters to one ref_checkup.source_set (any seeded value; "all" or
// "*" means no filter). When it is empty the pack's checkup members provide
// the filter; pack=all merges every seeded source.
func (s *Store) GetCheckupStatus(ctx context.Context, asOf time.Time, sourceSet, pack string, includeWeigh bool) (CheckupStatusResult, error) {
	if asOf.IsZero() {
		asOf = s.now()
	}
	baby, err := s.GetBaby(ctx)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return CheckupStatusResult{}, fmt.Errorf("%w: no baby profile yet — create one before reading checkups", ErrNotFound)
		}
		return CheckupStatusResult{}, fmt.Errorf("get baby for checkup status: %w", err)
	}
	sourceSets, err := s.resolveCheckupSourceSets(ctx, sourceSet, pack)
	if err != nil {
		return CheckupStatusResult{}, err
	}
	refs, err := s.loadRefCheckups(ctx, sourceSets)
	if err != nil {
		return CheckupStatusResult{}, fmt.Errorf("load checkup references: %w", err)
	}
	recorded, err := s.loadRecordedCheckups(ctx)
	if err != nil {
		return CheckupStatusResult{}, fmt.Errorf("load recorded checkups: %w", err)
	}
	evidence, err := s.loadCheckupEvidence(ctx)
	if err != nil {
		return CheckupStatusResult{}, fmt.Errorf("load checkup evidence: %w", err)
	}
	return checkup.Compute(checkup.Input{
		BirthAt:      baby.BirthAt,
		Location:     s.loc,
		AsOf:         asOf,
		Refs:         refs,
		Recorded:     recorded,
		Evidence:     evidence,
		IncludeWeigh: includeWeigh,
	}), nil
}

func (s *Store) loadRefCheckups(ctx context.Context, sourceSets []string) ([]checkup.Ref, error) {
	q := `SELECT r.code, r.source_set, r.window_mode, r.close_at_months, r.kind, r.title, r.title_en, r.age_months,
			r.age_min_months, r.age_max_months, r.age_min_hours, r.age_max_hours,
			r.what_en, r.what_id, r.why_en, r.why_id, r.optional, r.sex_scope,
			r.season_months, r.source_ref, r.notes, r.applicable_if,
			s.id, s.title, COALESCE(s.url, '')
		 FROM ref_checkup r JOIN ref_source s ON s.id = r.ref_source_id`
	var args []any
	if len(sourceSets) > 0 {
		q += ` WHERE r.source_set IN (` + placeholders(len(sourceSets)) + `)`
		args = stringArgs(sourceSets)
	}
	q += ` ORDER BY r.code`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query ref_checkup: %w", err)
	}
	defer rows.Close()
	var out []checkup.Ref
	for rows.Next() {
		var (
			c                                                              checkup.Ref
			titleEn, whatEn, whatID, whyEn, whyID, sexScope, season, notes sql.NullString
			ageMonths, ageMinM, ageMaxM, ageMinH, ageMaxH, closeAtMonths   sql.NullInt64
			optional                                                       int
			applicableIf                                                   string
		)
		if err := rows.Scan(&c.Code, &c.SourceSet, &c.WindowMode, &closeAtMonths, &c.Kind, &c.Title, &titleEn, &ageMonths,
			&ageMinM, &ageMaxM, &ageMinH, &ageMaxH, &whatEn, &whatID, &whyEn, &whyID,
			&optional, &sexScope, &season, &c.SourceRef, &notes, &applicableIf,
			&c.Source.ID, &c.Source.Title, &c.Source.URL); err != nil {
			return nil, fmt.Errorf("scan ref_checkup: %w", err)
		}
		c.TitleEn = strPtr(titleEn)
		c.CloseAtMonths = intPtr(closeAtMonths)
		c.AgeMonths = intPtr(ageMonths)
		c.AgeMinMonths = intPtr(ageMinM)
		c.AgeMaxMonths = intPtr(ageMaxM)
		c.AgeMinHours = intPtr(ageMinH)
		c.AgeMaxHours = intPtr(ageMaxH)
		c.WhatEn = strPtr(whatEn)
		c.WhatID = strPtr(whatID)
		c.WhyEn = strPtr(whyEn)
		c.WhyID = strPtr(whyID)
		c.Optional = optional != 0
		c.SexScope = strPtr(sexScope)
		c.SeasonMonths = strPtr(season)
		c.Notes = strPtr(notes)
		c.ApplicableIf = applicability.Parse(applicableIf)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate ref_checkup: %w", err)
	}
	return out, nil
}

func (s *Store) loadRecordedCheckups(ctx context.Context) ([]checkup.Record, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT e.id, e.occurred_at, c.checkup_code, c.facility, COALESCE(c.note, e.note)
		 FROM events e JOIN checkup c ON c.event_id = e.id
		 WHERE e.kind = 'checkup' AND e.status = 'active'
		 ORDER BY e.occurred_at, e.id`)
	if err != nil {
		return nil, fmt.Errorf("query recorded checkups: %w", err)
	}
	defer rows.Close()
	var out []checkup.Record
	for rows.Next() {
		var (
			r        checkup.Record
			occurred string
			facility sql.NullString
			note     sql.NullString
		)
		if err := rows.Scan(&r.EventID, &occurred, &r.CheckupCode, &facility, &note); err != nil {
			return nil, fmt.Errorf("scan recorded checkup: %w", err)
		}
		t, err := parseTime(occurred)
		if err != nil {
			return nil, fmt.Errorf("parse checkup occurred_at %q: %w", occurred, err)
		}
		r.OccurredAt = t.In(s.loc)
		r.Facility = strPtr(facility)
		r.Note = strPtr(note)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate recorded checkups: %w", err)
	}
	return out, nil
}

func (s *Store) loadCheckupEvidence(ctx context.Context) ([]checkup.EvidenceEvent, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT e.id, e.kind, e.occurred_at,
			COALESCE(i.vaccine_code, ''), COALESCE(i.dose_no, 0),
			m.weight_g, m.length_mm, m.head_circumference_mm
		 FROM events e
		 LEFT JOIN immunization i ON i.event_id = e.id
		 LEFT JOIN measurement m ON m.event_id = e.id
		 WHERE e.status = 'active' AND e.kind IN ('immunization', 'measurement')
		 ORDER BY e.occurred_at, e.id`)
	if err != nil {
		return nil, fmt.Errorf("query checkup evidence: %w", err)
	}
	defer rows.Close()
	var out []checkup.EvidenceEvent
	for rows.Next() {
		var (
			ev                   checkup.EvidenceEvent
			occurred             string
			vaccine              string
			doseNo               int
			weight, length, head sql.NullInt64
		)
		if err := rows.Scan(&ev.EventID, &ev.Kind, &occurred, &vaccine, &doseNo, &weight, &length, &head); err != nil {
			return nil, fmt.Errorf("scan checkup evidence: %w", err)
		}
		t, err := parseTime(occurred)
		if err != nil {
			return nil, fmt.Errorf("parse checkup evidence occurred_at %q: %w", occurred, err)
		}
		ev.OccurredAt = t.In(s.loc)
		if ev.Kind == string(domain.KindImmunization) {
			ev.Summary = fmt.Sprintf("immunization %s dose %d", vaccine, doseNo)
		} else {
			parts := []string{}
			if weight.Valid {
				parts = append(parts, fmt.Sprintf("weight %dg", weight.Int64))
			}
			if length.Valid {
				parts = append(parts, fmt.Sprintf("length %dmm", length.Int64))
			}
			if head.Valid {
				parts = append(parts, fmt.Sprintf("head %dmm", head.Int64))
			}
			if len(parts) == 0 {
				ev.Summary = "measurement"
			} else {
				ev.Summary = "measurement " + strings.Join(parts, ", ")
			}
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate checkup evidence: %w", err)
	}
	return out, nil
}
