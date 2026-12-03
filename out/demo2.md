== One-time setup: banks, merchants, the deadline rule and the float
Health flags: the network operator registers the banks
  present: BANKA
  present: BANKB
  present: SPONSORBANK
Settlement: the network operator registers the banks and sets the deadline rule
  present: BANKA
  present: BANKB
  present: SPONSORBANK
  done:    deadline 60s after debit, auto-reversal opens 15s before it
Settlement: the aggregator onboards its merchants (2% fee, 18% GST on the fee)
  present: M001 Raju Electronics
  present: M002 Lakshmi Kirana Store
Settlement: the sponsor bank records the aggregator's pre-funded float
  present: float holds Rs 5000000.00
Setup complete.

== Starting bank systems, operator hop, two switches, bank adapter, aggregator service and watcher
float at start: Rs 5000000.00

== 1. A customer pays Raju Electronics Rs 1,000 (RRN M179631889901)
{"rrn":"M179631889901","outcome":"SUCCESS","debited":true,"totalMs":130}
payout on the ledger: gross Rs 1000  = merchant Rs 976.4 + aggregator fee Rs 20 + GST Rs 3.6   (float lane 2)
ledger timestamps: debited 1796318899, escrow credit confirmed 1796318901, merchant paid out 1796318902  -> status PAID_OUT
sponsor bank's own record: {"debited":false,"credited":true,"reversed":false,"returned":false,"supplierDebited":false,"supplierCredited":false,"paidOut":true,"paidOutAmount":97640,"amount":100000}
from the escrow credit landing to the merchant being paid: 3041 ms
float now: Rs 4999023.60 (down by the merchant amount only)

== 2. A payout is refused until the sponsor bank has confirmed the escrow credit
{"rrn":"S179631889901","outcome":"PENDING","reason":"PAYEE_BANK_NO_CONFIRMATION","debited":true}
on the ledger: status DEBITED, debited at 1796318903, deadline 1796318963 (60s later)
the aggregator asks for a payout anyway:
   refused: payment S179631889901 is DEBITED; a payout needs the escrow credit to be confirmed first
the watcher's request to reverse it now, well before the deadline:
   refused: too early: the reversal window for S179631889901 opens in 41s (deadline in 56s)

== 3. The same RRN arrives again
at the same switch:
{"rrn":"M179631889901","outcome":"DUPLICATE","reason":"RRN_ALREADY_PROCESSED","debited":false}
at a different switch, which has never seen it:
{"rrn":"M179631889901","outcome":"DUPLICATE","reason":"RRN_ALREADY_APPLIED_BY_BANK","debited":false}
   the payer bank recognized the RRN; no second debit or settlement record was created
a second payout request for it:
   refused: duplicate: payment M179631889901 was already paid out at 1796318902
still one payment, status PAID_OUT, paid out once at 1796318902

== 4. 100 merchant payments at the same instant
   sent 100 payments at once (RRN prefix B1796318899), all answered in 551ms
   totals: SUCCESS=100
   all 100 recorded, confirmed and paid out 6.9s after the last switch response
   aggregator: 101 payouts committed, 0 refused, 0 duplicates, 40 resubmitted after a float-lane conflict
   escrow credit to merchant paid: median 5029 ms, 95th percentile 6374 ms, slowest 7130 ms
   ledger, by SQL: 100 payouts for 100 distinct RRNs, Rs 9813.98 paid to merchants
   float fell by Rs 9813.98; the 100 payouts total Rs 9813.98

== 5. The stuck payment S179631889901 reaches its reversal window (60s deadline, opens 15s before)
watcher is tracking: {"unconfirmed":1,"rule":{"tatSeconds":60,"reverseMarginSeconds":15}}
reversed on the ledger 46s after the debit, 14s before the deadline; within deadline: true; compensation owed: Rs 0; float advanced: false; requested by NPCIOrgMSP
payer bank's own record: {"debited":true,"credited":false,"reversed":true,"returned":false,"supplierDebited":false,"supplierCredited":false,"paidOut":false,"amount":250000}
a payout for it is impossible: payment S179631889901 is REVERSED; a payout needs the escrow credit to be confirmed first
float unchanged by the reversal: Rs 4989209.62

== 6. The aggregator's settlement cycle releases escrow and repays the float
cycle CYCLE-1796318899-1: 100 payouts, Rs 10692.42 back to the float, aggregator keeps fee Rs 218.52 + GST Rs 39.24
cycle CYCLE-1796318899-2: 1 payouts, Rs 97.96 back to the float, aggregator keeps fee Rs 2 + GST Rs 0.36
float after the cycle: Rs 5000000.00
float is back to where it started: the advance was a short-term funding cost, not a loss

== 7. Reconciliation against the operator's settlement file, in SQL

Ledger payments by status
   status   | payments |  rupees
------------+----------+----------
 CONFIRMED  |       83 | 83000.00
 REIMBURSED |      101 | 11050.50
 REVERSED   |        2 |  3500.00


Settlement file against the ledger
 lines_in_file | matched | amount_or_bank_differs | in_file_not_on_ledger | confirmed_on_ledger_not_in_file | in_file_but_unconfirmed_on_ledger
---------------+---------+------------------------+-----------------------+---------------------------------+-----------------------------------
           101 |     101 |                      0 |                     0 |                              83 |                                 0


Never credited, so correctly absent from the file
          rrn          |  status  | rupees
-----------------------+----------+---------
 CC1796316856394QT7KSH | REVERSED | 1000.00
 S179631889901         | REVERSED | 2500.00


Merchant payouts and what the aggregator earned
 payouts | gross_rupees | paid_to_merchants | aggregator_fee | gst_on_fee
---------+--------------+-------------------+----------------+------------
     101 |     11050.50 |          10790.38 |         220.52 |      39.60


== Summary
switch-1: {"outcomes":{"DUPLICATE":1,"PENDING":1,"SUCCESS":101},"settlement":{"duplicatesRefusedByLedger":0,"failed":0,"recorded":102,"waiting":0}}
banks:    [{"bank":"BANKA","mode":"healthy","requests":104,"debits":102,"credits":0,"reversed":1,"payouts":0},{"bank":"BANKB","mode":"healthy","requests":0,"debits":0,"credits":0,"reversed":0,"payouts":0},{"bank":"SPONSORBANK","mode":"healthy","requests":203,"debits":0,"credits":101,"reversed":0,"payouts":101}]

Pillar 2 demo complete.