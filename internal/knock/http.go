package knock

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	sessionTTL = 30 * time.Minute
	basePath   = "/api/v1/sessions"
)

type session struct {
	ID                string         `json:"id"`
	State             string         `json:"state"`
	ExpiresAt         time.Time      `json:"expires_at"`
	SSHKey            string         `json:"ssh_public_key,omitempty"`
	SSHKeyFingerprint string         `json:"ssh_key_fingerprint,omitempty"`
	SSH               *sshConnection `json:"ssh,omitempty"`
	Initiator         string         `json:"initiator,omitempty"`
	DurationMinutes   int            `json:"duration_minutes,omitempty"`
	sshSeenAt         time.Time
	PairingCode       string `json:"pairing_code"`
	WebURL            string `json:"web_url,omitempty"`
}

type api struct {
	mu             sync.Mutex
	current        session
	deviceToken    string
	developerToken string
	sshHost        string
}

// Listen starts the optional control API on a loopback address.
func Listen() (net.Listener, *http.Server, error) {
	addr := os.Getenv("KNOCK_LISTEN")
	if addr == "" {
		return nil, nil, nil
	}
	endpoint, err := netip.ParseAddrPort(addr)
	if err != nil || !endpoint.Addr().IsLoopback() || endpoint.Port() == 0 {
		return nil, nil, errors.New("KNOCK_LISTEN must be a loopback IP and nonzero port")
	}
	device := os.Getenv("KNOCK_DEVICE_TOKEN")
	developer := os.Getenv("KNOCK_DEVELOPER_TOKEN")
	if len(device) < 32 || len(developer) < 32 || device == developer {
		return nil, nil, errors.New("Knock requires distinct device and developer tokens of at least 32 characters")
	}
	host := os.Getenv("KNOCK_SSH_HOST")
	if host != "" && !validSSHHost(host) {
		return nil, nil, errors.New("KNOCK_SSH_HOST must be a DNS name or IP address")
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	control := &api{deviceToken: device, developerToken: developer, sshHost: host}
	return listener, &http.Server{
		Handler:        control.routes(),
		ReadTimeout:    5 * time.Second,
		WriteTimeout:   5 * time.Second,
		IdleTimeout:    30 * time.Second,
		MaxHeaderBytes: 8 << 10,
	}, nil
}

func (a *api) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+basePath, a.list)
	mux.HandleFunc("POST "+basePath, a.create)
	mux.HandleFunc("POST "+basePath+"/start-ssh", a.startSSH)
	mux.HandleFunc("POST "+basePath+"/offer-ssh", a.offerSSH)
	mux.HandleFunc("POST "+basePath+"/{id}/approve-ssh", a.approveSSH)
	mux.HandleFunc("POST "+basePath+"/{id}/request-ssh", a.requestSSH)
	mux.HandleFunc("POST "+basePath+"/{id}/ssh-ready", a.sshReady)
	mux.HandleFunc("POST "+basePath+"/{id}/request", a.change(a.developerToken, "pending", "requested"))
	mux.HandleFunc("POST "+basePath+"/{id}/approve", a.change(a.deviceToken, "requested", "approved"))
	mux.HandleFunc("POST "+basePath+"/{id}/deny", a.change(a.deviceToken, "requested", "denied"))
	mux.HandleFunc("POST "+basePath+"/{id}/end", a.change(a.deviceToken, "", "ended"))
	return mux
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func failure(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func authorized(r *http.Request, token string) bool {
	return subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) == 1
}

func emptyBody(w http.ResponseWriter, r *http.Request) bool {
	_, err := io.ReadFull(r.Body, make([]byte, 1))
	if err != io.EOF {
		failure(w, http.StatusBadRequest, "unexpected_body")
		return false
	}
	return true
}

func (a *api) list(w http.ResponseWriter, r *http.Request) {
	if !authorized(r, a.deviceToken) && !authorized(r, a.developerToken) {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expire()
	result := []session{}
	if a.current.ID != "" {
		visible := a.current
		if !authorized(r, a.developerToken) {
			visible.SSH = nil
			visible.WebURL = ""
		}
		result = append(result, visible)
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *api) create(w http.ResponseWriter, r *http.Request) {
	if !authorized(r, a.deviceToken) {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !emptyBody(w, r) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expire()
	if active(a.current.State) {
		failure(w, http.StatusConflict, "session_active")
		return
	}
	next, err := newSession()
	if err != nil {
		failure(w, http.StatusInternalServerError, "session_creation_failed")
		return
	}
	next.State = "pending"
	next.ExpiresAt = time.Now().UTC().Add(sessionTTL)
	a.current = next
	writeJSON(w, http.StatusCreated, a.current)
}

func (a *api) change(token, from, to string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r, token) {
			failure(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if !emptyBody(w, r) {
			return
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		a.expire()
		if a.current.ID == "" || a.current.ID != r.PathValue("id") {
			failure(w, http.StatusNotFound, "session_not_found")
			return
		}
		if a.current.State == to {
			writeJSON(w, http.StatusOK, a.current)
			return
		}
		if !active(a.current.State) || (from != "" && a.current.State != from) ||
			(a.current.Initiator != "" && (to == "requested" || to == "approved")) {
			failure(w, http.StatusConflict, "invalid_state")
			return
		}
		a.current.State = to
		if !active(to) {
			a.clearSSH()
		}
		writeJSON(w, http.StatusOK, a.current)
	}
}

func active(state string) bool {
	return state == "pending" || state == "requested" || state == "approved" || state == "ready"
}

func (a *api) expire() {
	now := time.Now()
	if active(a.current.State) && !now.Before(a.current.ExpiresAt) {
		a.current.State = "expired"
		a.clearSSH()
	} else if a.current.State == "ready" && now.Sub(a.current.sshSeenAt) > 10*time.Second {
		a.current.State = "ended"
		a.clearSSH()
	}
}

func (a *api) clearSSH() {
	a.current.SSH = nil
	a.current.WebURL = ""
	a.current.SSHKey = ""
}

func validSSHHost(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return !strings.Contains(host, "%")
	}
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func newSession() (session, error) {
	var id [16]byte
	rand.Read(id[:])
	code, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return session{}, err
	}
	return session{ID: hex.EncodeToString(id[:]), PairingCode: fmt.Sprintf("%06d", code.Int64())}, nil
}
