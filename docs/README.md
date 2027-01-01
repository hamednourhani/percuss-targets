# percuss-targets Documentation

Documentation for running, evaluating, and extending benchmark targets in `percuss-targets`.

## Get started

| Page | What you get |
| --- | --- |
| [Quick start](start/quickstart.md) | Clone the repo, start `parcel-shipping`, verify health and reset, and send sample requests |

## How-to guides

| Page | Use it when you want to |
| --- | --- |
| [Add a new target](how-to/add-a-target.md) | Scaffold a new target directory that meets all repository, container, and CI invariants |

## Reference

| Page | What is in it |
| --- | --- |
| [Target contract](reference/target-contract.md) | Standard ports, environment variables, `LIMITS.md` definitions, `./run.sh` behavior, and Docker rules |

## Targets

| Target | Docs |
| --- | --- |
| [parcel-shipping](../parcel-shipping/README.md) | [Index](../parcel-shipping/docs/README.md), [Architecture](../parcel-shipping/docs/architecture.md), [API Reference](../parcel-shipping/docs/api-reference.md), [Operations](../parcel-shipping/docs/operations.md), [Limits](../parcel-shipping/LIMITS.md) |

## For contributors and AI agents

- [CONTRIBUTING.md](../CONTRIBUTING.md) - Prerequisites, development rules, hygiene checks, and PR workflow
- [AGENTS.md](../AGENTS.md) - Repository-wide invariants and pointers
- [.agents/skills/blind-report/SKILL.md](../.agents/skills/blind-report/SKILL.md) - Spoiler-free evaluation report generator and leak auditor
