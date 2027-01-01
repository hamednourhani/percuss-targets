# Documentation

Technical documentation for the Parcel Shipping API.

## Index

- [architecture.md](architecture.md) — Runtime topology, package layout, SQLite schema, deterministic seed data, reset lifecycle, and request handling pipeline.
- [api-reference.md](api-reference.md) — Public HTTP endpoints, query parameters, request/response shapes, enums, status codes, and OpenAPI workflow.
- [operations.md](operations.md) — Docker build/run commands, environment variables, resource limits, admin endpoints, host port overrides, local development, and testing.
- [LIMITS.md](../LIMITS.md) — Service failure criteria (`crash`, `hang`, `error`, `slow`).

## Conventions for Extending Docs

Keep one authoritative home per fact and cross-link instead of duplicating:

- Add new topic guides directly under `docs/` (for example, `docs/data-model.md`) and register them in the index above.
- Place design decisions under `docs/adr/` using sequential numbering (`0001-title.md`).
- Keep all documentation under `docs/` and `README.md` focused on API behavior, architecture, and operations.
