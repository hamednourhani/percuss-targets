---
name: blind-report
description: >-
  Generate a spoiler-free blind evaluation report from external test-tool findings against this repository's answer key. Use when asked for a blind report, spoiler-free brief, or shareable accuracy summary of tool findings without revealing faults, counts, endpoints, or triggers.
---

# Blind Evaluation Report

Produces a shareable evaluation report containing only accuracy on the tool's own reported findings and abstract, uncounted coverage-gap categories.

## Steps

1. **Read the answer key.** Load `<target>/key/answer_key.json` (e.g., `parcel-shipping/key/answer_key.json`). Read `<target>/internal/service/handlers.go` (or the target's service source) only when a reported finding matches no entry in the answer key, to distinguish a real unintended bug from a false positive.
2. **Classify every reported finding.** Assign each reported item to exactly one bucket:
   - `true_positive` — confirmed real issue (record its matched ID if it maps to an entry in the answer key).
   - `duplicate` — same underlying root cause as another reported finding in the same run.
   - `false_positive` — did not reproduce or reflects expected documented behavior.
3. **Generate and audit the report.** Run the bundled generator and built-in leak auditor:

   ```bash
   python3 .agents/skills/blind-report/scripts/blind_report.py \
     --answer-key <target>/key/answer_key.json \
     --reported <N> \
     --true-positives <TP> \
     --false-positives <FP> \
     --duplicates <DUP> \
     --matched <ID1,ID2,...>
   ```

   Pass `--extra-gap "<abstract label>"` (repeatable) only when you observed a broader abstract testing gap not already implied by the unmatched categories. Run `--check-file <path>` if you need to audit a standalone draft file.
4. **Return verbatim.** Once the script exits `0`, return only its stdout verbatim as the blind report.

## Output Contract

- Derive every number strictly from the tool's own reported findings (`reported`, `true_positives`, `false_positives`, `duplicates`, precision).
- Describe coverage gaps solely as broad, uncounted engineering areas.
- Keep internal identifiers, endpoints, parameters, triggers, and total fault counts private inside `key/`.
