package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/domain"
)

// Correction is a full-record amendment. Supplying the kind-specific payload
// replaces that section wholesale — clearer than field-level patches for a model
// to author, and it always writes before/after snapshots.
type Correction struct {
	Void         bool
	OccurredAt   *time.Time
	Feeding      *domain.FeedingInput
	Diaper       *domain.DiaperInput
	Measurement  *domain.MeasurementInput
	Immunization *domain.ImmunizationInput
	Milestone    *domain.MilestoneInput
	Checkup      *domain.CheckupInput
	Note         *string
	Reason       string
}

// CorrectEvent amends an event, preserving history. The previous state and the
// new state are both stored in event_revisions, plus an audit_log row.
func (s *Store) CorrectEvent(ctx context.Context, opt RecordOptions, eventID string, c Correction) (RecordResult, error) {
	eventID = strings.TrimSpace(eventID)
	if eventID == "" {
		return RecordResult{}, &domain.ValidationError{Field: "event_id", Code: "required", Message: "event_id is required"}
	}
	reason := strings.TrimSpace(c.Reason)
	if reason == "" {
		return RecordResult{}, &domain.ValidationError{Field: "reason", Code: "required",
			Message: "reason is required: corrections must be explainable in the audit history"}
	}
	if len(reason) > 400 {
		return RecordResult{}, &domain.ValidationError{Field: "reason", Code: "too_long", Message: "reason must be <= 400 characters"}
	}

	cur, err := s.GetEvent(ctx, eventID)
	if err != nil {
		return RecordResult{}, err
	}

	// Idempotent corrections: the same WhatsApp message must not amend twice.
	if mid := strings.TrimSpace(opt.Actor.MessageID); mid != "" {
		var n int
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM event_revisions WHERE event_id = ? AND source_message_id = ?`,
			eventID, mid).Scan(&n); err != nil {
			return RecordResult{}, err
		}
		if n > 0 {
			return RecordResult{Event: cur, Duplicate: true}, nil
		}
	}

	now := s.now()
	next := cur
	next.Revision = cur.Revision + 1

	if c.Void {
		if c.Feeding != nil || c.Diaper != nil || c.Measurement != nil || c.Immunization != nil ||
			c.Milestone != nil || c.Checkup != nil || c.OccurredAt != nil {
			return RecordResult{}, &domain.ValidationError{Field: "void", Code: "conflict",
				Message: "void cannot be combined with field changes; send a void correction on its own"}
		}
		next.Status = "void"
	} else {
		if c.OccurredAt != nil {
			if err := s.validateOccurredAt(*c.OccurredAt); err != nil {
				return RecordResult{}, &domain.ValidationError{Field: "occurred_at", Code: "out_of_range", Message: err.Error()}
			}
			baby, err := s.GetBaby(ctx)
			if err != nil {
				return RecordResult{}, err
			}
			if c.OccurredAt.Before(baby.BirthAt) {
				return RecordResult{}, &domain.ValidationError{Field: "occurred_at", Code: "out_of_range",
					Message: fmt.Sprintf("occurred_at %s is before the birth time %s",
						c.OccurredAt.In(s.loc).Format(time.RFC3339), baby.BirthAt.In(s.loc).Format(time.RFC3339))}
			}
			next.OccurredAt = c.OccurredAt.In(s.loc)
		}
		switch domain.Kind(cur.Kind) {
		case domain.KindFeeding:
			if c.Diaper != nil || c.Measurement != nil || c.Immunization != nil || c.Milestone != nil || c.Checkup != nil {
				return RecordResult{}, &domain.ValidationError{Field: "diaper", Code: "kind_mismatch",
					Message: "this event is a feeding record; send a feeding payload"}
			}
			in := feedingInputFromEvent(cur)
			if c.Feeding != nil {
				in = domain.NormalizeFeeding(*c.Feeding)
			}
			if err := domain.ValidateFeeding(in); err != nil {
				return RecordResult{}, err
			}
			next.Feeding = feedingFromInput(in)
		case domain.KindDiaper:
			if c.Feeding != nil || c.Measurement != nil || c.Immunization != nil || c.Milestone != nil || c.Checkup != nil {
				return RecordResult{}, &domain.ValidationError{Field: "feeding", Code: "kind_mismatch",
					Message: "this event is a diaper record; send a diaper payload"}
			}
			cls := cur.Diaper.Classification
			if c.Diaper != nil {
				if err := domain.ValidateDiaper(*c.Diaper); err != nil {
					return RecordResult{}, err
				}
				cls = string(c.Diaper.Classification)
			}
			next.Diaper = &Diaper{Classification: cls}
		case domain.KindMeasurement:
			if c.Feeding != nil || c.Diaper != nil || c.Immunization != nil || c.Milestone != nil || c.Checkup != nil {
				return RecordResult{}, &domain.ValidationError{Field: "measurement", Code: "kind_mismatch",
					Message: "this event is a measurement record; send a measurement payload"}
			}
			in := measurementInputFromEvent(cur)
			if c.Measurement != nil {
				in = *c.Measurement
			}
			if err := domain.ValidateMeasurement(in); err != nil {
				return RecordResult{}, err
			}
			next.Measurement = measurementFromInput(in)
		case domain.KindImmunization:
			if c.Feeding != nil || c.Diaper != nil || c.Measurement != nil || c.Milestone != nil || c.Checkup != nil {
				return RecordResult{}, &domain.ValidationError{Field: "immunization", Code: "kind_mismatch",
					Message: "this event is an immunization record; send an immunization payload"}
			}
			in := immunizationInputFromEvent(cur)
			if c.Immunization != nil {
				in = domain.NormalizeImmunization(*c.Immunization)
			}
			if err := domain.ValidateImmunization(in); err != nil {
				return RecordResult{}, err
			}
			next.Immunization = immunizationFromInput(in)
		case domain.KindMilestone:
			if c.Feeding != nil || c.Diaper != nil || c.Measurement != nil || c.Immunization != nil || c.Checkup != nil {
				return RecordResult{}, &domain.ValidationError{Field: "milestone", Code: "kind_mismatch",
					Message: "this event is a milestone record; send a milestone payload"}
			}
			in := s.milestoneInputFromEvent(cur)
			if c.Milestone != nil {
				in = domain.NormalizeMilestone(*c.Milestone)
			}
			if err := domain.ValidateMilestone(in); err != nil {
				return RecordResult{}, err
			}
			var ref int
			if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ref_milestone WHERE code = ?`, in.MilestoneCode).Scan(&ref); err != nil {
				return RecordResult{}, err
			}
			if ref == 0 {
				return RecordResult{}, &domain.ValidationError{Field: "milestone_code", Code: "not_found",
					Message: fmt.Sprintf("unknown milestone_code %q; read the available codes from get_milestone_status", in.MilestoneCode)}
			}
			if cur.Milestone == nil || in.MilestoneCode != cur.Milestone.MilestoneCode {
				var existingID string
				err := s.db.QueryRowContext(ctx,
					`SELECT e.id FROM events e JOIN milestone m ON m.event_id = e.id
					 WHERE m.milestone_code = ? AND e.status = 'active' AND e.id <> ?
					 ORDER BY e.occurred_at, e.id LIMIT 1`,
					in.MilestoneCode, eventID).Scan(&existingID)
				if err == nil {
					return RecordResult{}, fmt.Errorf("%w: milestone %s is already recorded for this child (event %s); void or change one of the records instead",
						ErrConflict, in.MilestoneCode, existingID)
				}
				if !errors.Is(err, sql.ErrNoRows) {
					return RecordResult{}, err
				}
			}
			baby, err := s.GetBaby(ctx)
			if err != nil {
				return RecordResult{}, err
			}
			if err := s.validateAchievedAt(in.AchievedAt, baby, now); err != nil {
				return RecordResult{}, err
			}
			next.Milestone = milestoneFromInput(in)
		case domain.KindCheckup:
			if c.Feeding != nil || c.Diaper != nil || c.Measurement != nil || c.Immunization != nil || c.Milestone != nil {
				return RecordResult{}, &domain.ValidationError{Field: "checkup", Code: "kind_mismatch",
					Message: "this event is a checkup record; send a checkup payload"}
			}
			in := checkupInputFromEvent(cur)
			if c.Checkup != nil {
				in = domain.NormalizeCheckup(*c.Checkup)
			}
			if err := domain.ValidateCheckup(in); err != nil {
				return RecordResult{}, err
			}
			var ref int
			if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ref_checkup WHERE code = ?`, in.CheckupCode).Scan(&ref); err != nil {
				return RecordResult{}, err
			}
			if ref == 0 {
				return RecordResult{}, &domain.ValidationError{Field: "checkup_code", Code: "not_found",
					Message: "unknown checkup_code " + in.CheckupCode}
			}
			if cur.Checkup == nil || in.CheckupCode != cur.Checkup.CheckupCode {
				var existingID string
				err := s.db.QueryRowContext(ctx,
					`SELECT e.id FROM events e JOIN checkup c ON c.event_id = e.id
					 WHERE c.checkup_code = ? AND e.status = 'active' AND e.id <> ?
					 ORDER BY e.occurred_at, e.id LIMIT 1`,
					in.CheckupCode, eventID).Scan(&existingID)
				if err == nil {
					return RecordResult{}, fmt.Errorf("%w: checkup %s is already recorded for this child (event %s); void or change one of the records instead",
						ErrConflict, in.CheckupCode, existingID)
				}
				if !errors.Is(err, sql.ErrNoRows) {
					return RecordResult{}, err
				}
			}
			next.Checkup = checkupFromInput(in)
		}
		if c.Note != nil {
			next.Note = c.Note
		}
	}

	// The schedule link is derived, not stored by the caller: recompute it when
	// an immunization correction changes the vaccine or dose.
	var immSchedID *string
	var immOffSchedule bool
	if !c.Void && domain.Kind(cur.Kind) == domain.KindImmunization && next.Immunization != nil {
		id, off, err := s.resolveImmunizationSchedule(ctx, next.Immunization.VaccineCode, next.Immunization.DoseNo)
		if err != nil {
			return RecordResult{}, err
		}
		immSchedID, immOffSchedule = id, off
		next.Immunization.ScheduleID = id
		next.Immunization.OffSchedule = off
	}

	beforeJSON := cur.EventJSON()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RecordResult{}, err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx,
		`UPDATE events SET occurred_at = ?, status = ?, revision = ?, note = ?, updated_at = ? WHERE id = ?`,
		formatTime(next.OccurredAt), next.Status, next.Revision, nullStr(next.Note), formatTime(now), eventID); err != nil {
		return RecordResult{}, fmt.Errorf("update event: %w", err)
	}

	if !c.Void {
		switch domain.Kind(cur.Kind) {
		case domain.KindFeeding:
			f := next.Feeding
			if _, err := tx.ExecContext(ctx,
				`UPDATE feeding SET mode = ?, breast_side = ?, breast_duration_min = ?, transfer_status = ?,
					latch_observed = ?, swallow_observed = ?, observations = ? WHERE event_id = ?`,
				f.Mode, nullable(f.BreastSide), nullable(f.DurationMin), f.TransferStatus,
				boolToInt(f.LatchObserved), boolToInt(f.SwallowObserved), nullable(f.Observations), eventID); err != nil {
				return RecordResult{}, fmt.Errorf("update feeding: %w", err)
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM feeding_amount WHERE event_id = ?`, eventID); err != nil {
				return RecordResult{}, err
			}
			for _, a := range f.Amounts {
				if _, err := tx.ExecContext(ctx,
					`INSERT INTO feeding_amount (id, event_id, kind, amount_ml, notes) VALUES (?,?,?,?,?)`,
					newID(), eventID, a.Kind, nullable(a.AmountML), nullable(a.Notes)); err != nil {
					return RecordResult{}, fmt.Errorf("rewrite feeding amount: %w", err)
				}
			}
		case domain.KindDiaper:
			if _, err := tx.ExecContext(ctx,
				`UPDATE diaper SET classification = ? WHERE event_id = ?`,
				next.Diaper.Classification, eventID); err != nil {
				return RecordResult{}, fmt.Errorf("update diaper: %w", err)
			}
		case domain.KindMeasurement:
			m := next.Measurement
			if _, err := tx.ExecContext(ctx,
				`UPDATE measurement SET weight_g = ?, length_mm = ?, head_circumference_mm = ? WHERE event_id = ?`,
				nullable(m.WeightG), nullable(m.LengthMM), nullable(m.HeadCircumferenceMM), eventID); err != nil {
				return RecordResult{}, fmt.Errorf("update measurement: %w", err)
			}
		case domain.KindImmunization:
			im := next.Immunization
			if _, err := tx.ExecContext(ctx,
				`UPDATE immunization SET vaccine_code = ?, dose_no = ?, schedule_id = ?, off_schedule = ?,
					facility = ?, batch_no = ?, route = ?, site = ?, provider = ? WHERE event_id = ?`,
				im.VaccineCode, im.DoseNo, nullable(immSchedID), boolInt(immOffSchedule),
				nullable(im.Facility), nullable(im.BatchNo), nullable(im.Route), nullable(im.Site),
				nullable(im.Provider), eventID); err != nil {
				return RecordResult{}, fmt.Errorf("update immunization: %w", err)
			}
		case domain.KindMilestone:
			mi := next.Milestone
			var achieved *string
			if mi.AchievedAt != nil && *mi.AchievedAt != "" {
				achieved = mi.AchievedAt
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE milestone SET milestone_code = ?, observed_by = ?, achieved_at = ?, note = ? WHERE event_id = ?`,
				mi.MilestoneCode, mi.ObservedBy, nullable(achieved), nullable(next.Note), eventID); err != nil {
				return RecordResult{}, fmt.Errorf("update milestone: %w", err)
			}
		case domain.KindCheckup:
			ch := next.Checkup
			if _, err := tx.ExecContext(ctx,
				`UPDATE checkup SET checkup_code = ?, facility = ?, note = ? WHERE event_id = ?`,
				ch.CheckupCode, nullable(ch.Facility), nullable(next.Note), eventID); err != nil {
				return RecordResult{}, fmt.Errorf("update checkup: %w", err)
			}
		}
	}

	afterJSON := next.EventJSON()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO event_revisions (id, event_id, revision, changed_at, changed_by, reason,
			source_message_id, before_json, after_json) VALUES (?,?,?,?,?,?,?,?,?)`,
		newID(), eventID, next.Revision, formatTime(now), opt.Actor.Parent.ID, reason,
		nullEmpty(opt.Actor.MessageID), beforeJSON, afterJSON); err != nil {
		return RecordResult{}, fmt.Errorf("insert revision: %w", err)
	}

	if err := insertAudit(ctx, tx, now, "correct_event", "event", eventID, &opt.Actor, map[string]any{
		"reason":     reason,
		"void":       c.Void,
		"revision":   next.Revision,
		"event_kind": cur.Kind,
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

func nullable(v any) any {
	switch x := v.(type) {
	case *string:
		if x == nil {
			return nil
		}
		return *x
	case *int:
		if x == nil {
			return nil
		}
		return *x
	case *float64:
		if x == nil {
			return nil
		}
		return *x
	default:
		return nil
	}
}

func nullEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func measurementInputFromEvent(ev Event) domain.MeasurementInput {
	in := domain.MeasurementInput{}
	if ev.Measurement != nil {
		in.WeightG = ev.Measurement.WeightG
		in.LengthMM = ev.Measurement.LengthMM
		in.HeadCircumferenceMM = ev.Measurement.HeadCircumferenceMM
	}
	if ev.Note != nil {
		in.Note = *ev.Note
	}
	return in
}

func measurementFromInput(in domain.MeasurementInput) *Measurement {
	return &Measurement{
		WeightG:             in.WeightG,
		LengthMM:            in.LengthMM,
		HeadCircumferenceMM: in.HeadCircumferenceMM,
	}
}

func immunizationInputFromEvent(ev Event) domain.ImmunizationInput {
	in := domain.ImmunizationInput{}
	if ev.Immunization != nil {
		im := ev.Immunization
		in.VaccineCode = im.VaccineCode
		in.DoseNo = im.DoseNo
		in.Facility = derefStringPtr(im.Facility)
		in.BatchNo = derefStringPtr(im.BatchNo)
		in.Route = derefStringPtr(im.Route)
		in.Site = derefStringPtr(im.Site)
		in.Provider = derefStringPtr(im.Provider)
	}
	if ev.Note != nil {
		in.Note = *ev.Note
	}
	return in
}

func immunizationFromInput(in domain.ImmunizationInput) *Immunization {
	return &Immunization{
		VaccineCode: in.VaccineCode,
		DoseNo:      in.DoseNo,
		Facility:    strPtrOrNil(in.Facility),
		BatchNo:     strPtrOrNil(in.BatchNo),
		Route:       strPtrOrNil(in.Route),
		Site:        strPtrOrNil(in.Site),
		Provider:    strPtrOrNil(in.Provider),
	}
}

func (s *Store) milestoneInputFromEvent(ev Event) domain.MilestoneInput {
	in := domain.MilestoneInput{}
	if ev.Milestone != nil {
		in.MilestoneCode = ev.Milestone.MilestoneCode
		in.ObservedBy = ev.Milestone.ObservedBy
		if ev.Milestone.AchievedAt != nil && *ev.Milestone.AchievedAt != "" {
			if t, err := time.ParseInLocation("2006-01-02", *ev.Milestone.AchievedAt, s.loc); err == nil {
				in.AchievedAt = &t
			}
		}
	}
	if ev.Note != nil {
		in.Note = *ev.Note
	}
	return in
}

func milestoneFromInput(in domain.MilestoneInput) *Milestone {
	m := &Milestone{MilestoneCode: in.MilestoneCode, ObservedBy: in.ObservedBy}
	if in.AchievedAt != nil {
		ds := in.AchievedAt.Format("2006-01-02")
		m.AchievedAt = &ds
	}
	return m
}

func checkupInputFromEvent(ev Event) domain.CheckupInput {
	in := domain.CheckupInput{}
	if ev.Checkup != nil {
		in.CheckupCode = ev.Checkup.CheckupCode
		in.Facility = derefStringPtr(ev.Checkup.Facility)
	}
	if ev.Note != nil {
		in.Note = *ev.Note
	}
	return in
}

func checkupFromInput(in domain.CheckupInput) *Checkup {
	return &Checkup{
		CheckupCode: in.CheckupCode,
		Facility:    strPtrOrNil(in.Facility),
	}
}

// validateAchievedAt keeps achieved_at on or after the local birth date and not
// in the future. A nil achieved_at means "noted today" and is always allowed.
func (s *Store) validateAchievedAt(at *time.Time, baby Baby, now time.Time) error {
	if at == nil {
		return nil
	}
	loc := s.loc
	b := baby.BirthAt.In(loc)
	birthDate := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, loc)
	n := now.In(loc)
	nowDate := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, loc)
	a := at.In(loc)
	aday := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, loc)
	if aday.Before(birthDate) {
		return &domain.ValidationError{Field: "achieved_at", Code: "out_of_range",
			Message: fmt.Sprintf("achieved_at %s is before the birth date %s", aday.Format("2006-01-02"), birthDate.Format("2006-01-02"))}
	}
	if aday.After(nowDate) {
		return &domain.ValidationError{Field: "achieved_at", Code: "out_of_range",
			Message: fmt.Sprintf("achieved_at %s is in the future (today is %s)", aday.Format("2006-01-02"), nowDate.Format("2006-01-02"))}
	}
	return nil
}

func derefStringPtr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func feedingInputFromEvent(ev Event) domain.FeedingInput {
	in := domain.FeedingInput{
		Mode:            domain.FeedingMode(ev.Feeding.Mode),
		TransferStatus:  domain.TransferStatus(ev.Feeding.TransferStatus),
		LatchObserved:   ev.Feeding.LatchObserved,
		SwallowObserved: ev.Feeding.SwallowObserved,
		DurationMin:     ev.Feeding.DurationMin,
	}
	if ev.Feeding.BreastSide != nil {
		side := domain.BreastSide(*ev.Feeding.BreastSide)
		in.BreastSide = &side
	}
	if ev.Feeding.Observations != nil {
		in.Observations = *ev.Feeding.Observations
	}
	for _, a := range ev.Feeding.Amounts {
		notes := ""
		if a.Notes != nil {
			notes = *a.Notes
		}
		in.Amounts = append(in.Amounts, domain.AmountInput{
			Kind: domain.AmountKind(a.Kind), AmountML: a.AmountML, Notes: notes,
		})
	}
	return in
}

func feedingFromInput(in domain.FeedingInput) *Feeding {
	f := &Feeding{
		Mode:            string(in.Mode),
		TransferStatus:  string(in.TransferStatus),
		LatchObserved:   in.LatchObserved,
		SwallowObserved: in.SwallowObserved,
		DurationMin:     in.DurationMin,
		Amounts:         []Amount{},
	}
	if in.BreastSide != nil {
		side := string(*in.BreastSide)
		f.BreastSide = &side
	}
	if in.Observations != "" {
		obs := in.Observations
		f.Observations = &obs
	}
	for _, a := range in.Amounts {
		var notes *string
		if a.Notes != "" {
			n := a.Notes
			notes = &n
		}
		f.Amounts = append(f.Amounts, Amount{Kind: string(a.Kind), AmountML: a.AmountML, Notes: notes})
	}
	return f
}

// ensure imports used by future revisions stay honest
var _ = sql.ErrNoRows
var _ = errors.Is
var _ time.Time
var _ = json.Marshal
