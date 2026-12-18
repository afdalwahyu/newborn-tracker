-- 0008_phase3_data_fixes.sql — post-0007 corrections to phase-3 reference data.
--
-- 0007 is already applied on the live database, so these corrections live in a
-- new migration: add conflict_note_id to ref_guidance, restore the bf_3_5d
-- hour window from checkups.json (72–120 h), apply the Indonesian language
-- review wording fixes, and add Indonesian translations of the four conflict
-- notes (guidance cards 9–12).

ALTER TABLE ref_guidance ADD COLUMN conflict_note_id TEXT;

UPDATE ref_checkup SET age_min_hours = 72, age_max_hours = 120 WHERE code = 'bf_3_5d';

-- ---------------------------------------------------------------------------
-- CDC 2022 milestone Indonesian wording corrections
-- ---------------------------------------------------------------------------
UPDATE ref_milestone SET text_id = replace(text_id, 'Beri Ibu mainannya.', 'Beri saya mainannya.') WHERE code = 'cdc:15m:08';
UPDATE ref_milestone SET text_id = replace(text_id, 'Beri ke Ibu.', 'Beri ke saya.') WHERE code = 'cdc:18m:07';
UPDATE ref_milestone SET text_id = replace(text_id, 'Menggerakkan kedua tangan dan kedua kaki', 'Menggerakkan kedua lengan dan kedua kaki') WHERE code = 'cdc:02m:10';
UPDATE ref_milestone SET text_id = replace(text_id, 'bukan merangkak', 'bukan memanjat') WHERE code = 'cdc:24m:12';
UPDATE ref_milestone SET text_id = replace(text_id, 'Mengenal orang-orang yang dikenalnya', 'Mengenal orang-orang terdekat') WHERE code = 'cdc:06m:01';
UPDATE ref_milestone SET text_id = replace(text_id, 'Malu, lengket, atau takut pada orang asing', 'Malu, menempel pada orang dewasa, atau takut pada orang asing') WHERE code = 'cdc:09m:01';
UPDATE ref_milestone SET text_id = replace(text_id, 'Berbicara cukup jelas sehingga orang lain mengerti, sebagian besar waktu', 'Sebagian besar waktu, berbicara cukup jelas sehingga orang lain mengerti') WHERE code = 'cdc:36m:07';
UPDATE ref_milestone SET text_id = replace(text_id, 'Menangkap bola besar, sebagian besar waktu', 'Sebagian besar waktu dapat menangkap bola besar') WHERE code = 'cdc:48m:14';

-- ---------------------------------------------------------------------------
-- Checkup Indonesian wording corrections
-- ---------------------------------------------------------------------------
UPDATE ref_checkup SET what_id = replace(what_id, 'skrining darah, bilirubin, dan penyakit jantung bawaan kritis (oksigenasi nadi)', 'skrining tetes darah kering (blood spot), bilirubin, dan penyakit jantung bawaan kritis (oksimetri nadi)') WHERE code = 'bf_newborn';
UPDATE ref_checkup SET what_id = replace(what_id, 'lalu plot hasilnya di grafik KMS', 'lalu tandai hasilnya pada grafik KMS') WHERE code LIKE 'kemenkes_weigh_%';

-- ---------------------------------------------------------------------------
-- Guidance card Indonesian wording corrections
-- ---------------------------------------------------------------------------
UPDATE ref_guidance SET text_id = 'Lanjutkan menyusui hingga usia 2 tahun atau lebih, sesuai anjuran WHO.' WHERE id = 3;
UPDATE ref_guidance SET text_id = replace(text_id, 'setelah usia 3 tahun pakai sebesar kacang polong', 'setelah usia 3 tahun, gunakan pasta gigi sebesar kacang polong') WHERE id = 8;
UPDATE ref_guidance SET text_id = replace(text_id, 'bukan selimut longgar atau berbeban. Jangan biarkan tidur rutin di car seat, stroller, atau ayunan.', 'bukan selimut longgar atau selimut pemberat. Jangan biarkan bayi tidur rutin di kursi mobil, kereta dorong, atau ayunan.') WHERE id = 5;
UPDATE ref_guidance SET text_id = replace(text_id, 'dianjurkan dokter', 'dianjurkan tenaga kesehatan') WHERE id = 9;
UPDATE ref_guidance SET text_id = replace(text_id, 'sesuai anjuran dokter', 'sesuai anjuran tenaga kesehatan') WHERE id IN (11, 12);

-- ---------------------------------------------------------------------------
-- Indonesian translations of the four conflict notes (cards 9–12)
-- ---------------------------------------------------------------------------
UPDATE ref_guidance SET conflict_note_id = 'IDAI (2011) menganjurkan suplementasi besi rutin (bayi cukup bulan 2 mg/kg/hari dari usia 4 bulan sampai 2 tahun; BBLR/prematur 3 mg/kg/hari dari usia 1 bulan sampai 2 tahun), sedangkan Kemenkes tidak memiliki program suplementasi besi rutin nasional untuk semua bayi — besi (TTD) di Buku KIA ditujukan untuk ibu dan remaja putri; laporan menandai hal ini sebagai perbedaan Kemenkes/IDAI (research/indonesia-guidelines.md §8.5, §10.7). IDAI (2017) mencatat efektivitasnya masih perlu dinilai. Suplementasi bergantung pada tenaga kesehatan yang meresepkan; program nasional tetap menjadi acuan utama.' WHERE id IN (9, 10);

UPDATE ref_guidance SET conflict_note_id = 'Panduan IDAI sendiri saling bertentangan: artikel IDAI 2016 menganjurkan vitamin D 400 IU/hari untuk usia 0–12 bulan dan 600 IU/hari di atas 12 bulan, sedangkan artikel IDAI 2017 menyatakan bukti belum cukup untuk menganjurkan suplementasi vitamin D rutin bagi anak Indonesia; keduanya bukan program Kemenkes dan Buku KIA 2024 tidak memuat butir vitamin D rutin (research/indonesia-guidelines.md §8.6, §10.6). Laporkan sebagai bergantung pada tenaga kesehatan yang meresepkan.' WHERE id IN (11, 12);
