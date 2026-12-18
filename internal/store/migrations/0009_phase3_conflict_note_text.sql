-- 0009_phase3_conflict_note_text.sql — parent-facing rewording of the Indonesian
-- conflict notes on guidance cards 9–12.
--
-- 0008 introduced ref_guidance.conflict_note_id but its Indonesian text carried
-- research-report phrasing and internal paths. This migration replaces it with
-- natural parent-facing wording; the 0008 migration itself stays immutable.

UPDATE ref_guidance SET conflict_note_id = 'IDAI (2011) menganjurkan suplementasi besi rutin untuk bayi: 2 mg/kg/hari untuk bayi cukup bulan sejak usia 4 bulan sampai 2 tahun, atau 3 mg/kg/hari untuk bayi berat lahir rendah/prematur sejak usia 1 bulan sampai 2 tahun. Kemenkes belum menjalankan program suplementasi besi rutin untuk semua bayi; tablet tambah darah (TTD) di Buku KIA ditujukan untuk ibu dan remaja putri. IDAI (2017) menilai efektivitasnya masih perlu diteliti. Pemberian suplemen mengikuti anjuran tenaga kesehatan; program nasional tetap menjadi acuan utama.' WHERE id IN (9, 10);

UPDATE ref_guidance SET conflict_note_id = 'Panduan IDAI sendiri saling bertentangan: artikel IDAI 2016 menganjurkan vitamin D 400 IU/hari untuk usia 0–12 bulan dan 600 IU/hari di atas 12 bulan, sedangkan artikel IDAI 2017 menyatakan bukti belum cukup untuk menganjurkan suplementasi vitamin D rutin pada anak Indonesia. Keduanya bukan program Kemenkes, dan Buku KIA 2024 tidak mencantumkan vitamin D rutin. Pemberian suplemen mengikuti anjuran tenaga kesehatan.' WHERE id IN (11, 12);
