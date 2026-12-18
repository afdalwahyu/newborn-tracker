# Integrations

This document describes how the tracker fits into any MCP-capable host. Vendor
names below are examples, not requirements. The tracker has no preferred chat
platform, agent runtime or model.

Example host configurations live under `integrations/`:

* [`integrations/generic/`](../integrations/generic/) — plain stdio MCP server
  configuration and auth guidance.
* [`integrations/claude/`](../integrations/claude/) — Claude Desktop and Claude
  Code examples.
* [`integrations/chatgpt/`](../integrations/chatgpt/) — ChatGPT/Codex config
  example and the remote-transport limitation.
* [`integrations/hermes/`](../integrations/hermes/) — one example signed-mode
  gateway adapter using a pre-tool hook.

## 1. Architecture

```
Chat platform (WhatsApp, Telegram, ...)
   │
   ▼
Gateway / adapter  ── binds trusted sender, chat and message context
   │
   ├─ adapter hook / request modification (signed mode)
   │     signs the caller identity and injects it as `_identity`
   ▼
MCP host / agent  ──► model  ──► MCP tool call
   │
   ▼
docker exec -i newborn-tracker /app/newborn mcp      (stdio, inside the container)
   │  verifies the signature and freshness, resolves the parent,
   │  rejects unknown senders, writes with a per-message idempotency key
   ▼
SQLite (WAL) in the tracker data volume
```

**MCP transport is stdio only.** The server is launched as a child process and
speaks JSON-RPC over stdin/stdout (`newborn mcp`). It publishes no network ports,
has no HTTP MCP endpoint, no bearer token and no TLS listener. In the Docker
deployment the host invokes `docker exec -i newborn-tracker /app/newborn mcp`, so
the process runs inside the container and sees the same SQLite database and WAL
settings as the `serve` process.

**No per-call identity is inherently passed to MCP tools.** Tool calls carry only
their arguments. A sender id supplied as a normal tool argument would be
model-authored and forgeable, because the model can put any value there. The
tracker therefore never accepts a sender id from a tool argument; the speaker is
identified by an envelope that a trusted adapter injects out of band.

## 2. Authentication modes

`NEWBORN_AUTH_MODE` selects one of two modes.

### `local`

One trusted user on a stdio connection. No envelope, adapter or shared secret is
required. The actor is `NEWBORN_LOCAL_ACTOR` if set, otherwise the first parent
in `NEWBORN_PARENTS`. Use this only where the process itself is the trust
boundary: a single-user desktop MCP client, a script, or a dedicated host. Do not
use it when several people can reach the model through one shared agent.

### `signed` (default)

Every tool call, reads included, must carry a valid HMAC-signed `_identity`
envelope. A trusted gateway adapter mints it from the authenticated chat session
before the tool executes. Use this when more than one person can reach the model —
for example a family group chat. Signed mode needs an adapter or plugin; local
mode does not.

The adapter holds `NEWBORN_IDENTITY_SECRET`; the tracker and the adapter share the
same value. The model never holds the secret and cannot compute a valid signature.

## 3. Identity envelope — v1

The envelope is a JSON object passed in the `_identity` tool argument:

```json
{
  "v": 1,
  "actor_wa_id": "628111111111@s.whatsapp.net",
  "actor_name": "Parent One",
  "chat_id": "120000000000000000@g.us",
  "chat_type": "group",
  "message_id": "MSG-...",
  "issued_at": 1732254000,
  "sig": "<64 lowercase hex characters>"
}
```

Requirements:

* `v` must be `1`; `chat_type` must be `dm` or `group`; `message_id` is required for
  duplicate protection.
* `actor_wa_id`, `actor_name`, `chat_id`, `chat_type`, `message_id` and
  `issued_at` are signed. `issued_at` is Unix time in seconds.
* `sig` is lowercase hex HMAC-SHA256 over the canonical byte string below, using
  the shared secret as the HMAC key.
* The model never holds the secret. The only place identity is minted is the
  trusted gateway adapter.

### Canonical string

Exactly seven fields joined by newline (`\n`, no trailing newline), with no JSON
serialisation and no escaping:

```
v1
<actor_wa_id>
<actor_name>
<chat_id>
<chat_type>
<message_id>
<issued_at>
```

Example for the envelope above:

```
v1
628111111111@s.whatsapp.net
Parent One
120000000000000000@g.us
group
MSG-...
1732254000
```

The adapter and the tracker must produce byte-identical canonical strings. A
change to this format requires a new envelope version.

### Freshness and rejection

The tracker checks `issued_at` against the current time in both directions. A
skew larger than `NEWBORN_IDENTITY_MAX_SKEW` (default `5m`) is rejected as stale.

Tool errors are stable and distinguishable:

| Condition | Error code |
| --- | --- |
| no `_identity`, missing signature, malformed envelope | `unauthenticated` |
| bad signature or wrong secret | `unauthenticated` |
| stale or future `issued_at` | `unauthenticated` |
| valid signature but sender is not a configured parent | `unauthorized_sender` |
| valid signature but parent is deactivated | `unauthorized_sender` |

Rejections apply to reads as well as writes: an unknown sender gets no data at
all. The model receives the error JSON as the tool result and should relay it
rather than invent success.

**Replay limitation, stated explicitly:** an envelope is replayable within
`NEWBORN_IDENTITY_MAX_SKEW` by a model that echoes a previous call's arguments.
Duplicate protection caps that to returning the same event with
`duplicate: true`. Closing the window completely needs a one-time nonce store
keyed by message id in both adapter and tracker; it is not part of this MVP.

## 4. Adapter contract

A gateway adapter is a small trusted component that sits between the chat
gateway and the MCP host. It does not call the tracker itself; it modifies each
tool call before the host executes it.

The adapter must:

1. Read the authenticated sender, chat and message id from the gateway's trusted
   session context — never from model output, conversation text or tool
   arguments.
2. Build the v1 envelope and compute `sig` with the shared secret.
3. Inject the envelope as the `_identity` argument through the host's
   pre-tool-call hook or request-modification extension point. It must overwrite
   any model-supplied `_identity`, not merge with or trust it.
4. Keep the secret out of the model's context, prompts and tool schemas.
5. Use a stable `message_id` for each inbound chat message, so retries of the
   same message dedupe while separate events in one message still store
   separately.

The host extension point differs per product: a plugin hook, a request
interceptor, a wrapper process, or a local proxy. Any mechanism that reliably
rewrites the outgoing `tools/call` arguments is sufficient. If the host has no
trusted per-message identity to bind (for example a desktop MCP client that only
knows the local user), do not try to fake one: use `local` mode only on a single
trusted host, or place a trusted gateway adapter in front of the model.

## 5. Duplicate protection and idempotency

The tracker stores an `idempotency_key` with `UNIQUE` enforcement. The key covers
the event kind, the gateway `message_id`, the explicitly stated `occurred_at` and
a fingerprint of the clinical content.

* An identical retry of the same call returns the original event with
  `duplicate: true`.
* One chat message that reports several events ("BAB jam 00.30, BAK jam 03.10")
  stores several rows, one per event, each with its own content fingerprint.
* An omitted `occurred_at` stays out of the key so retries remain stable.

## 6. Parent management

Parents are seeded from `NEWBORN_PARENTS` on every start using an upsert that
never deletes. The allow-list is the authority for who may read and write.

* To change the allow-list, edit `NEWBORN_PARENTS` and restart the container.
* Deactivate immediately without redeploying:
  `docker exec newborn-tracker /app/newborn parents deactivate --wa-id 628...@s.whatsapp.net`
* The same person may appear as a phone-number JID in one chat and a privacy
  `@lid` in another; list both exact identifiers in `alt_wa_ids` so attribution
  stays correct. Matching is exact, never fuzzy or prefix-based.
* Deactivation is an operator decision and survives restarts.
* The model has no tool that edits the parent allow-list.

## 7. Verification checklist

Run after wiring an MCP host or changing the auth mode:

```bash
# 1. Container is healthy and the database answers
docker ps --filter name=newborn-tracker
docker exec newborn-tracker /app/newborn healthcheck && echo OK

# 2. Parents are configured as intended
docker exec newborn-tracker /app/newborn parents list

# 3. MCP host sees the tools
#    Use the host's own MCP listing command (or its UI).
#    Expect eleven newborn-tracker tools.

# 4. Signed mode end to end: record a wet diaper from a parent's chat.
#    Expect one row, attributed to that sender.
docker exec newborn-tracker /app/newborn backup --list
```

Then verify the rejection paths:

* a call without `_identity` returns `unauthenticated`;
* a call with a tampered signature or wrong secret returns `unauthenticated`;
* a correctly signed call from a non-parent returns `unauthorized_sender`;
* replaying the same message returns the original event with `duplicate: true`;
* the read tools also require identity in signed mode;
* logs show tool names, outcome codes and identifiers only — never notes,
  observations or amounts.

A rejected call looks like this to the model:

```json
{"ok": false, "error": {"code": "unauthorized_sender",
 "message": "this WhatsApp sender is not an authorized parent for this baby's records.",
 "hint": "Only the two configured parents can read or record. ..."}}
```
