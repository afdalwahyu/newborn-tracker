package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/applicability"
	"github.com/afdalwahyu/newborn-tracker/internal/domain"
	"github.com/afdalwahyu/newborn-tracker/internal/immunization"
)

// Immunization is the immunisation-specific projection of an event.
type Immunization struct {
	VaccineCode string  `json:"vaccine_code"`
	DoseNo      int     `json:"dose_no"`
	ScheduleID  *string `json:"schedule_id,omitempty"`
	OffSchedule bool    `json:"off_schedule"`
	Facility    *string `json:"facility,omitempty"`
	BatchNo     *string `json:"batch_no,omitempty"`
	Route       *string `json:"route,omitempty"`
	Site        *string `json:"site,omitempty"`
	Provider    *string `json:"provider,omitempty"`
}

// StatusResult is the immunisation schedule view for one child.
type StatusResult = immunization.StatusResult

// DoseStatus is one computed dose row; aliased so callers need only internal/store.
type DoseStatus = immunization.DoseStatus

// immunizationFingerprint renders the clinical content of an immunisation
// deterministically so a retried call dedupes but a corrected one does not.
// The fields are the ones named in the phase 2 design: vaccine_code, dose_no,
// facility, batch_no, provider and the parent's note.
func immunizationFingerprint(in domain.ImmunizationInput) string {
	var b strings.Builder
	fmt.Fprintf(&b, "vaccine_code=%s;dose_no=%d", in.VaccineCode, in.DoseNo)
	for _, f := range []struct {
		name string
		val  string
	}{
		{"facility", in.Facility},
		{"batch_no", in.BatchNo},
		{"provider", in.Provider},
	} {
		if v := strings.TrimSpace(f.val); v != "" {
			b.WriteString(";" + f.name + "=" + v)
		}
	}
	if note := strings.TrimSpace(in.Note); note != "" {
		b.WriteString(";note=" + note)
	}
	return b.String()
}

// resolveImmunizationSchedule returns the default schedule id and whether the
// dose is on that schedule. A nil schedule id (no seeded default) marks the
// record off-schedule rather than failing.
func (s *Store) resolveImmunizationSchedule(ctx context.Context, code string, doseNo int) (*string, bool, error) {
	var scheduleID string
	err := s.db.QueryRowContext(ctx,
		`SELECT id FROM ref_schedule_version WHERE is_default = 1 ORDER BY id LIMIT 1`).Scan(&scheduleID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	var n int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM ref_vaccine_dose WHERE schedule_id = ? AND vaccine_code = ? AND dose_no = ?`,
		scheduleID, code, doseNo).Scan(&n); err != nil {
		return nil, false, err
	}
	return &scheduleID, n == 0, nil
}

// RecordImmunization stores one immunisation event. It mirrors RecordMeasurement:
// same idempotency pattern, same validation, same audit trail. The dose is
// linked to the default schedule when a matching reference row exists and is
// marked off_schedule=1 otherwise.
func (s *Store) RecordImmunization(ctx context.Context, opt RecordOptions, in domain.ImmunizationInput) (RecordResult, error) {
	in = domain.NormalizeImmunization(in)
	if err := domain.ValidateImmunization(in); err != nil {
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

	var occurredForKey *time.Time
	if opt.OccurredAtExplicit {
		occurredForKey = &opt.OccurredAt
	}
	key := idempotencyKey(domain.KindImmunization, opt.Actor.MessageID, occurredForKey, immunizationFingerprint(in))
	if existing, ok, err := s.eventByIdempotencyKey(ctx, key); err != nil {
		return RecordResult{}, err
	} else if ok {
		return RecordResult{Event: existing, Duplicate: true}, nil
	}

	scheduleID, offSchedule, err := s.resolveImmunizationSchedule(ctx, in.VaccineCode, in.DoseNo)
	if err != nil {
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
		eventID, baby.ID, string(domain.KindImmunization), formatTime(opt.OccurredAt), formatTime(now),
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
		`INSERT INTO immunization (event_id, vaccine_code, dose_no, schedule_id, off_schedule,
			facility, batch_no, route, site, provider) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		eventID, in.VaccineCode, in.DoseNo, nullable(scheduleID), boolInt(offSchedule),
		nullable(strPtrOrNil(in.Facility)), nullable(strPtrOrNil(in.BatchNo)),
		nullable(strPtrOrNil(in.Route)), nullable(strPtrOrNil(in.Site)),
		nullable(strPtrOrNil(in.Provider))); err != nil {
		return RecordResult{}, fmt.Errorf("insert immunization: %w", err)
	}
	if err := insertAudit(ctx, tx, now, "record_immunization", "event", eventID, &opt.Actor, map[string]any{
		"occurred_at":  formatTime(opt.OccurredAt),
		"vaccine_code": in.VaccineCode,
		"dose_no":      in.DoseNo,
		"off_schedule": offSchedule,
		"event_kind":   "immunization",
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

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// strPtrOrNil converts a string to *string, with blank -> nil so the schema
// convention (NULL = not recorded) is preserved.
func strPtrOrNil(v string) *string {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	return &v
}

// GetImmunizationStatus computes the schedule status for the child at asOf.
// An explicit scheduleID always wins. When it is empty the pack's immunization
// member selects the schedule; pack=all (or no immunization member) means the
// DB default schedule, since one schedule is evaluated at a time.
func (s *Store) GetImmunizationStatus(ctx context.Context, scheduleID, pack string, asOf time.Time) (StatusResult, error) {
	if asOf.IsZero() {
		asOf = s.now()
	}
	baby, err := s.GetBaby(ctx)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return StatusResult{}, fmt.Errorf("%w: no baby profile yet — create one before reading the immunization schedule", ErrNotFound)
		}
		return StatusResult{}, err
	}

	resolved, err := s.resolveScheduleID(ctx, scheduleID, pack)
	if err != nil {
		return StatusResult{}, err
	}
	scheduleID = resolved

	var sched immunization.ScheduleInfo
	var (
		effectiveFrom sql.NullString
		notes         sql.NullString
		sourceID      string
		sourceTitle   string
		sourceURL     sql.NullString
	)
	q := `SELECT v.id, v.label, v.effective_from, v.notes, src.id, src.title, src.url
		FROM ref_schedule_version v JOIN ref_source src ON src.id = v.source_id`
	var row *sql.Row
	if strings.TrimSpace(scheduleID) == "" {
		row = s.db.QueryRowContext(ctx, q+` WHERE v.is_default = 1 ORDER BY v.id LIMIT 1`)
	} else {
		row = s.db.QueryRowContext(ctx, q+` WHERE v.id = ?`, strings.TrimSpace(scheduleID))
	}
	err = row.Scan(&sched.ID, &sched.Label, &effectiveFrom, &notes, &sourceID, &sourceTitle, &sourceURL)
	if errors.Is(err, sql.ErrNoRows) {
		if strings.TrimSpace(scheduleID) == "" {
			return StatusResult{}, fmt.Errorf("%w: no default immunization schedule is seeded", ErrNotFound)
		}
		return StatusResult{}, fmt.Errorf("%w: immunization schedule %q not found", ErrNotFound, scheduleID)
	}
	if err != nil {
		return StatusResult{}, err
	}
	sched.EffectiveFrom = effectiveFrom.String
	sched.Notes = strPtr(notes)
	sched.Source = immunization.SourceInfo{ID: sourceID, Title: sourceTitle, URL: sourceURL.String}

	doses, err := s.loadScheduleDoses(ctx, sched.ID)
	if err != nil {
		return StatusResult{}, err
	}
	rules, err := s.loadCatchUpRules(ctx, sched.ID)
	if err != nil {
		return StatusResult{}, err
	}
	given, err := s.loadGivenImmunizations(ctx)
	if err != nil {
		return StatusResult{}, err
	}

	res := immunization.Compute(immunization.Input{
		BirthAt:  baby.BirthAt,
		Location: s.loc,
		AsOf:     asOf,
		Schedule: sched,
		Doses:    doses,
		Rules:    rules,
		Given:    given,
	})
	res.GeneratedAt = s.now().In(s.loc)
	return res, nil
}

func (s *Store) loadScheduleDoses(ctx context.Context, scheduleID string) ([]immunization.Dose, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, vaccine_code, dose_no, age_min_days, age_min_months, age_max_days, age_max_months,
			age_label, programme, optional, route, dose_text, source_ref, notes, applicable_if
		 FROM ref_vaccine_dose WHERE schedule_id = ? ORDER BY vaccine_code, dose_no`, scheduleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []immunization.Dose
	for rows.Next() {
		var (
			d                                      immunization.Dose
			minDays, minMonths, maxDays, maxMonths sql.NullInt64
			programme, optional                    int
			route, doseText, sourceRef             sql.NullString
			notes                                  sql.NullString
			applicableIf                           string
		)
		if err := rows.Scan(&d.ID, &d.VaccineCode, &d.DoseNo, &minDays, &minMonths, &maxDays, &maxMonths,
			&d.AgeLabel, &programme, &optional, &route, &doseText, &sourceRef, &notes, &applicableIf); err != nil {
			return nil, err
		}
		d.AgeMinDays = intPtr(minDays)
		d.AgeMinMonths = intPtr(minMonths)
		d.AgeMaxDays = intPtr(maxDays)
		d.AgeMaxMonths = intPtr(maxMonths)
		d.Programme = programme != 0
		d.Optional = optional != 0
		d.Route = route.String
		d.DoseText = doseText.String
		d.SourceRef = sourceRef.String
		d.Notes = strPtr(notes)
		d.ApplicableIf = applicability.Parse(applicableIf)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) loadCatchUpRules(ctx context.Context, scheduleID string) ([]immunization.CatchUpRule, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT vaccine_code, min_interval_days, max_age_days, max_age_months, max_doses,
			source_ref, notes
		 FROM ref_catchup_rule WHERE schedule_id = ? ORDER BY vaccine_code, id`, scheduleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []immunization.CatchUpRule
	for rows.Next() {
		var (
			r                                     immunization.CatchUpRule
			minInterval, maxDays, maxMonths, maxD sql.NullInt64
			sourceRef                             string
			notes                                 sql.NullString
		)
		if err := rows.Scan(&r.VaccineCode, &minInterval, &maxDays, &maxMonths, &maxD, &sourceRef, &notes); err != nil {
			return nil, err
		}
		r.MinIntervalDays = intPtr(minInterval)
		r.MaxAgeDays = intPtr(maxDays)
		r.MaxAgeMonths = intPtr(maxMonths)
		r.MaxDoses = intPtr(maxD)
		r.SourceRef = sourceRef
		r.Notes = strPtr(notes)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) loadGivenImmunizations(ctx context.Context) ([]immunization.Given, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT e.id, e.occurred_at, i.vaccine_code, i.dose_no, i.facility, i.batch_no
		 FROM events e JOIN immunization i ON i.event_id = e.id
		 WHERE e.kind = 'immunization' AND e.status = 'active'
		 ORDER BY e.occurred_at, e.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []immunization.Given
	for rows.Next() {
		var (
			g        immunization.Given
			occurred string
			facility sql.NullString
			batchNo  sql.NullString
		)
		if err := rows.Scan(&g.EventID, &occurred, &g.VaccineCode, &g.DoseNo, &facility, &batchNo); err != nil {
			return nil, err
		}
		t, err := parseTime(occurred)
		if err != nil {
			return nil, err
		}
		g.OccurredAt = t.In(s.loc)
		g.Facility = strPtr(facility)
		g.BatchNo = strPtr(batchNo)
		out = append(out, g)
	}
	return out, rows.Err()
}
