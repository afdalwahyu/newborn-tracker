package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/afdalwahyu/newborn-tracker/internal/domain"
)

// Reference pack domains, matching the CHECK constraint on ref_pack_member.
const (
	PackAll             = "all"
	PackDomainImmunize  = "immunization"
	PackDomainMilestone = "milestone"
	PackDomainCheckup   = "checkup"
	PackDomainGuidance  = "guidance"
)

// isPackAll reports whether a pack argument asks for every seeded source
// instead of one pack ("all" or "*").
func isPackAll(p string) bool {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "all", "*":
		return true
	}
	return false
}

// resolvePack turns a requested pack into a pack id. Empty means the
// configured pack (NEWBORN_PACK), else the seeded default (is_default = 1).
// "all"/"*" means no pack (merge every seeded source). A database with no
// default pack also falls back to merging everything rather than failing.
func (s *Store) resolvePack(ctx context.Context, requested string) (id string, unfiltered bool, err error) {
	req := strings.TrimSpace(requested)
	if req == "" {
		req = strings.TrimSpace(s.referencePack)
	}
	if isPackAll(req) {
		return "", true, nil
	}
	if req == "" {
		if err := s.db.QueryRowContext(ctx,
			`SELECT id FROM ref_pack WHERE is_default = 1 ORDER BY id LIMIT 1`).Scan(&id); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", true, nil
			}
			return "", false, fmt.Errorf("resolve default reference pack: %w", err)
		}
		return id, false, nil
	}
	if err := s.db.QueryRowContext(ctx, `SELECT id FROM ref_pack WHERE id = ?`, req).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, s.unknownPackError(ctx, req)
		}
		return "", false, fmt.Errorf("look up reference pack %q: %w", req, err)
	}
	return id, false, nil
}

func (s *Store) unknownPackError(ctx context.Context, requested string) error {
	ids, err := s.distinctValues(ctx, `SELECT id FROM ref_pack ORDER BY id`)
	if err != nil {
		return fmt.Errorf("list reference packs: %w", err)
	}
	msg := fmt.Sprintf("unknown reference pack %q", requested)
	if len(ids) == 0 {
		msg += "; no reference packs are seeded"
	} else {
		msg += "; valid packs: " + strings.Join(ids, ", ")
	}
	msg += ` (use "all" to merge every seeded source)`
	return &domain.ValidationError{Field: "pack", Code: "not_found", Message: msg}
}

// resolvePackMemberKeys returns the ref_key values the requested pack declares
// for one domain. unfiltered is true when the request selected every seeded
// source ("all"/"*") or when the pack places no restriction on that domain.
func (s *Store) resolvePackMemberKeys(ctx context.Context, requested, packDomain string) (keys []string, unfiltered bool, err error) {
	packID, all, err := s.resolvePack(ctx, requested)
	if err != nil {
		return nil, false, err
	}
	if all {
		return nil, true, nil
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT ref_key FROM ref_pack_member WHERE pack_id = ? AND domain = ? ORDER BY ref_key`,
		packID, packDomain)
	if err != nil {
		return nil, false, fmt.Errorf("load members of reference pack %q for %s: %w", packID, packDomain, err)
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, false, fmt.Errorf("scan member of reference pack %q: %w", packID, err)
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("iterate members of reference pack %q: %w", packID, err)
	}
	if len(keys) == 0 {
		return nil, true, nil
	}
	return keys, false, nil
}

// resolveScheduleID picks the immunisation schedule to evaluate. An explicit
// schedule_id always wins. Otherwise the pack's immunization member names the
// schedule; pack=all (or a pack with no immunization member) means the DB
// default schedule, because one schedule is evaluated at a time.
func (s *Store) resolveScheduleID(ctx context.Context, scheduleID, pack string) (string, error) {
	if id := strings.TrimSpace(scheduleID); id != "" {
		return id, nil
	}
	keys, unfiltered, err := s.resolvePackMemberKeys(ctx, pack, PackDomainImmunize)
	if err != nil {
		return "", err
	}
	if unfiltered || len(keys) == 0 {
		return "", nil
	}
	return keys[0], nil
}

// resolveMilestoneSourceSets applies precedence: an explicit source argument
// wins over the pack; otherwise the pack's milestone members filter the list.
// Empty result means no filter (every seeded source). Any seeded source_set is
// accepted; "cdc" is kept as an alias for "cdc2022".
func (s *Store) resolveMilestoneSourceSets(ctx context.Context, source, pack string) ([]string, error) {
	requested := strings.TrimSpace(source)
	if requested != "" {
		if isPackAll(requested) {
			return nil, nil
		}
		canonical := requested
		if strings.EqualFold(requested, "cdc") {
			canonical = "cdc2022"
		}
		return s.validateSourceSet(ctx, "milestone", "ref_milestone", canonical)
	}
	keys, unfiltered, err := s.resolvePackMemberKeys(ctx, pack, PackDomainMilestone)
	if err != nil {
		return nil, err
	}
	if unfiltered {
		return nil, nil
	}
	return keys, nil
}

// resolveCheckupSourceSets applies the same precedence for checkups: explicit
// source > pack > active pack, with any seeded ref_checkup.source_set accepted.
func (s *Store) resolveCheckupSourceSets(ctx context.Context, source, pack string) ([]string, error) {
	requested := strings.TrimSpace(source)
	if requested != "" {
		if isPackAll(requested) {
			return nil, nil
		}
		return s.validateSourceSet(ctx, "checkup", "ref_checkup", requested)
	}
	keys, unfiltered, err := s.resolvePackMemberKeys(ctx, pack, PackDomainCheckup)
	if err != nil {
		return nil, err
	}
	if unfiltered {
		return nil, nil
	}
	return keys, nil
}

// validateSourceSet accepts any source_set that exists in the reference table
// and rejects an unknown one with a clear invalid_argument message. Matching is
// case-insensitive; the canonical stored value is returned.
func (s *Store) validateSourceSet(ctx context.Context, label, table, value string) ([]string, error) {
	valid, err := s.distinctValues(ctx, `SELECT DISTINCT source_set FROM `+table+` ORDER BY source_set`)
	if err != nil {
		return nil, fmt.Errorf("list %s source sets: %w", label, err)
	}
	for _, v := range valid {
		if strings.EqualFold(v, value) {
			return []string{v}, nil
		}
	}
	msg := fmt.Sprintf("unknown %s source %q", label, value)
	if len(valid) > 0 {
		msg += "; valid values: " + strings.Join(valid, ", ")
	} else {
		msg += "; no reference rows are seeded"
	}
	msg += ` (use "all" for every seeded source)`
	return nil, &domain.ValidationError{Field: "source", Code: "not_found", Message: msg}
}

// resolveGuidanceSources applies precedence for guidance cards: explicit source
// (a ref_source_id) > pack > active pack. A pack member of "*" (or "all") means
// every ref_source; an empty result also means no filter.
func (s *Store) resolveGuidanceSources(ctx context.Context, source, pack string) ([]string, error) {
	requested := strings.TrimSpace(source)
	if requested != "" {
		if isPackAll(requested) {
			return nil, nil
		}
		valid, err := s.distinctValues(ctx, `SELECT id FROM ref_source ORDER BY id`)
		if err != nil {
			return nil, fmt.Errorf("list guidance sources: %w", err)
		}
		for _, id := range valid {
			if strings.EqualFold(id, requested) {
				return []string{id}, nil
			}
		}
		msg := fmt.Sprintf("unknown guidance source %q", requested)
		if len(valid) > 0 {
			msg += "; valid values: " + strings.Join(valid, ", ")
		}
		msg += ` (use "all" for every source)`
		return nil, &domain.ValidationError{Field: "source", Code: "not_found", Message: msg}
	}
	keys, unfiltered, err := s.resolvePackMemberKeys(ctx, pack, PackDomainGuidance)
	if err != nil {
		return nil, err
	}
	if unfiltered {
		return nil, nil
	}
	for _, k := range keys {
		if isPackAll(k) {
			return nil, nil
		}
	}
	return keys, nil
}

func (s *Store) distinctValues(ctx context.Context, query string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// placeholders returns "?, ?, ?" for an IN clause of n values.
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func stringArgs(values []string) []any {
	out := make([]any, len(values))
	for i, v := range values {
		out[i] = v
	}
	return out
}
