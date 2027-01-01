# Percuss Targets

Benchmark target services for [Percuss](https://github.com/hamednourhani/percuss-targets) automated API testing and fault-discovery evaluation.

## Targets

| Target | Stack | Quick Start | Documentation |
|---|---|---|---|
| [parcel-shipping](parcel-shipping/) | Go (`net/http` + `modernc.org/sqlite`) | `cd parcel-shipping && ./run.sh` | [parcel-shipping/README.md](parcel-shipping/README.md) |

## Structure

Each target lives in its own top-level directory with an embedded OpenAPI specification, a `LIMITS.md` pass/fail baseline, Docker packaging, and a `./run.sh` helper that exports standalone schema, limits, and reset artifacts for local testing.
