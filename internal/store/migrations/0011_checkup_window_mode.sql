-- 0011_checkup_window_mode.sql — data-driven checkup window rules.
--
-- Checkup window handling no longer keys off source_set or code names. Each
-- ref_checkup row declares its window mode:
--   hours   — inclusive [birth + age_min_hours, birth + age_max_hours]
--   months  — half-open [birth date + age_min_months, + age_max_months)
--   tracker — tracker_convention: due at the nominal age (birth + age_min_hours
--             when set, else age_min_months, else age_months, else birth),
--             open until the next scheduled item of the same source_set + kind
--             or close_at_months when set.
--
-- The backfill reproduces the previous hard-coded behaviour exactly.

ALTER TABLE ref_checkup ADD COLUMN window_mode TEXT NOT NULL DEFAULT 'tracker'
    CHECK (window_mode IN ('hours', 'months', 'tracker'));
ALTER TABLE ref_checkup ADD COLUMN close_at_months INTEGER;

-- Hour-based source windows (previously: source_set = 'buku_kia_2024' with both
-- hour bounds present). This takes precedence over months, matching the old
-- deriveWindow order.
UPDATE ref_checkup SET window_mode = 'hours'
WHERE source_set = 'buku_kia_2024'
  AND age_min_hours IS NOT NULL
  AND age_max_hours IS NOT NULL;

-- Month-based source windows (previously: both month bounds present).
UPDATE ref_checkup SET window_mode = 'months'
WHERE age_min_months IS NOT NULL
  AND age_max_months IS NOT NULL
  AND window_mode <> 'hours';

-- Closing ages previously hard-coded by code name.
UPDATE ref_checkup SET close_at_months = 66 WHERE code = 'kemenkes_kpsp_60m';
UPDATE ref_checkup SET close_at_months = 72 WHERE code = 'bf_5y';
