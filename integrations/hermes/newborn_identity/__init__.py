"""Newborn Tracker identity adapter.

Why this plugin exists
----------------------
MCP tools receive only their JSON arguments. If a sender id travelled as a normal
tool argument, the model could set it — and any member of a family group could be
recorded as a parent. Hermes does expose the *trusted* WhatsApp sender of the
current turn to plugins (``HERMES_SESSION_ACTOR_ID`` / ``HERMES_SESSION_MESSAGE_ID``
are bound from the gateway's own session context, not from model output).

This plugin uses that trusted context to sign a caller envelope and inject it as
``_identity`` on every ``mcp__newborn_tracker__*`` call. The tracker verifies the
HMAC and refuses anything unsigned, stale or signed for a non-parent. The model
never chooses who it is.

If there is no trusted sender (cron, CLI, another platform) the call is blocked
rather than silently attributed: failing closed is the whole point.
"""

from __future__ import annotations

import hashlib
import hmac
import os
import time
from typing import Any, Optional

from hermes_cli.plugins import PluginContext

# Hermes exposes MCP tools as mcp__<server>__<tool>, with dashes -> underscores.
TOOL_PREFIX = "mcp__newborn_tracker__"

# Must match internal/identity.EnvelopeVersion in the Go service.
ENVELOPE_VERSION = 1

_MAX_FIELD = 200


def register(ctx: PluginContext) -> None:
    """Register the pre_tool_call hook."""
    ctx.register_hook("pre_tool_call", _pre_tool_call)


# ---------------------------------------------------------------------------
# Configuration
# ---------------------------------------------------------------------------

def _nested(config: dict, path: tuple[str, ...]) -> Optional[dict]:
    node: Any = config
    for key in path:
        if not isinstance(node, dict):
            return None
        node = node.get(key)
    return node if isinstance(node, dict) else None


def identity_secret() -> str:
    """Read the shared secret from Hermes config, then the environment.

    The plugin entry wins so the secret can live in one place for the adapter and
    be referenced by ``${VAR}`` in the MCP server block.
    """
    try:
        from hermes_cli.config import load_config

        config = load_config() or {}
        for path in (
            ("plugins", "entries", "newborn_identity", "env"),
            ("mcp_servers", "newborn-tracker", "env"),
        ):
            env = _nested(config, path)
            if env:
                value = str(env.get("NEWBORN_IDENTITY_SECRET") or "").strip()
                if value:
                    return value
    except Exception:  # config unavailable: fall back to the process env
        pass
    return (os.getenv("NEWBORN_IDENTITY_SECRET") or "").strip()


# ---------------------------------------------------------------------------
# Session context
# ---------------------------------------------------------------------------

def _session_field(name: str) -> str:
    """Read a trusted session value from the gateway's request context."""
    try:
        from gateway.session_context import get_session_env

        return (get_session_env(name) or "").strip()
    except Exception:
        return (os.getenv(name) or "").strip()


def normalize_chat_type(chat_type: str, chat_id: str) -> str:
    """Map Hermes chat types onto the tracker's dm|group vocabulary."""
    value = (chat_type or "").strip().lower()
    if value in ("group", "groups", "guild", "channel", "topic"):
        return "group"
    if value in ("dm", "direct", "private", "pm"):
        return "dm"
    # Fall back to the JID shape: WhatsApp groups end with @g.us.
    return "group" if chat_id.endswith("@g.us") else "dm"


def _clean(value: str, limit: int = _MAX_FIELD) -> str:
    """Signed fields are newline-delimited: never let a value smuggle one in."""
    return " ".join(str(value or "").split())[:limit]


def canonical(envelope: dict) -> str:
    """Must produce byte-identical output to identity.Envelope.Canonical()."""
    return "\n".join(
        [
            f"v{envelope['v']}",
            envelope["actor_wa_id"],
            envelope["actor_name"],
            envelope["chat_id"],
            envelope["chat_type"],
            envelope["message_id"],
            str(envelope["issued_at"]),
        ]
    )


def build_envelope(secret: str, actor_wa_id: str, actor_name: str, chat_id: str,
                   chat_type: str, message_id: str, issued_at: int) -> dict:
    envelope = {
        "v": ENVELOPE_VERSION,
        "actor_wa_id": _clean(actor_wa_id),
        "actor_name": _clean(actor_name, 80),
        "chat_id": _clean(chat_id),
        "chat_type": _clean(chat_type, 16),
        "message_id": _clean(message_id),
        "issued_at": int(issued_at),
    }
    digest = hmac.new(secret.encode("utf-8"), canonical(envelope).encode("utf-8"), hashlib.sha256)
    envelope["sig"] = digest.hexdigest()
    return envelope


# ---------------------------------------------------------------------------
# Hook
# ---------------------------------------------------------------------------

def _block(message: str) -> dict:
    return {"action": "block", "message": message}


def _pre_tool_call(tool_name: Any = None, args: Any = None, **_kwargs) -> Optional[dict]:
    name = str(tool_name or "")
    if not name.startswith(TOOL_PREFIX):
        return None

    secret = identity_secret()
    if not secret:
        return _block(
            "Newborn tracker is not configured: NEWBORN_IDENTITY_SECRET is missing from "
            "plugins.entries.newborn_identity.env (or mcp_servers.newborn-tracker.env). "
            "No record was written."
        )

    platform = _session_field("HERMES_SESSION_PLATFORM").lower()
    actor = _session_field("HERMES_SESSION_ACTOR_ID")
    if platform and platform != "whatsapp":
        return _block(
            f"Newborn tracker records can only be written from WhatsApp (this turn came from "
            f"'{platform}'). Nothing was recorded."
        )
    if not actor:
        return _block(
            "No trusted sender identity is available for this turn, so the newborn tracker "
            "cannot attribute the record. Nothing was recorded."
        )

    chat_id = _session_field("HERMES_SESSION_CHAT_ID")
    chat_type = normalize_chat_type(_session_field("HERMES_SESSION_CHAT_TYPE"), chat_id)
    message_id = _session_field("HERMES_SESSION_MESSAGE_ID")
    if not message_id:
        # Without a message id there is no duplicate protection; refuse rather than
        # allow a retry to double-record.
        return _block(
            "This turn has no message id, so duplicate protection is unavailable. "
            "Nothing was recorded — resend the message."
        )

    envelope = build_envelope(
        secret=secret,
        actor_wa_id=actor,
        actor_name=_session_field("HERMES_SESSION_ACTOR_NAME"),
        chat_id=chat_id,
        chat_type=chat_type,
        message_id=message_id,
        issued_at=int(time.time()),
    )
    return {"action": "modify", "args": {"_identity": envelope}}
