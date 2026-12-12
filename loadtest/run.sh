#!/usr/bin/env bash
set -euo pipefail

TEST="${1:-throughput}"
case "$TEST" in
  throughput|atomicity) ;;
  *) echo "Usage: $0 throughput|atomicity" >&2; exit 2 ;;
esac

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
RESULTS_DIR="$ROOT_DIR/loadtest/results"
mkdir -p "$RESULTS_DIR"

if [[ -z "${ADMIN_API_TOKEN:-}" && -f "$ROOT_DIR/.env" ]]; then
  ADMIN_API_TOKEN="$(grep -m 1 '^ADMIN_API_TOKEN=' "$ROOT_DIR/.env" | cut -d= -f2-)"
  export ADMIN_API_TOKEN
fi
if [[ -z "${ADMIN_API_TOKEN:-}" ]]; then
  echo "Set ADMIN_API_TOKEN or add it to .env before running k6." >&2
  exit 1
fi

TARGET_URLS="${TARGET_URLS:-http://gateway-1:8080}"
ADMIN_URL="${ADMIN_URL:-http://admin:8081}"
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
RESULT_FILE="${TEST}-${STAMP}.json"

echo "Running $TEST with targets: $TARGET_URLS"
docker compose --env-file "$ROOT_DIR/.env" -f "$ROOT_DIR/deployments/docker-compose.yml" \
  --profile cluster --profile management --profile loadtest run --rm \
  -e "ADMIN_URL=$ADMIN_URL" -e "TARGET_URLS=$TARGET_URLS" \
  k6 run --summary-export="/results/$RESULT_FILE" "/scripts/$TEST.js"
echo "Saved result: $RESULTS_DIR/$RESULT_FILE"
