package knock

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"net/http"
	"strings"
)

// Bind the UUID to the device secret so knowing a displayed UUID does not
// allow another client to claim it, even before the original device enrolls.
func selfEnrollmentUUID(token string) string {
	sum := sha256.Sum256([]byte("knock-device-uuid-v1:" + token))
	sum[6] = (sum[6] & 0x0f) | 0x40
	sum[8] = (sum[8] & 0x3f) | 0x80
	id := hex.EncodeToString(sum[:16])
	return id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
}

func (a *api) selfEnrollDevice(w http.ResponseWriter, r *http.Request) {
	e := a.enrollment
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !enrollmentToken.MatchString(token) || token == a.operatorToken || token == e.issuer ||
		containsToken(a.devices, token) || containsToken(a.developers, token) {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !emptyBody(w, r) {
		return
	}
	id, digest := selfEnrollmentUUID(token), tokenDigest(token)
	a.mu.Lock()
	defer a.mu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if existing := e.devices[digest]; existing != "" {
		writeJSON(w, http.StatusOK, map[string]string{"uuid": existing})
		return
	}
	if e.records.Digests[id] != "" || a.devices[id] != "" || containsToken(a.uuids, id) ||
		a.now().Before(e.records.Grants[digest].ExpiresAt) {
		failure(w, http.StatusConflict, "device_enrollment_conflict")
		return
	}
	if !e.selfEnrollmentLimit.Allow() {
		w.Header().Set("Retry-After", "1")
		failure(w, http.StatusTooManyRequests, "enrollment_rate_limited")
		return
	}
	updated := enrollmentRecords{Digests: maps.Clone(e.records.Digests), Grants: e.records.Grants}
	updated.Digests[id] = digest
	if err := writeSessions(e.path, updated); err != nil {
		failure(w, http.StatusInternalServerError, "persist_failed")
		return
	}
	e.records = updated
	e.devices[digest] = id
	writeJSON(w, http.StatusCreated, map[string]string{"uuid": id})
}
