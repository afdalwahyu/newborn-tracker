#!/usr/bin/env python3
"""End-to-end smoke test against a *running* tracker container.

It talks MCP over stdio through `docker exec`, like any MCP host does, and signs
caller identities like a trusted gateway adapter does.
Use it to prove a deployment works before wiring a chat platform:

    ./scripts/smoke.py --container newborn-tracker
    ./scripts/smoke.py --container newborn-tracker-smoke --reset

Exit code 0 means every check passed. Nothing is left behind except test records
in the target database.
"""

from __future__ import annotations

import argparse
import hashlib
import hmac
import json
import subprocess
import sys
import time
import uuid


class Stdio:
    """Minimal MCP client over a docker exec stdio pipe."""

    def __init__(self, container: str):
        self.proc = subprocess.Popen(
            ["docker", "exec", "-i", container, "/app/newborn", "mcp"],
            stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, bufsize=1,
        )
        self._id = 0

    def _send(self, payload: dict) -> None:
        assert self.proc.stdin
        self.proc.stdin.write(json.dumps(payload) + "\n")
        self.proc.stdin.flush()

    def _read(self):
        assert self.proc.stdout
        line = self.proc.stdout.readline()
        if not line:
            err = ""
            if self.proc.stderr:
                err = self.proc.stderr.read()[-2000:]
            raise RuntimeError(f"server closed the stream. stderr: {err}")
        return json.loads(line)

    def request(self, method: str, params: dict | None = None) -> dict:
        self._id += 1
        rid = self._id
        self._send({"jsonrpc": "2.0", "id": rid, "method": method, "params": params or {}})
        while True:
            msg = self._read()
            if msg.get("id") == rid:
                if "error" in msg:
                    raise RuntimeError(f"{method} failed: {msg['error']}")
                return msg.get("result", {})

    def notify(self, method: str, params: dict | None = None) -> None:
        self._send({"jsonrpc": "2.0", "method": method, "params": params or {}})

    def initialize(self) -> dict:
        result = self.request("initialize", {
            "protocolVersion": "2025-06-18",
            "capabilities": {},
            "clientInfo": {"name": "smoke-test", "version": "1.0.0"},
        })
        self.notify("notifications/initialized")
        return result

    def call(self, name: str, args: dict) -> tuple[bool, dict]:
        result = self.request("tools/call", {"name": name, "arguments": args})
        structured = result.get("structuredContent")
        if structured is None:
            structured = json.loads(result["content"][0]["text"])
        return bool(result.get("isError")), structured

    def close(self) -> None:
        if self.proc.stdin:
            self.proc.stdin.close()
        try:
            self.proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            self.proc.kill()


def envelope(secret: str, actor: str, name: str, chat_id: str, chat_type: str, message_id: str) -> dict:
    body = {
        "v": 1,
        "actor_wa_id": actor,
        "actor_name": name,
        "chat_id": chat_id,
        "chat_type": chat_type,
        "message_id": message_id,
        "issued_at": int(time.time()),
    }
    canonical = "\n".join([
        "v1", body["actor_wa_id"], body["actor_name"], body["chat_id"],
        body["chat_type"], body["message_id"], str(body["issued_at"]),
    ])
    body["sig"] = hmac.new(secret.encode(), canonical.encode(), hashlib.sha256).hexdigest()
    return body


CHECKS: list[tuple[str, bool]] = []


def check(label: str, ok: bool, detail: str = "") -> None:
    CHECKS.append((label, ok))
    print(f"{'PASS' if ok else 'FAIL'}  {label}{(' — ' + detail) if detail and not ok else ''}")


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--container", required=True)
    ap.add_argument("--father", default="628111111111@s.whatsapp.net")
    ap.add_argument("--mother", default="628222222222@s.whatsapp.net")
    ap.add_argument("--group", default="120000000000000000@g.us")
    args = ap.parse_args()

    secret = subprocess.check_output(
        ["docker", "exec", args.container, "printenv", "NEWBORN_IDENTITY_SECRET"], text=True
    ).strip()
    if not secret:
        print("FAIL  container has no NEWBORN_IDENTITY_SECRET")
        return 1

    father = envelope(secret, args.father, "Parent One", args.group, "group", f"SMOKE-{uuid.uuid4().hex}")
    mother = envelope(secret, args.mother, "Parent Two", args.group, "group", f"SMOKE-{uuid.uuid4().hex}")
    outsider = envelope(secret, "628999999999@s.whatsapp.net", "Guest", args.group, "group", "SMOKE-X")
    forged = dict(father, sig="0" * 64)

    client = Stdio(args.container)
    try:
        info = client.initialize()
        check("MCP handshake", info.get("serverInfo", {}).get("name") == "newborn-tracker",
              json.dumps(info.get("serverInfo")))

        tools = client.request("tools/list", {})["tools"]
        names = {t["name"] for t in tools}
        expected = {"record_feeding", "record_diaper", "record_measurement", "record_immunization",
                    "get_daily_summary", "query_events", "correct_event", "get_baby_profile",
                    "assess_growth", "get_growth_chart", "get_immunization_status"}
        check("all eleven tools listed", names == expected, f"got {sorted(names)}")

        is_err, body = client.call("record_diaper", {"classification": "wet"})
        check("unsigned call rejected", is_err and body["error"]["code"] == "unauthenticated")

        is_err, body = client.call("record_diaper", {"classification": "wet", "_identity": forged})
        check("forged signature rejected", is_err and body["error"]["code"] == "unauthenticated")

        is_err, body = client.call("record_diaper", {"classification": "wet", "_identity": outsider})
        check("non-parent rejected", is_err and body["error"]["code"] == "unauthorized_sender")

        is_err, body = client.call("get_baby_profile", {"_identity": father})
        if is_err and body["error"]["code"] == "conflict":
            print("      (no baby profile yet — create one with `newborn profile init` first)")
            return 1
        check("profile readable by parent", not is_err, json.dumps(body.get("error")))

        feed_args = {
            "mode": "breastfeeding", "breast_side": "left", "duration_min": 11,
            "swallow_observed": True, "transfer_status": "effective",
            "_identity": father,
        }
        is_err, body = client.call("record_feeding", feed_args)
        check("father records feeding", not is_err, json.dumps(body.get("error")))
        event_id = body["data"]["event"]["event_id"] if not is_err else None

        is_err, repeat = client.call("record_feeding", feed_args)
        check("identical replay deduped", not is_err and repeat["data"]["duplicate"] is True)

        # One message reporting several events must store several rows.
        is_err, first = client.call("record_diaper", {
            "classification": "wet", "occurred_at": "2026-11-20T23:10", "_identity": mother,
        })
        is_err2, second = client.call("record_diaper", {
            "classification": "meconium", "occurred_at": "2026-11-20T20:30", "_identity": mother,
        })
        check("two events in one message both stored",
              not is_err and not is_err2
              and not first["data"]["duplicate"] and not second["data"]["duplicate"],
              json.dumps(body.get("error")))

        is_err, body = client.call("record_diaper", {"classification": "transitional", "_identity": mother})
        check("mother records diaper", not is_err, json.dumps(body.get("error")))

        is_err, body = client.call("query_events", {
            "from_date": time.strftime("%Y-%m-%d", time.localtime()), "_identity": mother,
        })
        check("both parents see shared history", not is_err and body["data"]["total_matching"] >= 2,
              json.dumps(body.get("data", {}).get("total_matching")))

        is_err, body = client.call("get_daily_summary", {"_identity": mother})
        feeding = body["data"]["feeding"] if not is_err else {}
        check("summary reports the feed", not is_err and feeding.get("attempts", 0) >= 1,
              json.dumps(feeding))
        check("summary refuses to judge adequacy",
              body.get("data", {}).get("data_quality", {}).get("adequacy_assessment") == "not_provided")

        is_err, body = client.call("correct_event", {
            "event_id": event_id, "reason": "smoke test correction",
            "feeding": {"mode": "breastfeeding", "breast_side": "right", "duration_min": 11,
                        "swallow_observed": True, "transfer_status": "effective"},
            "_identity": mother,
        })
        check("correction applies with history",
              not is_err and body["data"]["event"]["revision"] == 2 and len(body["data"]["history"]) == 1,
              json.dumps(body.get("error")))
    finally:
        client.close()

    failed = [label for label, ok in CHECKS if not ok]
    print(f"\n{len(CHECKS) - len(failed)}/{len(CHECKS)} checks passed")
    return 0 if not failed else 1


if __name__ == "__main__":
    sys.exit(main())
