// Command bankadapter connects the banks' own systems to the ledger. In a real
// deployment each bank runs its own; here one process plays that part for all
// three, using each bank org's own identity for that bank's actions.
//
// For every bank: when its core system applies a credit, the adapter confirms
// that credit on the settlement chaincode, as the payee bank's org.
//
// For the sponsor bank, which holds the aggregator's escrow and float, it also:
//   - pays the merchant from the float as soon as a payout is committed,
//   - funds the float, and
//   - runs the settlement cycle that repays the float from escrow.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"clearchain/services/internal/fabric"

	"github.com/hyperledger/fabric-gateway/pkg/client"
)

const chaincode = "settlement"

// bankOrg says which org speaks for each bank.
var bankOrg = map[string]string{"BANKA": "banka", "BANKB": "bankb", "SPONSORBANK": "sponsorbank"}

type credit struct {
	Bank   string `json:"bank"`
	RRN    string `json:"rrn"`
	Amount int64  `json:"amount"`
	at     time.Time
}

type creditJournalEntry struct {
	Bank     string `json:"bank"`
	RRN      string `json:"rrn"`
	Amount   int64  `json:"amount"`
	Returned bool   `json:"returned"`
}

type bankPaymentState struct {
	Credited         bool  `json:"credited"`
	Returned         bool  `json:"returned"`
	SupplierCredited bool  `json:"supplierCredited"`
	Amount           int64 `json:"amount"`
}

func validCreditRRN(v string) bool {
	if len(v) < 6 || len(v) > 40 {
		return false
	}
	for _, r := range v {
		if !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

type adapter struct {
	banks     string
	contracts map[string]*client.Contract // by bank

	credits        chan credit
	creditMu       sync.Mutex
	creditInFlight map[string]bool
	creditDone     map[string]bool

	confirmed   atomic.Int64
	confirmFail atomic.Int64
	confirmDup  atomic.Int64
	paidOut     atomic.Int64
	payoutFail  atomic.Int64

	mu         sync.Mutex
	creditAt   map[string]time.Time // sponsor-bank credits awaiting payout, by RRN
	toPayMs    []float64            // escrow credit applied -> merchant paid, milliseconds
	unsettled  []string             // RRNs paid from the float and not yet reimbursed
	lastCycles []json.RawMessage
}

func (a *adapter) payMerchant(ctx context.Context, rrn string, amount int64) error {
	body, err := json.Marshal(struct {
		RRN    string `json:"rrn"`
		Amount int64  `json:"amount"`
	}{RRN: rrn, Amount: amount})
	if err != nil {
		return fmt.Errorf("encode payout request: %w", err)
	}

	client := &http.Client{Timeout: 10 * time.Second}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.banks+"/bank/SPONSORBANK/payout", bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("create payout request: %w", err)
		}
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
				return nil
			}
			lastErr = fmt.Errorf("bank returned %s", resp.Status)
			if resp.StatusCode < http.StatusInternalServerError && resp.StatusCode != http.StatusTooManyRequests {
				return lastErr
			}
		} else {
			lastErr = err
		}

		if attempt < 2 {
			timer := time.NewTimer(time.Duration(attempt+1) * 200 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	return fmt.Errorf("payout failed after 3 attempts: %w", lastErr)
}

func (a *adapter) enqueueCredit(ctx context.Context, c credit) {
	key := c.Bank + "\x00" + c.RRN
	a.creditMu.Lock()
	if a.creditInFlight[key] || a.creditDone[key] {
		a.creditMu.Unlock()
		return
	}
	a.creditInFlight[key] = true
	a.creditMu.Unlock()
	select {
	case a.credits <- c:
	case <-ctx.Done():
		a.creditMu.Lock()
		delete(a.creditInFlight, key)
		a.creditMu.Unlock()
	}
}

func (a *adapter) finishCredit(c credit, done bool) {
	a.creditMu.Lock()
	key := c.Bank + "\x00" + c.RRN
	delete(a.creditInFlight, key)
	if done {
		a.creditDone[key] = true
	}
	a.creditMu.Unlock()
}

func (a *adapter) returnCredit(ctx context.Context, c credit) error {
	body, err := json.Marshal(map[string]any{"rrn": c.RRN, "amount": c.Amount})
	if err != nil {
		return fmt.Errorf("encode return for %s: %w", c.RRN, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		a.banks+"/bank/"+c.Bank+"/return", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create return request for %s: %w", c.RRN, err)
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("bank returned %s while returning credit %s", resp.Status, c.RRN)
	}
	return nil
}

// confirmWorker does not discard an applied bank credit. It keeps retrying
// until the ledger confirms it, or returns it when the ledger already reversed
// the payment. The bank's credit journal is replayed after an adapter restart.
func (a *adapter) confirmWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case c := <-a.credits:
			contract := a.contracts[c.Bank]
			delay := 500 * time.Millisecond
			for attempt := 1; ctx.Err() == nil; attempt++ {
				_, _, err := fabric.SubmitRetry(contract, 5, "ConfirmCredit", c.RRN)
				switch {
				case err == nil:
					a.confirmed.Add(1)
					a.finishCredit(c, true)
					attempt = 0
				case fabric.Mentions(err, "duplicate"):
					a.confirmDup.Add(1)
					a.finishCredit(c, true)
					attempt = 0
				case fabric.Mentions(err, "auto-reversed"):
					if returnErr := a.returnCredit(ctx, c); returnErr == nil {
						a.finishCredit(c, true)
						attempt = 0
					} else {
						a.confirmFail.Add(1)
						log.Printf("bankadapter: %s credit %s must be returned but return failed: %v", c.Bank, c.RRN, returnErr)
					}
				default:
					a.confirmFail.Add(1)
					if attempt == 1 || attempt%20 == 0 {
						log.Printf("bankadapter: %s could not confirm %s after %d attempts: %s", c.Bank, c.RRN, attempt, fabric.Describe(err))
					}
				}
				if attempt == 0 || ctx.Err() != nil {
					break
				}
				timer := time.NewTimer(delay)
				select {
				case <-ctx.Done():
					timer.Stop()
				case <-timer.C:
				}
				if delay < 30*time.Second {
					delay *= 2
					if delay > 30*time.Second {
						delay = 30 * time.Second
					}
				}
			}
		}
	}
}

func (a *adapter) reconcileCredits(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.banks+"/admin/credits", nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("bank simulator returned %s for credit journal", resp.Status)
	}
	var credits []creditJournalEntry
	if err := json.NewDecoder(resp.Body).Decode(&credits); err != nil {
		return fmt.Errorf("decode bank credit journal: %w", err)
	}
	for _, row := range credits {
		if row.Returned || a.contracts[row.Bank] == nil || row.RRN == "" || row.Amount <= 0 {
			continue
		}
		a.enqueueCredit(ctx, credit{Bank: row.Bank, RRN: row.RRN, Amount: row.Amount, at: time.Now()})
	}
	return nil
}

func (a *adapter) verifyCredit(ctx context.Context, c credit) (bool, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		a.banks+"/bank/"+c.Bank+"/payment/"+c.RRN, nil)
	if err != nil {
		return false, false, err
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return false, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return false, false, fmt.Errorf("bank simulator returned %s for credit lookup", resp.Status)
	}
	var payment bankPaymentState
	if err := json.NewDecoder(resp.Body).Decode(&payment); err != nil {
		return false, false, fmt.Errorf("decode bank payment %s: %w", c.RRN, err)
	}
	if payment.Amount != 0 && payment.Amount != c.Amount {
		return false, false, fmt.Errorf("credit amount for %s does not match the bank record", c.RRN)
	}
	return payment.Credited && !payment.SupplierCredited, payment.Returned, nil
}

func (a *adapter) processPayout(ctx context.Context, rrn string, amount int64) {
	for ctx.Err() == nil {
		raw, err := a.contracts["SPONSORBANK"].EvaluateTransaction("GetPayout", rrn)
		if err == nil {
			var current struct {
				Reimbursed bool `json:"reimbursed"`
			}
			if err = json.Unmarshal(raw, &current); err == nil {
				if current.Reimbursed {
					return
				}
				err = a.payMerchant(ctx, rrn, amount)
				if err == nil {
					done := time.Now()
					a.paidOut.Add(1)
					a.mu.Lock()
					if t, ok := a.creditAt[rrn]; ok {
						a.toPayMs = append(a.toPayMs, float64(done.Sub(t).Microseconds())/1000)
						delete(a.creditAt, rrn)
					}
					a.unsettled = append(a.unsettled, rrn)
					a.mu.Unlock()
					return
				}
			}
		}

		a.payoutFail.Add(1)
		log.Printf("bankadapter: float payout for %s will be retried: %v", rrn, err)
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// payouts follows committed merchant payouts and moves the money: the sponsor
// bank credits the merchant from the float account it holds.
func (a *adapter) payouts(ctx context.Context, channel string) error {
	events, closeFn, err := fabric.Events(ctx, "sponsorbank", channel, chaincode, true)
	if err != nil {
		return err
	}
	go func() {
		defer closeFn()
		for ev := range events {
			if ev.EventName != "MerchantPaidOut" {
				continue
			}
			var p struct {
				RRN            string `json:"rrn"`
				MerchantID     string `json:"merchantId"`
				MerchantAmount int64  `json:"merchantAmount"`
			}
			if err := json.Unmarshal(ev.Payload, &p); err != nil {
				log.Printf("bankadapter: invalid payout event in block %d: %v", ev.BlockNumber, err)
				continue
			}
			go a.processPayout(ctx, p.RRN, p.MerchantAmount)
		}
	}()
	return nil
}

// runCycle repays the float for everything paid out since the last cycle.
func (a *adapter) runCycle(cycleID string) ([]json.RawMessage, error) {
	a.mu.Lock()
	rrns := a.unsettled
	a.unsettled = nil
	a.mu.Unlock()
	var out []json.RawMessage
	for i := 0; len(rrns) > 0; i++ {
		n := min(len(rrns), 100)
		batch, _ := json.Marshal(rrns[:n])
		res, _, err := fabric.SubmitRetry(a.contracts["SPONSORBANK"], 8, "ReimburseFloat", fmt.Sprintf("%s-%d", cycleID, i+1), string(batch))
		if err != nil {
			a.mu.Lock()
			a.unsettled = append(rrns, a.unsettled...)
			a.mu.Unlock()
			return out, err
		}
		out = append(out, res)
		rrns = rrns[n:]
	}
	a.mu.Lock()
	a.lastCycles = out
	a.mu.Unlock()
	return out, nil
}

func main() {
	addr := flag.String("addr", ":9103", "listen address")
	banks := flag.String("banks", "http://localhost:9101", "bank systems base URL")
	channel := flag.String("channel", "mychannel", "channel name")
	workers := flag.Int("workers", 32, "concurrent confirmations")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	a := &adapter{banks: *banks, contracts: map[string]*client.Contract{}, credits: make(chan credit, 200000),
		creditInFlight: map[string]bool{}, creditDone: map[string]bool{}, creditAt: map[string]time.Time{}}
	for bank, org := range bankOrg {
		cl, err := fabric.Connect(org, "User1", *channel)
		if err != nil {
			log.Fatalf("bankadapter: %v", err)
		}
		defer cl.Close()
		a.contracts[bank] = cl.Contract(chaincode)
	}
	for i := 0; i < *workers; i++ {
		go a.confirmWorker(ctx)
	}
	if err := a.payouts(ctx, *channel); err != nil {
		log.Fatalf("bankadapter: %v", err)
	}
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			if err := a.reconcileCredits(ctx); err != nil && ctx.Err() == nil {
				log.Printf("bankadapter: credit journal reconciliation failed: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	mux := http.NewServeMux()
	// The bank's core system reports a credit it has applied.
	mux.HandleFunc("POST /credited", func(w http.ResponseWriter, r *http.Request) {
		var c credit
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil || !validCreditRRN(c.RRN) || a.contracts[c.Bank] == nil || c.Amount <= 0 {
			http.Error(w, "bank and rrn required", http.StatusBadRequest)
			return
		}
		checkCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		credited, returned, err := a.verifyCredit(checkCtx, c)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		if !credited {
			http.Error(w, "bank has not applied this credit", http.StatusConflict)
			return
		}
		if returned {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		c.at = time.Now()
		if c.Bank == "SPONSORBANK" {
			a.mu.Lock()
			a.creditAt[c.RRN] = c.at
			a.mu.Unlock()
		}
		a.enqueueCredit(r.Context(), c)
		w.WriteHeader(http.StatusAccepted)
	})
	// The sponsor bank records money the aggregator has placed in the float.
	mux.HandleFunc("POST /float/fund", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Amount int64  `json:"amount"`
			Ref    string `json:"ref"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "amount and ref required", http.StatusBadRequest)
			return
		}
		res, err := a.contracts["SPONSORBANK"].SubmitTransaction("FundFloat", strconv.FormatInt(body.Amount, 10), body.Ref)
		if err != nil {
			http.Error(w, fabric.Describe(err), http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(res)
	})
	// The aggregator's normal settlement cycle: escrow funds are released and the float is repaid.
	mux.HandleFunc("POST /cycle", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			CycleID string `json:"cycleId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.CycleID == "" {
			http.Error(w, "cycleId required", http.StatusBadRequest)
			return
		}
		res, err := a.runCycle(body.CycleID)
		if err != nil {
			http.Error(w, fabric.Describe(err), http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(res)
	})
	mux.HandleFunc("GET /state", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		d := append([]float64(nil), a.toPayMs...)
		unsettled := len(a.unsettled)
		awaiting := len(a.creditAt)
		a.mu.Unlock()
		sort.Float64s(d)
		pct := func(p float64) float64 {
			if len(d) == 0 {
				return 0
			}
			return d[int(float64(len(d)-1)*p)]
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		json.NewEncoder(w).Encode(map[string]any{
			"creditsConfirmed":     a.confirmed.Load(),
			"confirmationsFailed":  a.confirmFail.Load(),
			"repeatCreditsIgnored": a.confirmDup.Load(),
			"waitingToConfirm":     len(a.credits),
			"merchantsPaid":        a.paidOut.Load(),
			"payoutFailures":       a.payoutFail.Load(),
			"escrowAwaitingPayout": awaiting,
			"paidAwaitingCycle":    unsettled,
			// From the escrow credit landing at the sponsor bank to the merchant being paid.
			"creditToMerchantPaidMs": map[string]any{"samples": len(d), "p50": pct(0.50), "p95": pct(0.95), "max": pct(1)},
		})
	})
	srv := &http.Server{Addr: *addr, Handler: mux}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	log.Printf("bank adapter listening on %s for BANKA, BANKB and SPONSORBANK", *addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
