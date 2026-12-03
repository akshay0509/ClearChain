== One-time setup: register the banks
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

== Starting bank systems, operator hop and two switches
switch-1 sees BANKB: HEALTHY   switch-2 sees BANKB: HEALTHY

== Sending 20 payments/second from BANKA customers to BANKB merchants
t=  8s  SUCCESS=20
t=  9s  SUCCESS=20
t= 10s  SUCCESS=20

== BANKB's core system starts struggling
{"bank":"BANKB","mode":"degraded"}

flag committed and cached 6.7s after the bank began to struggle
payments in that gap (before the flag):
    t=  5s  SUCCESS=20
    t=  6s  SUCCESS=18
    t=  7s  SUCCESS=21
    t=  8s  SUCCESS=20
    t=  9s  SUCCESS=20
    t= 10s  SUCCESS=20
    t= 11s  SUCCESS=2
    t= 12s  FAILED_REVERSED:PAYEE_BANK_REJECTED=1  SUCCESS=1
    t= 13s  SUCCESS=13
    t= 14s  PENDING:PAYEE_BANK_NO_CONFIRMATION=7  SUCCESS=13
    t= 15s  FAILED_REVERSED:PAYEE_BANK_REJECTED=3  PENDING:PAYEE_BANK_NO_CONFIRMATION=4  SUCCESS=9
    t= 16s  FAILED_REVERSED:PAYEE_BANK_REJECTED=3  PENDING:PAYEE_BANK_NO_CONFIRMATION=8  SUCCESS=9

== How quickly each switch's cache picked up the committed flag
switch-1 (proposer): commit returned 2026-12-03T17:25:44.104478903Z, cache updated 2026-12-03T17:25:44.104886895Z, lag 0 ms
  reason on ledger: 11 of 53 timed out, 4 failed, p95 3001ms
switch-2 (listener): cache updated 2026-12-03T17:25:44.104899509Z
switch-2 lag after commit: 0 ms

== The next payment to BANKB, through each switch
{"rrn":"DEMO91001796318744","outcome":"DECLINED","reason":"PAYEE_BANK_DEGRADED","debited":false,"payeeFlag":"DEGRADED","decisionMicros":3.684,"totalMs":0}
  payer bank's own record for DEMO91001796318744: {"debited":false,"credited":false,"reversed":false,"returned":false,"supplierDebited":false,"supplierCredited":false,"paidOut":false,"amount":0}
{"rrn":"DEMO91101796318744","outcome":"DECLINED","reason":"PAYEE_BANK_DEGRADED","debited":false,"payeeFlag":"DEGRADED","decisionMicros":5.89,"totalMs":0}
  payer bank's own record for DEMO91101796318744: {"debited":false,"credited":false,"reversed":false,"returned":false,"supplierDebited":false,"supplierCredited":false,"paidOut":false,"amount":0}

== BANKB's core system recovers; the flag stays DEGRADED through the cool-down
{"bank":"BANKB","mode":"healthy"}

cool-down over: BANKB is PROBING, a small share of live payments is let through
probe payments succeeded for both the switch and the operator: BANKB is HEALTHY on both switches

== Flag history on the ledger
BANKA: HEALTHY seq 0 mode FAIL_FAST
BANKB: HEALTHY seq 3 mode FAIL_FAST
SPONSORBANK: HEALTHY seq 0 mode FAIL_FAST

== Load generator summary

sent 2600 payments in 2m10s
totals: DECLINED:PAYEE_BANK_DEGRADED=677  DECLINED:PAYEE_BANK_RECOVERING=300  FAILED_REVERSED:PAYEE_BANK_REJECTED=11  PAYER_FAILED:PAYER_BANK_DID_NOT_DEBIT=2  PENDING:PAYEE_BANK_NO_CONFIRMATION=43  SUCCESS=1567
debited but unconfirmed (stuck): 43

== Routing decision time on switch-1 (cache lookup only, microseconds)
{"max":100.878,"p50":4.342,"p99":19.533,"samples":2601}

== Outcomes on switch-1
{"outcomes":{"DECLINED":978,"FAILED_REVERSED":11,"PAYER_FAILED":2,"PENDING":43,"SUCCESS":1567},"reasons":{"PAYEE_BANK_DEGRADED":678,"PAYEE_BANK_NO_CONFIRMATION":43,"PAYEE_BANK_RECOVERING":300,"PAYEE_BANK_REJECTED":11,"PAYER_BANK_DID_NOT_DEBIT":2,"PROBE":15}}

== What the banks actually did
{"bank":"BANKA","mode":"healthy","requests":1634,"debits":1621,"credits":0,"reversed":11,"payouts":0}
{"bank":"BANKB","mode":"healthy","requests":1621,"debits":0,"credits":1567,"reversed":0,"payouts":0}
{"bank":"SPONSORBANK","mode":"healthy","requests":0,"debits":0,"credits":0,"reversed":0,"payouts":0}