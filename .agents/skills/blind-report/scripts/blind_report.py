#!/usr/bin/env python3
"""Generate and leak-audit a spoiler-free blind evaluation report."""

import argparse
import json
import re
import sys
from pathlib import Path

CATEGORY_LABELS = {
    "memory": "Memory exhaustion under extreme input ranges",
    "memory_leak": "Sustained cumulative load across distinct inputs",
    "latency_cpu": "Large collection / array scaling (compute)",
    "cpu_hang": "Worst-case algorithmic scaling on bounded inputs",
    "latency_db": "Pagination & query latency scaling",
    "parallelism_lock": "Write contention under concurrent requests",
    "parallelism_deadlock": "Asymmetric / non-uniform concurrency",
    "parallelism_bottleneck": "Throughput & locking bottlenecks under concurrency",
    "state_resource_leak": "Resource exhaustion under repeated operations",
    "state_consistency": "Multi-step stateful & lifecycle workflows",
    "internal_logic": "Lower-boundary & cross-field input combinations",
    "adversarial_input_hang": "Adversarial string / pattern input handling",
    "big_array_sql_limit": "Large collection / array scaling (storage query limits)",
}

FALLBACK_LABEL = "General reliability & edge-case handling"

DOMAIN_FIELDS = [
    "shipment_ids",
    "instructions_pattern",
    "batch_code",
    "destination_zones",
    "destination_zone",
    "interval_minutes",
    "from_depot_id",
    "to_depot_id",
    "pickup_date",
    "service_level",
    "depot_id",
    "event_type",
    "min_weight_kg",
    "window_start",
    "window_end",
    "manifest_date",
    "shipment_count",
]


def default_answer_key_path() -> Path:
    cwd_key = Path.cwd() / "key" / "answer_key.json"
    if cwd_key.is_file():
        return cwd_key
    return Path(__file__).resolve().parents[4] / "parcel-shipping" / "key" / "answer_key.json"


def extract_endpoints(answer_key: dict) -> list[str]:
    paths: set[str] = set()
    raw_entries: list[str] = []
    for f in answer_key.get("faults", []):
        if f.get("endpoint"):
            raw_entries.append(f["endpoint"])
    raw_entries.extend(answer_key.get("fault_free_endpoints", []))
    for r in answer_key.get("risky_looking_healthy_fields", []):
        if r.get("endpoint"):
            raw_entries.append(r["endpoint"])

    for entry in raw_entries:
        parts = entry.strip().split()
        path = parts[-1] if parts else entry.strip()
        if path.startswith("/"):
            paths.add(path)
            first_seg = "/" + path.lstrip("/").split("/")[0]
            if len(first_seg) > 1:
                paths.add(first_seg)
    return sorted(paths, key=len, reverse=True)


def audit_blind_text(text: str, answer_key: dict, reported: int | None = None) -> list[str]:
    leaks: list[str] = []
    faults = answer_key.get("faults", [])
    total = len(faults)

    id_matches = sorted(set(re.findall(r"\bF\d{2}\b", text, flags=re.IGNORECASE)))
    if id_matches:
        leaks.append(f"fault ID(s): {', '.join(id_matches)}")

    for ep in extract_endpoints(answer_key):
        if re.search(re.escape(ep) + r"(?![a-zA-Z0-9_-])", text, flags=re.IGNORECASE):
            leaks.append(f"endpoint path: {ep}")

    for field in DOMAIN_FIELDS:
        if re.search(r"\b" + re.escape(field) + r"\b", text, flags=re.IGNORECASE):
            leaks.append(f"domain field: {field}")

    forbidden_phrases = [
        (r"\bmissed\b", "word 'missed'"),
        (r"\bplanted\b", "word 'planted'"),
        (r"\bunfound\b", "word 'unfound'"),
        (r"\banswer_key\b", "reference 'answer_key'"),
        (r"key/", "reference 'key/'"),
        (r"\btotal faults\b", "phrase 'total faults'"),
    ]
    for pat, label in forbidden_phrases:
        if re.search(pat, text, flags=re.IGNORECASE):
            leaks.append(label)

    if total > 0 and total != reported:
        if re.search(rf"\bout of\s+{total}\b", text, flags=re.IGNORECASE):
            leaks.append(f"total fault count phrase 'out of {total}'")
        if re.search(rf"/\s*{total}\b", text):
            leaks.append(f"total fault count fraction '/{total}'")

    return leaks


def build_report(
    reported: int,
    true_positives: int,
    false_positives: int,
    duplicates: int,
    matched_ids: list[str],
    extra_gaps: list[str],
    answer_key: dict,
) -> str:
    if any(v < 0 for v in (reported, true_positives, false_positives, duplicates)):
        raise ValueError("counts must be non-negative")
    if true_positives + false_positives + duplicates != reported:
        raise ValueError(
            f"classification counts ({true_positives} + {false_positives} + {duplicates}) "
            f"must equal --reported ({reported})"
        )

    faults = answer_key.get("faults", [])
    known_ids = {f["id"].upper() for f in faults}
    unknown = [fid for fid in matched_ids if fid not in known_ids]
    if unknown:
        raise ValueError(f"unknown fault ID(s) in --matched: {', '.join(unknown)}")

    matched_set = set(matched_ids)
    gaps: list[str] = []
    seen: set[str] = set()
    for f in faults:
        if f["id"].upper() in matched_set:
            continue
        label = CATEGORY_LABELS.get(f.get("category", ""), FALLBACK_LABEL)
        if label not in seen:
            seen.add(label)
            gaps.append(label)

    for g in extra_gaps:
        cleaned = g.strip()
        if cleaned and cleaned not in seen:
            seen.add(cleaned)
            gaps.append(cleaned)

    precision = f"{(true_positives / reported) * 100:.0f}%" if reported > 0 else "N/A"

    lines = [
        "### Blind Evaluation Report",
        "",
        f"- **Findings Reported:** {reported}",
        f"- **Verified True Positives:** {true_positives} / {reported} ({precision} precision)",
        f"- **False Positives:** {false_positives}",
        f"- **Duplicates:** {duplicates}",
        "",
        "**General Areas With Coverage Gaps**",
    ]
    if gaps:
        for g in gaps:
            lines.append(f"- {g}")
    else:
        lines.append("- None observed in tracked categories.")

    return "\n".join(lines) + "\n"


def main() -> int:
    parser = argparse.ArgumentParser(description="Generate and leak-audit a blind evaluation report.")
    parser.add_argument("--reported", type=int, help="Total findings reported by the external tool")
    parser.add_argument("--true-positives", type=int, help="Confirmed real findings among reported items")
    parser.add_argument("--false-positives", type=int, default=0, help="False positives among reported items")
    parser.add_argument("--duplicates", type=int, default=0, help="Duplicate findings among reported items")
    parser.add_argument("--matched", default="", help="Comma-separated matched IDs from the answer key")
    parser.add_argument("--extra-gap", action="append", default=[], help="Optional abstract gap label (repeatable)")
    parser.add_argument("--answer-key", type=Path, default=default_answer_key_path(), help="Path to answer_key.json")
    parser.add_argument("--check-file", type=Path, help="Audit an existing report file for leaks instead of generating")
    args = parser.parse_args()

    if not args.answer_key.is_file():
        print(f"error: answer key not found at {args.answer_key}", file=sys.stderr)
        return 2
    answer_key = json.loads(args.answer_key.read_text(encoding="utf-8"))

    if args.check_file is not None:
        if not args.check_file.is_file():
            print(f"error: file not found: {args.check_file}", file=sys.stderr)
            return 2
        text = args.check_file.read_text(encoding="utf-8")
        leaks = audit_blind_text(text, answer_key, reported=args.reported)
        if leaks:
            print("LEAK AUDIT FAILED:", file=sys.stderr)
            for item in leaks:
                print(f"  - {item}", file=sys.stderr)
            return 1
        print("OK: blind report leak audit passed.")
        return 0

    if args.reported is None or args.true_positives is None:
        parser.error("--reported and --true-positives are required when generating a report")

    matched_ids = [x.strip().upper() for x in args.matched.split(",") if x.strip()]
    try:
        report = build_report(
            reported=args.reported,
            true_positives=args.true_positives,
            false_positives=args.false_positives,
            duplicates=args.duplicates,
            matched_ids=matched_ids,
            extra_gaps=args.extra_gap,
            answer_key=answer_key,
        )
    except ValueError as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2

    leaks = audit_blind_text(report, answer_key, reported=args.reported)
    if leaks:
        print("LEAK AUDIT FAILED:", file=sys.stderr)
        for item in leaks:
            print(f"  - {item}", file=sys.stderr)
        return 1

    sys.stdout.write(report)
    return 0


if __name__ == "__main__":
    sys.exit(main())
