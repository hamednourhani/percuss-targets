# Target Contract

Every target directory under `percuss-targets` exposes a consistent HTTP, Docker, and helper-script interface so automated test tools can evaluate any target without custom glue.

## HTTP Listeners

| Port | Env Var | Included in OpenAPI | Purpose |
|---|---|---|---|
| `:8080` | `API_ADDR` | Yes | Public REST API and `GET /openapi.json` |
| `:8081` | `ADMIN_ADDR` | No | Local `GET /health` and `POST /reset` |

## Runtime Switch Configuration (`FAULTS`)

- `none` (default or empty) - clean baseline with all switches disabled.
- `all` - enables every registered switch.
- `F01,F04,...` - case-insensitive comma-separated list of switch IDs.

## Reset Contract (`POST :8081/reset`)

- Restores database and in-memory state to the deterministic initial seed.
- Completes in under 1 second and returns HTTP `200`.
- When exported via `./run.sh`, `reset.sh` wraps `POST :8081/reset` with a container restart fallback plus `/health` polling so crash recovery also exits `0`.

## Container Limits and Image Hygiene

- Containers run with `--cpus=1 --memory=512m --memory-swap=512m --restart=always`.
- Each target's `.dockerignore` excludes `key`, `docs`, and `*.md` so built images ship only runtime artifacts.
- Host port overrides default to `18080` (API) and `18081` (admin) in `./run.sh` to avoid colliding with local `:8080` services.

## Failure Baseline (`LIMITS.md`)

Targets measure request sequences against four failure classes:

- **crash** - process terminates or refuses connections.
- **hang** - no complete response within 10 seconds.
- **error** - any HTTP `5xx` response.
- **slow** - median latency of 5 identical sends exceeds 1 second.
