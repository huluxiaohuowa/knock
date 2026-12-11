package knock

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"strings"
	"time"
)

const deviceFallbackAccountFileSuffix = ".device-fallback-accounts.json"

const (
	fallbackModeHostAccount = "host_account"
	fallbackModeHostAgent   = "host_agent"
)

// The fallback account is device registration state rather than session state,
// so it is kept beside the device registry instead of inside a session.
type deviceFallbackAccount struct {
	Account   string    `json:"account"`
	Mode      string    `json:"mode"`
	UpdatedAt time.Time `json:"updated_at"`
}

func validFallbackAccount(account, mode string) bool {
	if !sshUser.MatchString(account) || account == "root" {
		return false
	}
	return mode == fallbackModeHostAccount || mode == fallbackModeHostAgent
}

func loadDeviceFallbackAccounts(stateFile string) (map[string]deviceFallbackAccount, error) {
	result := make(map[string]deviceFallbackAccount)
	if stateFile == "" {
		return result, nil
	}
	raw, err := os.ReadFile(stateFile + deviceFallbackAccountFileSuffix)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return nil, errors.New("cannot read Knock device fallback accounts")
	}
	if json.Unmarshal(raw, &result) != nil || result == nil {
		return nil, errors.New("invalid Knock device fallback accounts")
	}
	for id, record := range result {
		if !identityID.MatchString(id) || !validFallbackAccount(record.Account, record.Mode) {
			return nil, errors.New("invalid Knock device fallback account")
		}
	}
	return result, nil
}

func (a *api) setDeviceFallbackAccount(w http.ResponseWriter, r *http.Request) {
	device := a.deviceIdentity(r)
	if device == "" {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var body struct {
		Account string `json:"account"`
		Mode    string `json:"mode"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF {
		failure(w, http.StatusBadRequest, "invalid_fallback_account")
		return
	}
	account := strings.TrimSpace(body.Account)
	if !validFallbackAccount(account, body.Mode) {
		failure(w, http.StatusBadRequest, "invalid_fallback_account")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if existing, ok := a.fallbackAccounts[device]; ok &&
		existing.Account == account && existing.Mode == body.Mode {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	updated := maps.Clone(a.fallbackAccounts)
	if updated == nil {
		updated = make(map[string]deviceFallbackAccount)
	}
	updated[device] = deviceFallbackAccount{Account: account, Mode: body.Mode, UpdatedAt: a.now()}
	if a.stateFile != "" && writeSessions(a.stateFile+deviceFallbackAccountFileSuffix, updated) != nil {
		failure(w, http.StatusInternalServerError, "fallback_account_store_failed")
		return
	}
	a.fallbackAccounts = updated
	w.WriteHeader(http.StatusNoContent)
}
