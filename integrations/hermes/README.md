# Hermes integration

The identity adapter plugin lives in the **agent's** plugin tree, not here:

```
/root/hermes-evolution/plugins/newborn_identity/     # canonical, git-tracked
~/.hermes/plugins/newborn_identity                   # live path (symlinked tree)
```

It is there because `~/.hermes/plugins` is a symlink into the evolution repo, so a
second copy inside this project would be exactly the drift that layout exists to
prevent. Its unit tests run from that directory:

```bash
cd /root/hermes-evolution/plugins/newborn_identity
PYTHONPATH=/root/.hermes/hermes-agent python3 test_plugin.py
```

This directory documents how the two sides fit together:

* `../../docs/HERMES.md` — Phase 0 findings, the MCP stdio decision, the identity
  protocol, config snippets and the post-restart verification checklist.
* `mcp-server.yaml` — the `mcp_servers` block that is registered in
  `~/.hermes/config.yaml` (`hermes mcp add` writes it).

Protocol summary: the plugin signs
`v1\n<actor_wa_id>\n<actor_name>\n<chat_id>\n<chat_type>\n<message_id>\n<issued_at>`
with HMAC-SHA256 using `NEWBORN_IDENTITY_SECRET`, injects the envelope as
`_identity` through `pre_tool_call {"action": "modify"}`, and the tracker verifies
it before resolving the sender to a parent. The model never sees the secret and has
no tool argument that names a sender.
