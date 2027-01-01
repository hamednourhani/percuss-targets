# Contributing to `percuss-targets`

Thank you for helping improve `percuss-targets`. Please read [AGENTS.md](AGENTS.md) and each target's own `AGENTS.md` before making changes - they define the repository invariants enforced by CI.

## Prerequisites & Local Setup

- Go 1.24+ (for Go target services)
- Python 3.11+ (for repository checks and verification scripts)
- Docker (for running resource-bounded target containers)

```bash
git clone https://github.com/hamednourhani/percuss-targets.git
cd percuss-targets
./scripts/check.sh
```

## Development Rules

- **Keep the public surface neutral:** Never include fault hints, trigger inputs, or answer-key references in `openapi.json`, endpoint or field names, HTTP error strings, logs, `README.md`, `docs/`, `run.sh`, or git commit messages. Record fault details exclusively inside `<target>/key/`.
- **Preserve switch isolation and fast reset:** Keep `FAULTS=none` completely clean, gate every runtime switch explicitly, and keep state resets restoring a clean baseline in under 1 second.
- **Maintain container hygiene:** Keep `key`, `docs`, and `*.md` excluded in each target's `.dockerignore` so built container images contain only runtime artifacts.
- **Use realistic, valid triggers:** Trigger failures through real CPU, memory, locking, pool, or storage work under container resource limits (`1 CPU / 512 MB`), using requests valid against the target's OpenAPI schema.
- **Update docs and tests together:** Keep `README.md`, `docs/`, target docs, and unit tests aligned whenever endpoints, schemas, CLI flags, or structure change.
- **Repository hygiene:** Use ASCII `-` (no em/en dashes) in repo text files. Never commit API keys, secrets, or local filesystem paths. The hygiene check also rejects email addresses (except `example.*` and `noreply` domains), credentials in URLs, and `file:///` links. To block your own private terms (personal email, employer, private project names) without publishing them, list them one per line in a gitignored `.private-denylist` at the repo root, or set `PERCUSS_TARGETS_PRIVATE_DENYLIST` to such a file. Mark an intentional fake with `hygiene-allow` on the same line.

## Pull Request Workflow

1. Create a focused branch off `main`.
2. Run the full verification gate locally before pushing:
   ```bash
   ./scripts/check.sh
   ```
   This runs `go vet` and `go test` across every Go target plus `scripts/verify_repo.py` (hygiene, link/anchor integrity, and container `.dockerignore` rules).
3. Open a pull request against `main` and ensure CI passes.
4. Keep PR descriptions concise with what changed and how you verified it (and free of fault hints).
