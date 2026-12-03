== Each party registers itself, with its own identity
   registered ANCHOR Anchor Motors       BUYER
   registered TIER1  Precision Castings  SUPPLIER MEDIUM UDYAM-MH-12-0000001
   registered TIER2  Shree Forgings      SUPPLIER SMALL  UDYAM-MH-12-0000002
   registered TIER3  Raju Tooling        SUPPLIER MICRO  UDYAM-MH-12-0000003

== The buyer opens chain PO-1796319020: it owes Tier-1 Rs 10,00,000
   refused, as it should be: Tier-1 opening a chain as if it were the buyer
     -> chaincode response 500, only a buyer can open a chain; TIER1 is a SUPPLIER
   PO-1796319020-1  Anchor Motors owes Precision Castings Rs 10,00,000  (active)

== Tier-1 registers what it owes Tier-2; the buyer, the tier above, approves
   refused, as it should be: Tier-2 registering an obligation before it has a place in the chain
     -> chaincode response 500, TIER2 is not owed anything in chain PO-1796319020, so it has nothing to pass down
   refused, as it should be: the buyer registering Tier-1's obligation on Tier-1's behalf
     -> chaincode response 500, a buyer's obligation is the chain itself; only suppliers register downstream obligations
   refused, as it should be: Tier-1 passing down more than it is owed
     -> chaincode response 500, TIER1 is owed 100000000 paise in this chain and has already registered 0 for its suppliers; it cannot pass down 100000001 more
   PO-1796319020-2  Precision Castings owes Shree Forgings Rs 6,00,000  (registered, awaiting the buyer)
   refused, as it should be: Tier-2 approving the obligation it benefits from
     -> chaincode response 500, obligation PO-1796319020-2 can only be approved by ANCHOR, the tier above TIER1; caller is TIER2
   refused, as it should be: Tier-2 passing money down before its own place is approved
     -> chaincode response 500, TIER2's own place in chain PO-1796319020 has not been approved yet
   PO-1796319020-2  approved by Anchor Motors

== Tier-2 registers what it owes Tier-3; Tier-1, the tier above, approves
   PO-1796319020-3  Shree Forgings owes Raju Tooling Rs 2,50,000  (registered, awaiting Tier-1)
   refused, as it should be: the buyer approving in Tier-1's place
     -> chaincode response 500, obligation PO-1796319020-3 can only be approved by TIER1, the tier above TIER2; caller is ANCHOR
   PO-1796319020-3  approved by Precision Castings

== Section 43B(h) view for this chain, today (goods accepted 12 days ago)
   DUE_SOON    TIER2 owes TIER3 (MICRO)   Rs 2,50,000  2 day(s) left; TIER2 must pay or lose the deduction
   OK          TIER1 owes TIER2 (SMALL)   Rs 6,00,000  17 day(s) left
   NOT_COVERED ANCHOR owes TIER1 (MEDIUM)  Rs 10,00,000  creditor is a medium enterprise; 43B(h) does not apply

== The same view four days from now, if nothing is paid
   OVERDUE     TIER2 owes TIER3 (MICRO)   Rs 2,50,000  1 day(s) overdue; TIER2's deduction is disallowed until paid
   OK          TIER1 owes TIER2 (SMALL)   Rs 6,00,000  14 day(s) left
   NOT_COVERED ANCHOR owes TIER1 (MEDIUM)  Rs 10,00,000  creditor is a medium enterprise; 43B(h) does not apply

== Contract values are private to the orgs involved
   Tier-3 reads its own terms:   {"obligationId":"PO-1796319020-3","amount":25000000,"invoiceRef":"INV-T2-41"}
   refused, as it should be: the Switch org, not party to this chain, reading the same terms
     -> chaincode response 500, failed to read private terms:PO-1796319020-3: GET_STATE failed: transaction ID: 5a3a2768428312df4b8bee68d4e4a90532e2ef009fab029d5c400c60588cedf5: tx creator does not have read access permission on privateda...
   The Switch org can still see that the obligations exist and their dates (1871 bytes, no amounts or invoice references)

== The buyer releases one payment of Rs 10,00,000
   refused, as it should be: Tier-1 releasing the buyer's payment
     -> chaincode response 500, only ANCHOR, the buyer of chain PO-1796319020, can release its payment; caller is TIER1
   committed: transaction ee2a62e613a117875c183ff098298997bd265d1d68ee1cbb5f7c574a5a18ccef in block 183
   tier    party               bank   owed from above    passed down       credited
   Tier-1  Precision Castings  BANKA    Rs 10,00,000    Rs 6,00,000    Rs 4,00,000
   Tier-2  Shree Forgings      BANKB     Rs 6,00,000    Rs 2,50,000    Rs 3,50,000
   Tier-3  Raju Tooling        BANKA     Rs 2,50,000           Rs 0    Rs 2,50,000
   credits add up to Rs 10,00,000, all written by the one transaction above
   chain status after instructions: RELEASING; obligations remain unpaid until bank confirmations

== The buyer bank debits once; banks execute nonzero supplier transfers, then parties confirm them
   event ReleaseStarted from block 183: {"chainId":"PO-1796319020","creditedParties":["TIER1","TIER2","TIER3"],"paymentRef":"UTR1796319020"}
   buyer bank BANKA debited Rs 10,00,000 once (ref UTR1796319020)
   Precision Castings at BANKA  simulator credited Rs 4,00,000 (ref UTR1796319020-TIER1)
   TIER1 submitted bank confirmation as Precision Castings
   Shree Forgings at BANKB  simulator credited Rs 3,50,000 (ref UTR1796319020-TIER2)
   TIER2 submitted bank confirmation as Shree Forgings
   Raju Tooling at BANKA  simulator credited Rs 2,50,000 (ref UTR1796319020-TIER3)
   TIER3 submitted bank confirmation as Raju Tooling
   PO-1796319020-1  PAID after all bank confirmations
   PO-1796319020-2  PAID after all bank confirmations
   PO-1796319020-3  PAID after all bank confirmations

== A second release of the same chain
   refused, as it should be: the buyer releasing the same chain again
     -> chaincode response 500, duplicate: chain PO-1796319020 already has a release with payment UTR1796319020 (status RELEASED)
   nothing outstanding in this chain

Supply-chain demo complete.

== The same chain in SQL: an org inside the private collection (Bank B's database)
tables holding supplychain data:
   mychannel.supplychain
   mychannel.supplychain$$hscTerms
   mychannel.supplychain$$pscTerms
public obligations of PO-1796319020:
   PO-1796319020-1  level 1  ANCHOR -> TIER1  PAID
   PO-1796319020-2  level 2  TIER1 -> TIER2  PAID
   PO-1796319020-3  level 3  TIER2 -> TIER3  PAID

== The same chain in SQL: an org outside the collection (the Switch's database)
tables holding supplychain data:
   mychannel.supplychain
   mychannel.supplychain$$hscTerms
rows anywhere in the Switch's public supplychain table that mention an amount or invoice reference:
   0

Pillar 3 demo complete.