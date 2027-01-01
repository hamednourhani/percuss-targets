#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."

for gomod in */go.mod; do
  [ -e "$gomod" ] || continue
  target_dir="$(dirname "$gomod")"
  echo "==> go vet (${target_dir})"
  (cd "$target_dir" && go vet ./...)
  echo "==> go test (${target_dir})"
  (cd "$target_dir" && go test -count=1 ./...)
done

echo "==> verify_repo.py"
python3 scripts/verify_repo.py

echo "All checks passed."
