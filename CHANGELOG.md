# Changelog

All notable changes to newborn-tracker are documented here.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).
Versions describe the service binary, whose value lives in the root `VERSION`
file (see [Releases](#releases)).

## 1.5.0 - 2026-12-19

Schema 14 (migrations 0010–0014). Reference data is now selected by a
household reference pack and backed by hash-checked seed files.

### Added

- Reference packs: `ref_pack` / `ref_pack_member`, `NEWBORN_PACK`, and a
  `pack` option on all status tools; `source` filters accept any seeded
  `source_set` (immunisation schedule, milestones, checkups) or `ref_source`
  (guidance). Omitted = active pack (default `indonesia_default`), `all` =
  merged comparison view.
- Unified due timeline: pure `internal/timeline`, `get_due_timeline` MCP
  tool, and `newborn due`.
- Seed data as JSON files under `seed/`, generator `scripts/seedgen`
  (renders `seed/reference_seed.sql` + `SHA256SUMS`), drift tests comparing
  seed files to a freshly migrated DB, and `internal/growthdata/tables.json`
  with WHO workbook provenance and the `S_WHO_GROWTH` source row.
- Stored provenance: `source_locator` on milestones, checkups and guidance;
  canonical URL rule; explicit `sha256 NULL` reasons; provenance tests.
- `applicable_if` condition tags on checkup, vaccine-dose and guidance rows,
  surfaced in status outputs and the CLI; IDAI iron guidance card
  (`S_IDAI_IRON`).
- Thin `internal/service` layer and shared `internal/present` helpers; MCP
  and CLI adapters only parse, call and format.

### Changed

- Checkup window behaviour (`hours` / `months` / `tracker`) and closing ages
  (`close_at_months`) are declared per row in the reference data instead of
  keyed on vendor or code names.
- Default status output shows the active pack only; use `pack=all` (or
  `--pack all`) for the previous merged view.

## 1.4.4 - 2026-12-19

### Added

- Open-source housekeeping: `CONTRIBUTING.md`, `SECURITY.md`, GitHub issue
  templates (bug, reference data), `.github/dependabot.yml`, and a
  `VERSION` file as the single source for the binary version.
- README "Outside Indonesia" scope note and the "Using another country's
  schedule" procedure in `docs/REFERENCES.md`.
- CI runs `go test -race -count=1 ./...`.

### Changed

- Go toolchain moved to 1.27 (`go 1.27.5`, `golang:1.27-alpine`).
- Dependencies: `modernc.org/sqlite` 1.64.0, `mark3labs/mcp-go` 1.10.0,
  `alpine` 3.24, `actions/checkout` v7, `actions/setup-go` v7.

## 1.4.3 - 2026-12-18

### Fixed

- Milestone and checkup tracker labels are now bilingual: `milestone.Result`
  carries `status_text` (English) beside `status_text_id` and `notes_id`
  (Indonesian) beside `notes`; `checkup.Result` gains `notes_id` and a shared
  `checkup.StatusText(en, id)` helper.
- The CLI prints Indonesian labels from the record payload instead of
  duplicating status literals in its own code.

### Documentation

- Published reference provenance: source reports under `research/` and
  `docs/REFERENCES.md`, with internal-only paths and work-log wording removed.

## 1.4.2 - 2026-12-18

### Fixed

- Migration `0009_phase3_conflict_note_text.sql` rewrites the Indonesian
  conflict notes on guidance cards 9–12 in parent-facing wording (schema 9).
- Recorded the full-copy migration check for schema 8 → 9 in the release notes.

## 1.4.1 - 2026-12-18

### Fixed

- Review fixes: CLI Indonesian output, store validation helpers, and wording
  sync between docs and MCP schemas.

## 1.4.0 - 2026-12-18

### Added

- Phase 3: milestone and checkup reference data seeded by migration
  `0007_milestones_checkups.sql` (CDC 2022, KPSP, Bright Futures 2025, Buku KIA
  2024, guidance cards).
- Store and domain support for milestones, checkups and guidance, with
  `record_*`/`get_*` MCP tools and CLI commands.
- Shared age helpers, `bf_3_5d` tracker due date and hour-window timestamps.
- Migration `0008_phase3_data_fixes.sql` correcting reference-data language,
  `bf_3_5d` hours and adding translated conflict notes.

## 1.3.0 - 2026-12-18

### Added

- Phase 2: immunisation schedule (Kemenkes 1098/2024 jo. 1450/2026 as default,
  IDAI 2027 for comparison) via migration `0006`, with source references on
  every dose and catch-up rule.
- `internal/immunization` due-date, window, status and catch-up computation;
  `record_immunization` and `get_immunization_status` MCP tools plus the
  `newborn immunization` CLI.
- Daily summary now reports immunisations.

## 1.2.0 - 2026-12-18

### Added

- Phase 1: child profile fields, WHO growth assessment (LMS), and the
  `assess_growth` / `get_growth_chart` MCP tools.
- `newborn growth` CLI and growth reference data generation script.

## 1.1.0 - 2026-12-18

### Changed

- Phase 0 safety work: FK-safe migrations, `event_kind` lookup, pre-migration
  database snapshot, and fixes tracked as F2/F5/F6/F8/F10.

## 1.0.0 - 2026-11-22

### Added

- MVP service: Go, SQLite WAL, MCP stdio server, Hermes identity adapter,
  backup/restore scripts and smoke tests.
- `NEWBORN_AUTH_MODE=local` auth mode, growth measurements, `newborn export`
  (JSON/CSV), MIT license and CI workflow for open-sourcing.
- Vendor-agnostic integration docs (`docs/INTEGRATIONS.md`) and example configs
  for generic MCP hosts.

### Fixed

- Unbalanced hand-written MCP tool schemas (with schema tests) and a
  single-connection pool deadlock in event detail loading.
- Content-aware idempotency key so multiple events in one message are not
  dropped as duplicates.
- Daily summary counts BAB from the note when the stool classification is
  unknown, without changing the classification.

## Releases

The release version is defined once, in the `VERSION` file at the repository
root. `Makefile` and `deploy/Dockerfile` read it at build time and inject it
via `-ldflags "-X main.Version=..."`; `cmd/newborn/main.go` defaults to `dev`
for local `go run` builds. To cut a release, update `VERSION`, add the matching
section here, and rebuild the image. The compose image tag is local
(`newborn-tracker:local`) and intentionally carries no version number.
