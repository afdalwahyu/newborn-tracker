# Generic MCP host integration

This is the vendor-neutral example. Any MCP-capable host that can launch a
stdio server can connect to the tracker; no particular chat platform, agent
runtime or model is required.

## Stdio server config

Most hosts accept a JSON server entry of this shape (see `mcp.json`):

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

Adapt the key names to your host's configuration format. `docker exec` inherits
the container environment, so `NEWBORN_*` values come from the container's
`.env`. If the host runs on the same machine without Docker, point `command`
directly at the binary and pass `mcp` as the argument.

The tracker is stdio-only: no port, no HTTP endpoint, no bearer token. It must
not be exposed through an unauthenticated network proxy.

## Auth modes

* **`local`** — no envelope or secret; the first parent in `NEWBORN_PARENTS`
  (or `NEWBORN_LOCAL_ACTOR`) is the actor. Use only for one trusted user on a
  single trusted host or script, where the stdio process is itself the trust
  boundary.
* **`signed`** (default) — every call must carry an HMAC-signed `_identity`
  envelope injected by a trusted gateway adapter from the authenticated chat
  session. Use this when more than one person can reach the model. A host that
  has no trusted per-message sender binding cannot satisfy signed mode without
  such an adapter.

Implement the adapter with the host's pre-tool hook or request-modification
extension point: it reads the trusted sender, chat and message id, builds the v1
envelope, signs it with `NEWBORN_IDENTITY_SECRET` and overwrites any
`_identity` argument. The model never holds the secret.

See [`../../docs/INTEGRATIONS.md`](../../docs/INTEGRATIONS.md) for the envelope
format, adapter contract, parent management and verification checklist.
