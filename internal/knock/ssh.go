package knock

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	maxPairingFailures = 5
	pairingRetryDelay  = time.Minute
)

var (
	pairingCodePattern = regexp.MustCompile(`^[0-9]{6}$`)
	dnsLabel           = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
	sshUser            = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
)

type sshConnection struct {
	Host  string   `json:"host"`
	Port  int      `json:"port"`
	User  string   `json:"user"`
	Users []string `json:"users,omitempty"`
}

func parseBody(w http.ResponseWriter, r *http.Request, value any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	dec.DisallowUnknownFields()
	if err := dec.Decode(value); err != nil || dec.Decode(new(any)) != io.EOF {
		failure(w, http.StatusBadRequest, "invalid_json")
		return false
	}
	return true
}

func (a *api) requestSSH(w http.ResponseWriter, r *http.Request) {
	developer := a.developer(r)
	if developer == "" {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if a.sshHost == "" {
		failure(w, http.StatusConflict, "ssh_disabled")
		return
	}
	var req struct {
		PublicKey   string `json:"public_key"`
		PairingCode string `json:"pairing_code"`
	}
	if !parseBody(w, r, &req) {
		return
	}
	key := parseSSHKey(req.PublicKey)
	if key == nil {
		failure(w, http.StatusBadRequest, "invalid_ssh_public_key")
		return
	}
	canonical := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))

	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessionFor(w, r, "", developer)
	if !ok {
		return
	}
	if active(s.State) && s.DeveloperID == developer && s.SSHKey == canonical {
		writeJSON(w, http.StatusOK, a.view(s.forDeveloper()))
		return
	}
	if s.State != "pending" {
		failure(w, http.StatusConflict, "invalid_state")
		return
	}
	if !pairingCodePattern.MatchString(req.PairingCode) {
		failure(w, http.StatusBadRequest, "invalid_pairing_code")
		return
	}
	now := a.now()
	if s.pairingRetryAt.After(now) {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(s.pairingRetryAt.Sub(now).Seconds()))))
		failure(w, http.StatusTooManyRequests, "pairing_rate_limited")
		return
	}
	if subtle.ConstantTimeCompare([]byte(req.PairingCode), []byte(s.PairingCode)) != 1 {
		s.pairingFailures++
		if s.pairingFailures >= maxPairingFailures {
			s.pairingFailures = 0
			s.pairingRetryAt = now.Add(pairingRetryDelay)
		}
		a.sessions[s.ID] = s
		failure(w, http.StatusForbidden, "pairing_code_mismatch")
		return
	}
	s.pairingFailures, s.pairingRetryAt = 0, time.Time{}
	s.DeveloperID = developer
	s.State = "requested"
	if s.Initiator == "customer" {
		if !a.assignRelayPort(w, &s) {
			return
		}
		s.State = "approved"
		s.startAccess(a.now())
	}
	s.SSHKey = canonical
	s.SSHKeyFingerprint = ssh.FingerprintSHA256(key)
	a.respond(w, http.StatusOK, s, true)
}

func (a *api) sshReady(w http.ResponseWriter, r *http.Request) {
	device := a.deviceIdentity(r)
	if device == "" {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req struct {
		Port    int      `json:"port"`
		User    string   `json:"user"`
		Users   []string `json:"users,omitempty"`
		Host    string   `json:"host,omitempty"`
		WebPort int      `json:"web_port"`
	}
	if !parseBody(w, r, &req) {
		return
	}
	if req.Port < 28000 || req.Port > 38000 || req.WebPort < 28000 || req.WebPort > 38000 ||
		req.WebPort == req.Port || !validReportedUsers(req.User, req.Users) ||
		(req.Host != "" && !validSSHHost(req.Host)) {
		failure(w, http.StatusBadRequest, "invalid_ssh_endpoint")
		return
	}
	host := a.sshHost
	if req.Host != "" {
		host = req.Host
	}
	endpoint := sshConnection{Host: host, Port: req.Port, User: req.User, Users: req.Users}
	webURL := "https://" + net.JoinHostPort(host, strconv.Itoa(req.WebPort))
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessionFor(w, r, device, "")
	if !ok {
		return
	}
	if liveRelay(s.State) && s.SSH != nil && s.SSH.Host == endpoint.Host && s.SSH.Port == endpoint.Port &&
		s.SSH.User == endpoint.User && slices.Equal(s.SSH.Users, endpoint.Users) && s.WebURL == webURL {
		s.State = "ready"
		s.sshSeenAt = a.now()
		if a.keepLiveSessions {
			a.respond(w, http.StatusNoContent, s, false)
		} else {
			a.sessions[s.ID] = s
			w.WriteHeader(http.StatusNoContent)
		}
		return
	}
	if s.State != "approved" || s.SSHKey == "" || a.sshHost == "" ||
		(s.Initiator != "" && s.AccessStartedAt == nil) {
		failure(w, http.StatusConflict, "invalid_state")
		return
	}
	now := a.now()
	s.State = "ready"
	s.SSH = &endpoint
	s.WebURL = webURL
	s.ReadyAt = &now
	s.sshSeenAt = now
	a.respond(w, http.StatusNoContent, s, false)
}

func validReportedUsers(user string, users []string) bool {
	if !sshUser.MatchString(user) || user == "root" || len(users) > 2 {
		return false
	}
	if len(users) == 0 {
		return true
	}
	if users[0] != user {
		return false
	}
	for _, name := range users {
		if name != "vos_support" {
			return false
		}
	}
	return len(users) == 1 || users[0] != users[1]
}

func parseSSHKey(raw string) ssh.PublicKey {
	raw = strings.TrimSpace(raw)
	key, _, opts, rest, err := ssh.ParseAuthorizedKey([]byte(raw))
	if err != nil || key.Type() != ssh.KeyAlgoED25519 || len(opts) != 0 ||
		len(rest) != 0 || strings.ContainsAny(raw, "\r\n") {
		return nil
	}
	return key
}

func (a *api) startSSH(w http.ResponseWriter, r *http.Request) {
	a.initSSH(w, r, false)
}

func (a *api) offerSSH(w http.ResponseWriter, r *http.Request) {
	a.initSSH(w, r, true)
}

func (a *api) initSSH(w http.ResponseWriter, r *http.Request, offer bool) {
	device, developer := a.deviceIdentity(r), a.developer(r)
	if (!offer && device == "") || (offer && developer == "") {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if a.sshHost == "" {
		failure(w, http.StatusConflict, "ssh_disabled")
		return
	}
	var req struct {
		Duration  int    `json:"duration_minutes"`
		PublicKey string `json:"public_key,omitempty"`
		DeviceID  string `json:"device_id,omitempty"`
	}
	if !parseBody(w, r, &req) {
		return
	}
	if req.Duration < 1 || int64(req.Duration) > math.MaxInt64/int64(time.Minute) {
		failure(w, http.StatusBadRequest, "invalid_duration")
		return
	}
	if offer {
		key := parseSSHKey(req.PublicKey)
		if key == nil {
			failure(w, http.StatusBadRequest, "invalid_ssh_public_key")
			return
		}
		a.createSession(w, req.DeviceID, developer, "developer", req.Duration, key)
		return
	}
	if req.PublicKey != "" || req.DeviceID != "" {
		failure(w, http.StatusBadRequest, "unexpected_fields")
		return
	}
	a.createSession(w, device, "", "customer", req.Duration, nil)
}

func (a *api) createSession(w http.ResponseWriter, device, developer, initiator string, duration int, key ssh.PublicKey) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expire()
	if developer != "" && (!a.hasDevice(device) || !a.hasPreviousDevice(developer, device)) {
		failure(w, http.StatusForbidden, "previous_support_required")
		return
	}
	next, err := newSession()
	if err != nil {
		failure(w, http.StatusInternalServerError, "session_creation_failed")
		return
	}
	next.State = "pending"
	next.DeviceID, next.DeveloperID, next.Initiator = device, developer, initiator
	next.DurationMinutes = duration
	next.CreatedAt = a.now()
	next.RespondBy = next.CreatedAt.Add(sessionTTL)
	next.ExpiresAt = next.RespondBy
	if key != nil {
		next.State = "requested"
		next.SSHKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
		next.SSHKeyFingerprint = ssh.FingerprintSHA256(key)
	}
	a.respond(w, http.StatusCreated, next, developer != "")
}

func (a *api) approveSSH(w http.ResponseWriter, r *http.Request) {
	device := a.deviceIdentity(r)
	if device == "" {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !emptyBody(w, r) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessionFor(w, r, device, "")
	if !ok {
		return
	}
	if s.Initiator != "developer" || s.State != "requested" {
		failure(w, http.StatusConflict, "invalid_state")
		return
	}
	if !a.assignRelayPort(w, &s) {
		return
	}
	s.State = "approved"
	s.ExpiresAt = a.now().Add(provisionTTL)
	a.respond(w, http.StatusOK, s, false)
}

func readRelayPort(path string) (int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("cannot read selected Knock relay port: %w", err)
	}
	port, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || port < 1 || port > 65535 {
		return 0, errors.New("selected Knock relay port must be in 1–65535")
	}
	return port, nil
}

func (a *api) assignRelayPort(w http.ResponseWriter, s *session) bool {
	if a.relayPortFile == "" {
		return true
	}
	port, err := readRelayPort(a.relayPortFile)
	if err != nil {
		failure(w, http.StatusServiceUnavailable, "relay_selection_unavailable")
		return false
	}
	s.RelayPort = port
	return true
}

func (a *api) relayStatus(w http.ResponseWriter, r *http.Request) {
	credential, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || subtle.ConstantTimeCompare([]byte(credential), []byte(a.operatorToken)) != 1 {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	port, err := readRelayPort(a.relayPortFile)
	if err != nil {
		failure(w, http.StatusServiceUnavailable, "relay_selection_unavailable")
		return
	}
	a.expire()
	counts := make(map[int]int)
	for _, s := range a.sessions {
		if s.State == "approved" || liveRelay(s.State) {
			counts[s.RelayPort]++
		}
	}
	writeJSON(w, http.StatusOK, struct {
		SelectedPort int         `json:"selected_port"`
		Active       map[int]int `json:"active_by_port"`
	}{port, counts})
}

func (a *api) keyInstalled(w http.ResponseWriter, r *http.Request) {
	device := a.deviceIdentity(r)
	if device == "" {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	installed, ok := readKeyInstalled(w, r)
	if !ok {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessionFor(w, r, device, "")
	if !ok {
		return
	}
	if (s.State != "approved" && s.State != "ready") || s.SSHKey == "" || s.Initiator == "" {
		failure(w, http.StatusConflict, "invalid_state")
		return
	}
	if installed != nil {
		s.KeyInstalled = installed
	} else if s.KeyInstalled == nil {
		s.KeyInstalled = a.legacyKeyInstalled(s.DeviceID)
	}
	if s.AccessStartedAt != nil {
		// The report still has to reach the store, so the console keeps
		// naming the credential the session accepts.
		a.respond(w, http.StatusOK, s, false)
		return
	}
	s.startAccess(a.now())
	a.respond(w, http.StatusOK, s, false)
}

// readKeyInstalled reads the optional report body. A device that reports
// without a body keeps the legacy contract, where the report only announced
// that the key was ready.
func readKeyInstalled(w http.ResponseWriter, r *http.Request) (*bool, bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	if err != nil {
		failure(w, http.StatusBadRequest, "unexpected_body")
		return nil, false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, true
	}
	var report struct {
		Installed *bool `json:"installed"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&report) != nil || decoder.Decode(new(any)) != io.EOF || report.Installed == nil {
		failure(w, http.StatusBadRequest, "invalid_key_report")
		return nil, false
	}
	return report.Installed, true
}

// legacyKeyInstalled mirrors the contract of the devices that report without
// a body. Only the host agent wrote the key to the host account back then, so
// a device that runs on the built-in account keeps the password login.
func (a *api) legacyKeyInstalled(device string) *bool {
	installed := true
	if account, ok := a.fallbackAccounts[device]; ok && account.Mode == fallbackModeHostAccount {
		installed = false
	}
	return &installed
}
