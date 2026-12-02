// Command watcher is the off-chain turnaround-time watcher. It follows the
// settlement chaincode's events to know which payments are debited but not yet
// confirmed, and when one nears its deadline it asks the chaincode to reverse it.
//
// The watcher only asks. The chaincode checks the payment's own on-chain
// timestamps and refuses a request that comes too early or for a payment that
// has since been confirmed. Once the reversal is committed, the watcher has the
// payer bank return the money.
//
// It runs with the network operator's identity.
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
	"sync"
	"time"

	"clearchain/services/internal/fabric"
)

const chaincode = "settlement"

type pending struct {
	RRN        string `json:"rrn"`
	PayerBank  string `json:"payerBank"`
	PayeeBank  string `json:"payeeBank"`
	Amount     int64  `json:"amount"`
	EarliestAt int64  `json:"earliestAt"`
	DeadlineAt int64  `json:"deadlineAt"`
	asking     bool
	retryAt    time.Time
}

type config struct {
	TatSeconds           int64 `json:"tatSeconds"`
	ReverseMarginSeconds int64 `json:"reverseMarginSeconds"`
}

func refundPayer(ctx context.Context, client *http.Client, operator, banks string, p pending) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		banks+"/bank/"+p.PayerBank+"/payment/"+p.RRN, nil)
	if err != nil {
		return fmt.Errorf("create payer payment lookup: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("look up payer payment: %w", err)
	}
	var state struct {
		Debited  bool  `json:"debited"`
		Reversed bool  `json:"reversed"`
		Amount   int64 `json:"amount"`
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		resp.Body.Close()
		return fmt.Errorf("bank simulator returned %s for payer payment", resp.Status)
	}
	if err := json.NewDecoder(resp.Body).Decode(&state); err != nil {
		resp.Body.Close()
		return fmt.Errorf("decode payer payment state: %w", err)
	}
	resp.Body.Close()
	if !state.Debited {
		log.Printf("watcher: no simulator debit for %s; skipping stale refund replay", p.RRN)
		return nil
	}
	if state.Reversed {
		return nil
	}
	if state.Amount != 0 && state.Amount != p.Amount {
		return fmt.Errorf("payer bank amount for %s does not match the ledger", p.RRN)
	}

	body, err := json.Marshal(map[string]any{"rrn": p.RRN, "amount": p.Amount})
	if err != nil {
		return fmt.Errorf("encode payer refund: %w", err)
	}

	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost,
			operator+"/upi/"+p.PayerBank+"/reverse", bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("create payer refund request: %w", err)
		}
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
				return nil
			}
			lastErr = fmt.Errorf("operator returned %s", resp.Status)
			if resp.StatusCode < http.StatusInternalServerError && resp.StatusCode != http.StatusTooManyRequests {
				return lastErr
			}
		} else {
			lastErr = err
		}

		if attempt < 4 {
			timer := time.NewTimer(time.Duration(attempt+1) * 200 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	return fmt.Errorf("payer refund failed after 5 attempts: %w", lastErr)
}

func bankPaymentState(ctx context.Context, client *http.Client, banks string, p pending) (credited, returned bool, err error) {
	if p.PayeeBank == "" {
		return false, false, fmt.Errorf("payment %s has no payee bank in its ledger record", p.RRN)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		banks+"/bank/"+p.PayeeBank+"/payment/"+p.RRN, nil)
	if err != nil {
		return false, false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return false, false, fmt.Errorf("bank simulator returned %s for %s", resp.Status, p.RRN)
	}
	var state struct {
		Credited bool `json:"credited"`
		Returned bool `json:"returned"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&state); err != nil {
		return false, false, err
	}
	return state.Credited, state.Returned, nil
}

func requestCreditConfirmation(ctx context.Context, client *http.Client, adapter string, p pending) error {
	body, err := json.Marshal(map[string]any{"bank": p.PayeeBank, "rrn": p.RRN, "amount": p.Amount})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, adapter+"/credited", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("bank adapter returned %s while queueing credit confirmation", resp.Status)
	}
	return nil
}

func main() {
	addr := flag.String("addr", ":9105", "listen address")
	channel := flag.String("channel", "mychannel", "channel name")
	operator := flag.String("operator", "http://localhost:9102", "network operator hop base URL")
	banks := flag.String("banks", "http://localhost:9101", "bank simulator base URL")
	adapterURL := flag.String("adapter", "http://localhost:9103", "bank adapter base URL")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	cl, err := fabric.Connect("npci", "User1", *channel)
	if err != nil {
		log.Fatalf("watcher: %v", err)
	}
	defer cl.Close()
	contract := cl.Contract(chaincode)

	var mu sync.Mutex
	open := map[string]*pending{}
	var reversals []json.RawMessage
	var refused int
	var refundFailures int
	refundsPending := map[string]pending{}
	cfg := config{TatSeconds: 86400, ReverseMarginSeconds: 3600}

	loadConfig := func() {
		raw, err := contract.EvaluateTransaction("GetConfig")
		if err != nil {
			log.Printf("watcher: read config: %s", fabric.Describe(err))
			return
		}
		var c config
		if json.Unmarshal(raw, &c) == nil && c.TatSeconds > 0 {
			mu.Lock()
			cfg = c
			mu.Unlock()
		}
	}
	loadConfig()

	// Replay from the first block, so a restarted watcher rebuilds its view of
	// what is still unconfirmed from the ledger itself.
	events, closeEvents, err := fabric.Events(ctx, "npci", *channel, chaincode, true)
	if err != nil {
		log.Fatalf("watcher: %v", err)
	}
	defer closeEvents()
	refunds := make(chan pending, 200000)
	go func() {
		client := &http.Client{Timeout: 5 * time.Second}
		for {
			select {
			case <-ctx.Done():
				return
			case p := <-refunds:
				delay := time.Second
				for attempt := 1; ctx.Err() == nil; attempt++ {
					if err := refundPayer(ctx, client, *operator, *banks, p); err == nil {
						mu.Lock()
						delete(refundsPending, p.RRN)
						mu.Unlock()
						break
					} else {
						mu.Lock()
						refundFailures++
						mu.Unlock()
						if attempt == 1 || attempt%10 == 0 {
							log.Printf("watcher: payer bank refund for %s remains pending (attempt %d): %v", p.RRN, attempt, err)
						}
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
	}()
	go func() {
		for ev := range events {
			var p pending
			if json.Unmarshal(ev.Payload, &p) != nil || p.RRN == "" {
				continue
			}
			switch ev.EventName {
			case "PaymentRecorded":
				mu.Lock()
				open[p.RRN] = &p
				mu.Unlock()
			case "CreditConfirmed", "PaymentReversed":
				mu.Lock()
				delete(open, p.RRN)
				mu.Unlock()
				if ev.EventName == "PaymentReversed" {
					mu.Lock()
					if _, exists := refundsPending[p.RRN]; !exists {
						refundsPending[p.RRN] = p
					} else {
						mu.Unlock()
						continue
					}
					mu.Unlock()
					select {
					case refunds <- p:
					case <-ctx.Done():
						return
					}
				}
			}
		}
	}()

	reverse := func(p pending) {
		if p.PayeeBank == "" {
			raw, err := contract.EvaluateTransaction("GetPayment", p.RRN)
			var payment struct {
				PayeeBank string `json:"payeeBank"`
			}
			if err == nil {
				err = json.Unmarshal(raw, &payment)
			}
			if err != nil || payment.PayeeBank == "" {
				mu.Lock()
				if cur := open[p.RRN]; cur != nil {
					cur.asking = false
					cur.retryAt = time.Now().Add(5 * time.Second)
				}
				mu.Unlock()
				log.Printf("watcher: cannot load payee bank for %s; reversal deferred: %v", p.RRN, err)
				return
			}
			p.PayeeBank = payment.PayeeBank
			mu.Lock()
			if cur := open[p.RRN]; cur != nil {
				cur.PayeeBank = payment.PayeeBank
			}
			mu.Unlock()
		}
		checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		creditApplied, returned, checkErr := bankPaymentState(checkCtx, &http.Client{Timeout: 5 * time.Second}, *banks, p)
		cancel()
		if checkErr != nil {
			mu.Lock()
			if cur := open[p.RRN]; cur != nil {
				cur.asking = false
				cur.retryAt = time.Now().Add(5 * time.Second)
			}
			mu.Unlock()
			log.Printf("watcher: cannot determine payee credit state for %s; reversal deferred: %v", p.RRN, checkErr)
			return
		}
		if creditApplied && !returned {
			confirmCtx, confirmCancel := context.WithTimeout(ctx, 5*time.Second)
			err := requestCreditConfirmation(confirmCtx, &http.Client{Timeout: 5 * time.Second}, *adapterURL, p)
			confirmCancel()
			mu.Lock()
			if cur := open[p.RRN]; cur != nil {
				cur.asking = false
				cur.retryAt = time.Now().Add(5 * time.Second)
			}
			mu.Unlock()
			if err != nil {
				log.Printf("watcher: credit for %s exists at %s; confirmation queued retry failed: %v", p.RRN, p.PayeeBank, err)
			}
			return
		}
		res, _, err := fabric.SubmitRetry(contract, 5, "RequestReversal", p.RRN)
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			if fabric.Mentions(err, "too early") {
				if cur := open[p.RRN]; cur != nil {
					cur.asking = false
					cur.retryAt = time.Now().Add(time.Second)
				}
				return
			}
			raw, queryErr := contract.EvaluateTransaction("GetPayment", p.RRN)
			var state struct {
				Status string `json:"status"`
			}
			if queryErr == nil {
				queryErr = json.Unmarshal(raw, &state)
			}
			if queryErr == nil && state.Status != "DEBITED" {
				delete(open, p.RRN)
				refused++
				log.Printf("watcher: reversal of %s no longer needed; ledger state is %s", p.RRN, state.Status)
				return
			}
			if cur := open[p.RRN]; cur != nil {
				cur.asking = false
				cur.retryAt = time.Now().Add(5 * time.Second)
			}
			log.Printf("watcher: reversal of %s remains pending: %s (state query: %v)", p.RRN, fabric.Describe(err), queryErr)
			return
		}
		delete(open, p.RRN)
		reversals = append(reversals, res)
		log.Printf("watcher: %s auto-reversed on the ledger: %s", p.RRN, res)
	}

	go func() {
		tick := time.NewTicker(500 * time.Millisecond)
		reload := time.NewTicker(10 * time.Second)
		defer tick.Stop()
		defer reload.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-reload.C:
				loadConfig()
			case <-tick.C:
				now := time.Now().Unix()
				mu.Lock()
				for _, p := range open {
					// One second inside the window, so the chaincode's own check agrees.
					if !p.asking && time.Now().After(p.retryAt) && now >= p.DeadlineAt-cfg.ReverseMarginSeconds+1 {
						p.asking = true
						go reverse(*p)
					}
				}
				mu.Unlock()
			}
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /state", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		list := make([]pending, 0, len(open))
		for _, p := range open {
			list = append(list, *p)
		}
		out := map[string]any{"unconfirmed": len(open), "unconfirmedPayments": list, "reversals": reversals,
			"requestsRefused": refused, "payerRefundFailures": refundFailures, "payerRefundsPending": len(refundsPending), "rule": cfg}
		mu.Unlock()
		if len(list) > 50 {
			out["unconfirmedPayments"] = list[:50]
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		json.NewEncoder(w).Encode(out)
	})
	srv := &http.Server{Addr: *addr, Handler: mux}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	log.Printf("turnaround-time watcher listening on %s (deadline %ds, reversal opens %ds before it)", *addr, cfg.TatSeconds, cfg.ReverseMarginSeconds)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
