# Reference data and sources

The immunisation schedules, developmental milestones, checkup rows, guidance
cards and WHO growth tables in this repository are a **dated snapshot**
(researched 2026-12-18) of published guidance. They are citations for a record
keeper, not clinical advice. Schedules change: check the official source or a
clinician before acting on a row.

The reference seed lives as JSON data files under `seed/` (one file per domain,
rows in primary-key order, every column present, explicit `null` for NULL).
`seed/reference_seed.sql` is the generated canonical SQL snapshot and
`seed/SHA256SUMS` pins the JSON files. Migrations under
`internal/store/migrations/` stay immutable: `0001`–`0011` include the original
seed, `0012` adds the `S_WHO_GROWTH` row, `0013` adds the structured
provenance fields (schema 13) and `0014` adds the `applicable_if` tags plus the
`S_IDAI_IRON` source row and IDAI iron guidance card 13 (schema 14). From schema
12 on new reference changes go through the seed files plus an immutable
delta/schema migration.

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

## Source references and provenance

Every reference row in `ref_milestone`, `ref_checkup` and `ref_guidance` carries
three complementary provenance fields:

| Field | Meaning |
|---|---|
| `ref_source_id` | Document identity: foreign key to `ref_source(id)` (title, publisher, issued, canonical `url`, `retrieved_at`, `sha256`, `notes`). |
| `source_locator` | The mechanical pinpoint inside the cited document — page, item or section — short and repeatable; not a copy of the full citation. |
| `source_ref` | Human-readable citation prose naming the document and the research report pointer. Preserved as written; it is not parsed at runtime. |

`source_locator` backfill rules (applied identically by migration
`0013_provenance_fields.sql` and the seed JSON; `source_locator` is
`NOT NULL DEFAULT ''` with the backfill leaving no empty values):

* `ref_milestone`: the substring of `source_ref` after the first `", "`, dropping
  the leading document name — e.g. `CDC LTSAE milestone checklist, 2 bulan,
  Social/Emotional, butir 1 (hal. 1)` → `2 bulan, Social/Emotional, butir 1
  (hal. 1)`, and `Permenkes 66/2014, Lampiran KPSP, umur 3 bulan, butir 1
  (hal. 172)` → `Lampiran KPSP, umur 3 bulan, butir 1 (hal. 172)`. A row with no
  `", "` falls back to the full `source_ref` trimmed.
* `ref_checkup` and `ref_guidance`: the research-report pointer at the start of
  `source_ref`, i.e. the text before the first `" ("` when the value starts with
  `research/` — e.g. `research/us-cdc-aap.md §1` or
  `research/indonesia-guidelines.md §8.4 and §10.11`. A row without a `research/`
  prefix or `" ("` falls back to the full `source_ref` trimmed.

**Canonical URL rule.** `ref_source.url` holds one canonical URL per document:
the copy that was read and hashed. Mirrors are recorded in `ref_source.notes`,
not in `url`. For example `S_KPSP.url` is the IPANI copy of Permenkes 66/2014
that was read and hashed; the `platform.who.int` copy is a mirror noted in
`S_KPSP.notes` and in `research/indonesia-guidelines.md` (S23). The provenance
test checks that every `ref_source.url` is a valid `http`/`https` URL, that all
normalised URLs (lowercase scheme+host, no fragment, no trailing slash) are
unique, and that when a reference row embeds a URL in `source_ref` it either
matches that row's own canonical URL or is one of the explicitly listed
secondary-document URLs — the rule that catches the KPSP mirror conflict.

**sha256 policy.** `ref_source.sha256` is a 64-character lowercase hex hash only
when a byte copy was fetched and verified; otherwise it is `NULL` and
`ref_source.notes` must contain an explicit clause of the form
`sha256 NULL — no fetched source file was hashed: <short reason>` (compiled from
the research report, URL landing page only, operational regulation read online,
or per-workbook hashes recorded elsewhere). `S_CDC` and `S_KPSP` carry hashes.
The provenance test enforces both the 64-hex shape and the clause on every NULL
row.

## Applicability tags (`applicable_if`)

`ref_checkup.applicable_if`, `ref_vaccine_dose.applicable_if` and
`ref_guidance.applicable_if` (schema 14) hold a comma-separated list of
conditional tags for rows whose cited source states a condition. The column is
`TEXT NOT NULL DEFAULT ''`; an empty string means the row applies
unconditionally. Tags are lowercase tokens from this fixed vocabulary — new tags
need a documentation update and a migration, never an ad-hoc token:

| Token | Meaning | Rows tagged in the seed | Source basis |
|---|---|---|---|
| `hexavalent_available` | Row assumes hexavalent DPT-HB-Hib-IPV is available | `ref_vaccine_dose` `k-hexa-1`, `k-hexa-2`, `k-hexa-3` (Kemenkes `dpthbhibipv` doses 1–3) | `research/indonesia-guidelines.md` §1.4, §2.4 — KMK 1450/2026 hexavalent at 2-3-4 months; pilot from Oct 2025 in 9 provinces, national launch 3 Dec 2026 |
| `hexavalent_fallback` | Row is the fallback where pentavalent is preferred and hexavalent may be used if pentavalent is unavailable | `ref_vaccine_dose` `k-dpthib-4` (Kemenkes `dpthib` dose 4 at 18 months) | Row notes: “Pentavalen DPT-HB-Hib diutamakan at 18 months; heksavalen DPT-HB-Hib-IPV may be used if pentavalent is unavailable.” (Kepmenkes 1098/2024 Annex 1.2 row 2 + 1450/2026; `research/indonesia-guidelines.md` §2.4, §4.4) |
| `district_prevalence` | Application/frequency depends on district prevalence | `ref_checkup` `kemenkes_deworm_12m` | `research/indonesia-guidelines.md` §8.4, §10.11 — frequency once/twice yearly depends on district prevalence (≥50% twice, 20–<50% once); row notes and `what_id`/`what_en` say so |
| `idai_only` | Professional-body recommendation, not a national programme | `ref_guidance` cards 11 and 12 (vitamin D), card 13 (IDAI iron) | `research/indonesia-guidelines.md` §8.6, §8.5 — no Kemenkes routine vitamin D or infant iron programme |
| `prescriber_dependent` | Give/decide only as advised by a clinician (used with `idai_only`) | `ref_guidance` cards 11, 12 and 13 | `research/indonesia-guidelines.md` §8.5, §8.6, §10.6, §10.7 — conflict notes; IDAI 2017 itself says effectiveness needs assessment |
| `risk_based` | Row applies only to risk-based use | none (reserved) | No seeded row restricts its whole applicability to risk-based use; risk assessments inside Bright Futures visit rows are visit content, not a row-level condition |

The `S_IDAI_IRON` row (`Rekomendasi IDAI — Suplementasi Besi untuk Anak`, IDAI
2011, page dated 22 Feb 2013, `research/indonesia-guidelines.md` §8.5 / S29)
backs guidance card 13 (`topic = iron`, ages 4–24 months): LBW/preterm
3 mg/kg/day from 1 month to 2 years, term infants 2 mg/kg/day from 4 months to
2 years, children 2–5 years 1 mg/kg/day twice weekly for 3 months, max infant
15 mg/day. Its `conflict_note`/`conflict_note_id` record the explicit
Kemenkes/IDAI divergence (no national routine infant iron programme; TTD is for
pregnant/postpartum women and adolescent girls; IDAI 2017 adds routine daily
supplementation from 6 months as an IDAI recommendation whose effectiveness
still needs assessment). The card carries `idai_only,prescriber_dependent` and
is not a government mandate.

**Surfacing.** Status outputs (`get_immunization_status`,
`get_checkup_status`, `get_guidance` and their CLI commands) include
`applicable_if` as a JSON array of tokens **only when non-empty** (omitted for
unconditional rows). MCP results carry the field automatically because they
serialise the same result structs. CLI human output never shows raw tokens; it
appends the short Indonesian parent-facing hint from one mapping
(`internal/applicability`), e.g. `(berlaku bila: heksavalen tersedia)` or
`(berlaku bila: rekomendasi IDAI, bukan program nasional, sesuai anjuran tenaga
kesehatan)`. The timeline tool does not carry applicability tags.

## Sources and reuse terms

The code is MIT (see `LICENSE`). The reference **content** stays under its
publishers' terms; check them before redistributing or commercialising a fork.

| Source | What it backs | Terms |
|---|---|---|
| WHO Child Growth Standards (2006, 2007) | `internal/growthdata/tables.json` LMS tables + `ref_source` `S_WHO_GROWTH` | WHO publications are CC BY-NC-SA 3.0 IGO per WHO's copyright policy, but the 2006/2007 reports print "All rights reserved" — the ambiguity is recorded in `research/who-growth-and-feeding.md`. Bundled as an adaptation for non-commercial use with attribution; the WHO logo is not used and WHO is not responsible for the adaptation. Commercial reuse needs WHO's permission. |
| CDC *Learn the Signs. Act Early.* (2022) | `ref_milestone` (`cdc2022`) | US federal government work |
| AAP Bright Futures 2025, AAP policy statements | `ref_checkup` (`bright_futures_2025`), AAP guidance cards | AAP copyright; cited by URL/DOI, not reproduced in bulk |
| Kemenkes RI regulations, Buku KIA 2024 | immunisation schedule, `ref_checkup` (`buku_kia_2024`), KPSP screening ages | Indonesian government publications; titles kept verbatim |
| IDAI schedules and articles | IDAI comparison schedule, vitamin D, IDAI iron card 13 and catch-up guidance | IDAI copyright; cited and paraphrased |

If in doubt about a reuse question, it is your call to verify — this table is a
map of the sources, not legal advice.

## Reference packs

A reference pack names which seeded reference sets a household uses when a status
call omits its own filter. Packs are seeded by `0010_reference_packs.sql`
(schema 10) in two tables: `ref_pack` (`id`, `label`, `is_default`) and
`ref_pack_member` (`pack_id`, `domain`, `ref_key`).

| Domain | `ref_key` means | Seeded `indonesia_default` member |
|---|---|---|
| `immunization` | `ref_schedule_version.id` | `kemenkes_2024_amended_2026` |
| `milestone` | `ref_milestone.source_set` | `kpsp` |
| `checkup` | `ref_checkup.source_set` | `buku_kia_2024` |
| `guidance` | `ref_guidance.ref_source_id`, or `*` for every source | `*` |

The seeded pack `indonesia_default` ("Indonesia — Kemenkes + KPSP + Buku KIA")
has `is_default = 1`. Selection precedence on every status tool:

1. An explicit domain argument (`schedule_id` on `get_immunization_status`;
   `source` on the other three) wins over everything else.
2. Otherwise the call's `pack` argument: `pack=<id>` selects that pack;
   `pack=all` (or `*`) merges every seeded source.
3. Otherwise the active pack: `NEWBORN_PACK` from the environment when set, else
   `SELECT id FROM ref_pack WHERE is_default = 1 ORDER BY id LIMIT 1`.

With no arguments, `get_milestone_status` returns KPSP only, `get_checkup_status`
returns Buku KIA 2024 only, and `get_guidance` returns cards from every source
(`*`). `get_immunization_status` evaluates the pack's schedule. On immunisation
`pack=all` means the DB default schedule (`is_default = 1`), because one schedule
is evaluated at a time; on the other tools `pack=all` reproduces the pre-pack
merged output. A domain a pack does not name is left unfiltered.

Unknown pack ids and unknown source values fail with `invalid_argument` and list
the valid values. All four status tools take `pack`; the CLI exposes `--pack`
and `--source` (`--schedule` for immunisation).

### Add a pack for another country

Example: a household outside Indonesia that wants CDC 2022 milestones, Bright
Futures 2025 checkups, AAP sleep guidance and the IDAI comparison immunisation
schedule. Add a migration (for example `0015_us_pack.sql`; applied migrations are
immutable; the pack row also belongs in `seed/packs.json`), then set
`NEWBORN_PACK=us_demo` or pass `pack=us_demo` per call:

```sql
INSERT INTO ref_pack (id, label, is_default) VALUES
    ('us_demo', 'US — IDAI immunisation + CDC 2022 + Bright Futures', 0);

INSERT INTO ref_pack_member (pack_id, domain, ref_key) VALUES
    ('us_demo', 'immunization', 'idai_2027'),
    ('us_demo', 'milestone', 'cdc2022'),
    ('us_demo', 'checkup', 'bright_futures_2025'),
    ('us_demo', 'guidance', 'S_AAP_SLEEP');
```

`immunization` can name any seeded `ref_schedule_version` (`kemenkes_2024_amended_2026`
or `idai_2027`); no US CDC immunisation schedule is seeded, so add the schedule
rows first if that is what you follow. `guidance` accepts one or more
`ref_source` ids, or `*` for every source. The pack does not delete Indonesian
rows: `pack=all` still returns every seeded source. To make a pack the default
without an environment variable, set `is_default = 1` on it and `0` on the old
one. Verified 2026-12-19 against schema 14 (`go test ./...` in
`golang:1.27-alpine` with zoneinfo mounted).

## Updating reference data

`seed/*.json` is the source of truth for the current reference state:
`ref_source.json`, `packs.json`, `immunization.json`, `milestones.json`,
`checkups.json` and `guidance.json`. Each row carries every column of its table
as a snake_case key, with explicit `null` for NULL, ordered by primary key.

1. **Edit the seed file.** Change or add the row in the matching `seed/*.json`
   file, cite the source URL and retrieval date in its `source_ref`, set
   `source_locator` to the pinpoint inside the cited document (milestone rule:
   text after the first `", "`; checkup/guidance rule: research-report pointer
   before the first `" ("` — see Source references and provenance). Set
   `applicable_if` on every row (`""` when unconditional, otherwise
   comma-separated tags from the fixed vocabulary above) and update the matching
   report in `research/` if the finding changed. Keep rows in primary-key order
   and include every column, using `null` for an absent value. In
   `ref_source.json`, set one canonical `url` (the copy read and hashed; mirrors
   go in `notes`) and either a verified 64-hex `sha256` or a `notes` clause
   `sha256 NULL — no fetched source file was hashed: <reason>`.
2. **Regenerate the snapshot.**
   `go run ./scripts/seedgen` rewrites `seed/reference_seed.sql` (canonical
   SQLite `INSERT`s in dependency order) and `seed/SHA256SUMS` (sorted
   `sha256sum` manifest of the JSON files). `go run ./scripts/seedgen -check`
   verifies both files match regeneration and exits non-zero on drift without
   writing.
3. **Add an immutable migration for existing databases.** Applied migrations
   are never edited. A new migration (`0015_…sql` onward) carries only the schema
   and/or delta rows needed to bring an already-migrated database to the new
   snapshot; reference changes are mirrored in the seed files. `0012_growth_source.sql`
   (adds `S_WHO_GROWTH`), `0013_provenance_fields.sql` (adds `source_locator`,
   resets `S_KPSP.url`, appends the sha256-NULL clauses) and
   `0014_applicability_and_idai_iron.sql` (adds `applicable_if`, inserts
   `S_IDAI_IRON` and card 13, backfills the applicability tags) are the
   data-carrying migrations that predate this workflow; the same rows/values are
   present in `seed/*.json` and the drift test enforces that.
4. **Run the tests.** `go test ./...` runs the drift test
   (`internal/store/seed_test.go`), which applies every migration to a fresh
   temporary database and compares every row and column of the nine reference
   tables with the seed files in both directions, plus the byte test that
   `seed/reference_seed.sql` and `seed/SHA256SUMS` match regeneration. It also
   checks the growth metadata agrees with the `S_WHO_GROWTH` row. The provenance
   tests (`internal/store/provenance_test.go`) check every reference row has a
   non-empty `source_locator` and source, canonical URLs are unique and match the
   prose rule, and every NULL `sha256` carries the written reason clause.

`seed/reference_seed.sql` is a reviewable, reproducible snapshot and is not
applied by the migrator. `seed/SHA256SUMS` has one line per JSON file in
`<sha256>  <filename>` format; regenerate it after every seed edit.

### Growth tables provenance

The WHO LMS tables live in `internal/growthdata/tables.json`, embedded at build
time (`//go:embed`) and parsed once at package init; a parse failure panics as a
build/data bug. The file carries both the 12 LMS tables (`weight_for_age`,
`length_for_age`, `bmi_for_age`, `head_for_age`, `weight_for_length`,
`weight_for_height` per sex) and its provenance: `source` with id
`S_WHO_GROWTH` (title, publisher, issued, url, licence, retrieved_at) and the
12 `workbooks` entries (`file`, `rows`, `sha256`). The matching `ref_source` row
is inserted by `0012_growth_source.sql` and appears in `seed/ref_source.json`;
its `sha256` is NULL because there is no single fetched source file — the
per-workbook hashes live in `tables.json`. `scripts/gen_growthdata.py` remains
the xlsx-to-rows provenance script for regenerating that JSON shape.

## Using another country's schedule

The seeded schedules are Indonesia-first and the active default pack is
`indonesia_default`. A non-Indonesian household adds its own reference rows and
a pack; the seed stays in the database and `pack=all` still returns it.

1. **Edit the seed files and add a migration.** Put the new rows in the matching
   `seed/*.json` files, run `go run ./scripts/seedgen`, and create
   `internal/store/migrations/0015_<name>.sql` (the next free number) with the
   delta rows for existing databases. Migration files are embedded
   (`//go:embed migrations/*.sql`) and applied in order, each in a transaction,
   recorded in `schema_migrations`. Never edit `0001`–`0014` or any applied
   migration; put every change in the new file.
2. **Add sources first.** Insert `ref_source` rows (`id`, `title`, `publisher`,
   `issued`, `url`, `license`, `retrieved_at`, `sha256`, `notes`). Use one
   canonical `url` per document (the copy read and hashed; mirrors go in
   `notes`), and give `notes` an explicit `sha256 NULL — no fetched source file
   was hashed: …` clause when `sha256` is NULL. Every reference row needs a
   non-empty `source_ref` text, a non-empty `source_locator` pinpoint and a
   `ref_source_id` foreign key naming its source.
3. **Immunisation.** Add a `ref_schedule_version` row for the new schedule, its
   doses in `ref_vaccine_dose` (unique per `schedule_id`, `vaccine_code`,
   `dose_no`; `vaccine_code` must be a lowercase slug of `a–z`, `0–9`, `_` or
   `-`), and any catch-up rules in `ref_catchup_rule`. An explicit `schedule_id`
   on `get_immunization_status` (or `--schedule` on the CLI) selects the new
   schedule immediately. To make it the default for a pack, list its id as the
   pack's `immunization` member (see Reference packs above). The DB default
   (`is_default = 1 ORDER BY id LIMIT 1`) is used when the pack has no
   immunisation member, for `pack=all`, and for `record_immunization` matching
   (an unmatched dose is stored with `off_schedule = 1`).
4. **Milestones.** Add rows to `ref_milestone` with a new `source_set`. The
   `source` filter accepts any seeded `source_set` (plus the alias
   `cdc` = `cdc2022` and `all`), so the new set is selectable immediately without
   a code change. Add the `source_set` to a pack's `milestone` member — or create
   a new pack — to make it the default.
5. **Checkups.** Add rows to `ref_checkup`. `get_checkup_status` filters by
   `source` (any seeded `source_set` or `all`) and by pack; add the new
   `source_set` to a pack's `checkup` member to select it by default. Each row
   must set `window_mode`: `'hours'` uses `age_min_hours`/`age_max_hours` as an
   inclusive hour window from the birth instant (and emits
   `window_start_at`/`window_end_at`), `'months'` uses
   `age_min_months`/`age_max_months` as a half-open month window, and `'tracker'`
   (the column default) has no source window: due at the nominal age
   (`age_min_hours` when set, else `age_min_months`, else `age_months`, else
   birth) and open until the next scheduled item of the same `source_set` and
   `kind` or `close_at_months` when set, labelled `tracker_convention`. The
   seeded Buku KIA hour-window rows declare `window_mode = 'hours'`; Bright
   Futures rows declare `'tracker'` (`bf_3_5d` is due at birth + 72 h via
   `age_min_hours`; `bf_5y` sets `close_at_months = 72`; the last KPSP band sets
   `close_at_months = 66`). Required columns include `code`, `source_set`,
   `kind`, `title`, `source_ref`, `source_locator` and `ref_source_id`; `what_id` and `why_id`
   hold Indonesian text and `what_en`/`why_en`/`title_en` the English siblings.
6. **Guidance.** Add rows to `ref_guidance`. `get_guidance` filters by `source`
   (a `ref_source` id or `all`) and by pack; a pack's `guidance` member is a
   `ref_source_id` or `*` for every source. `text_id` (Indonesian), `source_ref`
   and `source_locator` are required; `text_en` is optional. Set
   `applicable_if` on every guidance, checkup and vaccine-dose row (`""` when
   unconditional, otherwise tokens from the documented vocabulary); status
   outputs surface non-empty values as `applicable_if` and the CLI prints the
   parent-facing hint.
7. **Add the pack.** Insert one `ref_pack` row and one `ref_pack_member` row per
   domain (`immunization`, `milestone`, `checkup`, `guidance`). A domain you omit
   is unfiltered for that pack. Set `NEWBORN_PACK=<id>` or pass `pack=<id>` per
   call to use it.
8. **Removing seeded rows.** A new migration can delete rows that no recorded
   event references. Recorded milestones and checkups reference their reference
   rows (`milestone.milestone_code` → `ref_milestone.code`,
   `checkup.checkup_code` → `ref_checkup.code`, with foreign keys enforced), so a
   code already recorded cannot be deleted while that event exists. Guidance
   cards have no such reference.
9. **Tests.** Run `go test ./...` (or `make test`; CI runs `gofmt -l .`,
   `go vet ./...` and `go test ./...` on Go 1.27 with zoneinfo for
   `Asia/Jakarta`). Existing tests pin schema version 14, `ref_pack` = 1,
   `ref_pack_member` = 4, the seeded row counts (159/138/96/13), `ref_source` = 18,
   the `sha256` policy (`S_CDC`/`S_KPSP` carry 64-hex hashes; every other source
   has NULL plus the explicit reason clause in `notes`) and the
   schedule/dose/catch-up counts; update those assertions or keep the same
   conventions when adding rows.