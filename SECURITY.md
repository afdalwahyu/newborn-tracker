# Security

## Supported versions

Fixes go to the current `main` and the latest released minor line; older tags
are not maintained. The current version is in [CHANGELOG.md](CHANGELOG.md).

## Reporting a vulnerability

Report privately through GitHub's private vulnerability reporting: open the
repository's **Security** tab and choose **Report a vulnerability**. Do not open
a public issue for a security report.

Include the version (`docker exec newborn-tracker /app/newborn version`), auth
mode, deployment, the tool call or request, and the result you saw — with
identifiers and clinical values replaced by placeholders. Do not attach real
baby data, a SQLite database or a backup. If a database is needed to reproduce,
describe the row shape instead of sending the file.

Reports are handled privately. Please do not disclose publicly until a fix or
advisory is available.

## Trust model as implemented

### `signed` mode (default)

Every tool call — reads included — must carry `_identity`: a JSON envelope
signed with HMAC-SHA256 using the shared `NEWBORN_IDENTITY_SECRET`, injected by
a trusted gateway adapter from the authenticated chat session. The model never
holds the secret and never chooses who it is: the adapter overwrites any
model-supplied `_identity`. The tracker verifies the signature before any parent
lookup. A missing, malformed or badly signed envelope returns `unauthenticated`;
a valid signature from a sender who is not a configured parent, or a deactivated
parent, returns `unauthorized_sender`.

`issued_at` is checked in both directions; skew larger than
`NEWBORN_IDENTITY_MAX_SKEW` (default `5m`) is rejected as stale. An envelope is
replayable within that window by a model echoing previous arguments; duplicate
protection caps that to returning the original event with `duplicate: true`.
Closing the window needs a one-time nonce store, which is not implemented —
see `docs/INTEGRATIONS.md`.

### `local` mode

No envelope, no adapter, no secret. The stdio process is the trust boundary and
the documented use is one trusted local user; the actor is `NEWBORN_LOCAL_ACTOR`
or the first parent in `NEWBORN_PARENTS`. Do not use it where several people can
reach the model through one shared agent. Missing caller authentication in
`local` mode is the documented design, not a vulnerability; exposing `local` mode
to untrusted callers is a misconfiguration — report it if the documented setup
makes that easy to do by accident.

### Network surface

MCP is stdio only: an MCP host runs
`docker exec -i newborn-tracker /app/newborn mcp`. There is no HTTP MCP
endpoint, no bearer token and no TLS listener. Docker Compose publishes no ports
and the container network is `internal`. The loopback health endpoint exposes no
tracker data. The service is not designed to be exposed to a network.

## Data sensitivity

The SQLite database (`/data/newborn.db`, volume `newborn-tracker-data`) and the
snapshots in `/backup` (`deploy/backups/` on the host) contain a child's health
record: name, birth details, growth measurements, feeding, diapers and
immunisations. Treat them as sensitive. Do not attach them to public issues,
PRs, gists or chats; redact names, JIDs, chat/message ids and clinical values
from logs and screenshots.

Logs are JSON on stderr. They are documented to contain tool names, outcome
codes, event kinds and identifiers only — never notes, observations or amounts
(`internal/logging/logging.go`, README "Operations"). If you find clinical free
text in a log line, report it privately as a vulnerability.

## In scope

- Bypassing or weakening `_identity` verification in signed mode, including
  accepting a stale envelope, a wrong secret, or a valid signature from a
  non-parent.
- Reading or writing records as an unauthorized sender, including through read
  tools and correct/void paths.
- Idempotency or correction paths that lose history, duplicate events, or let
  one message overwrite another.
- Leaking clinical free text, secrets or database contents in logs, errors,
  exports or the health endpoint.
- Container or Compose defaults that publish a port or loosen the documented
  isolation.

## Out of scope

- Reference-data accuracy and schedule changes: those are content corrections.
  Use the reference-data issue form with a source URL and retrieval date.
- Medical questions or advice.
- Missing authentication in `local` mode when configured and used as documented.
- Vulnerabilities in upstream dependencies: report them upstream, and privately
  here if they affect this service.
