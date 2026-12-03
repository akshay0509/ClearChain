# ClearChain Demo Guide: Raju's Story

For a step-by-step explanation of all four demos and their output, see the [Demo Scenarios Explained](demo-scenarios-explained.md) guide.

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
| BANKA / BANKB | Simulated banks; UPI and supplier endpoints record payment-status flags, while Demo 4 uses separate mock-account endpoints that change simulated balances |
| Payment switch | Checks the payee bank's committed health flag and routes the request |
| NPCI | Independent network-operator role in this prototype; corroborates health measurements and has a ledger view |
| Sponsor Bank | Confirms logical escrow-credit status and records the settlement ledger's modeled float and payout |
| Aggregator | Requests merchant payouts after escrow credit is confirmed |
| Investigator | Supplies required legal-provision and case-reference details for a hold; the demo does not validate the underlying legal document |

Raju has two business roles in the story: he is a **merchant** when a customer pays him, and a **supplier** when the distributor owes him for components.

## Flow 1: A customer pays Raju

### If Raju's bank is healthy

```text
Customer
  -> Payment switch checks Raju's bank flag
  -> BANKA/BANKB processes the simulated payment
  -> Sponsor Bank simulator records the logical escrow-credit status
  -> Ledger records the payout allocation from its modeled float
  -> Sponsor Bank simulator records the payout status
  -> Later ledger cycle replenishes the modeled float
```

The important gate is the Sponsor Bank's confirmation. `CONFIRMED` records the logical escrow-credit status; the ledger payout allocation and the Sponsor Bank simulator's payout flag are separate follow-up records. None represents a change to Raju's account balance in this prototype.

For these UPI and payout endpoints, the simulator records per-payment flags and amounts; it does not change customer or merchant account balances. The float is ledger state, not a simulator bank deposit.

| Status | Meaning |
|---|---|
| `DEBITED` | The ledger recorded the switch's report of a payer debit; escrow-credit status is not confirmed |
| `CONFIRMED` | The Sponsor Bank identity confirmed the logical escrow-credit status; payout may still be outstanding |
| `PAID_OUT` | The ledger committed a payout allocation; check the Sponsor Bank simulator's separate payout flag |
| `REIMBURSED` | A ledger cycle restored the modeled float |
| `REVERSED` | The ledger recorded the reversal; the payer-bank simulator separately records a reversal flag |

### If Raju's bank is degraded

The switch checks Raju's bank **before requesting the payer-debit operation**. It does not send the payment to a different bank: Raju's receiving bank is fixed. The configured response is to fail fast or hold and retry to that same bank.

The proposal's fallback is for a payment with no confirmed payee credit. An off-chain watcher monitors the deadline and asks the ledger to reverse it. The ledger checks timestamps before committing; the payer-bank simulator then records a reversal flag. This prototype does not refund a real account balance.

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
Investigator and holding bank submit a hold with the required legal provision and case reference
Only eligible traced funds are restricted
Recovery order allocates recovered funds among victims
```

The goal is a hold on the disputed amount—not an automatic freeze of Raju's entire account. The contract requires a legal provision and case reference but does not verify the underlying court document or decide whether the legal basis applies. If funds from several victims are mixed, the proposal calls for proportional recovery.

The guided fraud scenario creates the complaints, transfers, holds, and recovery actions. The Fraud & Recovery work area presents the resulting operational evidence.

## How Drunix fits

Drunix is the shared ledger platform; ClearChain supplies the business rules and services.

- **Endorsement:** the organizations responsible for an action must approve it. For example, the proposal assigns merchant payout approval to the Aggregator and Sponsor Bank.
- **Private Data Collections:** relevant organizations can see sensitive details such as supplier amounts and invoices, while other organizations see only the information they need.
- **Ledger events:** committed changes can notify services such as switch caches and settlement workers.
- **Local switch cache:** the switch reads the current bank flag locally, so it need not query the ledger on every payment.
- **RRN:** the payment reference is used to identify a payment and reject duplicate processing. This is separate from MVCC, which detects concurrent changes to the same ledger state.

## A short presentation script

> “Raju is both a merchant and a supplier. In the merchant demo, the ledger records a payout allocation only after the Sponsor Bank confirms the logical escrow credit; the simulator records statuses but does not move customer balances. Separately, if the distributor has registered its obligation to Raju, the buyer's ledger release records the agreed split and supplier identities confirm simulator credits. If fraud money is traced through Raju's account, the demo uses mock account balances to show targeted holds and recovery. This is a local prototype, not live UPI or real bank funds.”

## Questions experts may ask

### “Why not just use one database?”

The proposal assumes independent organizations need a jointly governed record and action-specific approvals. A single database may be simpler if one trusted operator controls the process; the shared-ledger approach is meant for participants that need to verify one another's actions.

### “Why can't the switch route around an unhealthy bank?”

The beneficiary's bank is fixed. Sending the payment to another bank would not pay the intended beneficiary. The switch must stop it before debit or hold/retry to the same bank.

### “Why use a float?”

The modeled float represents the funding bridge between confirmed escrow status and the aggregator's normal settlement cycle. In this prototype, funding, payout, and reimbursement update ledger state; they do not transfer real cash. The proposal describes the float as a short-term funding cost; a production implementation would need real funding and payout integrations.

### “Does `CONFIRMED` mean Raju has been paid?”

No. It means the Sponsor Bank identity confirmed the logical escrow-credit status. `PAID_OUT` shows the ledger recorded a payout allocation; the separate simulator payout flag shows whether the local simulated payout handler completed.

### “Does this prove Section 43B(h) compliance or RBI compliance?”

No. The prototype records payment and due-date evidence and demonstrates configured reversal behavior. It is not a legal or tax-compliance determination. The proposal describes the applicable 15-day / 45-day supplier-payment rule and the RBI turnaround-time framework; production use would require legal, operational, and regulatory validation.

### “Is this real UPI?”

No. The current demo uses local bank simulators and a Drunix network. It does not connect to live UPI or move real money.

## What the demo demonstrates

| Proposal area | Current evidence | Be precise when presenting |
|---|---|---|
| Health-aware routing | Joint Switch/NPCI health evidence, pre-debit declines, recovery through probing, and switch-instance failover | The receiving bank stays fixed; failover selects a switch, not another bank |
| Merchant settlement | Confirmed-credit payout, cross-switch duplicate rejection, 100 concurrent payments, deadline reversal, and settlement-file reconciliation | `CONFIRMED` means escrow credit was confirmed; `PAID_OUT` means the merchant payout was recorded |
| Supplier payments | One committed release split, matching simulator debit and credits, and ledger confirmations from each supplier | These are simulator journal entries, not live transfers between customer accounts |
| Fraud recovery | Transfer tracing, targeted holds with required legal and case-reference fields, proportional recovery, and repayment confirmations | The contract checks required reference fields, not legal validity; the hold and recovery affect simulated account state, not real bank balances |

## Keep these distinctions clear

- **Customer-to-Raju payment** and **buyer-to-distributor-to-Raju supplier payment** are separate flows.
- **Switch selection** chooses a switch instance; it does not change the payee bank.
- **Escrow confirmation** is not the same as **merchant payout**.
- **Ledger-recorded supplier credits** are not proof of actual bank transfers in this prototype.
- The demos exercise scripted scenarios; they are not production-scale benchmarks or regulatory certification.
