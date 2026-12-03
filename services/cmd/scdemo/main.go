// Command scdemo walks through a three-tier supply-chain payment on the live
// network, each party acting with its own identity:
//
//	Anchor Motors (buyer)      User1 of the Buyer org
//	Precision Castings, Tier-1 User2 of Bank A's org   (medium enterprise)
//	Shree Forgings, Tier-2     User2 of Bank B's org   (small enterprise)
//	Raju Tooling, Tier-3       User3 of Bank A's org   (micro enterprise)
//
// Suppliers do not run nodes: each holds a certificate issued under its bank.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"clearchain/services/internal/fabric"

	"github.com/hyperledger/fabric-gateway/pkg/client"
)

const (
	channel   = "mychannel"
	chaincode = "supplychain"
	day       = 86400
)

var release = true

var endorsers = client.WithEndorsingOrganizations("BuyerOrgMSP", "BankAOrgMSP", "BankBOrgMSP")

type actor struct {
	id, name string
	cl       *fabric.Client
	c        *client.Contract
}

func rupees(paise int64) string {
	if paise < 0 {
		return "(hidden)"
	}
	s := strconv.FormatInt(paise/100, 10)
	// Indian digit grouping: last three, then twos.
	if len(s) > 3 {
		head, tail := s[:len(s)-3], s[len(s)-3:]
		var parts []string
		for len(head) > 2 {
			parts = append([]string{head[len(head)-2:]}, parts...)
			head = head[:len(head)-2]
		}
		parts = append([]string{head}, parts...)
		s = strings.Join(parts, ",") + "," + tail
	}
	return "Rs " + s
}

func say(format string, a ...any) { fmt.Printf("\n== "+format+"\n", a...) }

// members are one identity from each org that takes part in the chain.
var members []*actor

// settle waits until every member org's peer returns the same answer to a
// query. A commit is confirmed by the submitter's own org first; the other
// orgs apply the same block a moment later, and the next party should not act
// on a view its own peer does not have yet.
func settle(fn string, args ...string) error {
	deadline := time.Now().Add(10 * time.Second)
	for {
		var first []byte
		same := true
		for i, m := range members {
			out, err := m.c.EvaluateTransaction(fn, args...)
			if err != nil {
				same = false
				break
			}
			if i == 0 {
				first = out
			} else if !bytes.Equal(first, out) {
				same = false
				break
			}
		}
		if same {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the member orgs did not converge on %s%v within 10s", fn, args)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// submit sends a transaction, with private terms if amount is positive.
func (a *actor) submit(fn string, amount int64, invoice string, args ...string) ([]byte, *client.Commit, error) {
	opts := []client.ProposalOption{client.WithArguments(args...), endorsers}
	if amount > 0 {
		terms, _ := json.Marshal(map[string]any{"amount": amount, "invoiceRef": invoice})
		opts = append(opts, client.WithTransient(map[string][]byte{"terms": terms}))
	}
	res, commit, err := a.c.SubmitAsync(fn, opts...)
	if err != nil {
		return nil, nil, err
	}
	st, err := commit.Status()
	if err != nil {
		return nil, nil, err
	}
	if !st.Successful {
		return nil, nil, fmt.Errorf("transaction %s failed validation: %s", st.TransactionID, st.Code)
	}
	return res, commit, nil
}

// expectRefusal checks that the contract rejects an action, and prints why.
func expectRefusal(what string, err error) error {
	if err == nil {
		return fmt.Errorf("%s should have been refused but was accepted", what)
	}
	reason := fabric.Describe(err)
	if i := strings.LastIndex(reason, "message:\""); i >= 0 {
		reason = strings.TrimSuffix(strings.TrimSpace(reason[i+9:]), "\"")
	}
	if len(reason) > 230 {
		reason = reason[:230] + "..."
	}
	fmt.Printf("   refused, as it should be: %s\n     -> %s\n", what, reason)
	return nil
}

func main() {
	bankURL := flag.String("banks", "http://localhost:9101", "bank systems base URL (empty to skip crediting)")
	flag.BoolVar(&release, "release", true, "release the buyer's payment; false leaves the chain open, so its 43B(h) deadlines stay live")
	flag.Parse()
	if err := run(*bankURL); err != nil {
		fmt.Fprintln(os.Stderr, "\nFAILED:", fabric.Describe(err))
		os.Exit(1)
	}
}

func run(bankURL string) error {
	connect := func(id, name, org, user string) (*actor, error) {
		cl, err := fabric.Connect(org, user, channel)
		if err != nil {
			return nil, err
		}
		return &actor{id: id, name: name, cl: cl, c: cl.Contract(chaincode)}, nil
	}
	buyer, err := connect("ANCHOR", "Anchor Motors", "buyer", "User1")
	if err != nil {
		return err
	}
	defer buyer.cl.Close()
	t1, err := connect("TIER1", "Precision Castings", "banka", "User2")
	if err != nil {
		return err
	}
	defer t1.cl.Close()
	t2, err := connect("TIER2", "Shree Forgings", "bankb", "User2")
	if err != nil {
		return err
	}
	defer t2.cl.Close()
	t3, err := connect("TIER3", "Raju Tooling", "banka", "User3")
	if err != nil {
		return err
	}
	defer t3.cl.Close()
	outsider, err := connect("", "the Switch org", "switch", "User1")
	if err != nil {
		return err
	}
	defer outsider.cl.Close()
	members = []*actor{buyer, t1, t2}

	say("Each party registers itself, with its own identity")
	acct := func(id string) string {
		sum := sha256.Sum256([]byte("account-of-" + id))
		return hex.EncodeToString(sum[:])
	}
	for _, p := range []struct {
		a                        *actor
		role, udyam, class, bank string
	}{
		{buyer, "BUYER", "", "", "BANKA"},
		{t1, "SUPPLIER", "UDYAM-MH-12-0000001", "MEDIUM", "BANKA"},
		{t2, "SUPPLIER", "UDYAM-MH-12-0000002", "SMALL", "BANKB"},
		{t3, "SUPPLIER", "UDYAM-MH-12-0000003", "MICRO", "BANKA"},
	} {
		_, _, err := p.a.submit("RegisterParty", 0, "", p.a.id, p.a.name, p.role, p.udyam, p.class, p.bank, acct(p.a.id))
		switch {
		case err == nil:
			fmt.Printf("   registered %-6s %-19s %-8s %-6s %s\n", p.a.id, p.a.name, p.role, p.class, p.udyam)
		case fabric.Mentions(err, "already registered"):
			fmt.Printf("   present    %-6s %s\n", p.a.id, p.a.name)
		default:
			return fmt.Errorf("register %s: %w", p.a.id, err)
		}
		if err := settle("GetParty", p.a.id); err != nil {
			return err
		}
	}

	now := time.Now().Unix()
	accepted := now - 12*day // goods were accepted 12 days ago
	run := strconv.FormatInt(now, 10)
	chain, paymentRef, ob1, ob2, ob3 := "PO-"+run, "UTR"+run, "PO-"+run+"-1", "PO-"+run+"-2", "PO-"+run+"-3"
	d := func(t int64) string { return strconv.FormatInt(t, 10) }

	say("The buyer opens chain %s: it owes Tier-1 %s", chain, rupees(100_000_000))
	if err := expectRefusal("Tier-1 opening a chain as if it were the buyer",
		third(t1.submit("CreateChain", 100, "INV-X", chain, ob1, "TIER2", d(accepted), "30", d(accepted+30*day)))); err != nil {
		return err
	}
	if _, _, err := buyer.submit("CreateChain", 100_000_000, "INV-ANCHOR-2291", chain, ob1, "TIER1", d(accepted), "30", d(accepted+30*day)); err != nil {
		return fmt.Errorf("create chain: %w", err)
	}
	if err := settle("GetChain", chain); err != nil {
		return err
	}
	fmt.Printf("   %s  %s owes %s %s  (active)\n", ob1, buyer.name, t1.name, rupees(100_000_000))

	say("Tier-1 registers what it owes Tier-2; the buyer, the tier above, approves")
	if err := expectRefusal("Tier-2 registering an obligation before it has a place in the chain",
		third(t2.submit("RegisterObligation", 25_000_000, "INV-T2-41", ob3, chain, "TIER3", d(accepted), "0", d(accepted+15*day)))); err != nil {
		return err
	}
	if err := expectRefusal("the buyer registering Tier-1's obligation on Tier-1's behalf",
		third(buyer.submit("RegisterObligation", 60_000_000, "INV-T1-907", ob2, chain, "TIER2", d(accepted), "30", d(accepted+30*day)))); err != nil {
		return err
	}
	if err := expectRefusal("Tier-1 passing down more than it is owed",
		third(t1.submit("RegisterObligation", 100_000_001, "INV-T1-907", ob2, chain, "TIER2", d(accepted), "30", d(accepted+30*day)))); err != nil {
		return err
	}
	if _, _, err := t1.submit("RegisterObligation", 60_000_000, "INV-T1-907", ob2, chain, "TIER2", d(accepted), "30", d(accepted+30*day)); err != nil {
		return fmt.Errorf("tier-1 register: %w", err)
	}
	if err := settle("GetChain", chain); err != nil {
		return err
	}
	fmt.Printf("   %s  %s owes %s %s  (registered, awaiting the buyer)\n", ob2, t1.name, t2.name, rupees(60_000_000))
	if err := expectRefusal("Tier-2 approving the obligation it benefits from", third(t2.submit("ApproveObligation", 0, "", ob2))); err != nil {
		return err
	}
	if err := expectRefusal("Tier-2 passing money down before its own place is approved",
		third(t2.submit("RegisterObligation", 25_000_000, "INV-T2-41", ob3, chain, "TIER3", d(accepted), "0", d(accepted+15*day)))); err != nil {
		return err
	}
	if _, _, err := buyer.submit("ApproveObligation", 0, "", ob2); err != nil {
		return fmt.Errorf("buyer approve: %w", err)
	}
	if err := settle("GetChain", chain); err != nil {
		return err
	}
	fmt.Printf("   %s  approved by %s\n", ob2, buyer.name)

	say("Tier-2 registers what it owes Tier-3; Tier-1, the tier above, approves")
	if _, _, err := t2.submit("RegisterObligation", 25_000_000, "INV-T2-41", ob3, chain, "TIER3", d(accepted), "0", d(accepted+15*day)); err != nil {
		return fmt.Errorf("tier-2 register: %w", err)
	}
	if err := settle("GetChain", chain); err != nil {
		return err
	}
	fmt.Printf("   %s  %s owes %s %s  (registered, awaiting Tier-1)\n", ob3, t2.name, t3.name, rupees(25_000_000))
	if err := expectRefusal("the buyer approving in Tier-1's place", third(buyer.submit("ApproveObligation", 0, "", ob3))); err != nil {
		return err
	}
	if _, _, err := t1.submit("ApproveObligation", 0, "", ob3); err != nil {
		return fmt.Errorf("tier-1 approve: %w", err)
	}
	if err := settle("GetChain", chain); err != nil {
		return err
	}
	fmt.Printf("   %s  approved by %s\n", ob3, t1.name)

	say("Section 43B(h) view for this chain, today (goods accepted 12 days ago)")
	if err := deadlineView(buyer, chain, now); err != nil {
		return err
	}
	say("The same view four days from now, if nothing is paid")
	if err := deadlineView(buyer, chain, now+4*day); err != nil {
		return err
	}

	say("Contract values are private to the orgs involved")
	raw, err := t3.c.EvaluateTransaction("GetTerms", ob3)
	if err != nil {
		return fmt.Errorf("tier-3 reading its own terms: %w", err)
	}
	fmt.Printf("   Tier-3 reads its own terms:   %s\n", raw)
	_, err = outsider.c.EvaluateTransaction("GetTerms", ob3)
	if err := expectRefusal("the Switch org, not party to this chain, reading the same terms", err); err != nil {
		return err
	}
	raw, err = outsider.c.EvaluateTransaction("GetChain", chain)
	if err != nil {
		return fmt.Errorf("outsider reading public chain: %w", err)
	}
	if strings.Contains(string(raw), "INV-") || strings.Contains(string(raw), "25000000") {
		return errors.New("the public record leaks an amount or invoice reference")
	}
	fmt.Printf("   The Switch org can still see that the obligations exist and their dates (%d bytes, no amounts or invoice references)\n", len(raw))

	if !release {
		fmt.Println()
		fmt.Println("Chain " + chain + " left open: its obligations stay on the 43B(h) deadline view.")
		return nil
	}

	say("The buyer releases one payment of %s", rupees(100_000_000))
	if err := expectRefusal("Tier-1 releasing the buyer's payment", third(t1.submit("ReleasePayment", 0, "", chain, paymentRef))); err != nil {
		return err
	}
	// Listen for the release instruction before submitting it.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events, closeEvents, err := fabric.Events(ctx, "buyer", channel, chaincode, false)
	if err != nil {
		return err
	}
	defer closeEvents()

	_, commit, err := buyer.submit("ReleasePayment", 0, "", chain, paymentRef)
	if err != nil {
		return fmt.Errorf("release: %w", err)
	}
	if err := settle("GetChain", chain); err != nil {
		return err
	}
	st, _ := commit.Status()
	fmt.Printf("   committed: transaction %s in block %d\n", st.TransactionID, st.BlockNumber)

	raw, err = buyer.c.EvaluateTransaction("GetRelease", chain)
	if err != nil {
		return fmt.Errorf("read release: %w", err)
	}
	var rel struct {
		Total   int64  `json:"total"`
		TxID    string `json:"txId"`
		Credits []struct {
			PartyID    string `json:"partyId"`
			Name       string `json:"name"`
			Level      int    `json:"level"`
			BankID     string `json:"bankId"`
			Received   int64  `json:"received"`
			PassedDown int64  `json:"passedDown"`
			Net        int64  `json:"net"`
		} `json:"credits"`
	}
	if err := json.Unmarshal(raw, &rel); err != nil {
		return err
	}
	raw, err = buyer.c.EvaluateTransaction("GetParty", "ANCHOR")
	if err != nil {
		return fmt.Errorf("read buyer bank: %w", err)
	}
	var buyerParty struct {
		BankID string `json:"bankId"`
	}
	if err := json.Unmarshal(raw, &buyerParty); err != nil {
		return err
	}
	if buyerParty.BankID == "" {
		return errors.New("buyer bank is missing from the party record")
	}
	fmt.Printf("   %-7s %-19s %-6s %14s %14s %14s\n", "tier", "party", "bank", "owed from above", "passed down", "credited")
	var sum int64
	for _, c := range rel.Credits {
		fmt.Printf("   Tier-%d  %-19s %-6s %14s %14s %14s\n", c.Level, c.Name, c.BankID, rupees(c.Received), rupees(c.PassedDown), rupees(c.Net))
		sum += c.Net
	}
	if sum != rel.Total || rel.TxID != st.TransactionID {
		return fmt.Errorf("split does not match the release: sum %d total %d", sum, rel.Total)
	}
	fmt.Printf("   credits add up to %s, all written by the one transaction above\n", rupees(sum))

	raw, err = buyer.c.EvaluateTransaction("GetChain", chain)
	if err != nil {
		return err
	}
	var view struct {
		Chain struct {
			Status string `json:"status"`
		} `json:"chain"`
		Obligations []struct {
			ObligationID string `json:"obligationId"`
			Status       string `json:"status"`
		} `json:"obligations"`
	}
	if err := json.Unmarshal(raw, &view); err != nil {
		return err
	}
	fmt.Printf("   chain status after instructions: %s; obligations remain unpaid until bank confirmations\n", view.Chain.Status)

	if bankURL != "" {
		say("The buyer bank debits once; banks execute nonzero supplier transfers, then parties confirm them")
		select {
		case ev := <-events:
			fmt.Printf("   event %s from block %d: %s\n", ev.EventName, ev.BlockNumber, ev.Payload)
		case <-time.After(15 * time.Second):
			return errors.New("release incomplete: no release-started event within 15s")
		}
		debitBody, _ := json.Marshal(map[string]any{"rrn": paymentRef, "amount": rel.Total, "payerBank": buyerParty.BankID})
		debitResp, err := http.Post(bankURL+"/bank/"+buyerParty.BankID+"/supplier-debit", "application/json", bytes.NewReader(debitBody))
		if err != nil {
			return fmt.Errorf("release incomplete: buyer debit: %w", err)
		}
		if debitResp.StatusCode < http.StatusOK || debitResp.StatusCode >= http.StatusMultipleChoices {
			debitResp.Body.Close()
			return fmt.Errorf("release incomplete: buyer debit returned HTTP %s", debitResp.Status)
		}
		debitResp.Body.Close()
		debitCheck, err := http.Get(bankURL + "/bank/" + buyerParty.BankID + "/payment/" + paymentRef)
		if err != nil {
			return fmt.Errorf("release incomplete: verify buyer debit: %w", err)
		}
		if debitCheck.StatusCode < http.StatusOK || debitCheck.StatusCode >= http.StatusMultipleChoices {
			debitCheck.Body.Close()
			return fmt.Errorf("release incomplete: verify buyer debit returned HTTP %s", debitCheck.Status)
		}
		var debitRecord struct {
			SupplierDebited bool  `json:"supplierDebited"`
			Amount          int64 `json:"amount"`
		}
		decodeErr := json.NewDecoder(debitCheck.Body).Decode(&debitRecord)
		debitCheck.Body.Close()
		if decodeErr != nil || !debitRecord.SupplierDebited || debitRecord.Amount != rel.Total {
			return fmt.Errorf("release incomplete: buyer bank did not record the expected debit (debited=%v amount=%d expected=%d)", debitRecord.SupplierDebited, debitRecord.Amount, rel.Total)
		}
		fmt.Printf("   buyer bank %s debited %s once (ref %s)\n", buyerParty.BankID, rupees(debitRecord.Amount), paymentRef)
		for _, c := range rel.Credits {
			creditor := map[string]*actor{"TIER1": t1, "TIER2": t2, "TIER3": t3}[c.PartyID]
			if creditor == nil {
				return fmt.Errorf("release incomplete: no signing identity for credited party %s", c.PartyID)
			}
			if c.Net == 0 {
				fmt.Printf("   %s at %-6s net is zero; no external transfer required\n", c.Name, c.BankID)
				continue
			}
			ref := paymentRef + "-" + c.PartyID
			body, _ := json.Marshal(map[string]any{"rrn": ref, "batchRef": paymentRef, "amount": c.Net, "payerBank": buyerParty.BankID, "payeeBank": c.BankID})
			resp, err := http.Post(bankURL+"/bank/"+c.BankID+"/supplier-credit", "application/json", bytes.NewReader(body))
			if err != nil {
				return fmt.Errorf("release incomplete: credit %s: %w", c.PartyID, err)
			}
			if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
				resp.Body.Close()
				return fmt.Errorf("release incomplete: credit %s returned HTTP %s", c.PartyID, resp.Status)
			}
			resp.Body.Close()
			check, err := http.Get(bankURL + "/bank/" + c.BankID + "/payment/" + ref)
			if err != nil {
				return fmt.Errorf("release incomplete: verify credit %s: %w", c.PartyID, err)
			}
			if check.StatusCode < http.StatusOK || check.StatusCode >= http.StatusMultipleChoices {
				check.Body.Close()
				return fmt.Errorf("release incomplete: verify credit %s returned HTTP %s", c.PartyID, check.Status)
			}
			var rec struct {
				SupplierCredited bool  `json:"supplierCredited"`
				Amount           int64 `json:"amount"`
			}
			decodeErr := json.NewDecoder(check.Body).Decode(&rec)
			check.Body.Close()
			if decodeErr != nil || !rec.SupplierCredited || rec.Amount != c.Net {
				return fmt.Errorf("release incomplete: bank did not confirm the expected credit for %s (credited=%v amount=%d expected=%d)", c.PartyID, rec.SupplierCredited, rec.Amount, c.Net)
			}
			fmt.Printf("   %s at %-6s simulator credited %s (ref %s)\n", c.Name, c.BankID, rupees(rec.Amount), ref)
			if _, _, err := creditor.submit("ConfirmCredit", 0, "", chain, c.PartyID); err != nil {
				return fmt.Errorf("release incomplete: record bank confirmation for %s: %w", c.PartyID, err)
			}
			if err := settle("GetChain", chain); err != nil {
				return fmt.Errorf("release incomplete: %w", err)
			}
			fmt.Printf("   %s submitted bank confirmation as %s\n", c.PartyID, creditor.name)
		}
		raw, err = buyer.c.EvaluateTransaction("GetChain", chain)
		if err != nil {
			return fmt.Errorf("release incomplete: read final chain state: %w", err)
		}
		if err := json.Unmarshal(raw, &view); err != nil {
			return err
		}
		if view.Chain.Status != "RELEASED" {
			return fmt.Errorf("release incomplete: chain %s remains %s", chain, view.Chain.Status)
		}
		for _, o := range view.Obligations {
			if o.Status != "PAID" {
				return fmt.Errorf("release incomplete: obligation %s remains %s", o.ObligationID, o.Status)
			}
			fmt.Printf("   %s  PAID after all bank confirmations\n", o.ObligationID)
		}
	} else {
		fmt.Printf("\nRelease incomplete: bank credits were skipped; chain %s remains %s and obligations are not paid.\n", chain, view.Chain.Status)
	}

	say("A second release of the same chain")
	if err := expectRefusal("the buyer releasing the same chain again", third(buyer.submit("ReleasePayment", 0, "", chain, paymentRef+"B"))); err != nil {
		return err
	}
	if err := deadlineView(buyer, chain, now); err != nil {
		return err
	}
	if bankURL == "" {
		fmt.Println("\nSupply-chain demo complete (release remains incomplete).")
	} else {
		fmt.Println("\nSupply-chain demo complete.")
	}
	return nil
}

func third(_ []byte, _ *client.Commit, err error) error { return err }

// deadlineView prints the Section 43B(h) view for one chain.
func deadlineView(a *actor, chain string, asOf int64) error {
	raw, err := a.c.EvaluateTransaction("DeadlineView", strconv.FormatInt(asOf, 10), "3")
	if err != nil {
		return fmt.Errorf("deadline view: %w", err)
	}
	var rows []struct {
		ObligationID    string `json:"obligationId"`
		ChainID         string `json:"chainId"`
		DebtorID        string `json:"debtorId"`
		CreditorID      string `json:"creditorId"`
		CreditorClass   string `json:"creditorClass"`
		DaysRemaining   int64  `json:"daysRemaining"`
		Flag            string `json:"flag"`
		DeductionAtRisk bool   `json:"deductionAtRisk"`
		Amount          int64  `json:"amount"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return err
	}
	n := 0
	for _, r := range rows {
		if r.ChainID != chain {
			continue
		}
		n++
		note := ""
		switch r.Flag {
		case "DUE_SOON":
			note = fmt.Sprintf("%d day(s) left; %s must pay or lose the deduction", r.DaysRemaining, r.DebtorID)
		case "OVERDUE":
			note = fmt.Sprintf("%d day(s) overdue; %s's deduction is disallowed until paid", -r.DaysRemaining, r.DebtorID)
		case "OK":
			note = fmt.Sprintf("%d day(s) left", r.DaysRemaining)
		case "NOT_COVERED":
			note = "creditor is a medium enterprise; 43B(h) does not apply"
		}
		fmt.Printf("   %-11s %s owes %s (%s) %13s  %s\n", r.Flag, r.DebtorID, r.CreditorID, r.CreditorClass, rupees(r.Amount), note)
	}
	if n == 0 {
		fmt.Println("   nothing outstanding in this chain")
	}
	return nil
}
