package knock

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
)

func (a *api) resume(w http.ResponseWriter, r *http.Request) {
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
	if !a.resumeEnabled || s.RelayPort == 0 || s.SSHKey == "" ||
		(s.State != "approved" && !(liveRelay(s.State) && s.resumeToken != "")) {
		failure(w, http.StatusConflict, "invalid_state")
		return
	}
	if s.resumeToken == "" {
		var raw [32]byte
		rand.Read(raw[:])
		s.resumeToken = hex.EncodeToString(raw[:])
		if err := a.saveSession(s); err != nil {
			failure(w, http.StatusInternalServerError, "session_store_failed")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": s.resumeToken, "relay_host": a.sshHost})
}
