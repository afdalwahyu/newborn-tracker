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

// Baby is the (single) newborn profile.
type Baby struct {
	ID                  string    `json:"baby_id"`
	Name                string    `json:"name"`
	BirthAt             time.Time `json:"birth_at"`
	BirthWeightG        *int      `json:"birth_weight_g"`
	BirthLengthMM       *int      `json:"birth_length_mm"`
	HeadCircumferenceMM *int      `json:"head_circumference_mm"`
	GestationalAgeDays  *int      `json:"gestational_age_days"`
	GestationalAge      *string   `json:"gestational_age"`
	DeliveryMode        *string   `json:"delivery_mode"`
	DeliveryNotes       *string   `json:"delivery_notes"`
	Sex                 *string   `json:"sex"`
	BloodType           *string   `json:"blood_type"`
	BirthPlace          *string   `json:"birth_place"`
	BirthHistory        *string   `json:"birth_history"`
	MedicalHistory      *string   `json:"medical_history"`
	FamilyHistory       *string   `json:"family_history"`
	Notes               *string   `json:"notes"`
	Revision            int       `json:"revision"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

const babyColumns = `id, name, birth_at, birth_weight_g, birth_length_mm, head_circumference_mm,
	gestational_age_days, delivery_mode, delivery_notes, revision, created_at, updated_at,
	sex, blood_type, birth_place, birth_history, medical_history, family_history, notes`

func scanBaby(sc interface{ Scan(...any) error }) (Baby, error) {
	var (
		b                             Baby
		birthAt, createdAt, updatedAt string
		weight, length, head, gestAge sql.NullInt64
		deliveryMode, deliveryNotes   sql.NullString
		sex, bloodType, birthPlace    sql.NullString
		birthHistory, medicalHistory  sql.NullString
		familyHistory, notes          sql.NullString
	)
	err := sc.Scan(&b.ID, &b.Name, &birthAt, &weight, &length, &head,
		&gestAge, &deliveryMode, &deliveryNotes, &b.Revision, &createdAt, &updatedAt,
		&sex, &bloodType, &birthPlace, &birthHistory, &medicalHistory, &familyHistory, &notes)
	if err != nil {
		return Baby{}, err
	}
	if b.BirthAt, err = parseTime(birthAt); err != nil {
		return Baby{}, fmt.Errorf("baby.birth_at: %w", err)
	}
	if b.CreatedAt, err = parseTime(createdAt); err != nil {
		return Baby{}, err
	}
	if b.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return Baby{}, err
	}
	b.BirthWeightG = intPtr(weight)
	b.BirthLengthMM = intPtr(length)
	b.HeadCircumferenceMM = intPtr(head)
	b.GestationalAgeDays = intPtr(gestAge)
	if b.GestationalAgeDays != nil {
		ga := FormatGestationalAge(*b.GestationalAgeDays)
		b.GestationalAge = &ga
	}
	b.DeliveryMode = strPtr(deliveryMode)
	b.DeliveryNotes = strPtr(deliveryNotes)
	b.Sex = strPtr(sex)
	b.BloodType = strPtr(bloodType)
	b.BirthPlace = strPtr(birthPlace)
	b.BirthHistory = strPtr(birthHistory)
	b.MedicalHistory = strPtr(medicalHistory)
	b.FamilyHistory = strPtr(familyHistory)
	b.Notes = strPtr(notes)
	return b, nil
}

// FormatGestationalAge renders 269 as "38w3d".
func FormatGestationalAge(days int) string {
	return fmt.Sprintf("%dw%dd", days/7, days%7)
}

// ParseGestationalAge accepts "38w3d", "38w", "38+3" and returns whole days.
func ParseGestationalAge(raw string) (int, error) {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if raw == "" {
		return 0, fmt.Errorf("empty gestational age")
	}
	switch {
	case strings.ContainsAny(raw, "+"):
		parts := strings.SplitN(raw, "+", 2)
		var w, d int
		if _, err := fmt.Sscanf(parts[0], "%d", &w); err != nil {
			return 0, fmt.Errorf("invalid gestational age %q", raw)
		}
		if parts[1] != "" {
			if _, err := fmt.Sscanf(parts[1], "%d", &d); err != nil {
				return 0, fmt.Errorf("invalid gestational age %q", raw)
			}
		}
		return w*7 + d, nil
	case strings.Contains(raw, "w"):
		parts := strings.SplitN(raw, "w", 2)
		var w, d int
		if _, err := fmt.Sscanf(parts[0], "%d", &w); err != nil {
			return 0, fmt.Errorf("invalid gestational age %q", raw)
		}
		rest := strings.TrimSuffix(strings.TrimSpace(parts[1]), "d")
		if rest != "" {
			if _, err := fmt.Sscanf(rest, "%d", &d); err != nil {
				return 0, fmt.Errorf("invalid gestational age %q", raw)
			}
		}
		return w*7 + d, nil
	default:
		var w int
		if _, err := fmt.Sscanf(raw, "%d", &w); err != nil {
			return 0, fmt.Errorf("invalid gestational age %q: use e.g. 38w3d", raw)
		}
		return w * 7, nil
	}
}

// GetBaby returns the profile, or ErrNotFound before it is created.
func (s *Store) GetBaby(ctx context.Context) (Baby, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+babyColumns+` FROM baby ORDER BY created_at LIMIT 1`)
	b, err := scanBaby(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Baby{}, ErrNotFound
	}
	return b, err
}

// CreateBaby inserts the single profile. A second baby is refused: both parents
// share exactly one record.
func (s *Store) CreateBaby(ctx context.Context, in domain.BabyInput, actor *Actor) (Baby, error) {
	if err := domain.ValidateBaby(in); err != nil {
		return Baby{}, err
	}
	if in.Name == nil || in.BirthAt == nil {
		return Baby{}, &domain.ValidationError{Field: "name", Code: "required", Message: "name and birth_at are required to create the profile"}
	}
	name := strings.TrimSpace(*in.Name)
	now := s.now()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Baby{}, err
	}
	defer tx.Rollback()

	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM baby`).Scan(&count); err != nil {
		return Baby{}, err
	}
	if count > 0 {
		return Baby{}, fmt.Errorf("%w: a baby profile already exists; use update instead of creating another", ErrConflict)
	}

	b := Baby{
		ID:                  newID(),
		Name:                name,
		BirthAt:             in.BirthAt.UTC(),
		BirthWeightG:        in.BirthWeightG,
		BirthLengthMM:       in.BirthLengthMM,
		HeadCircumferenceMM: in.HeadCircumferenceMM,
		GestationalAgeDays:  in.GestationalAgeDays,
		DeliveryNotes:       cleanStr(in.DeliveryNotes),
		Sex:                 cleanStr(sexString(in.Sex)),
		BloodType:           cleanStr(in.BloodType),
		BirthPlace:          cleanStr(in.BirthPlace),
		BirthHistory:        cleanStr(in.BirthHistory),
		MedicalHistory:      cleanStr(in.MedicalHistory),
		FamilyHistory:       cleanStr(in.FamilyHistory),
		Notes:               cleanStr(in.Notes),
		Revision:            1,
	}
	if in.DeliveryMode != nil {
		dm := string(*in.DeliveryMode)
		b.DeliveryMode = &dm
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO baby (`+babyColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		b.ID, b.Name, formatTime(b.BirthAt), nullInt(b.BirthWeightG), nullInt(b.BirthLengthMM),
		nullInt(b.HeadCircumferenceMM), b.GestationalAgeDays, nullStr(b.DeliveryMode),
		nullStr(b.DeliveryNotes), b.Revision, formatTime(now), formatTime(now),
		nullStr(b.Sex), nullStr(b.BloodType), nullStr(b.BirthPlace), nullStr(b.BirthHistory),
		nullStr(b.MedicalHistory), nullStr(b.FamilyHistory), nullStr(b.Notes)); err != nil {
		return Baby{}, fmt.Errorf("insert baby: %w", err)
	}

	after, _ := json.Marshal(b)
	if err := insertAudit(ctx, tx, s.now(), "create_baby", "baby", b.ID, actor, map[string]any{
		"after": string(after),
	}); err != nil {
		return Baby{}, err
	}
	if err := tx.Commit(); err != nil {
		return Baby{}, err
	}
	return s.GetBaby(ctx)
}

// UpdateBaby patches the profile. Only supplied fields change; the previous
// revision is written to the audit log.
func (s *Store) UpdateBaby(ctx context.Context, in domain.BabyInput, actor *Actor) (Baby, error) {
	if err := domain.ValidateBaby(in); err != nil {
		return Baby{}, err
	}
	cur, err := s.GetBaby(ctx)
	if err != nil {
		return Baby{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Baby{}, err
	}
	defer tx.Rollback()

	next := cur
	changed := []string{}
	if in.Name != nil {
		next.Name = strings.TrimSpace(*in.Name)
		changed = append(changed, "name")
	}
	if in.BirthAt != nil {
		next.BirthAt = in.BirthAt.UTC()
		changed = append(changed, "birth_at")
	}
	if in.BirthWeightG != nil {
		next.BirthWeightG = in.BirthWeightG
		changed = append(changed, "birth_weight_g")
	}
	if in.BirthLengthMM != nil {
		next.BirthLengthMM = in.BirthLengthMM
		changed = append(changed, "birth_length_mm")
	}
	if in.HeadCircumferenceMM != nil {
		next.HeadCircumferenceMM = in.HeadCircumferenceMM
		changed = append(changed, "head_circumference_mm")
	}
	if in.GestationalAgeDays != nil {
		next.GestationalAgeDays = in.GestationalAgeDays
		changed = append(changed, "gestational_age_days")
	}
	if in.DeliveryMode != nil {
		dm := string(*in.DeliveryMode)
		next.DeliveryMode = new(string)
		*next.DeliveryMode = dm
		changed = append(changed, "delivery_mode")
	}
	if in.DeliveryNotes != nil {
		next.DeliveryNotes = cleanStr(in.DeliveryNotes)
		changed = append(changed, "delivery_notes")
	}
	if in.Sex != nil {
		next.Sex = cleanStr(sexString(in.Sex))
		changed = append(changed, "sex")
	}
	for _, f := range []struct {
		name string
		in   *string
		dst  **string
	}{
		{"blood_type", in.BloodType, &next.BloodType},
		{"birth_place", in.BirthPlace, &next.BirthPlace},
		{"birth_history", in.BirthHistory, &next.BirthHistory},
		{"medical_history", in.MedicalHistory, &next.MedicalHistory},
		{"family_history", in.FamilyHistory, &next.FamilyHistory},
		{"notes", in.Notes, &next.Notes},
	} {
		if f.in != nil {
			*f.dst = cleanStr(f.in)
			changed = append(changed, f.name)
		}
	}
	if len(changed) == 0 {
		return cur, nil
	}
	next.Revision = cur.Revision + 1

	if _, err := tx.ExecContext(ctx,
		`UPDATE baby SET name = ?, birth_at = ?, birth_weight_g = ?, birth_length_mm = ?,
			head_circumference_mm = ?, gestational_age_days = ?, delivery_mode = ?,
			delivery_notes = ?, revision = ?, updated_at = ?,
			sex = ?, blood_type = ?, birth_place = ?, birth_history = ?,
			medical_history = ?, family_history = ?, notes = ? WHERE id = ?`,
		next.Name, formatTime(next.BirthAt), nullInt(next.BirthWeightG), nullInt(next.BirthLengthMM),
		nullInt(next.HeadCircumferenceMM), next.GestationalAgeDays, nullStr(next.DeliveryMode),
		nullStr(next.DeliveryNotes), next.Revision, formatTime(s.now()),
		nullStr(next.Sex), nullStr(next.BloodType), nullStr(next.BirthPlace), nullStr(next.BirthHistory),
		nullStr(next.MedicalHistory), nullStr(next.FamilyHistory), nullStr(next.Notes), next.ID); err != nil {
		return Baby{}, fmt.Errorf("update baby: %w", err)
	}

	// Full before/after snapshots: a partial audit loses the old value of any
	// field changed after the first revision.
	beforeJSON, _ := json.Marshal(cur)
	afterJSON, _ := json.Marshal(next)
	if err := insertAudit(ctx, tx, s.now(), "update_baby", "baby", next.ID, actor, map[string]any{
		"fields_changed": changed,
		"before":         string(beforeJSON),
		"after":          string(afterJSON),
	}); err != nil {
		return Baby{}, err
	}
	if err := tx.Commit(); err != nil {
		return Baby{}, err
	}
	return s.GetBaby(ctx)
}

func nullInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

// cleanStr trims and maps a blank string to nil: an empty value clears the
// field (NULL = not recorded) instead of storing ”.
func cleanStr(p *string) *string {
	if p == nil {
		return nil
	}
	s := strings.TrimSpace(*p)
	if s == "" {
		return nil
	}
	return &s
}

func sexString(sex *domain.Sex) *string {
	if sex == nil {
		return nil
	}
	s := string(*sex)
	return &s
}
