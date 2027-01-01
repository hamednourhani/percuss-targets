# Add a New Target

Each benchmark target lives in its own top-level directory (`<target-name>/`) and follows the [target contract](../reference/target-contract.md).

## 1. Create the directory layout

```text
<target-name>/
  AGENTS.md           # Target-specific invariants and file pointers
  CLAUDE.md           # Symlink -> AGENTS.md
  Dockerfile          # Multi-stage build shipping only runtime binary/artifacts
  .dockerignore       # Must exclude key, docs, *.md, run.sh, .agents
  LIMITS.md           # Failure definitions (crash, hang, error, slow)
  README.md           # Neutral usage, endpoints overview, and doc links
  run.sh              # Start/stop/status helper exporting standalone artifacts
  docs/
    README.md
    architecture.md
    api-reference.md
    operations.md
  key/                # Private answer key, triggers, and verification harness
```

## 2. Implement the service and switches

- Serve the public API on `:8080` (`API_ADDR`) with `GET /openapi.json`.
- Serve admin endpoints on `:8081` (`ADMIN_ADDR`) with `GET /health` and `POST /reset` restoring clean state in under 1 second. Keep `:8081` out of `openapi.json`.
- Gate every planted fault behind the `FAULTS` environment variable (`none`, `all`, or comma-separated IDs).
- Keep `FAULTS=none` completely clean and free of failures.
- Keep `openapi.json`, error strings, logs, `README.md`, `docs/`, and commit messages neutral (zero fault hints outside `key/`).

## 3. Add container and script support

- Ensure `.dockerignore` excludes `key`, `docs`, and `*.md` (verified automatically by `scripts/verify_repo.py`).
- Make `run.sh` support `[none|all|ID,...]`, `status`, and `stop`, running under `--cpus=1 --memory=512m --memory-swap=512m --restart=always` and exporting `openapi.json`, `LIMITS.md`, and `reset.sh` to `/tmp/<target>-run/`.

## 4. Register and verify

1. Add the target to the [Targets table](../../README.md#targets) in the root `README.md` and to [docs/README.md](../README.md#targets).
2. Add unit tests (if Go, include `go.mod` and `go.sum` so `./scripts/check.sh` picks it up automatically).
3. Run the full verification gate from the repository root:

```bash
./scripts/check.sh
```
