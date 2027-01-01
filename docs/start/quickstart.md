# Quick Start

Get a benchmark target running locally in under two minutes.

## Prerequisites

- Docker (running daemon)
- `curl`
- Go 1.24+ and Python 3.11+ (optional, for running local tests and `./scripts/check.sh`)

## 1. Clone and verify

```bash
git clone https://github.com/hamednourhani/percuss-targets.git
cd percuss-targets
./scripts/check.sh
```

## 2. Start `parcel-shipping`

Start the container with all runtime switches active (`FAULTS=all`), or use `none` for a clean baseline:

```bash
cd parcel-shipping
./run.sh all
```

Wait for the helper script to confirm the health check and print the exported flags:

```text
Target running at http://127.0.0.1:18080

--url http://127.0.0.1:18080
--schema /tmp/parcel-run/openapi.json
--limits /tmp/parcel-run/LIMITS.md
--reset /tmp/parcel-run/reset.sh
```

## 3. Smoke-test the API and reset

```bash
# Public API (:18080)
curl -fsS http://127.0.0.1:18080/depots
curl -fsS "http://127.0.0.1:18080/shipments?limit=3&offset=0"

# Admin health and deterministic reset (:18081)
curl -fsS http://127.0.0.1:18081/health
/tmp/parcel-run/reset.sh
```

## 4. Stop and clean up

```bash
./run.sh stop
```

For alternate ports, selective switches (`./run.sh F01,F04`), and local `go run` options, see [parcel-shipping operations](../../parcel-shipping/docs/operations.md).
