#!/usr/bin/env bash
# Local end-to-end auth smoke test.
#
# Every line of this script's output is duplicated to $TMP/run.log and the
# server's own log is kept in $TMP/server.log, so closing the terminal does not
# lose the results. The server is started with nohup; if the terminal dies, kill
# it later with:
#   pkill -f /tmp/hnmd-auth-local/hnmd
set -uo pipefail

ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
TMP="${TMP:-/tmp/hnmd-auth-local}"
PORT="${PORT:-18982}"
BASE="http://127.0.0.1:$PORT"
BIN="$TMP/hnmd"
RUN_LOG="$TMP/run.log"
SERVER_LOG="$TMP/server.log"

mkdir -p "$TMP"
rm -rf "$TMP/data"
mkdir -p "$TMP/data"
if [ -f "$RUN_LOG" ]; then
  mv "$RUN_LOG" "$TMP/run.prev.log"
fi
if [ -f "$SERVER_LOG" ]; then
  mv "$SERVER_LOG" "$TMP/server.prev.log"
fi
: >"$RUN_LOG"
: >"$SERVER_LOG"

# Mirror everything to the file and the terminal.
exec > >(tee -a "$RUN_LOG") 2>&1

SERVER_PID=""
FAILED=0

log() { printf '\n[%s] %s\n' "$(date -Is)" "$*"; }
pass() { printf 'PASS  %-38s %s\n' "$1" "$2"; }
fail() { printf 'FAIL  %-38s %s\n' "$1" "$2"; FAILED=1; }
check() { # name expected actual
  if [ "$2" = "$3" ]; then
    pass "$1" "$3"
  else
    fail "$1" "got $3, want $2"
  fi
}
status() { curl -sS -o /dev/null -w '%{http_code}' "$@"; }

stop_server() {
  if [ -n "${SERVER_PID:-}" ]; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
    SERVER_PID=""
  fi
}
trap 'stop_server' EXIT
trap 'log "interrupted"; stop_server; exit 130' INT TERM

start_server() {
  log "starting server on $BASE"
  nohup "$BIN" >>"$SERVER_LOG" 2>&1 &
  SERVER_PID=$!
  disown "$SERVER_PID" 2>/dev/null || true
  for _ in $(seq 1 50); do
    if curl -fsS "$BASE/health" >/dev/null 2>&1; then
      log "server up (pid $SERVER_PID)"
      return 0
    fi
    sleep 0.1
  done
  log "server failed to start"
  tail -n 50 "$SERVER_LOG"
  return 1
}

for cmd in curl jq openssl go python3; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    log "missing required command: $cmd"
    exit 1
  fi
done

cd "$ROOT" || exit 1
log "building"
if ! go build -o "$BIN" ./cmd/server; then
  log "build failed"
  exit 1
fi

PASSWORD='correct horse battery staple'
HASH=$(printf '%s\n' "$PASSWORD" | "$BIN" hash-password)
if [ -z "$HASH" ]; then
  log "could not generate password hash"
  exit 1
fi
SECRET=$(openssl rand -base64 32)

export AUTH_MODE=jwt
export AUTH_USERNAME=migue
export AUTH_PASSWORD_HASH="$HASH"
export JWT_SECRET="$SECRET"
export DATA_DIR="$TMP/data"
export PORT
# Keep the server log quiet by default; override with LOG_LEVEL=info/debug.
export LOG_LEVEL="${LOG_LEVEL:-error}"

start_server || exit 1

log "1. auth/config is public"
check "auth/config status" 200 "$(status "$BASE/v1/auth/config")"
curl -sS "$BASE/v1/auth/config" | jq . || true

log "2. login"
LOGIN_CODE=$(curl -sS -o "$TMP/login.json" -w '%{http_code}' \
  -X POST "$BASE/v1/auth/login" \
  -H 'Content-Type: application/json' \
  -d "{\"username\":\"migue\",\"password\":\"$PASSWORD\",\"client\":\"web\"}")
check "login status" 200 "$LOGIN_CODE"
LOGIN=$(cat "$TMP/login.json")
# Never print tokens: the run log is meant to be shared for debugging.
printf '%s' "$LOGIN" | jq '{token_type, expires_in, refresh_expires_in, user}' || true
ACCESS=$(printf '%s' "$LOGIN" | jq -r '.access_token // empty' 2>/dev/null)
REFRESH=$(printf '%s' "$LOGIN" | jq -r '.refresh_token // empty' 2>/dev/null)
if [ -z "$ACCESS" ] || [ -z "$REFRESH" ]; then
  log "login did not return tokens; aborting"
  exit 1
fi

log "3. authenticated endpoints"
check "auth/me" 200 "$(status -H "Authorization: Bearer $ACCESS" "$BASE/v1/auth/me")"
check "status with JWT" 200 "$(status -H "Authorization: Bearer $ACCESS" "$BASE/v1/status")"

log "4. device token"
DEV_CODE=$(curl -sS -o "$TMP/device.json" -w '%{http_code}' \
  -X POST "$BASE/v1/auth/devices" \
  -H "Authorization: Bearer $ACCESS" \
  -H 'Content-Type: application/json' \
  -d '{"name":"kindle-casa","client":"kindle"}')
check "device create" 201 "$DEV_CODE"
DEV=$(cat "$TMP/device.json")
printf '%s' "$DEV" | jq '{device_id, token_type, expires_in, created_at}' || true
DEV_TOKEN=$(printf '%s' "$DEV" | jq -r '.access_token // empty' 2>/dev/null)
DEV_ID=$(printf '%s' "$DEV" | jq -r '.device_id // empty' 2>/dev/null)
check "device token on auth/me" 200 "$(status -H "Authorization: Bearer $DEV_TOKEN" "$BASE/v1/auth/me")"

DEVICES_CODE=$(curl -sS -o "$TMP/devices.json" -w '%{http_code}' \
  -H "Authorization: Bearer $ACCESS" "$BASE/v1/auth/devices")
check "devices list" 200 "$DEVICES_CODE"
cat "$TMP/devices.json" | jq . || true

check "device revoke" 204 "$(status -X DELETE -H "Authorization: Bearer $ACCESS" "$BASE/v1/auth/devices/$DEV_ID")"
check "device after revoke" 401 "$(status -H "Authorization: Bearer $DEV_TOKEN" "$BASE/v1/auth/me")"

log "5. refresh and logout"
REFRESH_CODE=$(curl -sS -o "$TMP/refresh.json" -w '%{http_code}' \
  -X POST "$BASE/v1/auth/refresh" \
  -H 'Content-Type: application/json' \
  -d "{\"refresh_token\":\"$REFRESH\"}")
check "refresh" 200 "$REFRESH_CODE"
ROT=$(cat "$TMP/refresh.json")
NEW_ACCESS=$(printf '%s' "$ROT" | jq -r '.access_token // empty' 2>/dev/null)
NEW_REFRESH=$(printf '%s' "$ROT" | jq -r '.refresh_token // empty' 2>/dev/null)
check "new access after refresh" 200 "$(status -H "Authorization: Bearer $NEW_ACCESS" "$BASE/v1/auth/me")"

check "logout" 204 "$(status -X POST "$BASE/v1/auth/logout" \
  -H 'Content-Type: application/json' \
  -d "{\"refresh_token\":\"$NEW_REFRESH\"}")"
check "access after logout" 401 "$(status -H "Authorization: Bearer $NEW_ACCESS" "$BASE/v1/auth/me")"

log "6. negative cases"
check "wrong password" 401 "$(status -X POST "$BASE/v1/auth/login" \
  -H 'Content-Type: application/json' \
  -d '{"username":"migue","password":"wrong"}')"
check "API key in jwt mode" 401 "$(status -H 'Authorization: Bearer old-api-key' "$BASE/v1/status")"

python3 - <<'PY' >"$TMP/big.json"
import json
print(json.dumps({"username": "migue", "password": "x" * 5000}))
PY
check "oversized login body" 413 "$(status -X POST "$BASE/v1/auth/login" \
  -H 'Content-Type: application/json' \
  --data-binary @"$TMP/big.json")"

log "7. token survives restart"
LOGIN2_CODE=$(curl -sS -o "$TMP/login2.json" -w '%{http_code}' \
  -X POST "$BASE/v1/auth/login" \
  -H 'Content-Type: application/json' \
  -d "{\"username\":\"migue\",\"password\":\"$PASSWORD\",\"client\":\"web\"}")
check "login before restart" 200 "$LOGIN2_CODE"
ACCESS2=$(jq -r '.access_token // empty' "$TMP/login2.json")
stop_server
start_server || exit 1
check "token after restart" 200 "$(status -H "Authorization: Bearer $ACCESS2" "$BASE/v1/auth/me")"

log "8. password change invalidates old tokens"
PASSWORD2='another correct horse battery'
HASH2=$(printf '%s\n' "$PASSWORD2" | "$BIN" hash-password)
export AUTH_PASSWORD_HASH="$HASH2"
stop_server
start_server || exit 1
check "old token after password change" 401 "$(status -H "Authorization: Bearer $ACCESS2" "$BASE/v1/auth/me")"
check "old password login" 401 "$(status -X POST "$BASE/v1/auth/login" \
  -H 'Content-Type: application/json' \
  -d "{\"username\":\"migue\",\"password\":\"$PASSWORD\"}")"
check "new password login" 200 "$(status -X POST "$BASE/v1/auth/login" \
  -H 'Content-Type: application/json' \
  -d "{\"username\":\"migue\",\"password\":\"$PASSWORD2\"}")"

log "9. login rate limit"
stop_server
start_server || exit 1
for i in $(seq 1 6); do
  CODE=$(curl -sS -o "$TMP/rate-$i.json" -w '%{http_code}' \
    -X POST "$BASE/v1/auth/login" \
    -H 'Content-Type: application/json' \
    -d '{"username":"migue","password":"wrong"}')
  if [ "$i" -le 5 ]; then
    check "rate attempt $i" 401 "$CODE"
  else
    check "rate attempt $i" 429 "$CODE"
  fi
done
cat "$TMP/rate-6.json" | jq . || true

log "summary: failed=$FAILED"
echo "run log:    $RUN_LOG"
echo "server log: $SERVER_LOG"
if [ "$FAILED" -ne 0 ]; then
  exit 1
fi
