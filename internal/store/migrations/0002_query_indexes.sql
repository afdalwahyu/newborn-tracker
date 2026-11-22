-- 0002_query_indexes.sql
-- Indexes for the historical-query and daily-summary access paths. Kept in a
-- second migration so the migration runner is exercised with more than one
-- version.

CREATE INDEX idx_events_baby_occurred ON events (baby_id, occurred_at, id);
CREATE INDEX idx_events_kind_occurred ON events (kind, occurred_at);
CREATE INDEX idx_events_recorded_by   ON events (recorded_by, occurred_at);
CREATE INDEX idx_events_message       ON events (source_message_id);
CREATE INDEX idx_revisions_event      ON event_revisions (event_id, revision);
CREATE INDEX idx_audit_at             ON audit_log (at);
