package knock

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

var (
	dnsLabel = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
	sshUser  = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
)

type sshConnection struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	User string `json:"user"`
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
	if !authorized(r, a.developerToken) {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if a.sshHost == "" {
		failure(w, http.StatusConflict, "ssh_disabled")
		return
	}
	var req struct {
		PublicKey string `json:"public_key"`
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
	if !a.matchSession(w, r) {
		return
	}
	if (a.current.State == "requested" || a.current.State == "approved") && a.current.SSHKey == canonical {
		writeJSON(w, http.StatusOK, a.current)
		return
	}
	if a.current.State != "pending" {
		failure(w, http.StatusConflict, "invalid_state")
		return
	}
	a.current.State = "requested"
	if a.current.Initiator == "customer" {
		a.current.State = "approved"
	}
	a.current.SSHKey = canonical
	a.current.SSHKeyFingerprint = ssh.FingerprintSHA256(key)
	writeJSON(w, http.StatusOK, a.current)
}

func (a *api) sshReady(w http.ResponseWriter, r *http.Request) {
	if !authorized(r, a.deviceToken) {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req struct {
		Port    int    `json:"port"`
		User    string `json:"user"`
		Host    string `json:"host,omitempty"`
		WebPort int    `json:"web_port,omitempty"`
	}
	if !parseBody(w, r, &req) {
		return
	}
	if req.Port < 28000 || req.Port > 38000 ||
		(req.WebPort != 0 && (req.WebPort < 28000 || req.WebPort > 38000 || req.WebPort == req.Port)) || !sshUser.MatchString(req.User) || req.User == "root" || (req.Host != "" && !validSSHHost(req.Host)) {
		failure(w, http.StatusBadRequest, "invalid_ssh_endpoint")
		return
	}
	host := a.sshHost
	if req.Host != "" {
		host = req.Host
	}
	endpoint := sshConnection{Host: host, Port: req.Port, User: req.User}
	webURL := ""
	if req.WebPort != 0 {
		webURL = "https://" + net.JoinHostPort(host, strconv.Itoa(req.WebPort))
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.matchSession(w, r) {
		return
	}
	if a.current.State == "ready" && *a.current.SSH == endpoint && a.current.WebURL == webURL {
		a.current.sshSeenAt = time.Now()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if a.current.State != "approved" || a.current.SSHKey == "" || a.sshHost == "" {
		failure(w, http.StatusConflict, "invalid_state")
		return
	}
	a.current.State = "ready"
	a.current.SSH = &endpoint
	a.current.WebURL = webURL
	a.current.sshSeenAt = time.Now()
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) matchSession(w http.ResponseWriter, r *http.Request) bool {
	a.expire()
	if a.current.ID != "" && a.current.ID == r.PathValue("id") {
		return true
	}
	failure(w, http.StatusNotFound, "session_not_found")
	return false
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
	a.createSSH(w, r, "customer", a.deviceToken)
}

func (a *api) offerSSH(w http.ResponseWriter, r *http.Request) {
	a.createSSH(w, r, "developer", a.developerToken)
}

func (a *api) createSSH(w http.ResponseWriter, r *http.Request, initiator, token string) {
	if !authorized(r, token) {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if a.sshHost == "" {
		failure(w, http.StatusConflict, "ssh_disabled")
		return
	}
	var req struct {
		Duration  int    `json:"duration_minutes"`
		PublicKey string `json:"public_key"`
	}
	if !parseBody(w, r, &req) {
		return
	}
	if req.Duration < 1 || req.Duration > 120 {
		failure(w, http.StatusBadRequest, "invalid_duration")
		return
	}
	next, err := newSession()
	if err != nil {
		failure(w, http.StatusInternalServerError, "session_creation_failed")
		return
	}
	next.State = "pending"
	next.Initiator = initiator
	next.DurationMinutes = req.Duration
	lifetime := time.Duration(req.Duration) * time.Minute
	if initiator == "developer" {
		key := parseSSHKey(req.PublicKey)
		if key == nil {
			failure(w, http.StatusBadRequest, "invalid_ssh_public_key")
			return
		}
		next.State = "requested"
		next.SSHKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
		next.SSHKeyFingerprint = ssh.FingerprintSHA256(key)
		lifetime = sessionTTL
	} else if req.PublicKey != "" {
		failure(w, http.StatusBadRequest, "invalid_ssh_public_key")
		return
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.expire()
	if active(a.current.State) {
		failure(w, http.StatusConflict, "session_active")
		return
	}
	next.ExpiresAt = time.Now().UTC().Add(lifetime)
	a.current = next
	writeJSON(w, http.StatusCreated, next)
}

func (a *api) approveSSH(w http.ResponseWriter, r *http.Request) {
	if !authorized(r, a.deviceToken) {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req struct {
		Duration int `json:"duration_minutes"`
	}
	if !parseBody(w, r, &req) {
		return
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.matchSession(w, r) {
		return
	}
	if a.current.Initiator != "developer" || a.current.State != "requested" {
		failure(w, http.StatusConflict, "invalid_state")
		return
	}
	if req.Duration < 1 || req.Duration > a.current.DurationMinutes {
		failure(w, http.StatusBadRequest, "invalid_duration")
		return
	}
	a.current.State = "approved"
	a.current.DurationMinutes = req.Duration
	a.current.ExpiresAt = time.Now().UTC().Add(time.Duration(req.Duration) * time.Minute)
	writeJSON(w, http.StatusOK, a.current)
}
