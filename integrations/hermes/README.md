# Hermes adapter example

Hermes is **one example** of a signed-mode host, not a requirement. The tracker
works with any MCP-capable host; see [`../../docs/INTEGRATIONS.md`](../../docs/INTEGRATIONS.md).

Hermes supports stdio MCP servers (`command` + `args`) and a `pre_tool_call`
plugin hook that can return `{"action": "modify", "args": {...}}`. A signed-mode
adapter uses that hook to inject the `_identity` envelope before the tool
executes. A trusted gateway binds the real sender of each inbound message into
request-scoped session environment variables before the model runs, for example:

```
HERMES_SESSION_ACTOR_ID
HERMES_SESSION_ACTOR_NAME
HERMES_SESSION_CHAT_ID
HERMES_SESSION_CHAT_TYPE
HERMES_SESSION_MESSAGE_ID
HERMES_SESSION_PLATFORM
```

The adapter plugin, installed in the host's plugin tree, reads those trusted
values on every `pre_tool_call`, builds the v1 envelope, signs it with
`NEWBORN_IDENTITY_SECRET` and overwrites any `_identity` argument. The model
never sees the secret and has no tool argument that names a sender. The plugin
itself is deployment-specific and is not bundled in this repository.

## Auth modes

* **Signed mode** needs this adapter/plugin: the plugin mints `_identity` for
  every call. Without it, calls are rejected as `unauthenticated`.
* **Local mode** (`NEWBORN_AUTH_MODE=local`) needs no plugin or secret. Any MCP
  client that can run the stdio command may call the tools as the single
  configured local parent. Use it only on a single trusted host.

## MCP server entry

Add to `~/.hermes/config.yaml` (paths and plugin names are examples):

```yaml
mcp_servers:
  newborn-tracker:
    command: docker
    args: ["exec", "-i", "newborn-tracker", "/app/newborn", "mcp"]
    enabled: true
```

`docker exec` inherits the container's environment, so `NEWBORN_*` values come
from the container's `.env`; nothing secret needs to be repeated in the host
config for the tracker side. If `docker` is not on the gateway's `PATH`, use its
absolute path.

## Adapter plugin entry

Enable the identity adapter and give it the same secret as the container,
preferably by variable reference rather than a literal:

```yaml
plugins:
  enabled:
    - newborn_identity
  entries:
    newborn_identity:
      env:
        NEWBORN_IDENTITY_SECRET: ${NEWBORN_IDENTITY_SECRET}
```

The plugin's `pre_tool_call` hook reads the trusted session values above and
injects the signed `_identity`:

```
v1
<actor_wa_id>
<actor_name>
<chat_id>
<chat_type>
<message_id>
<issued_at>
```

signed with HMAC-SHA256 using `NEWBORN_IDENTITY_SECRET`. The tracker verifies the
signature and freshness before resolving the sender to a parent.

## Applying and verifying

Plugin hooks usually go live when the plugin is enabled; MCP tool registration is
bound per session, so start a new session or reload MCP tools after adding the
server. Then:

1. Confirm the host lists the newborn-tracker tools.
2. Ask a parent in chat to record an event; confirm one row is attributed to
   that sender.
3. Confirm a call without identity is rejected as `unauthenticated` and a
   non-parent is rejected as `unauthorized_sender`.
4. Confirm a retried identical call returns `duplicate: true`.

See [`../../docs/INTEGRATIONS.md`](../../docs/INTEGRATIONS.md) for the full
envelope spec, adapter contract and checklist.
