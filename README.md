# Newborn Tracker

A small, boring-on-purpose tracker for one newborn, shared by two parents over
WhatsApp. Any MCP-capable chat host or gateway adapter can be the chat surface;
this service is the record.

* Go, one binary, ~25 MB RSS idle
* SQLite (WAL) with versioned SQL migrations
* MCP server over stdio — launched by an MCP host/agent or gateway adapter
  (example configs in `integrations/`) or by any MCP client with
  `NEWBORN_AUTH_MODE=local`
* Docker Compose on an internal network, no published ports
* Household timezone `Asia/Jakarta` by default
* Records feeding, diapers and growth measurements; answers daily summaries and
  history; exports CSV/JSON; keeps an audit trail of every correction

It is **not** a medical device and not a decision engine. It reports what was
recorded, distinguishes "not recorded" from "zero", and refuses to draw conclusions
about intake.

Who it is for: a developer who wants a shared baby log on a small server and is
happy to wire an MCP client to it. Who it is not for: anyone looking for a hosted
app, a baby-tracker UI, or medical guidance.

## Reference data

The seeded reference data is Indonesia-first, from a dated snapshot (researched
2026-12-18): Kemenkes KMK 1098/2024 as amended, Buku KIA 2024, Permenkes 66/2014
(KPSP) and IDAI, with CDC 2022 milestones and AAP Bright Futures 2025 as
comparison. WHO Child Growth Standards tables are bundled for z-scores. The
reports behind the seeds are in `research/`, and
[docs/REFERENCES.md](docs/REFERENCES.md) lists sources, dates and reuse terms.
Not clinical advice: verify current schedules with the official source or a
clinician.

### Outside Indonesia

The active reference pack is set with `NEWBORN_PACK` (empty = the seeded
`indonesia_default` pack: Kemenkes immunisation, KPSP milestones, Buku KIA 2024
checkups, guidance from every seeded source). Every status tool also takes
`pack=<id>` for one call and `pack=all` to merge every seeded source; `source`
(or `schedule_id`) narrows one domain and wins over `pack`. Unknown values return
`invalid_argument` listing the valid values.

The current reference state lives in `seed/*.json` (the source of truth);
`seed/reference_seed.sql` is a generated snapshot and `seed/SHA256SUMS` pins the
JSON files. Migrations are schema/delta migrations from schema 12 on
(`0012_growth_source.sql` adds the WHO growth source, `0013_provenance_fields.sql`
adds `source_locator` and backfills provenance, `0014_applicability_and_idai_iron.sql`
adds the `applicable_if` tags, the `S_IDAI_IRON` source row and the IDAI iron
card 13); applied migrations are immutable. Edit the seed files, then run
`go run ./scripts/seedgen`; the drift test compares a fresh database with them.
See `docs/REFERENCES.md#updating-reference-data`.

* **Immunisation** — the active pack selects the schedule
  (`indonesia_default` → `kemenkes_2024_amended_2026`); `schedule_id` on
  `get_immunization_status` or `--schedule` on the CLI picks `idai_2027` or any
  seeded schedule. `pack=all` means the DB default schedule, because one
  schedule is evaluated at a time.
* **Milestones** — the default pack returns KPSP only; `source` accepts any
  seeded `source_set` (`kpsp`, `cdc2022`, alias `cdc`) or `all`, and `pack=all`
  returns KPSP + CDC 2022 merged.
* **Checkups** — the default pack returns Buku KIA 2024 only; `source` accepts
  any seeded `source_set` (`buku_kia_2024`, `bright_futures_2025`) or `all`, and
  `pack=all` merges Buku KIA + Bright Futures. `include_weigh` adds the 60
  weighing rows. Each row's `window_mode` (`hours`, `months` or `tracker`)
  chooses its window rule; new rows must set it explicitly.
* **Guidance** — the default pack's guidance member is `*`, so all 13 cards from
  WHO/UNICEF, AAP and IDAI are eligible by age; `source=<ref_source_id>` (or
  `all`) narrows, and a pack can name specific sources. Card 13 is the IDAI
  iron recommendation (ages 4–24 months, with the Kemenkes/IDAI conflict note).
  Rows with a conditional source (hexavalent doses, district-prevalence
  deworming, IDAI vitamin D/iron cards) carry an `applicable_if` tag array in
  JSON and a parent-facing `(berlaku bila: …)` hint in the CLI; see
  `docs/REFERENCES.md#applicability-tags-applicable_if`.
* **Growth** — WHO Child Growth Standards tables embedded in the binary
  (`internal/growthdata/tables.json`, with per-workbook sha256 provenance and
  the `S_WHO_GROWTH` source row), not Indonesia-specific.

To use another country's schedule, add `ref_source` rows, reference rows and a
`ref_pack` (with its `ref_pack_member` rows) to the seed files under `seed/`,
regenerate with `go run ./scripts/seedgen`, and add a delta migration for
existing databases (e.g. `0015_…sql`; applied migrations are immutable), then
set `NEWBORN_PACK` or pass `pack=<id>` per call. The seeded rows stay in the
database and `pack=all` still returns them; existing tests pin the seeded counts
and schema version. Steps, the pack tables and a worked example:
[docs/REFERENCES.md](docs/REFERENCES.md#reference-packs).

---

## Quick start

Pick an auth mode first:

* **`local`** — one trusted user on stdio. Any MCP client (Claude Desktop, Cursor,
  a script) can call the tools; no plugin or secret needed. Set
  `NEWBORN_AUTH_MODE=local` and one or more parents in `NEWBORN_PARENTS`.
* **`signed`** (default) — every call carries an HMAC-signed `_identity` injected
  by a trusted gateway adapter from the authenticated chat session. Use this when
  several people reach the model, e.g. a family WhatsApp group. See
  `docs/INTEGRATIONS.md` and the example adapters in `integrations/`.

```bash
git clone https://github.com/afdalwahyu/newborn-tracker.git newborn-tracker && cd newborn-tracker/deploy
cp .env.example .env
chmod 600 .env

# 1. parents (+ secret only in signed mode)
$EDITOR .env                     # NEWBORN_AUTH_MODE, NEWBORN_PARENTS, NEWBORN_IDENTITY_SECRET

# 2. build and run
docker compose up -d --build
docker compose ps                # tracker should be "healthy"

# 3. create the baby profile once (no chat needed)
docker exec newborn-tracker /app/newborn profile init \
  --name "Alta" \
  --birth-at "2026-11-18T21:40:00+07:00" \
  --birth-weight-g 3100 --birth-length-mm 490 --head-circumference-mm 340 \
  --gestational-age 38w3d --delivery-mode vaginal

# 4. sanity check
docker exec newborn-tracker /app/newborn profile show
docker exec newborn-tracker /app/newborn backup --list
docker exec newborn-tracker /app/newborn export --format json | head
```

Then connect an MCP client (the container's own `.env` is what the process reads):

```json
{
  "mcpServers": {
    "newborn-tracker": {
      "command": "docker",
      "args": ["exec", "-i", "newborn-tracker", "/app/newborn", "mcp"]
    }
  }
}
```

See **[docs/INTEGRATIONS.md](docs/INTEGRATIONS.md)** for the identity envelope,
adapter contract and example host configs under `integrations/`.

---

## How it fits together

```
Chat platform ──► gateway/adapter ──► MCP host/agent ──► model ──► MCP tool call
                      │                                             │
                      │ trusted sender, chat, message id            │ _identity envelope (HMAC)
                      │ bound by the gateway                        │ injected by a trusted adapter
                      ▼                                             ▼
              pre-tool hook / request modification ──► docker exec -i newborn-tracker /app/newborn mcp
                                                                  │
                                                                  ▼
                                                           SQLite WAL  +  /backup/*.db snapshots
```

The model never learns the signing secret and never chooses who it is: the
trusted adapter overwrites identity on every call, and the tracker verifies the
signature. A signed envelope for a non-parent resolves to `unauthorized_sender`,
for reads as well as writes.

### Service layer and module boundaries

Every surface goes through one use-case layer, `internal/service`:

```
surface (internal/mcpserver, cmd/newborn, internal/httpapi)
  -> parse input, verify caller identity, format output
internal/service
  -> one method per use case: recording, reads/exports, status, growth, ops
pure rules packages (internal/{domain,age,immunization,milestone,checkup,
                    guidance,growth,timeline,applicability})
  -> validation and schedule/status computation, no DB or clock
internal/store
  -> SQLite, migrations, reference-pack resolution, audit trail
reference data (seed/*.json, internal/growthdata)
```

Adapters call service methods rather than the store, and shared date/label
formatting lives in `internal/present`; the MCP server keeps only caller
identity verification and response envelopes. The service package files mirror
the module boundaries: `record.go` (recording and corrections), `read.go`
(summaries, queries, export, profile, parents), `status.go` (reference/pack
status reads), `growth.go`, and `ops.go` (migrations, backups, verify).

---

## The tools

| Tool | Purpose |
| --- | --- |
| `record_feeding` | One feeding episode: breastfeeding attempt, bottle, or both |
| `record_diaper` | One diaper change, with an explicit classification |
| `record_measurement` | One growth measurement: weight, length, head circumference (each optional) |
| `record_immunization` | One vaccine dose (vaccine_code, dose_no, optional facility/batch/route/site/provider) |
| `get_daily_summary` | Totals + chronological timeline for one local day |
| `query_events` | Paged historical rows, with `event_id` for corrections |
| `correct_event` | Amend or void a record; history is preserved |
| `get_baby_profile` | Profile facts and the authorized parents |
| `assess_growth` | Descriptive WHO z-scores for one measurement |
| `get_growth_chart` | WHO percentile curves + the child's measured points |
| `get_immunization_status` | Due/overdue/optional doses, next due, catch-up hints |
| `record_milestone` | One observed CDC 2022 / KPSP milestone prompt |
| `get_milestone_status` | Milestone checklist: observed / not_observed / upcoming |
| `record_checkup` | One checkup, screening, supplement or weigh item that happened |
| `get_checkup_status` | Checkup windows, status, source line, next item, evidence |
| `get_due_timeline` | One date-ordered list across immunisation, checkups and milestone bands |
| `get_guidance` | Age-matched parent guidance cards with source lines |

Milestones/checkups/guidance (schema 14, reference packs + data-driven checkup windows): the reference seed is CDC 2022
(159 items), KPSP Permenkes 66/2014 (138 items; the 42- and 48-month forms print
9 each), Bright Futures 2025 + Buku KIA 2024 (96 checkup rows) and 13 guidance
cards in 5 topics (including the IDAI iron card 13 with its Kemenkes/IDAI
conflict note and `idai_only,prescriber_dependent` tags). Status keys and labels are descriptive: `not_observed` is
"belum terlihat — sampaikan saat kontrol berikutnya", a closed window with no
record is `not_recorded` ("tidak ada catatan"), and `done` comes only from a
recorded checkup event — immunisation/measurement events inside a window are
`evidence` and never complete it. Each checkup row's `window_mode` chooses its
window: `'hours'` rows get an inclusive hour-based source window from the birth
instant (the seeded Buku KIA rows declare `'hours'`), `'months'` rows a
half-open month source window, and `'tracker'` rows use
`window_source: "tracker_convention"` — due at the nominal age (or
`age_min_hours` when set) and open until the next scheduled item of the same
source set and kind or `close_at_months` when set. Bright Futures rows and
derived KPSP screening rows are seeded as `'tracker'`; `bf_3_5d` is due at
birth+72h via `age_min_hours` (hours 72/120) and stays `tracker_convention`;
the last KPSP band has `close_at_months = 66` and `bf_5y` has
`close_at_months = 72`. Only `'hours'` rows carry
`window_start_at`/`window_end_at` (RFC3339
timestamps alongside the date-only bounds). Status wording avoids diagnostic
claims in the tracker's own labels and notes, while official source terms (KPSP
"Penyimpangan", the Permenkes title) are kept verbatim from the cited documents.
CLI: `newborn milestones [--json]
[--as-of] [--pack id|all] [--source source_set|all]`, `newborn checkups [--json]
[--as-of] [--include-weigh] [--pack id|all] [--source source_set|all]`, `newborn
due [--json] [--as-of] [--pack id|all] [--limit N]`, `newborn
guidance [--json] [--as-of] [--pack id|all] [--source ref_source_id|all]`; the
default is the active pack (`NEWBORN_PACK`, else `indonesia_default`). CLI human output is
Indonesian and prints the Indonesian translations the payload already carries
(`notes_id`, `status_text_id`); the English `notes`/`status_text` stay the
JSON/MCP default. Tracker-authored wording lives in one place as bilingual pairs
(`status_text`/`status_text_id`, `notes`/`notes_id`, `checkup.StatusText`).
Migration `0009_phase3_conflict_note_text.sql` rewrites the Indonesian
`conflict_note_id` text on cards 9–12 in parent-facing wording with no internal
report paths (`0008` introduced the column; `0009` replaced its text).
Details: `docs/PHASE3-IMPLEMENTATION.md`.

`get_due_timeline` merges the three schedules into one date-ordered list for one
evaluation date: immunisation doses come from the active schedule, checkups from
the pack's checkup source sets, and milestones are folded to one row per
`(source_set, age_months)` band carrying `pending_items`. Every entry keeps its
own source line and `source_ref`; overlapping items from one visit remain
separate rows and are never merged into a single visit. `next` is the first
`due`/`overdue`/`window_open` entry, else the first `upcoming` entry, computed
from the full sorted list even when `limit` truncates `items` (default 10).
Done checkups, given/optional doses and weigh rows are excluded; recently closed
`not_recorded` checkup windows (within 14 days before `as_of`) are included and
labelled. It respects the active pack (`NEWBORN_PACK`) and the `pack` argument:
`pack=<id>` selects one pack and `pack=all` merges every seeded source, so
`bright_futures_2025` checkup rows appear on top of `buku_kia_2024` only under
`pack=all` (or a pack that names it). This is a descriptive merge of schedules
from the cited sources, not advice and not a diagnosis.

### Immunisation semantics

`get_immunization_status` evaluates the active pack's schedule (the seeded
default pack gives the **Kemenkes RI** schedule `kemenkes_2024_amended_2026`),
or an explicit `schedule_id` such as the **IDAI 2027** comparison schedule
(`idai_2027`), against the local birth date and an optional `as_of` date.
`--pack` / `--schedule` on the CLI and `pack` on the tool select a pack or merge
every seeded source; `schedule_id` always wins. Every
dose carries its `source_ref`; the Kemenkes version stores the "RANCANGAN"
watermark caveat in its notes. Optional vaccines (IDAI pilihan, plus JE outside
endemic areas) are listed separately and never mixed into the due list. A late
dose reports `catch_up` with the official minimum interval, maximum age, basis
and `earliest_next_date`; the rule is continue, never restart, and no interval is
invented when the annex has no row. `newborn immunization [--json]
[--schedule id] [--pack id|all] [--as-of YYYY-MM-DD]` prints the same result for
the dashboard.

### Measurement semantics

`record_measurement` takes `weight_g`, `length_mm`, `head_circumference_mm`
(independently optional, at least one required) and the date it was measured.
An omitted field is stored NULL — "not measured at this visit" — never 0 and
never carried forward from an earlier visit. The numbers are recorded, not judged:
no percentiles, no growth assessment.

### Export

`newborn export --format json|csv [--from YYYY-MM-DD] [--to YYYY-MM-DD] [--out FILE]`
writes the profile and every event (including corrected revisions and voids) for
a date range; `--format csv` gives one row per event with local timestamps.

Each tool returns `{"ok": true, "data": …}` or `{"ok": false, "error": {code, message,
field?, hint?}}`. Codes: `unauthenticated`, `unauthorized_sender`, `invalid_argument`,
`not_found`, `conflict`, `internal`. There is no SQL surface of any kind.

### Feeding semantics (the part that matters)

* A breastfeeding **duration is not an amount**. Nothing in the service converts
  minutes to millilitres, and the summary exposes them as separate fields.
* `transfer_status=effective` requires an explicit `latch_observed` or
  `swallow_observed` observation; otherwise the call is rejected with a message
  explaining why. The default is `unknown`.
* `amount_ml: null` means *given, amount unknown*. `0` means *none taken*. They are
  stored, counted and reported separately, all the way to the summary.
* A pure `breastfeeding` record cannot carry bottle amounts — use
  `breastfeeding_and_bottle`, so a supplement is never hidden inside a breastfeed.

### Daily summary honesty

`get_daily_summary` returns counts plus `data_quality`:

```json
{
  "has_records": true,
  "missing": ["no feeding records for this day", "1 supplement record(s) have no measured amount"],
  "adequacy_assessment": "not_provided",
  "note": "Counts describe recorded events only. Zero means nothing was recorded …"
}
```

Zero is never presented as evidence of nothing happening, and no field claims the baby
is adequately fed.

---

## Data model

```
baby              one profile row (name, birth time, weight, length, head, GA, delivery)
parents           WhatsApp JID allow-list, roles, active flag
events            kind, occurred_at, recorded_at, recorded_by, chat, message id,
                  idempotency_key (UNIQUE), status, revision
feeding           mode, side, duration, transfer_status, latch/swallow, observations
feeding_amount    kind, amount_ml (NULL = unknown), notes
diaper            classification
measurement       weight_g, length_mm, head_circumference_mm (each NULL = not measured)
immunization      vaccine_code, dose_no, schedule_id, off_schedule, facility, batch_no,
                  route, site, provider
ref_source        guideline documents (title, publisher, issued, canonical url, retrieved_at, sha256, notes)
ref_schedule_version  versioned schedule (Kemenkes default, IDAI comparison)
ref_vaccine_dose  one row per (schedule, vaccine_code, dose_no) with age band, source_ref, applicable_if
ref_catchup_rule  official catch-up intervals and maximum ages + source_ref
milestone         event detail: milestone_code, observed_by, achieved_at, note
checkup           event detail: checkup_code, facility, note
ref_milestone     CDC 2022 / KPSP items (code, age_months, domain, text_orig, text_id, source_ref, source_locator)
ref_checkup       checkup schedule rows (source_set, kind, windows, what/why, source_ref, source_locator, applicable_if)
ref_guidance      guidance cards (topic, age window, text_id/text_en, source_ref, source_locator, conflict_note, applicable_if)
ref_pack          reference pack (id, label, is_default)
ref_pack_member   pack membership per domain (immunization schedule id, milestone/checkup source_set, guidance ref_source_id or '*')
event_revisions   full before/after JSON per correction, with reason and author
audit_log         every mutation with actor, chat and message ids
```

Rules that the schema enforces rather than documents:

* `events.idempotency_key` is `UNIQUE` → a replayed call cannot create a second event.
  The key covers `kind`, the WhatsApp `message_id`, the explicitly stated
  `occurred_at`, and a fingerprint of the clinical content — so one message that
  reports several events ("BAB jam 00.30, BAK jam 03.10") stores several rows, while
  an identical retry returns the original with `duplicate: true`. An omitted
  `occurred_at` stays out of the key so retries stay stable.
* Rows are never deleted: a correction writes `event_revisions` + `audit_log` and bumps
  `revision`; a void sets `status='void'` (hidden from normal queries, visible with
  `include_void`).

Migrations are numbered SQL files embedded in the binary
(`internal/store/migrations/`), applied in transactions and recorded in
`schema_migrations`. The current reference seed lives in `seed/*.json` (with a
generated `seed/reference_seed.sql` snapshot and `seed/SHA256SUMS` manifest);
migrations are schema/delta migrations from schema 12 on: `0012_growth_source.sql`
adds the WHO growth source row, `0013_provenance_fields.sql` adds and
backfills `source_locator`, the canonical KPSP URL and the sha256-NULL clauses,
and `0014_applicability_and_idai_iron.sql` adds `applicable_if`, the
`S_IDAI_IRON` source row and IDAI iron guidance card 13 and backfills the
applicability tags.

---

## Development

```bash
make test          # unit + end-to-end (builds the real binary, speaks MCP over stdio)
make test-race     # same, with the race detector
make vet fmt       # go vet + gofmt check
make build         # ./bin/newborn for the host architecture
make compose-up    # deploy/docker compose up -d --build
```

Both Go tests and a Python smoke client exist:

```bash
python3 -m py_compile scripts/smoke.py
```

`scripts/smoke.py` talks MCP over stdio through `docker exec` against a running
container. The Go tests need no container: `go test ./...` builds a temp binary,
starts it over stdio and drives it with the MCP client, exercising authentication,
validation, idempotency, corrections and summaries end to end.

## Operations

| Task | Command |
| --- | --- |
| Health | `docker exec newborn-tracker /app/newborn healthcheck` |
| Snapshot now | `scripts/backup.sh` |
| List snapshots | `scripts/backup.sh --list` |
| Restore | `scripts/restore.sh newborn-20261122-031000.db` (see [docs/BACKUP.md](docs/BACKUP.md)) |
| List parents | `docker exec newborn-tracker /app/newborn parents list` |
| Deactivate a parent | `docker exec newborn-tracker /app/newborn parents deactivate --wa-id 628…@s.whatsapp.net` |
| Logs | `docker logs --tail 50 newborn-tracker` |

Logs are JSON on stderr, and contain tool names, outcome codes, event kinds and
identifiers — never notes, observations or amounts.

## Layout

```
cmd/newborn/                serve | mcp | migrate | backup | export | verify | healthcheck | parents | profile | growth | immunization | milestones | checkups | guidance
internal/domain/            vocabulary + validation rules (no I/O)
internal/store/             SQLite: migrations, events, corrections, summaries, audit
internal/immunization/      pure schedule/status/catch-up computation (no I/O)
internal/milestone/         pure milestone checklist status / corrected-age label (no I/O)
internal/checkup/           pure checkup window/status/evidence/next computation (no I/O)
internal/guidance/          pure age-filtered guidance card selection (no I/O)
internal/growth/            WHO LMS z-scores and chart series
internal/identity/          HMAC envelope signing/verification
internal/service/           single use-case layer over store + pure rules (shared by MCP and CLI)
internal/present/           pure date parsing and display-label helpers shared by adapters
internal/mcpserver/         MCP tools, schemas, auth wrapper, responses
internal/backup/            VACUUM INTO snapshots, verification, pruning
internal/httpapi/           loopback health endpoints (no data)
internal/config/            env parsing with defaults
deploy/                     Dockerfile, docker-compose.yml, .env.example
integrations/               example host configs and adapters (generic, Claude, ChatGPT/Codex, Hermes)
docs/                       INTEGRATIONS.md, BACKUP.md, EXAMPLES.md, REFERENCES.md
research/                   source provenance reports behind the seeded reference data
seed/                       reference seed JSON (source of truth) + generated reference_seed.sql, SHA256SUMS
scripts/                    backup.sh, restore.sh, gen_growthdata.py, seedgen/, smoke.py
```

## Deliberate non-goals

Sleep tracking, medication, photo journal, dashboards, analytics, another LLM,
Redis, vector stores, microservices, and any medical advice.
The tracker records; the family and their paediatric team decide.
Immunisation and milestone tracking are record-keeping against the cited
reference rows — the tracker never decides whether a dose or milestone is due
on medical grounds.

## License

MIT for the code — see [LICENSE](LICENSE). Reference content keeps its
publishers' terms; see [docs/REFERENCES.md](docs/REFERENCES.md).