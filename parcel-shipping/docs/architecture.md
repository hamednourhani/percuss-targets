# Architecture

## Overview

The service runs as a single statically linked Go binary (`/app/server`) exposing two HTTP listeners:

- **Public API (`:8080`, `API_ADDR`)** — serves the Parcel Shipping REST API and the embedded OpenAPI 3.0.3 schema (`GET /openapi.json`).
- **Admin server (`:8081`, `ADMIN_ADDR`)** — serves local lifecycle endpoints (`POST /reset`, `GET /health`). This listener is intentionally omitted from `openapi.json`.

## Package Layout

```text
cmd/server/
  main.go          # Env config, Store init, dual http.Server startup

internal/service/
  db.go            # SQLite schema, deterministic seed.db build, live.db reset
  faults.go        # FAULTS env parser and RegisteredFaultIDs
  handlers.go      # HTTP routing, validation, queries, JSON responses
  handlers_test.go # Unit tests for endpoints, validation, schema shapes, reset
  openapi.json     # Embedded OpenAPI 3.0.3 specification (go:embed)
```

## Request Handling Pipeline

Both HTTP muxes are wrapped with `recoverMiddleware`, which catches panics and responds with `500 {"error":"internal server error"}`.

Public JSON handlers enforce:

1. A `5 MB` request body cap via `http.MaxBytesReader` (`413 Payload Too Large` on overflow).
2. Strict decoding via `json.Decoder` with `DisallowUnknownFields()` and trailing-token rejection (`400 Bad Request`).
3. Parameter and payload validation against enums, ranges, and string length limits (`400 Bad Request`).
4. Resource existence checks against SQLite (`404 Not Found` for unknown depots or shipments).

## Storage and Reset Lifecycle

Storage uses `modernc.org/sqlite` (pure Go, no CGO) in `DATA_DIR` (default `/tmp/parcel-data`):

- **`seed.db`** — built once deterministically on startup using `journal_mode(DELETE)` and `foreign_keys(1)`:
  - 8 depots (`dep-ber-01` .. `dep-lei-01`)
  - 200 shipments (`shp-0001` .. `shp-0200`) with 2–4 parcels each and 3–4 tracking events each
  - 16 scheduled pickups (2 per depot)
  - Empty `transfers` and `manifests` tables populated by API writes
- **`live.db`** — working copy opened with `journal_mode(WAL)`, `busy_timeout(5000)`, `foreign_keys(1)`, and `MaxOpenConns=10` / `MaxIdleConns=10`.

### Reset Flow (`POST :8081/reset`)

`Store.Reset()` acquires the store write lock and:

1. Cancels the active `epochCtx` so in-flight requests using `Acquire()` or `BaseContext()` abort promptly.
2. Closes the active `*sql.DB` handle.
3. Removes `live.db`, `live.db-wal`, and `live.db-shm`, then copies `seed.db` to a fresh `live.db`.
4. Reopens `live.db` and allocates a new `epochCtx`.
5. Clears cached in-memory counters and returns `{"status":"ok","elapsed_ms":...}` in under 1 second.

## Runtime Switches

`ParseFaults(os.Getenv("FAULTS"))` configures optional runtime switches stored on `FaultConfig`:

- `""` or `"none"` (default) — all switches disabled.
- `"all"` — all switches enabled.
- Comma-separated IDs (e.g., `"F01,F04"`) — case-insensitive selective enablement.

Handlers query `s.faults.Enabled(id)` at runtime; supported IDs are listed in `RegisteredFaultIDs` in `internal/service/faults.go`.
