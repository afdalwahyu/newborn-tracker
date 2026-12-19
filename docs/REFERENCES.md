# Reference data and sources

The immunisation schedules, developmental milestones, checkup rows, guidance
cards and WHO growth tables in this repository are a **dated snapshot**
(researched 2026-12-18) of published guidance. They are citations for a record
keeper, not clinical advice. Schedules change: check the official source or a
clinician before acting on a row.

The migrations under `internal/store/migrations/` are the authoritative seed.
The seed JSON files used to build them were working files and are not shipped.

## Provenance reports

Every `source_ref` value in the seeded rows names one of three reports, shipped
in `research/` at the path the value cites:

| Report | Covers |
|---|---|
| `research/indonesia-guidelines.md` | Kemenkes KMK 1098/2024 and its amendments (HPV 2025, hexavalent 2026), Permenkes 12/2017, Buku KIA 2024, Permenkes 66/2014 (KPSP), catch-up rules, vitamin A, deworming, vitamin D (IDAI), KN/KF visits |
| `research/us-cdc-aap.md` | CDC 2022 developmental milestones, AAP Bright Futures 2025 periodicity schedule, AAP safe sleep / oral health / breastfeeding, warning signs |
| `research/who-growth-and-feeding.md` | WHO Child Growth Standards LMS tables and licence, z-score rules, corrected age, WHO infant feeding and postnatal care recommendations |

Each report carries its source URLs, access dates and an explicit list of what
could not be verified.

## Sources and reuse terms

The code is MIT (see `LICENSE`). The reference **content** stays under its
publishers' terms; check them before redistributing or commercialising a fork.

| Source | What it backs | Terms |
|---|---|---|
| WHO Child Growth Standards (2006, 2007) | `internal/growthdata` LMS tables | WHO publications are CC BY-NC-SA 3.0 IGO per WHO's copyright policy, but the 2006/2007 reports print "All rights reserved" — the ambiguity is recorded in `research/who-growth-and-feeding.md`. Bundled as an adaptation for non-commercial use with attribution; the WHO logo is not used and WHO is not responsible for the adaptation. Commercial reuse needs WHO's permission. |
| CDC *Learn the Signs. Act Early.* (2022) | `ref_milestone` (`cdc2022`) | US federal government work |
| AAP Bright Futures 2025, AAP policy statements | `ref_checkup` (`bright_futures_2025`), AAP guidance cards | AAP copyright; cited by URL/DOI, not reproduced in bulk |
| Kemenkes RI regulations, Buku KIA 2024 | immunisation schedule, `ref_checkup` (`buku_kia_2024`), KPSP screening ages | Indonesian government publications; titles kept verbatim |
| IDAI schedules and articles | IDAI comparison schedule, vitamin D and catch-up guidance | IDAI copyright; cited and paraphrased |

If in doubt about a reuse question, it is your call to verify — this table is a
map of the sources, not legal advice.

## Updating reference data

Applied migrations are immutable. To correct or extend reference data, add a
new migration (e.g. `0010_…sql`), cite the source URL and retrieval date in the
row's `source_ref`, update the matching report in `research/` if the finding
changed, and run the full test suite (it checks source traceability and the
reference row counts).

## Using another country's schedule

The seeded schedules are Indonesia-first and there is no country setting. A
non-Indonesian household adds its own reference rows; the seed stays in the
database.

1. **Add a migration.** Create `internal/store/migrations/0010_<name>.sql` (the
   next free number). Migration files are embedded (`//go:embed migrations/*.sql`)
   and applied in order, each in a transaction, recorded in `schema_migrations`.
   Never edit `0001`–`0009` or any applied migration; put every change in the new
   file.
2. **Add sources first.** Insert `ref_source` rows (`id`, `title`, `publisher`,
   `issued`, `url`, `license`, `retrieved_at`, `sha256`, `notes`). Every
   reference row needs a non-empty `source_ref` text and a `ref_source_id`
   foreign key naming its source.
3. **Immunisation.** Add a `ref_schedule_version` row for the new schedule, its
   doses in `ref_vaccine_dose` (unique per `schedule_id`, `vaccine_code`,
   `dose_no`; `vaccine_code` must be a lowercase slug of `a–z`, `0–9`, `_` or
   `-`), and any catch-up rules in `ref_catchup_rule`. An explicit `schedule_id`
   on `get_immunization_status` (or `--schedule` on the CLI) selects the new
   schedule immediately. To make it the default, set `is_default = 1` on the new
   row and clear `is_default` on the old one: the default is
   `is_default = 1 ORDER BY id LIMIT 1`, and `record_immunization` matches a dose
   against that default schedule (an unmatched dose is stored with
   `off_schedule = 1`).
4. **Milestones.** Add rows to `ref_milestone` with a new `source_set`. The
   `source` filter on `get_milestone_status` accepts only `cdc` or `kpsp`; a new
   `source_set` appears when the filter is omitted but cannot be selected by name
   without a code change.
5. **Checkups.** Add rows to `ref_checkup`. `get_checkup_status` loads every row
   and has no source filter (only `include_weigh`), so seeded Buku KIA and Bright
   Futures rows still appear. Rows with both `age_min_months` and
   `age_max_months` get a source window for any `source_set`; hour windows
   (`age_min_hours`/`age_max_hours`) are honoured only when `source_set =
   'buku_kia_2024'`, otherwise the row falls back to the `tracker_convention`
   window. Required columns include `code`, `source_set`, `kind`, `title`,
   `source_ref` and `ref_source_id`; `what_id` and `why_id` hold Indonesian text
   and `what_en`/`why_en`/`title_en` the English siblings.
6. **Guidance.** Add rows to `ref_guidance`. `get_guidance` selects by age only
   and has no origin filter, so seeded cards remain. `text_id` (Indonesian) and
   `source_ref` are required; `text_en` is optional.
7. **Removing seeded rows.** A new migration can delete rows that no recorded
   event references. Recorded milestones and checkups reference their reference
   rows (`milestone.milestone_code` → `ref_milestone.code`,
   `checkup.checkup_code` → `ref_checkup.code`, with foreign keys enforced), so a
   code already recorded cannot be deleted while that event exists. Guidance
   cards have no such reference.
8. **Tests.** Run `go test ./...` (or `make test`; CI runs `gofmt -l .`,
   `go vet ./...` and `go test ./...` on Go 1.27 with zoneinfo for
   `Asia/Jakarta`). Existing tests pin schema version 9, the seeded row counts
   (159/138/96/12), `ref_source` = 16, the `sha256` convention (`sha256` is NULL on
   every source except `S_CDC`/`S_KPSP`) and the schedule/dose/catch-up counts;
   update those assertions or keep the same conventions when adding rows.
