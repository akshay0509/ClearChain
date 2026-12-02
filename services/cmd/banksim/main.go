// Command banksim stands in for the core banking systems of the banks on the
// network. Each bank answers debit, credit and reversal requests, and can be
// switched between healthy and degraded behaviour to rehearse an outage.
//
// It also keeps a per-payment record of what each bank actually did, so a demo
// can show that a payment declined by the switch was never debited.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"sort"
	"sync"
	"time"
)

// behaviour is how a bank responds while in a given mode.
type behaviour struct {
	MinLatencyMs int     `json:"minLatencyMs"`
	MaxLatencyMs int     `json:"maxLatencyMs"`
	HangRate     float64 `json:"hangRate"` // share of requests that never answer in time
	FailRate     float64 `json:"failRate"` // share of requests answered with an error
}

var presets = map[string]behaviour{
	"healthy":  {MinLatencyMs: 20, MaxLatencyMs: 90, HangRate: 0, FailRate: 0.002},
	"degraded": {MinLatencyMs: 1200, MaxLatencyMs: 2800, HangRate: 0.30, FailRate: 0.10},
	"down":     {MinLatencyMs: 0, MaxLatencyMs: 0, HangRate: 1, FailRate: 0},
}

type entry struct {
	Debited          bool   `json:"debited"`
	Credited         bool   `json:"credited"`
	Reversed         bool   `json:"reversed"`
	Returned         bool   `json:"returned"`
	SupplierDebited  bool   `json:"supplierDebited"`
	SupplierCredited bool   `json:"supplierCredited"`
	BatchRef         string `json:"batchRef,omitempty"`
	// PaidOut: the bank paid this amount out of the settlement float it holds.
	PaidOut       bool  `json:"paidOut"`
	PaidOutAmount int64 `json:"paidOutAmount,omitempty"`
	Amount        int64 `json:"amount"`
}

type paymentIntent struct {
	PayerBank  string
	PayeeBank  string
	Amount     int64
	MerchantID string
}

type supplierRelease struct {
	PayerBank string
	Amount    int64
	Credited  int64
}

type supplierCreditIntent struct {
	BatchRef  string
	PayerBank string
	PayeeBank string
	Amount    int64
}

type creditNotice struct {
	Bank     string `json:"bank"`
	RRN      string `json:"rrn"`
	Amount   int64  `json:"amount"`
	Returned bool   `json:"returned"`
}

type bank struct {
	mu       sync.Mutex
	Mode     string
	payments map[string]*entry // by RRN
	requests int
}

type server struct {
	mu    sync.RWMutex
	banks map[string]*bank
	hang  time.Duration
	// notify, if set, is told about every credit a bank applies, the way a core
	// banking system tells the bank's own channels that money has landed.
	notify           string
	accts            accounts
	intents          map[string]paymentIntent // one idempotency key across all simulated banks
	intentLocks      map[string]*sync.Mutex
	supplierReleases map[string]*supplierRelease
	supplierCredits  map[string]supplierCreditIntent
}

func (s *server) bank(id string) *bank {
	s.mu.RLock()
	b := s.banks[id]
	s.mu.RUnlock()
	return b
}

type payReq struct {
	RRN        string `json:"rrn"`
	Amount     int64  `json:"amount"` // paise
	PayerBank  string `json:"payerBank"`
	PayeeBank  string `json:"payeeBank"`
	MerchantID string `json:"merchantId"`
	BatchRef   string `json:"batchRef,omitempty"`
}

func validRRN(v string) bool {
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

func validBankID(v string) bool {
	return v == "BANKA" || v == "BANKB" || v == "SPONSORBANK"
}

func (s *server) lockPayment(rrn string) func() {
	s.mu.Lock()
	if s.intentLocks == nil {
		s.intentLocks = map[string]*sync.Mutex{}
	}
	lock := s.intentLocks[rrn]
	if lock == nil {
		lock = &sync.Mutex{}
		s.intentLocks[rrn] = lock
	}
	s.mu.Unlock()
	lock.Lock()
	return lock.Unlock
}

func (s *server) handleOp(w http.ResponseWriter, r *http.Request) {
	b := s.bank(r.PathValue("bank"))
	op := r.PathValue("op")
	if b == nil || (op != "debit" && op != "credit" && op != "reverse" && op != "return" &&
		op != "payout" && op != "supplier-debit" && op != "supplier-credit") {
		http.Error(w, "unknown bank or operation", http.StatusNotFound)
		return
	}
	var req payReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !validRRN(req.RRN) || req.Amount <= 0 {
		http.Error(w, "a valid RRN and positive amount are required", http.StatusBadRequest)
		return
	}
	if op == "supplier-credit" && !validRRN(req.BatchRef) {
		http.Error(w, "supplier credit requires a valid batchRef", http.StatusBadRequest)
		return
	}
	var unlockBatch func()
	if op == "supplier-debit" {
		unlockBatch = s.lockPayment("supply-chain:" + req.RRN)
	} else if op == "supplier-credit" {
		unlockBatch = s.lockPayment("supply-chain:" + req.BatchRef)
	}
	if unlockBatch != nil {
		defer unlockBatch()
	}
	unlockPayment := s.lockPayment(req.RRN)
	defer unlockPayment()
	bankID := r.PathValue("bank")
	if err := s.validatePaymentOperation(bankID, op, req); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	b.mu.Lock()
	beh := presets[b.Mode]
	b.requests++
	if existing := b.payments[req.RRN]; existing != nil && op != "payout" &&
		existing.Amount > 0 && existing.Amount != req.Amount {
		b.mu.Unlock()
		http.Error(w, "RRN already exists with a different amount", http.StatusConflict)
		return
	}
	if existing := b.payments[req.RRN]; existing != nil {
		if op == "supplier-debit" && (existing.Debited || existing.Credited || existing.Reversed ||
			existing.Returned || existing.PaidOut || existing.SupplierCredited) {
			b.mu.Unlock()
			http.Error(w, "RRN is already used by another bank operation", http.StatusConflict)
			return
		}
		if op == "supplier-credit" && (existing.Debited || (existing.Credited && !existing.SupplierCredited) ||
			existing.Reversed || existing.Returned || existing.PaidOut || existing.SupplierDebited) {
			b.mu.Unlock()
			http.Error(w, "RRN is already used by another bank operation", http.StatusConflict)
			return
		}
		if op != "supplier-credit" && existing.SupplierCredited {
			b.mu.Unlock()
			http.Error(w, "RRN is already used by a supply-chain credit", http.StatusConflict)
			return
		}
		if op != "supplier-debit" && existing.SupplierDebited {
			b.mu.Unlock()
			http.Error(w, "RRN is already used by a supply-chain debit", http.StatusConflict)
			return
		}
		switch op {
		case "debit":
			if existing.Debited {
				b.mu.Unlock()
				writeJSON(w, map[string]string{"status": "OK", "rrn": req.RRN, "idempotent": "true"})
				return
			}
		case "credit":
			if existing.Credited {
				b.mu.Unlock()
				s.notifyCredit(bankID, req)
				writeJSON(w, map[string]string{"status": "OK", "rrn": req.RRN, "idempotent": "true"})
				return
			}
		case "reverse":
			if existing.Reversed {
				b.mu.Unlock()
				writeJSON(w, map[string]string{"status": "OK", "rrn": req.RRN, "idempotent": "true"})
				return
			}
		case "return":
			if existing.Returned {
				b.mu.Unlock()
				writeJSON(w, map[string]string{"status": "OK", "rrn": req.RRN, "idempotent": "true"})
				return
			}
		case "payout":
			if existing.PaidOut {
				if existing.PaidOutAmount != req.Amount {
					b.mu.Unlock()
					http.Error(w, "RRN already paid out with a different amount", http.StatusConflict)
					return
				}
				b.mu.Unlock()
				writeJSON(w, map[string]string{"status": "OK", "rrn": req.RRN, "idempotent": "true"})
				return
			}
		case "supplier-credit":
			if existing.SupplierCredited && existing.BatchRef == req.BatchRef {
				b.mu.Unlock()
				writeJSON(w, map[string]string{"status": "OK", "rrn": req.RRN, "idempotent": "true"})
				return
			}
		case "supplier-debit":
			if existing.SupplierDebited {
				b.mu.Unlock()
				writeJSON(w, map[string]string{"status": "OK", "rrn": req.RRN, "idempotent": "true"})
				return
			}
		}
	}
	b.mu.Unlock()

	// Reversals and float payouts are the bank's own bookkeeping and always go through.
	if op == "debit" || op == "credit" {
		if rand.Float64() < beh.HangRate {
			select {
			case <-time.After(s.hang):
			case <-r.Context().Done():
			}
			http.Error(w, "timeout", http.StatusGatewayTimeout)
			return
		}
		lat := beh.MinLatencyMs
		if beh.MaxLatencyMs > beh.MinLatencyMs {
			lat += rand.Intn(beh.MaxLatencyMs - beh.MinLatencyMs)
		}
		time.Sleep(time.Duration(lat) * time.Millisecond)
		if rand.Float64() < beh.FailRate {
			http.Error(w, "core banking error", http.StatusBadGateway)
			return
		}
	}

	b.mu.Lock()
	e := b.payments[req.RRN]
	if e == nil {
		e = &entry{}
		b.payments[req.RRN] = e
	}
	switch op {
	case "debit":
		e.Debited = true
	case "credit":
		e.Credited = true
	case "reverse":
		e.Reversed = true
	case "return":
		e.Returned = true
	case "payout":
		e.PaidOut = true
		e.PaidOutAmount = req.Amount
	case "supplier-debit":
		e.SupplierDebited = true
	case "supplier-credit":
		e.SupplierCredited = true
		e.BatchRef = req.BatchRef
	}
	if req.Amount > 0 && op != "payout" {
		e.Amount = req.Amount
	}
	b.mu.Unlock()
	if op == "credit" {
		s.notifyCredit(bankID, req)
	}
	writeJSON(w, map[string]string{"status": "OK", "rrn": req.RRN})
}

func (s *server) validatePaymentOperation(bankID, op string, req payReq) error {
	if op == "payout" {
		if bankID != "SPONSORBANK" {
			return fmt.Errorf("float payout must be recorded by SPONSORBANK")
		}
		return nil
	}
	if op == "supplier-debit" {
		if !validBankID(req.PayerBank) || bankID != req.PayerBank || req.PayeeBank != "" {
			return fmt.Errorf("supply-chain debit must identify this supported payer bank and no single payee bank")
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if prior := s.supplierReleases[req.RRN]; prior != nil {
			if prior.PayerBank != req.PayerBank || prior.Amount != req.Amount {
				return fmt.Errorf("payment reference is already reserved for a different supply-chain release")
			}
			return nil
		}
		if _, exists := s.intents[req.RRN]; exists {
			return fmt.Errorf("RRN is already reserved for a regular payment")
		}
		if _, exists := s.supplierCredits[req.RRN]; exists {
			return fmt.Errorf("RRN is already reserved for a supplier credit")
		}
		payer := s.banks[bankID]
		payer.mu.Lock()
		existing := payer.payments[req.RRN]
		conflict := existing != nil && !existing.SupplierDebited
		payer.mu.Unlock()
		if conflict {
			return fmt.Errorf("RRN is already used by another bank operation")
		}
		if s.supplierReleases == nil {
			s.supplierReleases = map[string]*supplierRelease{}
		}
		s.supplierReleases[req.RRN] = &supplierRelease{PayerBank: req.PayerBank, Amount: req.Amount}
		return nil
	}
	if op == "supplier-credit" {
		if !validBankID(req.PayerBank) || !validBankID(req.PayeeBank) ||
			req.PayeeBank != bankID || !validRRN(req.BatchRef) {
			return fmt.Errorf("supplier credit must identify a supported payer bank and this payee bank")
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		release := s.supplierReleases[req.BatchRef]
		if release == nil || release.PayerBank != req.PayerBank {
			return fmt.Errorf("supplier credit has no matching buyer-bank debit")
		}
		if _, exists := s.supplierReleases[req.RRN]; exists {
			return fmt.Errorf("supplier credit RRN cannot equal a release payment reference")
		}
		if _, exists := s.intents[req.RRN]; exists {
			return fmt.Errorf("RRN is already reserved for a regular payment")
		}
		if prior, exists := s.supplierCredits[req.RRN]; exists {
			if prior.BatchRef != req.BatchRef || prior.PayerBank != req.PayerBank ||
				prior.PayeeBank != bankID || prior.Amount != req.Amount {
				return fmt.Errorf("RRN is already reserved for a different supplier credit")
			}
			return nil
		}
		payee := s.banks[bankID]
		payee.mu.Lock()
		existing := payee.payments[req.RRN]
		if existing != nil && existing.SupplierCredited && existing.BatchRef == req.BatchRef && existing.Amount == req.Amount {
			payee.mu.Unlock()
			return nil
		}
		conflict := existing != nil && (existing.Debited || existing.Credited || existing.Reversed ||
			existing.Returned || existing.PaidOut || existing.SupplierDebited || existing.SupplierCredited)
		payee.mu.Unlock()
		if conflict {
			return fmt.Errorf("RRN is already used by another bank operation")
		}
		if req.Amount > release.Amount-release.Credited {
			return fmt.Errorf("supply-chain credits exceed the buyer-bank debit")
		}
		release.Credited += req.Amount
		if s.supplierCredits == nil {
			s.supplierCredits = map[string]supplierCreditIntent{}
		}
		s.supplierCredits[req.RRN] = supplierCreditIntent{
			BatchRef: req.BatchRef, PayerBank: req.PayerBank, PayeeBank: bankID, Amount: req.Amount,
		}
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	intent, exists := s.intents[req.RRN]
	switch op {
	case "debit":
		if !validBankID(req.PayerBank) || !validBankID(req.PayeeBank) || req.PayerBank == req.PayeeBank ||
			req.PayerBank != bankID {
			return fmt.Errorf("debit request must identify its payer and a different payee bank")
		}
		if s.supplierReleases[req.RRN] != nil {
			return fmt.Errorf("RRN is already reserved for a supply-chain release")
		}
		if _, exists := s.supplierCredits[req.RRN]; exists {
			return fmt.Errorf("RRN is already reserved for a supplier credit")
		}
		if exists {
			if intent.PayerBank != req.PayerBank || intent.PayeeBank != req.PayeeBank ||
				intent.Amount != req.Amount || intent.MerchantID != req.MerchantID {
				return fmt.Errorf("RRN is already reserved for a different payment")
			}
			return nil
		}
		s.intents[req.RRN] = paymentIntent{
			PayerBank: req.PayerBank, PayeeBank: req.PayeeBank, Amount: req.Amount, MerchantID: req.MerchantID,
		}
	case "credit":
		if !exists || intent.PayerBank != req.PayerBank || intent.PayeeBank != req.PayeeBank ||
			intent.Amount != req.Amount || intent.MerchantID != req.MerchantID || req.PayeeBank != bankID {
			return fmt.Errorf("credit does not match a recorded debit for this RRN")
		}
		payer := s.banks[intent.PayerBank]
		if payer == nil {
			return fmt.Errorf("payer bank is not configured")
		}
		payer.mu.Lock()
		debited := payer.payments[req.RRN] != nil && payer.payments[req.RRN].Debited
		payer.mu.Unlock()
		if !debited {
			return fmt.Errorf("payer debit is not recorded")
		}
	case "reverse":
		if !exists || intent.PayerBank != bankID || intent.Amount != req.Amount {
			return fmt.Errorf("reversal does not match a recorded debit for this RRN")
		}
		payee := s.banks[intent.PayeeBank]
		if payee == nil {
			return fmt.Errorf("payee bank is not configured")
		}
		payee.mu.Lock()
		credit := payee.payments[req.RRN]
		creditedWithoutReturn := credit != nil && credit.Credited && !credit.Returned
		payee.mu.Unlock()
		if creditedWithoutReturn {
			return fmt.Errorf("payee credit must be returned before the payer can be reversed")
		}
	case "return":
		if !exists || intent.PayeeBank != bankID || intent.Amount != req.Amount {
			return fmt.Errorf("credit return does not match a recorded payment for this RRN")
		}
		payee := s.banks[bankID]
		payee.mu.Lock()
		e := payee.payments[req.RRN]
		credited := e != nil && e.Credited
		payee.mu.Unlock()
		if !credited {
			return fmt.Errorf("payee credit is not recorded")
		}
	}
	return nil
}

func (s *server) notifyCredit(bankID string, req payReq) {
	if s.notify == "" {
		return
	}
	go func() {
		body, err := json.Marshal(map[string]any{"bank": bankID, "rrn": req.RRN, "amount": req.Amount})
		if err != nil {
			log.Printf("credit notification for %s could not be encoded: %v", req.RRN, err)
			return
		}
		client := &http.Client{Timeout: 2 * time.Second}
		delay := time.Second
		for attempt := 1; attempt <= 5; attempt++ {
			resp, err := client.Post(s.notify, "application/json", bytes.NewReader(body))
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
					return
				}
				err = fmt.Errorf("adapter returned %s", resp.Status)
			}
			if attempt == 1 || attempt == 5 {
				log.Printf("credit notification for %s will retry (attempt %d): %v", req.RRN, attempt, err)
			}
			if attempt == 5 {
				log.Printf("credit notification for %s exhausted direct retries; adapter reconciliation will recover it", req.RRN)
				return
			}
			time.Sleep(delay)
			if delay < 4*time.Second {
				delay *= 2
				if delay > 4*time.Second {
					delay = 4 * time.Second
				}
			}
		}
	}()
}

// handleMode switches a bank's behaviour: {"mode":"degraded"}.
func (s *server) handleMode(w http.ResponseWriter, r *http.Request) {
	b := s.bank(r.PathValue("bank"))
	var body struct {
		Mode string `json:"mode"`
	}
	if b == nil || json.NewDecoder(r.Body).Decode(&body) != nil {
		http.Error(w, "unknown bank or bad body", http.StatusBadRequest)
		return
	}
	if _, ok := presets[body.Mode]; !ok {
		http.Error(w, "mode must be healthy, degraded or down", http.StatusBadRequest)
		return
	}
	b.mu.Lock()
	b.Mode = body.Mode
	b.mu.Unlock()
	log.Printf("%s is now %s", r.PathValue("bank"), body.Mode)
	writeJSON(w, map[string]string{"bank": r.PathValue("bank"), "mode": body.Mode})
}

// handlePayment reports what a bank did for one RRN.
func (s *server) handlePayment(w http.ResponseWriter, r *http.Request) {
	b := s.bank(r.PathValue("bank"))
	if b == nil {
		http.Error(w, "unknown bank", http.StatusNotFound)
		return
	}
	b.mu.Lock()
	e := b.payments[r.PathValue("rrn")]
	out := entry{}
	if e != nil {
		out = *e
	}
	b.mu.Unlock()
	writeJSON(w, out)
}

func (s *server) handleCredits(w http.ResponseWriter, _ *http.Request) {
	var out []creditNotice
	s.mu.RLock()
	for id, b := range s.banks {
		b.mu.Lock()
		for rrn, e := range b.payments {
			if e.Credited && !e.SupplierCredited {
				out = append(out, creditNotice{Bank: id, RRN: rrn, Amount: e.Amount, Returned: e.Returned})
			}
		}
		b.mu.Unlock()
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bank != out[j].Bank {
			return out[i].Bank < out[j].Bank
		}
		return out[i].RRN < out[j].RRN
	})
	writeJSON(w, out)
}

func (s *server) handleState(w http.ResponseWriter, r *http.Request) {
	type row struct {
		Bank     string `json:"bank"`
		Mode     string `json:"mode"`
		Requests int    `json:"requests"`
		Debits   int    `json:"debits"`
		Credits  int    `json:"credits"`
		Reversed int    `json:"reversed"`
		Payouts  int    `json:"payouts"`
	}
	var rows []row
	s.mu.RLock()
	for id, b := range s.banks {
		b.mu.Lock()
		rw := row{Bank: id, Mode: b.Mode, Requests: b.requests}
		for _, e := range b.payments {
			if e.Debited || e.SupplierDebited {
				rw.Debits++
			}
			if e.Credited || e.SupplierCredited {
				rw.Credits++
			}
			if e.Reversed {
				rw.Reversed++
			}
			if e.PaidOut {
				rw.Payouts++
			}
		}
		b.mu.Unlock()
		rows = append(rows, rw)
	}
	s.mu.RUnlock()
	sort.Slice(rows, func(i, j int) bool { return rows[i].Bank < rows[j].Bank })
	writeJSON(w, rows)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func main() {
	addr := flag.String("addr", ":9101", "listen address")
	hang := flag.Duration("hang", 8*time.Second, "how long a hung request stays silent")
	notify := flag.String("notify", "", "URL told about every credit applied (the sponsor bank adapter)")
	failRate := flag.Float64("healthy-fail-rate", 0.002, "share of requests a healthy bank answers with an error")
	flag.Parse()
	healthy := presets["healthy"]
	healthy.FailRate = *failRate
	presets["healthy"] = healthy

	s := &server{banks: map[string]*bank{}, hang: *hang, notify: *notify, accts: accounts{byID: map[string]*account{}},
		intents: map[string]paymentIntent{}, intentLocks: map[string]*sync.Mutex{},
		supplierReleases: map[string]*supplierRelease{}, supplierCredits: map[string]supplierCreditIntent{}}
	for _, id := range []string{"BANKA", "BANKB", "SPONSORBANK"} {
		s.banks[id] = &bank{Mode: "healthy", payments: map[string]*entry{}}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /bank/{bank}/{op}", s.handleOp)
	mux.HandleFunc("GET /bank/{bank}/payment/{rrn}", s.handlePayment)
	mux.HandleFunc("GET /admin/credits", s.handleCredits)
	mux.HandleFunc("POST /admin/bank/{bank}/mode", s.handleMode)
	mux.HandleFunc("GET /admin/state", s.handleState)
	s.registerAccountRoutes(mux)
	log.Printf("bank simulator listening on %s (BANKA, BANKB, SPONSORBANK)", *addr)
	log.Fatal(http.ListenAndServe(*addr, mux))
}
