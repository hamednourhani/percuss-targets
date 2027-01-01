# Operations

## Environment Variables

| Variable | Default | Description |
|---|---|---|
| `FAULTS` | `none` | Switch selector: `none`, `all`, or comma-separated IDs (e.g., `F01,F04`) |
| `API_ADDR` | `:8080` | Bind address for the public API server |
| `ADMIN_ADDR` | `:8081` | Bind address for the local admin server |
| `DATA_DIR` | `/tmp/parcel-data` | Directory holding `seed.db` and `live.db` |

## Docker Build & Run

Build the multi-stage image (ships only `/app/server`):

```bash
docker build -t parcel-service:latest .
```

Run with the standard resource limits (`1 CPU`, `512 MB RAM`, auto-restart):

```bash
docker run -d --name parcel-service \
  --cpus=1 --memory=512m --memory-swap=512m --restart=always \
  -p 127.0.0.1:8080:8080 -p 127.0.0.1:8081:8081 \
  -e FAULTS=none \
  parcel-service:latest
```

To enable specific switches or all switches, set `-e FAULTS=F01,F04` or `-e FAULTS=all`.

### Helper Script (`run.sh`)

`./run.sh` starts one container at a time under `1 CPU / 512 MB` (`--memory-swap=512m`), exports standalone copies of `openapi.json`, `LIMITS.md`, and a restart-safe `reset.sh` to `/tmp/parcel-run/` (outside the repository), and prints a single localhost base URL with ready-to-paste flags:

```bash
./run.sh none       # clean baseline (default)
./run.sh all        # all runtime switches enabled
./run.sh status     # print flags if running
./run.sh stop       # stop container and remove /tmp/parcel-run
```

Override defaults with `API_PORT` (default `18080`), `ADMIN_PORT` (default `18081`), `OUT_DIR` (default `/tmp/parcel-run`), `CONTAINER`, or `IMAGE`.

### Host Port Conflicts

If host port `8080` is already occupied, bind alternate host ports:

```bash
docker run -d --name parcel-service \
  --cpus=1 --memory=512m --memory-swap=512m --restart=always \
  -p 127.0.0.1:18080:8080 -p 127.0.0.1:18081:8081 \
  -e FAULTS=none \
  parcel-service:latest
```

### Container Management

```bash
docker logs -f parcel-service
docker inspect -f '{{.State.Running}} {{.State.OOMKilled}} {{.RestartCount}}' parcel-service
docker restart parcel-service
docker stop parcel-service
docker rm -f parcel-service
```

## Health Check & Reset

```bash
curl -fsS http://127.0.0.1:8081/health
curl -fsS -X POST http://127.0.0.1:8081/reset
```

Substitute `18081` when using alternate host port mappings. `POST /reset` restores `live.db` from `seed.db` and clears in-memory state in under 1 second.

## Smoke Requests

```bash
curl -fsS http://127.0.0.1:8080/openapi.json | head -n 20
curl -fsS http://127.0.0.1:8080/depots
curl -fsS "http://127.0.0.1:8080/shipments?limit=5&offset=0&sort_by=created_at_desc"
curl -fsS -X POST http://127.0.0.1:8080/shipments \
  -H "Content-Type: application/json" \
  -d '{"depot_id":"dep-ber-01","destination_zone":"DE-BY","service_level":"standard","parcels":[{"weight_kg":2.5,"length_cm":30,"width_cm":20,"height_cm":15}]}'
curl -fsS -X POST http://127.0.0.1:8080/quotes \
  -H "Content-Type: application/json" \
  -d '{"destination_zones":["DE-BE","EU-FR"],"service_level":"express","parcels":[{"weight_kg":2.0,"length_cm":20,"width_cm":20,"height_cm":20}]}'
curl -fsS "http://127.0.0.1:8080/reports/daily?from=2026-12-01&to=2026-12-07&interval_minutes=60"
```

## Local Development & Testing

```bash
FAULTS=none go run ./cmd/server
go test -v ./...
```
