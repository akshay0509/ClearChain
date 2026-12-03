package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"clearchain/services/internal/health"
)

func TestCallRecognizesIdempotentBankResponses(t *testing.T) {
	for _, test := range []struct {
		name     string
		response string
	}{
		{name: "boolean", response: `{"status":"OK","idempotent":true}`},
		{name: "legacy string", response: `{"status":"OK","idempotent":"true"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(test.response))
			}))
			defer server.Close()

			s := &paySwitch{
				name:     "switch-test",
				operator: server.URL,
				http:     server.Client(),
				meter:    health.NewMeter(),
			}
			ok, timedOut, idempotent := s.call(context.Background(), "BANKA", "debit", payRequest{
				RRN: "RRN-000001", Amount: 1000, PayerBank: "BANKA", PayeeBank: "BANKB",
			})
			if !ok || timedOut || !idempotent {
				t.Fatalf("call result = (%v, %v, %v), want (true, false, true)", ok, timedOut, idempotent)
			}
		})
	}
}

func TestFailedPayeeCreditQueuesBankStateReconciliation(t *testing.T) {
	records := make(chan settlementRecord, 1)
	s := &paySwitch{
		records: records,
	}

	req := payRequest{RRN: "RRN-000001", Amount: 1000, PayerBank: "BANKA", PayeeBank: "BANKB"}
	outcome, reason := s.creditOutcome(req, 123, false, false)
	if outcome != outPending || reason != "PAYEE_BANK_OUTCOME_UNKNOWN" {
		t.Fatalf("credit outcome = (%q, %q); want pending bank-state reconciliation", outcome, reason)
	}
	select {
	case rec := <-records:
		if rec.req.RRN != req.RRN || rec.debitedAt != 123 {
			t.Fatalf("queued record = %+v; want RRN %q and debit time 123", rec, req.RRN)
		}
	default:
		t.Fatal("ambiguous credit was not queued for settlement reconciliation")
	}
}
