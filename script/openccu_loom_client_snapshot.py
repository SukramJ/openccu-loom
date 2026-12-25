#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The openccu-loom Authors.
"""Pull a model snapshot from a running openccu-loom daemon via the REST surface.

Fetches `GET /api/v1/snapshot` and writes the answer to a file as indented
JSON with sorted keys. The file has the shape of that endpoint, not the one of
`notes/parity/model_snapshot_schema.md`, so `script/model_snapshot_diff.py`
cannot compare it with the model snapshots of openccu-loom and aiohomematic.
The script uses the standard library only; it does not go through the Python
client (`openccu-loom-client`).

Usage:

    python3 script/openccu_loom_client_snapshot.py \\
        --base-url http://127.0.0.1:8119 \\
        --token "$OPENCCU_LOOM_TOKEN" \\
        --out tests/integration/testdata/model_snapshot_py_client.json

When `openccu_loom_types.rest` is importable, the answer is validated against
its `Snapshot` model first. A failure is printed as a warning; the file is
written all the same. Without the package there is no validation and no
message.
"""

from __future__ import annotations

import argparse
import json
import sys
import urllib.error
import urllib.request
from pathlib import Path


def fetch_snapshot(base_url: str, token: str | None, timeout: int = 30) -> dict:
    """GET /api/v1/snapshot and return the parsed JSON envelope."""
    url = base_url.rstrip("/") + "/api/v1/snapshot"
    req = urllib.request.Request(url, headers={"Accept": "application/json"})
    if token:
        req.add_header("Authorization", f"Bearer {token}")
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:  # noqa: S310
            if resp.status != 200:
                raise SystemExit(f"snapshot returned HTTP {resp.status}")
            return json.loads(resp.read())
    except urllib.error.HTTPError as e:
        body = e.read().decode("utf-8", errors="replace")
        raise SystemExit(f"snapshot HTTP {e.code}: {body}") from e


def try_pydantic_validate(envelope: dict) -> str | None:
    """Validate envelope against openccu_loom_types if it has the model.

    Returns an error string when the validation fails. Returns None when it
    succeeds, and also when the package or its `Snapshot` model is
    missing: the package is optional for the dump.
    """
    try:
        from openccu_loom_types import rest  # type: ignore
    except ImportError:
        return None
    schema_name = getattr(rest, "Snapshot", None)
    if schema_name is None:
        return None
    try:
        schema_name.model_validate(envelope)  # pydantic v2
    except Exception as exc:  # pragma: no cover - validation surface
        return f"pydantic validation failed: {exc}"
    return None


def main() -> int:
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--base-url", default="http://127.0.0.1:8119",
                   help="Daemon REST base URL (default: http://127.0.0.1:8119).")
    p.add_argument("--token", default=None,
                   help="Bearer token (or set OPENCCU_LOOM_TOKEN env var).")
    p.add_argument("--out", required=True, type=Path,
                   help="Output JSON path.")
    p.add_argument("--timeout", type=int, default=30)
    args = p.parse_args()

    token = args.token
    if not token:
        import os
        token = os.environ.get("OPENCCU_LOOM_TOKEN")

    envelope = fetch_snapshot(args.base_url, token, args.timeout)

    err = try_pydantic_validate(envelope)
    if err:
        print(f"warning: {err}", file=sys.stderr)

    args.out.parent.mkdir(parents=True, exist_ok=True)
    args.out.write_text(json.dumps(envelope, indent=2, sort_keys=True))
    print(f"wrote snapshot ({len(envelope.get('devices', []))} devices) to {args.out}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
