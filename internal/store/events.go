package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/domain"
)

// RecordedBy identifies the parent who recorded (or last corrected) an event.
type RecordedBy struct {
	ParentID    string `json:"parent_id"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
}

// Amount is one supplementation line inside a feeding event.
type Amount struct {
	Kind     string   `json:"kind"`
	AmountML *float64 `json:"amount_ml"`
	Notes    *string  `json:"notes,omitempty"`
}

// Feeding is the feeding-specific projection of an event.
type Feeding struct {
	Mode            string   `json:"mode"`
	BreastSide      *string  `json:"breast_side"`
	DurationMin     *int     `json:"duration_min"`
	TransferStatus  string   `json:"transfer_status"`
	LatchObserved   *bool    `json:"latch_observed"`
	SwallowObserved *bool    `json:"swallow_observed"`
	Observations    *string  `json:"observations,omitempty"`
	Amounts         []Amount `json:"amounts"`
}

// Diaper is the diaper-specific projection of an event.
type Diaper struct {
	Classification string `json:"classification"`
}

// Measurement is the growth projection of an event: one visit or home weighing.
// A nil field means it was not measured then — never zero, never carried over.
type Measurement struct {
	WeightG             *int `json:"weight_g"`
	LengthMM            *int `json:"length_mm"`
	HeadCircumferenceMM *int `json:"head_circumference_mm"`
}

// Event is a stored tracker event with its kind-specific detail.
type Event struct {
	EventID      string        `json:"event_id"`
	Kind         string        `json:"kind"`
	OccurredAt   time.Time     `json:"occurred_at"`
	RecordedAt   time.Time     `json:"recorded_at"`
	RecordedBy   RecordedBy    `json:"recorded_by"`
	Status       string        `json:"status"`
	Revision     int           `json:"revision"`
	Note         *string       `json:"note,omitempty"`
	Feeding      *Feeding      `json:"feeding,omitempty"`
	Diaper       *Diaper       `json:"diaper,omitempty"`
	Measurement  *Measurement  `json:"measurement,omitempty"`
	Immunization *Immunization `json:"immunization,omitempty"`
	Milestone    *Milestone    `json:"milestone,omitempty"`
	Checkup      *Checkup      `json:"checkup,omitempty"`
}

// RecordResult is returned by the record/correct operations.
type RecordResult struct {
	Event     Event `json:"event"`
	Duplicate bool  `json:"duplicate"`
}

// RecordOptions carries the trusted context of a single tool call.
type RecordOptions struct {
	Actor      Actor
	OccurredAt time.Time
	// OccurredAtExplicit is true only when the caller supplied the event time.
	// It decides whether the time joins the idempotency key (see idempotencyKey).
	OccurredAtExplicit bool
	Now                time.Time
}

// idempotencyKey derives the uniqueness key for one event from three things: the
// trusted WhatsApp message id, the kind, and a fingerprint of the clinical content.
//
// Why the content is in the key: one chat message often reports several events
// ("BAB jam 00.30, terus BAK jam 03.10"). Keying on (kind, message id) alone made
// the second event come back as duplicate:true, which loses data or forces a
// caller to mint its own message ids (i.e. to forge identity). Including the
// content means:
//
//   - a retried or double-delivered call with identical content returns the
//     original event (duplicate:true) — the protection this key exists for;
//   - distinct events reported in one message each get their own row;
//   - two byte-identical events (same kind, same time, same observations) in one
//     message still collapse to one, which is the only reading that is not a guess.
//
// occurredAt is nil when the parent did not state a time ("baru ganti popok"):
// the event is stamped with the server clock, and that clock must NOT enter the
// key, or every retry a few seconds later would look like a new event.
//
// Local mode (no trusted message id) has no message to key on. With an explicit
// time the content key still gives retry protection ("local:<hash>"); without
// one there is nothing stable to key on, so the key is random as before.
func idempotencyKey(kind domain.Kind, messageID string, occurredAt *time.Time, fingerprint string) string {
	messageID = strings.TrimSpace(messageID)
	local := messageID == ""
	if local && occurredAt == nil {
		return "nomsg:" + newID()
	}
	parts := []string{string(kind)}
	if local {
		parts = append(parts, "local")
	} else {
		parts = append(parts, messageID)
	}
	if occurredAt != nil {
		parts = append(parts, formatTime(*occurredAt))
	}
	parts = append(parts, fingerprint)
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	if local {
		return "local:" + hex.EncodeToString(sum[:])
	}
	return hex.EncodeToString(sum[:])
}

// feedingFingerprint renders the clinical content of a feed deterministically.
// Notes are part of the content: two events in one message that differ only by
// their note are different events, while a byte-identical retry still dedupes.
// Amount order is normalised so the caller's array order cannot change the key.
func feedingFingerprint(in domain.FeedingInput) string {
	var b strings.Builder
	b.WriteString("mode=")
	b.WriteString(string(in.Mode))
	if in.BreastSide != nil {
		b.WriteString(";side=")
		b.WriteString(string(*in.BreastSide))
	}
	if in.DurationMin != nil {
		fmt.Fprintf(&b, ";dur=%d", *in.DurationMin)
	}
	b.WriteString(";transfer=")
	b.WriteString(string(in.TransferStatus))
	if in.LatchObserved != nil {
		fmt.Fprintf(&b, ";latch=%t", *in.LatchObserved)
	}
	if in.SwallowObserved != nil {
		fmt.Fprintf(&b, ";swallow=%t", *in.SwallowObserved)
	}
	if note := strings.TrimSpace(in.Note); note != "" {
		b.WriteString(";note=")
		b.WriteString(note)
	}
	amounts := append([]domain.AmountInput(nil), in.Amounts...)
	sort.Slice(amounts, func(i, j int) bool { return amounts[i].Kind < amounts[j].Kind })
	for _, a := range amounts {
		if a.AmountML == nil {
			fmt.Fprintf(&b, ";%s=unknown", a.Kind)
		} else {
			fmt.Fprintf(&b, ";%s=%.1f", a.Kind, *a.AmountML)
		}
	}
	return b.String()
}

// RecordFeeding stores a feeding event.
func (s *Store) RecordFeeding(ctx context.Context, opt RecordOptions, in domain.FeedingInput) (RecordResult, error) {
	in = domain.NormalizeFeeding(in)
	if err := domain.ValidateFeeding(in); err != nil {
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
	key := idempotencyKey(domain.KindFeeding, opt.Actor.MessageID, occurredForKey, feedingFingerprint(in))
	if existing, ok, err := s.eventByIdempotencyKey(ctx, key); err != nil {
		return RecordResult{}, err
	} else if ok {
		return RecordResult{Event: existing, Duplicate: true}, nil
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
		eventID, baby.ID, string(domain.KindFeeding), formatTime(opt.OccurredAt), formatTime(now),
		opt.Actor.Parent.ID, opt.Actor.ChatID, opt.Actor.ChatType, opt.Actor.MessageID, key,
		nullStr(&in.Note), formatTime(now), formatTime(now)); err != nil {
		if isUniqueViolation(err) {
			// A concurrent duplicate: return the winner instead of failing. The
			// transaction must be released first — the pool is a single connection,
			// so querying through s.db while this tx holds it would deadlock.
			_ = tx.Rollback()
			if existing, ok, e := s.eventByIdempotencyKey(ctx, key); e == nil && ok {
				return RecordResult{Event: existing, Duplicate: true}, nil
			}
		}
		return RecordResult{}, fmt.Errorf("insert event: %w", err)
	}

	var side any
	if in.BreastSide != nil {
		side = string(*in.BreastSide)
	}
	var observations any
	if in.Observations != "" {
		observations = in.Observations
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO feeding (event_id, mode, breast_side, breast_duration_min, transfer_status,
			latch_observed, swallow_observed, observations) VALUES (?,?,?,?,?,?,?,?)`,
		eventID, string(in.Mode), side, nullInt(in.DurationMin), string(in.TransferStatus),
		boolToInt(in.LatchObserved), boolToInt(in.SwallowObserved), observations); err != nil {
		return RecordResult{}, fmt.Errorf("insert feeding: %w", err)
	}
	for _, a := range in.Amounts {
		var amount any
		if a.AmountML != nil {
			amount = *a.AmountML
		}
		var notes any
		if a.Notes != "" {
			notes = a.Notes
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO feeding_amount (id, event_id, kind, amount_ml, notes) VALUES (?,?,?,?,?)`,
			newID(), eventID, string(a.Kind), amount, notes); err != nil {
			return RecordResult{}, fmt.Errorf("insert feeding amount: %w", err)
		}
	}

	if err := insertAudit(ctx, tx, now, "record_feeding", "event", eventID, &opt.Actor, map[string]any{
		"occurred_at":     formatTime(opt.OccurredAt),
		"mode":            string(in.Mode),
		"transfer_status": string(in.TransferStatus),
		"amount_kinds":    stringSliceOfKinds(in.Amounts),
		"event_kind":      "feeding",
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

// RecordDiaper stores a diaper event.
func (s *Store) RecordDiaper(ctx context.Context, opt RecordOptions, in domain.DiaperInput) (RecordResult, error) {
	in.Note = strings.TrimSpace(in.Note)
	if err := domain.ValidateDiaper(in); err != nil {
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
	key := idempotencyKey(domain.KindDiaper, opt.Actor.MessageID, occurredForKey,
		"classification="+string(in.Classification)+";note="+in.Note)
	if existing, ok, err := s.eventByIdempotencyKey(ctx, key); err != nil {
		return RecordResult{}, err
	} else if ok {
		return RecordResult{Event: existing, Duplicate: true}, nil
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
		eventID, baby.ID, string(domain.KindDiaper), formatTime(opt.OccurredAt), formatTime(now),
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
		`INSERT INTO diaper (event_id, classification) VALUES (?,?)`,
		eventID, string(in.Classification)); err != nil {
		return RecordResult{}, fmt.Errorf("insert diaper: %w", err)
	}
	if err := insertAudit(ctx, tx, now, "record_diaper", "event", eventID, &opt.Actor, map[string]any{
		"occurred_at":    formatTime(opt.OccurredAt),
		"classification": string(in.Classification),
		"event_kind":     "diaper",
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

// measurementFingerprint renders the clinical content of a measurement
// deterministically so a retried call dedupes but a corrected one does not.
func measurementFingerprint(in domain.MeasurementInput) string {
	var b strings.Builder
	if in.WeightG != nil {
		fmt.Fprintf(&b, "weight_g=%d;", *in.WeightG)
	}
	if in.LengthMM != nil {
		fmt.Fprintf(&b, "length_mm=%d;", *in.LengthMM)
	}
	if in.HeadCircumferenceMM != nil {
		fmt.Fprintf(&b, "head_circumference_mm=%d;", *in.HeadCircumferenceMM)
	}
	if note := strings.TrimSpace(in.Note); note != "" {
		b.WriteString("note=")
		b.WriteString(note)
	}
	return b.String()
}

// RecordMeasurement stores one growth measurement event.
func (s *Store) RecordMeasurement(ctx context.Context, opt RecordOptions, in domain.MeasurementInput) (RecordResult, error) {
	in.Note = strings.TrimSpace(in.Note)
	if err := domain.ValidateMeasurement(in); err != nil {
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
	key := idempotencyKey(domain.KindMeasurement, opt.Actor.MessageID, occurredForKey, measurementFingerprint(in))
	if existing, ok, err := s.eventByIdempotencyKey(ctx, key); err != nil {
		return RecordResult{}, err
	} else if ok {
		return RecordResult{Event: existing, Duplicate: true}, nil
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
		eventID, baby.ID, string(domain.KindMeasurement), formatTime(opt.OccurredAt), formatTime(now),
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
		`INSERT INTO measurement (event_id, weight_g, length_mm, head_circumference_mm) VALUES (?,?,?,?)`,
		eventID, nullable(in.WeightG), nullable(in.LengthMM), nullable(in.HeadCircumferenceMM)); err != nil {
		return RecordResult{}, fmt.Errorf("insert measurement: %w", err)
	}
	if err := insertAudit(ctx, tx, now, "record_measurement", "event", eventID, &opt.Actor, map[string]any{
		"occurred_at": formatTime(opt.OccurredAt),
		"weight_g":    nullable(in.WeightG),
		"length_mm":   nullable(in.LengthMM),
		"head_mm":     nullable(in.HeadCircumferenceMM),
		"event_kind":  "measurement",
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

func stringSliceOfKinds(amounts []domain.AmountInput) []string {
	out := make([]string, 0, len(amounts))
	for _, a := range amounts {
		out = append(out, string(a.Kind))
	}
	return out
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint failed") || strings.Contains(msg, "constraint failed: unique")
}

func (s *Store) eventByIdempotencyKey(ctx context.Context, key string) (Event, bool, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM events WHERE idempotency_key = ?`, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, false, nil
	}
	if err != nil {
		return Event{}, false, err
	}
	ev, err := s.GetEvent(ctx, id)
	if err != nil {
		return Event{}, false, err
	}
	return ev, true, nil
}

// ---------------------------------------------------------------------------
// Loading
// ---------------------------------------------------------------------------

const eventColumns = `e.id, e.kind, e.occurred_at, e.recorded_at, e.status, e.revision, e.note,
	e.recorded_by, p.display_name, p.role, e.baby_id`

// GetEvent loads one event with detail.
func (s *Store) GetEvent(ctx context.Context, id string) (Event, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+eventColumns+` FROM events e JOIN parents p ON p.id = e.recorded_by WHERE e.id = ?`, id)
	ev, err := s.scanEvent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	if err != nil {
		return Event{}, err
	}
	if err := s.loadDetail(ctx, &ev); err != nil {
		return Event{}, err
	}
	return ev, nil
}

func (s *Store) scanEvent(sc interface{ Scan(...any) error }) (Event, error) {
	var (
		ev                 Event
		occurred, recorded string
		note               sql.NullString
		babyID             string
	)
	err := sc.Scan(&ev.EventID, &ev.Kind, &occurred, &recorded, &ev.Status, &ev.Revision, &note,
		&ev.RecordedBy.ParentID, &ev.RecordedBy.DisplayName, &ev.RecordedBy.Role, &babyID)
	if err != nil {
		return Event{}, err
	}
	if ev.OccurredAt, err = parseTime(occurred); err != nil {
		return Event{}, err
	}
	if ev.RecordedAt, err = parseTime(recorded); err != nil {
		return Event{}, err
	}
	ev.OccurredAt = ev.OccurredAt.In(s.loc)
	ev.RecordedAt = ev.RecordedAt.In(s.loc)
	ev.Note = strPtr(note)
	return ev, nil
}

func (s *Store) loadDetail(ctx context.Context, ev *Event) error {
	switch domain.Kind(ev.Kind) {
	case domain.KindFeeding:
		var (
			f                  Feeding
			side, observations sql.NullString
			duration           sql.NullInt64
			latch, swallow     sql.NullInt64
		)
		err := s.db.QueryRowContext(ctx,
			`SELECT mode, breast_side, breast_duration_min, transfer_status, latch_observed,
				swallow_observed, observations FROM feeding WHERE event_id = ?`, ev.EventID).
			Scan(&f.Mode, &side, &duration, &f.TransferStatus, &latch, &swallow, &observations)
		if err != nil {
			return fmt.Errorf("load feeding %s: %w", ev.EventID, err)
		}
		f.BreastSide = strPtr(side)
		f.DurationMin = intPtr(duration)
		f.LatchObserved = intToBool(latch)
		f.SwallowObserved = intToBool(swallow)
		f.Observations = strPtr(observations)
		f.Amounts = []Amount{}
		rows, err := s.db.QueryContext(ctx,
			`SELECT kind, amount_ml, notes FROM feeding_amount WHERE event_id = ? ORDER BY kind`, ev.EventID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var (
				a      Amount
				amount sql.NullFloat64
				notes  sql.NullString
			)
			if err := rows.Scan(&a.Kind, &amount, &notes); err != nil {
				rows.Close()
				return err
			}
			a.AmountML = floatPtr(amount)
			a.Notes = strPtr(notes)
			f.Amounts = append(f.Amounts, a)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		ev.Feeding = &f
	case domain.KindDiaper:
		var d Diaper
		err := s.db.QueryRowContext(ctx,
			`SELECT classification FROM diaper WHERE event_id = ?`, ev.EventID).Scan(&d.Classification)
		if err != nil {
			return fmt.Errorf("load diaper %s: %w", ev.EventID, err)
		}
		ev.Diaper = &d
	case domain.KindMeasurement:
		var (
			m                    Measurement
			weight, length, head sql.NullInt64
		)
		err := s.db.QueryRowContext(ctx,
			`SELECT weight_g, length_mm, head_circumference_mm FROM measurement WHERE event_id = ?`, ev.EventID).
			Scan(&weight, &length, &head)
		if err != nil {
			return fmt.Errorf("load measurement %s: %w", ev.EventID, err)
		}
		m.WeightG = intPtr(weight)
		m.LengthMM = intPtr(length)
		m.HeadCircumferenceMM = intPtr(head)
		ev.Measurement = &m
	case domain.KindImmunization:
		var (
			im                                   Immunization
			scheduleID                           sql.NullString
			offSchedule                          int
			facility, batchNo, route, site, prov sql.NullString
		)
		err := s.db.QueryRowContext(ctx,
			`SELECT vaccine_code, dose_no, schedule_id, off_schedule, facility, batch_no, route, site, provider
			 FROM immunization WHERE event_id = ?`, ev.EventID).
			Scan(&im.VaccineCode, &im.DoseNo, &scheduleID, &offSchedule, &facility, &batchNo, &route, &site, &prov)
		if err != nil {
			return fmt.Errorf("load immunization %s: %w", ev.EventID, err)
		}
		im.ScheduleID = strPtr(scheduleID)
		im.OffSchedule = offSchedule != 0
		im.Facility = strPtr(facility)
		im.BatchNo = strPtr(batchNo)
		im.Route = strPtr(route)
		im.Site = strPtr(site)
		im.Provider = strPtr(prov)
		ev.Immunization = &im
	case domain.KindMilestone:
		var (
			m              Milestone
			achieved, note sql.NullString
		)
		err := s.db.QueryRowContext(ctx,
			`SELECT milestone_code, observed_by, achieved_at, COALESCE(note, '') FROM milestone WHERE event_id = ?`, ev.EventID).
			Scan(&m.MilestoneCode, &m.ObservedBy, &achieved, &note)
		if err != nil {
			return fmt.Errorf("load milestone %s: %w", ev.EventID, err)
		}
		m.AchievedAt = strPtr(achieved)
		ev.Milestone = &m
	case domain.KindCheckup:
		var (
			c        Checkup
			facility sql.NullString
		)
		err := s.db.QueryRowContext(ctx,
			`SELECT checkup_code, facility FROM checkup WHERE event_id = ?`, ev.EventID).
			Scan(&c.CheckupCode, &facility)
		if err != nil {
			return fmt.Errorf("load checkup %s: %w", ev.EventID, err)
		}
		c.Facility = strPtr(facility)
		ev.Checkup = &c
	}
	return nil
}

// QueryFilter selects events for historical queries.
type QueryFilter struct {
	From        time.Time
	To          time.Time // exclusive
	Kind        string
	Limit       int
	Offset      int
	IncludeVoid bool
}

// QueryEvents returns events in chronological order. Limit -1 means "no limit"
// (used by DailySummary to aggregate the whole day); any other out-of-range
// limit falls back to 50.
func (s *Store) QueryEvents(ctx context.Context, f QueryFilter) ([]Event, int, error) {
	noLimit := f.Limit == -1
	if !noLimit && (f.Limit <= 0 || f.Limit > 200) {
		f.Limit = 50
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	where := []string{"e.occurred_at >= ?", "e.occurred_at < ?"}
	args := []any{formatTime(f.From), formatTime(f.To)}
	if f.Kind != "" {
		where = append(where, "e.kind = ?")
		args = append(args, f.Kind)
	}
	if !f.IncludeVoid {
		where = append(where, "e.status = 'active'")
	}
	clause := strings.Join(where, " AND ")

	var total int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM events e WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	q := `SELECT ` + eventColumns + ` FROM events e JOIN parents p ON p.id = e.recorded_by
		WHERE ` + clause + ` ORDER BY e.occurred_at, e.id LIMIT ? OFFSET ?`
	rows, err := s.db.QueryContext(ctx, q, append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var out []Event
	for rows.Next() {
		ev, err := s.scanEvent(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	// Close before loading detail: the pool holds a single connection, so a
	// nested query while this cursor is open would deadlock.
	rows.Close()
	for i := range out {
		if err := s.loadDetail(ctx, &out[i]); err != nil {
			return nil, 0, err
		}
	}
	return out, total, nil
}

// MeasurementRecord is one growth measurement with the time it belongs to.
type MeasurementRecord struct {
	EventID     string      `json:"event_id"`
	OccurredAt  time.Time   `json:"occurred_at"`
	Measurement Measurement `json:"measurement"`
}

// ListMeasurements returns every active measurement event in chronological
// order. Used by growth assessment and charts; it is not paginated because a
// growth series is small by nature.
func (s *Store) ListMeasurements(ctx context.Context) ([]MeasurementRecord, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT e.id, e.occurred_at, m.weight_g, m.length_mm, m.head_circumference_mm
		 FROM events e JOIN measurement m ON m.event_id = e.id
		 WHERE e.kind = 'measurement' AND e.status = 'active'
		 ORDER BY e.occurred_at, e.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MeasurementRecord
	for rows.Next() {
		var (
			rec               MeasurementRecord
			occurred          string
			weight, len, head sql.NullInt64
		)
		if err := rows.Scan(&rec.EventID, &occurred, &weight, &len, &head); err != nil {
			return nil, err
		}
		t, err := parseTime(occurred)
		if err != nil {
			return nil, err
		}
		rec.OccurredAt = t.In(s.loc)
		rec.Measurement = Measurement{
			WeightG:             intPtr(weight),
			LengthMM:            intPtr(len),
			HeadCircumferenceMM: intPtr(head),
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// EventJSON is used for audit snapshots.
func (e Event) EventJSON() string {
	b, err := json.Marshal(e)
	if err != nil {
		return "{}"
	}
	return string(b)
}
