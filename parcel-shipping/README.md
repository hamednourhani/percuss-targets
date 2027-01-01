# Parcel Shipping API

A Parcel Shipping API service written in Go (`net/http` + `modernc.org/sqlite`) with Docker packaging, an embedded OpenAPI 3.0.3 schema, and fast copy-based SQLite state resets.

## Quick Start (Docker)

```bash
docker build -t parcel-service:latest .
docker run -d --name parcel-service \
  --cpus=1 --memory=512m --memory-swap=512m --restart=always \
  -p 127.0.0.1:8080:8080 -p 127.0.0.1:8081:8081 \
  -e FAULTS=none \
  parcel-service:latest
```

Pass `-e FAULTS=all` or `-e FAULTS=F01,F04` to activate selected runtime switches. If host port `8080` is busy, map alternate host ports (e.g., `-p 127.0.0.1:18080:8080 -p 127.0.0.1:18081:8081`).

### Helper Script (`./run.sh`)

Start one container at a time under `1 CPU / 512 MB` (`--memory-swap=512m`) and export standalone inputs (`openapi.json`, `LIMITS.md`, and `reset.sh`) outside the repository to `/tmp/parcel-run/`:

```bash
./run.sh none        # clean baseline (default)
./run.sh all         # all runtime switches enabled
./run.sh F01,F04     # selected runtime switch(es)
./run.sh status      # print flags if running
./run.sh stop        # stop container and remove /tmp/parcel-run
```

When running, `./run.sh` prints a single localhost base URL and ready-to-paste flags:

```text
--url http://127.0.0.1:18080 --schema /tmp/parcel-run/openapi.json --limits /tmp/parcel-run/LIMITS.md --reset /tmp/parcel-run/reset.sh
```

Override defaults with `API_PORT` (`18080`), `ADMIN_PORT` (`18081`), `OUT_DIR` (`/tmp/parcel-run`), `CONTAINER` (`parcel-service`), or `IMAGE` (`parcel-service:latest`).

## Common Commands

```bash
# Health check and state reset (:8081)
curl -fsS http://127.0.0.1:8081/health
curl -fsS -X POST http://127.0.0.1:8081/reset

# Embedded OpenAPI schema and sample calls (:8080)
curl -fsS http://127.0.0.1:8080/openapi.json
curl -fsS http://127.0.0.1:8080/depots
curl -fsS "http://127.0.0.1:8080/shipments?limit=5&offset=0&sort_by=created_at_desc"

# Run locally and execute unit tests
FAULTS=none go run ./cmd/server
go test -v ./...
```

## Documentation

- [docs/README.md](docs/README.md) - Documentation index and conventions for adding new guides or ADRs
- [docs/architecture.md](docs/architecture.md) - Dual-server design, package layout, SQLite seed/reset lifecycle, and validation pipeline
- [docs/api-reference.md](docs/api-reference.md) - All 12 public endpoints, admin endpoints, enums, pagination, and OpenAPI workflow
- [docs/operations.md](docs/operations.md) - Environment variables, Docker flags, host port overrides, smoke calls, and local testing
- [LIMITS.md](LIMITS.md) - Failure definitions (`crash`, `hang`, `error`, `slow`)
