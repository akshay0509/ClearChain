<div align="center">

# ClearChain

### LIVE DEMO RUN REPORT

**✅ OVERALL RESULT: PASS WITH RECONCILIATION CAVEAT**

`3 December 2026` &nbsp;·&nbsp; `Ubuntu on WSL2` &nbsp;·&nbsp; baseline [`c3e03b4`](https://github.com/akshay0509/ClearChain/commit/c3e03b4)

*Fix live demo integration failures*

</div>

| **PILLAR DEMOS** | **GO TEST MODULES** | **DASHBOARD** |
|:---:|:---:|:---:|
| **4 / 4 passed** | **5 / 5 passed** | **HTTP smoke test passed** |

## Executive summary

All four live pillar demos completed successfully on the running network. The final Go test suites passed, and the dashboard HTTP smoke test passed in earlier validation. The follow-up duplicate-response fix was verified with the final Pillar 2 rerun. The network had its contracts deployed and `./bin/setup` completed before the demos.

| Area | Result | Evidence |
|---|---|---|
| Chaincode and service unit tests | ✅ **PASS** | All five Go module test commands returned exit code 0 |
| Pillar 1 — Health-aware routing | ✅ **PASS** | Both switches declined before debit; bank recovered through probing |
| Pillar 2 — Merchant settlement | ✅ **PASS** | 100-payment burst, reversal, float cycle, and SQL reconciliation; duplicate replay rejected before a second debit |
| Pillar 3 — Supplier payments | ✅ **PASS** | Three obligations reached `PAID` after bank confirmations |
| Pillar 4 — Fraud recovery | ✅ **PASS** | Targeted holds, usable balance, pro-rata recovery, and privacy checks |
| Dashboard | ✅ **PASS** | `/` and `/api/orgs` returned 200; unsupported root POST returned 405 |

---

## 01 · Test results

### Go unit tests

Final check ran `go test -count=1 ./...` in `services` and each chaincode module, using Go 1.26.1 in Ubuntu on WSL2. All packages passed:

```text
?   	clearchain/services/cmd/aggregator	[no test files]
?   	clearchain/services/cmd/bankadapter	[no test files]
ok  	clearchain/services/cmd/banksim	0.012s
ok  	clearchain/services/cmd/dashboard	0.015s
?   	clearchain/services/cmd/fraudemo	[no test files]
?   	clearchain/services/cmd/ledger	[no test files]
?   	clearchain/services/cmd/loadgen	[no test files]
?   	clearchain/services/cmd/operator	[no test files]
?   	clearchain/services/cmd/probe	[no test files]
?   	clearchain/services/cmd/scdemo	[no test files]
?   	clearchain/services/cmd/setup	[no test files]
ok  	clearchain/services/cmd/switch	0.014s
ok  	clearchain/services/cmd/watcher	0.017s
?   	clearchain/services/internal/fabric	[no test files]
ok  	clearchain/services/internal/flagcache	0.009s
ok  	clearchain/services/internal/health	0.007s
?   	clearchain/services/internal/observer	[no test files]
ok  	clearchain/chaincode/healthflag	0.014s
ok  	clearchain/chaincode/settlement	0.013s
ok  	clearchain/chaincode/supplychain	0.023s
ok  	clearchain/chaincode/fraudhold	0.018s
```

The services suite includes the new bank-payout, watcher-replay, JSON idempotency-response, and cross-switch duplicate-response tests. The fraud-hold test expectation was updated to match the contract's current refusal message.

### Pillar 1 · Health-aware, fail-fast routing

The demo generated traffic at 20 payments per second, degraded Bank B, and verified the committed health flag on both switches.

- The flag was committed and cached about **6.5 seconds** after degradation; both switch caches reported **0 ms** lag after the commit.
- Both switches declined the next Bank B payment as `PAYEE_BANK_DEGRADED`.
- The payer bank recorded **no debit** for either decline.
- Bank B recovered through the `PROBING` state and returned to `HEALTHY`.
- The load generator sent **2,600 payments** over 130 seconds. Switch routing decision latency was **4.241 µs p50**, **15.464 µs p99**, and **257.198 µs maximum**.

### Pillar 2 · Merchant settlement

The demo verified payout ordering, duplicate protection, burst settlement, automatic reversal, float repayment, and SQL reconciliation.

- A Rs 1,000 payment produced a Rs 976.40 merchant payout, with Rs 20.00 fee and Rs 3.60 GST.
- A **100-payment burst** completed; the 100 distinct payouts totalled **Rs 9,813.98**.
- In the final post-fix rerun, both same-switch and cross-switch retries returned `DUPLICATE`; the second switch reported `RRN_ALREADY_APPLIED_BY_BANK` without debiting again.
- An unconfirmed payment was not eligible for payout and was reversed **46 seconds after debit**, 14 seconds before its deadline. The payer bank recorded the reversal; the float was unchanged by it.
- The settlement cycle restored the float to **Rs 5,000,000.00**.
- The final run matched all **607 of 607** settlement-file lines with zero amount/bank differences. The persisted ledger also had **102 confirmed rows absent from that file** after interrupted validation attempts.

> Reconciliation is cumulative on this persistent ledger. Every row in the final settlement file matched, but 102 additional confirmed ledger rows were not represented in it after earlier interrupted verification runs. This run therefore does not establish a fully reconciled history.

> **Cross-switch duplicate observation in the original run:** The switch response was `SUCCESS` even though the chaincode refused the duplicate ledger write. This exposed a type mismatch in the bank simulator's idempotency response; the final fix and successful post-fix verification are documented below.

### Pillar 3 · Multi-tier supplier payments

The demo created a buyer-to-supplier chain with Rs 10 lakh at the top, then Rs 6 lakh and Rs 2.5 lakh downstream.

- The buyer's release recorded one split and one buyer-bank debit.
- Bank A and Bank B recorded the three nonzero supplier credits.
- Each supplier confirmed its credit; only then did all three obligations become `PAID`.
- The Switch could see the public obligations but found **zero** public rows containing amounts or invoice references.

### Pillar 4 · Targeted fraud recovery

The demo traced two victims' payments through a mule account and a second account, then tested holds and recovery.

- Targeted holds covered **Rs 70,000** of disputed funds while leaving **Rs 25,000** usable in the mule account.
- Spending Rs 20,000 of the usable balance succeeded; a further Rs 10,000 was refused.
- The first recovery distributed Rs 50,000 pro rata: Rs 30,000 to one victim and Rs 20,000 to the other.
- A second order recovered the Rs 30,000 transferred onward. Both recovery orders reached `COMPLETE`.
- Bank B's database contained **zero** rows with the victims' names in its fraud-hold tables.

### Dashboard smoke test

The dashboard initially panicked during route registration. After correcting the overlapping ServeMux patterns, a temporary dashboard process started successfully:

| Request | Result |
|---|---|
| `GET /` | `200`, HTML |
| `GET /api/orgs` | `200`, JSON |
| `POST /` | `405 Method Not Allowed` |

This was an HTTP smoke test, not a full browser-based end-to-end test.

---

## 02 · Issues found and fixes applied

| Issue found during testing | Fix |
|---|---|
| Bank simulator treated the gross escrow credit and smaller net merchant payout as conflicting amounts | Store `paidOutAmount` separately, preserve the original credit amount, and reject only mismatched duplicate payouts |
| Replayed reversal events could block a new refund when the restarted simulator had no matching debit | Check the payer simulator record before refunding; skip stale replay when no debit exists, while still processing recorded debits |
| A supplier credit within the buyer's own bank was rejected | Permit same-bank supplier credits while retaining bank and batch validation |
| Fraud demo attempted to pay a shop account that had not been opened | Open the shop account before the spend checks |
| Dashboard route registration conflicted between `GET /` and `/api/` | Use a method-checked root handler and preserve GET/HEAD-only static serving |
| Dashboard startup log constructed an invalid URL | Log the configured address directly |
| Fraud-hold test expected outdated refusal wording | Align its assertion with the current contract message |
| Bank simulator encoded `idempotent` as a string, so a second switch treated a repeated debit as success | Return a JSON boolean, and let the switch recognize both the boolean and legacy string form |

The earlier demo fixes were pushed in commit [`c3e03b4`](https://github.com/akshay0509/ClearChain/commit/c3e03b4). The duplicate-response correction and its regression coverage are part of the current submission changes.

---

## 03 · Run notes and limits

- The demos use simulated bank systems; **no real bank rails or real payments** were involved.
- The demos write transactions and sample cases to the ledger. The reruns added more records; they remain on the running network.
- The final Pillar 2 reconciliation matched all 607 rows in its settlement file, but 102 additional confirmed ledger rows were absent after interrupted verification runs. The historical ledger and restored log file are therefore not fully aligned.
- Temporary demo services and the dashboard smoke-test process were stopped afterward. The underlying Fabric network was left running.
- The dashboard was checked over HTTP; browser rendering and full interactive UI journeys were not exercised in this run.

---

## 04 · Full demo console output

The transcripts below are from the four demos rerun on **3 December 2026**. Each command exited with code **0**. They contain combined stdout and stderr; only terminal color-control sequences are omitted for readability. The original Pillar 2 transcript records the duplicate-response defect found during the final check. The Go test outputs above are from this final check; the dashboard HTTP smoke-test results are from earlier validation.

<details>
<summary><strong>Pillar 1 - Health-aware routing</strong> | <code>./demo-pillar1.sh</code> | exit code 0</summary>

```text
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
t=  8s  SUCCESS=21
t=  9s  SUCCESS=20
t= 10s  SUCCESS=19

== BANKB's core system starts struggling
{"bank":"BANKB","mode":"degraded"}

flag committed and cached 6.5s after the bank began to struggle
payments in that gap (before the flag):
    t=  5s  SUCCESS=20
    t=  6s  SUCCESS=20
    t=  7s  SUCCESS=20
    t=  8s  SUCCESS=21
    t=  9s  SUCCESS=20
    t= 10s  SUCCESS=19
    t= 11s  SUCCESS=2
    t= 12s  SUCCESS=2
    t= 13s  PAYER_FAILED:PAYER_BANK_DID_NOT_DEBIT=1  SUCCESS=9
    t= 14s  FAILED_REVERSED:PAYEE_BANK_REJECTED=2  PENDING:PAYEE_BANK_NO_CONFIRMATION=7  SUCCESS=11
    t= 15s  FAILED_REVERSED:PAYEE_BANK_REJECTED=1  PENDING:PAYEE_BANK_NO_CONFIRMATION=6  SUCCESS=16
    t= 16s  FAILED_REVERSED:PAYEE_BANK_REJECTED=4  PENDING:PAYEE_BANK_NO_CONFIRMATION=4  SUCCESS=9

== How quickly each switch's cache picked up the committed flag
switch-1 (proposer): commit returned 2026-12-02T20:11:36.254710299Z, cache updated 2026-12-02T20:11:36.254562776Z, lag 0 ms
  reason on ledger: 13 of 56 timed out, 3 failed, p95 3001ms
switch-2 (listener): cache updated 2026-12-02T20:11:36.254572094Z
switch-2 lag after commit: 0 ms

== The next payment to BANKB, through each switch
{"rrn":"DEMO91001796242296","outcome":"DECLINED","reason":"PAYEE_BANK_DEGRADED","debited":false,"payeeFlag":"DEGRADED","decisionMicros":4.818,"totalMs":0}
  payer bank's own record for DEMO91001796242296: {"debited":false,"credited":false,"reversed":false,"returned":false,"supplierDebited":false,"supplierCredited":false,"paidOut":false,"amount":0}
{"rrn":"DEMO91101796242296","outcome":"DECLINED","reason":"PAYEE_BANK_DEGRADED","debited":false,"payeeFlag":"DEGRADED","decisionMicros":2.727,"totalMs":0}
  payer bank's own record for DEMO91101796242296: {"debited":false,"credited":false,"reversed":false,"returned":false,"supplierDebited":false,"supplierCredited":false,"paidOut":false,"amount":0}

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
totals: DECLINED:PAYEE_BANK_DEGRADED=681  DECLINED:PAYEE_BANK_RECOVERING=303  FAILED_REVERSED:PAYEE_BANK_REJECTED=11  PAYER_FAILED:PAYER_BANK_DID_NOT_DEBIT=6  PENDING:PAYEE_BANK_NO_CONFIRMATION=39  SUCCESS=1560
debited but unconfirmed (stuck): 39

== Routing decision time on switch-1 (cache lookup only, microseconds)
{"max":257.198,"p50":4.241,"p99":15.464,"samples":2601}

== Outcomes on switch-1
{"outcomes":{"DECLINED":985,"FAILED_REVERSED":11,"PAYER_FAILED":6,"PENDING":39,"SUCCESS":1560},"reasons":{"PAYEE_BANK_DEGRADED":682,"PAYEE_BANK_NO_CONFIRMATION":39,"PAYEE_BANK_RECOVERING":303,"PAYEE_BANK_REJECTED":11,"PAYER_BANK_DID_NOT_DEBIT":6,"PROBE":15}}

== What the banks actually did
{"bank":"BANKA","mode":"healthy","requests":1627,"debits":1610,"credits":0,"reversed":11,"payouts":0}
{"bank":"BANKB","mode":"healthy","requests":1610,"debits":0,"credits":1560,"reversed":0,"payouts":0}
{"bank":"SPONSORBANK","mode":"healthy","requests":0,"debits":0,"credits":0,"reversed":0,"payouts":0}
Dashboard is not running; automatic switch failover is available in the dashboard demo.
```

</details>

<details>
<summary><strong>Pillar 2 - Merchant settlement</strong> | <code>./demo-pillar2.sh</code> | exit code 0</summary>

```text
== One-time setup: banks, merchants, the deadline rule and the float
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

== Starting bank systems, operator hop, two switches, bank adapter, aggregator service and watcher
float at start: Rs 5000000.00

== 1. A customer pays Raju Electronics Rs 1,000 (RRN M179624241601)
{"rrn":"M179624241601","outcome":"SUCCESS","debited":true,"totalMs":139}
payout on the ledger: gross Rs 1000  = merchant Rs 976.4 + aggregator fee Rs 20 + GST Rs 3.6   (float lane 3)
ledger timestamps: debited 1796242417, escrow credit confirmed 1796242418, merchant paid out 1796242419  -> status PAID_OUT
sponsor bank's own record: {"debited":false,"credited":true,"reversed":false,"returned":false,"supplierDebited":false,"supplierCredited":false,"paidOut":true,"paidOutAmount":97640,"amount":100000}
from the escrow credit landing to the merchant being paid: 2685 ms
float now: Rs 4999023.60 (down by the merchant amount only)

== 2. A payout is refused until the sponsor bank has confirmed the escrow credit
{"rrn":"S179624241601","outcome":"PENDING","reason":"PAYEE_BANK_NO_CONFIRMATION","debited":true}
on the ledger: status DEBITED, debited at 1796242420, deadline 1796242480 (60s later)
the aggregator asks for a payout anyway:
   refused: payment S179624241601 is DEBITED; a payout needs the escrow credit to be confirmed first
the watcher's request to reverse it now, well before the deadline:
   refused: too early: the reversal window for S179624241601 opens in 41s (deadline in 56s)

== 3. The same RRN arrives again
at the same switch:
{"rrn":"M179624241601","outcome":"DUPLICATE","reason":"RRN_ALREADY_PROCESSED","debited":false}
at a different switch, which has never seen it:
{"rrn":"M179624241601","outcome":"SUCCESS"}
   the chaincode refused to record it a second time: {"duplicatesRefusedByLedger":1,"failed":0,"recorded":0,"waiting":0}
a second payout request for it:
   refused: duplicate: payment M179624241601 was already paid out at 1796242419
still one payment, status PAID_OUT, paid out once at 1796242419

== 4. 100 merchant payments at the same instant
   sent 100 payments at once (RRN prefix B1796242416), all answered in 244ms
   totals: SUCCESS=100
   all 100 recorded, confirmed and paid out 7.9s after the last switch response
   aggregator: 101 payouts committed, 0 refused, 405 duplicates, 35 resubmitted after a float-lane conflict
   escrow credit to merchant paid: median 5857 ms, 95th percentile 7738 ms, slowest 7789 ms
   ledger, by SQL: 100 payouts for 100 distinct RRNs, Rs 9813.98 paid to merchants
   float fell by Rs 9813.98; the 100 payouts total Rs 9813.98

== 5. The stuck payment S179624241601 reaches its reversal window (60s deadline, opens 15s before)
watcher is tracking: {"unconfirmed":1,"rule":{"tatSeconds":60,"reverseMarginSeconds":15}}
reversed on the ledger 46s after the debit, 14s before the deadline; within deadline: true; compensation owed: Rs 0; float advanced: false; requested by NPCIOrgMSP
payer bank's own record: {"debited":true,"credited":false,"reversed":true,"returned":false,"supplierDebited":false,"supplierCredited":false,"paidOut":false,"amount":250000}
a payout for it is impossible: payment S179624241601 is REVERSED; a payout needs the escrow credit to be confirmed first
float unchanged by the reversal: Rs 4989209.62

== 6. The aggregator's settlement cycle releases escrow and repays the float
cycle CYCLE-1796242416-1: 100 payouts, Rs 10692.53 back to the float, aggregator keeps fee Rs 218.52 + GST Rs 39.24
cycle CYCLE-1796242416-2: 1 payouts, Rs 97.85 back to the float, aggregator keeps fee Rs 2 + GST Rs 0.36
float after the cycle: Rs 5000000.00
float is back to where it started: the advance was a short-term funding cost, not a loss

== 7. Reconciliation against the operator's settlement file, in SQL

Ledger payments by status
   status   | payments |  rupees
------------+----------+----------
 REIMBURSED |      506 | 56252.50
 REVERSED   |        5 | 12500.00


Settlement file against the ledger
 lines_in_file | matched | amount_or_bank_differs | in_file_not_on_ledger | confirmed_on_ledger_not_in_file | in_file_but_unconfirmed_on_ledger
---------------+---------+------------------------+-----------------------+---------------------------------+-----------------------------------
           506 |     506 |                      0 |                     0 |                               0 |                                 0


Never credited, so correctly absent from the file
      rrn      |  status  | rupees
---------------+----------+---------
 S179624111601 | REVERSED | 2500.00
 S179624118101 | REVERSED | 2500.00
 S179624142801 | REVERSED | 2500.00
 S179624150301 | REVERSED | 2500.00
 S179624241601 | REVERSED | 2500.00


Merchant payouts and what the aggregator earned
 payouts | gross_rupees | paid_to_merchants | aggregator_fee | gst_on_fee
---------+--------------+-------------------+----------------+------------
     506 |     56252.50 |          54928.30 |        1122.60 |     201.60


== Summary
switch-1: {"outcomes":{"DUPLICATE":1,"PENDING":1,"SUCCESS":101},"settlement":{"duplicatesRefusedByLedger":0,"failed":0,"recorded":102,"waiting":0}}
banks:    [{"bank":"BANKA","mode":"healthy","requests":104,"debits":102,"credits":0,"reversed":1,"payouts":0},{"bank":"BANKB","mode":"healthy","requests":0,"debits":0,"credits":0,"reversed":0,"payouts":0},{"bank":"SPONSORBANK","mode":"healthy","requests":204,"debits":0,"credits":101,"reversed":0,"payouts":101}]

Pillar 2 demo complete.
```

</details>

<details>
<summary><strong>Pillar 3 - Supplier payments</strong> | <code>./demo-pillar3.sh</code> | exit code 0</summary>

```text
== Each party registers itself, with its own identity
   present    ANCHOR Anchor Motors
   present    TIER1  Precision Castings
   present    TIER2  Shree Forgings
   present    TIER3  Raju Tooling

== The buyer opens chain PO-1796242476: it owes Tier-1 Rs 10,00,000
   refused, as it should be: Tier-1 opening a chain as if it were the buyer
     -> chaincode response 500, only a buyer can open a chain; TIER1 is a SUPPLIER
   PO-1796242476-1  Anchor Motors owes Precision Castings Rs 10,00,000  (active)

== Tier-1 registers what it owes Tier-2; the buyer, the tier above, approves
   refused, as it should be: Tier-2 registering an obligation before it has a place in the chain
     -> chaincode response 500, TIER2 is not owed anything in chain PO-1796242476, so it has nothing to pass down
   refused, as it should be: the buyer registering Tier-1's obligation on Tier-1's behalf
     -> chaincode response 500, a buyer's obligation is the chain itself; only suppliers register downstream obligations
   refused, as it should be: Tier-1 passing down more than it is owed
     -> chaincode response 500, TIER1 is owed 100000000 paise in this chain and has already registered 0 for its suppliers; it cannot pass down 100000001 more
   PO-1796242476-2  Precision Castings owes Shree Forgings Rs 6,00,000  (registered, awaiting the buyer)
   refused, as it should be: Tier-2 approving the obligation it benefits from
     -> chaincode response 500, obligation PO-1796242476-2 can only be approved by ANCHOR, the tier above TIER1; caller is TIER2
   refused, as it should be: Tier-2 passing money down before its own place is approved
     -> chaincode response 500, TIER2's own place in chain PO-1796242476 has not been approved yet
   PO-1796242476-2  approved by Anchor Motors

== Tier-2 registers what it owes Tier-3; Tier-1, the tier above, approves
   PO-1796242476-3  Shree Forgings owes Raju Tooling Rs 2,50,000  (registered, awaiting Tier-1)
   refused, as it should be: the buyer approving in Tier-1's place
     -> chaincode response 500, obligation PO-1796242476-3 can only be approved by TIER1, the tier above TIER2; caller is ANCHOR
   PO-1796242476-3  approved by Precision Castings

== Section 43B(h) view for this chain, today (goods accepted 12 days ago)
   DUE_SOON    TIER2 owes TIER3 (MICRO)   Rs 2,50,000  2 day(s) left; TIER2 must pay or lose the deduction
   OK          TIER1 owes TIER2 (SMALL)   Rs 6,00,000  17 day(s) left
   NOT_COVERED ANCHOR owes TIER1 (MEDIUM)  Rs 10,00,000  creditor is a medium enterprise; 43B(h) does not apply

== The same view four days from now, if nothing is paid
   OVERDUE     TIER2 owes TIER3 (MICRO)   Rs 2,50,000  1 day(s) overdue; TIER2's deduction is disallowed until paid
   OK          TIER1 owes TIER2 (SMALL)   Rs 6,00,000  14 day(s) left
   NOT_COVERED ANCHOR owes TIER1 (MEDIUM)  Rs 10,00,000  creditor is a medium enterprise; 43B(h) does not apply

== Contract values are private to the orgs involved
   Tier-3 reads its own terms:   {"obligationId":"PO-1796242476-3","amount":25000000,"invoiceRef":"INV-T2-41"}
   refused, as it should be: the Switch org, not party to this chain, reading the same terms
     -> chaincode response 500, failed to read private terms:PO-1796242476-3: GET_STATE failed: transaction ID: e5e0fefd21cf2e02795f12b4469f6c08e38bc3c8594dcb152f6b5c83a322e4fd: tx creator does not have read access permission on privateda...
   The Switch org can still see that the obligations exist and their dates (1871 bytes, no amounts or invoice references)

== The buyer releases one payment of Rs 10,00,000
   refused, as it should be: Tier-1 releasing the buyer's payment
     -> chaincode response 500, only ANCHOR, the buyer of chain PO-1796242476, can release its payment; caller is TIER1
   committed: transaction 8e2b1c7626b095b0d21a5975b71c30d4eea4169bb8250a925ce4d4f02877a9fc in block 254
   tier    party               bank   owed from above    passed down       credited
   Tier-1  Precision Castings  BANKA    Rs 10,00,000    Rs 6,00,000    Rs 4,00,000
   Tier-2  Shree Forgings      BANKB     Rs 6,00,000    Rs 2,50,000    Rs 3,50,000
   Tier-3  Raju Tooling        BANKA     Rs 2,50,000           Rs 0    Rs 2,50,000
   credits add up to Rs 10,00,000, all written by the one transaction above
   chain status after instructions: RELEASING; obligations remain unpaid until bank confirmations

== The buyer bank debits once; banks execute nonzero supplier transfers, then parties confirm them
   event ReleaseStarted from block 254: {"chainId":"PO-1796242476","creditedParties":["TIER1","TIER2","TIER3"],"paymentRef":"UTR1796242476"}
   buyer bank BANKA debited Rs 10,00,000 once (ref UTR1796242476)
   Precision Castings at BANKA  simulator credited Rs 4,00,000 (ref UTR1796242476-TIER1)
   TIER1 submitted bank confirmation as Precision Castings
   Shree Forgings at BANKB  simulator credited Rs 3,50,000 (ref UTR1796242476-TIER2)
   TIER2 submitted bank confirmation as Shree Forgings
   Raju Tooling at BANKA  simulator credited Rs 2,50,000 (ref UTR1796242476-TIER3)
   TIER3 submitted bank confirmation as Raju Tooling
   PO-1796242476-1  PAID after all bank confirmations
   PO-1796242476-2  PAID after all bank confirmations
   PO-1796242476-3  PAID after all bank confirmations

== A second release of the same chain
   refused, as it should be: the buyer releasing the same chain again
     -> chaincode response 500, duplicate: chain PO-1796242476 already has a release with payment UTR1796242476 (status RELEASED)
   nothing outstanding in this chain

Supply-chain demo complete.

== The same chain in SQL: an org inside the private collection (Bank B's database)
tables holding supplychain data:
   mychannel.supplychain
   mychannel.supplychain$$hscTerms
   mychannel.supplychain$$pscTerms
public obligations of PO-1796242476:
   PO-1796242476-1  level 1  ANCHOR -> TIER1  PAID
   PO-1796242476-2  level 2  TIER1 -> TIER2  PAID
   PO-1796242476-3  level 3  TIER2 -> TIER3  PAID

== The same chain in SQL: an org outside the collection (the Switch's database)
tables holding supplychain data:
   mychannel.supplychain
   mychannel.supplychain$$hscTerms
rows anywhere in the Switch's public supplychain table that mention an amount or invoice reference:
   0

Pillar 3 demo complete.
```

</details>

<details>
<summary><strong>Pillar 4 - Fraud recovery</strong> | <code>./demo-pillar4.sh</code> | exit code 0</summary>

```text
== The investigating authority registers the banks and the private channel it shares with each
   present    BANKA
   present    BANKB
   present    SPONSORBANK

== The fraud: two customers are tricked into paying one mule account at Bank B
   victim 1 (Bank A) pays the mule Rs 60,000        RRN-V1-1796242489
   victim 2 (Sponsor Bank) pays the mule Rs 40,000  RRN-V2-1796242489
   the mule moves Rs 30,000 on to a second account at Bank A  RRN-ON-1796242489
   the mule account also holds Rs 25,000 of the holder's own money
   mule account at Bank B         balance    Rs 95,000   held         Rs 0   usable    Rs 95,000

== Each victim's bank files a complaint; the victim's details go only to the Investigator
   CMP-1796242489-1  filed by Bank A          lost Rs 60,000   case NCRP-1796242489-01
   CMP-1796242489-2  filed by Sponsor Bank    lost Rs 40,000   case NCRP-1796242489-02

== The receiving banks record where the money went
   Bank B recorded RRN-V1-1796242489 into its own customer's account
   Bank B recorded RRN-V2-1796242489 into its own customer's account
   Bank A recorded RRN-ON-1796242489 into its own customer's account
   trace of CMP-1796242489-1:
   RRN-V1-1796242489      BANKA       -> BANKB  victim money  Rs 60,000  moved on  Rs 30,000  can be held here  Rs 30,000
     RRN-ON-1796242489      BANKB       -> BANKA  victim money  Rs 30,000  moved on       Rs 0  can be held here  Rs 30,000

== Holds that are refused
   refused, as it should be: a hold with no legal provision
     -> hold refused: no legal provision cited
   refused, as it should be: a hold with no case reference
     -> hold refused: no case reference given
   refused, as it should be: freezing all Rs 60,000 victim 1 paid in, when half has moved on
     -> hold refused: only Rs 30000.00 of the victims' money from RRN-V1-1796242489 is still in that account, not Rs 60000.00
   refused, as it should be: a hold at Bank B endorsed by Bank A's peer instead of Bank B's
     -> a hold at BANKB must be endorsed by InvestigatorOrgMSP and BankBOrgMSP; BankAOrgMSP's peer is not party to it
   refused, as it should be: a hold endorsed by the Investigator alone, without the holding bank
     -> transaction failed validation: ENDORSEMENT_POLICY_FAILURE

== Targeted holds on exactly the disputed amounts, wherever the money now sits
   HOLD-1796242489-1  Rs 30,000 at BANKB  for CMP-1796242489-1 (BNSS-106, NCRP-1796242489-01)
   HOLD-1796242489-2  Rs 40,000 at BANKB  for CMP-1796242489-2 (BNSS-106, NCRP-1796242489-02)
   HOLD-1796242489-3  Rs 30,000 at BANKA  for CMP-1796242489-1 (BNSS-106, NCRP-1796242489-01)
   mule account at Bank B         balance    Rs 95,000   held    Rs 70,000   usable    Rs 25,000
   second account at Bank A       balance    Rs 30,000   held    Rs 30,000   usable         Rs 0
   a whole-account freeze would block all Rs 95,000; the targeted holds block Rs 70,000 and leave Rs 25,000 usable

== The mule account holder spends money that is not under hold
   pays Rs 20,000 to a shop: allowed
   tries to pay Rs 10,000 more: refused by Bank B (refused: only 500000 paise of this account is usable)

== A second, independent complaint about the same money
   CMP-1796242489-3 filed via the helpline, citing RRN-V1-1796242489; flagged as overlapping: [CMP-1796242489-1]
   refused, as it should be: a second hold on the same funds under the new complaint
     -> duplicate hold refused: Rs 30000.00 of the funds from RRN-V1-1796242489 are already held under HOLD-1796242489-1, leaving Rs 0.00 to hold

== Case details stay with the Investigator and the victim's bank
   Investigator reads CMP-1796242489-1: {"phone": "98xxxxxx01", "victim": "Arun Kumar", "account": "how the call went..."}
   Bank A       reads CMP-1796242489-1: {"phone": "98xxxxxx01", "victim": "Arun Kumar", "account": "how the call went..."}
   refused, as it should be: Bank B, which holds the mule account, reading victim 1's details
     -> case details are not available to this org: GET_STATE failed: transaction ID: 82690e9d0ddc6eec23fbcc0ee866a64ae1937c8248a6745d2891522b0971472e: tx creator does not have read access permission on privatedata in chaincodeN...

== Court order: Rs 50,000 is recovered from the mule account and shared by what each victim lost
   held Rs 70,000, recovered Rs 50,000, Rs 20,000 released back to the account holder
   complaint              victim bank          lost    held here        share
   CMP-1796242489-1       BANKA           Rs 60,000    Rs 30,000    Rs 30,000
   CMP-1796242489-2       SPONSORBANK     Rs 40,000    Rs 40,000    Rs 20,000
   BANKA credited its customer Rs 30,000 and confirmed it on the ledger
   SPONSORBANK credited its customer Rs 20,000 and confirmed it on the ledger

== A second order recovers what moved on to Bank A
   Rs 30,000 recovered from the second account and repaid to victim 1

== Where everyone ends up
   CMP-1796242489-1  lost Rs 60,000, recovered Rs 60,000, still held Rs 0
   CMP-1796242489-2  lost Rs 40,000, recovered Rs 20,000, still held Rs 0
   ORD-1796242489-1  COMPLETE
   ORD-1796242489-2  COMPLETE
   victim 1 at Bank A             balance  Rs 1,00,000   held         Rs 0   usable  Rs 1,00,000
   victim 2 at Sponsor Bank       balance    Rs 80,000   held         Rs 0   usable    Rs 80,000
   mule account at Bank B         balance    Rs 25,000   held         Rs 0   usable    Rs 25,000

RUN=1796242489
Fraud-recovery demo complete.

== The holds in SQL, in Bank B's own database
   HOLD-1796242489-1  CMP-1796242489-1  Rs 30000.00  BNSS-106  DISBURSED
   HOLD-1796242489-2  CMP-1796242489-2  Rs 40000.00  BNSS-106  DISBURSED
   HOLD-1796242489-3  CMP-1796242489-1  Rs 30000.00  BNSS-106  DISBURSED

== What Bank B's database holds of the victims' case details
tables:
   mychannel.fraudhold
   mychannel.fraudhold$$hcaseBankA
   mychannel.fraudhold$$hcaseSponsorBank
rows in Bank B's fraudhold tables that mention either victim's name:
   0

Pillar 4 demo complete.
```

</details>

---

## 05 · Post-fix Pillar 2 verification

The final rerun exited **0** and verified that a duplicate RRN sent through the other switch is returned as `DUPLICATE` before another debit or settlement record. The float returned to Rs 5,000,000.00. The settlement file matched all 607 rows with zero amount/bank differences; 102 additional confirmed ledger records were absent from the file after earlier interrupted verification runs, so the historical ledger reconciliation remains incomplete.

<details>
<summary><strong>Final post-fix Pillar 2 console output</strong> | <code>./demo-pillar2.sh</code> | exit code 0</summary>

```text
== One-time setup: banks, merchants, the deadline rule and the float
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

== Starting bank systems, operator hop, two switches, bank adapter, aggregator service and watcher
float at start: Rs 5000000.00

== 1. A customer pays Raju Electronics Rs 1,000 (RRN M179624308501)
{"rrn":"M179624308501","outcome":"SUCCESS","debited":true,"totalMs":75}
payout on the ledger: gross Rs 1000  = merchant Rs 976.4 + aggregator fee Rs 20 + GST Rs 3.6   (float lane 2)
ledger timestamps: debited 1796243085, escrow credit confirmed 1796243086, merchant paid out 1796243087  -> status PAID_OUT
sponsor bank's own record: {"debited":false,"credited":true,"reversed":false,"returned":false,"supplierDebited":false,"supplierCredited":false,"paidOut":true,"paidOutAmount":97640,"amount":100000}
from the escrow credit landing to the merchant being paid: 2676 ms
float now: Rs 4999023.60 (down by the merchant amount only)

== 2. A payout is refused until the sponsor bank has confirmed the escrow credit
{"rrn":"S179624308501","outcome":"PENDING","reason":"PAYEE_BANK_NO_CONFIRMATION","debited":true}
on the ledger: status DEBITED, debited at 1796243088, deadline 1796243148 (60s later)
the aggregator asks for a payout anyway:
   refused: payment S179624308501 is DEBITED; a payout needs the escrow credit to be confirmed first
the watcher's request to reverse it now, well before the deadline:
   refused: too early: the reversal window for S179624308501 opens in 41s (deadline in 56s)

== 3. The same RRN arrives again
at the same switch:
{"rrn":"M179624308501","outcome":"DUPLICATE","reason":"RRN_ALREADY_PROCESSED","debited":false}
at a different switch, which has never seen it:
{"rrn":"M179624308501","outcome":"DUPLICATE","reason":"RRN_ALREADY_APPLIED_BY_BANK","debited":false}
   the payer bank recognized the RRN; no second debit or settlement record was created
a second payout request for it:
   refused: duplicate: payment M179624308501 was already paid out at 1796243087
still one payment, status PAID_OUT, paid out once at 1796243087

== 4. 100 merchant payments at the same instant
   sent 100 payments at once (RRN prefix B1796243085), all answered in 319ms
   totals: SUCCESS=100
   all 100 recorded, confirmed and paid out 8.4s after the last switch response
   aggregator: 101 payouts committed, 0 refused, 608 duplicates, 40 resubmitted after a float-lane conflict
   escrow credit to merchant paid: median 5906 ms, 95th percentile 7604 ms, slowest 8230 ms
   ledger, by SQL: 100 payouts for 100 distinct RRNs, Rs 9813.98 paid to merchants
   float fell by Rs 9813.98; the 100 payouts total Rs 9813.98

== 5. The stuck payment S179624308501 reaches its reversal window (60s deadline, opens 15s before)
watcher is tracking: {"unconfirmed":1,"rule":{"tatSeconds":60,"reverseMarginSeconds":15}}
reversed on the ledger 46s after the debit, 14s before the deadline; within deadline: true; compensation owed: Rs 0; float advanced: false; requested by NPCIOrgMSP
payer bank's own record: {"debited":true,"credited":false,"reversed":true,"returned":false,"supplierDebited":false,"supplierCredited":false,"paidOut":false,"amount":250000}
a payout for it is impossible: payment S179624308501 is REVERSED; a payout needs the escrow credit to be confirmed first
float unchanged by the reversal: Rs 4989209.62

== 6. The aggregator's settlement cycle releases escrow and repays the float
cycle CYCLE-1796243085-1: 100 payouts, Rs 10691.92 back to the float, aggregator keeps fee Rs 218.51 + GST Rs 39.24
cycle CYCLE-1796243085-2: 1 payouts, Rs 98.46 back to the float, aggregator keeps fee Rs 2.01 + GST Rs 0.36
float after the cycle: Rs 5000000.00
float is back to where it started: the advance was a short-term funding cost, not a loss

== 7. Reconciliation against the operator's settlement file, in SQL

Ledger payments by status
   status   | payments |  rupees
------------+----------+----------
 REIMBURSED |      709 | 79353.50
 REVERSED   |        8 | 20000.00


Settlement file against the ledger
 lines_in_file | matched | amount_or_bank_differs | in_file_not_on_ledger | confirmed_on_ledger_not_in_file | in_file_but_unconfirmed_on_ledger
---------------+---------+------------------------+-----------------------+---------------------------------+-----------------------------------
           607 |     607 |                      0 |                     0 |                             102 |                                 0


Never credited, so correctly absent from the file
      rrn      |  status  | rupees
---------------+----------+---------
 S179624111601 | REVERSED | 2500.00
 S179624118101 | REVERSED | 2500.00
 S179624142801 | REVERSED | 2500.00
 S179624150301 | REVERSED | 2500.00
 S179624241601 | REVERSED | 2500.00
 S179624292301 | REVERSED | 2500.00
 S179624301401 | REVERSED | 2500.00
 S179624308501 | REVERSED | 2500.00


Merchant payouts and what the aggregator earned
 payouts | gross_rupees | paid_to_merchants | aggregator_fee | gst_on_fee
---------+--------------+-------------------+----------------+------------
     709 |     79353.50 |          77485.46 |        1583.64 |     284.40


== Summary
switch-1: {"outcomes":{"DUPLICATE":1,"PENDING":1,"SUCCESS":101},"settlement":{"duplicatesRefusedByLedger":0,"failed":0,"recorded":102,"waiting":0}}
banks:    [{"bank":"BANKA","mode":"healthy","requests":104,"debits":102,"credits":0,"reversed":1,"payouts":0},{"bank":"BANKB","mode":"healthy","requests":0,"debits":0,"credits":0,"reversed":0,"payouts":0},{"bank":"SPONSORBANK","mode":"healthy","requests":203,"debits":0,"credits":101,"reversed":0,"payouts":101}]

Pillar 2 demo complete.
```

</details>
