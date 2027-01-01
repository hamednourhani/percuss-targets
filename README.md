# percuss-targets

[![CI](https://github.com/hamednourhani/percuss-targets/actions/workflows/ci.yml/badge.svg)](https://github.com/hamednourhani/percuss-targets/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Last commit](https://img.shields.io/github/last-commit/hamednourhani/percuss-targets)](https://github.com/hamednourhani/percuss-targets/commits/main)
[![Go](https://img.shields.io/badge/Go-1.24-00ADD8?logo=go&logoColor=white)](parcel-shipping/go.mod)
[![Docker](https://img.shields.io/badge/Docker-1%20CPU%20%2F%20512%20MB-2496ED?logo=docker&logoColor=white)](parcel-shipping/Dockerfile)
[![SQLite](https://img.shields.io/badge/SQLite-embedded-003B57?logo=sqlite&logoColor=white)](parcel-shipping/docs/architecture.md)
[![Docs](https://img.shields.io/badge/docs-read-blue)](docs/README.md)

> [!WARNING]
> **Broken on purpose.** These services contain deliberate failures. Run them only on your own machine and never deploy them. The answer keys (`<target>/key/`) are spoilers: test first, read them afterwards.

**Realistic, resource-bounded REST services for evaluating automated API reliability and edge-case discovery tools.**

`percuss-targets` provides self-contained HTTP services packaged for reproducible local testing under strict CPU and memory limits. Each target ships an OpenAPI schema, clear failure criteria (`LIMITS.md`), deterministic state seeding, and a sub-second reset mechanism. Runtime switches let you run a clean baseline or enable selected failure modes without rebuilding.

**[Quick start](docs/start/quickstart.md)** | **[Targets](#targets)** | **[All docs](docs/README.md)** | **[Contributing](CONTRIBUTING.md)**

## How a target runs

```mermaid
flowchart LR
    RUN["./run.sh [none|all|ID,...]"] --> CTN["Docker container<br/>1 CPU / 512 MB RAM"]
    RUN --> EXP["/tmp/&lt;target&gt;-run/<br/>openapi.json, LIMITS.md, reset.sh"]
    CTN -->|":8080 Public API"| TOOL["Your API test tool"]
    EXP --> TOOL
    TOOL -->|"reset.sh (:8081)"| CTN
```

1. **Start a target** with `./run.sh` in the target directory under `1 CPU / 512 MB` (`--memory-swap=512m`).
2. **Export standalone inputs** (`openapi.json`, `LIMITS.md`, and `reset.sh`) outside the repository so test tools see only public artifacts.
3. **Run your test suite** against a single `http://127.0.0.1:<port>` base URL and reset deterministically between checks.

## Quick Start

```bash
git clone https://github.com/hamednourhani/percuss-targets.git
cd percuss-targets/parcel-shipping
./run.sh all
```

`./run.sh` prints the localhost URL and standalone artifact paths ready to pass to your test tool:

```text
--url http://127.0.0.1:18080 --schema /tmp/parcel-run/openapi.json --limits /tmp/parcel-run/LIMITS.md --reset /tmp/parcel-run/reset.sh
```

Stop the container and clean up temporary exports when finished:

```bash
./run.sh stop
```

## Targets

| Target | Stack | Public Endpoints | Failure Criteria | Quick Start | Docs |
|---|---|---|---|---|---|
| [parcel-shipping](parcel-shipping/) | Go 1.24 (`net/http` + SQLite) | 12 endpoints | [LIMITS.md](parcel-shipping/LIMITS.md) | `cd parcel-shipping && ./run.sh` | [README](parcel-shipping/README.md) |

## What every target provides

- **Realistic, resource-bounded runtime:** Services execute real CPU, memory, SQLite, and concurrency work inside `1 CPU / 512 MB` Docker containers - no synthetic sleep delays or artificial errors.
- **Switch-gated failure modes:** Run `FAULTS=none` for a completely clean baseline, `FAULTS=all` to enable all switches, or selective comma-separated IDs.
- **Fast deterministic reset:** `POST :8081/reset` restores seeded database state and clears in-memory caches in under 1 second.
- **Clean container images:** Multi-stage builds ship only the compiled binary and exclude internal keys, docs, and markdown files via `.dockerignore`.
- **Standalone exported inputs:** `./run.sh` copies `openapi.json`, `LIMITS.md`, and a restart-safe `reset.sh` outside the repository.

## Start here

| | |
| --- | --- |
| **Get started** | [Quick start](docs/start/quickstart.md) |
| **How-to guides** | [Add a new target](docs/how-to/add-a-target.md) |
| **Reference** | [Target contract](docs/reference/target-contract.md), [Documentation index](docs/README.md) |
| **Targets** | [parcel-shipping](parcel-shipping/README.md) ([architecture](parcel-shipping/docs/architecture.md), [API reference](parcel-shipping/docs/api-reference.md), [operations](parcel-shipping/docs/operations.md)) |
| **Contributing** | [Contributing guide](CONTRIBUTING.md), [Agent instructions](AGENTS.md) |

## Contributing

Start with [CONTRIBUTING.md](CONTRIBUTING.md) and [AGENTS.md](AGENTS.md) for setup, repository invariants, and `./scripts/check.sh`.

## License

MIT. See [LICENSE](LICENSE).
