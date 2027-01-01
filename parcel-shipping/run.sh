#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
IMAGE="${IMAGE:-parcel-service:latest}"
CONTAINER="${CONTAINER:-parcel-service}"
API_PORT="${API_PORT:-18080}"
ADMIN_PORT="${ADMIN_PORT:-18081}"
OUT_DIR="${OUT_DIR:-/tmp/parcel-run}"

print_flags() {
  cat <<EOF
Target running at http://127.0.0.1:${API_PORT}

--url http://127.0.0.1:${API_PORT}
--schema ${OUT_DIR}/openapi.json
--limits ${OUT_DIR}/LIMITS.md
--reset ${OUT_DIR}/reset.sh

Flags:
--url http://127.0.0.1:${API_PORT} --schema ${OUT_DIR}/openapi.json --limits ${OUT_DIR}/LIMITS.md --reset ${OUT_DIR}/reset.sh
EOF
}

usage() {
  cat <<EOF
Usage:
  ./run.sh [none|all|ID[,ID...]]   Start container (default: none) and export inputs to \$OUT_DIR
  ./run.sh status                  Print flags if the container is running
  ./run.sh stop                    Stop container and remove \$OUT_DIR

Environment overrides:
  IMAGE       Docker image tag (default: parcel-service:latest)
  CONTAINER   Container name (default: parcel-service)
  API_PORT    Localhost API port (default: 18080)
  ADMIN_PORT  Localhost admin port (default: 18081)
  OUT_DIR     Export directory outside the repo (default: /tmp/parcel-run)
EOF
}

cmd="${1:-none}"
case "$cmd" in
  -h|--help|help)
    usage
    exit 0
    ;;
  stop)
    docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
    rm -rf "$OUT_DIR"
    echo "Stopped ${CONTAINER} and removed ${OUT_DIR}"
    exit 0
    ;;
  status)
    running="$(docker inspect -f '{{.State.Running}}' "$CONTAINER" 2>/dev/null || echo "false")"
    if [[ "$running" == "true" ]]; then
      print_flags
      exit 0
    fi
    echo "not running"
    exit 1
    ;;
esac

FAULTS_VAL="$cmd"

if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
  docker build -t "$IMAGE" "$SCRIPT_DIR"
fi

docker rm -f "$CONTAINER" >/dev/null 2>&1 || true

docker run -d --name "$CONTAINER" \
  --cpus=1 --memory=512m --memory-swap=512m --restart=always \
  -p "127.0.0.1:${API_PORT}:8080" \
  -p "127.0.0.1:${ADMIN_PORT}:8081" \
  -e "FAULTS=${FAULTS_VAL}" \
  "$IMAGE" >/dev/null

healthy=0
for _ in $(seq 1 75); do
  if curl -fsS --max-time 1 "http://127.0.0.1:${ADMIN_PORT}/health" >/dev/null 2>&1; then
    healthy=1
    break
  fi
  sleep 0.2
done

if [[ "$healthy" -ne 1 ]]; then
  echo "container ${CONTAINER} failed health check" >&2
  exit 1
fi

rm -rf "$OUT_DIR"
mkdir -p "$OUT_DIR"

curl -fsS "http://127.0.0.1:${API_PORT}/openapi.json" \
  | sed "s|http://127.0.0.1:8080|http://127.0.0.1:${API_PORT}|g" \
  > "${OUT_DIR}/openapi.json"

cp "${SCRIPT_DIR}/LIMITS.md" "${OUT_DIR}/LIMITS.md"

cat > "${OUT_DIR}/reset.sh" <<EOF
#!/usr/bin/env bash
set -euo pipefail

if curl -fsS --max-time 5 -X POST "http://127.0.0.1:${ADMIN_PORT}/reset" >/dev/null 2>&1; then
  exit 0
fi

docker restart "${CONTAINER}" >/dev/null
for _ in \$(seq 1 75); do
  if curl -fsS --max-time 1 "http://127.0.0.1:${ADMIN_PORT}/health" >/dev/null 2>&1; then
    exit 0
  fi
  sleep 0.2
done

echo "reset failed: container did not become healthy" >&2
exit 1
EOF
chmod +x "${OUT_DIR}/reset.sh"

print_flags
