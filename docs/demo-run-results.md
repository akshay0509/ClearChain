# ClearChain Demo Results

The four scripted scenarios were run against the eight-organization Drunix network on 2026-12-04. All four scripts exited successfully. Bank/payment effects are simulated; no real payment rails or customer funds are involved.

**Pillar 4 deployment note:** before its run, the active channel's `fraudhold` chaincode was upgraded from commit `06342b3` to version `1.1`, sequence `2` (package ID `fraudhold_1.1:bebb34df0c6aa14ec776b17f7de19502154c6a245b73d6fc41e488dcddfa7aad`). All eight organizations approved the definition. Its endorsement policy and private-collection configuration were unchanged.

For the participants, payment terms, and status meanings, see the [Demo Scenarios Explained](demo-scenarios-explained.md) guide. Exact terminal transcripts are saved in [`out/demo1.md`](../out/demo1.md), [`out/demo2.md`](../out/demo2.md), [`out/demo3.md`](../out/demo3.md), and [`out/demo4.md`](../out/demo4.md).

In Demos 1-3, payment endpoints record per-payment status flags; they do not change customer account balances. Merchant payouts and float funding/reimbursement are recorded in the settlement ledger and simulator journal, not as cash movements. Demo 4 uses separate mock-account endpoints that do change local simulated balances. None of these are real bank funds.

| Pillar | Verified outcome |
|---|---|
| Health-aware routing | Joint Switch/NPCI health evidence, committed degraded status, pre-debit declines, recovery through probing, and run-scoped payment reconciliation. The optional dashboard failover check was skipped because the dashboard was not running. |
| Merchant settlement | Confirmed-credit payout allocation, cross-switch duplicate RRN rejection, 100 concurrent payments, deadline reversal, settlement-cycle float repayment, and a 101-row file-to-ledger reconciliation with no mismatches. |
| Supplier payments | One committed release split, matching simulator debit and supplier credits, private commercial terms, and `PAID` status after all credit confirmations. |
| Fraud recovery | Traceable transfers, targeted holds, pro-rata recovery, unrecovered funds retained under hold, and private case details. |

## 1. Health-aware routing

The load generator sent 2,600 payments at 20 per second for 130 seconds. Bank B's degraded flag was committed and observed by both switches 6.9 seconds after the simulator was set to degraded.

| Load-generator result | Count |
|---|---:|
| Successful | 1,580 |
| Declined: degraded | 667 |
| Declined: recovering | 304 |
| Pending: payee bank no confirmation | 43 |
| Pending: payee outcome unknown | 6 |

The 49 `PENDING` responses mean the payee credit was not confirmed when the response was returned. Bank A's simulator ultimately recorded 49 reversals; Bank B recorded 1,580 credits. The script's final run-prefix drain confirmed that no payment remained pending. Separate checks through both switches declined before debit after the degraded flag reached their caches.

The cache timestamps reported a `-8 ms` lag: the cache update timestamp preceded the proposer's response timestamp. This measurement does not establish a positive replication lag. The flag did reach both switches, which recovered through `PROBING` to `HEALTHY`. Bank simulators record payment statuses rather than changing customer balances. The dashboard was not running, so automatic switch failover was not tested.

## 2. Merchant settlement

A Rs 1,000 payment produced a ledger payout allocation of Rs 976.40 to the merchant, Rs 20.00 in aggregator fees, and Rs 3.60 GST. The Sponsor Bank simulator recorded the payout. Duplicate attempts at the same and a different switch did not cause a second debit or payout.

The 100-payment burst returned 100 successes. All 100 payouts completed 8.5 seconds after the last switch response; the burst responses arrived within 286 ms. The settlement service reported 51 retries after float-lane conflicts. Credit-to-payout latency was 5,588 ms median, 7,506 ms p95, and 8,262 ms maximum.

A deliberately unconfirmed Rs 2,500 payment was reversed 46 seconds after debit, 14 seconds before its 60-second deadline. It was absent from the settlement file, as it had never been credited. The 101 credited payouts totaled Rs 11,050.50 gross, including Rs 10,790.38 paid to merchants, Rs 220.52 in fees, and Rs 39.60 GST. The settlement cycle restored the modeled float to Rs 50,00,000.00.

Run-scoped SQL reconciliation matched all **101 of 101** settlement-file rows. There were no amount/bank mismatches, missing ledger rows, confirmed ledger rows missing from the file, or unconfirmed file entries.

## 3. Multi-tier supplier payments

For chain `PO-1796325974`, the buyer released Rs 10,00,000 in one committed transaction (block 334):

| Tier | Received from upstream | Registered downstream | Credited |
|---|---:|---:|---:|
| Tier 1 | Rs 10,00,000 | Rs 6,00,000 | Rs 4,00,000 |
| Tier 2 | Rs 6,00,000 | Rs 2,50,000 | Rs 3,50,000 |
| Tier 3 | Rs 2,50,000 | — | Rs 2,50,000 |

The buyer bank's simulator recorded one debit, and the supplier banks recorded three credits. After each supplier confirmed its credit, all three obligations became `PAID`; a second release was rejected. The Switch could read the public obligations but not private amounts or invoice references. Its public-table query found zero rows containing either.

For the goods-acceptance date used in the demo, the micro supplier's obligation showed 3 days left and became 1 day overdue in the four-day forecast. The small supplier showed 18 days left, then 14; the medium supplier was `NOT_COVERED` by this configured 43B(h) rule. These are prototype rule outputs, not legal or tax advice.

## 4. Targeted fraud recovery

Run `1796326418` traced two victims' Rs 60,000 and Rs 40,000 payments into a mule account, then traced Rs 30,000 onward to Bank A. The first order recovered Rs 50,000 proportionally: Rs 30,000 for victim 1 and Rs 20,000 for victim 2. **The remaining Rs 20,000 stayed held** at Bank B. A second order recovered the Rs 30,000 at Bank A.

At the end, victim 1 had recovered Rs 60,000 of Rs 60,000; victim 2 had recovered Rs 20,000 of Rs 40,000, with Rs 20,000 still held. The mule account had Rs 25,000 remaining, of which Rs 20,000 was held and Rs 5,000 usable. Bank B's SQL showed the remaining hold as `ACTIVE`; the two fully recovered holds were `DISBURSED` at Rs 0.00. Its fraud-hold tables contained zero rows mentioning either victim's name.

## Simulation boundary

These scenarios demonstrate scripted business rules, endorsements, committed ledger state, simulator records, and service coordination. They do not connect to live payment rails, freeze real accounts, transfer customer funds, or establish legal applicability or regulatory compliance.

For the implementation details behind these outcomes, see the [Technical Explanation](technical-explanation.md).
