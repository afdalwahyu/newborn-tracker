package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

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
	if opt.OccurredAt.Before(baby.BirthAt) {
		return RecordResult{}, &domain.ValidationError{Field: "occurred_at", Code: "out_of_range",
			Message: fmt.Sprintf("occurred_at %s is before the birth time %s",
				opt.OccurredAt.In(s.loc).Format(time.RFC3339), baby.BirthAt.In(s.loc).Format(time.RFC3339))}
	}

	var ref int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ref_checkup WHERE code = ?`, in.CheckupCode).Scan(&ref); err != nil {
		return RecordResult{}, err
	}
	if ref == 0 {
		return RecordResult{}, &domain.ValidationError{Field: "checkup_code", Code: "not_found",
			Message: fmt.Sprintf("unknown checkup_code %q; read the available codes from get_checkup_status", in.CheckupCode)}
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

	var existingID string
	err = s.db.QueryRowContext(ctx,
		`SELECT e.id FROM events e JOIN checkup c ON c.event_id = e.id
		 WHERE c.checkup_code = ? AND e.status = 'active' ORDER BY e.occurred_at, e.id LIMIT 1`,
		in.CheckupCode).Scan(&existingID)
	if err == nil {
		return RecordResult{}, fmt.Errorf("%w: checkup %s is already recorded for this child (event %s); use correct_event to amend it instead of recording it twice",
			ErrConflict, in.CheckupCode, existingID)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return RecordResult{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RecordResult{}, err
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
		return RecordResult{}, err
	}

	ev, err := s.GetEvent(ctx, eventID)
	if err != nil {
		return RecordResult{}, err
	}
	return RecordResult{Event: ev}, nil
}

// GetCheckupStatus computes the checkup schedule for the child at asOf.
func (s *Store) GetCheckupStatus(ctx context.Context, asOf time.Time, includeWeigh bool) (CheckupStatusResult, error) {
	if asOf.IsZero() {
		asOf = s.now()
	}
	baby, err := s.GetBaby(ctx)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return CheckupStatusResult{}, fmt.Errorf("%w: no baby profile yet — create one before reading checkups", ErrNotFound)
		}
		return CheckupStatusResult{}, err
	}
	refs, err := s.loadRefCheckups(ctx)
	if err != nil {
		return CheckupStatusResult{}, err
	}
	recorded, err := s.loadRecordedCheckups(ctx)
	if err != nil {
		return CheckupStatusResult{}, err
	}
	evidence, err := s.loadCheckupEvidence(ctx)
	if err != nil {
		return CheckupStatusResult{}, err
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

func (s *Store) loadRefCheckups(ctx context.Context) ([]checkup.Ref, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT r.code, r.source_set, r.kind, r.title, r.title_en, r.age_months,
			r.age_min_months, r.age_max_months, r.age_min_hours, r.age_max_hours,
			r.what_en, r.what_id, r.why_en, r.why_id, r.optional, r.sex_scope,
			r.season_months, r.source_ref, r.notes, s.id, s.title, COALESCE(s.url, '')
		 FROM ref_checkup r JOIN ref_source s ON s.id = r.ref_source_id
		 ORDER BY r.code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []checkup.Ref
	for rows.Next() {
		var (
			c                                                              checkup.Ref
			titleEn, whatEn, whatID, whyEn, whyID, sexScope, season, notes sql.NullString
			ageMonths, ageMinM, ageMaxM, ageMinH, ageMaxH                  sql.NullInt64
			optional                                                       int
		)
		if err := rows.Scan(&c.Code, &c.SourceSet, &c.Kind, &c.Title, &titleEn, &ageMonths,
			&ageMinM, &ageMaxM, &ageMinH, &ageMaxH, &whatEn, &whatID, &whyEn, &whyID,
			&optional, &sexScope, &season, &c.SourceRef, &notes,
			&c.Source.ID, &c.Source.Title, &c.Source.URL); err != nil {
			return nil, err
		}
		c.TitleEn = strPtr(titleEn)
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
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) loadRecordedCheckups(ctx context.Context) ([]checkup.Record, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT e.id, e.occurred_at, c.checkup_code, c.facility, COALESCE(c.note, e.note)
		 FROM events e JOIN checkup c ON c.event_id = e.id
		 WHERE e.kind = 'checkup' AND e.status = 'active'
		 ORDER BY e.occurred_at, e.id`)
	if err != nil {
		return nil, err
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
			return nil, err
		}
		t, err := parseTime(occurred)
		if err != nil {
			return nil, err
		}
		r.OccurredAt = t.In(s.loc)
		r.Facility = strPtr(facility)
		r.Note = strPtr(note)
		out = append(out, r)
	}
	return out, rows.Err()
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
		return nil, err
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
			return nil, err
		}
		t, err := parseTime(occurred)
		if err != nil {
			return nil, err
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
	return out, rows.Err()
}
