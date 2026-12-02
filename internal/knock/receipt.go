package knock

import "net/http"

func (a *api) receiveOffer(w http.ResponseWriter, r *http.Request) {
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
	if s.ReceivedAt != nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if s.Initiator != "developer" || s.State != "requested" {
		failure(w, http.StatusConflict, "invalid_state")
		return
	}
	now := a.now()
	s.ReceivedAt = &now
	a.respond(w, http.StatusNoContent, s, false)
}
