package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRefundPayerSkipsReplayedPaymentWithoutSimulatorDebit(t *testing.T) {
	operatorCalls := 0
	operator := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		operatorCalls++
	}))
	defer operator.Close()

	banks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"debited": false, "reversed": false})
	}))
	defer banks.Close()

	p := pending{RRN: "RRN-000001", PayerBank: "BANKA", Amount: 100}
	if err := refundPayer(context.Background(), operator.Client(), operator.URL, banks.URL, p); err != nil {
		t.Fatal(err)
	}
	if operatorCalls != 0 {
		t.Fatalf("posted %d refunds without a simulator debit", operatorCalls)
	}
}

func TestRefundPayerReversesRecordedDebit(t *testing.T) {
	operatorCalls := 0
	operator := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		operatorCalls++
		if r.Method != http.MethodPost || r.URL.Path != "/upi/BANKA/reverse" {
			t.Errorf("unexpected refund request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer operator.Close()

	banks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"debited": true, "reversed": false, "amount": 100})
	}))
	defer banks.Close()

	p := pending{RRN: "RRN-000001", PayerBank: "BANKA", Amount: 100}
	if err := refundPayer(context.Background(), operator.Client(), operator.URL, banks.URL, p); err != nil {
		t.Fatal(err)
	}
	if operatorCalls != 1 {
		t.Fatalf("posted %d refunds for a recorded debit, want 1", operatorCalls)
	}
}
