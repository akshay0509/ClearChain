# ClearChain and Drunix Implementation Record

**Updated:** 2026-11-27

## Purpose and current result

ClearChain is an application demonstration for coordinating payment routing, settlement, supplier obligations, and fraud recovery across a multi-organization ledger network. It combines four chaincode contracts, simulated bank services, an eight-organization Drunix network, scripted scenarios, and an operator-facing dashboard.

The work delivered to date includes the four business pillars, a browser-based operations workbench, network/deployment adjustments, tests and scenario verification, and a separate Drunix fix for a concurrent SQL table-creation race. The application is a realistic local demonstration; it is not production banking software.

## What users can demonstrate

### 1. Bank health and payment routing

- Switch and NPCI independently observe bank behavior and record their evidence.
- A switch proposes a health-flag change. The health contract requires matching recent NPCI evidence and joint Switch/NPCI endorsement.
- A committed flag is propagated to switch caches, so routing does not wait on a ledger query.
- A DEGRADED payee is rejected before the payer is debited. A payment is not redirected to a different payee bank.
- Recovery is guarded by a cool-down and a PROBING phase.
- The scenario script generates steady traffic, measures cache propagation, tests pre-debit declines, and can stop one switch to show selection of the surviving switch.

### 2. Merchant settlement

- A payment is identified by its RRN and recorded by the settlement contract.
- The sponsor bank confirms escrow credit before a merchant payout can be requested.
- The aggregator requests the payout; the contract checks the payment state, duplicate RRN, merchant terms, and available float.
- The bank adapter pays the merchant after the payout commit and later runs a cycle to return escrow funds to the float.
- The watcher requests reversal for a stuck payment; the contract independently enforces the deadline.
- The scenario demonstrates duplicate rejection across switches, a 100-payment burst, float accounting, and SQL reconciliation of the operator settlement file.

### 3. Multi-tier supplier payments

- Buyers and suppliers act with local certificates issued under their participating organizations.
- A buyer opens a chain; suppliers register downstream obligations; the upstream party approves.
- Commercial terms are sent as transient data and stored in a private collection.
- A single committed release distributes the buyer payment across approved tiers.
- Contract rules reject unauthorized actions, excess obligations, invalid approvals, and repeat releases.
- The 43B(h) view demonstrates due/overdue dates for eligible micro and small enterprises.

The contract is not limited to three tiers, but the current local demo identities and endorsement/collection setup are Buyer, Bank A, and Bank B. The dashboard's scenario creates the fixed reference chain rather than offering a general-purpose chain editor.

### 4. Fraud tracing and recovery

- Victim banks register complaints and transfer events; the contract traces how disputed money moves across accounts.
- Holds must include a legal basis and case reference, must target the relevant bank, and cannot exceed disputed funds still available.
- The Investigator and an eligible holding bank jointly endorse a hold.
- Overlapping or duplicate holds are refused. The simulator makes liened and still-usable balances visible.
- Court-ordered recovery is split pro rata among victims, with bank repayment confirmation.
- Case details are private to the affected bank and Investigator.

## Application and operational work

### Operations workbench

The dashboard was expanded from a basic status surface into an operational workbench with:

- **Overview:** live network, switch, bank, and ledger context.
- **Payments:** interactive test payment submission, route and result evidence, simulator state, ledger status, and settlement outcome.
- **Health & routing:** bank behavior controls and the observation-to-flag-to-cache lifecycle.
- **Settlement:** payment records, payouts, float usage, reversals, and reconciliation evidence.
- **Supply chain:** party registration, chain and obligation setup, approval, and release actions using local demo identities.
- **Fraud & recovery:** transfer traces, holds, account impact, case visibility, and recovery evidence.
- **Scenario lab:** launches the pillar scripts, captures their progress/output, and refreshes the operational views.

The dashboard reads committed state from the selected organization's YugabyteDB and live routing/bank state from service endpoints. Selecting an organization is a peer-data perspective, not login or authentication. The app displays Fabric transaction IDs and peer state as commit evidence; it does not claim to show proposal-by-proposal endorsements.

The browser payment form accepts rupees and sends integer paise. All bank/payment controls operate against local simulated services; there are no real bank rails.

### Service roles

The Go services divide the demonstration flow:

| Service | Responsibility |
|---|---|
| `switch` | Health-aware routing, payment submission, and settlement recording. |
| `operator` | NPCI observer/hop and settlement-file output. |
| `banksim` | Simulated bank accounts, modes, debits, credits, liens, and payouts. |
| `bankadapter` | Credit confirmations, merchant payouts, settlement cycles, and bank-side effects. |
| `aggregator` | Requests merchant payouts against eligible committed payments. |
| `watcher` | Requests deadline-based reversal for eligible unconfirmed payments. |
| `dashboard` | Operations UI and selected-peer ledger views. |
| `setup`, `ledger`, `loadgen`, `scdemo`, `fraudemo`, and `probe` | Demo setup, ledger access, traffic generation, pillar scenario drivers, and network checks. |

The Scenario lab starts and cleans up the local services used by its scripts. Do not separately start the same services while a scenario is running. The `demo-present.sh` helper starts the dashboard only.

## Network and contract work

### Network

The project network contains eight organizations on `mychannel`, with a Raft orderer. Each organization has a lite peer, committing peer, validation service, YugabyteDB, and KeyDB. The README documents the organization ports, network requirements, and Drunix-specific behavior.

Network and deployment changes recorded in ClearChain commit `13c4fea` include:

- Updates to the CA and test-network Compose configurations.
- Changes to network lifecycle/script handling, organization environment setup, and chaincode-as-a-service deployment helpers.
- Corrections to the contract deployment helper so contracts are installed on the intended organizations and use their endorsement policies and private collection configurations.
- A lower-case NPCI CA name in the CA configuration.
- A health-flag private collection configuration and updates to health contract behavior and tests.
- Dashboard and observer changes, the first-pillar demo adjustment, and documentation updates.

The orderer's data and organization-specific state must remain on their volumes for a persistent network. The network's `down` path removes volumes; use it only when intentionally discarding the ledger and generated certificates.

### Contracts and privacy boundaries

| Contract | Main responsibility | Endorsement / private-data boundary |
|---|---|---|
| `healthflag` | Bank registrations, observer evidence, thresholds, health flags, and history. | Switch AND NPCI; raw observations private to Switch and NPCI. |
| `settlement` | Payments, credit confirmation, payouts, float, reversals, and cycles. | Aggregator AND Sponsor Bank for payout actions; relevant switch/operator/aggregator/sponsor peers are deployed the contract. Account references are hashed. |
| `supplychain` | Parties, chains, obligations, approvals, releases, and deadlines. | Buyer AND Bank A AND Bank B; commercial terms private to those three organizations. |
| `fraudhold` | Complaints, transfers, traces, targeted holds, and recovery. | Investigator AND an eligible bank; case data is scoped to the Investigator and affected bank. |

The contract deployment script sets the installation organizations, endorsement policies, and private collection files for each contract. For an existing channel, private collection access depends on deploying the matching collection configuration; a UI cannot create missing peer-side private data.

## Change record

### ClearChain commit `13c4fea`

The latest ClearChain commit is titled **Complete ClearChain operations workbench**. It changes 20 files, including:

- `services/cmd/dashboard/main.go`, its web UI, and dashboard tests: operational dashboard behavior, API actions, live-state composition, scenario progress, and form handling.
- `services/internal/observer/observer.go`: observer behavior used by the bank-health workflow.
- `chaincode/healthflag/contract.go`, its tests, and `collections_config.json`: health decision behavior, test coverage, and private observation scope.
- `chaincode/supplychain/contract_test.go`: additional supply-chain contract coverage.
- `services/demo-pillar1.sh` and `services/demo-present.sh`: health/failover demo behavior and dashboard startup helper.
- Network Compose files and scripts, contract deployment tooling, README, and ignore configuration.

Earlier ClearChain commits in the current repository history established the eight-organization network and implemented the four pillars and their demo drivers. The current README contains the setup steps, pillar rules, reference results, and remaining gaps.

### Drunix commit `848deae`

The Drunix change is separate from the ClearChain repository:

- In `core/ledger/kvledger/txmgmt/statedb/statesqldb/dynamic_tables.go`, when dynamic table creation returns an error, the code checks the database catalog. It treats the race as resolved only when the expected table is confirmed to exist; otherwise it returns the original error.
- `dynamic_tables_test.go` adds an integration test that races 12 table-cache creators against a temporary SQL schema.

This addresses `SQLSTATE 42710` when concurrent peers attempt to create the same chaincode state table. It does not suppress arbitrary migration errors.

## Verification completed

| Area | Verification and result |
|---|---|
| Browser payment | A Playwright payment of Rs 1 from BANKA to SPONSORBANK succeeded. The payer was debited, the payee credited, and the ledger UI showed `DEBITED` with a Fabric transaction ID. |
| Dashboard forms | Six HTML input patterns were corrected after Chromium reported invalid RegExp `v`-mode syntax. Valid input examples were accepted and the pattern-related console errors were absent. |
| Pillar 4 | The fraud-recovery scenario completed as run `1795791955`, including targeted holds, rejected invalid/duplicate holds, recovery, and privacy checks. |
| Drunix SQL race | The 12-worker integration test passed against the test database. |
| Peer rollout | The patched peer image was built and selected peer containers were recreated without `network.sh down`, volume removal, or channel reset. All 16 peer containers were running afterward; `mychannel` remained joined and the named Bank B database volume remained. |
| Service/API smoke check | Dashboard and selected API calls returned HTTP 200 after the peer update. |

The peer image was built from source containing the fix before the Drunix commit was created. Its embedded version metadata still reported base revision `8090e0c`; that metadata value did not represent the later local commit hash.

## Known boundaries and remaining work

- This is a demonstration environment. Bank state and payments are simulated; dashboard organization selection is not authentication.
- The dashboard can display transaction IDs and peer state but does not expose a proposal-by-proposal endorsement trace.
- Automatic switch selection is only for a switch that is unavailable before request submission. It does not reroute the payee bank and does not replay an ambiguous request.
- The current supply-chain UI scenario uses the reference participants and does not provide a general-purpose tree editor.
- Scaling throughput as additional lite peers and validation services are added has not been measured.
- Mutual TLS and Sparse Block Delivery are identified in the project notes but have not been checked/configured.
- The Drunix and ClearChain changes described above were local commits at the time this document was written; a fresh GitHub clone will not include a local-only commit until it is pushed or transferred.

## Setup and demo instructions

Use the project [README](../readme.md) for the current setup, build, and startup commands. The separate workflow walkthrough is in [business-workflows.md](../.github/modernize/assessment/engines/facts/business-workflows.md).
