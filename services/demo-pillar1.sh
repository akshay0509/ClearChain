#!/usr/bin/env bash
# Pillar 1 demo: a bank degrades, the switch and the network operator agree to
# flag it, every switch's cache updates, and payments fail fast before any
# debit. Debited payments are settled or reconciled by the bank adapter and
# watcher. After a cool-down, the bank is probed and returned to healthy.
#
# Needs the network up with the contracts deployed (tools/deploy-contracts.sh)
# and the services built into ./bin. Run from the services folder.
#
set -u
cd "$(dirname "$0")"
mkdir -p logs
RATE=${RATE:-20}
TAT=${TAT:-60}
MARGIN=${MARGIN:-15}

say() { printf '\n\033[1;34m== %s\033[0m\n' "$*"; }
flag_of() { curl -s "$1/state" | jq -r --arg b "$2" '.flags[] | select(.bankId==$b) | .status'; }
wait_flag() { # url bank status timeout-seconds
  for _ in $(seq 1 $(($4 * 5))); do
    [ "$(flag_of "$1" "$2")" = "$3" ] && return 0
    sleep 0.2
  done
  echo "TIMED OUT waiting for $2 to become $3 at $1" >&2
  return 1
}
wait_p1_settlement() { # switch port; wait for this run's ledger and bank work to clear
  local port=$1 switch_state adapter_state watcher_state pending
  for _ in $(seq 1 540); do
    switch_state=$(curl -sf "http://localhost:$port/state" || echo '{}')
    adapter_state=$(curl -sf http://localhost:9103/state || echo '{}')
    watcher_state=$(curl -sf http://localhost:9105/state || echo '{}')
    pending=$(./bin/ledger switch settlement GetPendingPayments 2>/dev/null \
      | jq --arg p "$P1_PREFIX" '[.[]? | select(.rrn | startswith($p))] | length' 2>/dev/null || echo 1)
    if [ "$(echo "$switch_state" | jq -r '.settlement.waiting // 1')" = 0 ] \
      && [ "$(echo "$adapter_state" | jq -r '.waitingToConfirm // 1')" = 0 ] \
      && [ "$(echo "$watcher_state" | jq -r '.unconfirmed // 1')" = 0 ] \
      && [ "$(echo "$watcher_state" | jq -r '.payerRefundsPending // 1')" = 0 ] \
      && [ "$pending" = 0 ]; then
      echo "all debited payments with prefix $P1_PREFIX are confirmed or reversed; none remain pending"
      return 0
    fi
    sleep 0.5
  done
  echo "DEMO FAILED: settlement or reversal work remains; inspect logs/bankadapter.log and logs/watcher.log." >&2
  return 1
}
port_open() { (exec 3<>"/dev/tcp/127.0.0.1/$1") >/dev/null 2>&1; }

busy_ports=()
for port in 9100 9101 9102 9103 9105 9110; do
  if port_open "$port"; then busy_ports+=("$port"); fi
done
if [ "${#busy_ports[@]}" -gt 0 ]; then
  echo "DEMO FAILED: required ports are already in use: ${busy_ports[*]}" >&2
  echo "Stop manually started switches, bank simulator, operator, bank adapter and watcher; keep the dashboard running, then retry." >&2
  exit 1
fi

PIDS=()
cleanup() { kill "${PIDS[@]}" 2>/dev/null; wait 2>/dev/null; }
remove_pid() {
  local target=$1 i
  for i in "${!PIDS[@]}"; do
    if [ "${PIDS[$i]}" = "$target" ]; then unset 'PIDS[i]'; fi
  done
}
trap cleanup EXIT

say "One-time setup: register the banks and set the settlement deadline"
./bin/setup -tat "$TAT" -margin "$MARGIN" || exit 1

say "Starting bank systems, operator hop, bank adapter, watcher and two switches"
./bin/banksim -notify http://localhost:9103/credited -healthy-fail-rate 0 > logs/banksim.log 2>&1 & PIDS+=($!)
sleep 0.5
./bin/operator > logs/operator.log 2>&1 & PIDS+=($!)
./bin/bankadapter > logs/bankadapter.log 2>&1 & PIDS+=($!)
./bin/watcher > logs/watcher.log 2>&1 & PIDS+=($!)
./bin/switch -name switch-1 -addr :9100 > logs/switch-1.log 2>&1 & SWITCH1_PID=$!; PIDS+=("$SWITCH1_PID")
./bin/switch -name switch-2 -addr :9110 -propose=false > logs/switch-2.log 2>&1 & PIDS+=($!)
wait_http() { # url description
  for _ in $(seq 1 100); do
    curl -sf --max-time 1 "$1" > /dev/null && return 0
    sleep 0.2
  done
  echo "DEMO FAILED: $2 did not become ready; inspect logs/ for its startup error." >&2
  return 1
}
wait_http http://localhost:9101/admin/state "bank simulator" || exit 1
wait_http http://localhost:9100/state "switch-1" || exit 1
wait_http http://localhost:9110/state "switch-2" || exit 1
wait_http http://localhost:9103/state "bank adapter" || exit 1
wait_http http://localhost:9105/state "watcher" || exit 1
for _ in $(seq 1 50); do port_open 9102 && break; sleep 0.2; done
if ! port_open 9102; then
  echo "DEMO FAILED: network operator did not listen on port 9102; inspect logs/operator.log." >&2
  exit 1
fi
curl -fsS -X POST localhost:9101/admin/bank/BANKB/mode -d '{"mode":"healthy"}' > /dev/null
echo "switch-1 sees BANKB: $(flag_of http://localhost:9100 BANKB)   switch-2 sees BANKB: $(flag_of http://localhost:9110 BANKB)"
if [ "$(flag_of http://localhost:9100 BANKB)" != "HEALTHY" ] || [ "$(flag_of http://localhost:9110 BANKB)" != "HEALTHY" ]; then
  echo "BANKB must start HEALTHY for this demo; wait for it to recover or redeploy." >&2
  exit 1
fi

say "Sending $RATE payments/second from BANKA customers to BANKB accounts"
RUN=$(date +%s%N)
P1_PREFIX="P1${RUN}"
./bin/loadgen -rate "$RATE" -duration 130s -prefix "$P1_PREFIX" > logs/loadgen.log 2>&1 & LOADGEN=$!
PIDS+=("$LOADGEN")
sleep 10
tail -n 3 logs/loadgen.log

say "BANKB's core system starts struggling"
curl -s -X POST localhost:9101/admin/bank/BANKB/mode -d '{"mode":"degraded"}'; echo
T_DEGRADE=$(date +%s.%N)
wait_flag http://localhost:9100 BANKB DEGRADED 60 || exit 1
T_FLAG=$(date +%s.%N)
wait_flag http://localhost:9110 BANKB DEGRADED 5 || exit 1
printf 'flag committed and cached %.1fs after the bank began to struggle\n' "$(echo "$T_FLAG - $T_DEGRADE" | bc)"
echo "payments in that gap (before the flag):"
tail -n 12 logs/loadgen.log | sed 's/^/    /'

say "How quickly each switch's cache picked up the committed flag"
curl -s localhost:9100/state | jq -r '.proposals.BANKB | "switch-1 (proposer): commit returned \(.committedAt), cache updated \(.cacheUpdatedAt), lag \(.cacheLagMs) ms\n  reason on ledger: \(.reason)"'
C1=$(curl -s localhost:9100/state | jq -r '.proposals.BANKB.committedAt')
U2=$(curl -s localhost:9110/state | jq -r '.flags[] | select(.bankId=="BANKB") | .updatedAt')
echo "switch-2 (listener): cache updated $U2"
echo "switch-2 lag after commit: $(( ( $(date -d "$U2" +%s%N) - $(date -d "$C1" +%s%N) ) / 1000000 )) ms"

say "The next payment to BANKB, through each switch"
for port in 9100 9110; do
  RRN="DEMO${port}$(date +%s)"
  RESULT=$(curl -fsS -X POST "localhost:$port/pay" -d "{\"rrn\":\"$RRN\",\"payerBank\":\"BANKA\",\"payeeBank\":\"BANKB\",\"amount\":25000}") || {
    echo "DEMO FAILED: switch on port $port did not return a payment decision." >&2
    exit 1
  }
  echo "$RESULT" | jq -c '{rrn, outcome, reason, debited, payeeFlag, decisionMicros, totalMs}'
  if ! echo "$RESULT" | jq -e '.outcome == "DECLINED" and .debited == false and .reason == "PAYEE_BANK_DEGRADED"' > /dev/null; then
    echo "DEMO FAILED: expected a pre-debit PAYEE_BANK_DEGRADED decline from switch on port $port." >&2
    exit 1
  fi
  BANK_RECORD=$(curl -fsS "localhost:9101/bank/BANKA/payment/$RRN")
  echo "  payer bank's own record for $RRN: $BANK_RECORD"
  if ! echo "$BANK_RECORD" | jq -e '.debited == false' > /dev/null; then
    echo "DEMO FAILED: payer bank recorded a debit for a fail-fast decline." >&2
    exit 1
  fi
done

say "BANKB's core system recovers; the flag stays DEGRADED through the cool-down"
curl -s -X POST localhost:9101/admin/bank/BANKB/mode -d '{"mode":"healthy"}'; echo
wait_flag http://localhost:9100 BANKB PROBING 60 || exit 1
echo "cool-down over: BANKB is PROBING, a small share of live payments is let through"
wait_flag http://localhost:9100 BANKB HEALTHY 60 || exit 1
wait_flag http://localhost:9110 BANKB HEALTHY 5 || exit 1
echo "probe payments succeeded for both the switch and the operator: BANKB is HEALTHY on both switches"

say "Flag history on the ledger"
curl -s localhost:9100/state | jq -r '.flags[] | "\(.bankId): \(.status) seq \(.seq) mode \(.mode)"'

if ! wait "$LOADGEN"; then
  echo "DEMO FAILED: load generator did not complete successfully; inspect logs/loadgen.log." >&2
  exit 1
fi
remove_pid "$LOADGEN"
say "Load generator summary"
tail -n 4 logs/loadgen.log
say "Routing decision time on switch-1 (cache lookup only, microseconds)"
curl -s localhost:9100/state | jq -c '.decisionMicros'
say "Outcomes on switch-1"
curl -s localhost:9100/state | jq -c '{outcomes, reasons}'
say "What the banks actually did"
curl -s localhost:9101/admin/state | jq -c '.[]'

say "Reconciling every debited payment in this run"
wait_p1_settlement 9100 || exit 1

if curl -sf --max-time 2 http://localhost:8080/api/orgs > /dev/null; then
  say "Automatic switch failover (the payee bank stays BANKB)"
  kill "$SWITCH1_PID" 2>/dev/null || true
  wait "$SWITCH1_PID" 2>/dev/null || true
  remove_pid "$SWITCH1_PID"
  for _ in $(seq 1 25); do
    if ! curl -sf --max-time 1 http://localhost:9100/state > /dev/null; then break; fi
    sleep 0.2
  done
  if curl -sf --max-time 1 http://localhost:9100/state > /dev/null; then
    echo "DEMO FAILED: switch-1 did not stop for the failover check" >&2
    exit 1
  fi
  AUTO_RRN="${P1_PREFIX}AUTO"
  AUTO_RESULT=$(curl -sf --max-time 10 -X POST http://localhost:8080/api/pay \
    -H 'Content-Type: application/json' \
    -d "{\"rrn\":\"$AUTO_RRN\",\"payerBank\":\"BANKA\",\"payeeBank\":\"BANKB\",\"amount\":25000,\"switch\":-1}") || {
      echo "DEMO FAILED: dashboard could not submit the automatic failover payment" >&2
      exit 1
    }
  echo "$AUTO_RESULT" | jq -c '{rrn, outcome, routedBy, autoSelected, debited}'
  [ "$(echo "$AUTO_RESULT" | jq -r '.routedBy')" = "switch-2" ] || {
    echo "DEMO FAILED: automatic routing did not select switch-2" >&2
    exit 1
  }
  [ "$(echo "$AUTO_RESULT" | jq -r '.outcome')" = "SUCCESS" ] || {
    echo "DEMO FAILED: the surviving switch did not complete the payment" >&2
    exit 1
  }
  echo "The request used switch-2; BANKB remained the fixed payee bank."
  wait_p1_settlement 9110 || exit 1
else
  echo "Dashboard is not running; automatic switch failover is available in the dashboard demo."
fi
