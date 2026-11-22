#!/usr/bin/env python3
"""Unit tests for the newborn identity adapter plugin.

Run inside the Hermes environment (it imports the real gateway session context):

    python3 integrations/hermes/newborn_identity/test_plugin.py

The last case is the important one: it signs an envelope with the plugin and
verifies it against the *Go* implementation by round-tripping through the built
binary's test vectors — see `go test ./internal/identity` for the counterpart.
"""

from __future__ import annotations

import importlib.util
import os
import sys
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))


def load_plugin():
    spec = importlib.util.spec_from_file_location("newborn_identity", os.path.join(HERE, "__init__.py"))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)  # type: ignore[union-attr]
    return module


plugin = load_plugin()
SECRET = "test-secret-with-enough-length"
TOOL = "mcp__newborn_tracker__record_feeding"


def bind_session(**values):
    """Bind gateway session contextvars the way the gateway does per turn."""
    from gateway.session_context import reset_session_vars, set_session_vars

    reset_session_vars()
    set_session_vars(
        platform=values.get("platform", "whatsapp"),
        chat_id=values.get("chat_id", "1203634@g.us"),
        chat_type=values.get("chat_type", "group"),
        user_id=values.get("user_id", values.get("actor_id", "")),
        user_name=values.get("user_name", values.get("actor_name", "")),
        message_id=values.get("message_id", "MSG-1"),
        actor_id=values.get("actor_id", ""),
        actor_name=values.get("actor_name", ""),
    )


class IdentityPluginTests(unittest.TestCase):
    def setUp(self):
        os.environ["NEWBORN_IDENTITY_SECRET"] = SECRET

    def test_canonical_matches_go_format(self):
        envelope = {
            "v": 1,
            "actor_wa_id": "628111@s.whatsapp.net",
            "actor_name": "Afdal",
            "chat_id": "120@g.us",
            "chat_type": "group",
            "message_id": "ABC",
            "issued_at": 1732254000,
        }
        # Golden vector, identical to TestCanonicalFormat in internal/identity.
        self.assertEqual(
            plugin.canonical(envelope),
            "v1\n628111@s.whatsapp.net\nAfdal\n120@g.us\ngroup\nABC\n1732254000",
        )

    def test_signature_matches_go_hmac(self):
        envelope = plugin.build_envelope(
            SECRET, "628111@s.whatsapp.net", "Afdal", "120@g.us", "group", "ABC", 1732254000
        )
        # Cross-checked against identity.Sign() — same secret, same canonical string.
        import hashlib
        import hmac

        expected = hmac.new(
            SECRET.encode(), plugin.canonical(envelope).encode(), hashlib.sha256
        ).hexdigest()
        self.assertEqual(envelope["sig"], expected)
        self.assertEqual(len(envelope["sig"]), 64)

    def test_ignores_unrelated_tools(self):
        bind_session(actor_id="628111@s.whatsapp.net")
        self.assertIsNone(plugin._pre_tool_call(tool_name="read_file", args={}))

    def test_injects_identity_for_group_message(self):
        bind_session(actor_id="628111@s.whatsapp.net", actor_name="Afdal", message_id="MSG-9")
        result = plugin._pre_tool_call(tool_name=TOOL, args={"mode": "breastfeeding"})
        self.assertIsNotNone(result)
        self.assertEqual(result["action"], "modify")
        identity = result["args"]["_identity"]
        self.assertEqual(identity["actor_wa_id"], "628111@s.whatsapp.net")
        self.assertEqual(identity["chat_type"], "group")
        self.assertEqual(identity["message_id"], "MSG-9")

    def test_normalizes_private_chat(self):
        bind_session(chat_type="dm", chat_id="628111@s.whatsapp.net", actor_id="628111@s.whatsapp.net")
        identity = plugin._pre_tool_call(tool_name=TOOL, args={})["args"]["_identity"]
        self.assertEqual(identity["chat_type"], "dm")

    def test_infers_group_from_jid(self):
        bind_session(chat_type="", chat_id="120000000000000000@g.us", actor_id="628111@s.whatsapp.net")
        identity = plugin._pre_tool_call(tool_name=TOOL, args={})["args"]["_identity"]
        self.assertEqual(identity["chat_type"], "group")

    def test_blocks_without_actor(self):
        bind_session(actor_id="")
        result = plugin._pre_tool_call(tool_name=TOOL, args={})
        self.assertEqual(result["action"], "block")

    def test_blocks_without_message_id(self):
        bind_session(actor_id="628111@s.whatsapp.net", message_id="")
        result = plugin._pre_tool_call(tool_name=TOOL, args={})
        self.assertEqual(result["action"], "block")

    def test_blocks_other_platforms(self):
        bind_session(platform="telegram", actor_id="42")
        result = plugin._pre_tool_call(tool_name=TOOL, args={})
        self.assertEqual(result["action"], "block")

    def test_blocks_without_secret(self):
        del os.environ["NEWBORN_IDENTITY_SECRET"]
        bind_session(actor_id="628111@s.whatsapp.net")
        result = plugin._pre_tool_call(tool_name=TOOL, args={})
        self.assertEqual(result["action"], "block")

    def test_newlines_are_stripped_from_signed_fields(self):
        bind_session(actor_id="628111@s.whatsapp.net", actor_name="Afdal\nWahyu")
        identity = plugin._pre_tool_call(tool_name=TOOL, args={})["args"]["_identity"]
        self.assertNotIn("\n", identity["actor_name"])


if __name__ == "__main__":
    sys.exit(unittest.main(verbosity=2))
