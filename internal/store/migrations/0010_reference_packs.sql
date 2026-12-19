-- 0010_reference_packs.sql — first-class reference pack selection.
--
-- A reference pack names which seeded reference sets a household evaluates by
-- default. ref_pack_member maps a pack to one ref_key per domain:
--   immunization -> ref_schedule_version.id
--   milestone    -> ref_milestone.source_set
--   checkup      -> ref_checkup.source_set
--   guidance     -> ref_guidance.ref_source_id, or '*' for every source
-- The active pack is the one with is_default = 1 (or NEWBORN_PACK when set).
-- A call may also name a pack explicitly; pack='all' bypasses packs and merges
-- every seeded source.

CREATE TABLE ref_pack (
    id         TEXT PRIMARY KEY,
    label      TEXT NOT NULL,
    is_default INTEGER NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1))
);

CREATE TABLE ref_pack_member (
    pack_id TEXT NOT NULL REFERENCES ref_pack(id),
    domain  TEXT NOT NULL CHECK (domain IN ('immunization', 'milestone', 'checkup', 'guidance')),
    ref_key TEXT NOT NULL,
    PRIMARY KEY (pack_id, domain, ref_key)
);

INSERT INTO ref_pack (id, label, is_default) VALUES
    ('indonesia_default', 'Indonesia — Kemenkes + KPSP + Buku KIA', 1);

INSERT INTO ref_pack_member (pack_id, domain, ref_key) VALUES
    ('indonesia_default', 'immunization', 'kemenkes_2024_amended_2026'),
    ('indonesia_default', 'milestone', 'kpsp'),
    ('indonesia_default', 'checkup', 'buku_kia_2024'),
    ('indonesia_default', 'guidance', '*');
