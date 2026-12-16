# Hermes integration — what was inspected, what was chosen, why

This document is the Phase 0 record plus the exact configuration to apply. Everything
here was verified against the live deployment at `/root/.hermes/hermes-agent`
(Hermes Agent `vgit.3b42157`, profile `default`), not from documentation guesses.

## 1. What the existing deployment actually supports

**MCP transport — stdio only.** `~/.hermes/config.yaml` declares MCP servers with a
`command` + `args` + `env` shape:

```yaml
mcp_servers:
  tapo-c230:
    command: /root/.hermes/installs/.../venv/bin/python3
    args: [/root/.hermes/tapo-mcp.py]
    env: { ... }
    enabled: true
```

The transport layer (`tools/mcp_tool_transport.py`, `_stdio_launch`) spawns that
command and speaks JSON-RPC over stdin/stdout. HTTP/Streamable-HTTP entries (`url:`,
`headers:`) exist in the code path, but every MCP server in this deployment is stdio,
and stdio gives us strictly less attack surface: no listener, no bearer token, no TLS
to terminate.

**No per-call identity is passed to MCP tools.** MCP tool calls carry only their
arguments. Hermes has an `identity_header` option, but it supports only a static value
or the profile name (`tools/mcp_tool_errors.py::_resolve_identity_header`) — it cannot
carry the WhatsApp sender of the current message. So a sender id passed as a tool
argument would be model-authored and forgeable.

**Trusted sender identity *is* available to plugins.** The gateway binds the real
sender of each inbound message into request-scoped context variables before the model
runs, and exports them to subprocesses (`gateway/run.py::_set_session_env` →
`gateway/session_context.py`). Verified live from inside a WhatsApp DM session:

```
HERMES_SESSION_ACTOR_ID=628111111111@s.whatsapp.net
HERMES_SESSION_ACTOR_NAME=Afdal Wahyu
HERMES_SESSION_CHAT_ID=100000000000001@lid
HERMES_SESSION_CHAT_TYPE=dm
HERMES_SESSION_MESSAGE_ID=00000000000000000000000000000000
HERMES_SESSION_PLATFORM=whatsapp
```

`pre_tool_call` hooks may return `{"action": "modify", "args": {...}}`
(`hermes_cli/plugins.py::_get_pre_tool_call_directive_details`), and the modified
arguments are what the tool actually receives (`agent/tool_executor.py:668`). That is
the supported extension point for injecting trusted data.

**Deployment conventions.** Docker Compose v2 (`docker compose`), Traefik v2.11
fronting public services on the external `proxy` network with ACME. The tracker needs
neither: it publishes no ports and joins an `internal` bridge network, so it stays off
Traefik entirely. It also must not consume a public hostname — the requirement is
"no public unauthenticated endpoints".

## 2. Chosen integration

```
WhatsApp message
   │
   ▼
Hermes gateway  ── binds trusted actor/message/chat context (contextvars)
   │
   ├─ pre_tool_call hook  (plugin: newborn_identity)
   │     signs {actor_wa_id, chat_id, chat_type, message_id, issued_at} with
   │     HMAC-SHA256(NEWBORN_IDENTITY_SECRET) and injects it as `_identity`
   ▼
mcp__newborn_tracker__record_feeding   (MCP tool call with _identity)
   │
   ▼
docker exec -i newborn-tracker /app/newborn mcp      (stdio, inside the container)
   │  verifies signature + freshness, resolves parent by WhatsApp JID,
   │  rejects anything else, writes with an idempotency key from message_id
   ▼
SQLite (WAL) in the newborn-tracker-data volume
```

Three properties fall out of this design:

1. **The model cannot impersonate a parent.** `_identity` is overwritten by the
   plugin on every call; the tracker verifies a signature the model cannot compute
   (the secret is never in the model's context) and ignores any sender-like fields in
   the arguments — the tool schemas contain none.
2. **Unknown senders get nothing.** A group member who is not one of the two
   configured parents fails signature→parent resolution with `unauthorized_sender`,
   for both writes and reads.
3. **Duplicate deliveries are harmless.** The idempotency key is
   `sha256(kind|message_id)` using the gateway's message id, so a retried or
   double-delivered turn returns the existing event with `duplicate: true`.

**Limitation, stated explicitly:** the envelope is replayable *within*
`NEWBORN_IDENTITY_MAX_SKEW` (default 5 min) by a model that echoes a previous call's
arguments. Duplicate protection caps the damage to "the same event is reported twice
(both deduped)". Closing that fully would need a one-time nonce store keyed by message
id in both plugin and tracker; it is deliberately out of scope for this MVP. If the
deployment later moves MCP to a remote transport, the same envelope travels in an
`Authorization` header instead, and this plugin remains the only place identity is
minted.

## 3. Apply the configuration

### 3.1 Secret

```bash
openssl rand -hex 32          # -> NEWBORN_IDENTITY_SECRET
```

Put the **same** value in three places:

* `deploy/.env` → `NEWBORN_IDENTITY_SECRET=...` (the container)
* `~/.hermes/config.yaml` → `plugins.entries.newborn_identity.env` (the adapter)
* the Bitwarden Secrets Manager project `hermes`, if you prefer `${VAR}` references

Do not put the literal secret in the MCP server block if you use BSM:
`${NEWBORN_IDENTITY_SECRET}` resolves from the BSM project at startup.

### 3.2 MCP server block

Append to `~/.hermes/config.yaml` (the file already has an `mcp_servers:` map):

```yaml
mcp_servers:
  newborn-tracker:
    command: docker
    args: ["exec", "-i", "newborn-tracker", "/app/newborn", "mcp"]
    enabled: true
```

Notes:

* `docker exec` inherits the container's environment, so `NEWBORN_*` values come from
  `deploy/.env`; nothing secret is repeated in the Hermes config.
* The MCP process runs inside the container, so it sees the same SQLite file with the
  same WAL/journal settings as the `serve` process. Both use a 5 s busy timeout and one
  connection each.
* If `docker` is not on the gateway's PATH (unusual on this host — it is at
  `/usr/bin/docker`), use the absolute path.

### 3.3 Plugin block

```yaml
plugins:
  enabled:
    - camera
    - env_shield
    - rtk-rewrite
    - tapo_notifications
    - newborn_identity
  entries:
    newborn_identity:
      env:
        NEWBORN_IDENTITY_SECRET: ${NEWBORN_IDENTITY_SECRET}
```

Install the plugin from this repo (it is symlinked into `~/.hermes/plugins`, matching
the deployment convention for the other four plugins):

```bash
ln -sfn /root/newborn-tracker/integrations/hermes/newborn_identity \
        /root/.hermes/plugins/newborn_identity
hermes plugins list      # should list newborn_identity as loaded
```

### 3.4 Load it into the running agent

Two different lifetimes:

* **Plugin hooks go live immediately.** Enabling the plugin reports "Gateway
  reloaded plugins — active in the running gateway now: hooks", so the identity
  adapter starts enforcing without a new session.
* **MCP tools bind per session.** `hermes mcp add …` registers the server and prints
  the two ways to pick it up in an open session: a new session, or `/reload-mcp`.
  Until then the seven `mcp__newborn_tracker__*` tools are absent from the toolset.

Config sections outside `plugins` and `mcp_servers` are parsed at agent init and take
effect the next time the agent starts. Beginning or ending that process is the
operator's decision from a shell outside the agent, never something a task does
mid-run.

## 4. Verification checklist (run after restart)

Verified on this deployment (2026-11-22):

* `hermes mcp add newborn-tracker …` → `✓ Connected! Found 6 tool(s)`
* `docker exec newborn-tracker /app/newborn healthcheck` → exit 0, `schema_version 3`
* Smoke test through `docker exec` on a throwaway container → **13/13** checks
* Plugin unit tests → **11/11**; `go test ./...` → green, including a real stdio MCP e2e

```bash
# 1. Tools are visible to the model
hermes mcp list                      # newborn-tracker should appear with 6 tools

# 2. The container is healthy and the DB answers
docker ps --filter name=newborn-tracker
docker exec newborn-tracker /app/newborn healthcheck && echo OK

# 3. Identity is enforced end to end: ask in WhatsApp "record a wet diaper".
#    Expected: one row in the DB, attributed to the sender.
docker exec newborn-tracker /app/newborn parents list
docker exec newborn-tracker /app/newborn backup --list
```

What a *rejected* call looks like to the model (it receives this JSON as the tool
result, and should relay it rather than invent success):

```json
{"ok":false,"error":{"code":"unauthorized_sender",
 "message":"this WhatsApp sender is not an authorized parent for this baby's records.",
 "hint":"Only the two configured parents can read or record. ..."}}
```

## 5. Adding or removing a parent

Parents are seeded from `NEWBORN_PARENTS` on every start (upsert, never delete). To
change the allow-list:

1. Edit `NEWBORN_PARENTS` in `deploy/.env` and `docker compose up -d`. Adding a third
   parent is possible but the product intent is two.
2. Deactivate immediately without redeploying:
   `docker exec newborn-tracker /app/newborn parents deactivate --wa-id 628...@s.whatsapp.net`

Every change here is a human decision by design: the model has no tool that edits the
parent allow-list.
