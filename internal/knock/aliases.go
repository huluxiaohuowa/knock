package knock

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

const deviceAliasFileSuffix = ".device-aliases.json"

func validDeviceAlias(alias string) bool {
	return utf8.ValidString(alias) && utf8.RuneCountInString(alias) <= 48 &&
		strings.IndexFunc(alias, func(r rune) bool { return !unicode.IsPrint(r) }) == -1
}

func loadDeviceAliases(stateFile string) (map[string]map[string]string, error) {
	result := make(map[string]map[string]string)
	if stateFile == "" {
		return result, nil
	}
	raw, err := os.ReadFile(stateFile + deviceAliasFileSuffix)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return nil, errors.New("cannot read Knock device aliases")
	}
	if json.Unmarshal(raw, &result) != nil || result == nil {
		return nil, errors.New("invalid Knock device aliases")
	}
	for developer, aliases := range result {
		if !identityID.MatchString(developer) || aliases == nil {
			return nil, errors.New("invalid Knock device alias owner")
		}
		for id, alias := range aliases {
			if !identityID.MatchString(id) || alias == "" || !validDeviceAlias(alias) {
				return nil, errors.New("invalid Knock device alias")
			}
		}
	}
	return result, nil
}

// Alias eligibility includes live requests the developer can see. A nickname
// does not make the device eligible for a developer-initiated offer.
func (a *api) canEditDeviceAlias(developer, id string) bool {
	if a.devices[id] == "" {
		return false
	}
	if a.hasPreviousDevice(developer, id) {
		return true
	}
	for _, s := range a.sessions {
		if s.DeviceID != id || !active(s.State) {
			continue
		}
		if s.DeveloperID == developer || (s.Initiator == "customer" && s.State == "pending" && s.DeveloperID == "") {
			return true
		}
	}
	return false
}

func (a *api) listDeviceAliases(w http.ResponseWriter, r *http.Request) {
	developer := a.developer(r)
	if developer == "" {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	a.mu.Lock()
	a.expire()
	result := make(map[string]string)
	for id, alias := range a.aliases[developer] {
		if a.canEditDeviceAlias(developer, id) {
			result[id] = alias
		}
	}
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, result)
}

func (a *api) setDeviceAlias(w http.ResponseWriter, r *http.Request) {
	developer := a.developer(r)
	if developer == "" {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	id := r.PathValue("id")
	var body struct {
		Alias *string `json:"alias"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || body.Alias == nil || decoder.Decode(new(any)) != io.EOF {
		failure(w, http.StatusBadRequest, "invalid_alias")
		return
	}
	alias := strings.TrimSpace(*body.Alias)
	if !validDeviceAlias(alias) {
		failure(w, http.StatusBadRequest, "invalid_alias")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expire()
	if !a.canEditDeviceAlias(developer, id) {
		failure(w, http.StatusNotFound, "not_found")
		return
	}
	if a.aliases[developer][id] == alias {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	updated := maps.Clone(a.aliases)
	if updated == nil {
		updated = make(map[string]map[string]string)
	}
	personal := maps.Clone(updated[developer])
	if personal == nil {
		personal = make(map[string]string)
	}
	if alias == "" {
		delete(personal, id)
	} else {
		personal[id] = alias
	}
	if len(personal) == 0 {
		delete(updated, developer)
	} else {
		updated[developer] = personal
	}
	if a.stateFile != "" && writeSessions(a.stateFile+deviceAliasFileSuffix, updated) != nil {
		failure(w, http.StatusInternalServerError, "persist_failed")
		return
	}
	a.aliases = updated
	w.WriteHeader(http.StatusNoContent)
}
