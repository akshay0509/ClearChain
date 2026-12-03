# ClearChain Demo Results

The four scripted scenarios ran on an eight-organization Drunix network. All bank activity and account effects described here were simulated.

**Evidence status:** the numbers below are from the recorded run before the current fixes. Pillar 1 now settles/reconciles its own debited payments, and Pillar 4 now retains unrecovered funds under hold. Those source changes have not been verified by a fresh full-network demo run in this environment; treat the numbers below as historical.

For a step-by-step explanation of the participants, payment terms, and output statuses, see the [Demo Scenarios Explained](demo-scenarios-explained.md) guide.

In Demos 1-3, UPI and supplier-payment endpoints record per-payment status flags; they do not change customer account balances. Merchant payouts and float funding/reimbursement are recorded in the settlement ledger and simulator journal, not as cash movements. Demo 4 uses separate mock-account endpoints that do change local simulated balances. None of these are real bank funds.

| Pillar | Demonstrated outcome |
|---|---|
| Health-aware routing | Joint Switch/NPCI health evidence, committed degraded status, pre-debit declines, recovery through probing, and switch-instance failover. |
| Merchant settlement | Confirmed-credit ledger payout allocation, duplicate RRN rejection across switches, 100 concurrent payments, deadline reversal, and a 101-row file-to-ledger reconciliation with no mismatches. |
| Supplier payments | One committed release split, matching simulator debit and supplier credits, private commercial terms, and `PAID` status after all credit confirmations. |
| Fraud recovery | Traceable transfers, holds with required legal and case-reference fields, duplicate-hold rejection, proportional recovery, and a visible distinction between held and usable simulated funds. |

## 1. Health-aware routing

The demo sent 2,600 payments at 20 per second while Bank B's simulated core was degraded. The Switch and NPCI committed the shared health state; both switches then declined explicit checks before issuing a Bank A debit request. After the simulated bank was restored, the health state moved through `PROBING` to `HEALTHY`.

With the dashboard running, the demo also stopped one switch and verified selection of the other. The failover selected a switch instance; it did not change the payee bank.

Load outcomes:

| Outcome | Count |
|---|---:|
| Successful | 1,567 |
| Declined: degraded | 677 |
| Declined: recovering | 300 |
| Pending: payee confirmation missing | 43 |
| Failed and reversed after non-timeout error | 11 |
| Payer bank did not debit | 2 |

The load generator continues while Switch and NPCI collect evidence. During this detection window the old committed flag can still admit payments: in this run, 11 non-timeout payee-credit errors led the switch to record reversal statuses. The switch labels all non-timeout credit errors `PAYEE_BANK_REJECTED`; that label alone does not establish that a real bank explicitly rejected credit. A production integration must reconcile ambiguous results before reversing. Bank simulator totals show 1,621 Bank A debit records and 11 reversal records versus 1,567 Bank B credit records, leaving 43 debit records without a matching credit or reversal. The simulator records UPI payment status; these operations do not change customer account balances, and no real money moves. Pillar 1 runs with `-settlement=false` and no deadline watcher, so the 43 records remain unresolved in this run and are not paid to a merchant or sent to escrow. After the `DEGRADED` flag reached both switch caches, the separate explicit checks verified pre-debit declines. Pillar 1 demonstrates eventual health-aware routing, not protection from every payment during detection.

## 2. Merchant settlement

A Rs 1,000 payment produced a ledger-recorded payout allocation of Rs 976.40, with Rs 20.00 aggregator fee and Rs 3.60 GST. The Sponsor Bank simulator also recorded the payout flag and amount. Replaying the RRN at the same switch and at the other switch was rejected without creating a second debit or settlement record.

All 100 concurrent payments completed successfully with 100 distinct payout records. A deliberately unconfirmed Rs 2,500 payment received a ledger reversal 46 seconds after the recorded debit, 14 seconds before its configured 60-second deadline; the payer-bank simulator recorded the reversal status. No account balance changed. The modeled float was not used for that payment. The settlement cycle restored the ledger float to Rs 50,00,000.00.

The operator settlement file contained 101 rows: the first merchant payout and the 100-payment burst. SQL reconciliation matched all 101 rows with no amount or bank differences, missing file rows, or unconfirmed file entries. It also reported 83 confirmed ledger payments not in the file and a reversal from before this demo run. The reconciliation script permits such extra ledger rows, so this run verifies the file entries but does not establish that the ledger was otherwise empty.

## 3. Multi-tier supplier payments

For chain `PO-1796319020`, the buyer released Rs 10,00,000 across three supplier tiers:

| Tier | Received from upstream | Registered downstream | Retained |
|---|---:|---:|---:|
| Tier 1 | Rs 10,00,000 | Rs 6,00,000 | Rs 4,00,000 |
| Tier 2 | Rs 6,00,000 | Rs 2,50,000 | Rs 3,50,000 |
| Tier 3 | Rs 2,50,000 | — | Rs 2,50,000 |

The ledger recorded one release instruction. The bank simulator recorded the matching buyer debit and three supplier credits. Each supplier confirmed its credit; the obligations became `PAID` only after all required confirmations. A second release was rejected. The Switch's peer could read public chain state but not the private amounts or invoice references.

## 4. Targeted fraud recovery

Two complaints traced Rs 60,000 and Rs 40,000 into a mule account. Rs 30,000 had moved onward, while Rs 25,000 in the account was not part of the victims' funds.

The contract refused holds without a legal provision or case reference, holds above the eligible traced amount, endorsement by the wrong bank, and an Investigator acting without the holding bank. An overlapping complaint could not place a duplicate hold. Three targeted holds covered Rs 70,000, leaving Rs 25,000 usable in the simulated mule account.

In the recorded run, the first recovery order distributed Rs 50,000 proportionally: Rs 30,000 to the first victim and Rs 20,000 to the second. The earlier implementation released the remaining Rs 20,000 instead of keeping it held. The current source retains that amount under hold; a fresh network run is still required to verify the updated mock-account and ledger results. A second order recovers the Rs 30,000 that moved onward. The Bank B peer does not hold either victim's private name.

## Simulation boundary

These scenarios demonstrate application rules, shared ledger state, simulator records, and service coordination. They do not connect to live payment rails, freeze real accounts, or transfer customer funds.

For the implementation details behind these outcomes, see the [Technical Explanation](technical-explanation.md).
