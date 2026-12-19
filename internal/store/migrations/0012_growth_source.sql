-- 0012_growth_source.sql — provenance row for the bundled WHO LMS tables.
--
-- This data-only migration predates the seed/ JSON workflow introduced after
-- schema 11: new reference rows now go into seed/*.json first and are rendered
-- to seed/reference_seed.sql. The same row is mirrored in seed/ref_source.json
-- so the seed drift test (internal/store/seed_test.go) stays green.

INSERT INTO ref_source (id, title, publisher, issued, url, license, retrieved_at, sha256, notes) VALUES
    ('S_WHO_GROWTH',
     'WHO Child Growth Standards (2006, 2007) LMS tables (expanded, day 0-1856 / 0.1 cm)',
     'World Health Organization',
     '2006 (weight, length, BMI, weight-for-length/height); 2007 (head circumference)',
     'https://www.who.int/tools/child-growth-standards/standards',
     'WHO CC BY-NC-SA 3.0 IGO (adaptation, non-commercial; 2006/2007 reports print all rights reserved — see research/who-growth-and-feeding.md)',
     '2026-12-18', NULL,
     'The bundled LMS tables live in internal/growthdata/tables.json; per-workbook source file names, row counts and sha256 hashes are stored in its workbooks metadata. No single fetched file is hashed here, consistent with the sha256 convention for reference sources that are compiled/adapted rather than downloaded verbatim.');
