# Agent Instructions

## Invariants

- **Neutral public surface:** Keep `internal/service/openapi.json`, endpoint/field names, HTTP error strings, logs, `README.md`, `docs/`, and git commit messages free of fault hints. Record fault details exclusively inside `key/`.
- **Switch isolation & reset:** Gate every fault with `s.faults.Enabled("F0X")`. Keep `FAULTS=none` completely clean, keep `POST :8081/reset` restoring `live.db` from `seed.db` and clearing in-memory state in `< 1 s`, and keep `:8081` out of `openapi.json`.
- **Container hygiene:** Keep `key`, `docs`, and `*.md` excluded in `.dockerignore`; `Dockerfile` ships only the stripped binary `/app/server` (zero `.go`, `*.md`, `docs/`, or `key/` files in the image).
- **Realistic, valid triggers:** Trigger failures through real CPU, memory, locking, pool, or SQLite work under `1 CPU / 512 MB` (no synthetic delays or size-cutoff errors). Keep every trigger request valid against `openapi.json`.
- **Host port conflicts:** Bind alternate host ports (e.g., `-p 127.0.0.1:18080:8080 -p 127.0.0.1:18081:8081`) when `:8080` is already occupied on the host.

## Pointers

- `docs/README.md` — Read when adding, reorganizing, or indexing documentation.
- `docs/architecture.md` — Read when modifying `Store`, SQLite schema, seed data, reset lifecycle, or middleware.
- `docs/api-reference.md` & `internal/service/openapi.json` — Read when changing endpoints, request/response shapes, enums, or status codes.
- `docs/operations.md` & `README.md` — Read when building, running Docker (`FAULTS`), resetting/checking health, or running `go test` / `go run`.
- `LIMITS.md` — Read when judging pass/fail failure definitions (`crash`, `hang`, `error`, `slow`).
- `internal/service/faults.go` — Read when adding, renaming, or parsing `FAULTS` switch IDs (`RegisteredFaultIDs`).
- `internal/service/db.go` & `internal/service/handlers.go` — Read when changing DB logic, validation, queries, or switch-gated handler paths.
- `key/README.md` & `key/answer_key.json` — Private fault matrix, decoy endpoints, risky-looking healthy fields, triggers (`key/triggers/`), and Docker verification harness (`key/verify.py`). Read only when designing, calibrating, or verifying faults.
