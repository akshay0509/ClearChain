package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidatePaymentRequest(t *testing.T) {
	valid := paymentRequest{
		RRN: "CC202604150001", PayerBank: "BANKA", PayeeBank: "SPONSORBANK",
		Amount: 10000, MerchantID: "M001",
	}
	if err := validatePaymentRequest(valid, 2); err != nil {
		t.Fatalf("valid payment rejected: %v", err)
	}

	tests := []struct {
		name string
		edit func(*paymentRequest)
	}{
		{"lowercase RRN", func(r *paymentRequest) { r.RRN = "cc001" }},
		{"short RRN", func(r *paymentRequest) { r.RRN = "CC001" }},
		{"zero amount", func(r *paymentRequest) { r.Amount = 0 }},
		{"unknown bank", func(r *paymentRequest) { r.PayeeBank = "BANKC" }},
		{"same bank", func(r *paymentRequest) { r.PayeeBank = r.PayerBank }},
		{"unconfigured switch", func(r *paymentRequest) { r.Switch = 2 }},
		{"invalid automatic switch selector", func(r *paymentRequest) { r.Switch = -2 }},
		{"invalid merchant", func(r *paymentRequest) { r.MerchantID = "merchant 1" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := valid
			tt.edit(&req)
			if err := validatePaymentRequest(req, 2); err == nil {
				t.Fatal("expected invalid payment to be rejected")
			}
		})
	}
}

func TestLocalAPIRejectsRemoteReads(t *testing.T) {
	called := false
	handler := localAPI(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/state?org=buyer", nil)
	req.RemoteAddr = "192.0.2.10:1234"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || called {
		t.Fatalf("remote API request reached handler: status=%d called=%v", rec.Code, called)
	}
}

func TestPresentationPortsIdentifyServicesOwnedByEachScenario(t *testing.T) {
	tests := []struct {
		stage int
		want  []int
	}{
		{stage: 1, want: []int{9100, 9101, 9102, 9110}},
		{stage: 2, want: []int{9100, 9101, 9102, 9103, 9104, 9105, 9110}},
		{stage: 3, want: nil},
		{stage: 4, want: nil},
		{stage: 0, want: []int{9100, 9101, 9102, 9103, 9104, 9105, 9110}},
	}
	for _, tt := range tests {
		got := presentationPorts(tt.stage)
		if len(got) != len(tt.want) {
			t.Errorf("stage %d: got ports %v, want %v", tt.stage, got, tt.want)
			continue
		}
		for i := range got {
			if got[i] != tt.want[i] {
				t.Errorf("stage %d: got ports %v, want %v", tt.stage, got, tt.want)
				break
			}
		}
	}
}

func TestSupplyWorkflowsValidateInputsBeforeSubmitting(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"zero amount", validSupplyTerms(0, "INV-1")},
		{"empty invoice", validSupplyTerms(100, " ")},
		{"invalid acceptance date", validateSupplyDates(0, 30, 1)},
		{"due date before acceptance", validateSupplyDates(100, 30, 99)},
		{"credit days outside bounds", validateSupplyDates(100, 366, 200)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.err == nil {
				t.Fatal("expected invalid supply-chain input to be rejected")
			}
		})
	}
	if err := validSupplyTerms(100, "INV-1"); err != nil {
		t.Fatalf("valid obligation terms rejected: %v", err)
	}
	if err := validateSupplyDates(100, 0, 100); err != nil {
		t.Fatalf("valid supply-chain dates rejected: %v", err)
	}
}

func TestSupplyIdentityPickerIsLimitedToConfiguredCertificates(t *testing.T) {
	if identity, ok := findSupplyIdentity("buyer-user1"); !ok || identity.Org != "buyer" || identity.User != "User1" {
		t.Fatalf("buyer signing identity missing or misconfigured: %+v", identity)
	}
	if _, ok := findSupplyIdentity("admin"); ok {
		t.Fatal("unconfigured administrator identity must not be selectable")
	}
}

func TestAvailableSupplyIdentitiesRequireCertificateAndKey(t *testing.T) {
	root := t.TempDir()
	msp := filepath.Join(root, "peerOrganizations", "buyer.clearchain.com", "users", "User1@buyer.clearchain.com", "msp")
	for _, directory := range []string{"signcerts", "keystore"} {
		path := filepath.Join(msp, directory)
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "identity.pem"), []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CLEARCHAIN_ORGS_DIR", root)
	identities := availableSupplyIdentities()
	if len(identities) != len(supplyIdentities) || !identities[0].Available {
		t.Fatalf("expected only the generated buyer identity to be available: %+v", identities)
	}
	for _, identity := range identities[1:] {
		if identity.Available {
			t.Fatalf("identity without both certificate and key was marked available: %+v", identity)
		}
	}
}

func TestSupplyPartyRegistrationRejectsBankIdentityMismatch(t *testing.T) {
	s := &server{}
	req := httptest.NewRequest(http.MethodPost, "/api/supply/party", strings.NewReader(
		`{"identity":"banka-user2","partyId":"SUPPLIER1","name":"Supplier One","role":"SUPPLIER","udyam":"UDYAM-MH-12-0000001","class":"SMALL","bankId":"BANKB"}`,
	))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.registerSupplyParty(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "own Bank A or Bank B identity") {
		t.Fatalf("expected mismatched bank to be rejected before submit, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestValidSupplierPartyPassesRegistrationValidation(t *testing.T) {
	req := supplyPartyRequest{
		PartyID: "SUPPLIER1", Name: "Supplier One", Role: "SUPPLIER",
		Udyam: "UDYAM-MH-12-0000001", Class: "SMALL", BankID: "BANKA",
	}
	if err := validateSupplyPartyRequest(req, supplyIdentities[1]); err != nil {
		t.Fatalf("valid supplier registration was rejected: %v", err)
	}
	req.Class = ""
	if err := validateSupplyPartyRequest(req, supplyIdentities[1]); err == nil {
		t.Fatal("supplier without an enterprise class was accepted")
	}
	req.Class = "SMALL"
	req.Udyam = "INVALID"
	if err := validateSupplyPartyRequest(req, supplyIdentities[1]); err == nil {
		t.Fatal("supplier with an invalid Udyam ID was accepted")
	}
}

func TestValidSupplierRegistrationContinuesToFabricSubmission(t *testing.T) {
	t.Setenv("CLEARCHAIN_ORGS_DIR", t.TempDir())
	s := &server{}
	req := httptest.NewRequest(http.MethodPost, "/api/supply/party", strings.NewReader(
		`{"identity":"banka-user2","partyId":"SUPPLIER1","name":"Supplier One","role":"SUPPLIER","udyam":"UDYAM-MH-12-0000001","class":"SMALL","bankId":"BANKA"}`,
	))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.registerSupplyParty(rec, req)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "read peer TLS certificate") {
		t.Fatalf("valid supplier should reach Fabric submission, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestSupplyActionsRejectRemoteRequests(t *testing.T) {
	s := &server{}
	req := httptest.NewRequest(http.MethodPost, "/api/supply/party", strings.NewReader(`{}`))
	req.RemoteAddr = "192.0.2.10:1234"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.registerSupplyParty(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("got status %d, want forbidden: %s", rec.Code, rec.Body.String())
	}
}

func TestSubmitPaymentProxiesToSelectedSwitch(t *testing.T) {
	var got map[string]any
	switchServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/pay" {
			t.Errorf("unexpected switch request %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode forwarded payment: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"rrn":"CC0001","outcome":"SUCCESS","debited":true}`))
	}))
	defer switchServer.Close()

	s := &server{
		switches: []string{"http://unused", switchServer.URL},
		actions:  &http.Client{Timeout: time.Second},
	}
	req := httptest.NewRequest(http.MethodPost, "/api/pay", strings.NewReader(
		`{"rrn":"CC0001","payerBank":"BANKA","payeeBank":"BANKB","amount":10000,"switch":1}`,
	))
	req.RemoteAddr = "127.0.0.1:3456"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.submitPayment(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("got status %d: %s", rec.Code, rec.Body.String())
	}
	if got["rrn"] != "CC0001" || got["amount"] != float64(10000) {
		t.Fatalf("switch received wrong payment: %#v", got)
	}
	if _, ok := got["switch"]; ok {
		t.Fatal("dashboard-only switch selector leaked into the switch payment request")
	}
	if !strings.Contains(rec.Body.String(), `"outcome":"SUCCESS"`) {
		t.Fatalf("switch response was not returned: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"routedBy":"Switch 2"`) || !strings.Contains(rec.Body.String(), `"autoSelected":false`) {
		t.Fatalf("selected switch evidence missing from response: %s", rec.Body.String())
	}
}

func TestSubmitPaymentAutomaticallyUsesFirstAvailableSwitch(t *testing.T) {
	var got map[string]any
	secondSwitch := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/state":
			_, _ = w.Write([]byte(`{"switch":"switch-2"}`))
		case "/pay":
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Errorf("decode forwarded payment: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"rrn":"CC0001","outcome":"SUCCESS","debited":true}`))
		default:
			t.Errorf("unexpected switch path %s", r.URL.Path)
		}
	}))
	defer secondSwitch.Close()

	s := &server{
		switches: []string{"http://127.0.0.1:1", secondSwitch.URL},
		http:     &http.Client{Timeout: time.Second},
		actions:  &http.Client{Timeout: time.Second},
	}
	req := httptest.NewRequest(http.MethodPost, "/api/pay", strings.NewReader(
		`{"rrn":"CC0001","payerBank":"BANKA","payeeBank":"BANKB","amount":10000,"switch":-1}`,
	))
	req.RemoteAddr = "127.0.0.1:3456"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.submitPayment(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("got status %d: %s", rec.Code, rec.Body.String())
	}
	if got["rrn"] != "CC0001" {
		t.Fatalf("automatic route did not send the payment to the live switch: %#v", got)
	}
	if !strings.Contains(rec.Body.String(), `"routedBy":"switch-2"`) || !strings.Contains(rec.Body.String(), `"autoSelected":true`) {
		t.Fatalf("automatic failover evidence missing from response: %s", rec.Body.String())
	}
}

func TestSubmitPaymentAutomaticRouteDoesNotSendWhenAllSwitchesAreDown(t *testing.T) {
	s := &server{
		switches: []string{"http://127.0.0.1:1"},
		http:     &http.Client{Timeout: time.Second},
		actions:  &http.Client{Timeout: time.Second},
	}
	req := httptest.NewRequest(http.MethodPost, "/api/pay", strings.NewReader(
		`{"rrn":"CC0001","payerBank":"BANKA","payeeBank":"BANKB","amount":10000,"switch":-1}`,
	))
	req.RemoteAddr = "127.0.0.1:3456"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.submitPayment(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("got status %d, want service unavailable: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "no configured payment switch is available") {
		t.Fatalf("unexpected error: %s", rec.Body.String())
	}
}

func TestSetBankModeRejectsRemoteRequest(t *testing.T) {
	s := &server{}
	req := httptest.NewRequest(http.MethodPost, "/api/bank-mode", strings.NewReader(`{"bank":"BANKB","mode":"down"}`))
	req.RemoteAddr = "192.0.2.10:1234"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.setBankMode(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("got status %d, want forbidden", rec.Code)
	}
}

func TestSetBankModeUpdatesSimulator(t *testing.T) {
	simulator := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/admin/bank/BANKB/mode" {
			t.Errorf("unexpected simulator request %s %s", r.Method, r.URL.Path)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode simulator request: %v", err)
		}
		if body["mode"] != "degraded" {
			t.Errorf("got mode %q, want degraded", body["mode"])
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"bank":"BANKB","mode":"degraded"}`))
	}))
	defer simulator.Close()

	s := &server{
		banksURL: simulator.URL,
		actions:  &http.Client{Timeout: time.Second},
	}
	req := httptest.NewRequest(http.MethodPost, "/api/bank-mode", strings.NewReader(`{"bank":"BANKB","mode":"degraded"}`))
	req.RemoteAddr = "127.0.0.1:3456"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.setBankMode(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("got status %d: %s", rec.Code, rec.Body.String())
	}
}

func TestLocalActionsRejectCrossOriginAndFormRequests(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		origin      string
	}{
		{"form content type", "text/plain", "http://localhost:8080"},
		{"cross origin", "application/json", "http://attacker.example"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/pay", strings.NewReader(`{}`))
			req.RemoteAddr = "127.0.0.1:1234"
			req.Host = "localhost:8080"
			req.Header.Set("Content-Type", tt.contentType)
			req.Header.Set("Origin", tt.origin)
			if isLocalActionRequest(req) {
				t.Fatal("expected browser action request to be rejected")
			}
		})
	}
}
