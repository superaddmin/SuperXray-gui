#!/usr/bin/env python3
"""Summarize saved subscription /diagnose JSON and optionally compare a baseline."""

from __future__ import annotations

import argparse
import json
import re
import sys
from collections import Counter
from datetime import datetime, timezone
from pathlib import Path, PureWindowsPath


TARGETS = {"generic", "v2rayn", "shadowrocket", "stash", "mihomo", "xray", "wireguard"}
FORMATS = {"uri", "json", "clash", "wireguard"}
COUNTS = ("totalInbounds", "outputNodes", "skippedNodes")
UDP_COUNTS = ("udpCapableNodes", "udpUnsupportedNodes")
REASONS = {
    "inbound is nil": "missing_inbound",
    "protocol is not supported by subscription output": "unsupported_protocol",
    "no enabled WireGuard peer matches this subscription id": "no_enabled_peer",
    "no enabled proxy account matches this subscription id": "no_enabled_proxy_account",
    "no readable clients found in inbound settings": "no_readable_clients",
    "no enabled client matches this subscription id": "no_enabled_client",
    "target format produced no nodes for this inbound": "format_no_output",
}


class PrivateArgumentParser(argparse.ArgumentParser):
    def error(self, message: str) -> None:
        self.print_usage(sys.stderr)
        self.exit(2, "subscription acceptance: invalid arguments; quote paths with spaces\n")


def count(data: dict, key: str) -> int:
    value = data.get(key)
    if type(value) is not int or value < 0:
        raise ValueError(f"expected a nonnegative integer for {key}")
    return value


def diagnostic_summary(data: dict) -> dict:
    if not isinstance(data, dict) or not isinstance(data.get("subId"), str) or not data["subId"].strip():
        raise ValueError("expected a diagnostic with a subscription identity")
    target, fmt = data.get("target"), data.get("format")
    if not isinstance(target, str) or target not in TARGETS:
        raise ValueError("unrecognized diagnostic target")
    if not isinstance(fmt, str) or fmt not in FORMATS:
        raise ValueError("unrecognized diagnostic format")
    basis = data.get("nodeCountBasis", "estimated")
    if basis not in ("generated", "estimated"):
        raise ValueError("unrecognized diagnostic node count basis")
    counts = {key: count(data, key) for key in COUNTS}
    total, output, skipped = (counts[key] for key in COUNTS)
    if skipped > total or output < total - skipped or (skipped == total and output != 0):
        raise ValueError("inconsistent diagnostic counts")
    if any(key in data for key in UDP_COUNTS):
        counts.update({key: count(data, key) for key in UDP_COUNTS})
        if sum(counts[key] for key in UDP_COUNTS) != output:
            raise ValueError("inconsistent UDP counts")
    else:
        counts.update(dict.fromkeys(UDP_COUNTS))

    reasons = Counter()
    entries = data.get("skipReasons")
    if entries is None:
        if skipped:
            reasons["unreported"] = skipped
    else:
        if not isinstance(entries, list) or len(entries) != skipped:
            raise ValueError("skipReasons does not match skippedNodes")
        for entry in entries:
            if not isinstance(entry, dict) or not isinstance(entry.get("reason"), str):
                raise ValueError("invalid skipReasons entry")
            reasons[REASONS.get(entry["reason"], "other")] += 1

    if basis == "estimated":
        status = "estimated"
    elif total == 0:
        status = "empty"
    elif output == 0:
        status = "no_output"
    elif skipped:
        status = "partial"
    else:
        status = "ok"
    return {"target": target, "format": fmt, "nodeCountBasis": basis, "status": status, **counts, "skipReasons": dict(reasons)}


def observation(args: list[str]) -> tuple[dict, str | None, datetime]:
    node, version, timestamp, filename = args
    if not re.fullmatch(r"node-[0-9]{1,6}", node):
        raise ValueError("use an anonymous node label such as node-01")
    version_pattern = r"v?[0-9]+\.[0-9]+\.[0-9]+(?:-(?:alpha|beta|rc)\.?[0-9]*)?"
    if version != "unknown" and not re.fullmatch(version_pattern, version):
        raise ValueError("use a release version or unknown")
    try:
        observed = datetime.fromisoformat(timestamp.replace("Z", "+00:00"))
        if observed.tzinfo is None:
            raise ValueError
        observed = observed.astimezone(timezone.utc)
    except (ValueError, OverflowError):
        raise ValueError("expected an ISO 8601 observation time with UTC offset") from None
    summary = {"node": node, "panelVersion": version, "observedAt": observed.isoformat().replace("+00:00", "Z")}
    if filename == "not-collected":
        return {**summary, "status": "not_collected"}, None, observed
    if "://" in filename or PureWindowsPath(filename).drive.startswith("\\\\"):
        raise ValueError("expected a local diagnostic JSON file")
    try:
        path = Path(filename)
        if not path.is_file():
            raise ValueError
        with path.open(encoding="utf-8-sig") as source:
            data = json.load(source)
    except (OSError, ValueError, RecursionError):
        raise ValueError("could not read a local UTF-8 diagnostic JSON file") from None
    return {**summary, **diagnostic_summary(data)}, data["subId"], observed


def compare(before: dict, after: dict) -> dict:
    if before["nodeCountBasis"] != after["nodeCountBasis"]:
        return {"outcome": "not_comparable", "reason": "different_count_basis"}
    if before["nodeCountBasis"] == "estimated":
        return {"outcome": "not_comparable", "reason": "estimated_counts"}
    delta = {}
    for key in COUNTS + UDP_COUNTS:
        delta[key] = None if before[key] is None or after[key] is None else after[key] - before[key]
    reasons = Counter(after["skipReasons"])
    reasons.subtract(before["skipReasons"])
    reason_delta = {reason: change for reason, change in sorted(reasons.items()) if change}
    signals = [delta["outputNodes"], -delta["skippedNodes"]]
    if delta["udpCapableNodes"] is not None:
        signals.extend((delta["udpCapableNodes"], -delta["udpUnsupportedNodes"]))
    improved = any(value > 0 for value in signals)
    regressed = any(value < 0 for value in signals)
    if improved and regressed:
        outcome = "mixed"
    elif regressed:
        outcome = "regression"
    elif improved:
        outcome = "improvement"
    elif reason_delta or delta["totalInbounds"] or before["udpCapableNodes"] != after["udpCapableNodes"]:
        outcome = "changed"
    else:
        outcome = "unchanged"
    return {"outcome": outcome, "delta": delta, "reasonDelta": reason_delta}


def main() -> None:
    parser = PrivateArgumentParser(description=__doc__, allow_abbrev=False)
    for phase in ("before", "after"):
        parser.add_argument(
            "--" + phase, required=phase == "after", nargs=4,
            metavar=("NODE", "VERSION", "OBSERVED_AT", "FILE"),
            help="anonymous node label, release version, ISO time with offset, diagnostic JSON path or not-collected",
        )
    args = parser.parse_args()
    try:
        after, after_id, after_time = observation(args.after)
        report = {"after": after}
        if args.before:
            before, before_id, before_time = observation(args.before)
            if before["node"] != after["node"] or before_time >= after_time:
                raise ValueError("comparison requires the same node and a later after observation")
            report["before"] = before
            if before_id is None or after_id is None:
                report["comparison"] = {"outcome": "not_comparable"}
            else:
                if before_id != after_id or before["target"] != after["target"] or before["format"] != after["format"]:
                    raise ValueError("comparison requires the same subscription, target and format")
                report["comparison"] = compare(before, after)
    except ValueError as exc:
        parser.exit(2, f"subscription acceptance: {exc}\n")
    json.dump(report, sys.stdout, indent=2)
    print()


if __name__ == "__main__":
    main()
