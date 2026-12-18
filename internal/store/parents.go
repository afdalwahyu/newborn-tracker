package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Parent is an authorized caregiver.
type Parent struct {
	ID          string   `json:"parent_id"`
	WaID        string   `json:"wa_id"`
	AltWaIDs    []string `json:"alt_wa_ids,omitempty"`
	DisplayName string   `json:"display_name"`
	Role        string   `json:"role"`
	Active      bool     `json:"active"`
}

// ParentSeed is one entry of the authorized-parent allow-list.
type ParentSeed struct {
	WaID        string
	AltWaIDs    []string
	DisplayName string
	Role        string
}

// Actor is the authenticated caller for one tool call: who sent the message,
// where, and which message it was. It is built from the signed envelope that a
// trusted gateway identity adapter injects — never from tool arguments.
type Actor struct {
	Parent      Parent
	ChatID      string
	ChatType    string // dm | group
	MessageID   string
	DisplayName string
}

// auditDetail is embedded in audit rows so a reviewer can reconstruct the path.
func (a Actor) auditDetail(extra map[string]any) map[string]any {
	out := map[string]any{
		"parent_id":   a.Parent.ID,
		"parent_role": a.Parent.Role,
		"chat_id":     a.ChatID,
		"chat_type":   a.ChatType,
		"message_id":  a.MessageID,
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func encodeAliases(aliases []string) string {
	cleaned := make([]string, 0, len(aliases))
	for _, a := range aliases {
		if a = strings.TrimSpace(a); a != "" {
			cleaned = append(cleaned, a)
		}
	}
	sort.Strings(cleaned)
	b, err := json.Marshal(cleaned)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func decodeAliases(raw string) []string {
	var out []string
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}

// LookupParent resolves a WhatsApp identifier to an authorized parent.
//
// Matching is exact against the primary JID or any configured alias, because a
// parent can appear as a phone-number JID in one chat and a privacy LID in
// another. Fuzzy or prefix matching would let a wrong person through.
func (s *Store) LookupParent(ctx context.Context, waID string) (Parent, error) {
	waID = strings.TrimSpace(waID)
	if waID == "" {
		return Parent{}, ErrUnknownSender
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, wa_id, alt_wa_ids, display_name, role, active FROM parents`)
	if err != nil {
		return Parent{}, fmt.Errorf("lookup parent: %w", err)
	}
	defer rows.Close()

	var (
		match   *Parent
		matches int
	)
	for rows.Next() {
		var (
			p       Parent
			aliases string
			active  int
		)
		if err := rows.Scan(&p.ID, &p.WaID, &aliases, &p.DisplayName, &p.Role, &active); err != nil {
			return Parent{}, err
		}
		p.Active = active == 1
		p.AltWaIDs = decodeAliases(aliases)
		if p.WaID != waID && !contains(p.AltWaIDs, waID) {
			continue
		}
		matches++
		candidate := p
		match = &candidate
	}
	if err := rows.Err(); err != nil {
		return Parent{}, err
	}
	switch {
	case match == nil:
		return Parent{}, ErrUnknownSender
	case matches > 1:
		// Two rows claiming the same identifier is a configuration bug; refuse
		// rather than pick one and mis-attribute a record.
		return Parent{}, fmt.Errorf("%w: identifier %s is configured for more than one parent", ErrConflict, waID)
	case !match.Active:
		return Parent{}, ErrInactive
	}
	return *match, nil
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// UpsertParents seeds the allow-list. Existing rows are updated in place so a
// rename, role change or alias update does not create a second identity; parents
// absent from the seed are left untouched (never silently deactivated).
func (s *Store) UpsertParents(ctx context.Context, seeds []ParentSeed) (int, error) {
	if len(seeds) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	now := formatTime(s.now())
	n := 0
	for _, seed := range seeds {
		waID := strings.TrimSpace(seed.WaID)
		if waID == "" {
			continue
		}
		role := seed.Role
		if role == "" {
			role = "parent"
		}
		aliases := encodeAliases(seed.AltWaIDs)

		var existing string
		err := tx.QueryRowContext(ctx, `SELECT id FROM parents WHERE wa_id = ?`, waID).Scan(&existing)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			_, err = tx.ExecContext(ctx,
				`INSERT INTO parents (id, wa_id, alt_wa_ids, display_name, role, active, created_at, updated_at)
				 VALUES (?, ?, ?, ?, ?, 1, ?, ?)`,
				newID(), waID, aliases, seed.DisplayName, role, now, now)
		case err != nil:
			return 0, err
		default:
			// Never touch `active` here: deactivation is an operator decision and
			// must survive the next process start. A parent removed from the
			// allow-list is left as-is too (never silently deactivated).
			_, err = tx.ExecContext(ctx,
				`UPDATE parents SET alt_wa_ids = ?, display_name = ?, role = ?, updated_at = ?
				 WHERE id = ?`,
				aliases, seed.DisplayName, role, now, existing)
		}
		if err != nil {
			return 0, fmt.Errorf("seed parent %s: %w", waID, err)
		}
		n++
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

// ListParents returns every parent, active or not.
func (s *Store) ListParents(ctx context.Context) ([]Parent, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, wa_id, alt_wa_ids, display_name, role, active FROM parents ORDER BY role, display_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Parent
	for rows.Next() {
		var (
			p       Parent
			aliases string
			active  int
		)
		if err := rows.Scan(&p.ID, &p.WaID, &aliases, &p.DisplayName, &p.Role, &active); err != nil {
			return nil, err
		}
		p.Active = active == 1
		p.AltWaIDs = decodeAliases(aliases)
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetParentActive enables or disables a parent by WhatsApp identifier (primary
// JID or alias). It looks the row up without the active filter so an inactive
// parent can be reactivated; the lookup still proves the identifier belongs to
// exactly one row.
func (s *Store) SetParentActive(ctx context.Context, waID string, active bool) error {
	waID = strings.TrimSpace(waID)
	if waID == "" {
		return ErrUnknownSender
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, wa_id, alt_wa_ids FROM parents`)
	if err != nil {
		return fmt.Errorf("lookup parent: %w", err)
	}
	var (
		match   string
		matches int
	)
	for rows.Next() {
		var id, primary, aliases string
		if err := rows.Scan(&id, &primary, &aliases); err != nil {
			rows.Close()
			return err
		}
		if primary != waID && !contains(decodeAliases(aliases), waID) {
			continue
		}
		matches++
		match = id
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	switch {
	case matches == 0:
		return ErrUnknownSender
	case matches > 1:
		return fmt.Errorf("%w: identifier %s is configured for more than one parent", ErrConflict, waID)
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE parents SET active = ?, updated_at = ? WHERE id = ?`,
		boolToInt(&active), formatTime(s.now()), match)
	return err
}
