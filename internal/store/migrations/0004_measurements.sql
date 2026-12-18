-- 0004_measurements.sql — add the measurement event kind, the local chat type,
-- an event-kind lookup table, and tighten the measurement/profile CHECK bounds
-- so SQL and internal/domain agree.
--
-- SQLite cannot alter a CHECK constraint, so `events` and `baby` are rebuilt:
-- create the new shape, copy every row, drop the old table, rename.
--
-- The migration runner disables foreign-key *enforcement* on the connection for
-- the duration of this file and runs `PRAGMA foreign_key_check` before
-- re-enabling it. `PRAGMA defer_foreign_keys=ON` is NOT enough: it only defers
-- constraint checking, and with enforcement on `DROP TABLE events` fires
-- ON DELETE CASCADE on feeding/feeding_amount/diaper and deletes their rows.

-- Lookup tables: adding a future event kind is one INSERT, not another table
-- rebuild. `source_chat_type` is a lookup for the same reason.
CREATE TABLE event_kind (
    kind     TEXT PRIMARY KEY,
    label    TEXT NOT NULL,
    category TEXT NOT NULL
);

INSERT INTO event_kind (kind, label, category) VALUES
    ('feeding',     'Feeding',            'intake'),
    ('diaper',      'Diaper',             'output'),
    ('measurement', 'Growth measurement', 'growth');

CREATE TABLE chat_type (
    type TEXT PRIMARY KEY
);

INSERT INTO chat_type (type) VALUES ('dm'), ('group'), ('local');

CREATE TABLE events_new (
    id                 TEXT PRIMARY KEY,
    baby_id            TEXT NOT NULL REFERENCES baby(id),
    kind               TEXT NOT NULL REFERENCES event_kind(kind),
    occurred_at        TEXT NOT NULL,
    recorded_at        TEXT NOT NULL,
    recorded_by        TEXT NOT NULL REFERENCES parents(id),
    source_chat_id     TEXT,
    source_chat_type   TEXT REFERENCES chat_type(type),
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

-- Rebuild `baby` with CHECK bounds equal to internal/domain.ValidateBaby.
CREATE TABLE baby_new (
    id                    TEXT PRIMARY KEY,
    name                  TEXT NOT NULL,
    birth_at              TEXT NOT NULL,
    birth_weight_g        INTEGER CHECK (birth_weight_g IS NULL OR (birth_weight_g >= 1 AND birth_weight_g <= 8000)),
    birth_length_mm       INTEGER CHECK (birth_length_mm IS NULL OR (birth_length_mm >= 1 AND birth_length_mm <= 700)),
    head_circumference_mm INTEGER CHECK (head_circumference_mm IS NULL OR (head_circumference_mm >= 1 AND head_circumference_mm <= 500)),
    -- Gestational age normalised to whole days (38w3d = 269). NULL = unknown.
    gestational_age_days  INTEGER CHECK (gestational_age_days IS NULL OR (gestational_age_days >= 140 AND gestational_age_days <= 320)),
    delivery_mode         TEXT CHECK (delivery_mode IS NULL OR delivery_mode IN ('vaginal','cesarean','assisted','unknown')),
    delivery_notes        TEXT,
    revision              INTEGER NOT NULL DEFAULT 1,
    created_at            TEXT NOT NULL,
    updated_at            TEXT NOT NULL
);

INSERT INTO baby_new (id, name, birth_at, birth_weight_g, birth_length_mm, head_circumference_mm,
    gestational_age_days, delivery_mode, delivery_notes, revision, created_at, updated_at)
SELECT id, name, birth_at, birth_weight_g, birth_length_mm, head_circumference_mm,
    gestational_age_days, delivery_mode, delivery_notes, revision, created_at, updated_at
FROM baby;

DROP TABLE baby;
ALTER TABLE baby_new RENAME TO baby;

-- Growth measurements: one row per measurement event. NULL means "not measured
-- at this visit" — never 0 and never an earlier value carried forward. At least
-- one of the three is required by domain validation. Bounds equal
-- internal/domain.ValidateMeasurement.
CREATE TABLE measurement (
    event_id              TEXT PRIMARY KEY REFERENCES events(id) ON DELETE CASCADE,
    weight_g              INTEGER CHECK (weight_g IS NULL OR (weight_g >= 300 AND weight_g <= 30000)),
    length_mm             INTEGER CHECK (length_mm IS NULL OR (length_mm >= 150 AND length_mm <= 1500)),
    head_circumference_mm INTEGER CHECK (head_circumference_mm IS NULL OR (head_circumference_mm >= 150 AND head_circumference_mm <= 700))
);
