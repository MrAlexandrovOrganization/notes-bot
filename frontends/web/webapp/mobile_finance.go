package webapp

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"unicode/utf8"

	"notes-bot/internal/financevault"
)

const mobileFinancePath = "/mobile/v1/finance"

func (a *App) registerFinanceVault(mux *http.ServeMux) {
	mux.HandleFunc("GET "+mobileFinancePath, a.mobileFinance)
	mux.HandleFunc("PUT "+mobileFinancePath, a.mobileFinance)
	mux.HandleFunc("POST "+mobileFinancePath+"/events", a.mobileFinance)
}

// The server validates the versioned envelope. Only native clients interpret
// the transaction fields. No attempt is made to parse uploaded bank files.
func validLedger(data json.RawMessage) bool {
	var version int
	var accounts, entries, checks, rates, ignored, links, imports, evidence json.RawMessage
	if decodeMobileObject(data, map[string]any{
		"version": &version, "accounts": &accounts, "entries": &entries,
		"checks": &checks, "rates": &rates, "ignored": &ignored, "links": &links, "imports": &imports, "evidence": &evidence,
	}) != nil || version != 1 || len(rates) == 0 || rates[0] != '{' || len(evidence) == 0 || evidence[0] != '{' {
		return false
	}
	for _, array := range []json.RawMessage{accounts, entries, checks, ignored, links, imports} {
		if len(array) == 0 || array[0] != '[' {
			return false
		}
	}
	return true
}

func financeInput(w http.ResponseWriter, r *http.Request, max int64, fields map[string]any) bool {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, max))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		mobileError(w, 413)
		return false
	}
	if err != nil || !utf8.Valid(data) || !validMobileEscapes(data) || decodeMobileObject(data, fields) != nil || len(fields) != 0 {
		mobileError(w, 400)
		return false
	}
	return true
}

func (a *App) mobileFinance(w http.ResponseWriter, r *http.Request) {
	if a.FinanceVault == nil {
		mobileError(w, 503)
		return
	}
	// Bound concurrent payloads under the mobile container's memory cap.
	if !a.financeGate.TryLock() {
		mobileError(w, 503)
		return
	}
	defer a.financeGate.Unlock()
	var state financevault.Snapshot
	var err error
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		state, err = a.FinanceVault.Snapshot()
	case http.MethodPost:
		var e financevault.Event
		if !financeInput(w, r, 1024, map[string]any{"bank": &e.Bank, "id": &e.ID, "amount": &e.Amount, "currency": &e.Currency, "at": &e.At}) {
			return
		}
		if err = a.FinanceVault.Append(e); err == nil {
			mobileJSON(w, 200, map[string]string{"id": e.ID})
			return
		}
	case http.MethodPut:
		var revision int64
		var ledger json.RawMessage
		if !financeInput(w, r, financevault.MaxLedger+1024, map[string]any{"revision": &revision, "ledger": &ledger}) {
			return
		}
		if revision < 0 || !validLedger(ledger) {
			mobileError(w, 400)
			return
		}
		state, err = a.FinanceVault.Replace(revision, ledger)
	default:
		mobileError(w, 405)
		return
	}
	switch {
	case err == nil:
		mobileJSON(w, 200, state)
	case errors.Is(err, financevault.ErrInvalid):
		mobileError(w, 400)
	case errors.Is(err, financevault.ErrConflict):
		mobileError(w, 409)
	case errors.Is(err, financevault.ErrFull):
		mobileError(w, 507)
	default:
		mobileError(w, 503)
	}
}
