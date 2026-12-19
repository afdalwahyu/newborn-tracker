package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/applicability"
	"github.com/afdalwahyu/newborn-tracker/internal/guidance"
)

// GuidanceResult is the guidance-card view for one child.
type GuidanceResult = guidance.Result

// GetGuidance selects the guidance cards matching the child's completed age in
// calendar months at asOf. source filters to one ref_source_id (any seeded
// source; "all" or "*" means no filter). When it is empty the pack's guidance
// members provide the filter; a member of "*" means every source.
func (s *Store) GetGuidance(ctx context.Context, asOf time.Time, source, pack string) (GuidanceResult, error) {
	if asOf.IsZero() {
		asOf = s.now()
	}
	baby, err := s.GetBaby(ctx)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return GuidanceResult{}, fmt.Errorf("%w: no baby profile yet — create one before reading guidance", ErrNotFound)
		}
		return GuidanceResult{}, fmt.Errorf("get baby for guidance: %w", err)
	}
	sourceIDs, err := s.resolveGuidanceSources(ctx, source, pack)
	if err != nil {
		return GuidanceResult{}, err
	}
	cards, err := s.loadGuidanceCards(ctx, sourceIDs)
	if err != nil {
		return GuidanceResult{}, fmt.Errorf("load guidance cards: %w", err)
	}
	return guidance.Compute(guidance.Input{
		BirthAt:  baby.BirthAt,
		Location: s.loc,
		AsOf:     asOf,
		Cards:    cards,
	}), nil
}

func (s *Store) loadGuidanceCards(ctx context.Context, sourceIDs []string) ([]guidance.Card, error) {
	q := `SELECT g.id, g.topic, g.age_min_months, g.age_max_months, g.text_id, g.text_en,
			g.source_ref, g.conflict_note, g.conflict_note_id, g.applicable_if,
			s.id, s.title, COALESCE(s.url, '')
		 FROM ref_guidance g JOIN ref_source s ON s.id = g.ref_source_id`
	var args []any
	if len(sourceIDs) > 0 {
		q += ` WHERE g.ref_source_id IN (` + placeholders(len(sourceIDs)) + `)`
		args = stringArgs(sourceIDs)
	}
	q += ` ORDER BY g.id`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query ref_guidance: %w", err)
	}
	defer rows.Close()
	var out []guidance.Card
	for rows.Next() {
		var (
			c                guidance.Card
			ageMax           sql.NullInt64
			textEn, conflict sql.NullString
			conflictID       sql.NullString
			applicableIf     string
		)
		if err := rows.Scan(&c.ID, &c.Topic, &c.AgeMinMonths, &ageMax, &c.TextID, &textEn,
			&c.SourceRef, &conflict, &conflictID, &applicableIf,
			&c.Source.ID, &c.Source.Title, &c.Source.URL); err != nil {
			return nil, fmt.Errorf("scan ref_guidance: %w", err)
		}
		c.AgeMaxMonths = intPtr(ageMax)
		c.TextEn = strPtr(textEn)
		c.ConflictNote = strPtr(conflict)
		c.ConflictNoteID = strPtr(conflictID)
		c.ApplicableIf = applicability.Parse(applicableIf)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate ref_guidance: %w", err)
	}
	return out, nil
}
