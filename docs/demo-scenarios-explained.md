# ClearChain Demo Scenarios, Explained

This guide explains what each demo is showing, who handles the money, and what the important output means. The four demos are separate scenarios. They use local bank simulators and a Drunix shared ledger; they do not connect to UPI or move real money.

For exact run output, see [Demo Run Results](demo-run-results.md). For Drunix architecture, endorsements, private data, and transaction commit details, see the [Technical Explanation](technical-explanation.md).

## The four demos at a glance

| Demo | The question | What it demonstrates |
|---|---|---|
| 1. Bank health | What happens when a receiving bank becomes unhealthy? | The switch observes evidence, records a shared health flag, then declines new payments before requesting a payer debit. |
| 2. Merchant settlement | How is a merchant payout represented? | A confirmed escrow-credit status allows a ledger payout from a modeled float; a later ledger cycle replenishes that float. |
| 3. Supplier payments | How can one buyer payment reach several suppliers? | Suppliers record and approve what they pass down; one buyer release is split and each bank credit is confirmed. |
| 4. Fraud recovery | Can disputed money be held without freezing everything? | Banks trace funds, place limited holds, and distribute a scripted recovery amount among victims. |

These are not four stages of one payment. They use separate run IDs, accounts, and ledger actions.

## Who does what?

| Name | Plain-language role |
|---|---|
| Customer / payer | Starts a customer payment. The payer's bank is asked to debit the amount. |
| Merchant | Sells to a customer and is the intended payout recipient. `Raju Electronics` is the merchant in Demo 2. |
| Supplier | Supplies goods or services to a business above it and may be owed money. `Raju Tooling` is Tier 3 in Demo 3. |
| Buyer / anchor | Starts the supplier-chain payment and is responsible for the first obligation. |
| Bank A, Bank B, Sponsor Bank | Simulated banks. In the payment demos they record debit, credit, payout, and reversal statuses. Demo 4 uses separate mock-account operations that change simulated balances and holds. |
| Payment switch | Routes a payment to its named receiving bank and checks that bank's committed health flag. It cannot change the intended payee bank. |
| NPCI / network operator | In this prototype, independently observes bank behavior and participates in the health decision. Its operator service also produces the settlement file used in Demo 2. |
| Aggregator | Coordinates merchant payouts after the escrow credit is confirmed. |
| Sponsor Bank | Records escrow-credit and merchant-payout statuses. The related escrow and float amounts are modeled in the ledger, not held in a changing bank-simulator balance. |
| Investigator | Works with the bank holding traced funds to record complaints, holds, and recovery orders. |
| Drunix | The shared-ledger platform. ClearChain's contracts define the business rules; Drunix records the agreed results. |

The names are part of the demo story, not one continuous set of real accounts. In particular, `Raju Electronics` and `Raju Tooling` are different scripted participants.

## Money terms in everyday language

| Term | Meaning in these demos |
|---|---|
| **Escrow** | The logical collection destination represented by the Sponsor Bank's credit status. The simulator does not maintain an escrow account balance. |
| **Float** | A modeled pool of value stored in the settlement ledger. Setup seeds this ledger value; it does not deposit cash into a bank-simulator account. |
| **Payout** | The ledger commits a payout allocation from the modeled float, and the Sponsor Bank simulator records a `paidOut` flag and amount. Neither operation changes a merchant account balance. |
| **Settlement cycle** | A ledger operation that adds the merchant-payout amount back to the modeled float. It does not move actual cash from escrow to the float. |
| **Obligation** | A recorded statement that one business owes another a stated amount. Registering an obligation does not transfer money. |
| **Release** | The buyer's approved instruction to split one supplier payment across the chain. The banks still need to execute and confirm the simulated credits. |
| **RRN** | A unique payment reference, like a tracking number. Reusing an RRN must not create another debit or payout. |
| **Hold** | A restriction on an eligible amount of traced funds. It is not automatically a freeze on the entire account. |
| **Reversal** | A ledger reversal plus a simulator status in these payment demos. It does not refund an account balance because those payment endpoints do not change balances. Demo 1's immediate status and Demo 2's deadline-based ledger reversal are different paths. |

**Important simulator distinction:** The payment and supplier-payment endpoints record per-payment statuses; they do not update customer account balances. Demo 4 is different: its account and transfer endpoints change local mock balances and apply mock liens. None of these balances or records are real bank funds.

## How to read the output

| Output | What it means |
|---|---|
| `refused, as it should be` | The demo deliberately tried an action that should be blocked. The refusal is a successful check of a rule, not a failed demo. |
| `DECLINED ... debited:false` | The switch stopped the payment before the payer bank was asked to debit. |
| `PENDING:PAYEE_BANK_NO_CONFIRMATION` | The switch and payer-bank simulator recorded a debit status, but the receiving-bank simulator recorded no credit status. This is not a successful payment or a change to an account balance. |
| `FAILED_REVERSED:PAYEE_BANK_REJECTED` | This is the application's result label. In this run the receiving-bank simulator returned a non-timeout error; the output does not show a real bank's explicit rejection. The switch then recorded a reversal status at the payer-bank simulator. No account balance was refunded. |
| Ledger status `DEBITED` | The settlement ledger recorded the switch's report of a payer debit; the receiving-bank credit is not confirmed. |
| Ledger status `CONFIRMED` | The Sponsor Bank identity confirmed a credit status for the logical escrow. It does not mean an escrow account balance changed. |
| `PAID_OUT` | The ledger payout allocation was committed. Check the Sponsor Bank simulator's separate `paidOut` record to confirm its follow-up; this does not change a merchant account balance. |
| `REIMBURSED` | The settlement cycle updated the modeled float in the ledger. It did not transfer cash from escrow. |
| `RELEASING` | The supplier split instruction is committed, but one or more bank credits still need confirmation. |
| `PAID` | The required supplier bank credits have been confirmed. |
| `DEBITED` then `REVERSED` | The deadline-based path: the ledger records the debit report, waits until reversal is allowed, commits the reversal, and the simulator records a reversal status. No account balance changes. |

`PENDING` is a switch outcome; `DEBITED`, `CONFIRMED`, `PAID_OUT`, and `REVERSED` are settlement-ledger states. A word like “success” in a service response should not be read as proof of a later payout or settlement step.

### Merchant payment: from request to payout

The order matters: a merchant payout is not allowed just because a customer started a payment. The escrow credit must be confirmed first.

<!-- mermaid-checked: every participant uses `participant Id as "Label"`, no \n in aliases/messages/notes, every alt/opt/loop closed by end, no `:` inside any alias -->
```mermaid
sequenceDiagram
    participant Customer as "Customer"
    participant Switch as "Payment Switch"
    participant PayerBank as "Payer Bank"
    participant Sponsor as "Sponsor Bank"
    participant Ledger as "Settlement Ledger"
    participant Aggregator as "Aggregator"
    participant Adapter as "Bank Adapter"
    participant Watcher as "Deadline Watcher"

    Customer->>Switch: Pay merchant with an RRN
    Switch->>PayerBank: Request payer debit
    PayerBank-->>Switch: Debit status recorded
    Switch->>Sponsor: Request escrow credit
    alt Escrow credit is confirmed
        Sponsor-->>Switch: Credit status recorded
        Switch->>Ledger: Record the debited payment
        Sponsor-->>Adapter: Credit journal entry
        Adapter->>Ledger: Confirm the Sponsor Bank credit
        Ledger-->>Aggregator: Committed confirmation event
        Aggregator->>Ledger: Request merchant payout
        Ledger-->>Adapter: Commit modeled payout allocation
        Adapter->>Sponsor: Record simulated payout status
    else Escrow credit is not confirmed
        Sponsor-->>Switch: No credit status
        Switch->>Ledger: Record the debited payment
        Aggregator->>Ledger: Request payout
        Ledger-->>Aggregator: Refuse until credit is confirmed
        Watcher->>Ledger: Request reversal when the window opens
        Ledger-->>Watcher: Commit the eligible reversal
        Watcher->>PayerBank: Record reversal status
        PayerBank-->>Watcher: Status recorded
    end
```

The diagram shows status and ledger-record flow, not cash movement. The ledger commit and bank-simulator status update are separate operations.

## Demo 1: a bank becomes unhealthy

### What happens

1. The demo starts with Bank B marked `HEALTHY` in the shared ledger and cached by both switches.
2. The simulator makes Bank B behave poorly. The Switch and NPCI observe payment results and submit health evidence.
3. After the evidence satisfies the demo's rules, both organizations commit the `DEGRADED` flag. The switches then decline new payments to Bank B before asking Bank A to debit.
4. When the simulator is healthy again, the ledger does not immediately jump back to `HEALTHY`. It moves through a cool-down and `PROBING`, then returns to `HEALTHY` after successful probes.

### What the recorded numbers say

The run sent **2,600 payments at 20 per second for 130 seconds**. The committed flag reached the switches **6.7 seconds after** the simulator was set to degraded. During that evidence-collection gap, the switches still had the previous committed `HEALTHY` flag:

| Result | Count | Meaning |
|---|---:|---|
| Successful | 1,567 | Bank B's simulator recorded a credit status. |
| Declined: degraded | 677 | Stopped after the degraded flag was available. |
| Declined: recovering | 300 | Stopped while the bank was recovering. |
| Failed and reversed after non-timeout error | 11 | Bank B's simulator returned a non-timeout error; Bank A's simulator recorded a reversal status. |
| Pending without payee confirmation | 43 | The payer-bank simulator recorded a debit status, but Bank B's simulator recorded no credit status. No account balance changed. |
| Payer bank did not debit | 2 | The payment did not proceed. |

These counts are from the recorded run before the current Pillar 1 lifecycle changes. They are historical output, not a verification of the current script.

**Important:** this demonstrates a committed health flag and pre-debit declines after that flag reaches the switches. It does **not** show that every payment is protected during the time it takes to collect health evidence. The simulator totals show 1,621 Bank A debit records and 11 reversal records, versus 1,567 Bank B credit records. The difference is the 43 `PENDING` payments.

The bank simulator's UPI operations record per-payment status flags; they do not update customer account balances. So these 43 are unmatched debit records in the simulator log, not money transferred to Bank B, escrow, or a merchant. No real money or customer balance moved.

The current Pillar 1 script enables settlement, starts the bank adapter and deadline watcher, and gives this run a unique RRN prefix. It waits for the run's ledger records and reconciliation work to drain. The immediate load-generator response can still be `PENDING`; that means the credit was not yet confirmed at response time, not that it remains unresolved at the end of the demo.

The current switch does not treat a non-timeout payee-credit error as proof that no credit occurred. It records the debited payment as pending; the bank adapter or watcher checks the receiving bank's state and confirms an applied credit or requests a ledger reversal before refunding the payer. These remain simulator status records and do not change customer balances.

## Demo 2: how merchant settlement is recorded

### The normal Rs 1,000 payment

The Sponsor Bank simulator records a credit status for the logical escrow. Once that status is confirmed, the ledger can record a payout from its modeled float. In this run, the simulator also records the payout flag and amount; these records do not change account balances.

```text
Customer payment request: Rs 1,000
  -> Sponsor Bank simulator records the escrow credit status
  -> ledger records a Rs 976.40 payout from the modeled float
  -> Sponsor Bank simulator records the payout status
  -> Rs 20.00 is the aggregator fee
  -> Rs 3.60 is GST on that fee
  -> later settlement adds Rs 976.40 back to the ledger float
```

The arithmetic is:

- Fee: `Rs 1,000 x 2% = Rs 20`
- GST on fee: `Rs 20 x 18% = Rs 3.60`
- Merchant payout: `Rs 1,000 - Rs 20 - Rs 3.60 = Rs 976.40`

GST is tax on the fee, not additional aggregator profit. The setup target is an initial **Rs 50,00,000 ledger float**. In the captured output it was reported as already present. The payout and later reimbursement update the modeled float and simulator status records; neither changes customer or merchant account balances.

### What happens when the escrow credit is missing

The demo turns off the Sponsor Bank simulator during a **Rs 2,500** payment. The payer-bank simulator records a debit status, but no escrow-credit status arrives. The ledger records `DEBITED`; the aggregator's payout request is refused because confirmation is missing. An early reversal request is also refused. The configured deadline is **60 seconds after the recorded debit time**, and the reversal window opens **15 seconds before** that deadline. The watcher commits the ledger reversal **46 seconds after the recorded debit time**, before the deadline, and the payer-bank simulator records a reversal status. This is a ledger and simulator-status correction, not a cash refund; no account balance was changed and no payout record was made.

This is the ledger-based `REVERSED` path. The earlier recorded Pillar 1 run used immediate `FAILED_REVERSED` simulator statuses; current Pillar 1 code instead keeps failed payee-credit responses pending until bank-state reconciliation confirms the credit or the watcher commits a reversal.

### What the settlement-file result proves

The first payment plus the burst of 100 payments produced **101 settlement-file rows**. All 101 matched ledger entries on amount and bank; no file row was missing or unconfirmed.

The same report also shows **83 `CONFIRMED` ledger payments that are not in that file** and a separate `REVERSED` RRN (`CC1796316856394QT7KSH`) outside this demo's payment flow. `101/101 matched` means every row in the file matched, not that there were no other ledger rows. The output does not establish where those 83 entries or the separate reversal came from.

The setup messages need the same care: `present: BANKA` means the registration already existed when setup tried to register it. The same applies to `present: float holds Rs 5000000.00`: the float was already recorded, not newly funded by that run. Setup is idempotent and does not clear ledger history. A “setup complete” message by itself does not prove that the channel's ledger started empty.

The final cycle added **Rs 10,790.38** back to the modeled ledger float across 101 payouts; **Rs 220.52** fee and **Rs 39.60** GST were accounted for separately. The ledger float returned to Rs 50,00,000; this was not a cash transfer.

## Demo 3: one buyer payment reaches three suppliers

### Who owes whom?

The buyer, Anchor Motors, owes **Rs 10,00,000** to Tier 1, Precision Castings. Each supplier registers and gets approval for the part it owes to the next supplier:

| Tier | Amount received from above | Amount passed down | Amount retained |
|---|---:|---:|---:|
| Tier 1: Precision Castings | Rs 10,00,000 | Rs 6,00,000 | Rs 4,00,000 |
| Tier 2: Shree Forgings | Rs 6,00,000 | Rs 2,50,000 | Rs 3,50,000 |
| Tier 3: Raju Tooling | Rs 2,50,000 | — | Rs 2,50,000 |

The credits add up to the buyer's Rs 10,00,000 payment. The amounts passed down are not invented by the buyer: the supplier records its own obligation, and the tier above it approves.

### The important status change

The buyer's single release is committed to the ledger first. The chain becomes `RELEASING`, which means “instructions recorded,” not “all suppliers have money.” The bank simulators then record one buyer debit and three supplier credits. Each supplier's bank identity confirms its own credit. Only after the required confirmations does each obligation become `PAID`.

The bank entries are simulator status records, not transfers between customer balances. This supplier-payment path does not update mock account balances.

### The deadline and privacy checks

The demo treats the goods as accepted 12 days earlier and uses one captured timestamp for both views. The micro supplier has 3 days left (`DUE_SOON`); the small supplier has 18 days left. Four days later, the micro obligation is 1 day overdue and the small supplier has 14 days left. A medium supplier is shown as `NOT_COVERED` by this particular 43B(h) rule. These are outputs of the prototype's configured rules, not a legal or tax-compliance determination.

Amounts and invoice references are private commercial terms. The parties in the collection can read them; the Switch can see that obligations and dates exist, but its query finds no amounts or invoice references.

## Demo 4: trace and recover fraud funds

### Follow the money

Two victims pay a mule account at Bank B:

- Victim 1 loses **Rs 60,000**.
- Victim 2 loses **Rs 40,000**.
- The mule moves **Rs 30,000** to a second account at Bank A.
- The mule account also contains **Rs 25,000 of the account holder's own money**.

Bank B's mule account therefore has Rs 95,000: Rs 70,000 of traceable victim money still there, plus Rs 25,000 of the holder's own money. The remaining Rs 30,000 of victim money is traced to the second account at Bank A.

Unlike the payment and supplier demos, these fraud transfers use the simulator's mock-account API, which does change local simulated balances. The holds and recoveries also update those mock balances. They still do not affect real bank accounts.

### Why only Rs 70,000 is held at Bank B

The holds follow traceable victim funds, not the account's total balance:

- Rs 30,000 for Victim 1 remains at Bank B.
- Rs 40,000 for Victim 2 remains at Bank B.
- Rs 30,000 for Victim 1 is held at the second account at Bank A.

That means Bank B holds Rs 70,000 and leaves the holder's Rs 25,000 usable. After the holder spends Rs 20,000, only Rs 5,000 remains usable; a further Rs 10,000 payment is refused.

The demo also refuses holds with no legal provision or case reference, holds above the traced amount, the wrong bank's endorsement, an Investigator acting without the holding bank, and a duplicate hold over the same funds.

### Why the victims receive Rs 30,000 and Rs 20,000

The first recovery order asks to recover **Rs 50,000** from the Rs 70,000 held at Bank B. The two victims lost Rs 60,000 and Rs 40,000, so their loss ratio is 60:40. The Rs 50,000 is therefore split:

- Victim 1: `Rs 50,000 x 60% = Rs 30,000`
- Victim 2: `Rs 50,000 x 40% = Rs 20,000`

The unrecovered Rs 20,000 at Bank B remains under hold; it is not released to the account holder. The mule account ends with Rs 25,000, of which Rs 20,000 is still held and Rs 5,000 is usable. A second order recovers the Rs 30,000 traced to Bank A and repays it to Victim 1.

Final result: Victim 1 recovers Rs 60,000 of Rs 60,000; Victim 2 receives Rs 20,000 of Rs 40,000, with the remaining Rs 20,000 still secured under hold. The holder's own Rs 25,000 is not treated as victim money. The cited legal provision, case references, and recovery-order reference are inputs to this demo. The software does not establish whether the legal basis applies or verify an underlying court document.

Victim and case details are private to the relevant victim bank and Investigator. Bank B's public ledger view can show hold records without exposing the victims' names.

## What this prototype does—and does not—prove

The demos show scripted business rules, endorsements, committed ledger states, local bank-simulator records, and service coordination. They do not prove live-bank integration, real fund movement, legal applicability, regulatory compliance, or production performance.

For each claim, keep the evidence distinct:

1. **The ledger** shows what authorized organizations agreed to record.
2. **The bank simulator** shows what the local bank model did.
3. **A service response** shows what that service observed at that moment.
4. **The demo output** reports the checks the script actually ran.

For the run transcripts, see [`out/demo1.md`](../out/demo1.md), [`out/demo2.md`](../out/demo2.md), [`out/demo3.md`](../out/demo3.md), and [`out/demo4.md`](../out/demo4.md). The scripts that drive them are [`services/demo-pillar1.sh`](../services/demo-pillar1.sh), [`services/demo-pillar2.sh`](../services/demo-pillar2.sh), [`services/demo-pillar3.sh`](../services/demo-pillar3.sh), and [`services/demo-pillar4.sh`](../services/demo-pillar4.sh).
