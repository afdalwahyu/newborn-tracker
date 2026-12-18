# ChatGPT / Codex integration example

ChatGPT and Codex are **examples** of MCP hosts, not requirements. This
directory shows the Codex configuration file for the local stdio server and
states the ChatGPT web limitation honestly.

The tracker speaks MCP over stdio only: it is launched as `docker exec -i
newborn-tracker /app/newborn mcp` and has no HTTP/HTTPS MCP endpoint.

## ChatGPT desktop app, Codex CLI and IDE extension

The ChatGPT desktop app, Codex CLI and the Codex IDE extension share
`~/.codex/config.toml`. Add the stdio server table shown in
`codex-config.toml`:

```toml
[mcp_servers.newborn-tracker]
command = "docker"
args = ["exec", "-i", "newborn-tracker", "/app/newborn", "mcp"]
```

Keep any existing `[mcp_servers.*]` tables. `docker exec` inherits the
container's environment, so `NEWBORN_*` values come from the container's
`.env`. The container name and `docker` path are examples.

## ChatGPT web limitation

ChatGPT web (the hosted product) only connects to **remote HTTPS MCP servers**,
or to a server exposed through a **Secure MCP Tunnel**. It cannot launch a local
stdio process. Because this service is stdio-only and has no HTTP MCP endpoint,
ChatGPT web cannot connect to it directly.

To use ChatGPT web you must supply a tunnel or remote bridge: a trusted gateway
that exposes an HTTPS MCP endpoint and launches the tracker over stdio behind it,
injecting signed identity from the authenticated chat session. That bridge is
outside this repository. Do not expose the stdio server through an unauthenticated
proxy.

## Auth modes

* **`local`** works for the desktop app / Codex CLI / IDE extension on a single
  trusted host: set `NEWBORN_AUTH_MODE=local` in the container and call the tools
  as the first parent or `NEWBORN_LOCAL_ACTOR`. There is no per-message sender
  binding.
* **`signed`** requires a trusted gateway adapter that injects `_identity` per
  call. A plain local Codex/desktop session does not inject a per-message sender
  identity, so signed mode needs such an adapter in front of the model (for
  ChatGPT web, that is the remote bridge/tunnel gateway). Without it calls are
  rejected as `unauthenticated`.

See [`../../docs/INTEGRATIONS.md`](../../docs/INTEGRATIONS.md) for the identity
envelope, adapter contract and verification checklist.
