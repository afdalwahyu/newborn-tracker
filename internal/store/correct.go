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
		if c.Feeding != nil || c.Diaper != nil || c.Measurement != nil || c.Immunization != nil || c.OccurredAt != nil {
			return RecordResult{}, &domain.ValidationError{Field: "void", Code: "conflict",
				Message: "void cannot be combined with field changes; send a void correction on its own"}
		}
		next.Status = "void"
	} else {
		if c.OccurredAt != nil {
			if err := s.validateOccurredAt(*c.OccurredAt); err != nil {
				return RecordResult{}, &domain.ValidationError{Field: "occurred_at", Code: "out_of_range", Message: err.Error()}
			}
			next.OccurredAt = c.OccurredAt.In(s.loc)
		}
		switch domain.Kind(cur.Kind) {
		case domain.KindFeeding:
			if c.Diaper != nil || c.Measurement != nil || c.Immunization != nil {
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
			if c.Feeding != nil || c.Measurement != nil || c.Immunization != nil {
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
			if c.Feeding != nil || c.Diaper != nil || c.Immunization != nil {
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
			if c.Feeding != nil || c.Diaper != nil || c.Measurement != nil {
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
