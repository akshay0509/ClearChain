# ClearChain: Technical Architecture and Transaction Lifecycle

ClearChain is a multi-organization application prototype for coordinating payment routing, merchant settlement, supplier obligations, and fraud recovery. Its Go services and chaincode run against a local eight-organization Drunix network; bank actions and account effects are simulated, not connected to live payment rails.

## Architecture at a glance

The local network uses one channel, `mychannel`, and a Raft ordering service. Its eight organizations are Switch, NPCI, Bank A, Bank B, Aggregator, Sponsor Bank, Buyer, and Investigator. Each organization has a Lite Peer, a Committing Peer, a Validation Service, YugabyteDB state, and KeyDB for the peer's transient-data store. Compose configuration is in [`compose-test-net.yaml`](../clearchain-test-network/compose/compose-test-net.yaml).

| Layer | Responsibility |
|---|---|
| ClearChain services | Orchestrate off-chain work, connect with organization certificates, submit transactions, evaluate queries, and consume committed events. |
| Lite Peer | Receives transaction proposals and runs chaincode to simulate them for endorsement. ClearChain clients submit through this peer. |
| Chaincode | Applies authorization and business rules and produces proposed state changes and events. It does not directly commit data or call bank services. |
| Raft orderer | Establishes an order for endorsed transactions and delivers blocks. It does not execute contract business rules. |
| Validation Service and Committing Peer | Validate transactions in delivered blocks, including endorsement requirements and state-version conflicts; commit valid state updates and expose events. |
| YugabyteDB | Holds each organization's committed world state. Each organization has a separate database in this deployment. |
| KeyDB | Provides peer-side transient-data storage as configured by the network. |
| Bank simulator | Models debits, credits, account balances, outages, and liens for the demos. It is not a real bank core. |

The simulator has separate payment-status and account-balance behavior. UPI and supplier debit/credit operations record per-payment flags and amounts but do not change customer balances; merchant payout records and the settlement float are ledger/simulator bookkeeping. The fraud demo's account, transfer, lien, recovery, and deposit endpoints do change local mock balances. None of these operations connect to real bank accounts.

Drunix keeps proposal/endorsement and block-commit responsibilities separate in this topology. In [`fabric.go`](../services/internal/fabric/fabric.go), `Connect` targets an organization's Lite Peer; `ConnectCommitter` targets its Committing Peer for event subscriptions. The orderer block-cut setting used by this network is `ORDERER_GENERAL_DRUNIX_BLOCKCUTTIME=0.5`.

## Transaction lifecycle

An application action that changes ledger state follows the same broad lifecycle. A query uses `EvaluateTransaction` and does not create an ordered transaction or update state.

<!-- mermaid-checked: every participant uses `participant Id as "Label"`, no \n in aliases/messages/notes, every alt/opt/loop closed by end, no `:` inside any alias -->
```mermaid
sequenceDiagram
    participant App as "ClearChain Service"
    participant Gateway as "Fabric Gateway"
    participant Lite as "Required Lite Peers"
    participant Contract as "Chaincode"
    participant Orderer as "Raft Orderer"
    participant CP as "Committing Peer"
    participant Validator as "Drunix Validation Service"
    participant DB as "Organization YugabyteDB"
    participant Consumer as "Event Consumer"

    App->>Gateway: Call SubmitTransaction
    Gateway->>Lite: Send proposal to required endorsers
    Lite->>Contract: Simulate contract function
    Contract-->>Lite: Proposed result and read/write set
    Lite-->>Gateway: Signed endorsements
    Gateway->>Orderer: Send transaction for ordering
    Orderer->>CP: Deliver ordered block
    CP->>Validator: Validate endorsement policy and state versions
    alt Transaction is valid
        Validator-->>CP: Mark valid
        CP->>DB: Apply state updates
        CP-)Consumer: Publish committed chaincode event
    else Transaction is invalid
        Validator-->>CP: Mark invalid
        Note over CP,DB: Proposed state changes are not applied
    end
    CP-->>Gateway: Return transaction commit status
    Gateway-->>App: Return result and commit status
```

### What each stage means

1. **Proposal and simulation.** A service calls the Fabric Gateway client with a function and arguments. The Gateway signs the proposal with the service's X.509 identity and sends it to the required Lite Peers. They execute the chaincode against their current state. Authorization and business-rule checks run here. The execution produces a result and proposed read/write set; it has not changed committed state.
2. **Endorsement.** Each required organization signs its simulation result. The client must receive the endorsements required by the deployed policy, with compatible proposal results. Contract-level identity checks and endorsement policies are distinct: a contract can reject an unauthorized caller even when the caller can reach a peer.
3. **Ordering.** The Gateway submits the endorsed transaction to the Raft orderer, which places it in an ordered block. Ordering determines sequence; it does not make an otherwise invalid business request valid.
4. **Validation.** Committing Peers process the ordered block through the Drunix Validation Service. Validation checks required endorsements and whether the state read during simulation is still current. MVCC and phantom-read conflicts invalidate transactions whose reads conflict with earlier committed writes in the block.
5. **Commit.** Blocks are recorded, but only valid transactions apply their proposed writes to world state. Each organization's state is maintained in its own YugabyteDB. A proposal response or endorsement is not proof of commit; use a successful commit result, transaction ID, and committed peer state as evidence.
6. **Events and follow-up work.** Chaincode events are emitted to listeners from the Committing Peer after block delivery. Services use these events to refresh caches or start dependent work. A follow-up bank-simulator action is a separate off-chain step and is not made atomic with the ledger commit.

The `SubmitRetry` helper in [`submit.go`](../services/internal/fabric/submit.go) retries only recognized MVCC/phantom-read conflicts and endorsement-response disagreement, where the transaction was not successfully committed. It does not turn arbitrary failures into success. Event consumers can request replay from block zero when starting, so services can rebuild state they derive from events.

### Duplicate detection and MVCC are different

An RRN uniqueness check in the settlement contract is an application rule: it refuses a payment already recorded under that reference. MVCC is a ledger concurrency check: it invalidates a transaction when a key it read changed before validation. MVCC is not a substitute for an RRN duplicate rule. The bank simulator also makes debit requests idempotent to prevent repeated simulator debits.

## Identity, endorsement, and deployment

Services use the local certificate and private key for the selected organization and user, connect to its peer over TLS, and sign Gateway requests. The short organization names, MSP IDs, peer endpoints, and identity loading are defined in [`fabric.go`](../services/internal/fabric/fabric.go). Suppliers in the supply-chain demo use identities issued under their participating banks; they do not operate separate peers.

[`deploy-contracts.sh`](../tools/deploy-contracts.sh) installs each contract on the organizations that endorse or read it and sets its endorsement policy:

| Contract | Installed organizations | Endorsement policy | Private collection |
|---|---|---|---|
| `healthflag` | Switch, NPCI | Switch **and** NPCI | `healthObservations`, shared by Switch and NPCI |
| `settlement` | Switch, NPCI, Aggregator, Sponsor Bank | Aggregator **and** Sponsor Bank | None; account references are stored as hashes |
| `supplychain` | Bank A, Bank B, Buyer | Buyer **and** Bank A **and** Bank B | `scTerms`, shared by Buyer, Bank A, and Bank B |
| `fraudhold` | Bank A, Bank B, Sponsor Bank, Investigator | Investigator **and** one eligible bank | A bank-specific collection shared by that bank and Investigator |

Endorsement policies determine which organizations' peers must sign a transaction. Private-data collection membership determines which organizations can hold and read the private values. These mechanisms serve different purposes and are configured separately.

The deployment script also performs sequential read-only warm-up queries for the installing organizations before normal traffic. This creates the per-contract state tables before the Lite Peer and Committing Peer can race to create them on first use.

## Private data and public state

For private inputs, a client passes values in a transient map. Chaincode reads those values with `GetTransient` and writes sensitive records with `PutPrivateData` into a configured collection. The transient values are for transaction processing; they are not ordinary public transaction arguments. Collection members can access the private records, while other organizations do not receive the private values. The shared ledger still provides verifiable transaction and state evidence without making those values public.

Examples in this repository:

- Health measurements are transient inputs stored in `healthObservations`; the current bank flag is public to network participants.
- Supply-chain amounts and invoice references are stored in `scTerms`; public views expose the chain and obligation state without those commercial terms.
- Fraud complaint and case details are stored in a bank-specific collection; the public records needed to trace transfers and holds use account hashes.
- Settlement stores payer/payee account references as hashes and does not use a private collection.

Collection definitions live beside the contracts in [`healthflag`](../chaincode/healthflag/collections_config.json), [`supplychain`](../chaincode/supplychain/collections_config.json), and [`fraudhold`](../chaincode/fraudhold/collections_config.json).

## Services and contract responsibilities

| Service | Role |
|---|---|
| `setup` | Registers banks and merchants, configures settlement deadlines, and funds the demo float. |
| `switch` | Routes simulated payments, uses committed health flags for routing decisions, records payment state, and serves flag state to dependent services. |
| `operator` | Independently measures bank behavior for health evidence and maintains the settlement file used for reconciliation. |
| `banksim` | Simulates bank payment processing, balances, outages, account holds, and transfer journals. |
| `aggregator` | Requests merchant payouts after the settlement contract confirms the required conditions. |
| `bankadapter` | Confirms escrow credits, performs simulator-side merchant payouts after commit, and processes float reimbursement cycles. |
| `watcher` | Monitors pending settlement payments and requests reversals when they become eligible. The contract enforces the deadline. |
| `scdemo` | Drives the multi-party supplier flow with each party's own identity and confirms simulated credits. |
| `fraudemo` | Drives complaints, transfer tracing, holds, and recovery with the relevant bank and Investigator identities. |
| `dashboard` | Presents operational state and submits local demo actions. Its selected organization is a peer-state view, not user authentication. |

Core service entry points are under [`services/cmd`](../services/cmd); shared Fabric and health logic is under [`services/internal`](../services/internal).

## The four business flows

### 1. Health-aware routing

The Switch and NPCI collect independent observations. The observations are submitted as transient private data; the Switch can propose a health-flag transition, but chaincode checks the recent evidence and transition rules, and the Switch/NPCI endorsement policy must be satisfied. After commit, event listeners update each switch's local flag cache. A switch checks that cache before debiting the payer: a degraded payee is declined or held/retried according to the configured mode, but is not redirected to a different bank. Recovery moves through a cool-down and probing phase before the flag returns to healthy.

Relevant code: [`healthflag/contract.go`](../chaincode/healthflag/contract.go), [`observer`](../services/internal/observer), [`flagcache`](../services/internal/flagcache), and [`switch`](../services/cmd/switch).

### 2. Merchant settlement

The switch records a payment under its RRN after the simulated payer debit. The payee/escrow bank confirms the credit on ledger. Only then can the Aggregator request a payout; chaincode validates the payment and merchant state, calculates the split, and updates the float and payout records together. After that transaction commits, the bank adapter performs the corresponding simulator payout. A later reimbursement cycle replenishes the float. For a debit without a confirmed credit, the watcher may request a reversal once the configured window permits it; the contract checks the recorded timestamps and payment state.

Relevant code: [`settlement/contract.go`](../chaincode/settlement/contract.go), [`aggregator`](../services/cmd/aggregator), [`bankadapter`](../services/cmd/bankadapter), and [`watcher`](../services/cmd/watcher).

### 3. Multi-tier supplier payments

Each buyer or supplier acts through its registered identity. Suppliers register their downstream obligations and the party above them approves. The chaincode limits downstream obligations to the approved incoming amount and keeps commercial terms private. A buyer's release commits the approved split and marks the obligations as releasing. The bank simulator then records one buyer debit and the supplier credits. Each receiving supplier confirms its own credit; the contract marks the obligations paid only after the required confirmations.

Relevant code: [`supplychain/contract.go`](../chaincode/supplychain/contract.go) and [`scdemo`](../services/cmd/scdemo).

### 4. Fraud holds and recovery

The victim's bank files a complaint; receiving banks record transfers so the contract can trace funds through accounts. A hold requires a legal provision and case reference, must relate to the relevant bank and complaint, and cannot exceed eligible funds still traceable. The Investigator and holding bank endorse the hold. The simulator applies a lien to demonstrate held and still-usable balances. Recovery is recorded through an order, allocated according to the contract's rules, and confirmed by the victim bank; these confirmations update ledger recovery state.

Relevant code: [`fraudhold/contract.go`](../chaincode/fraudhold/contract.go) and [`fraudemo`](../services/cmd/fraudemo).

## Consistency boundaries and what the demo proves

- Chaincode governs shared rules and committed ledger state; simulator operations are separate off-chain actions. A committed payout instruction does not itself move real funds.
- When a ledger action and a simulator action are separate, the service uses events, status checks, and idempotent references to coordinate them. A process failure can leave a simulator step pending until the relevant service retries or resumes it.
- The settlement CSV is an operator-side reconciliation input/output, not the ledger. [`recon.sh`](../services/recon.sh) compares its records with the settlement contract's committed state.
- The Dashboard displays state from the selected organization's peer database and live state from local services. Selecting an organization changes the data perspective; it is not authentication.
- All organizations, bank accounts, payment activity, settlement, and fraud effects in the demo are local simulations. No live UPI network, production bank core, or customer account is accessed.

For the execution outcomes of the scripted scenarios, see [Demo Run Results](demo-run-results.md). For the presentation narrative, see [Raju's Demo Guide](raju-demo-guide.md).
