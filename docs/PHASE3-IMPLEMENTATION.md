# Phase 3 implementation note — milestones, checkups, guidance

Schema 9, 16 MCP tools (11 existing unchanged + 5 new). Migration
`0007_milestones_checkups.sql` is generated from the verified transcription of
the seed data (sources in `research/`); applied migrations stay immutable, so the
post-0007 wording corrections live in `0008` and `0009`. Migration
`0008_phase3_data_fixes.sql` carries the post-0007 corrections: Indonesian
language review wording fixes, `bf_3_5d` hours 72/120, and `ref_guidance.conflict_note_id`
(introducing the column with Indonesian translations of the four conflict notes).
Migration `0009_phase3_conflict_note_text.sql` rewrites the Indonesian conflict
notes on cards 9–12 in parent-facing wording, with no research-report phrasing.

Note (schema 10, reference packs): the hard-coded `--source cdc|kpsp` filter and
the merged checkup/guidance defaults described below as current behaviour were
superseded by `0010_reference_packs.sql`. All four status surfaces now accept
`pack` / `--pack` (omitted = active pack `indonesia_default`: `kpsp`,
`buku_kia_2024`, guidance `*`) plus a per-domain `source`; `pack=all` reproduces
the merged phase-3 output. The phase-3 narrative is kept as written for history;
see `docs/REFERENCES.md` § Reference packs for the current contract.

Note (schema 11, data-driven checkup windows): `0011_checkup_window_mode.sql` adds `ref_checkup.window_mode` and `ref_checkup.close_at_months`; hour/month/tracker windows and closing ages are data, not source-set or code checks. The vendor-specific descriptions below are kept as written for history; see `docs/REFERENCES.md` for the current contract.

## Seed and row counts

| Table | Rows |
|---|---:|
| `ref_milestone` CDC 2022 (`cdc2022`) | 159 (12 bands) |
| `ref_milestone` KPSP (`kpsp`) | 138 (14 bands; 42 and 48 months have 9) |
| `ref_checkup` Bright Futures 2025 / Buku KIA 2024 | 96 (15 BF visit, 3 KIA visit, 15 screening, 3 supplement, 60 weigh) |
| `ref_guidance` | 12 (5 topics: feeding 3, sleep 2, oral 3, iron 2, vitamin_d 2) |
| `ref_source` added | 9 rows (`S_CDC`, `S_KPSP`, `S_BF2025`, `S_KIA2024`, `S_WHO_IYCF`, `S_AAP_SLEEP`, `S_AAP_ORAL`, `S_AAP_BF`, `S_IDAI_VITD`) |
| `event_kind` added | `milestone` (label `Milestone`, category `development`), `checkup` (label `Checkup`, category `prevention`) |

The existing `ref_source` ids `S1`, `S2`, `S5`, `S6`, `S7`, `S16`, `S17` are
untouched; the new ids use the `S_…` prefix so there is no collision. Total
`ref_source` rows = 16.

### Design choices

- **`ref_source_id` FK added** to `ref_milestone`, `ref_checkup` and
  `ref_guidance` (`TEXT NOT NULL REFERENCES ref_source(id)`), in addition to the
  self-contained `source_ref` text. This lets `get_guidance` / status output
  join the source title and URL without parsing prose.
- **Guidance sources are separate `ref_source` rows.** The four primary
  documents do not back the guidance topics (WHO feeding, AAP sleep/oral/
  breastfeeding, IDAI vitamin D); mapping those cards to CDC/KPSP/BF/KIA would
  misattribute them, so five extra source rows carry the URLs cited in the
  research reports. Only `S_CDC` and `S_KPSP` have a recorded sha256 (the values
  supplied in the data files); `S_BF2025`/`S_KIA2024` and the five guidance
  sources have `sha256 NULL` because no hashed copy was fetched for phase 3 —
  nothing was invented.
- **Checkup source mapping**: `bright_futures_2025` → `S_BF2025`,
  `buku_kia_2024` → `S_KIA2024`; KPSP screening rows (`kemenkes_kpsp_*`) point at
  `S_KPSP` (Permenkes 66/2014, the document that sets the screening ages), while
  their `source_ref` also cites Buku KIA 2024.
- **KPSP is 138 rows, not 140.** The verified transcription records 9 items on
  the 42- and 48-month forms; the earlier "140" count was stale.

## Logic packages (pure Go, no DB/clock)

- **`internal/milestone`** — statuses `observed | not_observed | upcoming`.
  Bands become expected at chronological local age `birthDate + AddMonths(age_months)`;
  past-band items are never dropped. `upcoming` is only the next band when it is
  within the 30-day window (configurable; `include_upcoming=false` omits it).
  Corrected age reuses `growth.CorrectedAgeDays` (GA < 37w0d, chronological age
  < 730.5 days) and is exposed as a labelled secondary field; the status bands
  themselves use chronological age, by design. Status keys and labels
  are descriptive, and explanatory notes quote the non-diagnostic guidance
  ("bukan diagnosis", "tidak ada skor yang dihitung"); official source terms
  such as KPSP `Penyimpangan` and the Permenkes title are kept verbatim.
- **`internal/checkup`** — statuses `done | window_open | due | upcoming |
  not_recorded`. Hour-based source windows apply ONLY to `buku_kia_2024` rows
  (KN1 6–48 h, KN2 72–168 h, KN3 192–672 h, SHK 48–72 h), inclusive from the
  birth instant and exposed as `window_start_at`/`window_end_at` (RFC3339, hour
  rows only) alongside the date-only bounds; month windows are half-open
  `[min,max)`. `done` only from a recorded checkup event. Immunisation and
  measurement events inside the window populate `evidence` and never change
  status. Closed window with no record = `not_recorded`.
  - Bright Futures visits and KPSP screening rows (all rows with no source
    window) use `window_source: "tracker_convention"`: due at nominal age, open
    until the next item of the same source set + kind. This applies to every
    Bright Futures visit including `bf_3_5d`: its seed now carries hours 72/120,
    its due is `birth + 72 h` (via `age_min_hours`), and it stays
    `tracker_convention` (open until the next visit); hour-based source windows
    apply only to `buku_kia_2024` rows. BF `due` is used while the derived
    window is open; explicit windows use `window_open`. The last in-scope KPSP
    band (`kemenkes_kpsp_60m`) closes at 66 months, the next Permenkes screening
    age; `bf_5y` closes at the 6-year visit (72 months), the next AAP visit.
  - `next` = earliest `window_open`/`due`/`upcoming`, else earliest
    `not_recorded`. `weigh` rows are omitted from the list and from `next`
    unless `include_weigh` / `--include-weigh` is set.
- **`internal/milestone`, `internal/checkup`, `internal/guidance`** are pure
  functions of their input: no DB and no clock. `Compute` requires `AsOf`; a
  zero `AsOf` returns a zero `Result` (the store always supplies `AsOf`).
- **`internal/guidance`** — completed calendar months, half-open windows,
  `age_max_months NULL` open-ended, multiple cards per topic preserved, source
  info, `conflict_note` (English) and `conflict_note_id` (Indonesian) carried
  where present.

## Recording and correction

- `record_milestone(milestone_code, achieved_at?, observed_by?, note?)`:
  `observed_by` defaults to `parent`; `achieved_at` is `YYYY-MM-DD` and must be
  on/after the birth date and not in the future. `events.occurred_at` is the
  noting time (server clock), while `achieved_at` is stored separately and in
  the event detail. Same-message identical retry returns `duplicate: true`; a
  second active record for the same `milestone_code` returns `conflict` with the
  existing event id and tells the caller to use `correct_event`. Audit action
  `record_milestone`.
- `record_checkup(checkup_code, occurred_at, facility?, note?)`: `occurred_at`
  is required by the MCP tool; recorded through the normal event/idempotency/
  audit path (audit action `record_checkup`). Duplicate `checkup_code` conflicts
  like milestone. `correct_event` accepts nested `milestone` / `checkup`
  payloads (mirroring the immunisation branch) and writes revisions; a milestone
  correction can clear `achieved_at` by omitting it.
- Summary/timeline: milestone and checkup events appear in the timeline
  (`milestone <code>`, `checkup <code>`) and `event_count`, but never in
  feeding/diaper/immunisation counters.

## CLI JSON shapes (all support `--json`)

- `newborn milestones [--json] [--as-of YYYY-MM-DD] [--source cdc|kpsp]` →
  `{as_of, birth_date, age:{days,months,corrected_age,corrected_age_days?,
  corrected_age_months?,correction_days?,corrected_age_label?,age_basis},
  upcoming_window_days, status_key, status_text, status_text_id, counts, sources,
  items:[…], notes, notes_id}`. Each item: `{code,source_set,age_months,domain,text_orig,text_id?,
  is_screening,source_ref,status,band_due_date,observed?}`. `--source cdc` maps
  to `cdc2022`, `kpsp` to `kpsp`.
- `newborn checkups [--json] [--as-of YYYY-MM-DD] [--include-weigh]` →
  `{as_of,birth_date,birth_at,include_weigh,counts,next,checkups,notes,notes_id}`. Each
  row: `{code,source_set,kind,title,title_en?,age_months?,due_date,window_start,
  window_end?,window_start_at?,window_end_at?,window_source,status,upcoming_soon?,
  optional,sex_scope?,season_months?,what_en?,what_id?,why_en?,why_id?,
  source_ref,source,recorded?,evidence:[…]}`. `window_start_at`/`window_end_at`
  are RFC3339 timestamps and appear only on hour-based `buku_kia_2024` rows.
- `newborn guidance [--json] [--as-of YYYY-MM-DD]` →
  `{as_of,birth_date,age_months,topics:[{topic,cards}],cards,notes}`; each card:
  `{id,topic,age_min_months,age_max_months,text_id,text_en?,source_ref,
  conflict_note?,conflict_note_id?,source}`. `conflict_note_id` is the
  Indonesian conflict note (cards 9–12), `conflict_note` the English one.

Human CLI output for milestones, checkups and guidance is Indonesian and
descriptive ("belum terlihat — sampaikan saat kontrol berikutnya", "tidak ada
catatan; bila sudah dilakukan, catat", "saatnya kontrol (konvensi pelacak)",
"masa kontrol berlangsung"). Tracker-authored wording is a bilingual pair with
one home: `status_text` (English) and `status_text_id` (Indonesian) on the
milestone result, `notes` / `notes_id` on milestones and checkups, and
`checkup.StatusText` for checkup status labels. The CLI prints `notes_id`
under `Catatan:` and never keeps its own copy of a label; `notes` is the
English sibling for JSON/MCP. Status keys and labels are descriptive and use no overdue wording; the
explanatory notes quote the prohibitions, while official source terms such as
KPSP `Penyimpangan` and the Permenkes title are kept verbatim in the cited
source text.

## Tests run

Inside `golang:1.27-alpine` with zoneinfo mounted:

```sh
gofmt -l . && go vet ./... && go test -count=1 ./...
```

Added tests: populated-v6 migration (row preservation, schema 9, FK check,
reference counts, snapshot), migration 0008 data fixes (language corrections,
`bf_3_5d` hours 72/120, `conflict_note_id` translations), migration 0009
conflict-note rewording (exact texts, no `research/` or `Laporkan`), reference
traceability/diagnostic-word scan (including `sha256 IS NULL` on every source
other than `S_CDC`/`S_KPSP`), shared age helpers, milestone band boundary /
24-month corrected-age cutoff / leap-day / observed, checkup hour and month
boundaries / hour-window `window_start_at`/`window_end_at` timestamps / BF
due-until-next incl. `bf_3_5d` birth+72h / KPSP derived window /
evidence-never-done / not_recorded / weigh next exclusion, guidance edges,
`conflict_note_id`, multiple cards and the vitamin D `[0,13)`/`[13,60)` switch
at 12/13 months, store milestone/checkup idempotency + correction validation
(code existence, duplicate-code conflict, before-birth bound) + summary
isolation, bilingual milestone/checkup status and notes labels (same length, no
Indonesian label leaked into the English notes), and MCP contract (16 tools, schemas, e2e milestone/checkup/guidance
flow, argument validation and nested milestone/checkup corrections).

## Release check

The unit migration test uses a small populated-v6 fixture. Before releasing a
migration, run it against a **full copy** of a populated database (never the
live volume) and verify the migrated copy preserves the row counts of the
pre-migration copy, with `pragma foreign_key_check` clean and the seed counts
159/138/96/12 intact. Migrations 0007–0009 were verified this way on 2026-12-19:
row counts preserved across schema 7 → 8 → 9, FK check clean, cards 9–12 carry
the parent-facing Indonesian conflict note.