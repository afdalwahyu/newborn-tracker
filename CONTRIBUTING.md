# Contributing

Newborn Tracker is a small, boring-on-purpose record keeper for one newborn,
shared by two parents. Any MCP-capable chat host or gateway adapter can be the
chat surface; this service is the record.

**It is not a medical device and not a decision engine.** It reports what was
recorded, distinguishes "not recorded" from "zero", and refuses to draw
conclusions about intake. Do not add features, labels, prompts or copy that
diagnose a child, assess whether a baby is adequately fed, or turn a recorded
count into clinical advice. Reference data is a dated snapshot, not guidance —
see the README's "Deliberate non-goals" for what is out of scope.

## Development

Go 1.27 (`go.mod` targets `go 1.27.5`). The service is pure Go with
`CGO_ENABLED=0`; SQLite is `modernc.org/sqlite`, so there is no cgo, no database
server, no cache and no Node toolchain.

```bash
make build        # ./bin/newborn for the host architecture
make test         # go test ./... (builds the real binary, speaks MCP over stdio)
make test-race    # same, with the race detector
make vet fmt      # go vet + gofmt check
make lint         # vet + fmt
```

`make fmt` fails if any file needs formatting; run `gofmt -w .` before pushing.
`make test` needs no container: the suite builds a temporary binary, starts it
over stdio and drives it as an MCP client. CI
(`.github/workflows/ci.yml`) runs gofmt, `go vet ./...`,
`GOMAXPROCS=2 go test ./...`, and a Docker image build.

If Go 1.27 is not installed on the host, use the same toolchain the Dockerfile
uses:

```bash
docker run --rm -v "$PWD:/src" -w /src -e CGO_ENABLED=0 golang:1.27-alpine \
  sh -c 'files="$(gofmt -l .)"; [ -z "$files" ] || { echo "$files"; exit 1; };
         go vet ./... && GOMAXPROCS=2 go test ./...'
```

The same image is used in the first stage of `deploy/Dockerfile`.

The Python smoke client needs a running container; it is not part of `make test`:

```bash
python3 -m py_compile scripts/smoke.py
```

## Pull requests

Keep PRs small and focused: one change with the test that proves it. Explain
what changed and why in the commit body.

### Service layer, tools and commands

Adapters stay thin: a new MCP tool or CLI command adds a use-case method on
`internal/service` with service-level tests against a fresh temp database, then
wires `internal/mcpserver` or `cmd/newborn` to decode/parse input, verify the
caller identity (MCP only), call the service and format output. Do not reach
into `internal/store` from an adapter or duplicate status/business rules there;
shared parsing and display labels belong in `internal/present`.

### Applied migrations are immutable

Migrations under `internal/store/migrations/` are embedded in the binary,
applied in transactions and recorded in `schema_migrations`. Do not edit,
renumber or delete a migration that has been applied — existing installations
have already run it.

Schema fixes go in a new numbered migration (for example `0013_….sql`) and need
a test. From schema 12 on migrations are schema-only plus the delta rows needed
to move an existing database to the new seed snapshot; `0012_growth_source.sql`
is the one data-only migration that predates the `seed/` workflow. The suite
checks reference source traceability, reference row counts and that a fresh
database matches `seed/*.json` (see `docs/REFERENCES.md`); keep all of them
passing. Rows are never deleted: a correction writes a new revision and audit
record, and a void sets `status='void'` (see the README's data model).

### Corrections to reference data

`seed/*.json` is the authoritative seed; `seed/reference_seed.sql` and
`seed/SHA256SUMS` are generated from it. A correction must:

1. Cite the source URL and retrieval date in the row's `source_ref`.
2. Update the matching report under `research/` if the finding changed.
3. Update `docs/REFERENCES.md` when sources, dates or reuse terms change.
4. Edit the matching file under `seed/` (every column present, explicit `null`
   for NULL, rows in primary-key order), then run `go run ./scripts/seedgen` to
   regenerate `seed/reference_seed.sql` and `seed/SHA256SUMS`. Do not hand-edit
   the generated files; `go run ./scripts/seedgen -check` verifies them.
5. Add a new immutable migration for the schema change and/or delta rows an
   existing database needs; never edit an applied one.
6. Run `go test ./...`; the drift test fails if the migrated database and the
   seed files disagree in either direction.

Include the country/authority and the currently published wording. Reference
text stays verbatim in the source's own language (`text_orig`); tracker-authored
translations are separate fields (`text_id`, `text_en`). If you could not verify
a source, say so in the PR. To add another country's schedule rather than correct
an existing row, follow "Using another country's schedule" in
`docs/REFERENCES.md`.

### Wording

- Machine payloads, tool schemas, JSON keys and error codes are English.
- Parent-facing Indonesian lives beside the English as `_id` siblings
  (`status_text` / `status_text_id`, `notes` / `notes_id`, `text_en` / `text_id`)
  and comes from shared constants — for example `internal/milestone` and
  `checkup.StatusText` in `internal/checkup`. Do not duplicate the literal in
  the CLI or a tool handler.
- Status words are descriptive, never diagnostic. `not_observed`,
  `not_recorded`, `upcoming` and `done` describe the record, not the child.
  Never add "delayed", "overdue" or similar to the tracker's own labels, notes
  or hints.
- Official source terms stay verbatim even when they sound diagnostic — KPSP
  "Penyimpangan", the Permenkes title — with the source cited.
- No internal report paths or working notes in parent-facing text.

### Commits

History uses conventional-commit-like subjects, sometimes with a phase scope:

```
fix(phase 3): bilingual tracker labels — status_text + notes_id, CLI reads payload
docs: publish reference provenance (research/, docs/REFERENCES.md)
chore: rename module path to newborn-tracker
feat(summary): count BAB from the note when the classification is unknown
```

Use a lowercase imperative subject, an optional scope in parentheses, and a body
that explains why.

### Data and privacy

Issues, PRs, commits, tests and logs must not contain real baby or family data:
no real names, birth dates, weights, WhatsApp JIDs, chat ids or message ids. Use
placeholders such as `628111111111@s.whatsapp.net` and synthetic values. If you
need to show a bug, redact identifiers and clinical values. Never attach a
SQLite database or a file from `deploy/backups/` to a public issue.

## Dependencies and scope

The project stays one binary, pure Go, SQLite, no external services. Open an
issue before adding a new direct dependency; the current direct dependencies are
`github.com/mark3labs/mcp-go` and `modernc.org/sqlite`. Do not add a heavy
runtime (Redis, a vector store, a second model, a web framework) or a feature
listed under the README's non-goals.

Security reports do not go in a public issue: see [SECURITY.md](SECURITY.md).

## License

Code contributions are MIT — see [LICENSE](LICENSE). Reference content keeps its
publishers' terms; see [docs/REFERENCES.md](docs/REFERENCES.md).
