package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func paymentTestServer(t *testing.T) (*server, *http.ServeMux) {
	t.Helper()
	old := presets["healthy"]
	presets["healthy"] = behaviour{}
	t.Cleanup(func() { presets["healthy"] = old })
	s := &server{
		banks: map[string]*bank{
			"BANKA":       {Mode: "healthy", payments: map[string]*entry{}},
			"BANKB":       {Mode: "healthy", payments: map[string]*entry{}},
			"SPONSORBANK": {Mode: "healthy", payments: map[string]*entry{}},
		},
		hang:    time.Millisecond,
		intents: map[string]paymentIntent{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /bank/{bank}/{op}", s.handleOp)
	mux.HandleFunc("GET /admin/credits", s.handleCredits)
	return s, mux
}

func paymentOp(t *testing.T, mux *http.ServeMux, bank, op string, req payReq) int {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	httpReq := httptest.NewRequest(http.MethodPost, "/bank/"+bank+"/"+op, bytes.NewReader(raw))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httpReq)
	return rec.Code
}

func TestFloatPayoutRecordsNetAmountSeparatelyFromEscrowCredit(t *testing.T) {
	s, mux := paymentTestServer(t)
	req := payReq{
		RRN: "RRN-PAYOUT1", Amount: 100_000, PayerBank: "BANKA",
		PayeeBank: "SPONSORBANK", MerchantID: "M001",
	}
	if code := paymentOp(t, mux, "BANKA", "debit", req); code != http.StatusOK {
		t.Fatalf("debit status %d, want 200", code)
	}
	if code := paymentOp(t, mux, "SPONSORBANK", "credit", req); code != http.StatusOK {
		t.Fatalf("escrow credit status %d, want 200", code)
	}
	payout := payReq{RRN: req.RRN, Amount: 97_640}
	if code := paymentOp(t, mux, "SPONSORBANK", "payout", payout); code != http.StatusOK {
		t.Fatalf("merchant payout status %d, want 200", code)
	}

	s.banks["SPONSORBANK"].mu.Lock()
	e := s.banks["SPONSORBANK"].payments[req.RRN]
	s.banks["SPONSORBANK"].mu.Unlock()
	if e == nil || !e.Credited || !e.PaidOut || e.Amount != req.Amount || e.PaidOutAmount != payout.Amount {
		t.Fatalf("expected gross escrow credit and net payout to remain distinct, got %+v", e)
	}

	payout.Amount--
	if code := paymentOp(t, mux, "SPONSORBANK", "payout", payout); code != http.StatusConflict {
		t.Fatalf("payout RRN reused with a different amount returned %d, want 409", code)
	}
}

func TestBankOperationsAreIdempotentAndRejectRRNReuse(t *testing.T) {
	s, mux := paymentTestServer(t)
	req := payReq{RRN: "RRN-000001", Amount: 1000, PayerBank: "BANKA", PayeeBank: "BANKB"}
	if code := paymentOp(t, mux, "BANKA", "debit", req); code != http.StatusOK {
		t.Fatalf("debit status %d, want 200", code)
	}
	if code := paymentOp(t, mux, "BANKA", "debit", req); code != http.StatusOK {
		t.Fatalf("idempotent debit status %d, want 200", code)
	}
	changed := req
	changed.Amount++
	if code := paymentOp(t, mux, "BANKA", "debit", changed); code != http.StatusConflict {
		t.Fatalf("reused RRN with a different amount returned %d, want 409", code)
	}
	if code := paymentOp(t, mux, "BANKB", "credit", req); code != http.StatusOK {
		t.Fatalf("credit status %d, want 200", code)
	}
	if code := paymentOp(t, mux, "BANKB", "credit", req); code != http.StatusOK {
		t.Fatalf("idempotent credit status %d, want 200", code)
	}
	if code := paymentOp(t, mux, "BANKA", "reverse", req); code != http.StatusConflict {
		t.Fatalf("payer was reversed while payee retained credit: status %d, want 409", code)
	}
	if code := paymentOp(t, mux, "BANKB", "return", req); code != http.StatusOK {
		t.Fatalf("credit return status %d, want 200", code)
	}
	if code := paymentOp(t, mux, "BANKA", "reverse", req); code != http.StatusOK {
		t.Fatalf("payer reversal status %d, want 200", code)
	}

	s.banks["BANKB"].mu.Lock()
	e := s.banks["BANKB"].payments[req.RRN]
	s.banks["BANKB"].mu.Unlock()
	if e == nil || !e.Credited || !e.Returned {
		t.Fatalf("expected one credited and returned payment, got %+v", e)
	}
}

func TestIdempotentOperationReturnsJSONBoolean(t *testing.T) {
	_, mux := paymentTestServer(t)
	req := payReq{RRN: "RRN-000003", Amount: 1000, PayerBank: "BANKA", PayeeBank: "BANKB"}
	if code := paymentOp(t, mux, "BANKA", "debit", req); code != http.StatusOK {
		t.Fatalf("initial debit status %d, want 200", code)
	}

	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	httpReq := httptest.NewRequest(http.MethodPost, "/bank/BANKA/debit", bytes.NewReader(raw))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httpReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("idempotent debit status %d, want 200", rec.Code)
	}
	var response struct {
		Idempotent *bool `json:"idempotent"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Idempotent == nil || !*response.Idempotent {
		t.Fatalf("idempotent response must contain JSON boolean true, got %s", rec.Body.String())
	}
}

func TestBankCreditRequiresMatchingDebit(t *testing.T) {
	_, mux := paymentTestServer(t)
	req := payReq{RRN: "RRN-000002", Amount: 1000, PayerBank: "BANKA", PayeeBank: "BANKB"}
	if code := paymentOp(t, mux, "BANKB", "credit", req); code != http.StatusConflict {
		t.Fatalf("credit without debit returned %d, want 409", code)
	}
	if code := paymentOp(t, mux, "BANKA", "debit", req); code != http.StatusOK {
		t.Fatalf("debit status %d, want 200", code)
	}
	mismatch := req
	mismatch.PayerBank = "BANKB"
	mismatch.PayeeBank = "BANKA"
	if code := paymentOp(t, mux, "BANKB", "debit", mismatch); code != http.StatusConflict {
		t.Fatalf("cross-bank RRN reuse returned %d, want 409", code)
	}
}

func TestSupplierCreditDoesNotEnterUPIConfirmationJournal(t *testing.T) {
	s, mux := paymentTestServer(t)
	batch := payReq{RRN: "UTR-000001", Amount: 1000, PayerBank: "BANKB"}
	req := payReq{RRN: "UTR-000001-TIER1", Amount: 400, PayerBank: "BANKB", PayeeBank: "BANKA", BatchRef: batch.RRN}
	if code := paymentOp(t, mux, "BANKA", "supplier-credit", req); code != http.StatusConflict {
		t.Fatalf("supplier credit without buyer debit returned %d, want 409", code)
	}
	if code := paymentOp(t, mux, "BANKB", "supplier-debit", batch); code != http.StatusOK {
		t.Fatalf("supplier debit status %d, want 200", code)
	}
	if code := paymentOp(t, mux, "BANKA", "supplier-credit", req); code != http.StatusOK {
		t.Fatalf("supplier credit status %d, want 200", code)
	}
	if code := paymentOp(t, mux, "BANKA", "supplier-credit", req); code != http.StatusOK {
		t.Fatalf("idempotent supplier credit status %d, want 200", code)
	}
	excess := req
	excess.RRN = "UTR-000001-TIER2"
	excess.Amount = 601
	if code := paymentOp(t, mux, "BANKA", "supplier-credit", excess); code != http.StatusConflict {
		t.Fatalf("supplier credits exceeding the buyer debit returned %d, want 409", code)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/credits", nil))
	var rows []creditNotice
	if err := json.NewDecoder(rec.Body).Decode(&rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("supply-chain credit must not be sent to UPI settlement confirmation: %+v", rows)
	}
	s.banks["BANKA"].mu.Lock()
	e := s.banks["BANKA"].payments[req.RRN]
	s.banks["BANKA"].mu.Unlock()
	if e == nil || !e.SupplierCredited || e.Credited || e.BatchRef != batch.RRN {
		t.Fatalf("supplier payment state was not recorded: %+v", e)
	}
	s.banks["BANKB"].mu.Lock()
	debit := s.banks["BANKB"].payments[batch.RRN]
	s.banks["BANKB"].mu.Unlock()
	if debit == nil || !debit.SupplierDebited || debit.Amount != batch.Amount {
		t.Fatalf("buyer debit state was not recorded: %+v", debit)
	}
	if release := s.supplierReleases[batch.RRN]; release == nil || release.Credited != req.Amount {
		t.Fatalf("supply-chain credit total was not idempotent: %+v", release)
	}
	upiReuse := payReq{RRN: req.RRN, Amount: req.Amount, PayerBank: "BANKB", PayeeBank: "SPONSORBANK"}
	if code := paymentOp(t, mux, "BANKB", "debit", upiReuse); code != http.StatusConflict {
		t.Fatalf("supply-chain RRN reused for UPI debit returned %d, want 409", code)
	}
	req.PayeeBank = "BANKB"
	if code := paymentOp(t, mux, "BANKA", "supplier-credit", req); code != http.StatusConflict {
		t.Fatalf("supplier credit sent to the wrong bank returned %d, want 409", code)
	}
}

func TestSupplierCreditAllowsPayerAndPayeeAtSameBank(t *testing.T) {
	s, mux := paymentTestServer(t)
	batch := payReq{RRN: "UTR-000002", Amount: 1000, PayerBank: "BANKA"}
	if code := paymentOp(t, mux, "BANKA", "supplier-debit", batch); code != http.StatusOK {
		t.Fatalf("same-bank supplier debit status %d, want 200", code)
	}
	credit := payReq{
		RRN: "UTR-000002-TIER1", BatchRef: batch.RRN, Amount: 400,
		PayerBank: "BANKA", PayeeBank: "BANKA",
	}
	if code := paymentOp(t, mux, "BANKA", "supplier-credit", credit); code != http.StatusOK {
		t.Fatalf("same-bank supplier credit status %d, want 200", code)
	}
	s.banks["BANKA"].mu.Lock()
	e := s.banks["BANKA"].payments[credit.RRN]
	s.banks["BANKA"].mu.Unlock()
	if e == nil || !e.SupplierCredited || e.Amount != credit.Amount {
		t.Fatalf("same-bank supplier credit was not recorded: %+v", e)
	}
}
