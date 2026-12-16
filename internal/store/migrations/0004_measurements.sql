-- 0004_measurements.sql — add the growth (measurement) event kind and the local
-- chat type used by NEWBORN_AUTH_MODE=local.
--
-- SQLite cannot alter a CHECK constraint, so the events table is rebuilt
-- following the documented procedure: create the new shape, copy every row,
-- drop the old table, rename. The migration runner wraps this file in one
-- transaction, so FK enforcement is deferred to commit (PRAGMA
-- defer_foreign_keys) — the child tables keep referencing "events" by name and
-- resolve to the new table when their rows are checked.
PRAGMA defer_foreign_keys=ON;

CREATE TABLE events_new (
    id                 TEXT PRIMARY KEY,
    baby_id            TEXT NOT NULL REFERENCES baby(id),
    kind               TEXT NOT NULL CHECK (kind IN ('feeding','diaper','measurement')),
    occurred_at        TEXT NOT NULL,
    recorded_at        TEXT NOT NULL,
    recorded_by        TEXT NOT NULL REFERENCES parents(id),
    source_chat_id     TEXT,
    source_chat_type   TEXT CHECK (source_chat_type IS NULL OR source_chat_type IN ('dm','group','local')),
    source_message_id  TEXT,
    idempotency_key    TEXT NOT NULL UNIQUE,
    status             TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','void')),
    revision           INTEGER NOT NULL DEFAULT 1,
    note               TEXT,
    created_at         TEXT NOT NULL,
    updated_at         TEXT NOT NULL
);

INSERT INTO events_new (id, baby_id, kind, occurred_at, recorded_at, recorded_by,
    source_chat_id, source_chat_type, source_message_id, idempotency_key, status,
    revision, note, created_at, updated_at)
SELECT id, baby_id, kind, occurred_at, recorded_at, recorded_by,
    source_chat_id, source_chat_type, source_message_id, idempotency_key, status,
    revision, note, created_at, updated_at
FROM events;

DROP TABLE events;
ALTER TABLE events_new RENAME TO events;

CREATE INDEX idx_events_baby_occurred ON events (baby_id, occurred_at, id);
CREATE INDEX idx_events_kind_occurred ON events (kind, occurred_at);
CREATE INDEX idx_events_recorded_by   ON events (recorded_by, occurred_at);
CREATE INDEX idx_events_message       ON events (source_message_id);

-- Growth measurements: one row per measurement event. NULL means "not measured
-- at this visit" — never 0 and never an earlier value carried forward. At least
-- one of the three is required by domain validation.
CREATE TABLE measurement (
    event_id              TEXT PRIMARY KEY REFERENCES events(id) ON DELETE CASCADE,
    weight_g              INTEGER CHECK (weight_g IS NULL OR (weight_g > 0 AND weight_g <= 30000)),
    length_mm             INTEGER CHECK (length_mm IS NULL OR (length_mm > 0 AND length_mm <= 1500)),
    head_circumference_mm INTEGER CHECK (head_circumference_mm IS NULL OR (head_circumference_mm > 0 AND head_circumference_mm <= 1000))
);
