package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
)

// account is a customer account in a bank's core system. Liens mark money that
// may not leave the account; everything else stays usable.
type account struct {
	Balance int64            `json:"balance"`
	Liens   map[string]int64 `json:"liens"`  // by hold ID
	Frozen  bool             `json:"frozen"` // a whole-account freeze, for comparison
	Opened  bool             `json:"opened"`
}

func (a *account) liened() int64 {
	var sum int64
	for _, v := range a.Liens {
		sum += v
	}
	return sum
}

func (a *account) usable() int64 {
	if a.Frozen {
		return 0
	}
	if u := a.Balance - a.liened(); u > 0 {
		return u
	}
	return 0
}

type accounts struct {
	mu   sync.Mutex
	byID map[string]*account // bank + "/" + account hash
}

func (s *server) acct(bank, hash string) *account {
	s.accts.mu.Lock()
	defer s.accts.mu.Unlock()
	key := bank + "/" + hash
	a := s.accts.byID[key]
	if a == nil {
		a = &account{Liens: map[string]int64{}}
		s.accts.byID[key] = a
	}
	return a
}

type acctReq struct {
	AccountHash string       `json:"accountHash"`
	Amount      int64        `json:"amount"`
	HoldID      string       `json:"holdId"`
	ToBank      string       `json:"toBank"`
	ToAccount   string       `json:"toAccountHash"`
	HoldChanges []lienChange `json:"holdChanges"`
}

type lienChange struct {
	HoldID    string `json:"holdId"`
	Recovered int64  `json:"recovered"`
	Remaining int64  `json:"remaining"`
}

func (s *server) decodeAcct(w http.ResponseWriter, r *http.Request) (string, acctReq, bool) {
	bank := r.PathValue("bank")
	var req acctReq
	if s.bank(bank) == nil || json.NewDecoder(r.Body).Decode(&req) != nil || !validAccountHash(req.AccountHash) {
		http.Error(w, "unknown bank, or accountHash must be a lowercase SHA-256 digest", http.StatusBadRequest)
		return "", req, false
	}
	return bank, req, true
}

func validAccountHash(hash string) bool {
	return len(hash) == 64 && strings.Trim(hash, "0123456789abcdef") == ""
}

func validHoldID(id string) bool {
	if len(id) < 4 || len(id) > 40 {
		return false
	}
	for _, r := range id {
		if !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

func checkedAdd(a, b int64) (int64, bool) {
	if b > 0 && a > int64(^uint64(0)>>1)-b {
		return 0, false
	}
	return a + b, true
}

func (s *server) acctView(bank, hash string) map[string]any {
	a := s.acct(bank, hash)
	s.accts.mu.Lock()
	defer s.accts.mu.Unlock()
	ids := make([]string, 0, len(a.Liens))
	for id := range a.Liens {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return map[string]any{"bank": bank, "accountHash": hash, "balance": a.Balance, "liened": a.liened(),
		"usable": a.usable(), "frozen": a.Frozen, "lienHolds": ids}
}

func (s *server) registerAccountRoutes(mux *http.ServeMux) {
	// Set an account's opening balance.
	mux.HandleFunc("POST /bank/{bank}/account", func(w http.ResponseWriter, r *http.Request) {
		bank, req, ok := s.decodeAcct(w, r)
		if !ok {
			return
		}
		a := s.acct(bank, req.AccountHash)
		s.accts.mu.Lock()
		if req.Amount < 0 {
			s.accts.mu.Unlock()
			http.Error(w, "opening balance cannot be negative", http.StatusBadRequest)
			return
		}
		if a.Opened {
			s.accts.mu.Unlock()
			http.Error(w, "account is already open", http.StatusConflict)
			return
		}
		a.Balance = req.Amount
		a.Opened = true
		s.accts.mu.Unlock()
		writeJSON(w, s.acctView(bank, req.AccountHash))
	})
	mux.HandleFunc("GET /bank/{bank}/account/{hash}", func(w http.ResponseWriter, r *http.Request) {
		if s.bank(r.PathValue("bank")) == nil {
			http.Error(w, "unknown bank", http.StatusNotFound)
			return
		}
		writeJSON(w, s.acctView(r.PathValue("bank"), r.PathValue("hash")))
	})
	// Move money between two accounts; the debit is refused if it would touch liened money.
	mux.HandleFunc("POST /bank/{bank}/transfer", func(w http.ResponseWriter, r *http.Request) {
		bank, req, ok := s.decodeAcct(w, r)
		if !ok {
			return
		}
		if s.bank(req.ToBank) == nil || !validAccountHash(req.ToAccount) || req.Amount <= 0 {
			http.Error(w, "toBank, toAccountHash and a positive amount are required", http.StatusBadRequest)
			return
		}
		from, to := s.acct(bank, req.AccountHash), s.acct(req.ToBank, req.ToAccount)
		s.accts.mu.Lock()
		if !from.Opened || !to.Opened {
			s.accts.mu.Unlock()
			http.Error(w, "source and destination accounts must be open", http.StatusConflict)
			return
		}
		if from == to {
			s.accts.mu.Unlock()
			http.Error(w, "source and destination accounts must differ", http.StatusBadRequest)
			return
		}
		if req.Amount > from.usable() {
			usable := from.usable()
			s.accts.mu.Unlock()
			http.Error(w, fmt.Sprintf("refused: only %d paise of this account is usable", usable), http.StatusForbidden)
			return
		}
		newBalance, ok := checkedAdd(to.Balance, req.Amount)
		if !ok {
			s.accts.mu.Unlock()
			http.Error(w, "destination balance would overflow", http.StatusConflict)
			return
		}
		from.Balance -= req.Amount
		to.Balance = newBalance
		s.accts.mu.Unlock()
		writeJSON(w, s.acctView(bank, req.AccountHash))
	})
	// Mark a lien for one hold.
	mux.HandleFunc("POST /bank/{bank}/lien", func(w http.ResponseWriter, r *http.Request) {
		bank, req, ok := s.decodeAcct(w, r)
		if !ok {
			return
		}
		if !validHoldID(req.HoldID) || req.Amount <= 0 {
			http.Error(w, "holdId and a positive amount are required", http.StatusBadRequest)
			return
		}
		a := s.acct(bank, req.AccountHash)
		s.accts.mu.Lock()
		if !a.Opened {
			s.accts.mu.Unlock()
			http.Error(w, "account is not open", http.StatusConflict)
			return
		}
		if old, exists := a.Liens[req.HoldID]; exists {
			s.accts.mu.Unlock()
			if old != req.Amount {
				http.Error(w, "holdId already exists with a different amount", http.StatusConflict)
				return
			}
			writeJSON(w, s.acctView(bank, req.AccountHash))
			return
		}
		if req.Amount > a.usable() {
			usable := a.usable()
			s.accts.mu.Unlock()
			http.Error(w, fmt.Sprintf("lien exceeds the %d paise usable balance", usable), http.StatusConflict)
			return
		}
		a.Liens[req.HoldID] = req.Amount
		s.accts.mu.Unlock()
		writeJSON(w, s.acctView(bank, req.AccountHash))
	})
	// Freeze or unfreeze the whole account: what banks do today without targeted holds.
	mux.HandleFunc("POST /bank/{bank}/freeze", func(w http.ResponseWriter, r *http.Request) {
		bank, req, ok := s.decodeAcct(w, r)
		if !ok {
			return
		}
		a := s.acct(bank, req.AccountHash)
		s.accts.mu.Lock()
		if !a.Opened {
			s.accts.mu.Unlock()
			http.Error(w, "account is not open", http.StatusConflict)
			return
		}
		a.Frozen = req.Amount != 0
		s.accts.mu.Unlock()
		writeJSON(w, s.acctView(bank, req.AccountHash))
	})
	// Carry out a court order and retain any amount that was not recovered.
	mux.HandleFunc("POST /bank/{bank}/recover", func(w http.ResponseWriter, r *http.Request) {
		bank, req, ok := s.decodeAcct(w, r)
		if !ok {
			return
		}
		a := s.acct(bank, req.AccountHash)
		s.accts.mu.Lock()
		if !a.Opened {
			s.accts.mu.Unlock()
			http.Error(w, "account is not open", http.StatusConflict)
			return
		}
		if req.Amount <= 0 || req.Amount > a.Balance {
			s.accts.mu.Unlock()
			http.Error(w, "recovery must be positive and cannot exceed the liened balance", http.StatusConflict)
			return
		}
		if len(req.HoldChanges) == 0 || len(req.HoldChanges) != len(a.Liens) {
			s.accts.mu.Unlock()
			http.Error(w, "hold changes must account for every lien on the account", http.StatusConflict)
			return
		}
		seen := make(map[string]bool, len(req.HoldChanges))
		var recovered int64
		for _, change := range req.HoldChanges {
			old, exists := a.Liens[change.HoldID]
			next, ok := checkedAdd(change.Recovered, change.Remaining)
			if !validHoldID(change.HoldID) || seen[change.HoldID] || !exists ||
				change.Recovered < 0 || change.Remaining < 0 || !ok || next != old {
				s.accts.mu.Unlock()
				http.Error(w, "hold changes must exactly account for existing lien amounts", http.StatusConflict)
				return
			}
			seen[change.HoldID] = true
			recovered, ok = checkedAdd(recovered, change.Recovered)
			if !ok {
				s.accts.mu.Unlock()
				http.Error(w, "recovery amount overflows", http.StatusConflict)
				return
			}
		}
		if recovered != req.Amount {
			s.accts.mu.Unlock()
			http.Error(w, "hold changes do not equal the recovered amount", http.StatusConflict)
			return
		}
		a.Balance -= req.Amount
		for _, change := range req.HoldChanges {
			if change.Remaining == 0 {
				delete(a.Liens, change.HoldID)
			} else {
				a.Liens[change.HoldID] = change.Remaining
			}
		}
		s.accts.mu.Unlock()
		writeJSON(w, s.acctView(bank, req.AccountHash))
	})
	// Credit an account, e.g. a victim's share of recovered money.
	mux.HandleFunc("POST /bank/{bank}/deposit", func(w http.ResponseWriter, r *http.Request) {
		bank, req, ok := s.decodeAcct(w, r)
		if !ok {
			return
		}
		a := s.acct(bank, req.AccountHash)
		s.accts.mu.Lock()
		if !a.Opened {
			s.accts.mu.Unlock()
			http.Error(w, "account is not open", http.StatusConflict)
			return
		}
		if req.Amount <= 0 {
			s.accts.mu.Unlock()
			http.Error(w, "deposit amount must be positive", http.StatusBadRequest)
			return
		}
		newBalance, ok := checkedAdd(a.Balance, req.Amount)
		if !ok {
			s.accts.mu.Unlock()
			http.Error(w, "account balance would overflow", http.StatusConflict)
			return
		}
		a.Balance = newBalance
		s.accts.mu.Unlock()
		writeJSON(w, s.acctView(bank, req.AccountHash))
	})
}
