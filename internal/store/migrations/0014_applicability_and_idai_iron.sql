-- 0014_applicability_and_idai_iron.sql — conditional applicability tags and
-- the IDAI iron recommendation card (schema 14).
--
-- 1. Add ref_checkup.applicable_if, ref_vaccine_dose.applicable_if and
--    ref_guidance.applicable_if (TEXT NOT NULL DEFAULT ''), a comma-separated
--    list of tags from the fixed vocabulary documented in docs/REFERENCES.md:
--    hexavalent_available, hexavalent_fallback, district_prevalence,
--    idai_only, prescriber_dependent, risk_based. Empty means unconditional.
-- 2. Insert the S_IDAI_IRON source row (IDAI 2011 iron supplementation
--    recommendation, S29, research/indonesia-guidelines.md §8.5) with a NULL
--    sha256 and the explicit reason clause.
-- 3. Insert guidance card 13, the IDAI iron recommendation card (term 2 mg/kg
--    from 4 months, LBW/preterm 3 mg/kg from 1 month up to 2 years, 2–5 years
--    1 mg/kg twice weekly for 3 months, max infant 15 mg/day). It records the
--    Kemenkes/IDAI divergence in conflict_note and is not a national programme.
-- 4. Backfill applicable_if on the rows whose source states a condition:
--    kemenkes dpthbhibipv doses 1–3 (hexavalent_available), kemenkes dpthib
--    dose 4 (hexavalent_fallback: pentavalent preferred, hexavalent fallback),
--    kemenkes_deworm_12m (district_prevalence: frequency depends on district
--    prevalence), guidance cards 11/12 (vitamin D) and 13 (IDAI iron)
--    (idai_only,prescriber_dependent).
--
-- The same rows/values are present in seed/*.json; the drift test enforces it.

ALTER TABLE ref_checkup ADD COLUMN applicable_if TEXT NOT NULL DEFAULT '';
ALTER TABLE ref_vaccine_dose ADD COLUMN applicable_if TEXT NOT NULL DEFAULT '';
ALTER TABLE ref_guidance ADD COLUMN applicable_if TEXT NOT NULL DEFAULT '';

INSERT INTO ref_source (id, title, publisher, issued, url, license, retrieved_at, sha256, notes) VALUES
    ('S_IDAI_IRON',
     'Rekomendasi IDAI — Suplementasi Besi untuk Anak',
     'Ikatan Dokter Anak Indonesia (IDAI)',
     '2011 (page dated 22 Feb 2013)',
     'https://www.idai.or.id/wp-content/uploads/2013/02/Rekomendasi-IDAI_Suplemen-Zat-Besi.pdf',
     'IDAI copyright; cited and paraphrased',
     '2026-12-18',
     NULL,
     'Iron guidance card compiled from research/indonesia-guidelines.md section 8.5 (IDAI 2011, Rekomendasi IDAI — Suplementasi Besi untuk Anak, and IDAI 2017). The recommendation is professional-body guidance only; Kemenkes has no national routine infant iron programme. sha256 NULL — no fetched source file was hashed: compiled from the research report; no primary source file was fetched and hashed.');

INSERT INTO ref_guidance (id, topic, age_min_months, age_max_months, text_id, text_en,
    source_ref, conflict_note, ref_source_id, conflict_note_id, source_locator, applicable_if) VALUES
    (13, 'iron', 4, 24,
     'IDAI (2011) menganjurkan suplementasi besi rutin: bayi berat lahir rendah atau prematur 3 mg/kg/hari sejak usia 1 bulan sampai 2 tahun; bayi cukup bulan 2 mg/kg/hari sejak usia 4 bulan sampai 2 tahun; anak 2–5 tahun 1 mg/kg/hari dua kali seminggu selama 3 bulan. Dosis maksimal bayi 15 mg/hari. Ini rekomendasi IDAI, bukan program Kemenkes — berikan sesuai anjuran tenaga kesehatan.',
     'IDAI (2011) recommends routine iron supplementation: low-birth-weight or preterm infants 3 mg/kg/day from 1 month until 2 years; term infants 2 mg/kg/day from 4 months until 2 years; children 2–5 years 1 mg/kg/day twice weekly for 3 months. The maximum infant dose is 15 mg/day. This is an IDAI recommendation, not a Kemenkes programme — give as advised by a clinician.',
     'research/indonesia-guidelines.md §8.5 (IDAI 2011, https://www.idai.or.id/wp-content/uploads/2013/02/Rekomendasi-IDAI_Suplemen-Zat-Besi.pdf; IDAI 2017)',
     'IDAI (2011) recommends routine iron supplementation for infants, but Kemenkes has no national routine infant iron programme — Buku KIA''s iron (TTD) is for pregnant/postpartum women and adolescent girls; the report flags this as a Kemenkes/IDAI divergence (research/indonesia-guidelines.md §8.5, §10.7). IDAI (2017) itself describes routine daily supplementation from 6 months (3 months per year) as an IDAI recommendation whose effectiveness still needs assessment. Supplementation is prescriber-dependent and not a national programme; give only as advised by a clinician.',
     'S_IDAI_IRON',
     'IDAI (2011) menganjurkan suplementasi besi rutin untuk bayi, sedangkan Kemenkes belum menjalankan program suplementasi besi rutin untuk semua bayi — tablet tambah darah (TTD) di Buku KIA ditujukan untuk ibu hamil, ibu nifas, dan remaja putri. IDAI (2017) juga menyebut pemberian rutin setiap hari sejak usia 6 bulan selama 3 bulan setiap tahun sebagai rekomendasi IDAI yang efektivitasnya masih perlu dikaji. Pemberian suplemen mengikuti anjuran tenaga kesehatan dan bukan program nasional.',
     'research/indonesia-guidelines.md §8.5',
     'idai_only,prescriber_dependent');

UPDATE ref_vaccine_dose SET applicable_if = 'hexavalent_available'
    WHERE id IN ('k-hexa-1', 'k-hexa-2', 'k-hexa-3');
UPDATE ref_vaccine_dose SET applicable_if = 'hexavalent_fallback'
    WHERE id = 'k-dpthib-4';
UPDATE ref_checkup SET applicable_if = 'district_prevalence'
    WHERE code = 'kemenkes_deworm_12m';
UPDATE ref_guidance SET applicable_if = 'idai_only,prescriber_dependent'
    WHERE id IN (11, 12, 13);
