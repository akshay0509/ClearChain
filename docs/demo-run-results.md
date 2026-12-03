<div align="center">

# CLEARCHAIN
## LIVE DEMO RESULTS

**Four scenarios · Shared ledger · Simulated bank systems**

</div>

> **Overall:** All four demo scripts completed successfully on a freshly reset network. The results below are from the final clean pass.

| HEALTH-AWARE ROUTING | MERCHANT SETTLEMENT | SUPPLIER PAYMENTS | FRAUD RECOVERY |
|:---:|:---:|:---:|:---:|
| **2,600 payments** | **100-payment burst** | **3 obligations paid** | **Rs 70,000 targeted hold** |
| Decline before debit | Cross-switch duplicate rejected | One committed release | Rs 25,000 remained usable |

## 01 · Health-aware routing

**Scenario:** Send live traffic to Bank B, degrade its simulated core, observe and commit a shared health flag, then recover the bank through probing.

- The load generator sent **2,600 payments at 20 per second over 2 minutes 10 seconds**.
- The degraded flag was committed and observed by the switches **6.5 seconds** after degradation began. Both switch caches reported **0 ms lag** after commit, at the displayed precision.
- An explicit payment to Bank B through each switch returned `DECLINED / PAYEE_BANK_DEGRADED / debited:false`; neither request debited Bank A.
- After Bank B was restored, the health state moved through `PROBING` to `HEALTHY`.
- With the dashboard running, the demo stopped switch-1 and verified automatic selection of switch-2: the payment succeeded, was debited once, and still went to Bank B.
- Switch routing-decision latency: **4.459 µs p50**, **18.181 µs p99**, **68.797 µs maximum** over 2,601 samples.

| Load outcome | Count |
|---|---:|
| Success | 1,560 |
| Declined: degraded | 681 |
| Declined: recovering | 300 |
| Pending: payee confirmation missing | 39 |
| Failed and reversed after payee rejection | 15 |
| Payer bank did not debit | 5 |

**Interpretation:** The explicit degraded-bank checks demonstrate the fail-fast path. The load run also included 39 pending/no-confirmation outcomes. Pillar 1 runs with settlement recording disabled, so this demo does not reconcile or reverse them; the watcher/reversal path is shown in Pillar 2.

## 02 · Merchant settlement

**Scenario:** Confirm escrow credit, pay the merchant from float, reject duplicates, process a burst, reverse an unconfirmed payment, and compare the operator file with ledger state.

- A **Rs 1,000** payment produced a **Rs 976.40** merchant payout, plus Rs 20.00 aggregator fee and Rs 3.60 GST. Escrow-credit-to-payout time was **6,651 ms median**, **8,508 ms p95**, and **8,555 ms maximum**.
- Replaying its RRN at the same switch returned `DUPLICATE`. Replaying it at the other switch returned `DUPLICATE / RRN_ALREADY_APPLIED_BY_BANK / debited:false`.
- **100 concurrent payments** all returned `SUCCESS`. All 100 distinct burst payouts were recorded, confirmed and paid within **8.4 seconds** of the last switch response.
- Burst merchant payouts totalled **Rs 9,813.98**.
- The deliberately unconfirmed **Rs 2,500** payment was reversed **46 seconds after debit**, 14 seconds before its configured 60-second deadline. The float was not used for this payment.
- The settlement cycle restored the float to **Rs 50,00,000.00**.

### Reconciliation from this execution

The operator settlement file generated during this run contained **101 rows**: the first merchant payout plus the 100-payment burst.

| File-to-ledger check | Result |
|---|---:|
| Rows in this run's settlement file | 101 |
| Rows matched to ledger | 101 |
| Amount or bank differences | 0 |
| File rows missing from ledger | 0 |
| Other confirmed ledger records not in this file | 0 |
| File rows not yet confirmed on ledger | 0 |

The network ledger and this run's settlement file both started empty. All 101 rows matched the newly committed ledger state.

## 03 · Multi-tier supplier payments

**Scenario:** Register the buyer and suppliers, agree downstream obligations, release the buyer payment once, then confirm each simulated bank credit.

For chain `PO-1796286653`, the buyer released **Rs 10,00,000**:

| Tier | Owed from above | Registered downstream | Retained by tier |
|---|---:|---:|---:|
| Tier 1 | Rs 10,00,000 | Rs 6,00,000 | Rs 4,00,000 |
| Tier 2 | Rs 6,00,000 | Rs 2,50,000 | Rs 3,50,000 |
| Tier 3 | Rs 2,50,000 | — | Rs 2,50,000 |

- Unauthorized actions were refused: a supplier could not open the buyer's chain, a tier could not commit more than it was owed, and only the tier above could approve its downstream obligation.
- The buyer's release was committed as one ledger transaction. The bank simulator then recorded one buyer debit and three supplier credits.
- Each supplier submitted a credit confirmation. All three obligations became `PAID` only after those confirmations.
- A second release of the same chain was rejected as a duplicate.
- Commercial amounts and invoice references were private: the Switch could see the public obligations but found **zero** public rows containing amounts or invoice references.

## 04 · Targeted fraud recovery

**Scenario:** Trace two victims' funds through a mule account, hold only the eligible disputed funds, then distribute recovery.

- Two complaints traced **Rs 60,000** and **Rs 40,000** into the mule account. Rs 30,000 had moved onward; the mule account also contained Rs 25,000 of the account holder's own money.
- The demo refused holds without a legal provision or case reference, a hold exceeding funds still present, endorsement by the wrong bank, and an Investigator acting without the holding bank. An overlapping second complaint could not place a duplicate hold on the same funds.
- Three targeted holds covered **Rs 70,000** across Bank B and Bank A. The mule account retained **Rs 25,000 usable**: a Rs 20,000 spend succeeded and a further Rs 10,000 was refused.
- The first recovery order distributed **Rs 50,000** proportionally: Rs 30,000 to victim 1 and Rs 20,000 to victim 2. A second order recovered the Rs 30,000 moved onward.
- Both orders reached `COMPLETE`. Bank B's fraud-hold tables contained **zero rows with either victim's name**.

The final recovery was Rs 60,000 for victim 1 and Rs 20,000 for victim 2; victim 2's remaining Rs 20,000 loss was not recovered in this scenario. This is a simulator demonstration, not a real account freeze or reimbursement.

## How Drunix processes the actions

ClearChain runs four Go chaincodes on a shared Drunix channel across eight organizations. Each organization has a Lite Peer, a Committing Peer, a Validation Service, and its own YugabyteDB-backed state. A Raft ordering service sequences endorsed transactions into blocks. Contract deployment restricts endorsement and private-data access to the participating organizations.

<!-- mermaid-checked: every participant uses `participant Id as "Label"`, no \n in aliases/messages/notes, every alt/opt/loop closed by end, no `:` inside any alias -->
```mermaid
sequenceDiagram
    participant Service as "ClearChain Service"
    participant Lite as "Endorsing Lite Peers"
    participant Contract as "Go Chaincode"
    participant Orderer as "Raft Orderer"
    participant Validator as "Validation Service"
    participant Committer as "Committing Peer"
    participant State as "YugabyteDB State"
    participant Events as "Commit Event Listener"

    Service->>Lite: Propose transaction
    Lite->>Contract: Simulate and check rules
    Contract-->>Lite: Proposed read and write set
    Lite-->>Service: Signed endorsements
    Service->>Orderer: Submit endorsed transaction
    Orderer->>Committer: Deliver ordered block
    Committer->>Validator: Check policy and read versions
    Validator-->>Committer: Mark valid or invalid
    Committer->>State: Apply valid writes
    Committer-->>Events: Publish committed event
    Events-->>Service: Notify dependent service
```

### Proposal, endorsement, validation and commit

1. **Proposal:** The client sends a function and arguments to the required Lite Peers. Chaincode runs against the peers' current state and checks identity, authorization and business rules. It returns a proposed read/write set; no committed state has changed yet.
2. **Endorsement:** Each required organization signs the simulated result. The signed responses must agree. Chaincode caller checks and the deployed endorsement policy are complementary controls.
3. **Ordering:** The client submits the endorsed transaction to the Raft orderer. The orderer establishes transaction order and assembles blocks; it does not execute the business rules.
4. **Validation:** Committing Peers use Drunix's Validation Service to check required endorsements and state-version conflicts. MVCC detects conflicting updates; it is distinct from application-level duplicate detection by payment RRN.
5. **Commit:** The block is recorded. Valid transactions update the organization's world state in YugabyteDB; invalid transactions do not apply their proposed writes. An endorsement or proposal response alone is not proof of commit.
6. **Events and reads:** Commit events notify services such as switch flag caches and payout workers. Operational views read committed state from the selected organization's database. Transaction IDs and committed state are evidence of commit; the dashboard does not show a per-endorser trace.

### Endorsement and privacy map

| Contract | Required organizations | What is private |
|---|---|---|
| Health flag | Switch **and** NPCI | Raw observations are transient input stored in a Switch/NPCI collection; the shared routing flag is public to participants. |
| Settlement | Aggregator **and** Sponsor Bank | Account references are hashed before ledger storage. |
| Supply chain | Buyer **and** Bank A **and** Bank B | Amounts and invoice references are transient input stored in a private collection. |
| Fraud hold | Investigator **and** eligible holding bank | Case details are transient input stored in the affected bank's private collection. |

Transient fields are not ordinary public transaction arguments. Endorsing peers receive them for processing, and chaincode writes sensitive values to the configured Private Data Collection. Collection membership governs which organizations can read those values.

### What each contract enforces in the demo

- **Health flag:** Switch and NPCI independently submit recent observations. Chaincode checks both observations and transition rules before a switch proposes a change. Once committed, event listeners update local switch caches; routing reads the cache instead of waiting for a ledger query. The payee bank is fixed, so a degraded bank is declined before payer debit or held/retried against that same bank.
- **Settlement:** A successful payer debit is followed by a payee/escrow credit. The sponsor bank confirms the credit on ledger; only then can the aggregator request a float payout. `PayoutMerchant` validates status, merchant and float, and records the payout split atomically. The bank adapter applies the simulated payout after commit; a later cycle reimburses the float. A watcher requests reversal for an unconfirmed payment, while chaincode checks the recorded deadline before committing it.
- **Duplicate protection:** Each switch has local memory, so it cannot detect an RRN replay received by another switch. The bank simulator's idempotent debit response prevents a second debit, and the settlement contract independently rejects an RRN already recorded on ledger.
- **Supply chain:** Each supplier registers its own downstream obligation; chaincode bounds it by the supplier's approved incoming amount and requires approval from the tier above. Release commits the split once. Simulator transfers and supplier confirmations happen afterward; obligations become `PAID` only after confirmation.
- **Fraud recovery:** Chaincode validates legal basis, case reference, affected bank, eligible traced funds and duplicate/overlap holds. The endorsement policy requires the Investigator and an eligible bank. The simulator applies liens to show held versus usable balance; recovery allocations are confirmed back to the ledger.

## Resolved during this fresh execution

- **Reconciliation command and failure handling:** A clean clone exposed that the Pillar 2 script invoked `recon.sh` directly even though the file did not have its executable bit. It now invokes the script through Bash and propagates reconciliation failures. Reconciliation also exits unsuccessfully if any settlement-file row is missing, mismatched, or unconfirmed on the ledger. The successful fresh run matched all 101 rows.
- **Cross-switch duplicate response:** The simulator previously encoded `idempotent` as a JSON string while the switch expected a boolean. The switch could report a second debit as a new success. The simulator now emits a JSON boolean, while the switch accepts both the boolean and legacy string. The fresh Pillar 2 run confirmed the other switch returned `DUPLICATE` with no second debit or settlement record.
- **Run-scoped settlement file:** The operator intentionally appends confirmed credits to its CSV. The Pillar 2 demo now clears its output file before starting, so reconciliation covers only that run. The final clean run produced 101 rows and matched all 101.

## Demo boundaries

- All bank operations and account balances are simulated; no live payment rails or customer accounts are involved.
- Pillar 1 produced 39 pending/no-confirmation outcomes during load. Its settlement recorder was disabled, so those cases are not reconciled by that scenario.
- The dashboard overview was inspected in a browser, and Pillar 1 exercised automatic switch failover. Other manual dashboard work-area flows were not exhaustively replayed.
- The 100-request burst is a concurrency demonstration, not a benchmark of throughput scaling when adding peers or Validation Services.
- The switch's settlement retry queue is in memory; it is not durable across a process restart.
