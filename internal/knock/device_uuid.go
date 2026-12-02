package knock

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"regexp"
)

const deviceUUIDSuffix = ".device-uuids.json"

var deviceUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func loadDeviceUUIDs(stateFile string) (map[string]string, error) {
	items := make(map[string]string)
	if stateFile == "" {
		return items, nil
	}
	raw, err := os.ReadFile(stateFile + deviceUUIDSuffix)
	if errors.Is(err, os.ErrNotExist) {
		return items, nil
	}
	if err != nil || json.Unmarshal(raw, &items) != nil || items == nil {
		return nil, errors.New("cannot read Knock device UUID registry")
	}
	seen := make(map[string]bool, len(items))
	for id, uuid := range items {
		if !identityID.MatchString(id) || !deviceUUID.MatchString(uuid) || seen[uuid] {
			return nil, errors.New("invalid Knock device UUID registry")
		}
		seen[uuid] = true
	}
	return items, nil
}

func (a *api) registerDeviceUUID(w http.ResponseWriter, r *http.Request) {
	id := a.deviceIdentity(r)
	if id == "" {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var body struct {
		UUID string `json:"uuid"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || !deviceUUID.MatchString(body.UUID) {
		failure(w, http.StatusBadRequest, "invalid_uuid")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hasEnrolledDevice(id) {
		if id != body.UUID {
			failure(w, http.StatusConflict, "device_uuid_conflict")
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if a.hasEnrolledDevice(body.UUID) {
		failure(w, http.StatusConflict, "device_uuid_conflict")
		return
	}
	if a.uuids[id] == body.UUID {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	for registeredID, uuid := range a.uuids {
		if registeredID != id && uuid == body.UUID {
			failure(w, http.StatusConflict, "device_uuid_conflict")
			return
		}
	}
	updated := maps.Clone(a.uuids)
	if updated == nil {
		updated = make(map[string]string)
	}
	updated[id] = body.UUID
	if a.stateFile != "" && writeSessions(a.stateFile+deviceUUIDSuffix, updated) != nil {
		failure(w, http.StatusInternalServerError, "persist_failed")
		return
	}
	a.uuids = updated
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) getDeviceUUIDs(w http.ResponseWriter, r *http.Request) {
	developer := a.developer(r)
	if developer == "" {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	a.mu.Lock()
	a.expire()
	result := make(map[string]string)
	for _, s := range a.sessions {
		uuid := a.uuids[s.DeviceID]
		if a.hasEnrolledDevice(s.DeviceID) {
			uuid = s.DeviceID
		}
		if uuid != "" && a.hasDevice(s.DeviceID) &&
			(s.DeveloperID == developer || (s.State == "pending" && s.DeveloperID == "")) {
			result[s.DeviceID] = uuid
		}
	}
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, result)
}
