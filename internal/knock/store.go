package knock

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

var identityID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

func loadIdentities(file, fallbackID, fallbackToken string) (map[string]string, error) {
	if file == "" {
		if len(fallbackToken) < 32 {
			return nil, errors.New("Knock identity token must be at least 32 characters")
		}
		return map[string]string{fallbackID: fallbackToken}, nil
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, errors.New("cannot read Knock identity file")
	}
	var tokens map[string]string
	if json.Unmarshal(raw, &tokens) != nil || len(tokens) == 0 {
		return nil, errors.New("invalid Knock identity file")
	}
	for id, value := range tokens {
		if !identityID.MatchString(id) || len(value) < 32 {
			return nil, errors.New("invalid Knock identity or token")
		}
	}
	return tokens, nil
}

func loadDeveloperLocales(stateFile string) (map[string]string, error) {
	if stateFile == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(stateFile + ".preferences.json")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("cannot read Knock developer preferences")
	}
	var locales map[string]string
	if json.Unmarshal(raw, &locales) != nil || locales == nil {
		return nil, errors.New("invalid Knock developer preferences")
	}
	for id, locale := range locales {
		if !identityID.MatchString(id) || (locale != "en" && locale != "zh-CN") {
			return nil, errors.New("invalid Knock developer locale")
		}
	}
	return locales, nil
}

func loadSessions(path string) (map[string]session, error) {
	sessions := make(map[string]session)
	if path == "" {
		return sessions, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return sessions, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &sessions); err != nil || sessions == nil {
		return nil, errors.New("invalid Knock session store")
	}
	// A restart cannot establish whether a former tunnel still exists.
	for id, s := range sessions {
		if s.State == "ready" {
			s.State = "ended"
			s.clearSSH()
			sessions[id] = s
		}
	}
	return sessions, nil
}

func (a *api) saveSession(s session) error {
	old, existed := a.sessions[s.ID]
	a.sessions[s.ID] = s
	if a.stateFile == "" {
		return nil
	}
	if err := writeSessions(a.stateFile, a.sessions); err != nil {
		if existed {
			a.sessions[s.ID] = old
		} else {
			delete(a.sessions, s.ID)
		}
		return err
	}
	return nil
}

func writeSessions(path string, value any) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".knock-state-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	writeErr := json.NewEncoder(tmp).Encode(value)
	syncErr := tmp.Sync()
	if err := errors.Join(writeErr, syncErr, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (a *api) expire() {
	now := a.now()
	for id, s := range a.sessions {
		if active(s.State) && !now.Before(s.ExpiresAt) {
			s.State = "expired"
		} else if s.State == "ready" && now.Sub(s.sshSeenAt) > 10*time.Second {
			s.State = "ended"
		} else {
			continue
		}
		s.clearSSH()
		a.sessions[id] = s
	}
}

func (s *session) clearSSH() {
	s.SSH = nil
	s.WebURL = ""
	s.SSHKey = ""
}

func (s *session) startAccess(now time.Time) {
	s.AccessStartedAt = &now
	s.ExpiresAt = now.Add(time.Duration(s.DurationMinutes) * time.Minute)
}
