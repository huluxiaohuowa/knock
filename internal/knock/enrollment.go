package knock

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	enrollmentSuffix   = ".device-enrollment.json"
	enrollmentGrantTTL = 7 * 24 * time.Hour
)

var enrollmentToken = regexp.MustCompile(`^[0-9a-f]{64}$`)

type enrollmentGrant struct {
	ExpiresAt time.Time `json:"expires_at"`
	DeviceID  string    `json:"device_id,omitempty"`
}

type enrollmentRecords struct {
	Digests map[string]string          `json:"devices"`
	Grants  map[string]enrollmentGrant `json:"grants,omitempty"`
}

type deviceEnrollment struct {
	mu                  sync.RWMutex
	path                string
	issuer              string
	records             enrollmentRecords
	devices             map[string]string
	selfEnrollmentLimit *rate.Limiter
}

func tokenDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func loadDeviceEnrollment(stateFile, issuer, operator string, devices, developers, uuids map[string]string) (*deviceEnrollment, error) {
	return loadDeviceEnrollmentWithMode(stateFile, issuer, operator, devices, developers, uuids, false)
}

func loadDeviceEnrollmentWithMode(stateFile, issuer, operator string, devices, developers, uuids map[string]string, selfEnrollment bool) (*deviceEnrollment, error) {
	if selfEnrollment && stateFile == "" {
		return nil, errors.New("automatic device enrollment requires persistent state")
	}
	if stateFile == "" && issuer == "" {
		return nil, nil
	}
	if issuer != "" && (stateFile == "" || !enrollmentToken.MatchString(issuer)) {
		return nil, errors.New("Knock enrollment requires persistent state and a 64-digit lowercase hex issuer token")
	}
	e := &deviceEnrollment{
		path: stateFile + enrollmentSuffix, issuer: issuer,
		records: enrollmentRecords{Digests: make(map[string]string), Grants: make(map[string]enrollmentGrant)},
		devices: make(map[string]string),
	}
	raw, err := os.ReadFile(e.path)
	if err == nil {
		if json.Unmarshal(raw, &e.records) != nil || e.records.Digests == nil {
			return nil, errors.New("invalid Knock enrollment registry")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("cannot read Knock enrollment registry")
	}
	if issuer == "" && len(e.records.Digests) == 0 && !selfEnrollment {
		return nil, nil
	}
	if selfEnrollment {
		e.selfEnrollmentLimit = rate.NewLimiter(rate.Every(time.Second), 20)
	}
	if issuer != "" && (issuer == operator || containsToken(devices, issuer) || containsToken(developers, issuer)) {
		return nil, errors.New("Knock enrollment issuer token must be distinct")
	}
	reserved := make(map[string]bool)
	for _, tokens := range []map[string]string{devices, developers} {
		for _, token := range tokens {
			reserved[tokenDigest(token)] = true
		}
	}
	reserved[tokenDigest(operator)] = true
	reserved[tokenDigest(issuer)] = true
	for id, digest := range e.records.Digests {
		if !deviceUUID.MatchString(id) || !enrollmentToken.MatchString(digest) ||
			devices[id] != "" || containsToken(uuids, id) || reserved[digest] || e.devices[digest] != "" {
			return nil, errors.New("conflicting or invalid Knock enrollment registry entry")
		}
		e.devices[digest] = id
	}
	if e.records.Grants == nil {
		e.records.Grants = make(map[string]enrollmentGrant)
	}
	for digest, grant := range e.records.Grants {
		if !enrollmentToken.MatchString(digest) || grant.ExpiresAt.IsZero() ||
			(grant.DeviceID != "" && e.records.Digests[grant.DeviceID] == "") {
			return nil, errors.New("invalid Knock enrollment grant")
		}
	}
	return e, nil
}

func containsToken(records map[string]string, token string) bool {
	for _, value := range records {
		if subtle.ConstantTimeCompare([]byte(value), []byte(token)) == 1 {
			return true
		}
	}
	return false
}

func (a *api) deviceIdentity(r *http.Request) string {
	if id := identity(r, a.devices); id != "" || a.enrollment == nil {
		return id
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !enrollmentToken.MatchString(token) {
		return ""
	}
	e := a.enrollment
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.devices[tokenDigest(token)]
}

func (a *api) hasEnrolledDevice(id string) bool {
	if a.enrollment == nil {
		return false
	}
	e := a.enrollment
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.records.Digests[id] != ""
}

func (a *api) hasDevice(id string) bool {
	return a.devices[id] != "" || a.hasEnrolledDevice(id)
}

// Mint grants only in trusted provisioning infrastructure. Individual grants
// can be delivered to a host without giving it authority to enroll other hosts.
func (a *api) createEnrollmentGrant(w http.ResponseWriter, r *http.Request) {
	e := a.enrollment
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || subtle.ConstantTimeCompare([]byte(token), []byte(e.issuer)) != 1 {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !emptyBody(w, r) {
		return
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		failure(w, http.StatusInternalServerError, "grant_failed")
		return
	}
	grantToken := hex.EncodeToString(random[:])
	now := a.now()
	expiry := now.Add(enrollmentGrantTTL)
	e.mu.Lock()
	defer e.mu.Unlock()
	grants := maps.Clone(e.records.Grants)
	for digest, grant := range grants {
		if !now.Before(grant.ExpiresAt) {
			delete(grants, digest)
		}
	}
	grants[tokenDigest(grantToken)] = enrollmentGrant{ExpiresAt: expiry}
	updated := enrollmentRecords{Digests: e.records.Digests, Grants: grants}
	if writeSessions(e.path, updated) != nil {
		failure(w, http.StatusInternalServerError, "persist_failed")
		return
	}
	e.records = updated
	writeJSON(w, http.StatusCreated, map[string]any{"grant": grantToken, "expires_at": expiry})
}

func (a *api) enrollDevice(w http.ResponseWriter, r *http.Request) {
	e := a.enrollment
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !enrollmentToken.MatchString(token) {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var body struct {
		UUID  string `json:"uuid"`
		Token string `json:"device_token"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF ||
		!deviceUUID.MatchString(body.UUID) || !enrollmentToken.MatchString(body.Token) {
		failure(w, http.StatusBadRequest, "invalid_enrollment")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	grantDigest := tokenDigest(token)
	grant := e.records.Grants[grantDigest]
	usingIssuer := subtle.ConstantTimeCompare([]byte(token), []byte(e.issuer)) == 1
	if !usingIssuer && !a.now().Before(grant.ExpiresAt) {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !usingIssuer && grant.DeviceID != "" &&
		(grant.DeviceID != body.UUID || e.records.Digests[body.UUID] != tokenDigest(body.Token)) {
		failure(w, http.StatusConflict, "device_enrollment_conflict")
		return
	}
	digest := tokenDigest(body.Token)
	if e.records.Digests[body.UUID] == digest && (usingIssuer || grant.DeviceID == body.UUID) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if e.records.Digests[body.UUID] != "" || a.devices[body.UUID] != "" || containsToken(a.uuids, body.UUID) ||
		e.devices[digest] != "" || e.records.Grants[digest].ExpiresAt.After(a.now()) || body.Token == e.issuer || body.Token == a.operatorToken ||
		containsToken(a.devices, body.Token) || containsToken(a.developers, body.Token) {
		failure(w, http.StatusConflict, "device_enrollment_conflict")
		return
	}
	updated := enrollmentRecords{Digests: maps.Clone(e.records.Digests), Grants: e.records.Grants}
	updated.Digests[body.UUID] = digest
	if !usingIssuer {
		updated.Grants = maps.Clone(e.records.Grants)
		grant.DeviceID = body.UUID
		updated.Grants[grantDigest] = grant
	}
	if writeSessions(e.path, updated) != nil {
		failure(w, http.StatusInternalServerError, "persist_failed")
		return
	}
	e.records = updated
	e.devices[digest] = body.UUID
	w.WriteHeader(http.StatusNoContent)
}
