# ClearChain Demo Guide: Raju's Story

## The idea in one sentence

ClearChain is a shared coordination layer that helps banks and businesses agree on payment actions. It is a prototype built on Drunix—not a new bank, a UPI replacement, or a connection to live payment rails.

## The story from the proposal

Raju runs an electronics repair shop and supplies components to a larger distributor. Three separate problems affect his business:

1. A customer pays Raju, but the merchant settlement cycle may delay when Raju receives the money.
2. The distributor gets paid by its own buyer, but the payment does not automatically reach Raju.
3. If disputed fraud money passes through Raju's account, the account might be frozen more broadly than necessary.

ClearChain proposes a shared way for participants to coordinate these situations. They are **three separate payment or investigation flows**, not one transaction.

## Who is who?

| Participant | Role in Raju's story |
|---|---|
| Customer | Pays Raju for a repair by UPI |
| Raju | Merchant in the customer payment; supplier in the distributor's supply chain |
| Distributor | Raju's buyer; can register and agree to an obligation to Raju |
| Anchor buyer | Pays the distributor |
| BANKA / BANKB | Simulated banks that debit or credit accounts |
| Payment switch | Checks the payee bank's committed health flag and routes the request |
| NPCI | Independent network-operator role in this prototype; corroborates health measurements and has a ledger view |
| Sponsor Bank | Holds the aggregator's escrow and prefunded settlement float |
| Aggregator | Requests merchant payouts after escrow credit is confirmed |
| Investigator | Works with the bank holding disputed funds on a legally supported fraud hold |

Raju has two business roles in the story: he is a **merchant** when a customer pays him, and a **supplier** when the distributor owes him for components.

## Flow 1: A customer pays Raju

### If Raju's bank is healthy

```text
Customer
  -> Payment switch checks Raju's bank flag
  -> BANKA/BANKB processes the simulated payment
  -> Sponsor Bank confirms the aggregator's escrow credit
  -> Aggregator requests a payout from its prefunded float
  -> Sponsor Bank simulator pays Raju
  -> Later settlement cycle repays the float from escrow
```

The important gate is the Sponsor Bank's confirmation. A payment request or a `CONFIRMED` payment record alone does not mean Raju has received the merchant payout.

| Status | Meaning |
|---|---|
| `DEBITED` | Payer debit recorded; escrow credit is not yet confirmed |
| `CONFIRMED` | Payee/escrow credit confirmed; merchant payout may still be outstanding |
| `PAID_OUT` | Merchant payout was recorded from the float |
| `REIMBURSED` | A later settlement cycle repaid the float |
| `REVERSED` | An unconfirmed payment was reversed under the configured deadline rules |

### If Raju's bank is degraded

The switch checks Raju's bank **before debiting the customer**. It does not send the payment to a different bank: Raju's receiving bank is fixed. The configured response is to fail fast or hold and retry to that same bank.

The proposal's rare fallback is for a payment that was debited but never confirmed. An off-chain watcher monitors the deadline and asks the ledger to reverse it. The ledger checks the recorded timestamps and rules before committing a reversal.

## Flow 2: The distributor pays Raju

This is separate from the customer's UPI payment to Raju.

```text
Anchor buyer owes distributor
Distributor registers and agrees to its obligation to Raju
Anchor buyer releases payment
Ledger records the approved split and leaves obligations in RELEASING
Buyer-bank simulator records one debit; supplier-bank simulators record each share
Each supplier confirms its own credit; ledger marks obligations PAID after all confirmations
```

The distributor must register its downstream obligation **in advance**. The buyer cannot redirect money to Raju without the distributor's agreement. If there are more tiers, each responsible supplier registers its own downstream obligation and the required upstream party approves it.

The demo checks that simulated supplier credits do not exceed the recorded buyer-bank debit. The bank simulator records payment journal entries; it does not move balances between customer accounts or connect to live payment rails. The ledger leaves obligations unpaid until each nonzero transfer is confirmed.

## Flow 3: A fraud investigation touches Raju's account

```text
Victim's bank files a complaint with originating payment references
Participating banks trace the funds
Investigator and holding bank approve a legally supported hold
Only eligible traced funds are restricted
Recovery order allocates recovered funds among victims
```

The goal is a hold on the disputed amount—not an automatic freeze of Raju's entire account. The contract requires a legal provision and case reference. If funds from several victims are mixed, the proposal calls for proportional recovery.

**Demo limitation:** the current Fraud & Recovery page is evidence-only; it does not provide forms to initiate a complaint or hold.

## How Drunix fits

Drunix is the shared ledger platform; ClearChain supplies the business rules and services.

- **Endorsement:** the organizations responsible for an action must approve it. For example, the proposal assigns merchant payout approval to the Aggregator and Sponsor Bank.
- **Private Data Collections:** relevant organizations can see sensitive details such as supplier amounts and invoices, while other organizations see only the information they need.
- **Ledger events:** committed changes can notify services such as switch caches and settlement workers.
- **Local switch cache:** the switch reads the current bank flag locally, so it need not query the ledger on every payment.
- **RRN:** the payment reference is used to identify a payment and reject duplicate processing. This is separate from MVCC, which detects concurrent changes to the same ledger state.

## A short presentation script

> “Raju is both a merchant and a supplier. When a customer pays him, ClearChain checks the receiving bank's committed health flag and, after confirmed escrow credit, can pay him from a prefunded float. Separately, if the distributor has registered its obligation to Raju, the buyer's ledger release records the agreed split; the bank simulator records one buyer debit and bounded supplier credits, and the ledger marks obligations paid only after each supplier confirms. If fraud money is traced through Raju's account, the proposal is to hold only the eligible disputed funds with the required legal approval. This is a local prototype using simulated banks, not live UPI or customer-account transfers.”

## Questions experts may ask

### “Why not just use one database?”

The proposal assumes independent organizations need a jointly governed record and action-specific approvals. A single database may be simpler if one trusted operator controls the process; the shared-ledger approach is meant for participants that need to verify one another's actions.

### “Why can't the switch route around an unhealthy bank?”

The beneficiary's bank is fixed. Sending the payment to another bank would not pay the intended beneficiary. The switch must stop it before debit or hold/retry to the same bank.

### “Why use a float?”

The float bridges the time between confirmed escrow credit and the aggregator's normal settlement cycle. It advances funds only after confirmation, then is repaid from escrow later. The proposal describes this as a short-term funding cost; the prototype still needs adequate float and correct payout processing.

### “Does `CONFIRMED` mean Raju has been paid?”

No. It means the escrow credit was confirmed. `PAID_OUT` is the status that shows the merchant payout was recorded.

### “Does this prove Section 43B(h) compliance or RBI compliance?”

No. The prototype records payment and due-date evidence and demonstrates configured reversal behavior. It is not a legal or tax-compliance determination. The proposal describes the applicable 15-day / 45-day supplier-payment rule and the RBI turnaround-time framework; production use would require legal, operational, and regulatory validation.

### “Is this real UPI?”

No. The current demo uses local bank simulators and a Drunix network. It does not connect to live UPI or move real money.

## What the current demo has and has not shown

| Proposal area | Current evidence | Be precise when presenting |
|---|---|---|
| Normal payment | BANKA → BANKB ₹500 reached `CONFIRMED` | A simulated bank-to-bank payment was recorded |
| Merchant settlement | M001 ₹1,000 reached `PAID_OUT`; ₹976.40 paid, ₹20 fee, ₹3.60 GST | One successful simulated merchant payout was recorded |
| Supplier chain | The chaincode records one split; the demo records a buyer debit and supplier credits in simulator journals, then confirms each credit | This is not a movement between account balances or a real bank transfer |
| Large merchant payout | M001 ₹10,00,000 is `CONFIRMED` but has no payout record in the currently running version | Do not present this as a successful payout |
| Health degradation | No complete degraded-bank flow was demonstrated in the operational UI | Do not claim the end-to-end degradation and recovery scenario was proven |
| Fraud recovery | No complaint or hold was initiated from the operational UI | The page explains/displays the flow; it is not an end-to-end UI demonstration |
| Load and scale | No evidence here of the proposal's 50–100 concurrent transaction or scale targets | Treat these as proposal targets, not demonstrated results |

The large payout exposed a settlement limitation in the running version: the float is divided into 32 lanes, but the running contract required the merchant's full net payout to fit in one lane. A source change to allocate a payout across lanes has been made, but it has not been tested or deployed to the running network. The current `CONFIRMED` transaction will not become `PAID_OUT` just because source code changed.

## Keep these distinctions clear

- **Customer-to-Raju payment** and **buyer-to-distributor-to-Raju supplier payment** are separate flows.
- **Switch selection** chooses a switch instance; it does not change the payee bank.
- **Escrow confirmation** is not the same as **merchant payout**.
- **Ledger-recorded supplier credits** are not proof of actual bank transfers in this prototype.
- Proposal estimates and targets are not measured results unless a corresponding test was run and recorded.
