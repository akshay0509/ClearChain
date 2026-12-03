== The investigating authority registers the banks and the private channel it shares with each

   registered BANKA        case details shared only with the Investigator in caseBankA
   registered BANKB        case details shared only with the Investigator in caseBankB
   registered SPONSORBANK  case details shared only with the Investigator in caseSponsorBank

== The fraud: two customers are tricked into paying one mule account at Bank B
   victim 1 (Bank A) pays the mule Rs 60,000        RRN-V1-1796319139
   victim 2 (Sponsor Bank) pays the mule Rs 40,000  RRN-V2-1796319139
   the mule moves Rs 30,000 on to a second account at Bank A  RRN-ON-1796319139
   the mule account also holds Rs 25,000 of the holder's own money
   mule account at Bank B         balance    Rs 95,000   held         Rs 0   usable    Rs 95,000

== Each victim's bank files a complaint; the victim's details go only to the Investigator
   CMP-1796319139-1  filed by Bank A          lost Rs 60,000   case NCRP-1796319139-01
   CMP-1796319139-2  filed by Sponsor Bank    lost Rs 40,000   case NCRP-1796319139-02

== The receiving banks record where the money went
   Bank B recorded RRN-V1-1796319139 into its own customer's account
   Bank B recorded RRN-V2-1796319139 into its own customer's account
   Bank A recorded RRN-ON-1796319139 into its own customer's account
   trace of CMP-1796319139-1:
   RRN-V1-1796319139      BANKA       -> BANKB  victim money  Rs 60,000  moved on  Rs 30,000  can be held here  Rs 30,000
     RRN-ON-1796319139      BANKB       -> BANKA  victim money  Rs 30,000  moved on       Rs 0  can be held here  Rs 30,000

== Holds that are refused
   refused, as it should be: a hold with no legal provision
     -> hold refused: no legal provision cited
   refused, as it should be: a hold with no case reference
     -> hold refused: no case reference given
   refused, as it should be: freezing all Rs 60,000 victim 1 paid in, when half has moved on
     -> hold refused: only Rs 30000.00 of the victims' money from RRN-V1-1796319139 is still in that account, not Rs 60000.00
   refused, as it should be: a hold at Bank B endorsed by Bank A's peer instead of Bank B's
     -> a hold at BANKB must be endorsed by InvestigatorOrgMSP and BankBOrgMSP; BankAOrgMSP's peer is not party to it
   refused, as it should be: a hold endorsed by the Investigator alone, without the holding bank
     -> transaction failed validation: ENDORSEMENT_POLICY_FAILURE

== Targeted holds on exactly the disputed amounts, wherever the money now sits
   HOLD-1796319139-1  Rs 30,000 at BANKB  for CMP-1796319139-1 (BNSS-106, NCRP-1796319139-01)
   HOLD-1796319139-2  Rs 40,000 at BANKB  for CMP-1796319139-2 (BNSS-106, NCRP-1796319139-02)
   HOLD-1796319139-3  Rs 30,000 at BANKA  for CMP-1796319139-1 (BNSS-106, NCRP-1796319139-01)
   mule account at Bank B         balance    Rs 95,000   held    Rs 70,000   usable    Rs 25,000
   second account at Bank A       balance    Rs 30,000   held    Rs 30,000   usable         Rs 0
   a whole-account freeze would block all Rs 95,000; the targeted holds block Rs 70,000 and leave Rs 25,000 usable

== The mule account holder spends money that is not under hold
   pays Rs 20,000 to a shop: allowed
   tries to pay Rs 10,000 more: refused by Bank B (refused: only 500000 paise of this account is usable)

== A second, independent complaint about the same money
   CMP-1796319139-3 filed via the helpline, citing RRN-V1-1796319139; flagged as overlapping: [CMP-1796319139-1]
   refused, as it should be: a second hold on the same funds under the new complaint
     -> duplicate hold refused: Rs 30000.00 of the funds from RRN-V1-1796319139 are already held under HOLD-1796319139-1, leaving Rs 0.00 to hold

== Case details stay with the Investigator and the victim's bank
   Investigator reads CMP-1796319139-1: {"phone": "98xxxxxx01", "victim": "Arun Kumar", "account": "how the call went..."}
   Bank A       reads CMP-1796319139-1: {"phone": "98xxxxxx01", "victim": "Arun Kumar", "account": "how the call went..."}
   refused, as it should be: Bank B, which holds the mule account, reading victim 1's details
     -> case details are not available to this org: GET_STATE failed: transaction ID: 324c1693ae6198368136d44f1eb38b256f1bd45affdaacc2e90b32c6d85aa52a: tx creator does not have read access permission on privatedata in chaincodeN...

== Court order: Rs 50,000 is recovered from the mule account and shared by what each victim lost
   held Rs 70,000, recovered Rs 50,000, Rs 20,000 released back to the account holder
   complaint              victim bank          lost    held here        share
   CMP-1796319139-1       BANKA           Rs 60,000    Rs 30,000    Rs 30,000
   CMP-1796319139-2       SPONSORBANK     Rs 40,000    Rs 40,000    Rs 20,000
   BANKA credited its customer Rs 30,000 and confirmed it on the ledger
   SPONSORBANK credited its customer Rs 20,000 and confirmed it on the ledger

== A second order recovers what moved on to Bank A
   Rs 30,000 recovered from the second account and repaid to victim 1

== Where everyone ends up
   CMP-1796319139-1  lost Rs 60,000, recovered Rs 60,000, still held Rs 0
   CMP-1796319139-2  lost Rs 40,000, recovered Rs 20,000, still held Rs 0
   ORD-1796319139-1  COMPLETE
   ORD-1796319139-2  COMPLETE
   victim 1 at Bank A             balance  Rs 1,00,000   held         Rs 0   usable  Rs 1,00,000
   victim 2 at Sponsor Bank       balance    Rs 80,000   held         Rs 0   usable    Rs 80,000
   mule account at Bank B         balance    Rs 25,000   held         Rs 0   usable    Rs 25,000

RUN=1796319139
Fraud-recovery demo complete.

== The holds in SQL, in Bank B's own database
   HOLD-1796319139-1  CMP-1796319139-1  Rs 30000.00  BNSS-106  DISBURSED
   HOLD-1796319139-2  CMP-1796319139-2  Rs 40000.00  BNSS-106  DISBURSED
   HOLD-1796319139-3  CMP-1796319139-1  Rs 30000.00  BNSS-106  DISBURSED

== What Bank B's database holds of the victims' case details
tables:
   mychannel.fraudhold
   mychannel.fraudhold$$hcaseBankA
   mychannel.fraudhold$$hcaseSponsorBank
rows in Bank B's fraudhold tables that mention either victim's name:
   0

Pillar 4 demo complete.