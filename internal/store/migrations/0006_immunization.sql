-- 0006_immunization.sql — immunisation event kind, versioned guideline reference
-- tables (Kemenkes default, IDAI 2027 comparison) and the immunization detail
-- table.
--
-- Reference data is transcribed row-by-row from
-- research/indonesia-guidelines.md (fetched 2026-12-18). Every dose and catch-up
-- row carries a source_ref naming the annex table or section it came from; no
-- row exists without one. US CDC rows are deliberately absent.
--
-- Decision (D4, plan section 13): the Kemenkes schedule is the default for what
-- is due; IDAI 2027 is seeded alongside it as a comparison and optional-vaccine
-- list. School-age BIAS rows (5-7 years) are outside this 0-5 year tracker scope
-- and are not seeded.

INSERT INTO event_kind (kind, label, category)
VALUES ('immunization', 'Immunization', 'prevention');

-- ---------------------------------------------------------------------------
-- Reference sources
-- ---------------------------------------------------------------------------
CREATE TABLE ref_source (
    id           TEXT PRIMARY KEY,
    title        TEXT NOT NULL,
    publisher    TEXT,
    issued       TEXT,
    url          TEXT,
    license      TEXT,
    retrieved_at TEXT,
    sha256       TEXT,
    notes        TEXT
);

INSERT INTO ref_source (id, title, publisher, issued, url, license, retrieved_at, sha256, notes) VALUES
    ('S1',
     'Jadwal Imunisasi Anak IDAI 2027 (page)',
     'IDAI', '2026-11-30',
     'https://www.idai.or.id/artikel/klinik/imunisasi/jadwal-imunisasi-anak-idai-2027',
     NULL, '2026-12-18', NULL,
     'Published 30 Nov 2026; announced at the 3rd Childhood Immunization Update (CIU) 2026, Surabaya.'),
    ('S2',
     'Jadwal Imunisasi Anak Usia 0–18 Tahun, Rekomendasi IDAI Tahun 2027 (PDF)',
     'IDAI', '2026-11',
     'https://www.idai.or.id/wp-content/uploads/2026/jadwal-imunisasi-2027-final.pdf',
     NULL, '2026-12-18', NULL,
     'Official PDF jadwal-imunisasi-2027-final.pdf; chart rows read from the PDF grid.'),
    ('S5',
     'Permenkes No. 12 Tahun 2017 tentang Penyelenggaraan Imunisasi',
     'Kemenkes RI', 'signed 2017-02-06; promulgated 2017-04-11',
     'https://jdih.kemkes.go.id/storage/documents/pdfs/2017permenkes012.pdf',
     NULL, '2026-12-18', NULL,
     'Operational regulation; Art. 4(2) defers to the Pedoman schedule in its Annex.'),
    ('S6',
     'Kepmenkes No. HK.01.07/MENKES/1098/2024 tentang Jenis dan Jadwal Imunisasi Program',
     'Kemenkes RI', '2024-07-01',
     'https://jdih.kemkes.go.id/storage/documents/pdfs/2024kepmenkes1098.pdf',
     NULL, '2026-12-18', NULL,
     'Base national programme schedule; JDIH status Berlaku.'),
    ('S7',
     'Kepmenkes No. HK.01.07/MENKES/1450/2026 — Perubahan Kedua atas Kepmenkes 1098/2024',
     'Kemenkes RI', '2026-11-30',
     'https://jdih.kemkes.go.id/storage/documents/pdfs/2026kepmenkes1450.pdf',
     NULL, '2026-12-18', NULL,
     'JDIH metadata status Berlaku, but the served PDF is watermarked RANCANGAN (draft) on every page. Documentary defect recorded, not resolved; content corroborated by Kemenkes releases and the 3 Dec 2026 national hexavalent launch.'),
    ('S16',
     'Melengkapi/Mengejar Imunisasi (Bagian II)',
     'IDAI', '2015-05-30',
     'https://www.idai.or.id/artikel/klinik/imunisasi/melengkapi-mengejar-imunisasi-bagian-ii',
     NULL, '2026-12-18', NULL,
     'Continue, do not restart (DPT and polio example). Pre-dates current schedules; the principle is used, the ages are not.'),
    ('S17',
     'Melengkapi/Mengejar Imunisasi (Bagian I)',
     'IDAI', '2015-05-30',
     'https://www.idai.or.id/artikel/klinik/imunisasi/melengkapi-mengejar-imunisasi-bagian-i',
     NULL, '2026-12-18', NULL,
     'A missed or late dose is not an obstacle to continuing the series.');

-- ---------------------------------------------------------------------------
-- Schedule versions
-- ---------------------------------------------------------------------------
CREATE TABLE ref_schedule_version (
    id             TEXT PRIMARY KEY,
    label          TEXT NOT NULL,
    effective_from TEXT,
    source_id      TEXT NOT NULL REFERENCES ref_source(id),
    is_default     INTEGER NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1)),
    notes          TEXT
);

INSERT INTO ref_schedule_version (id, label, effective_from, source_id, is_default, notes) VALUES
    ('kemenkes_2024_amended_2026',
     'Kemenkes RI — Kepmenkes 1098/2024 jo. 1450/2026',
     '2026-11-30', 'S7', 1,
     'National programme default. Base schedule Kepmenkes 1098/2024 (S6) as amended by KMK 35/2025 (HPV only) and KMK 1450/2026 (S7, hexavalent at 2-3-4 months, catch-up rows revised). Caveat: the JDIH page records status Berlaku and 30 Nov 2026, but the served PDF carries a RANCANGAN (draft) watermark on every page; treat the hexavalent rows as in force per Kemenkes releases while keeping the documentary defect on record. School-age BIAS rows (5-7 years) are outside the 0-5 year tracker scope and are not seeded. Catch-up rows are in ref_catchup_rule.'),
    ('idai_2027',
     'IDAI 2027',
     '2026-11-30', 'S2', 0,
     'Professional recommendation (comparison + optional vaccines), published 30 Nov 2026. programme=0 on every row because this is not the national programme. Optional vaccines (influenza, varicella, hepatitis A, typhoid, dengue, MMR) are marked optional=1. IDAI 2027 chart rows for school ages are outside the 0-5 year tracker scope and are not seeded. IDAI does not publish a standalone catch-up table with minimum intervals; the Kemenkes annex table is the structured source. Continue-not-restart principle: S16/S17.');

-- ---------------------------------------------------------------------------
-- Scheduled doses
-- ---------------------------------------------------------------------------
CREATE TABLE ref_vaccine_dose (
    id             TEXT PRIMARY KEY,
    schedule_id    TEXT NOT NULL REFERENCES ref_schedule_version(id),
    vaccine_code   TEXT NOT NULL,
    dose_no        INTEGER NOT NULL CHECK (dose_no >= 0),
    age_min_days   INTEGER,
    age_min_months INTEGER,
    age_max_days   INTEGER,
    age_max_months INTEGER,
    age_label      TEXT NOT NULL,
    programme      INTEGER NOT NULL CHECK (programme IN (0, 1)),
    optional       INTEGER NOT NULL DEFAULT 0 CHECK (optional IN (0, 1)),
    route          TEXT,
    dose_text      TEXT,
    source_ref     TEXT NOT NULL,
    notes          TEXT,
    UNIQUE (schedule_id, vaccine_code, dose_no)
);

-- Kemenkes RI — infants (Annex 1.1) and baduta (Annex 1.2), as amended by
-- Kepmenkes 1450/2026. Age months are calendar months; only explicitly
-- day-bounded doses (HB-0 <24 h, bOPV dose 1 0-1 months) use day fields.
INSERT INTO ref_vaccine_dose
    (id, schedule_id, vaccine_code, dose_no, age_min_days, age_min_months, age_max_days, age_max_months, age_label, programme, optional, route, dose_text, source_ref, notes) VALUES
    ('k-hb-0', 'kemenkes_2024_amended_2026', 'hepb', 0, 0, NULL, 1, NULL,
     '< 24 jam', 1, 0, 'Intramuskular', '0,5 ml',
     'Kepmenkes 1098/2024 Annex 1.1 row 1 (Hepatitis B-0) + 1450/2026',
     'Hepatitis B birth dose within 24 hours.'),
    ('k-bcg-1', 'kemenkes_2024_amended_2026', 'bcg', 1, NULL, 1, NULL, NULL,
     '1 bulan', 1, 0, 'Intrakutan', '0,05 ml',
     'Kepmenkes 1098/2024 Annex 1.1 row 2 (BCG) + 1450/2026', NULL),
    ('k-bopv-1', 'kemenkes_2024_amended_2026', 'bopv', 1, 0, 1, NULL, 1,
     '0-1 bulan', 1, 0, 'Oral', '2 tetes',
     'Kepmenkes 1098/2024 Annex 1.1 row 3 (b-OPV) + 1450/2026',
     'Annex prints 0-1 bulan: the earliest day is 0 (age_min_days) but the scheduled visit is at 1 month (research report section 2.4), so age_min_months=1 sets the due date.'),
    ('k-bopv-2', 'kemenkes_2024_amended_2026', 'bopv', 2, NULL, 2, NULL, NULL,
     '2 bulan', 1, 0, 'Oral', '2 tetes',
     'Kepmenkes 1098/2024 Annex 1.1 row 3 (b-OPV) + 1450/2026', NULL),
    ('k-bopv-3', 'kemenkes_2024_amended_2026', 'bopv', 3, NULL, 3, NULL, NULL,
     '3 bulan', 1, 0, 'Oral', '2 tetes',
     'Kepmenkes 1098/2024 Annex 1.1 row 3 (b-OPV) + 1450/2026', NULL),
    ('k-bopv-4', 'kemenkes_2024_amended_2026', 'bopv', 4, NULL, 4, NULL, NULL,
     '4 bulan', 1, 0, 'Oral', '2 tetes',
     'Kepmenkes 1098/2024 Annex 1.1 row 3 (b-OPV) + 1450/2026', NULL),
    ('k-hexa-1', 'kemenkes_2024_amended_2026', 'dpthbhibipv', 1, NULL, 2, NULL, NULL,
     '2 bulan', 1, 0, 'Intramuskular', '0,5 ml',
     'Kepmenkes 1098/2024 Annex 1.1 row 4 (DPT-HB-Hib-IPV, Heksavalen) + 1450/2026',
     'Hexavalent combines DPT-HB-Hib with IPV; from 2026 it replaces separate pentavalent + IPV at 2-3-4 months.'),
    ('k-hexa-2', 'kemenkes_2024_amended_2026', 'dpthbhibipv', 2, NULL, 3, NULL, NULL,
     '3 bulan', 1, 0, 'Intramuskular', '0,5 ml',
     'Kepmenkes 1098/2024 Annex 1.1 row 4 (DPT-HB-Hib-IPV, Heksavalen) + 1450/2026',
     'Hexavalent combines DPT-HB-Hib with IPV.'),
    ('k-hexa-3', 'kemenkes_2024_amended_2026', 'dpthbhibipv', 3, NULL, 4, NULL, NULL,
     '4 bulan', 1, 0, 'Intramuskular', '0,5 ml',
     'Kepmenkes 1098/2024 Annex 1.1 row 4 (DPT-HB-Hib-IPV, Heksavalen) + 1450/2026',
     'Hexavalent combines DPT-HB-Hib with IPV.'),
    ('k-pcv-1', 'kemenkes_2024_amended_2026', 'pcv', 1, NULL, 2, NULL, NULL,
     '2 bulan', 1, 0, 'Intramuskular', '0,5 ml',
     'Kepmenkes 1098/2024 Annex 1.1 row 5 (PCV) + 1450/2026', NULL),
    ('k-pcv-2', 'kemenkes_2024_amended_2026', 'pcv', 2, NULL, 3, NULL, NULL,
     '3 bulan', 1, 0, 'Intramuskular', '0,5 ml',
     'Kepmenkes 1098/2024 Annex 1.1 row 5 (PCV) + 1450/2026', NULL),
    ('k-rv-1', 'kemenkes_2024_amended_2026', 'rv', 1, NULL, 2, NULL, NULL,
     '2 bulan', 1, 0, 'Oral', '5 tetes',
     'Kepmenkes 1098/2024 Annex 1.1 row 6 (RV) + 1450/2026', NULL),
    ('k-rv-2', 'kemenkes_2024_amended_2026', 'rv', 2, NULL, 3, NULL, NULL,
     '3 bulan', 1, 0, 'Oral', '5 tetes',
     'Kepmenkes 1098/2024 Annex 1.1 row 6 (RV) + 1450/2026', NULL),
    ('k-rv-3', 'kemenkes_2024_amended_2026', 'rv', 3, NULL, 4, NULL, NULL,
     '4 bulan', 1, 0, 'Oral', '5 tetes',
     'Kepmenkes 1098/2024 Annex 1.1 row 6 (RV) + 1450/2026',
     'Dose 3 must be given no later than 6 months 29 days (212 days) of age.'),
    ('k-mr-1', 'kemenkes_2024_amended_2026', 'mr', 1, NULL, 9, NULL, NULL,
     '9 bulan', 1, 0, 'Subkutan', '0,5 ml',
     'Kepmenkes 1098/2024 Annex 1.1 row 7 (Campak Rubela (MR)) + 1450/2026', NULL),
    ('k-je-1', 'kemenkes_2024_amended_2026', 'je', 1, NULL, 10, NULL, NULL,
     '10 bulan', 1, 1, 'Subkutan', '0,5 ml',
     'Kepmenkes 1098/2024 Annex 1.1 row 8 (JE) + 1450/2026',
     'hanya di daerah endemis (only in certain areas). Route printed as Subkutan in 1450/2026 (the 2024 base text printed Intramuskular).'),
    ('k-pcv-3', 'kemenkes_2024_amended_2026', 'pcv', 3, NULL, 12, NULL, NULL,
     '12 bulan', 1, 0, 'Intramuskular', '0,5 ml',
     'Kepmenkes 1098/2024 Annex 1.2 row 1 (PCV) + 1450/2026', NULL),
    ('k-dpthib-4', 'kemenkes_2024_amended_2026', 'dpthib', 4, NULL, 18, NULL, NULL,
     '18 bulan', 1, 0, 'Intramuskular', '0,5 ml',
     'Kepmenkes 1098/2024 Annex 1.2 row 2 (Vaksin yang mengandung DPT) + 1450/2026',
     'Pentavalen DPT-HB-Hib diutamakan at 18 months; heksavalen DPT-HB-Hib-IPV may be used if pentavalent is unavailable.'),
    ('k-mr-2', 'kemenkes_2024_amended_2026', 'mr', 2, NULL, 18, NULL, NULL,
     '18 bulan', 1, 0, 'Subkutan', '0,5 ml',
     'Kepmenkes 1098/2024 Annex 1.2 row 3 (Campak Rubela (MR)) + 1450/2026', NULL);

-- IDAI 2027 — programme antigens (programme=0: this is a professional
-- recommendation, not the national programme) and the optional set (optional=1).
INSERT INTO ref_vaccine_dose
    (id, schedule_id, vaccine_code, dose_no, age_min_days, age_min_months, age_max_days, age_max_months, age_label, programme, optional, route, dose_text, source_ref, notes) VALUES
    ('i-hb-0', 'idai_2027', 'hepb', 0, 0, NULL, 1, NULL,
     'Lahir (<24 jam)', 0, 0, 'Intramuskular', '0,5 ml',
     'IDAI 2027 §4.2 Hepatitis B; §4.3 chart (Lahir)',
     'Immediately after birth, before 24 hours, preceded by vitamin K1 at least 30 minutes earlier. Infants <2000 g: postpone to 1 month or discharge unless mother HBsAg-positive.'),
    ('i-bcg-1', 'idai_2027', 'bcg', 1, NULL, 0, NULL, 1,
     'Lahir–<1 bulan', 0, 0, 'Intrakutan', NULL,
     'IDAI 2027 §4.2 BCG; §4.3 chart (1 bulan)',
     'Immediately after birth or before 1 month of age. If given at >=3 months, tuberculin test first.'),
    ('i-bopv-1', 'idai_2027', 'bopv', 1, NULL, 0, NULL, NULL,
     'Lahir', 0, 0, 'Oral', NULL,
     'IDAI 2027 §4.2 Polio; §4.3 chart (Lahir)',
     'bOPV at discharge/birth, then with hexavalent at 2, 3, 4 months.'),
    ('i-bopv-2', 'idai_2027', 'bopv', 2, NULL, 2, NULL, NULL,
     '2 bulan', 0, 0, 'Oral', NULL,
     'IDAI 2027 §4.2 Polio; §4.3 chart (2, 3, 4)', NULL),
    ('i-bopv-3', 'idai_2027', 'bopv', 3, NULL, 3, NULL, NULL,
     '3 bulan', 0, 0, 'Oral', NULL,
     'IDAI 2027 §4.2 Polio; §4.3 chart (2, 3, 4)', NULL),
    ('i-bopv-4', 'idai_2027', 'bopv', 4, NULL, 4, NULL, NULL,
     '4 bulan', 0, 0, 'Oral', NULL,
     'IDAI 2027 §4.2 Polio; §4.3 chart (2, 3, 4)', NULL),
    ('i-ipv-1', 'idai_2027', 'ipv', 1, NULL, 4, NULL, NULL,
     '4 bulan', 0, 0, 'Intramuskular', '0,5 ml',
     'IDAI 2027 §4.2 Polio; §4.3 chart (IPV 4, 9)',
     'IDAI retains the pre-hexavalent IPV at 4 and 9 months, minimum 2 IPV doses. On hexavalent (DTP-HB-Hib-IPV) the IPV component is given at 2, 3, 4 months and bOPV is still given at birth plus with hexavalent 3 times.'),
    ('i-ipv-2', 'idai_2027', 'ipv', 2, NULL, 9, NULL, NULL,
     '9 bulan', 0, 0, 'Intramuskular', '0,5 ml',
     'IDAI 2027 §4.2 Polio; §4.3 chart (IPV 4, 9)',
     'No 9-month stand-alone IPV under the hexavalent Kemenkes schedule; see the hexavalent note on dose 1.'),
    ('i-dpt-1', 'idai_2027', 'dpt', 1, NULL, 2, NULL, NULL,
     '2 bulan', 0, 0, 'Intramuskular', NULL,
     'IDAI 2027 §4.2 DTP; §4.3 chart (2, 3, 4)',
     'DPTa/heksavalen. IDAI allows 2, 3, 4 months or the alternative 2, 4, 6 months; may start from 6 weeks.'),
    ('i-dpt-2', 'idai_2027', 'dpt', 2, NULL, 3, NULL, NULL,
     '3 bulan', 0, 0, 'Intramuskular', NULL,
     'IDAI 2027 §4.2 DTP; §4.3 chart (2, 3, 4)',
     'DPTa/heksavalen; alternative schedule 2, 4, 6 months.'),
    ('i-dpt-3', 'idai_2027', 'dpt', 3, NULL, 4, NULL, NULL,
     '4 bulan', 0, 0, 'Intramuskular', NULL,
     'IDAI 2027 §4.2 DTP; §4.3 chart (2, 3, 4)',
     'DPTa/heksavalen; alternative schedule 2, 4, 6 months.'),
    ('i-dpt-4', 'idai_2027', 'dpt', 4, NULL, 18, NULL, NULL,
     '18 bulan', 0, 0, 'Intramuskular', NULL,
     'IDAI 2027 §4.2 DTP; §4.3 chart (booster 18 bulan)',
     'First booster. Later boosters at 5-7 years and 10-18 years are outside the 0-5 year tracker scope.'),
    ('i-pcv-1', 'idai_2027', 'pcv', 1, NULL, 2, NULL, NULL,
     '2 bulan', 0, 0, 'Intramuskular', NULL,
     'IDAI 2027 §4.2 PCV; §4.3 chart (2, 4, 6)', NULL),
    ('i-pcv-2', 'idai_2027', 'pcv', 2, NULL, 4, NULL, NULL,
     '4 bulan', 0, 0, 'Intramuskular', NULL,
     'IDAI 2027 §4.2 PCV; §4.3 chart (2, 4, 6)', NULL),
    ('i-pcv-3', 'idai_2027', 'pcv', 3, NULL, 6, NULL, NULL,
     '6 bulan', 0, 0, 'Intramuskular', NULL,
     'IDAI 2027 §4.2 PCV; §4.3 chart (2, 4, 6)', NULL),
    ('i-pcv-4', 'idai_2027', 'pcv', 4, NULL, 12, NULL, 15,
     '12-15 bulan', 0, 0, 'Intramuskular', NULL,
     'IDAI 2027 §4.2 PCV; §4.3 chart (booster 12-15 bulan)',
     'Booster at 12-15 months. National programme uses PCV at 2, 3, 12 months (PCV13).'),
    ('i-rv-1', 'idai_2027', 'rv', 1, NULL, 2, NULL, NULL,
     '2 bulan', 0, 0, 'Oral', NULL,
     'IDAI 2027 §4.2 Rotavirus; §4.3 chart (2, 4, 6)',
     'RV1 monovalent: 2 doses, first at 6-12 weeks, >=4-week interval, last by 24 weeks. RV5 pentavalent: 3 doses, first at 6-12 weeks, 4-10-week intervals, last by 32 weeks.'),
    ('i-rv-2', 'idai_2027', 'rv', 2, NULL, 4, NULL, NULL,
     '4 bulan', 0, 0, 'Oral', NULL,
     'IDAI 2027 §4.2 Rotavirus; §4.3 chart (2, 4, 6)',
     'Upper age limit depends on product: RV1 last dose by 24 weeks, RV5 last dose by 32 weeks.'),
    ('i-rv-3', 'idai_2027', 'rv', 3, NULL, 6, NULL, NULL,
     '6 bulan', 0, 0, 'Oral', NULL,
     'IDAI 2027 §4.2 Rotavirus; §4.3 chart (dose 3 RV5 at 6 bulan)',
     'RV5 third dose at 6 months only (RV1 is a 2-dose series, last by 24 weeks). National programme: 3 doses at 2, 3, 4 months, third no later than 6 months 29 days.'),
    ('i-mr-1', 'idai_2027', 'mr', 1, NULL, 9, NULL, NULL,
     '9 bulan', 0, 0, 'Subkutan', NULL,
     'IDAI 2027 §4.2 MR/MMR; §4.3 chart (9 bulan)', NULL),
    ('i-mr-2', 'idai_2027', 'mr', 2, NULL, 15, NULL, 18,
     '15-18 bulan', 0, 0, 'Subkutan', NULL,
     'IDAI 2027 §4.2 MR/MMR; §4.3 chart (15-18 bulan)',
     'National programme gives dose 2 at 18 months; IDAI adds a third dose at 5-7 years, outside this tracker scope.'),
    -- IDAI JE: conditional on endemic residence / >=1 month travel to an endemic
    -- area; flagged optional so it never enters the due list.
    ('i-je-1', 'idai_2027', 'je', 1, NULL, 9, NULL, NULL,
     '9 bulan (daerah endemis)', 0, 1, 'Subkutan', NULL,
     'IDAI 2027 §4.2 JE; §4.3 chart (JE at 9 bulan)',
     'Dosis pertama mulai usia 9 bulan: endemic residence or >=1 month travel to an endemic area. Kemenkes programme puts JE at 10 months.'),
    ('i-je-2', 'idai_2027', 'je', 2, NULL, 24, NULL, NULL,
     '24 bulan (booster)', 0, 1, 'Subkutan', NULL,
     'IDAI 2027 §4.2 JE; §4.3 chart (dose 2 at 24)',
     'Booster 1-2 years later for residents of endemic areas only.'),
    -- IDAI optional ("pilihan") vaccines: not in the 14-antigen national programme.
    ('i-influenza-1', 'idai_2027', 'influenza', 1, NULL, 6, NULL, NULL,
     '≥6 bulan (tahunan)', 0, 1, 'Intramuskular', NULL,
     'IDAI 2027 §4.2 Influenza',
     'From 6 months, annual. First-ever vaccination at 6 months-8 years: 2 doses 4 weeks apart, then 1 dose annually. Trivalent vaccine recommended.'),
    ('i-varicella-1', 'idai_2027', 'varicella', 1, NULL, 12, NULL, NULL,
     '≥12 bulan', 0, 1, 'Subkutan', NULL,
     'IDAI 2027 §4.2 Varicella',
     'From 12 months. Ages 1-12 years: MSD 2 doses 3 months apart; BF 1 dose; Sinovax 1-2 doses.'),
    ('i-hepa-1', 'idai_2027', 'hepa', 1, NULL, 12, NULL, NULL,
     '≥12 bulan', 0, 1, 'Intramuskular', NULL,
     'IDAI 2027 §4.2 Hepatitis A',
     '2 doses starting at 12 months; minimum interval 6 months between doses.'),
    ('i-hepa-2', 'idai_2027', 'hepa', 2, NULL, 18, NULL, NULL,
     '18 bulan (≥6 bulan setelah dosis 1)', 0, 1, 'Intramuskular', NULL,
     'IDAI 2027 §4.2 Hepatitis A',
     'Second dose at least 6 months after the first.'),
    ('i-typhoid-1', 'idai_2027', 'typhoid', 1, NULL, 24, NULL, NULL,
     '≥24 bulan', 0, 1, 'Intramuskular', NULL,
     'IDAI 2027 §4.2 Typhoid',
     'Polysaccharide from 2 years, repeated every 3 years; TCV from 2 years, repeated at 5 years if given before 2 years.'),
    ('i-dengue-1', 'idai_2027', 'dengue', 1, NULL, 48, NULL, NULL,
     '≥48 bulan (4 tahun)', 0, 1, 'Subkutan', NULL,
     'IDAI 2027 §4.2 Dengue',
     '2 doses from 4 years, 3-month interval; no pre-vaccination serology.'),
    ('i-dengue-2', 'idai_2027', 'dengue', 2, NULL, 51, NULL, NULL,
     '51 bulan (3 bulan setelah dosis 1)', 0, 1, 'Subkutan', NULL,
     'IDAI 2027 §4.2 Dengue',
     'Second dose 3 months after the first.'),
    ('i-mmr-1', 'idai_2027', 'mmr', 1, NULL, 9, NULL, NULL,
     '9 bulan (kondisional) atau 12 bulan', 0, 1, 'Subkutan', NULL,
     'IDAI 2027 §4.2 MR/MMR',
     'Alternative to MR. MMR (GSK) from 9 months only if MR is unavailable, outbreak, or endemic area; MMR (MSD) from 12 months.'),
    ('i-mmr-2', 'idai_2027', 'mmr', 2, NULL, 15, NULL, 18,
     '15-18 bulan', 0, 1, 'Subkutan', NULL,
     'IDAI 2027 §4.2 MR/MMR',
     'Alternative to MR dose 2 at 15-18 months.');

-- ---------------------------------------------------------------------------
-- Catch-up rules (Kepmenkes 1098/2024 Annex section 7 as revised by 1450/2026)
-- ---------------------------------------------------------------------------
CREATE TABLE ref_catchup_rule (
    id               INTEGER PRIMARY KEY,
    schedule_id      TEXT NOT NULL REFERENCES ref_schedule_version(id),
    vaccine_code     TEXT NOT NULL,
    min_interval_days INTEGER,
    max_age_days     INTEGER,
    max_age_months   INTEGER,
    max_doses        INTEGER,
    source_ref       TEXT NOT NULL,
    notes            TEXT
);

INSERT INTO ref_catchup_rule
    (schedule_id, vaccine_code, min_interval_days, max_age_days, max_age_months, max_doses, source_ref, notes) VALUES
    ('kemenkes_2024_amended_2026', 'bcg', NULL, NULL, 11, 1,
     'Kepmenkes 1450/2026 Annex section 7 (BCG)',
     '1 dose; paling lambat usia 11 bulan (< 1 tahun).'),
    ('kemenkes_2024_amended_2026', 'bopv', 28, NULL, NULL, 4,
     'Kepmenkes 1450/2026 Annex section 7 (OPV)',
     '4 doses; interval minimal antar dosis 4 minggu pada setiap strata usia.'),
    ('kemenkes_2024_amended_2026', 'ipv', 120, NULL, NULL, 2,
     'Kepmenkes 1450/2026 Annex section 7 (IPV)',
     '2 doses; interval minimal antar dosis 4 bulan.'),
    ('kemenkes_2024_amended_2026', 'dpthbhibipv', 28, NULL, NULL, 3,
     'Kepmenkes 1450/2026 Annex section 7 (DPT-HB-Hib-IPV, Heksavalen)',
     '3 doses. Bayi (0-11 bulan): interval minimal antar dosis 4 minggu. Balita (12-59 bulan): dosis pertama-kedua 1 bulan, dosis kedua-ketiga 6 bulan.'),
    ('kemenkes_2024_amended_2026', 'dpthib', NULL, NULL, NULL, 1,
     'Kepmenkes 1450/2026 Annex section 7 (Vaksin yang mengandung DPT)',
     '1 dose; interval minimal 12 bulan setelah dosis ketiga DPT-HB-Hib-IPV (Heksavalen).'),
    ('kemenkes_2024_amended_2026', 'mr', NULL, NULL, NULL, 2,
     'Kepmenkes 1450/2026 Annex section 7 (Campak Rubela)',
     'Bayi: segera saat datang ke tempat pelayanan. Balita: 2 dosis, interval minimal antara dosis pertama dan kedua 6 bulan.'),
    ('kemenkes_2024_amended_2026', 'pcv', NULL, NULL, NULL, 3,
     'Kepmenkes 1450/2026 Annex section 7 (PCV)',
     'Bayi: 2 dosis pada usia bayi ditambah 1 dosis pada usia >12 bulan; interval dosis 1-2 = 4 minggu, dosis 2-3 = 8 minggu. Balita 12-24 bulan: 2 dosis interval minimal 8 minggu; >24-59 bulan: 1 dosis.'),
    ('kemenkes_2024_amended_2026', 'rv', 28, 212, NULL, 3,
     'Kepmenkes 1450/2026 Annex section 7 (Rotavirus)',
     '3 doses; interval minimal antar dosis 4 minggu sampai sebelum usia 7 bulan; dosis ketiga paling lambat usia 6 bulan 29 hari (212 hari).'),
    ('kemenkes_2024_amended_2026', 'je', NULL, NULL, NULL, 1,
     'Kepmenkes 1450/2026 Annex section 7 (JE)',
     '1 dose; hanya di daerah endemis.');

-- ---------------------------------------------------------------------------
-- Recorded immunisation detail (one row per immunization event)
-- ---------------------------------------------------------------------------
CREATE TABLE immunization (
    event_id    TEXT PRIMARY KEY REFERENCES events(id) ON DELETE CASCADE,
    vaccine_code TEXT NOT NULL,
    dose_no     INTEGER NOT NULL CHECK (dose_no >= 0),
    schedule_id TEXT REFERENCES ref_schedule_version(id),
    off_schedule INTEGER NOT NULL DEFAULT 0 CHECK (off_schedule IN (0, 1)),
    facility    TEXT,
    batch_no    TEXT,
    route       TEXT,
    site        TEXT,
    provider    TEXT
);
