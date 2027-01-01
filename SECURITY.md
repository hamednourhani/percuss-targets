# Security Policy

The targets in this repository are **broken on purpose**. Run them only on your own machine and never deploy them.

## What not to report

Crashes, hangs, `5xx` errors, slowness and other failures inside a target service are intentional.

## What to report

Anything that could harm the person running a target, for example:

- a port reachable from outside the machine
- a failure that escapes the container or its resource limits
- secrets or personal data committed to the repository

Report it privately through [GitHub's vulnerability form](https://github.com/hamednourhani/percuss-targets/security/advisories/new), not in a public issue.
