package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/guidance"
)

// GuidanceResult is the guidance-card view for one child.
type GuidanceResult = guidance.Result

// GetGuidance selects the guidance cards matching the child's completed age in
// calendar months at asOf.
func (s *Store) GetGuidance(ctx context.Context, asOf time.Time) (GuidanceResult, error) {
	if asOf.IsZero() {
		asOf = s.now()
	}
	baby, err := s.GetBaby(ctx)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return GuidanceResult{}, fmt.Errorf("%w: no baby profile yet — create one before reading guidance", ErrNotFound)
		}
		return GuidanceResult{}, err
	}
	cards, err := s.loadGuidanceCards(ctx)
	if err != nil {
		return GuidanceResult{}, err
	}
	return guidance.Compute(guidance.Input{
		BirthAt:  baby.BirthAt,
		Location: s.loc,
		AsOf:     asOf,
		Cards:    cards,
	}), nil
}

func (s *Store) loadGuidanceCards(ctx context.Context) ([]guidance.Card, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT g.id, g.topic, g.age_min_months, g.age_max_months, g.text_id, g.text_en,
			g.source_ref, g.conflict_note, s.id, s.title, COALESCE(s.url, '')
		 FROM ref_guidance g JOIN ref_source s ON s.id = g.ref_source_id
		 ORDER BY g.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []guidance.Card
	for rows.Next() {
		var (
			c                guidance.Card
			ageMax           sql.NullInt64
			textEn, conflict sql.NullString
		)
		if err := rows.Scan(&c.ID, &c.Topic, &c.AgeMinMonths, &ageMax, &c.TextID, &textEn,
			&c.SourceRef, &conflict, &c.Source.ID, &c.Source.Title, &c.Source.URL); err != nil {
			return nil, err
		}
		c.AgeMaxMonths = intPtr(ageMax)
		c.TextEn = strPtr(textEn)
		c.ConflictNote = strPtr(conflict)
		out = append(out, c)
	}
	return out, rows.Err()
}
