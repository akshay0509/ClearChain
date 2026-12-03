== One-time setup: register the banks and set the settlement deadline
Health flags: the network operator registers the banks
  present: BANKA
  present: BANKB
  present: SPONSORBANK
Settlement: the network operator registers the banks and sets the deadline rule
  present: BANKA
  present: BANKB
  present: SPONSORBANK
  done:    deadline 60s after debit, auto-reversal opens 15s before it
Settlement: the aggregator onboards its merchants (2% fee, 18% GST on the fee)
  present: M001 Raju Electronics
  present: M002 Lakshmi Kirana Store
Settlement: the sponsor bank records the aggregator's pre-funded float
  present: float holds Rs 5000000.00
Setup complete.

== Starting bank systems, operator hop, bank adapter, watcher and two switches
switch-1 sees BANKB: HEALTHY   switch-2 sees BANKB: HEALTHY

== Sending 20 payments/second from BANKA customers to BANKB accounts
t=  7s  SUCCESS=20
t=  8s  SUCCESS=20
t=  9s  SUCCESS=21

== BANKB's core system starts struggling
{"bank":"BANKB","mode":"degraded"}

flag committed and cached 6.9s after the bank began to struggle
payments in that gap (before the flag):
    t=  5s  SUCCESS=19
    t=  6s  SUCCESS=21
    t=  7s  SUCCESS=20
    t=  8s  SUCCESS=20
    t=  9s  SUCCESS=21
    t= 10s  SUCCESS=19
    t= 11s  SUCCESS=1
    t= 12s  SUCCESS=2
    t= 13s  PENDING:PAYEE_BANK_OUTCOME_UNKNOWN=2  SUCCESS=11
    t= 14s  PENDING:PAYEE_BANK_NO_CONFIRMATION=6  SUCCESS=15
    t= 15s  PENDING:PAYEE_BANK_NO_CONFIRMATION=6  SUCCESS=9
    t= 16s  PENDING:PAYEE_BANK_NO_CONFIRMATION=9  SUCCESS=13

== How quickly each switch's cache picked up the committed flag
switch-1 (proposer): commit returned 2026-12-03T19:16:43.236755699Z, cache updated 2026-12-03T19:16:43.228422762Z, lag -8 ms
  reason on ledger: 10 of 53 timed out, 2 failed, p95 3001ms
switch-2 (listener): cache updated 2026-12-03T19:16:43.228213753Z
switch-2 lag after commit: -8 ms

== The next payment to BANKB, through each switch
{"rrn":"DEMO91001796325403","outcome":"DECLINED","reason":"PAYEE_BANK_DEGRADED","debited":false,"payeeFlag":"DEGRADED","decisionMicros":5.183,"totalMs":0}
  payer bank's own record for DEMO91001796325403: {"debited":false,"credited":false,"reversed":false,"returned":false,"supplierDebited":false,"supplierCredited":false,"paidOut":false,"amount":0}
{"rrn":"DEMO91101796325403","outcome":"DECLINED","reason":"PAYEE_BANK_DEGRADED","debited":false,"payeeFlag":"DEGRADED","decisionMicros":3.668,"totalMs":0}
  payer bank's own record for DEMO91101796325403: {"debited":false,"credited":false,"reversed":false,"returned":false,"supplierDebited":false,"supplierCredited":false,"paidOut":false,"amount":0}

== BANKB's core system recovers; the flag stays DEGRADED through the cool-down
{"bank":"BANKB","mode":"healthy"}

cool-down over: BANKB is PROBING, a small share of live payments is let through
probe payments succeeded for both the switch and the operator: BANKB is HEALTHY on both switches

== Flag history on the ledger
BANKA: HEALTHY seq 0 mode FAIL_FAST
BANKB: HEALTHY seq 6 mode FAIL_FAST
SPONSORBANK: HEALTHY seq 0 mode FAIL_FAST

== Load generator summary

sent 2600 payments in 2m10s
totals: DECLINED:PAYEE_BANK_DEGRADED=667  DECLINED:PAYEE_BANK_RECOVERING=304  PENDING:PAYEE_BANK_NO_CONFIRMATION=43  PENDING:PAYEE_BANK_OUTCOME_UNKNOWN=6  SUCCESS=1580
debited but awaiting confirmation at response: 49

== Routing decision time on switch-1 (cache lookup only, microseconds)
{"max":1231.619,"p50":4.922,"p99":40.733,"samples":2601}

== Outcomes on switch-1
{"outcomes":{"DECLINED":972,"PENDING":49,"SUCCESS":1580},"reasons":{"PAYEE_BANK_DEGRADED":668,"PAYEE_BANK_NO_CONFIRMATION":43,"PAYEE_BANK_OUTCOME_UNKNOWN":6,"PAYEE_BANK_RECOVERING":304}}

== What the banks actually did
{"bank":"BANKA","mode":"healthy","requests":1678,"debits":1629,"credits":0,"reversed":49,"payouts":0}
{"bank":"BANKB","mode":"healthy","requests":1629,"debits":0,"credits":1580,"reversed":0,"payouts":0}
{"bank":"SPONSORBANK","mode":"healthy","requests":0,"debits":0,"credits":0,"reversed":0,"payouts":0}

== Reconciling every debited payment in this run
all debited payments with prefix P11796325386333418709 are confirmed or reversed; none remain pending
Dashboard is not running; automatic switch failover is available in the dashboard demo.