package ports

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strconv"
	"time"
)

const SupportCredentialMetadata = "knock_resume_token"

type SupportLease struct {
	Port  int
	Token string
}

// LoadSupportLeases reads the control service's atomic state snapshot.
func LoadSupportLeases(path string, relayPort int, now time.Time) (map[string]SupportLease, error) {
	var sessions map[string]struct {
		ID        string    `json:"id"`
		State     string    `json:"state"`
		RelayPort int       `json:"relay_port"`
		ExpiresAt time.Time `json:"expires_at"`
		Token     string    `json:"relay_resume_token"`
		SSH       *struct {
			Port int `json:"port"`
		} `json:"ssh"`
		WebURL string `json:"web_url"`
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(raw, &sessions) != nil || sessions == nil {
		return nil, errors.New("invalid support lease snapshot")
	}
	leases := make(map[string]SupportLease)
	for _, s := range sessions {
		if s.Token == "" || s.RelayPort != relayPort || !now.Before(s.ExpiresAt) ||
			(s.State != "approved" && s.State != "ready" && s.State != "reconnecting") {
			continue
		}
		var ssh, web int
		if s.SSH != nil {
			ssh = s.SSH.Port
			endpoint, err := url.Parse(s.WebURL)
			if err != nil {
				return nil, errors.New("invalid support web lease")
			}
			web, _ = strconv.Atoi(endpoint.Port())
			if ssh < 28000 || ssh > 38000 || web < 28000 || web > 38000 || ssh == web {
				return nil, errors.New("invalid support lease ports")
			}
		}
		leases["knock-"+s.ID] = SupportLease{Port: ssh, Token: s.Token}
		leases["knock-"+s.ID+"-web"] = SupportLease{Port: web, Token: s.Token}
	}
	return leases, nil
}
