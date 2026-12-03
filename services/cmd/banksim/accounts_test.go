package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

const accountHashTest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func accountTestServer() (*server, *http.ServeMux) {
	s := &server{
		banks: map[string]*bank{
			"BANKA": {Mode: "healthy", payments: map[string]*entry{}},
			"BANKB": {Mode: "healthy", payments: map[string]*entry{}},
		},
		accts: accounts{byID: map[string]*account{}},
	}
	mux := http.NewServeMux()
	s.registerAccountRoutes(mux)
	return s, mux
}

func accountRequest(t *testing.T, mux *http.ServeMux, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestAccountRoutesRejectNegativeAmounts(t *testing.T) {
	_, mux := accountTestServer()
	tests := []struct {
		name string
		path string
		body map[string]any
	}{
		{"opening balance", "/bank/BANKA/account", map[string]any{"accountHash": accountHashTest, "amount": -1}},
		{"lien", "/bank/BANKA/lien", map[string]any{"accountHash": accountHashTest, "holdId": "HOLD-1", "amount": -1}},
		{"recovery", "/bank/BANKA/recover", map[string]any{"accountHash": accountHashTest, "amount": -1}},
		{"deposit", "/bank/BANKA/deposit", map[string]any{"accountHash": accountHashTest, "amount": -1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := accountRequest(t, mux, http.MethodPost, tt.path, tt.body)
			if rec.Code < http.StatusBadRequest || rec.Code >= http.StatusInternalServerError {
				t.Fatalf("status %d; expected client error: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestAccountLienCannotExceedUsableBalance(t *testing.T) {
	_, mux := accountTestServer()
	opened := accountRequest(t, mux, http.MethodPost, "/bank/BANKA/account",
		map[string]any{"accountHash": accountHashTest, "amount": 100})
	if opened.Code != http.StatusOK {
		t.Fatalf("open account: status %d: %s", opened.Code, opened.Body.String())
	}
	rec := accountRequest(t, mux, http.MethodPost, "/bank/BANKA/lien",
		map[string]any{"accountHash": accountHashTest, "holdId": "HOLD-1", "amount": 101})
	if rec.Code != http.StatusConflict {
		t.Fatalf("lien status %d; want conflict: %s", rec.Code, rec.Body.String())
	}
}

func TestAccountOpeningIsNotRepeatable(t *testing.T) {
	_, mux := accountTestServer()
	body := map[string]any{"accountHash": accountHashTest, "amount": 100}
	if rec := accountRequest(t, mux, http.MethodPost, "/bank/BANKA/account", body); rec.Code != http.StatusOK {
		t.Fatalf("first open: status %d: %s", rec.Code, rec.Body.String())
	}
	if rec := accountRequest(t, mux, http.MethodPost, "/bank/BANKA/account", body); rec.Code != http.StatusConflict {
		t.Fatalf("second open: status %d; want conflict: %s", rec.Code, rec.Body.String())
	}
}

func TestAccountRecoveryRetainsUnrecoveredLiens(t *testing.T) {
	s, mux := accountTestServer()
	if rec := accountRequest(t, mux, http.MethodPost, "/bank/BANKA/account",
		map[string]any{"accountHash": accountHashTest, "amount": 1000}); rec.Code != http.StatusOK {
		t.Fatalf("open account: status %d: %s", rec.Code, rec.Body.String())
	}
	for _, lien := range []struct {
		id     string
		amount int64
	}{{"HOLD-1", 300}, {"HOLD-2", 400}} {
		rec := accountRequest(t, mux, http.MethodPost, "/bank/BANKA/lien",
			map[string]any{"accountHash": accountHashTest, "holdId": lien.id, "amount": lien.amount})
		if rec.Code != http.StatusOK {
			t.Fatalf("place %s: status %d: %s", lien.id, rec.Code, rec.Body.String())
		}
	}

	changes := []map[string]any{
		{"holdId": "HOLD-1", "recovered": 300, "remaining": 0},
		{"holdId": "HOLD-2", "recovered": 200, "remaining": 199},
	}
	rec := accountRequest(t, mux, http.MethodPost, "/bank/BANKA/recover",
		map[string]any{"accountHash": accountHashTest, "amount": 300, "holdChanges": changes[:1]})
	if rec.Code != http.StatusConflict {
		t.Fatalf("omitted lien: status %d; want conflict: %s", rec.Code, rec.Body.String())
	}
	rec = accountRequest(t, mux, http.MethodPost, "/bank/BANKA/recover",
		map[string]any{"accountHash": accountHashTest, "amount": 500, "holdChanges": changes})
	if rec.Code != http.StatusConflict {
		t.Fatalf("inconsistent hold changes: status %d; want conflict: %s", rec.Code, rec.Body.String())
	}

	changes[1]["remaining"] = 200
	rec = accountRequest(t, mux, http.MethodPost, "/bank/BANKA/recover",
		map[string]any{"accountHash": accountHashTest, "amount": 500, "holdChanges": changes})
	if rec.Code != http.StatusOK {
		t.Fatalf("partial recovery: status %d: %s", rec.Code, rec.Body.String())
	}

	a := s.acct("BANKA", accountHashTest)
	s.accts.mu.Lock()
	if a.Balance != 500 || a.Liens["HOLD-1"] != 0 || a.Liens["HOLD-2"] != 200 || a.usable() != 300 {
		s.accts.mu.Unlock()
		t.Fatalf("recovered account = balance %d, liens %v, usable %d; want 500, HOLD-2=200, 300",
			a.Balance, a.Liens, a.usable())
	}
	s.accts.mu.Unlock()
	rec = accountRequest(t, mux, http.MethodPost, "/bank/BANKA/recover",
		map[string]any{"accountHash": accountHashTest, "amount": 200,
			"holdChanges": []map[string]any{{"holdId": "HOLD-2", "recovered": 200, "remaining": 0}}})
	if rec.Code != http.StatusOK {
		t.Fatalf("recovery of retained lien: status %d: %s", rec.Code, rec.Body.String())
	}
	s.accts.mu.Lock()
	defer s.accts.mu.Unlock()
	if a.Balance != 300 || a.liened() != 0 || a.usable() != 300 {
		t.Fatalf("final account = balance %d, liens %v, usable %d; want 300, none, 300",
			a.Balance, a.Liens, a.usable())
	}
}
