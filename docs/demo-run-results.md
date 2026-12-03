# ClearChain Demo Results

The four scripted scenarios ran on an eight-organization Drunix network. All bank activity and account effects described here were simulated.

| Pillar | Demonstrated outcome |
|---|---|
| Health-aware routing | Joint Switch/NPCI health evidence, committed degraded status, pre-debit declines, recovery through probing, and switch-instance failover. |
| Merchant settlement | Confirmed-credit payout, duplicate RRN rejection across switches, 100 concurrent payments, deadline reversal, and a 101-row file-to-ledger reconciliation with no mismatches. |
| Supplier payments | One committed release split, matching simulator debit and supplier credits, private commercial terms, and `PAID` status after all credit confirmations. |
| Fraud recovery | Traceable transfers, legally supported targeted holds, duplicate-hold rejection, proportional recovery, and a visible distinction between held and usable simulated funds. |

## 1. Health-aware routing

The demo sent 2,600 payments at 20 per second while Bank B's simulated core was degraded. The Switch and NPCI committed the shared health state; both switches then declined explicit payments to Bank B before debiting Bank A. After the simulated bank was restored, the health state moved through `PROBING` to `HEALTHY`.

With the dashboard running, the demo also stopped one switch and verified selection of the other. The failover selected a switch instance; it did not change the payee bank.

Load outcomes:

| Outcome | Count |
|---|---:|
| Successful | 1,567 |
| Declined: degraded | 677 |
| Declined: recovering | 300 |
| Pending: payee confirmation missing | 43 |
| Failed and reversed after payee rejection | 11 |
| Payer bank did not debit | 2 |

The load generator continues while Switch and NPCI collect evidence. During this detection window the old committed flag can still admit payments: in this run, 11 payee rejections were directly reversed by the switch and 43 timed-out payments remained pending without settlement reconciliation. After the `DEGRADED` flag reached both switch caches, the separate explicit checks verified pre-debit declines. Pillar 1 demonstrates eventual health-aware routing, not protection from every payment during detection.

## 2. Merchant settlement

A Rs 1,000 payment produced a Rs 976.40 merchant payout, with Rs 20.00 aggregator fee and Rs 3.60 GST. Replaying the RRN at the same switch and at the other switch was rejected without creating a second debit or settlement record.

All 100 concurrent payments completed successfully with 100 distinct payout records. A deliberately unconfirmed Rs 2,500 payment was reversed 46 seconds after debit, 14 seconds before its configured 60-second deadline. The float was not used for that payment. The settlement cycle restored the float to Rs 50,00,000.00.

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

The first recovery order distributed Rs 50,000 proportionally: Rs 30,000 to the first victim and Rs 20,000 to the second. A second order recovered the Rs 30,000 that had moved onward. Both orders reached `COMPLETE`; the second victim's remaining Rs 20,000 loss was not recovered in this scenario. The Bank B peer did not hold either victim's private name.

## Simulation boundary

These scenarios demonstrate application rules, shared ledger state, simulator records, and service coordination. They do not connect to live payment rails, freeze real accounts, or transfer customer funds.

For the implementation details behind these outcomes, see the [Technical Explanation](technical-explanation.md).
