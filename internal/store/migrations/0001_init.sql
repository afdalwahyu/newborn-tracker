-- 0001_init.sql — Newborn Tracker core schema.
--
-- Conventions
--   * Every timestamp is TEXT in RFC3339 UTC with milliseconds, e.g.
--     "2026-11-22T06:58:20.123Z". Lexicographic ordering == chronological
--     ordering, and no timezone conversion happens inside SQLite. Local-time
--     rendering and local-day bucketing happen in Go using the configured
--     location (default Asia/Jakarta).
--   * NULL means "not recorded / unknown". A real zero is stored as 0 and is
--     never conflated with NULL (see feeding_amount.amount_ml).
--   * Rows are never hard-deleted. Corrections append to event_revisions and
--     audit_log.

CREATE TABLE baby (
    id                    TEXT PRIMARY KEY,
    name                  TEXT NOT NULL,
    birth_at              TEXT NOT NULL,
    birth_weight_g        INTEGER CHECK (birth_weight_g IS NULL OR birth_weight_g > 0),
    birth_length_mm       INTEGER CHECK (birth_length_mm IS NULL OR birth_length_mm > 0),
    head_circumference_mm INTEGER CHECK (head_circumference_mm IS NULL OR head_circumference_mm > 0),
    -- Gestational age normalised to whole days (38w3d = 269). NULL = unknown.
    gestational_age_days  INTEGER CHECK (gestational_age_days IS NULL OR (gestational_age_days >= 140 AND gestational_age_days <= 320)),
    delivery_mode         TEXT CHECK (delivery_mode IS NULL OR delivery_mode IN ('vaginal','cesarean','assisted','unknown')),
    delivery_notes        TEXT,
    revision              INTEGER NOT NULL DEFAULT 1,
    created_at            TEXT NOT NULL,
    updated_at            TEXT NOT NULL
);

CREATE TABLE parents (
    id           TEXT PRIMARY KEY,
    wa_id        TEXT NOT NULL UNIQUE,
    display_name TEXT NOT NULL,
    role         TEXT NOT NULL CHECK (role IN ('mother','father','parent')),
    active       INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0,1)),
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL
);

CREATE TABLE events (
    id                 TEXT PRIMARY KEY,
    baby_id            TEXT NOT NULL REFERENCES baby(id),
    kind               TEXT NOT NULL CHECK (kind IN ('feeding','diaper')),
    occurred_at        TEXT NOT NULL,
    recorded_at        TEXT NOT NULL,
    recorded_by        TEXT NOT NULL REFERENCES parents(id),
    source_chat_id     TEXT,
    source_chat_type   TEXT CHECK (source_chat_type IS NULL OR source_chat_type IN ('dm','group')),
    source_message_id  TEXT,
    -- sha256(kind || '|' || trusted message id). UNIQUE => duplicate deliveries
    -- of the same WhatsApp message can never create a second event.
    idempotency_key    TEXT NOT NULL UNIQUE,
    status             TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','void')),
    revision           INTEGER NOT NULL DEFAULT 1,
    note               TEXT,
    created_at         TEXT NOT NULL,
    updated_at         TEXT NOT NULL
);

CREATE TABLE feeding (
    event_id            TEXT PRIMARY KEY REFERENCES events(id) ON DELETE CASCADE,
    mode                TEXT NOT NULL CHECK (mode IN ('breastfeeding','bottle','breastfeeding_and_bottle')),
    breast_side         TEXT CHECK (breast_side IS NULL OR breast_side IN ('left','right','both','unknown')),
    breast_duration_min INTEGER CHECK (breast_duration_min IS NULL OR (breast_duration_min >= 0 AND breast_duration_min <= 240)),
    -- 'effective' requires an explicit latch or swallow observation; see
    -- internal/domain validation. Duration is never used to infer transfer.
    transfer_status     TEXT NOT NULL DEFAULT 'unknown' CHECK (transfer_status IN ('effective','uncertain','unknown')),
    latch_observed      INTEGER CHECK (latch_observed IS NULL OR latch_observed IN (0,1)),
    swallow_observed    INTEGER CHECK (swallow_observed IS NULL OR swallow_observed IN (0,1)),
    observations        TEXT
);

CREATE TABLE feeding_amount (
    id         TEXT PRIMARY KEY,
    event_id   TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL CHECK (kind IN ('hand_expressed_colostrum','expressed_breast_milk','formula','donor_milk')),
    -- NULL = amount given but unknown. 0 = explicitly none taken. Never inferred.
    amount_ml  REAL CHECK (amount_ml IS NULL OR (amount_ml >= 0 AND amount_ml <= 500)),
    notes      TEXT,
    UNIQUE (event_id, kind)
);

CREATE TABLE diaper (
    event_id       TEXT PRIMARY KEY REFERENCES events(id) ON DELETE CASCADE,
    classification TEXT NOT NULL CHECK (classification IN ('wet','meconium','transitional','mixed','unknown'))
);

CREATE TABLE event_revisions (
    id                  TEXT PRIMARY KEY,
    event_id            TEXT NOT NULL REFERENCES events(id),
    revision            INTEGER NOT NULL,
    changed_at          TEXT NOT NULL,
    changed_by          TEXT NOT NULL REFERENCES parents(id),
    reason              TEXT NOT NULL,
    source_message_id   TEXT,
    before_json         TEXT NOT NULL,
    after_json          TEXT NOT NULL,
    UNIQUE (event_id, revision)
);

CREATE TABLE audit_log (
    id              TEXT PRIMARY KEY,
    at              TEXT NOT NULL,
    action          TEXT NOT NULL,
    entity          TEXT NOT NULL,
    entity_id       TEXT,
    actor_parent_id TEXT,
    detail_json     TEXT,
    source_chat_id  TEXT,
    source_message_id TEXT
);
