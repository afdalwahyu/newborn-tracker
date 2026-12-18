# Claude integration example

Claude is **one example** of an MCP host, not a requirement. This directory
shows both the Claude Desktop configuration file and the Claude Code CLI.

The tracker speaks MCP over stdio only. Claude launches `docker exec -i
newborn-tracker /app/newborn mcp` as a child process; no port or HTTP endpoint is
involved.

## Claude Desktop

Claude Desktop reads MCP servers from its `mcpServers` configuration (see
`claude_desktop_config.json` in this directory):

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

Merge the `newborn-tracker` entry into the existing `mcpServers` object rather
than replacing other servers. `docker exec` inherits the container environment,
so `NEWBORN_*` settings come from the container's `.env`. The example assumes a
running container named `newborn-tracker`.

## Claude Code

Register the same stdio server from the CLI:

```bash
claude mcp add --transport stdio newborn-tracker -- docker exec -i newborn-tracker /app/newborn mcp
```

## Auth modes

* **`local`** is intended for a single trusted host. Claude Desktop and Claude
  Code have no trusted gateway binding a per-message chat sender into the MCP
  call, so they cannot produce a meaningful signed envelope on their own. Set
  `NEWBORN_AUTH_MODE=local` in the container and use the first parent (or
  `NEWBORN_LOCAL_ACTOR`) as the actor.
* **`signed`** requires a trusted gateway adapter that injects `_identity` for
  each call. Claude Desktop does not inject a per-message sender identity, so
  signed mode must be placed behind a trusted gateway/adapter that fronts the
  model and rewrites tool arguments. Without such an adapter the tracker rejects
  the call as `unauthenticated`.

Do not put a sender id in tool arguments; the tool schemas have no such field
and the tracker ignores unverified identity.

See [`../../docs/INTEGRATIONS.md`](../../docs/INTEGRATIONS.md) for the identity
envelope, adapter contract and verification checklist.
