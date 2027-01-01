# Agent Instructions

Repository-level instructions for Percuss benchmark targets. Before modifying any target, read that target's own `AGENTS.md` (for example, `parcel-shipping/AGENTS.md`).

## Global Invariants

- **Neutral public surface:** Keep public specs (`openapi.json`), endpoint and field names, HTTP error messages, logs, `README.md`, `docs/`, `run.sh`, `.agents/`, and git commit messages free of fault hints. Record fault details exclusively inside each target's `key/` directory.
- **Switch isolation & reset:** Gate every planted fault behind its runtime switch (`FAULTS`), keep `FAULTS=none` completely clean, and keep reset restoring clean state in `< 1 s`.
- **Container hygiene:** Keep `key/`, `docs/`, and `*.md` excluded in each target's `.dockerignore` so built images ship only runtime artifacts.
- **Realistic, valid triggers:** Trigger failures through real CPU, memory, locking, pool, or storage work within container resource limits, using requests valid against the target's OpenAPI schema.

## Shared Tooling

- `.agents/skills/blind-report/SKILL.md` — Generate and leak-audit spoiler-free blind evaluation reports using `--answer-key <target>/key/answer_key.json`.
