# ClearChain — Live Demo Results & Technical Walkthrough

- **Run date:** 3 December 2026
- **Environment:** Ubuntu on WSL2; persistent eight-organization Drunix network
- **Submission commit:** [`d638f8d`](https://github.com/akshay0509/ClearChain/commit/d638f8d)
- **Scope:** Four pillar demo scripts; unit-test output intentionally excluded.

> **Result:** All four pillar demos completed successfully on their final runs. Pillar 2's latest file-to-ledger comparison matched every row in the generated settlement file, but the persistent ledger contained 304 additional confirmed records not represented in that file. This is a reconciliation caveat, not a fully reconciled history.

### Run provenance

The WSL checkout used for the reruns was **not a clean checkout** of the submission commit: its `HEAD` was `3ece057` and its worktree contained pre-existing local changes. Pillars 1, 3 and 4 ran from that checkout. The final Pillar 2 run used the updated Pillar 2 script and `switch`/`banksim` binaries rebuilt from the submitted `d638f8d` source; the original WSL binaries were restored afterward. Treat this as demo evidence from the stated local environment, not as a clean-room reproduction of all four demos from the submission commit.

## At a glance

| Demo | Final result | Evidence from the run |
|---|---|---|
| **1 · Health-aware routing** | **Passed** | 2,600 payments over 130 seconds; both switches declined explicit degraded-bank requests before debit; Bank B recovered through `PROBING`. |
| **2 · Merchant settlement** | **Passed** | Cross-switch duplicate rejected; 100-payment burst completed; unconfirmed payment reversed within its deadline; float returned to Rs 50 lakh. |
| **3 · Supplier payments** | **Passed** | One anchor payment released across three registered obligations; all three became `PAID` after bank confirmations. |
| **4 · Fraud recovery** | **Passed** | Targeted holds left Rs 25,000 usable; Rs 50,000 recovered pro rata, followed by Rs 30,000 recovered from a second account; both orders completed. |

These are demonstrations using simulated banks and a local Drunix network—not live UPI payments, production bank accounts, or a production service.

## 1. What the demos showed

### Pillar 1 — Health-aware, fail-fast routing

The load generator sent **2,600 payments at 20 payments per second for 130 seconds** while Bank B's simulated behavior was degraded and then restored.

- Switch 1 and Switch 2 each received an explicit test payment to Bank B after its committed flag became `DEGRADED`.
- Both returned `DECLINED` with `PAYEE_BANK_DEGRADED` and `debited:false`. Bank A's simulator confirmed there was no debit for either request.
- After Bank B was restored, the health state progressed through `PROBING` and returned to `HEALTHY`.
- After the health-flag commit, each switch reported **0 ms cache lag** at the displayed precision.
- Routing decision latency during this run: **4.313 µs p50**, **17.142 µs p99**, **158.706 µs maximum**.

The traffic summary also included **41 `PENDING:PAYEE_BANK_NO_CONFIRMATION`** responses. Pillar 1 runs switches with settlement recording disabled; those ambiguous cases are not evidence of the fail-fast path and were not reversed by this demo. The deadline-watcher/reversal path is demonstrated separately in Pillar 2.

**Not exercised in this run:** dashboard-driven automatic switch failover. The dashboard was not running, so the script reported that this optional check was unavailable.

### Pillar 2 — Merchant settlement

The demo exercised a confirmed-escrow payout, duplicate handling, burst settlement, an unconfirmed payment, float reimbursement, and SQL reconciliation.

- A **Rs 1,000** merchant payment produced a **Rs 976.40** payout: Rs 20.00 aggregator fee and Rs 3.60 GST. The observed escrow-confirmation-to-payout time was **2,676 ms**.
- Replaying the same RRN at the original switch returned `DUPLICATE`. Replaying it at the other switch also returned `DUPLICATE`, reason `RRN_ALREADY_APPLIED_BY_BANK`, with `debited:false`.
- **100 concurrent payments** all returned `SUCCESS`; responses completed in **392 ms**. All 100 distinct payouts were recorded, confirmed and paid out within **8.1 seconds** of the last switch response. Their merchant total was **Rs 9,813.98**.
- Escrow-credit-to-payout latency for the burst: **5,854 ms median**, **7,621 ms p95**, **8,279 ms maximum**.
- An unconfirmed Rs 2,500 payment was reversed **46 seconds after debit**, **14 seconds before** its configured 60-second deadline. It had not received a float advance.
- The settlement cycle restored the float to **Rs 50,00,000.00**.

**Latest reconciliation output:**

| Comparison | Rows |
|---|---:|
| Generated settlement-file rows | 608 |
| File rows matched to ledger | 608 |
| File rows with amount/bank mismatch | 0 |
| File rows missing from ledger | 0 |
| Confirmed ledger rows absent from this file | **304** |
| Unconfirmed ledger rows present in file | 0 |

The first 608 rows all matched, but the additional 304 confirmed ledger rows mean the persistent ledger's complete history is **not fully reconciled** to this run's generated file.

### Pillar 3 — Multi-tier supplier payments

Run `PO-1796243953` released a buyer payment of **Rs 10,00,000** across three pre-registered obligations:

| Tier | Amount owed from above | Passed downstream | Credited to tier |
|---|---:|---:|---:|
| Tier 1 | Rs 10,00,000 | Rs 6,00,000 | Rs 4,00,000 |
| Tier 2 | Rs 6,00,000 | Rs 2,50,000 | Rs 3,50,000 |
| Tier 3 | Rs 2,50,000 | Rs 0 | Rs 2,50,000 |

The ledger committed the release instructions together. The simulator then recorded the buyer debit and supplier credits. Each supplier confirmed its credit; only then did all three obligations become `PAID`. A second release of the same chain was refused as a duplicate. The Switch's public SQL view found **zero** supply-chain rows containing amounts or invoice references.

This run demonstrates a three-tier example; the contract does not impose a three-tier product limit. The current demo identities and endorsement/private-collection setup determine which organizations can participate in this local scenario.

### Pillar 4 — Targeted fraud recovery

Run `1796243969` traced two victims' funds through a mule account and a second account.

- Holds restricted **Rs 70,000** of disputed funds while leaving **Rs 25,000** usable in the mule account.
- A Rs 20,000 spend from the usable balance succeeded; a further Rs 10,000 was refused.
- The first order recovered **Rs 50,000** proportionally: Rs 30,000 for one victim and Rs 20,000 for the other.
- A second order recovered the **Rs 30,000** transferred onward. Both recovery orders reached `COMPLETE`.
- Bank B's fraud-hold tables contained **zero rows with either victim's name**.

These holds are represented by the contract and the bank simulator; they are not liens on real customer accounts.

## 2. How Drunix carries a transaction

ClearChain uses a shared `mychannel` ledger on an eight-organization Drunix network. Each organization has its own Lite Peer, Committing Peer, Validation Service, YugabyteDB state database and KeyDB. A Raft ordering service sequences submitted transactions into blocks. Chaincode is written in Go and deployed only to the organizations that need to endorse or read it.

<!-- mermaid-checked: every participant uses `participant Id as "Label"`, no \n in aliases/messages/notes, every alt/opt/loop closed by end, no `:` inside any alias -->
```mermaid
sequenceDiagram
    participant App as "ClearChain Service"
    participant Lite as "Lite Peer"
    participant CC as "Go Chaincode"
    participant Orderer as "Raft Orderer"
    participant VS as "Validation Service"
    participant Commit as "Committing Peer"
    participant DB as "YugabyteDB State"
    participant Listener as "Event Listener"

    App->>Lite: Propose transaction
    Lite->>CC: Simulate contract call
    CC-->>Lite: Read and write set
    Lite-->>App: Endorsement response
    App->>Orderer: Submit endorsed transaction
    Orderer->>Commit: Deliver ordered block
    Commit->>VS: Validate endorsement and read versions
    VS-->>Commit: Mark transaction valid or invalid
    Commit->>DB: Apply valid state changes
    Commit-->>Listener: Publish commit event
    Listener-->>App: Notify committed change
```

### Endorsement is not the same as commit

1. **Proposal and simulation:** A service asks endorsing Lite Peers to execute a chaincode function against their current state. Chaincode checks the caller and business rules and returns a proposed read/write set. This execution does **not** yet change committed ledger state.
2. **Endorsement:** Required peers sign the proposal result. The endorsement policy determines which organizations must sign; the chaincode also checks the caller's organization or registered party identity.
3. **Ordering:** The client submits the endorsed transaction. The Raft orderer establishes transaction order and packages transactions into blocks. It orders transactions; it does not decide the business outcome by executing ClearChain chaincode.
4. **Validation:** Drunix's validation path checks the required endorsements and whether the state read during simulation is still current. MVCC detects conflicting writes, such as two transactions based on the same earlier balance/state.
5. **Commit:** Committing Peers record the block. Valid transactions update the organization's YugabyteDB-backed world state; invalid transactions do not apply their proposed writes. A successful proposal response alone is not proof of commit.
6. **Events and views:** Commit events drive listeners such as switch flag caches and payout workers. Dashboard ledger views query the selected organization's database. A visible transaction ID/committed state is commit evidence; the dashboard does not present a proposal-by-proposal endorsement trace.

### Contract policies and privacy boundaries

| Contract | Deployed endorsement policy | Private data boundary |
|---|---|---|
| `healthflag` | Switch **and** NPCI | Raw diagnostic observations are sent as transient input and stored in a collection shared by Switch and NPCI; the routing flag is shared. |
| `settlement` | Aggregator **and** Sponsor Bank | Account references are hashed before they are written; settlement records are queryable by participating organizations. |
| `supplychain` | Buyer **and** Bank A **and** Bank B | Amounts and invoice references are sent as transient input and stored in the supply-chain private collection. |
| `fraudhold` | Investigator **and** an eligible bank | Case details are sent as transient input and stored in the collection for the relevant bank and Investigator. |

Transient input is passed to the endorsing peers for the current transaction rather than placed in the ordinary public transaction arguments. Chaincode writes sensitive values to the configured Private Data Collection; access depends on collection membership and the deployed collection configuration. Public state contains only the data needed for shared workflow/status where designed.

## 3. What each pillar does technically

### Health observations to a routing decision

1. Switch and network-operator services measure transaction outcomes and latency independently.
2. Each submits a private observation. `SubmitObservation` accepts only Switch/NPCI callers, validates the measurement fields, and writes the observation to the private collection.
3. The Switch proposes a flag transition. For a `DEGRADED` or `HEALTHY` decision, chaincode requires fresh observations from both Switch and NPCI and checks configured sample/threshold rules. The policy also requires both organizations to endorse the transaction.
4. The flag becomes authoritative only after validation and commit. A commit event updates each switch's local in-memory cache asynchronously.
5. A payment uses that cache rather than querying the ledger on the latency-sensitive path. The payee bank is fixed: if degraded, the switch declines before asking the payer bank to debit, or follows the configured hold-and-retry mode to that same bank. It does not reroute to another bank.
6. Recovery moves through a cool-down and `PROBING`; successful probe traffic from both observers is required before return to `HEALTHY`.

### Payment, confirmation, payout and reversal

1. The switch validates the request and merchant, checks its local RRN cache and the payee-bank health flag.
2. If admitted, the switch requests a payer debit through the operator hop. Only after a successful debit does it request the payee/escrow credit.
3. A confirmed credit leads to a settlement record. A timeout after debit is recorded as pending; it is not treated as a successful merchant payout.
4. The switch sends settlement records to an asynchronous in-memory worker. The worker submits `RecordPayment` keyed by RRN and retries temporary ledger errors. The chaincode rejects an RRN already in the ledger and stores only hashes of account references. **The service queue is in memory, not a durable queue across a process restart.**
5. The Sponsor Bank confirms the escrow credit on ledger. The Aggregator then requests `PayoutMerchant`. Chaincode checks the payment is confirmed, verifies merchant setup and available float, calculates fee/GST/net, updates the float allocation and payment/payout records in one transaction.
6. A bank-adapter worker observes the committed payout and instructs the sponsor-bank simulator to pay the merchant. A later settlement cycle reimburses the float from escrow.
7. For an eligible debit with no confirmed credit, the off-chain watcher requests reversal near the deadline. The chaincode—not the watcher's local clock—checks the recorded on-ledger timestamps and reversal window before committing the reversal. No float was advanced for the reversed payment.

### Why the cross-switch duplicate fix matters

Each switch has its own in-memory `seen` map, so that map cannot protect a request replayed through another switch. The second switch must rely on the bank simulator's idempotent response before it reports a debit as new. Previously, the simulator returned `"idempotent":"true"` (a JSON string) while the switch decoded a boolean. The switch missed the duplicate signal and responded `SUCCESS`, even though the ledger later refused a duplicate RRN record.

The submitted fix makes the simulator return a JSON boolean and lets the switch accept both the boolean and the legacy string. The final Pillar 2 rerun confirmed that the other switch returned `DUPLICATE`, reason `RRN_ALREADY_APPLIED_BY_BANK`, `debited:false`, with no second settlement record.

### Supply-chain obligations and release

Each action is signed through a registered participant identity. A supplier registers only its own downstream obligation; chaincode checks that the supplier has an approved upstream obligation and that total downstream commitments do not exceed what it is owed. Commercial terms are transient input stored privately. The tier above the debtor must approve the obligation.

The buyer's release creates the ledger split atomically, but does not itself prove a bank transfer. The simulator performs the buyer debit and supplier credits; participants submit credit confirmations. Obligations become `PAID` only after the required confirmations. This separates ledger instructions from simulated bank-side effects.

### Fraud trace, hold and recovery

The demo submits complaints and transfer references, traces eligible funds, and requests a hold with a legal provision and case reference. Chaincode validates the caller, affected bank, available traced amount and duplicate/overlap conditions; the configured policy requires Investigator and an eligible bank endorsement. Private case fields are sent transiently and stored in the appropriate collection.

After commit, the simulator applies a targeted lien so the demo can show held versus usable balance. A recovery order allocates recovery to victims in proportion to their eligible losses; bank-side credits are then confirmed back to the ledger. The simulator's account journal makes the effect visible, but does not connect to real accounts.

## 4. Issues resolved during implementation and demo verification

| Issue | Resolution / observed effect |
|---|---|
| Cross-switch replay could be reported as a fresh success because `idempotent` was encoded as a string but decoded as a boolean. | Simulator now emits a JSON boolean; the switch also accepts the legacy string. Final cross-switch replay returned `DUPLICATE` without another debit. |
| Bank simulator treated gross escrow credit and smaller net merchant payout as conflicting amounts. | Payout amount is recorded separately from the original credit amount; mismatched duplicate payouts remain rejectable. |
| Replayed reversal events could be processed after a simulator restart without a matching local debit. | Simulator checks for the corresponding debit before applying a refund; stale replay is skipped when there is no debit to reverse. |
| A supplier credit to an account at the buyer's own bank was rejected. | Same-bank supplier credit is permitted while retaining bank and batch checks. |
| Fraud demo attempted to spend from a shop account that had not been created. | Demo setup opens the account before spend/hold assertions. |
| First Pillar 2 rerun used stale WSL `switch`/`banksim` binaries and failed the new duplicate assertion. | Rebuilt those two binaries from the submitted source and reran the updated Pillar 2 script; cross-switch duplicate assertion passed. Original WSL binaries were restored after the run. |
| A subsequent Pillar 2 attempt began with the float below Rs 50 lakh after an earlier interrupted attempt. | The settlement cycle restored the float; the final successful run started and ended at Rs 50 lakh. |

The route-registration issue in the dashboard was fixed earlier, but the dashboard and browser-based flows were **not** exercised in this four-demo rerun.

## 5. Boundaries to state in a submission

- **Persistent ledger reconciliation:** the final run matched all 608 rows in its generated file, but 304 confirmed rows remained outside that file. Do not describe the complete persistent ledger history as fully reconciled.
- **Pillar 1 traffic:** the load summary counted 41 pending/no-confirmation outcomes. Pillar 1 has settlement recording disabled; Pillar 2 separately demonstrates the watcher reversal path.
- **Dashboard:** no dashboard failover path, browser flow or dashboard smoke test was part of this rerun.
- **Simulation:** bank debits, credits, account liens, payouts and customer activity are simulator records, not transactions on live payment rails.
- **Security boundary:** organization selection in the dashboard is a data perspective, not user authentication. The local demo uses generated organization certificates; do not present it as production role-based access.
- **Scale claim:** the 100-request burst is a concurrency demonstration. It is not a benchmark proving throughput growth from adding Lite Peers or Validation Services.
- **Durability:** the switch's settlement-record retry queue is in memory; it is not a durable message queue across process failure.

## 6. Reproduction commands

With the network running, contracts deployed and services built, run from `services`:

```bash
./demo-pillar1.sh
./demo-pillar2.sh
./demo-pillar3.sh
./demo-pillar4.sh
```

Pillar 1's optional automatic switch-failover section requires the dashboard to be running. Pillar 2 uses Docker to query the YugabyteDB container for burst and reconciliation evidence.
