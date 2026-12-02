// Command dashboard serves ClearChain's payment workbench, health and routing,
// settlement, supply-chain, and fraud-recovery views.
//
// It reads YugabyteDB directly. Access is by org: the viewer chooses which
// org they are, and the dashboard reads only that org's own state database.
// Drunix keeps each private data collection only in its member orgs'
// databases, so a viewer sees exactly what their org's peers hold, and a
// non-member sees that private records exist but not what is in them.
//
// Live routing decisions come from the switches' own /state endpoints.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"clearchain/services/internal/fabric"

	"github.com/hyperledger/fabric-gateway/pkg/client"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed web
var webFS embed.FS
var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
var udyamIDPattern = regexp.MustCompile(`^UDYAM-[A-Z]{2}-[0-9]{2}-[0-9]{7}$`)

const schema = "mychannel"

// org is one network member and its state database, published on the host.
type org struct {
	Name   string `json:"name"`
	Label  string `json:"label"`
	MSP    string `json:"msp"`
	DBPort int    `json:"dbPort"`
}

var orgs = []org{
	{"switch", "Switch", "SwitchOrgMSP", 5433},
	{"npci", "NPCI (network operator)", "NPCIOrgMSP", 5434},
	{"banka", "Bank A", "BankAOrgMSP", 5435},
	{"bankb", "Bank B", "BankBOrgMSP", 5436},
	{"aggregator", "Aggregator", "AggregatorOrgMSP", 5437},
	{"sponsorbank", "Sponsor Bank", "SponsorBankOrgMSP", 5438},
	{"buyer", "Buyer", "BuyerOrgMSP", 5439},
	{"investigator", "Investigator", "InvestigatorOrgMSP", 5440},
}

func findOrg(name string) (org, bool) {
	for _, o := range orgs {
		if o.Name == name {
			return o, true
		}
	}
	return org{}, false
}

type server struct {
	host     string
	switches []string
	banksURL string
	http     *http.Client
	actions  *http.Client

	mu    sync.Mutex
	pools map[string]*pgxpool.Pool
	pres  *presentation
}

type paymentRequest struct {
	RRN        string `json:"rrn"`
	PayerBank  string `json:"payerBank"`
	PayeeBank  string `json:"payeeBank"`
	Amount     int64  `json:"amount"`
	MerchantID string `json:"merchantId"`
	Switch     int    `json:"switch"`
}

type supplyIdentity struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Org       string `json:"org"`
	User      string `json:"user"`
	MSP       string `json:"msp"`
	Available bool   `json:"available"`
}

var supplyIdentities = []supplyIdentity{
	{"buyer-user1", "Buyer · User1", "buyer", "User1", "BuyerOrgMSP", false},
	{"banka-user2", "Bank A · User2", "banka", "User2", "BankAOrgMSP", false},
	{"banka-user3", "Bank A · User3", "banka", "User3", "BankAOrgMSP", false},
	{"bankb-user2", "Bank B · User2", "bankb", "User2", "BankBOrgMSP", false},
	{"bankb-user3", "Bank B · User3", "bankb", "User3", "BankBOrgMSP", false},
}

type supplyPartyRequest struct {
	Identity string `json:"identity"`
	PartyID  string `json:"partyId"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	Udyam    string `json:"udyam"`
	Class    string `json:"class"`
	BankID   string `json:"bankId"`
}

type supplyChainRequest struct {
	Identity         string `json:"identity"`
	ChainID          string `json:"chainId"`
	ObligationID     string `json:"obligationId"`
	Tier1ID          string `json:"tier1Id"`
	AcceptanceDate   int64  `json:"acceptanceDate"`
	AgreedCreditDays int    `json:"agreedCreditDays"`
	DueDate          int64  `json:"dueDate"`
	Amount           int64  `json:"amount"`
	InvoiceRef       string `json:"invoiceRef"`
}

type supplyObligationRequest struct {
	Identity         string `json:"identity"`
	ObligationID     string `json:"obligationId"`
	ChainID          string `json:"chainId"`
	CreditorID       string `json:"creditorId"`
	AcceptanceDate   int64  `json:"acceptanceDate"`
	AgreedCreditDays int    `json:"agreedCreditDays"`
	DueDate          int64  `json:"dueDate"`
	Amount           int64  `json:"amount"`
	InvoiceRef       string `json:"invoiceRef"`
}

type supplyActionRequest struct {
	Identity     string `json:"identity"`
	ObligationID string `json:"obligationId"`
	ChainID      string `json:"chainId"`
	PaymentRef   string `json:"paymentRef"`
}

type supplyTransactionResult struct {
	Function string          `json:"function"`
	TxID     string          `json:"txId"`
	Result   json.RawMessage `json:"result,omitempty"`
}

func validRecordID(v string) bool {
	if len(v) < 2 || len(v) > 40 {
		return false
	}
	for _, r := range v {
		if !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

func validRRN(v string) bool {
	return len(v) >= 6 && validRecordID(v)
}

func validBankID(v string) bool {
	return v == "BANKA" || v == "BANKB" || v == "SPONSORBANK"
}

func validatePaymentRequest(req paymentRequest, switchCount int) error {
	if !validRRN(req.RRN) {
		return errors.New("RRN must be 6-40 uppercase letters, digits, hyphens or underscores")
	}
	if req.Amount <= 0 {
		return errors.New("amount must be positive (in paise)")
	}
	if !validBankID(req.PayerBank) || !validBankID(req.PayeeBank) {
		return errors.New("payer and payee must be BANKA, BANKB or SPONSORBANK")
	}
	if req.PayerBank == req.PayeeBank {
		return errors.New("payer and payee banks must be different")
	}
	if req.MerchantID != "" && !validRecordID(req.MerchantID) {
		return errors.New("merchant ID must be 2-40 uppercase letters, digits, hyphens or underscores")
	}
	if req.Switch < -1 || req.Switch >= switchCount {
		return errors.New("selected switch is not configured")
	}
	return nil
}

func findSupplyIdentity(id string) (supplyIdentity, bool) {
	for _, identity := range supplyIdentities {
		if identity.ID == id {
			return identity, true
		}
	}
	return supplyIdentity{}, false
}

func availableSupplyIdentities() []supplyIdentity {
	root := os.Getenv("CLEARCHAIN_ORGS_DIR")
	if root == "" {
		root = filepath.Join("..", "clearchain-test-network", "organizations")
	}
	out := make([]supplyIdentity, 0, len(supplyIdentities))
	for _, identity := range supplyIdentities {
		domain := identity.Org + ".clearchain.com"
		msp := filepath.Join(root, "peerOrganizations", domain, "users", identity.User+"@"+domain, "msp")
		certs, certErr := os.ReadDir(filepath.Join(msp, "signcerts"))
		keys, keyErr := os.ReadDir(filepath.Join(msp, "keystore"))
		identity.Available = hasFile(certs, certErr) && hasFile(keys, keyErr)
		out = append(out, identity)
	}
	return out
}

func hasFile(entries []os.DirEntry, err error) bool {
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			return true
		}
	}
	return false
}

func validSupplyTerms(amount int64, invoice string) error {
	if amount <= 0 {
		return errors.New("amount must be positive (in paise)")
	}
	if strings.TrimSpace(invoice) == "" || len(invoice) > 64 {
		return errors.New("invoice reference is required and must be at most 64 characters")
	}
	return nil
}

func validateSupplyDates(acceptanceDate int64, agreedCreditDays int, dueDate int64) error {
	if acceptanceDate <= 0 || dueDate < acceptanceDate {
		return errors.New("acceptance date is required and due date cannot be before it")
	}
	if agreedCreditDays < 0 || agreedCreditDays > 365 {
		return errors.New("agreed credit days must be between 0 and 365")
	}
	return nil
}

func supplyTransient(amount int64, invoice string) (map[string][]byte, error) {
	raw, err := json.Marshal(map[string]any{"amount": amount, "invoiceRef": invoice})
	if err != nil {
		return nil, fmt.Errorf("encode private obligation terms: %w", err)
	}
	return map[string][]byte{"terms": raw}, nil
}

func validateSupplyPartyRequest(req supplyPartyRequest, identity supplyIdentity) error {
	if !validRecordID(req.PartyID) || req.Name == "" || len(req.Name) > 100 {
		return errors.New("party ID must be 2-40 uppercase letters, digits, hyphens or underscores; name is required")
	}
	if req.Role != "BUYER" && req.Role != "SUPPLIER" {
		return errors.New("role must be BUYER or SUPPLIER")
	}
	if !validBankID(req.BankID) {
		return errors.New("select BANKA, BANKB or SPONSORBANK")
	}
	if req.Role == "BUYER" {
		if req.Udyam != "" || req.Class != "" {
			return errors.New("Udyam and enterprise class apply to suppliers only")
		}
		if identity.Org != "buyer" {
			return errors.New("a buyer must register with the Buyer organization identity")
		}
		return nil
	}
	expectedBank := map[string]string{"banka": "BANKA", "bankb": "BANKB"}[identity.Org]
	if expectedBank == "" || req.BankID != expectedBank {
		return errors.New("a supplier must use its own Bank A or Bank B identity and bank")
	}
	if !udyamIDPattern.MatchString(req.Udyam) {
		return errors.New("supplier Udyam ID must look like UDYAM-XX-00-0000000")
	}
	if req.Class != "MICRO" && req.Class != "SMALL" && req.Class != "MEDIUM" {
		return errors.New("supplier enterprise class must be MICRO, SMALL or MEDIUM")
	}
	return nil
}

func submitSupplyTransaction(identityID, function string, args []string, transient map[string][]byte) (*supplyTransactionResult, error) {
	identity, ok := findSupplyIdentity(identityID)
	if !ok {
		return nil, fmt.Errorf("unknown local signing identity %q", identityID)
	}
	cl, err := fabric.Connect(identity.Org, identity.User, schema)
	if err != nil {
		return nil, fmt.Errorf("connect as %s: %w", identity.Label, err)
	}
	defer cl.Close()
	opts := []client.ProposalOption{
		client.WithArguments(args...),
		client.WithEndorsingOrganizations("BuyerOrgMSP", "BankAOrgMSP", "BankBOrgMSP"),
	}
	if len(transient) > 0 {
		opts = append(opts, client.WithTransient(transient))
	}
	result, commit, err := cl.Contract("supplychain").SubmitAsync(function, opts...)
	if err != nil {
		return nil, fmt.Errorf("submit %s as %s: %s", function, identity.Label, fabric.Describe(err))
	}
	status, err := commit.Status()
	if err != nil {
		return nil, fmt.Errorf("check %s commit status: %s", function, fabric.Describe(err))
	}
	if !status.Successful {
		return nil, fmt.Errorf("%s was not committed (transaction %s, validation %s)", function, status.TransactionID, status.Code)
	}
	return &supplyTransactionResult{Function: function, TxID: status.TransactionID, Result: result}, nil
}

func decodeLocalAction(w http.ResponseWriter, r *http.Request, out any) bool {
	if !isLocalActionRequest(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "supply-chain actions are available only from this machine"})
		return false
	}
	if err := decodeRequest(w, r, 16*1024, out); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid action request: " + err.Error()})
		return false
	}
	return true
}

func writeSupplyResult(w http.ResponseWriter, result *supplyTransactionResult, err error) {
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *server) registerSupplyParty(w http.ResponseWriter, r *http.Request) {
	var req supplyPartyRequest
	if !decodeLocalAction(w, r, &req) {
		return
	}
	identity, ok := findSupplyIdentity(req.Identity)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "select a supported local signing identity"})
		return
	}
	req.PartyID, req.Name, req.Role, req.BankID = strings.TrimSpace(req.PartyID), strings.TrimSpace(req.Name), strings.ToUpper(strings.TrimSpace(req.Role)), strings.ToUpper(strings.TrimSpace(req.BankID))
	req.Udyam, req.Class = strings.ToUpper(strings.TrimSpace(req.Udyam)), strings.ToUpper(strings.TrimSpace(req.Class))
	if err := validateSupplyPartyRequest(req, identity); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var randomAccount [32]byte
	if _, err := rand.Read(randomAccount[:]); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not generate a simulated account reference"})
		return
	}
	accountHash := sha256.Sum256(randomAccount[:])
	result, err := submitSupplyTransaction(req.Identity, "RegisterParty", []string{
		req.PartyID, req.Name, req.Role, req.Udyam, req.Class, req.BankID, hex.EncodeToString(accountHash[:]),
	}, nil)
	writeSupplyResult(w, result, err)
}

func (s *server) createSupplyChain(w http.ResponseWriter, r *http.Request) {
	var req supplyChainRequest
	if !decodeLocalAction(w, r, &req) {
		return
	}
	req.ChainID, req.ObligationID, req.Tier1ID, req.InvoiceRef = strings.TrimSpace(req.ChainID), strings.TrimSpace(req.ObligationID), strings.TrimSpace(req.Tier1ID), strings.TrimSpace(req.InvoiceRef)
	if !validRecordID(req.ChainID) || !validRecordID(req.ObligationID) || !validRecordID(req.Tier1ID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "chain, initial obligation and first supplier IDs must be valid uppercase IDs"})
		return
	}
	if err := validateSupplyDates(req.AcceptanceDate, req.AgreedCreditDays, req.DueDate); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := validSupplyTerms(req.Amount, req.InvoiceRef); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	transient, err := supplyTransient(req.Amount, req.InvoiceRef)
	if err != nil {
		writeSupplyResult(w, nil, err)
		return
	}
	result, err := submitSupplyTransaction(req.Identity, "CreateChain", []string{
		req.ChainID, req.ObligationID, req.Tier1ID, fmt.Sprint(req.AcceptanceDate),
		fmt.Sprint(req.AgreedCreditDays), fmt.Sprint(req.DueDate),
	}, transient)
	writeSupplyResult(w, result, err)
}

func (s *server) registerSupplyObligation(w http.ResponseWriter, r *http.Request) {
	var req supplyObligationRequest
	if !decodeLocalAction(w, r, &req) {
		return
	}
	req.ObligationID, req.ChainID, req.CreditorID, req.InvoiceRef = strings.TrimSpace(req.ObligationID), strings.TrimSpace(req.ChainID), strings.TrimSpace(req.CreditorID), strings.TrimSpace(req.InvoiceRef)
	if !validRecordID(req.ObligationID) || !validRecordID(req.ChainID) || !validRecordID(req.CreditorID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "obligation, chain and creditor IDs must be valid uppercase IDs"})
		return
	}
	if err := validateSupplyDates(req.AcceptanceDate, req.AgreedCreditDays, req.DueDate); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := validSupplyTerms(req.Amount, req.InvoiceRef); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	transient, err := supplyTransient(req.Amount, req.InvoiceRef)
	if err != nil {
		writeSupplyResult(w, nil, err)
		return
	}
	result, err := submitSupplyTransaction(req.Identity, "RegisterObligation", []string{
		req.ObligationID, req.ChainID, req.CreditorID, fmt.Sprint(req.AcceptanceDate),
		fmt.Sprint(req.AgreedCreditDays), fmt.Sprint(req.DueDate),
	}, transient)
	writeSupplyResult(w, result, err)
}

func (s *server) approveSupplyObligation(w http.ResponseWriter, r *http.Request) {
	var req supplyActionRequest
	if !decodeLocalAction(w, r, &req) {
		return
	}
	if !validRecordID(strings.TrimSpace(req.ObligationID)) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "select a valid obligation"})
		return
	}
	result, err := submitSupplyTransaction(req.Identity, "ApproveObligation", []string{strings.TrimSpace(req.ObligationID)}, nil)
	writeSupplyResult(w, result, err)
}

func (s *server) releaseSupplyChain(w http.ResponseWriter, r *http.Request) {
	var req supplyActionRequest
	if !decodeLocalAction(w, r, &req) {
		return
	}
	req.ChainID, req.PaymentRef = strings.TrimSpace(req.ChainID), strings.TrimSpace(req.PaymentRef)
	if !validRecordID(req.ChainID) || !validRecordID(req.PaymentRef) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "select a valid open chain and payment reference"})
		return
	}
	result, err := submitSupplyTransaction(req.Identity, "ReleasePayment", []string{req.ChainID, req.PaymentRef}, nil)
	writeSupplyResult(w, result, err)
}

func isLocalRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func localAPI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLocalRequest(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "dashboard APIs are available only from this machine"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLocalActionRequest(r *http.Request) bool {
	if !isLocalRequest(r) {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" || !strings.EqualFold(u.Host, r.Host) {
			return false
		}
	}
	return true
}

func decodeRequest(w http.ResponseWriter, r *http.Request, maxBytes int64, out any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		if err == nil {
			return errors.New("request must contain one JSON value")
		}
		return err
	}
	return nil
}

func (s *server) submitPayment(w http.ResponseWriter, r *http.Request) {
	if !isLocalActionRequest(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "interactive simulator controls are available only from this machine"})
		return
	}
	var req paymentRequest
	if err := decodeRequest(w, r, 16*1024, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payment request: " + err.Error()})
		return
	}
	if err := validatePaymentRequest(req, len(s.switches)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	switchIndex := req.Switch
	autoSelected := switchIndex == -1
	switchName := ""
	if autoSelected {
		switchIndex = -1
		for i, sw := range s.switchStates() {
			if up, _ := sw["up"].(bool); up {
				switchIndex = i
				if state, ok := sw["state"].(map[string]any); ok {
					switchName, _ = state["switch"].(string)
				}
				break
			}
		}
		if switchIndex == -1 {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "no configured payment switch is available"})
			return
		}
	}
	if switchIndex < 0 || switchIndex >= len(s.switches) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "selected switch is not configured"})
		return
	}
	switchReq := struct {
		RRN        string `json:"rrn"`
		PayerBank  string `json:"payerBank"`
		PayeeBank  string `json:"payeeBank"`
		Amount     int64  `json:"amount"`
		MerchantID string `json:"merchantId"`
	}{
		RRN: req.RRN, PayerBank: req.PayerBank, PayeeBank: req.PayeeBank,
		Amount: req.Amount, MerchantID: req.MerchantID,
	}
	payload, err := json.Marshal(switchReq)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not encode payment request"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, s.switches[switchIndex]+"/pay", bytes.NewReader(payload))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create switch request"})
		return
	}
	hreq.Header.Set("Content-Type", "application/json")
	resp, err := s.actions.Do(hreq)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "payment switch request failed: " + err.Error()})
		return
	}
	defer resp.Body.Close()
	const maxSwitchResponse = 64 * 1024
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSwitchResponse+1))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "could not read payment switch response: " + err.Error()})
		return
	}
	if len(body) > maxSwitchResponse {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "payment switch response exceeded the size limit"})
		return
	}
	if resp.StatusCode >= http.StatusBadRequest {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": strings.TrimSpace(string(body))})
		return
	}
	var result map[string]json.RawMessage
	if err := json.Unmarshal(body, &result); err != nil || result == nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "payment switch returned an invalid response"})
		return
	}
	if switchName == "" {
		switchName = fmt.Sprintf("Switch %d", switchIndex+1)
	}
	result["routedBy"], _ = json.Marshal(switchName)
	result["autoSelected"], _ = json.Marshal(autoSelected)
	routed, err := json.Marshal(result)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "could not encode switch result"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(routed)
}

func (s *server) setBankMode(w http.ResponseWriter, r *http.Request) {
	if !isLocalActionRequest(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "interactive simulator controls are available only from this machine"})
		return
	}
	var req struct {
		Bank string `json:"bank"`
		Mode string `json:"mode"`
	}
	if err := decodeRequest(w, r, 4*1024, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid bank mode request"})
		return
	}
	if req.Bank != "BANKA" && req.Bank != "BANKB" && req.Bank != "SPONSORBANK" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown simulator bank"})
		return
	}
	if req.Mode != "healthy" && req.Mode != "degraded" && req.Mode != "down" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "mode must be healthy, degraded or down"})
		return
	}
	payload, err := json.Marshal(map[string]string{"mode": req.Mode})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not encode simulator mode"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, s.banksURL+"/admin/bank/"+url.PathEscape(req.Bank)+"/mode", bytes.NewReader(payload))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create simulator request"})
		return
	}
	hreq.Header.Set("Content-Type", "application/json")
	resp, err := s.actions.Do(hreq)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "bank simulator request failed: " + err.Error()})
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusBadRequest {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": strings.TrimSpace(string(body))})
		return
	}
	var result json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "bank simulator returned an invalid response"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(result)
}

type presentation struct {
	mu      sync.Mutex
	running bool
	stage   int
	name    string
	err     string
	output  []string
	started time.Time
	cancel  context.CancelFunc
	pid     int
}

func (p *presentation) status() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	output := append([]string(nil), p.output...)
	return map[string]any{
		"running": p.running,
		"stage":   p.stage,
		"name":    p.name,
		"error":   p.err,
		"started": p.started,
		"output":  output,
	}
}

func (p *presentation) appendLine(line string) {
	line = ansiEscape.ReplaceAllString(line, "")
	p.mu.Lock()
	defer p.mu.Unlock()
	p.output = append(p.output, line)
	if len(p.output) > 500 {
		p.output = p.output[len(p.output)-500:]
	}
}

func presentationPorts(stage int) []int {
	switch stage {
	case 1:
		return []int{9100, 9101, 9102, 9110}
	case 2:
		return []int{9100, 9101, 9102, 9103, 9104, 9105, 9110}
	case 0:
		return []int{9100, 9101, 9102, 9103, 9104, 9105, 9110}
	default:
		return nil
	}
}

func occupiedPresentationPorts(stage int) []int {
	var occupied []int
	for _, port := range presentationPorts(stage) {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", fmt.Sprint(port)), 100*time.Millisecond)
		if err != nil {
			continue
		}
		conn.Close()
		occupied = append(occupied, port)
	}
	return occupied
}

func (p *presentation) start(stage int) error {
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("cannot locate demo scripts: %w", err)
	}
	p.mu.Lock()
	if p.running {
		p.mu.Unlock()
		return errors.New("a presentation stage is already running")
	}
	names := map[int]string{
		1: "Health-aware, fail-fast routing",
		2: "Instant merchant settlement",
		3: "Multi-tier supply-chain payments",
		4: "Targeted fraud recovery",
	}
	scripts := map[int]string{
		1: "demo-pillar1.sh",
		2: "demo-pillar2.sh",
		3: "demo-pillar3.sh",
		4: "demo-pillar4.sh",
	}
	var stages []int
	if stage == 0 {
		stages = []int{1, 2, 3, 4}
	} else if _, ok := names[stage]; ok {
		stages = []int{stage}
	} else {
		p.mu.Unlock()
		return errors.New("unknown presentation stage")
	}
	if occupied := occupiedPresentationPorts(stage); len(occupied) > 0 {
		ports := make([]string, len(occupied))
		for i, port := range occupied {
			ports[i] = fmt.Sprint(port)
		}
		p.mu.Unlock()
		return fmt.Errorf("scenario ports %s are already in use; stop manually started bank, operator, adapter, aggregator, watcher and switch services, keep the dashboard running, then retry. No scenario was started", strings.Join(ports, ", "))
	}
	for _, stageNo := range stages {
		script := filepath.Join(cwd, scripts[stageNo])
		if _, err := os.Stat(script); err != nil {
			p.mu.Unlock()
			return fmt.Errorf("demo script %s is unavailable from %s: %w", scripts[stageNo], cwd, err)
		}
	}
	p.running = true
	p.stage = stages[0]
	p.name = names[p.stage]
	p.err = ""
	p.started = time.Now()
	p.output = []string{"Starting the ClearChain judge presentation ..."}
	p.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	p.mu.Lock()
	p.cancel = cancel
	p.mu.Unlock()

	go func() {
		defer cancel()
		for _, stageNo := range stages {
			p.mu.Lock()
			p.stage = stageNo
			p.name = names[stageNo]
			p.output = append(p.output, "== "+names[stageNo]+" ==")
			p.mu.Unlock()

			cmd := exec.CommandContext(ctx, "./"+scripts[stageNo])
			cmd.Dir = cwd
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				p.finish(err)
				return
			}
			stderr, err := cmd.StderrPipe()
			if err != nil {
				p.finish(err)
				return
			}
			if err := cmd.Start(); err != nil {
				p.finish(err)
				return
			}
			p.mu.Lock()
			p.pid = cmd.Process.Pid
			p.mu.Unlock()
			var wg sync.WaitGroup
			readLines := func(r *bufio.Scanner) {
				defer wg.Done()
				for r.Scan() {
					p.appendLine(r.Text())
				}
			}
			wg.Add(2)
			go readLines(bufio.NewScanner(stdout))
			go readLines(bufio.NewScanner(stderr))
			wg.Wait()
			if err := cmd.Wait(); err != nil {
				p.finish(err)
				return
			}
		}
		p.finish(nil)
	}()
	return nil
}

func (p *presentation) stop() {
	p.mu.Lock()
	cancel := p.cancel
	pid := p.pid
	p.mu.Unlock()
	if pid > 0 {
		_ = syscall.Kill(-pid, syscall.SIGTERM)
	}
	if cancel != nil {
		cancel()
		p.appendLine("Stopped by presenter.")
	}
}

func (p *presentation) finish(err error) {
	p.mu.Lock()
	p.running = false
	p.cancel = nil
	p.pid = 0
	if err != nil {
		p.err = err.Error()
		p.output = append(p.output, "Stage failed: "+err.Error())
	} else {
		p.output = append(p.output, "Stage complete.")
	}
	p.mu.Unlock()
}

func (s *server) pool(ctx context.Context, o org) (*pgxpool.Pool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.pools[o.Name]; p != nil {
		return p, nil
	}
	dsn := fmt.Sprintf("postgres://yugabyte:yugabyte@%s:%d/yugabyte?sslmode=disable&pool_max_conns=4", s.host, o.DBPort)
	p, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, err
	}
	s.pools[o.Name] = p
	return p, nil
}

// doc is one state entry: its chaincode key and JSON value.
type doc struct {
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

// readTable returns every entry in one chaincode's table (or one of its
// private collections), with the table prefix stripped from each key.
func readTable(ctx context.Context, p *pgxpool.Pool, table string) ([]doc, error) {
	rows, err := p.Query(ctx, fmt.Sprintf(`select key, db_value from %s."%s"`, schema, table))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []doc
	for rows.Next() {
		var key []byte
		var val []byte
		if err := rows.Scan(&key, &val); err != nil {
			return nil, err
		}
		// Drunix stores keys as "d<table>\x00<chaincode key>".
		if i := bytes.IndexByte(key, 0); i >= 0 {
			key = key[i+1:]
		}
		if len(val) == 0 {
			val = []byte("null")
		}
		out = append(out, doc{Key: string(key), Value: val})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, rows.Err()
}

func tables(ctx context.Context, p *pgxpool.Pool) (map[string]bool, error) {
	rows, err := p.Query(ctx, `select table_name from information_schema.tables where table_schema = $1`, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out[n] = true
	}
	return out, rows.Err()
}

// byPrefix groups entries by the part of the key before the first ':'.
func byPrefix(docs []doc) map[string][]json.RawMessage {
	out := map[string][]json.RawMessage{}
	for _, d := range docs {
		prefix := d.Key
		if i := strings.IndexByte(prefix, ':'); i >= 0 {
			prefix = prefix[:i]
		}
		out[prefix] = append(out[prefix], d.Value)
	}
	return out
}

// settlementSummary aggregates in SQL rather than shipping every payment.
func settlementSummary(ctx context.Context, p *pgxpool.Pool) (map[string]any, error) {
	out := map[string]any{}
	byStatus := map[string]map[string]int64{}
	rows, err := p.Query(ctx, `select db_value->>'status', count(*), coalesce(sum((db_value->>'amount')::bigint), 0)
		from mychannel.settlement where db_value->>'docType' = 'payment' group by 1`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var st string
		var n, amt int64
		if err := rows.Scan(&st, &n, &amt); err != nil {
			rows.Close()
			return nil, err
		}
		byStatus[st] = map[string]int64{"count": n, "amount": amt}
	}
	rows.Close()
	out["payments"] = byStatus

	var float, lanes int64
	if err := p.QueryRow(ctx, `select coalesce(sum((db_value->>'balance')::bigint), 0), count(*)
		from mychannel.settlement where db_value->>'docType' = 'lane'`).Scan(&float, &lanes); err != nil {
		return nil, err
	}
	out["float"] = map[string]int64{"total": float, "lanes": lanes}

	var n, gross, merchant, fee, gst int64
	if err := p.QueryRow(ctx, `select count(*), coalesce(sum((db_value->>'gross')::bigint), 0),
		coalesce(sum((db_value->>'merchantAmount')::bigint), 0), coalesce(sum((db_value->>'fee')::bigint), 0),
		coalesce(sum((db_value->>'gst')::bigint), 0)
		from mychannel.settlement where db_value->>'docType' = 'payout'`).Scan(&n, &gross, &merchant, &fee, &gst); err != nil {
		return nil, err
	}
	out["payouts"] = map[string]int64{"count": n, "gross": gross, "merchant": merchant, "fee": fee, "gst": gst}

	rows, err = p.Query(ctx, `select db_value from mychannel.settlement where db_value->>'docType' = 'reversal'
		order by (db_value->>'reversedAt')::bigint desc limit 8`)
	if err != nil {
		return nil, err
	}
	var revs []json.RawMessage
	for rows.Next() {
		var v []byte
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return nil, err
		}
		revs = append(revs, v)
	}
	rows.Close()
	out["reversals"] = revs
	return out, nil
}

func settlementPayments(ctx context.Context, p *pgxpool.Pool) ([]json.RawMessage, error) {
	present, err := tables(ctx, p)
	if err != nil {
		return nil, err
	}
	if !present["settlement"] {
		return []json.RawMessage{}, nil
	}
	rows, err := p.Query(ctx, `select db_value from mychannel.settlement
		where db_value->>'docType' = 'payment'
		order by (db_value->>'recordedAt')::bigint desc limit 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []json.RawMessage{}
	for rows.Next() {
		var v []byte
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func settlementForRRN(ctx context.Context, p *pgxpool.Pool, rrn string) (map[string]json.RawMessage, error) {
	present, err := tables(ctx, p)
	if err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	if !present["settlement"] {
		return out, nil
	}
	rows, err := p.Query(ctx, `select db_value from mychannel.settlement where db_value->>'rrn' = $1`, rrn)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var record struct {
			DocType string `json:"docType"`
		}
		if err := json.Unmarshal(raw, &record); err != nil {
			return nil, fmt.Errorf("decode settlement record for %s: %w", rrn, err)
		}
		switch record.DocType {
		case "payment", "payout", "reversal":
			out[record.DocType] = raw
		}
	}
	return out, rows.Err()
}

func (s *server) bankSimulatorState() map[string]any {
	out := map[string]any{"up": false}
	resp, err := s.http.Get(s.banksURL + "/admin/state")
	if err != nil {
		out["error"] = err.Error()
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusBadRequest {
		out["error"] = fmt.Sprintf("bank simulator returned %s", resp.Status)
		return out
	}
	var banks []json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&banks); err != nil {
		out["error"] = "bank simulator returned invalid state"
		return out
	}
	out["up"], out["banks"] = true, banks
	return out
}

func (s *server) bankPayment(bank, rrn string) (json.RawMessage, error) {
	endpoint := s.banksURL + "/bank/" + url.PathEscape(bank) + "/payment/" + url.PathEscape(rrn)
	resp, err := s.http.Get(endpoint)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusBadRequest {
		return nil, fmt.Errorf("bank simulator returned %s", resp.Status)
	}
	var record json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&record); err != nil {
		return nil, err
	}
	return record, nil
}

func (s *server) transactionTrace(ctx context.Context, o org, rrn, payer, payee string) (map[string]any, error) {
	p, err := s.pool(ctx, o)
	if err != nil {
		return nil, err
	}
	ledger, err := settlementForRRN(ctx, p, rrn)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"rrn": rrn, "ledger": ledger, "switches": s.switchStates()}
	activity := map[string]any{}
	for _, bank := range []string{payer, payee} {
		record, err := s.bankPayment(bank, rrn)
		if err != nil {
			activity[bank] = map[string]any{"available": false, "error": err.Error()}
			continue
		}
		activity[bank] = map[string]any{"available": true, "record": record}
	}
	out["bankActivity"] = activity
	return out, nil
}

type fraudAccountRef struct {
	BankID      string `json:"bankId"`
	AccountHash string `json:"accountHash"`
	HoldID      string `json:"holdId"`
	HoldStatus  string `json:"holdStatus"`
	PlacedAt    int64  `json:"placedAt"`
}

func (s *server) fraudAccountSnapshots(ctx context.Context, o org) (map[string]any, error) {
	bankID := map[string]string{"banka": "BANKA", "bankb": "BANKB", "sponsorbank": "SPONSORBANK"}[o.Name]
	if bankID == "" {
		return map[string]any{
			"available": true,
			"accounts":  []any{},
			"message":   "Account balances are shown only from the holding bank's simulator perspective.",
		}, nil
	}
	p, err := s.pool(ctx, o)
	if err != nil {
		return nil, err
	}
	present, err := tables(ctx, p)
	if err != nil {
		return nil, err
	}
	if !present["fraudhold"] {
		return map[string]any{"available": true, "accounts": []any{}}, nil
	}
	docs, err := readTable(ctx, p, "fraudhold")
	if err != nil {
		return nil, err
	}
	latest := map[string]fraudAccountRef{}
	for _, d := range docs {
		if !strings.HasPrefix(d.Key, "hold:") {
			continue
		}
		var h fraudAccountRef
		if err := json.Unmarshal(d.Value, &h); err != nil {
			return nil, fmt.Errorf("decode fraud hold %s: %w", d.Key, err)
		}
		if !validBankID(h.BankID) || h.AccountHash == "" {
			return nil, fmt.Errorf("fraud hold %s has an invalid bank or account reference", d.Key)
		}
		if h.BankID != bankID {
			continue
		}
		key := h.BankID + "/" + h.AccountHash
		if old, ok := latest[key]; !ok || h.PlacedAt > old.PlacedAt {
			latest[key] = h
		}
	}
	refs := make([]fraudAccountRef, 0, len(latest))
	for _, ref := range latest {
		refs = append(refs, ref)
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].PlacedAt > refs[j].PlacedAt })
	if len(refs) > 12 {
		refs = refs[:12]
	}

	type snapshot struct {
		fraudAccountRef
		Available bool           `json:"available"`
		Error     string         `json:"error,omitempty"`
		Account   map[string]any `json:"account,omitempty"`
	}
	out := make([]snapshot, len(refs))
	var wg sync.WaitGroup
	for i, ref := range refs {
		wg.Add(1)
		go func(i int, ref fraudAccountRef) {
			defer wg.Done()
			row := snapshot{fraudAccountRef: ref}
			endpoint := s.banksURL + "/bank/" + url.PathEscape(ref.BankID) + "/account/" + url.PathEscape(ref.AccountHash)
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
			if err != nil {
				row.Error = "could not create simulator account request: " + err.Error()
				out[i] = row
				return
			}
			resp, err := s.http.Do(req)
			if err != nil {
				row.Error = "bank simulator account query failed: " + err.Error()
				out[i] = row
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode >= http.StatusBadRequest {
				row.Error = fmt.Sprintf("bank simulator returned %s", resp.Status)
				out[i] = row
				return
			}
			if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&row.Account); err != nil {
				row.Error = "bank simulator returned an invalid account record: " + err.Error()
				out[i] = row
				return
			}
			row.Available = true
			out[i] = row
		}(i, ref)
	}
	wg.Wait()
	return map[string]any{"available": true, "accounts": out}, nil
}

func (s *server) state(ctx context.Context, o org) (map[string]any, error) {
	p, err := s.pool(ctx, o)
	if err != nil {
		return nil, err
	}
	present, err := tables(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("%s's database on port %d: %w", o.Label, o.DBPort, err)
	}
	out := map[string]any{"org": o, "readAt": time.Now().UTC().Format(time.RFC3339)}

	// Private collections in this org's database, and those it knows of only by hash.
	held, hashedOnly := []string{}, []string{}
	for t := range present {
		if i := strings.Index(t, "$$p"); i > 0 {
			held = append(held, t)
		}
	}
	for t := range present {
		if i := strings.Index(t, "$$h"); i > 0 && !present[t[:i]+"$$p"+t[i+3:]] {
			hashedOnly = append(hashedOnly, t)
		}
	}
	sort.Strings(held)
	sort.Strings(hashedOnly)
	out["privateHeld"], out["privateHashedOnly"] = held, hashedOnly

	load := func(table string) ([]doc, error) {
		if !present[table] {
			return nil, nil
		}
		return readTable(ctx, p, table)
	}

	hf, err := load("healthflag")
	if err != nil {
		return nil, err
	}
	out["healthflag"] = byPrefix(hf)
	hfPrivate, err := load("healthflag$$phealthObservations")
	if err != nil {
		return nil, err
	}
	out["healthObservations"] = byPrefix(hfPrivate)["obs"]
	out["healthObservationsMember"] = present["healthflag$$phealthObservations"]

	if present["settlement"] {
		sum, err := settlementSummary(ctx, p)
		if err != nil {
			return nil, err
		}
		out["settlement"] = sum
	}

	sc, err := load("supplychain")
	if err != nil {
		return nil, err
	}
	scPriv, err := load("supplychain$$pscTerms")
	if err != nil {
		return nil, err
	}
	out["supplychain"] = map[string]any{"public": byPrefix(sc), "private": byPrefix(scPriv), "member": present["supplychain$$pscTerms"]}

	fh, err := load("fraudhold")
	if err != nil {
		return nil, err
	}
	details := map[string]json.RawMessage{}
	for _, t := range held {
		if !strings.HasPrefix(t, "fraudhold$$p") {
			continue
		}
		docs, err := load(t)
		if err != nil {
			return nil, err
		}
		for _, d := range docs {
			details[d.Key] = d.Value
		}
	}
	out["fraudhold"] = map[string]any{"public": byPrefix(fh), "details": details}
	return out, nil
}

// switchStates fetches each switch's live state; a switch that is not
// running is reported as such rather than failing the page.
func (s *server) switchStates() []map[string]any {
	out := make([]map[string]any, len(s.switches))
	var wg sync.WaitGroup
	for i, u := range s.switches {
		wg.Add(1)
		go func(i int, u string) {
			defer wg.Done()
			row := map[string]any{"url": u, "up": false}
			resp, err := s.http.Get(u + "/state")
			if err == nil {
				defer resp.Body.Close()
				if resp.StatusCode >= http.StatusBadRequest {
					out[i] = row
					return
				}
				var st map[string]any
				if json.NewDecoder(resp.Body).Decode(&st) == nil {
					if name, ok := st["switch"].(string); !ok || name == "" {
						out[i] = row
						return
					}
					if r, ok := st["recent"].([]any); ok && len(r) > 10 {
						st["recent"] = r[len(r)-10:]
					}
					row["up"], row["state"] = true, st
				}
			}
			out[i] = row
		}(i, u)
	}
	wg.Wait()
	return out
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	host := flag.String("db-host", "localhost", "host where the org databases are published")
	switches := flag.String("switches", "http://localhost:9100,http://localhost:9110", "switch base URLs, comma-separated")
	banks := flag.String("banks", "http://localhost:9101", "bank simulator base URL")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	s := &server{
		host: *host, banksURL: strings.TrimSuffix(*banks, "/"),
		http:    &http.Client{Timeout: 800 * time.Millisecond},
		actions: &http.Client{Timeout: 21 * time.Second},
		pools:   map[string]*pgxpool.Pool{}, pres: &presentation{},
	}
	for _, u := range strings.Split(*switches, ",") {
		if u = strings.TrimSpace(u); u != "" {
			s.switches = append(s.switches, strings.TrimSuffix(u, "/"))
		}
	}

	web, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	files := http.FileServer(http.FS(web))
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		files.ServeHTTP(w, r)
	}))
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("GET /api/orgs", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, orgs)
	})
	apiMux.HandleFunc("GET /api/supply/identities", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, availableSupplyIdentities())
	})
	apiMux.HandleFunc("POST /api/supply/party", s.registerSupplyParty)
	apiMux.HandleFunc("POST /api/supply/chain", s.createSupplyChain)
	apiMux.HandleFunc("POST /api/supply/obligation", s.registerSupplyObligation)
	apiMux.HandleFunc("POST /api/supply/approve", s.approveSupplyObligation)
	apiMux.HandleFunc("POST /api/supply/release", s.releaseSupplyChain)
	apiMux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		o, ok := findOrg(r.URL.Query().Get("org"))
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown org"})
			return
		}
		qctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		st, err := s.state(qctx, o)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, st)
	})
	apiMux.HandleFunc("GET /api/switches", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.switchStates())
	})
	apiMux.HandleFunc("GET /api/banks", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.bankSimulatorState())
	})
	apiMux.HandleFunc("POST /api/bank-mode", s.setBankMode)
	apiMux.HandleFunc("POST /api/pay", s.submitPayment)
	apiMux.HandleFunc("GET /api/payments", func(w http.ResponseWriter, r *http.Request) {
		o, ok := findOrg(r.URL.Query().Get("org"))
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown org"})
			return
		}
		qctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		p, err := s.pool(qctx, o)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		rows, err := settlementPayments(qctx, p)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, rows)
	})
	apiMux.HandleFunc("GET /api/trace", func(w http.ResponseWriter, r *http.Request) {
		o, ok := findOrg(r.URL.Query().Get("org"))
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown org"})
			return
		}
		rrn := r.URL.Query().Get("rrn")
		payer, payee := r.URL.Query().Get("payerBank"), r.URL.Query().Get("payeeBank")
		if !validRRN(rrn) || !validBankID(payer) || !validBankID(payee) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid RRN, payer bank and payee bank are required"})
			return
		}
		qctx, cancel := context.WithTimeout(r.Context(), 7*time.Second)
		defer cancel()
		trace, err := s.transactionTrace(qctx, o, rrn, payer, payee)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, trace)
	})
	apiMux.HandleFunc("GET /api/fraud-accounts", func(w http.ResponseWriter, r *http.Request) {
		o, ok := findOrg(r.URL.Query().Get("org"))
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown org"})
			return
		}
		qctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		snapshots, err := s.fraudAccountSnapshots(qctx, o)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, snapshots)
	})
	apiMux.HandleFunc("GET /api/presentation", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.pres.status())
	})
	apiMux.HandleFunc("POST /api/presentation/run", func(w http.ResponseWriter, r *http.Request) {
		if !isLocalActionRequest(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "presentation controls are available only from this machine"})
			return
		}
		var req struct {
			Stage int `json:"stage"`
		}
		if err := decodeRequest(w, r, 4*1024, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid stage request"})
			return
		}
		if err := s.pres.start(req.Stage); err != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusAccepted, s.pres.status())
	})
	apiMux.HandleFunc("POST /api/presentation/stop", func(w http.ResponseWriter, r *http.Request) {
		if !isLocalActionRequest(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "presentation controls are available only from this machine"})
			return
		}
		s.pres.stop()
		writeJSON(w, http.StatusOK, s.pres.status())
	})
	mux.Handle("/api/", localAPI(apiMux))

	srv := &http.Server{Addr: *addr, Handler: mux}
	go func() {
		<-ctx.Done()
		srv.Close()
		s.mu.Lock()
		for _, p := range s.pools {
			p.Close()
		}
		s.mu.Unlock()
	}()
	log.Printf("ClearChain dashboard on http://%s (databases on %s, switches %v, bank simulator %s)", *addr, *host, s.switches, s.banksURL)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
