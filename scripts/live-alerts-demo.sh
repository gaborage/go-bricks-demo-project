#!/usr/bin/env bash
# scripts/live-alerts-demo.sh
#
# Proof for WebSocket routes (go-bricks websocket.Handle, ADR-203), read off a real
# instance of the app and a native client, cmd/phone-demo:
#
#   1. a refusal is an ordinary HTTP answer: unknown device 403, another origin 403
#   2. an alert reaches a connected phone; one it never acknowledged comes back when it
#      reconnects; an acknowledged one does not
#   3. a bad message gets an error reply and the connection stays open; "bye" closes
#      with 1000; a message over the limit closes with 1009
#   4. a connection past websocket.maxconnections is refused with 503
#   5. on shutdown every phone sees 1001, spread over time; they reconnect by themselves
#      to the next instance and get the alert queued while they were away
#
# It boots its OWN app on APP_PORT with a limit of LIMIT connections, uses the seeded
# device phone-2, and acknowledges only the alerts it created: it stops at the start when
# phone-2 already has some pending. Each check prints PASS or FAIL; any FAIL
# exits 1. Takes about 30 seconds.
#
# Prerequisites: make docker-up, make migrate, make generate-keys (make run is not
# needed). The make target builds both binaries.
#
# Overrides (env): APP_BIN, PHONE_BIN, APP_PORT (default 18092), LIMIT, STARTUP_TIMEOUT,
# LOG_DIR. DATABASE_*, MESSAGING_* and the rest reach the app unchanged.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR/.."

APP_BIN="${APP_BIN:-./bin/go-bricks-demo-project}"
PHONE_BIN="${PHONE_BIN:-./bin/phone-demo}"
APP_PORT="${APP_PORT:-18092}"
LIMIT="${LIMIT:-8}"
STARTUP_TIMEOUT="${STARTUP_TIMEOUT:-60}"
API="http://127.0.0.1:${APP_PORT}/api/v1"
WS="ws://127.0.0.1:${APP_PORT}/api/v1"
DEVICE=phone-2

section() { printf '\n── %s ──────────────────────────\n' "$*"; }
fail() { echo "❌ $*" >&2; exit 1; }

for tool in curl jq; do
    command -v "$tool" >/dev/null 2>&1 || fail "$tool is required but not installed"
done
for bin in "$APP_BIN" "$PHONE_BIN"; do
    [[ -x "$bin" ]] || fail "binary '$bin' not found — run 'make live-alerts-demo'"
done

LOG_DIR="${LOG_DIR:-$(mktemp -d "${TMPDIR:-/tmp}/live-alerts-demo.XXXXXX")}"
mkdir -p "$LOG_DIR"
APP_LOG="$LOG_DIR/app.log"
APP_PID=""
PHONES_PID=""
CREATED=()

start_app() {
    env -u DEBUG APP_ENV=development SERVER_PORT="$APP_PORT" LOG_OUTPUT_FORMAT=json LOG_LEVEL=info \
        WEBSOCKET_MAXCONNECTIONS="$LIMIT" "$APP_BIN" >>"$APP_LOG" 2>&1 &
    APP_PID=$!
    local deadline=$(( $(date +%s) + STARTUP_TIMEOUT ))
    until curl -fsS -o /dev/null --max-time 2 "$API/health" 2>/dev/null; do
        if ! kill -0 "$APP_PID" 2>/dev/null || (( $(date +%s) >= deadline )); then
            tail -n 20 "$APP_LOG" >&2 || true
            fail "the instance on :$APP_PORT did not become healthy"
        fi
        sleep 0.3
    done
}

stop_app() {
    if [[ -n "$APP_PID" ]] && kill -0 "$APP_PID" 2>/dev/null; then
        kill -TERM "$APP_PID" 2>/dev/null || true
        wait "$APP_PID" 2>/dev/null || true
    fi
    APP_PID=""
}

cleanup() {
    [[ -n "$PHONES_PID" ]] && kill "$PHONES_PID" 2>/dev/null || true
    # Acknowledge what this run created and left pending, so the next run starts clean.
    if [[ -n "$APP_PID" ]] && kill -0 "$APP_PID" 2>/dev/null; then
        for id in ${CREATED[@]+"${CREATED[@]}"}; do
            timeout 5 "$PHONE_BIN" -url "$WS" -device "$DEVICE" -ack=false -reconnect=false \
                -send "{\"type\":\"ack\",\"id\":$id}" >/dev/null 2>&1 &
        done
        sleep 1
    fi
    stop_app
}
trap cleanup EXIT

PASSED=0
FAILED=0
check() { # LABEL EXPECTED ACTUAL
    if [[ "$3" == "$2" ]]; then
        echo "PASS  $1"; PASSED=$((PASSED + 1))
    else
        echo "FAIL  $1 (want '$2', got '$3')"; FAILED=$((FAILED + 1))
    fi
}

# queue TITLE — queues an alert and sets ALERT_ID.
queue() {
    ALERT_ID="$(curl -fsS --max-time 10 -H 'Content-Type: application/json' \
        --data "{\"title\":\"$1\",\"body\":\"demo\"}" "$API/devices/$DEVICE/alerts" | jq -r '.data.id')"
    CREATED+=("$ALERT_ID")
}

# handshake DEVICE [curl args...] — the HTTP status of an upgrade request.
handshake() {
    local device="$1"; shift
    curl -s -o /dev/null -w '%{http_code}' --http1.1 --max-time 5 -H 'Connection: Upgrade' -H 'Upgrade: websocket' \
        -H 'Sec-WebSocket-Version: 13' -H 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' "$@" \
        "$API/devices/$device/live" || true
}

phone() { timeout 10 "$PHONE_BIN" -url "$WS" -device "$DEVICE" "$@" 2>&1 || true; }

# has TEXT PATTERN — yes or no.
has() { grep -qE -- "$2" <<<"$1" && echo yes || echo no; }

# await COUNT PATTERN FILE — waits up to 15s for COUNT lines, then prints how many there are.
await() {
    local n=0
    for _ in $(seq 1 60); do
        n="$(grep -cE -- "$2" "$3" || true)"
        (( n >= $1 )) && break
        sleep 0.25
    done
    echo "$n"
}

section "Boot the app on :$APP_PORT, at most $LIMIT connections"
rc=0
curl -s -o /dev/null --max-time 2 "http://127.0.0.1:$APP_PORT/" || rc=$?
(( rc == 7 )) || fail "port $APP_PORT is already in use — set APP_PORT to a free port"
start_app
echo "log: $APP_LOG"

section "1/5  Refusals happen before the upgrade"
check "unknown device answers 403" "403" "$(handshake no-such-phone)"
check "a page from another origin answers 403" "403" "$(handshake "$DEVICE" -H 'Origin: https://elsewhere.example')"
check "a request that is not an upgrade is refused" "426" "$(curl -s -o /dev/null -w '%{http_code}' "$API/devices/$DEVICE/live")"

section "2/5  Delivery and acknowledgement"
# The phones below acknowledge what they get, so nothing else may be waiting here.
out="$(timeout 2 "$PHONE_BIN" -url "$WS" -device "$DEVICE" -ack=false 2>&1 || true)"
[[ "$(has "$out" ' connected$')" == yes ]] || fail "$DEVICE could not connect: $out"
[[ "$(has "$out" 'alert id=')" == no ]] || fail "$DEVICE has pending alerts this demo did not create; acknowledge them first"
queue "first"; first="$ALERT_ID"
out="$(phone -ack=false -send '{"type":"bye"}')"
check "a waiting alert arrives on connect" "yes" "$(has "$out" "alert id=$first ")"
out="$(phone -reconnect=false -count 1)"
check "not acknowledged: it comes back on the next connection" "yes" "$(has "$out" "alert id=$first ")"
check "the acknowledgement is confirmed" "yes" "$(has "$out" "acked id=$first$")"

timeout 20 "$PHONE_BIN" -url "$WS" -device "$DEVICE" -count 1 >"$LOG_DIR/live.log" 2>&1 &
PHONES_PID=$!
await 1 ' connected$' "$LOG_DIR/live.log" >/dev/null
queue "while connected"; second="$ALERT_ID"
rc=0
wait "$PHONES_PID" || rc=$? # 124 when the time ran out before "acked"
PHONES_PID=""
check "an alert queued while connected is confirmed in time" "0" "$rc"
check "and it is the one queued" "yes" "$(has "$(cat "$LOG_DIR/live.log")" "alert id=$second ")"
check "the acknowledged one was not sent again" "no" "$(has "$(cat "$LOG_DIR/live.log")" "alert id=$first ")"

section "3/5  Messages from the phone"
out="$(timeout 2 "$PHONE_BIN" -url "$WS" -device "$DEVICE" -send 'hello' 2>&1 || true)"
check "a bad message gets an error reply" "yes" "$(has "$out" '"type":"error"')"
check "and the connection stays open" "no" "$(has "$out" 'closed|lost')"
out="$(phone -send '{"type":"bye"}')"
check "bye closes with 1000" "yes" "$(has "$out" 'closed code=1000')"
out="$(phone -reconnect=false -send "$(head -c 70000 /dev/zero | tr '\0' x)")"
check "a message over 64 KiB closes with 1009" "yes" "$(has "$out" 'closed code=1009')"

section "4/5  Connection limit"
"$PHONE_BIN" -url "$WS" -device "$DEVICE" -phones "$LIMIT" -wait 3s >"$LOG_DIR/phones.log" 2>&1 &
PHONES_PID=$!
check "$LIMIT phones connect" "$LIMIT" "$(await "$LIMIT" ' connected$' "$LOG_DIR/phones.log")"
check "one more answers 503" "503" "$(handshake "$DEVICE")"

section "5/5  Shutdown and reconnection"
stop_app
check "every phone saw 1001" "$LIMIT" "$(await "$LIMIT" 'closed code=1001' "$LOG_DIR/phones.log")"
spread="$(grep 'closed code=1001' "$LOG_DIR/phones.log" | awk -F'[: ]' '
    { t = $1*3600 + $2*60 + $3; if (NR == 1) first = t; last = t }
    END { d = last - first; if (d < 0) d += 86400; printf "%.1f", d }')"
check "the closes are spread over at least a second (${spread}s)" "yes" \
    "$(awk -v s="$spread" 'BEGIN { print (s >= 1) ? "yes" : "no" }')"
start_app
check "every phone reconnected by itself" "$((LIMIT * 2))" "$(await "$((LIMIT * 2))" ' connected$' "$LOG_DIR/phones.log")"
queue "after restart"
check "an alert reaches them after the restart" "yes" \
    "$([[ "$(await 1 "alert id=$ALERT_ID " "$LOG_DIR/phones.log")" -ge 1 ]] && echo yes || echo no)"
kill "$PHONES_PID" 2>/dev/null || true
PHONES_PID=""

section "Verdict"
echo "passed=$PASSED failed=$FAILED  logs: $LOG_DIR"
(( FAILED == 0 )) || fail "$FAILED check(s) failed"
echo "✅ live alerts reach a phone, survive a drop, and respect the limits"
