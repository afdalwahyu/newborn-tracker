package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// insertAudit appends to audit_log. Auditing never carries free-text clinical
// detail beyond identifiers and enumerations, so logs and audit rows stay free of
// sensitive medical content while remaining reconstructable.
func insertAudit(ctx context.Context, tx *sql.Tx, at time.Time, action, entity, entityID string, actor *Actor, detail map[string]any) error {
	var (
		actorID           any
		chatID, messageID any
		detailJSON        any
	)
	if actor != nil {
		actorID = actor.Parent.ID
		if actor.ChatID != "" {
			chatID = actor.ChatID
		}
		if actor.MessageID != "" {
			messageID = actor.MessageID
		}
		detail = actor.auditDetail(detail)
	}
	if detail != nil {
		b, err := json.Marshal(detail)
		if err != nil {
			return fmt.Errorf("marshal audit detail: %w", err)
		}
		detailJSON = string(b)
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO audit_log (id, at, action, entity, entity_id, actor_parent_id, detail_json,
			source_chat_id, source_message_id) VALUES (?,?,?,?,?,?,?,?,?)`,
		newID(), formatTime(at), action, entity, entityID, actorID, detailJSON, chatID, messageID)
	if err != nil {
		return fmt.Errorf("insert audit: %w", err)
	}
	return nil
}

// AuditEntry is a row of the audit trail.
type AuditEntry struct {
	ID       string          `json:"audit_id"`
	At       time.Time       `json:"at"`
	Action   string          `json:"action"`
	Entity   string          `json:"entity"`
	EntityID string          `json:"entity_id,omitempty"`
	ActorID  string          `json:"actor_parent_id,omitempty"`
	Detail   json.RawMessage `json:"detail,omitempty"`
}

// AuditTrail returns the audit entries for one entity, newest last.
func (s *Store) AuditTrail(ctx context.Context, entity, entityID string) ([]AuditEntry, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, at, action, entity, COALESCE(entity_id,''), COALESCE(actor_parent_id,''),
			COALESCE(detail_json,'null') FROM audit_log
		 WHERE entity = ? AND entity_id = ? ORDER BY at, id`, entity, entityID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var (
			e          AuditEntry
			at         string
			detailJSON string
		)
		if err := rows.Scan(&e.ID, &at, &e.Action, &e.Entity, &e.EntityID, &e.ActorID, &detailJSON); err != nil {
			return nil, err
		}
		if e.At, err = parseTime(at); err != nil {
			return nil, err
		}
		e.At = e.At.In(s.loc)
		e.Detail = json.RawMessage(detailJSON)
		out = append(out, e)
	}
	return out, rows.Err()
}

// Revision is one entry in an event's correction history.
type Revision struct {
	Revision      int             `json:"revision"`
	ChangedAt     time.Time       `json:"changed_at"`
	ChangedBy     string          `json:"changed_by"` // parent id
	ChangedByName string          `json:"changed_by_name"`
	Reason        string          `json:"reason"`
	Before        json.RawMessage `json:"before"`
	After         json.RawMessage `json:"after"`
}

// Revisions returns the correction history of one event.
func (s *Store) Revisions(ctx context.Context, eventID string) ([]Revision, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT r.revision, r.changed_at, r.changed_by, COALESCE(p.display_name,''), r.reason, r.before_json, r.after_json
		 FROM event_revisions r LEFT JOIN parents p ON p.id = r.changed_by
		 WHERE r.event_id = ? ORDER BY r.revision`, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Revision
	for rows.Next() {
		var (
			r         Revision
			changedAt string
			before    string
			after     string
		)
		if err := rows.Scan(&r.Revision, &changedAt, &r.ChangedBy, &r.ChangedByName, &r.Reason, &before, &after); err != nil {
			return nil, err
		}
		if r.ChangedAt, err = parseTime(changedAt); err != nil {
			return nil, err
		}
		r.ChangedAt = r.ChangedAt.In(s.loc)
		r.Before = json.RawMessage(before)
		r.After = json.RawMessage(after)
		out = append(out, r)
	}
	return out, rows.Err()
}
