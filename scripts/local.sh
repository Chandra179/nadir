#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
cd "$ROOT"

# Load local hosted-service credentials for the common `make run` workflow.
# Shell variables already present are kept unless .env explicitly assigns them.
if [[ -f .env ]]; then
  set -a
  # shellcheck disable=SC1091
  source .env
  set +a
fi

DASHBOARD_PORT="${DASHBOARD_PORT:-3002}"
STARTUP_TIMEOUT="${LOCAL_STARTUP_TIMEOUT:-180}"
CONFIG_PATH="${NADIR_CONFIG:-internal/bootstrap/configuration/config.yaml}"
LOCAL_BUILD_DIR="$(mktemp -d "${TMPDIR:-/tmp}/nadir-local.XXXXXX")"
SERVER_PID=""
cleanup() {
  [[ -z "$SERVER_PID" ]] || kill "$SERVER_PID" 2>/dev/null || true
  rm -rf "$LOCAL_BUILD_DIR"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

echo "==> Building API..."
go build -o "$LOCAL_BUILD_DIR/api" ./cmd/api
STARTUP_JSON="$("$LOCAL_BUILD_DIR/api" --config "$CONFIG_PATH" --startup-config)"
STARTUP_LINES="$(python3 -c 'import json,sys; c=json.load(sys.stdin); print(c["api_url"]); print(str(c["documents_paths_configured"]).lower())' <<< "$STARTUP_JSON")"
{
  IFS= read -r API_URL
  IFS= read -r DOCUMENTS_PATHS_CONFIGURED
} <<< "$STARTUP_LINES"

wait_ready() {
  local label="$1" url="$2" child_pid="$3" deadline=$((SECONDS + STARTUP_TIMEOUT))
  local remaining
  while (( (remaining = deadline - SECONDS) > 0 )); do
    # Allow the hosted probes to use the API's readiness budget (15s by default).
    if curl -sf --max-time "$((remaining < 20 ? remaining : 20))" "$url" >/dev/null; then
      return 0
    fi
    if [[ -n "$child_pid" ]] && ! kill -0 "$child_pid" 2>/dev/null; then
      echo "$label exited before becoming ready" >&2
      return 1
    fi
    sleep 1
  done
  echo "Timed out waiting for $label ($url). The readiness response lists dependency failures." >&2
  return 1
}

echo "==> Starting API..."
"$LOCAL_BUILD_DIR/api" --config "$CONFIG_PATH" &
SERVER_PID=$!
wait_ready API "$API_URL/api/v1/ready" "$SERVER_PID"

if [[ "$DOCUMENTS_PATHS_CONFIGURED" == true ]]; then
  echo "==> Ingesting configured source documents..."
  curl -sf --max-time "$STARTUP_TIMEOUT" -X POST "$API_URL/api/v1/documents"
  echo ""
else
  echo "==> No source directories configured. Upload documents using the dashboard paperclip."
fi
echo "API ready at $API_URL (PID $SERVER_PID)."
echo "  Dashboard at http://localhost:${DASHBOARD_PORT}. In another terminal, from the repository root:"
printf '  cd web/dashboard && DASHBOARD_PORT=%q VITE_API_PROXY_TARGET=%q npm run dev\n' "$DASHBOARD_PORT" "${VITE_API_PROXY_TARGET:-$API_URL}"
echo "  Ctrl-C stops this launcher's API."
wait "$SERVER_PID"
