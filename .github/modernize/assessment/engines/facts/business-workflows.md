# Core Business Workflows

ClearChain coordinates banks, payment switches, the network operator, aggregators, suppliers, buyers, and investigators around shared payment and case records. Its workflows use ledger-backed rules to coordinate decisions while keeping selected commercial and case details private to participating organizations.

## Domain Entities

| Entity | Service / Bounded Context | Description | Key Relationships |
|---|---|---|---|
| Bank | Bank operations | A bank participating in payment routing, settlement, supply-chain payments, or fraud recovery. | Owns customer accounts and processes debits, credits, liens, and repayments in the simulator. |
| Health observation | Bank health | A measurement made independently by the switch or NPCI about a bank's recent behavior. | Supports a proposed health flag; raw observations are private to Switch and NPCI. |
| Health flag | Bank health | The shared routing status of a bank, such as HEALTHY, DEGRADED, or PROBING. | Consumed by switches; changes require the contract's checks and Switch/NPCI endorsement. |
| Payment | Payment and settlement | A payment request identified by its RRN and its payer, payee, amount, and lifecycle state. | May be linked to a merchant payout, reversal, and settlement-cycle entry. |
| Merchant payout | Payment and settlement | The committed split of a confirmed escrow credit into merchant proceeds, aggregator fee, and GST. | References one payment; depends on available sponsor-bank float and confirmed credit. |
| Settlement float | Payment and settlement | Sponsor-bank funds advanced for eligible merchant payouts. | Reduced by committed payouts and repaid through the settlement cycle. |
| Supplier party | Supply chain | A buyer or supplier acting with its own local Fabric identity. | Participates in chains and is associated with a bank and enterprise classification. |
| Supply chain | Supply chain | A buyer-led chain of upstream and downstream supplier obligations. | Groups obligations and a single release of buyer funds. |
| Obligation | Supply chain | An amount one party owes the next party in the chain, including approval and due-date status. | Registered by the debtor and approved by the tier above; terms are private. |
| Complaint and transfer | Fraud recovery | A victim report and the recorded movement of funds between accounts. | Transfers form the trace used to identify remaining disputed amounts. |
| Hold | Fraud recovery | A legally supported restriction on a specific disputed amount at a bank. | Tied to a complaint and account; multiple claims must not hold the same funds twice. |
| Recovery order | Fraud recovery | A court-ordered repayment of recovered funds to victims. | Allocates recovered amounts according to victims' losses and confirmed repayments. |

## Service-to-Domain Mapping

| Service | Domain Context | Owned Entities / Responsibilities | External Dependencies |
|---|---|---|---|
| Switch | Payments and bank health | Routes payments, uses its local health-flag cache, submits payment records, and measures bank behavior. | Bank simulator, Fabric Gateway, healthflag and settlement contracts, commit events. |
| NPCI operator | Network operations | Independently measures bank behavior, contributes observations, and writes a settlement file. | Bank simulator, healthflag contract, settlement records. |
| Bank simulator | Bank operations | Demonstrates bank modes, account balances, debits, credits, liens, merchant payouts, and repayments. It is simulated, not a real bank core. | Switch, bank adapter, operator, and local simulator state. |
| Bank adapter | Bank settlement | Observes committed payment state, confirms escrow credits, pays merchants, and executes settlement cycles. | Sponsor-bank simulator, Fabric events, settlement and supply-chain state. |
| Aggregator | Merchant settlement | Requests eligible merchant payouts and maintains payout/float operational state. | Settlement contract and bank adapter. |
| Watcher | Payment deadlines | Watches unconfirmed payments and requests reversal when the contract's deadline rules permit it. | Settlement contract and bank adapter. |
| Dashboard | Operations and demonstration | Presents selected-organization ledger views, live service state, payment actions, supply-chain actions, and scenario progress. | Organization YugabyteDB endpoints, switches, bank simulator, local certificates, and scenario scripts. |
| `healthflag` contract | Bank health | Owns bank registration, observer evidence, health flags, thresholds, and flag history. | Switch and NPCI identities; private `healthObservations` collection. |
| `settlement` contract | Payment and settlement | Owns payment, credit confirmation, payout, float, reversal, and cycle records. | Switch, NPCI, aggregator, and sponsor-bank identities. |
| `supplychain` contract | Supply chain | Owns parties, chains, obligations, approvals, release, and deadline views. | Buyer, Bank A, and Bank B identities; private `scTerms` collection. |
| `fraudhold` contract | Fraud recovery | Owns complaints, transfers, holds, traces, and recovery records. | Investigator and the bank whose funds or account are affected; bank-specific private collections. |

Fabric chaincode is the source of truth for committed business decisions. The simulator owns only local simulated bank state. The dashboard's "Viewing as" selector chooses which organization's peer database to inspect; it is not user authentication.

## Primary Workflows

### Recommended demo walkthrough

1. Open **Overview** and explain that the workbench reads ledger state from the selected organization's peer database while routing and simulator status come from live local services.
2. Open **Payments**. Submit a clearly identified test payment and follow the route, simulator result, Fabric transaction ID, and settlement status. Use test data only.
3. Open **Health & routing**. Explain that changing a bank's simulator mode does not directly set its ledger flag; the switch and NPCI must observe, agree, and commit the change.
4. Open **Settlement**. Show the payment's committed state, confirmed merchant payout, float movement, reversal, and reconciliation evidence where available.
5. Open **Supply chain**. Show party identities, obligations, approvals, private terms, and the single release. The current demo identities are Buyer, Bank A, and Bank B.
6. Open **Fraud & recovery**. Show the trace, targeted holds, remaining usable account balance, private case details, and recovery results.
7. Use **Scenario lab** only when a scripted end-to-end run is desired. It launches the existing pillar scripts and manages the test services they need; do not start those same services separately while a scenario is running.

The operational work areas can be used independently. A scenario run writes new ledger and simulator state; it is not a read-only tour.

### Workflow 1: Health-aware routing and bank recovery

1. The bank simulator begins sending slow, failed, or successful responses according to the selected bank mode.
2. The switch and NPCI independently observe bank behavior and submit their measurements. Raw measurement evidence is restricted to their private collection.
3. The switch proposes a flag change. The health contract checks the permitted transition and recent NPCI evidence; Switch and NPCI peers must endorse the transaction.
4. On commit, the switch caches receive the shared flag. Routing uses the local cache rather than waiting for a ledger query.
5. A payment to a DEGRADED payee is declined before payer debit. The switch does not substitute a different payee bank.
6. Once the bank returns to healthy behavior, the flag remains DEGRADED during cool-down, advances to PROBING, and returns to HEALTHY only after the required probes succeed.

The Pillar 1 scenario adds steady payment load and checks that both switches see the committed flag. When the dashboard is available, it also stops one switch and demonstrates selecting the surviving switch for a later request. This is switch-instance failover, not bank rerouting.

### Workflow 2: Payment, merchant payout, and reversal

1. Setup registers banks and merchants, configures the demonstration deadline, and funds the sponsor-bank float.
2. The customer payment is routed by a switch and recorded by its RRN. Payer/payee account references are represented on the ledger by hashes.
3. The sponsor bank confirms that the escrow credit arrived. The aggregator requests payout only after that confirmation.
4. The settlement contract checks the payment state, duplicate RRN, merchant terms, and available float, then records the merchant, fee, and tax split.
5. The bank adapter pays the merchant from the simulator after the payout is committed. A settlement cycle later returns escrow funds to the float.
6. If a payment remains unconfirmed, payout is refused. The watcher may request reversal only when the on-ledger deadline rule permits it; the contract decides, and the payer bank simulator records the reversal.
7. The scenario reconciles the operator's settlement file against committed ledger payouts.

The Pillar 2 scenario also submits a burst of 100 payments and repeats an RRN through different switches to demonstrate that duplicate protection is enforced by the ledger, not just by one switch's memory.

### Workflow 3: Multi-tier supplier obligations and release

1. The buyer and suppliers register using identities issued under their participating organizations.
2. The buyer opens a supply chain and identifies the first supplier.
3. Each debtor registers its downstream obligation and commercial terms. The party immediately above approves it.
4. The contract rejects unauthorized registration or approval, invalid chain membership, and amounts that exceed what the debtor owes.
5. A buyer release commits the approved chain split once. The bank adapter observes the committed release and credits the participating supplier banks in the simulator.
6. A second release is rejected. Deadline views apply the documented Section 43B(h) rules to eligible micro and small enterprises.

Commercial amounts and invoice references are submitted as transient data and stored in the `scTerms` private collection shared by Buyer, Bank A, and Bank B. The dashboard's local signing identities are demonstration controls, not login credentials.

### Workflow 4: Fraud trace, targeted hold, and recovery

1. A victim's bank records a complaint. Victim details are kept in the private collection shared by that bank and the Investigator.
2. Banks record transfers and onward transfers. The contract's trace reports where disputed funds moved and how much remains available to hold at each account.
3. A hold request must identify the legal provision and case reference, target the bank involved, and stay within the remaining disputed funds. Endorsement requires the Investigator and an eligible holding bank.
4. The bank simulator places a lien only for the committed hold amount. Funds outside the lien remain usable.
5. Overlapping complaints and duplicate holds are refused rather than freezing the same funds twice.
6. A court order initiates recovery. The contract allocates recovered funds pro rata to victims' losses; banks confirm repayment. Further recovery can follow funds transferred onward.

The Pillar 4 scenario checks that a bank cannot read another victim's private case details and that recovery totals and account balances reconcile.

## Cross-Service Data Flows

- **Health:** The bank simulator supplies responses; switch and NPCI observers turn those responses into separate measurements; the health contract validates a flag proposal; a committed event updates switch caches. Only the flag is broadly readable; raw observations are private to Switch and NPCI.
- **Payment and settlement:** The switch handles routing and submits payment state. The sponsor-bank adapter confirms the escrow credit, the aggregator requests a payout, and the adapter pays the merchant only after the payout is committed. The settlement contract enforces RRN uniqueness and lifecycle checks across switches.
- **Supply chain:** Each local signing identity submits actions for its own party. The chaincode writes shared chain/obligation state and private terms. The dashboard reads the selected organization's database, so non-members cannot see private terms.
- **Fraud:** Banks record transfer events and request holds; the Investigator participates in endorsement and sees case details only for the relevant private collection. The simulator's account and lien state provides operational evidence alongside the ledger record.
- **Dashboard composition:** The dashboard reads committed data from the selected organization's YugabyteDB and live routing/bank state from the switch and simulator services. It does not claim proposal-by-proposal endorsement evidence; a committed Fabric transaction ID and peer state are the evidence shown.
- **Availability behavior:** For a new payment request, automatic switch selection can choose another responsive switch if the first is unavailable before sending. The dashboard does not replay a request after an ambiguous response. A degraded payee is not replaced with another bank.

## Business Workflow Sequence

<!-- mermaid-checked: every participant uses `participant Id as "Label"`, no \n in aliases/messages/notes, every alt/opt/loop closed by end, no `:` inside any alias -->
```mermaid
sequenceDiagram
    participant Customer as "Customer"
    participant Dashboard as "ClearChain Dashboard"
    participant Switch as "Payment Switch"
    participant BankSim as "Bank Simulator"
    participant Fabric as "Drunix Ledger"
    participant Contract as "Settlement Contract"
    participant Adapter as "Bank Adapter"
    participant Aggregator as "Aggregator"

    Customer->>Dashboard: Submit a test merchant payment
    Dashboard->>Switch: Send request to selected available switch
    Switch->>Switch: Check cached payee health flag
    alt Payee is DEGRADED
        Switch-->>Dashboard: Decline before payer debit
        Dashboard-->>Customer: Show decline and no-debit evidence
    else Payee is eligible
        Switch->>BankSim: Process payer debit and escrow credit
        BankSim-->>Switch: Return simulated bank result
        Switch->>Fabric: Submit payment record with RRN
        Fabric->>Contract: Validate and commit payment
        Contract-->>Fabric: Return payment state
        Fabric-->>Switch: Return commit result and transaction ID
        opt Merchant payout applies
            Adapter->>Fabric: Confirm committed escrow credit
            Fabric->>Contract: Validate credit confirmation
            Contract-->>Fabric: Return confirmed payment state
            Adapter->>Aggregator: Request eligible merchant payout
            Aggregator->>Fabric: Submit payout request
            Fabric->>Contract: Check confirmation, duplicate, and float
            Contract-->>Fabric: Commit merchant payout split
            Fabric-->>Adapter: Deliver committed payout state
            Adapter->>BankSim: Pay merchant in simulator
            BankSim-->>Adapter: Return payout result
        end
        Switch-->>Dashboard: Return outcome and payment evidence
        Dashboard-->>Customer: Display status and transaction ID
    end
```

## Business Rules & Decision Logic

### Health and routing

- Only a switch may propose a bank health flag; NPCI must have a sufficiently recent compatible observation and the contract's endorsement policy requires both organizations.
- Flag changes follow guarded states. Recovery includes a cool-down and probe phase; simulator controls do not directly set ledger flags.
- Switch routing reads the committed flag cache. A DEGRADED payee is declined before debit; the payee bank is never silently changed.
- The routing demo's automatic selection changes switch instances only and avoids replay after an ambiguous response.

### Payment and settlement

- An RRN identifies one payment and duplicate records are rejected by the contract, including duplicates sent to another switch.
- Payout requires a committed escrow-credit confirmation, valid merchant terms, and available float; bank adapter payout follows the committed ledger result.
- The contract's timestamps determine whether a reversal is allowed. The watcher requests a reversal but cannot override the contract's deadline decision.
- Payer and payee account references are hashed before they are stored on the shared settlement ledger.

### Supply chain

- A party must act with its registered identity. Only the debtor can register its obligation; only the tier above can approve it.
- The release includes approved obligations and must respect what the debtor owes. A chain cannot be released twice.
- Section 43B(h) deadline calculations apply the documented credit period and enterprise-eligibility rules.
- Commercial terms are private to Buyer, Bank A, and Bank B; the current local participant and endorsement setup is limited to those organizations.

### Fraud recovery

- A hold requires a legal provision and case reference and cannot exceed the remaining disputed funds.
- The endorsement policy requires the Investigator and an eligible bank; the contract also checks that the bank is the one relevant to the action.
- Existing holds reduce the amount still available for another hold. Overlapping claims are not allowed to freeze the same funds twice.
- Recovery is bounded by the held amount and allocated pro rata according to victim losses, with rounding assigned so the final shares sum to the recovered amount.

### Cross-cutting behavior and boundaries

- Fabric endorsement, validation, and commit determine shared business state. A simulator response alone is not ledger evidence.
- Private data is scoped by collection membership. The dashboard's organization selector changes the database perspective; it does not authenticate or authorize a human user.
- Bank operations and browser payment controls affect only the local simulator. ClearChain is a demonstration application and does not connect to real bank rails.
- A demo scenario mutates ledger and simulator state and should be treated as a stateful run, not as a read-only preview.
