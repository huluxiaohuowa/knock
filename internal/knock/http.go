package knock

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	sessionTTL   = 30 * time.Minute
	provisionTTL = 45 * time.Second
	basePath     = "/api/v1/sessions"
)

type session struct {
	ID                string     `json:"id"`
	PairingCode       string     `json:"pairing_code,omitempty"`
	DeviceID          string     `json:"device_id"`
	DeveloperID       string     `json:"developer_id,omitempty"`
	State             string     `json:"state"`
	Initiator         string     `json:"initiator,omitempty"`
	DurationMinutes   int        `json:"duration_minutes,omitempty"`
	RelayPort         int        `json:"relay_port,omitempty"`
	ResumeSupported   bool       `json:"resume_supported,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	RespondBy         time.Time  `json:"respond_by"`
	ExpiresAt         time.Time  `json:"expires_at"`
	AccessStartedAt   *time.Time `json:"access_started_at,omitempty"`
	ReceivedAt        *time.Time `json:"received_at,omitempty"`
	ReadyAt           *time.Time `json:"ready_at,omitempty"`
	SSHKey            string     `json:"ssh_public_key,omitempty"`
	SSHKeyFingerprint string     `json:"ssh_key_fingerprint,omitempty"`
	// KeyInstalled records whether the device wrote the session key to the
	// host account. Only the host agent path did so before version 0.1.27,
	// so the console needs the report to name the right credential.
	KeyInstalled    *bool          `json:"key_installed,omitempty"`
	SSH             *sshConnection `json:"ssh,omitempty"`
	WebURL          string         `json:"web_url,omitempty"`
	ForgottenDevice bool           `json:"forgotten_device,omitempty"`
	sshSeenAt       time.Time
	resumeToken     string
	pairingFailures int
	pairingRetryAt  time.Time
}

func (s session) forDeveloper() session {
	if s.Initiator != "developer" {
		s.PairingCode = ""
	}
	return s
}

// The fallback account is device registration state rather than session state,
// so it is attached to API responses only and never reaches the session store.
type sessionView struct {
	session
	FallbackAccount string `json:"fallback_account,omitempty"`
	FallbackMode    string `json:"fallback_mode,omitempty"`
	// SSHHost is the relay address developers reach. It is known before a
	// session reports its endpoint, so the console can name the server while
	// the per-session port is still unassigned.
	SSHHost string `json:"ssh_host,omitempty"`
}

func (a *api) view(s session) sessionView {
	view := sessionView{session: s, SSHHost: a.sshHost}
	if account, ok := a.fallbackAccounts[s.DeviceID]; ok {
		view.FallbackAccount = account.Account
		view.FallbackMode = account.Mode
	}
	return view
}

type api struct {
	mu               sync.Mutex
	sessions         map[string]session
	devices          map[string]string
	developers       map[string]string
	stateFile        string
	sshHost          string
	relayPortFile    string
	operatorToken    string
	keepLiveSessions bool
	resumeEnabled    bool
	now              func() time.Time
	login            *developerLogin
	locales          map[string]string
	aliases          map[string]map[string]string
	fallbackAccounts map[string]deviceFallbackAccount
	uuids            map[string]string
	enrollment       *deviceEnrollment
	selfEnrollment   bool
}

func Listen() (net.Listener, *http.Server, error) {
	addr := os.Getenv("KNOCK_LISTEN")
	if addr == "" {
		return nil, nil, nil
	}
	tlsConfig, err := controlTLS()
	if err != nil {
		return nil, nil, err
	}
	endpoint, err := netip.ParseAddrPort(addr)
	if err != nil || endpoint.Port() == 0 {
		return nil, nil, errors.New("KNOCK_LISTEN must be an IP and nonzero port")
	}
	if tlsConfig == nil && !endpoint.Addr().IsLoopback() {
		return nil, nil, errors.New("Knock requires TLS for non-loopback listeners")
	}
	issuer := os.Getenv("KNOCK_ENROLLMENT_ISSUER_TOKEN")
	selfEnrollment := os.Getenv("KNOCK_SELF_ENROLLMENT") == "1"
	deviceFile, deviceToken := os.Getenv("KNOCK_DEVICES_FILE"), os.Getenv("KNOCK_DEVICE_TOKEN")
	var devices map[string]string
	if deviceFile != "" || deviceToken != "" {
		devices, err = loadIdentities(deviceFile, "device", deviceToken)
		if err != nil {
			return nil, nil, err
		}
	}
	login, err := loadDeveloperPasswords(os.Getenv("KNOCK_PASSWORDS_FILE"), os.Getenv("KNOCK_ADMIN_PASSWORD"))
	if err != nil {
		return nil, nil, err
	}
	var developers map[string]string
	if login == nil || os.Getenv("KNOCK_DEVELOPERS_FILE") != "" || os.Getenv("KNOCK_DEVELOPER_TOKEN") != "" {
		developers, err = loadIdentities(os.Getenv("KNOCK_DEVELOPERS_FILE"), "developer", os.Getenv("KNOCK_DEVELOPER_TOKEN"))
		if err != nil {
			return nil, nil, err
		}
	}
	seen := make(map[string]bool, len(devices)+len(developers))
	for _, identities := range []map[string]string{devices, developers} {
		for _, token := range identities {
			if seen[token] {
				return nil, nil, errors.New("Knock identity tokens must be distinct")
			}
			seen[token] = true
		}
	}
	host := os.Getenv("KNOCK_SSH_HOST")
	if host != "" && !validSSHHost(host) {
		return nil, nil, errors.New("KNOCK_SSH_HOST must be a DNS name or IP address")
	}
	stateFile := os.Getenv("KNOCK_STATE_FILE")
	relayPortFile := os.Getenv("KNOCK_RELAY_PORT_FILE")
	operatorToken := os.Getenv("KNOCK_OPERATOR_TOKEN")
	keepLiveSessions := os.Getenv("KNOCK_CONTROL_ONLY") == "1"
	resumeEnabled := os.Getenv("KNOCK_RESUME_ENABLED") == "1"
	if selfEnrollment && (!resumeEnabled || host == "") {
		return nil, nil, errors.New("automatic device enrollment requires resumable support and KNOCK_SSH_HOST")
	}
	if resumeEnabled && (!keepLiveSessions || relayPortFile == "") {
		return nil, nil, errors.New("resumable support requires standalone control and relay rotation")
	}
	if keepLiveSessions && stateFile == "" {
		return nil, nil, errors.New("standalone Knock control requires KNOCK_STATE_FILE")
	}
	if relayPortFile != "" {
		if !keepLiveSessions || len(operatorToken) < 32 || seen[operatorToken] {
			return nil, nil, errors.New("relay rotation requires standalone control and a distinct operator token of at least 32 characters")
		}
		if _, err := readRelayPort(relayPortFile); err != nil {
			return nil, nil, err
		}
	}
	sessions, err := loadSessionsAt(stateFile, keepLiveSessions, time.Now().UTC())
	if err != nil {
		return nil, nil, err
	}
	if resumeEnabled {
		if _, err := os.Stat(stateFile); errors.Is(err, os.ErrNotExist) {
			if err := writeSessions(stateFile, sessions); err != nil {
				return nil, nil, err
			}
		}
	}
	locales, err := loadDeveloperLocales(stateFile)
	if err != nil {
		return nil, nil, err
	}
	aliases, err := loadDeviceAliases(stateFile)
	if err != nil {
		return nil, nil, err
	}
	fallbackAccounts, err := loadDeviceFallbackAccounts(stateFile)
	if err != nil {
		return nil, nil, err
	}
	uuids, err := loadDeviceUUIDs(stateFile)
	if err != nil {
		return nil, nil, err
	}
	enrollment, err := loadDeviceEnrollmentWithMode(stateFile, issuer, operatorToken, devices, developers, uuids, selfEnrollment)
	if err != nil {
		return nil, nil, err
	}
	if len(devices) == 0 && enrollment == nil {
		return nil, nil, errors.New("Knock requires static devices or a device enrollment registry")
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	control := &api{
		devices: devices, developers: developers, stateFile: stateFile, sessions: sessions, login: login, locales: locales, aliases: aliases,
		fallbackAccounts: fallbackAccounts, uuids: uuids,
		relayPortFile: relayPortFile, keepLiveSessions: keepLiveSessions, resumeEnabled: resumeEnabled,
		operatorToken: operatorToken, enrollment: enrollment, selfEnrollment: selfEnrollment,
		sshHost: host, now: func() time.Time { return time.Now().UTC() },
	}
	return listener, &http.Server{
		TLSConfig: tlsConfig, Handler: control.routes(), ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second,
		IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8 << 10,
	}, nil
}

func (a *api) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+basePath, a.list)
	if a.relayPortFile != "" {
		mux.HandleFunc("GET "+basePath+"/relay-status", a.relayStatus)
	}
	mux.HandleFunc("POST "+basePath+"/login", a.loginDeveloper)
	mux.HandleFunc("GET "+basePath+"/login", a.developerLoginStatus)
	mux.HandleFunc("POST "+basePath+"/logout", a.logoutDeveloper)
	mux.HandleFunc("GET "+basePath+"/devices", a.previousDevices)
	mux.HandleFunc("GET "+basePath+"/device-aliases", a.listDeviceAliases)
	mux.HandleFunc("GET "+basePath+"/device-uuids", a.getDeviceUUIDs)
	if a.enrollment != nil && a.enrollment.issuer != "" {
		mux.HandleFunc("PUT "+basePath+"/device-enrollment", a.enrollDevice)
		mux.HandleFunc("POST "+basePath+"/device-enrollment-grants", a.createEnrollmentGrant)
	}
	if a.selfEnrollment {
		mux.HandleFunc("PUT "+basePath+"/device-self-enrollment", a.selfEnrollDevice)
	}
	mux.HandleFunc("PUT "+basePath+"/device-identity", a.registerDeviceUUID)
	mux.HandleFunc("PUT "+basePath+"/device-fallback-account", a.setDeviceFallbackAccount)
	mux.HandleFunc("PUT "+basePath+"/devices/{id}/alias", a.setDeviceAlias)
	mux.HandleFunc("GET "+basePath+"/preferences", a.developerPreferences)
	mux.HandleFunc("PUT "+basePath+"/preferences", a.developerPreferences)
	mux.HandleFunc("DELETE "+basePath+"/devices/{id}", a.forgetDevice)
	mux.HandleFunc("POST "+basePath, a.create)
	mux.HandleFunc("POST "+basePath+"/start-ssh", a.startSSH)
	mux.HandleFunc("POST "+basePath+"/offer-ssh", a.offerSSH)
	mux.HandleFunc("POST "+basePath+"/{id}/approve-ssh", a.approveSSH)
	mux.HandleFunc("POST "+basePath+"/{id}/received", a.receiveOffer)
	mux.HandleFunc("POST "+basePath+"/{id}/request-ssh", a.requestSSH)
	mux.HandleFunc("POST "+basePath+"/{id}/key-installed", a.keyInstalled)
	mux.HandleFunc("POST "+basePath+"/{id}/ssh-ready", a.sshReady)
	mux.HandleFunc("POST "+basePath+"/{id}/resume", a.resume)
	mux.HandleFunc("POST "+basePath+"/{id}/request", a.change(true, "pending", "requested"))
	mux.HandleFunc("POST "+basePath+"/{id}/approve", a.change(false, "requested", "approved"))
	mux.HandleFunc("POST "+basePath+"/{id}/deny", a.change(false, "requested", "denied"))
	mux.HandleFunc("POST "+basePath+"/{id}/decline-request", a.change(true, "pending", "denied"))
	mux.HandleFunc("POST "+basePath+"/{id}/end", a.change(false, "", "ended"))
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

func identity(r *http.Request, tokens map[string]string) string {
	given, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return ""
	}
	for id, token := range tokens {
		if subtle.ConstantTimeCompare([]byte(given), []byte(token)) == 1 {
			return id
		}
	}
	return ""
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
	device, developer := a.deviceIdentity(r), a.developer(r)
	if device == "" && developer == "" {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	a.mu.Lock()
	a.expire()
	result := []sessionView{}
	for _, s := range a.sessions {
		if device != "" && s.DeviceID == device {
			s.SSH, s.WebURL = nil, ""
			s.ResumeSupported = a.resumeEnabled && s.RelayPort != 0 &&
				(s.State == "approved" || s.resumeToken != "" && liveRelay(s.State))
		} else if developer == "" || (s.DeveloperID != developer &&
			!(s.State == "pending" && s.DeveloperID == "" && a.hasDevice(s.DeviceID))) {
			continue
		} else {
			s = s.forDeveloper()
		}
		s.ForgottenDevice = false
		result = append(result, a.view(s))
	}
	a.mu.Unlock()
	slices.SortFunc(result, func(a, b sessionView) int {
		if comparison := b.CreatedAt.Compare(a.CreatedAt); comparison != 0 {
			return comparison
		}
		return strings.Compare(a.ID, b.ID)
	})
	writeJSON(w, http.StatusOK, result)
}

func (a *api) create(w http.ResponseWriter, r *http.Request) {
	device := a.deviceIdentity(r)
	if device == "" {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if emptyBody(w, r) {
		a.createSession(w, device, "", "", 0, nil)
	}
}

func (a *api) change(developerRole bool, from, to string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		device, developer := a.deviceIdentity(r), a.developer(r)
		developerEnding := to == "ended" && device == "" && developer != ""
		if (developerRole && developer == "") || (!developerRole && device == "" && !developerEnding) {
			failure(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if !emptyBody(w, r) {
			return
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		s, ok := a.sessionFor(w, r, device, developer)
		if !ok {
			return
		}
		if developerEnding && s.DeveloperID != developer {
			failure(w, http.StatusNotFound, "session_not_found")
			return
		}
		developerView := developerRole || developerEnding
		if s.State == to {
			if developerView {
				s = s.forDeveloper()
			}
			s.ForgottenDevice = false
			writeJSON(w, http.StatusOK, a.view(s))
			return
		}
		if !active(s.State) || (from != "" && s.State != from) ||
			(developerRole && to == "denied" && (s.Initiator != "customer" || s.DeveloperID != "")) ||
			(s.Initiator != "" && (to == "requested" || to == "approved")) {
			failure(w, http.StatusConflict, "invalid_state")
			return
		}
		s.State = to
		if developerRole {
			s.DeveloperID = developer
		}
		if !active(to) {
			s.clearSSH()
		}
		a.respond(w, http.StatusOK, s, developerView)
	}
}

func (a *api) sessionFor(w http.ResponseWriter, r *http.Request, device, developer string) (session, bool) {
	a.expire()
	s, ok := a.sessions[r.PathValue("id")]
	if !ok || (device != "" && s.DeviceID != device) ||
		(developer != "" && s.DeveloperID != developer && !(s.State == "pending" && s.DeveloperID == "" && a.hasDevice(s.DeviceID))) {
		failure(w, http.StatusNotFound, "session_not_found")
		return session{}, false
	}
	return s, true
}

func (a *api) respond(w http.ResponseWriter, status int, s session, developerView bool) {
	if err := a.saveSession(s); err != nil {
		failure(w, http.StatusInternalServerError, "session_store_failed")
		return
	}
	if status == http.StatusNoContent {
		w.WriteHeader(status)
		return
	}
	if developerView {
		s = s.forDeveloper()
	}
	writeJSON(w, status, a.view(s))
}

func (a *api) hasPreviousDevice(developer, device string) bool {
	for _, s := range a.sessions {
		if s.DeveloperID == developer && s.DeviceID == device && s.ReadyAt != nil && !active(s.State) && !s.ForgottenDevice {
			return true
		}
	}
	return false
}

func (a *api) previousDevices(w http.ResponseWriter, r *http.Request) {
	developer := a.developer(r)
	if developer == "" {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	a.mu.Lock()
	a.expire()
	latest := make(map[string]time.Time)
	previous := make(map[string]bool)
	for _, s := range a.sessions {
		if s.DeveloperID != developer || s.ReadyAt == nil || s.ForgottenDevice || !a.hasDevice(s.DeviceID) {
			continue
		}
		if s.ReadyAt.After(latest[s.DeviceID]) {
			latest[s.DeviceID] = *s.ReadyAt
		}
		if !active(s.State) {
			previous[s.DeviceID] = true
		}
	}
	a.mu.Unlock()
	result := make([]string, 0, len(previous))
	for device := range previous {
		result = append(result, device)
	}
	slices.SortFunc(result, func(a, b string) int {
		if order := latest[b].Compare(latest[a]); order != 0 {
			return order
		}
		return strings.Compare(a, b)
	})
	writeJSON(w, http.StatusOK, result)
}

func (a *api) forgetDevice(w http.ResponseWriter, r *http.Request) {
	developer := a.developer(r)
	if developer == "" {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	device := r.PathValue("id")
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expire()
	if !a.hasDevice(device) || !a.hasPreviousDevice(developer, device) {
		failure(w, http.StatusNotFound, "not_found")
		return
	}
	for _, s := range a.sessions {
		if s.DeveloperID == developer && s.DeviceID == device && active(s.State) {
			failure(w, http.StatusConflict, "active_session")
			return
		}
	}
	updated := maps.Clone(a.sessions)
	for id, s := range updated {
		if s.DeveloperID == developer && s.DeviceID == device && s.ReadyAt != nil {
			s.ForgottenDevice = true
			updated[id] = s
		}
	}
	if a.stateFile != "" && a.persistSessions(updated) != nil {
		failure(w, http.StatusInternalServerError, "persist_failed")
		return
	}
	a.sessions = updated
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) developerPreferences(w http.ResponseWriter, r *http.Request) {
	developer := a.developer(r)
	if developer == "" {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, map[string]string{"locale": a.locales[developer]})
		return
	}
	var value struct {
		Locale string `json:"locale"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&value) != nil || decoder.Decode(new(any)) != io.EOF ||
		(value.Locale != "en" && value.Locale != "zh-CN") {
		failure(w, http.StatusBadRequest, "invalid_locale")
		return
	}
	locales := maps.Clone(a.locales)
	if locales == nil {
		locales = make(map[string]string)
	}
	locales[developer] = value.Locale
	if a.stateFile != "" && writeSessions(a.stateFile+".preferences.json", locales) != nil {
		failure(w, http.StatusInternalServerError, "persist_failed")
		return
	}
	a.locales = locales
	writeJSON(w, http.StatusOK, map[string]string{"locale": value.Locale})
}

func active(state string) bool {
	return state == "pending" || state == "requested" || state == "approved" || liveRelay(state)
}

func liveRelay(state string) bool {
	return state == "ready" || state == "reconnecting"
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
