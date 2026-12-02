package knock

import (
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
)

func TestRotateRelayWithActiveSupport(t *testing.T) {
	require := require.New(t)
	now := time.Now().UTC()
	root := t.TempDir()
	selector := filepath.Join(root, "relay-port")
	path := filepath.Join(root, "sessions.json")
	require.NoError(os.WriteFile(selector, []byte("31001\n"), 0600))
	a := &api{
		devices: map[string]string{"device": "device-token"}, developers: map[string]string{"developer": "developer-token"},
		stateFile: path, sessions: make(map[string]session), now: func() time.Time { return now },
		sshHost: "relay.example.test", relayPortFile: selector, operatorToken: "operator-token", keepLiveSessions: true,
	}
	pub, _, err := ed25519.GenerateKey(nil)
	require.NoError(err)
	key, err := ssh.NewPublicKey(pub)
	require.NoError(err)

	call := func(method, suffix, credential, body string, status int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, basePath+suffix, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+credential)
		w := httptest.NewRecorder()
		a.routes().ServeHTTP(w, req)
		require.Equal(status, w.Code, w.Body.String())
		return w.Body.Bytes()
	}
	approve := func() session {
		t.Helper()
		var pending, approved session
		require.NoError(json.Unmarshal(call("POST", "/start-ssh", "device-token", `{"duration_minutes":30}`, 201), &pending))
		require.Zero(pending.RelayPort)
		keyBody, err := json.Marshal(map[string]string{
			"public_key": string(ssh.MarshalAuthorizedKey(key)), "pairing_code": pending.PairingCode,
		})
		require.NoError(err)
		require.NoError(json.Unmarshal(call("POST", "/"+pending.ID+"/request-ssh", "developer-token", string(keyBody), 200), &approved))
		return approved
	}

	first := approve()
	require.Equal(31001, first.RelayPort)
	ready := `{"port":35001,"user":"vos_support","web_port":35002}`
	call("POST", "/"+first.ID+"/ssh-ready", "device-token", ready, 204)
	require.NoError(os.WriteFile(selector+".new", []byte("31002\n"), 0600))
	require.NoError(os.Rename(selector+".new", selector))
	second := approve()
	require.Equal(31002, second.RelayPort)
	call("GET", "/relay-status", "developer-token", "", http.StatusUnauthorized)
	require.JSONEq(`{"selected_port":31002,"active_by_port":{"31001":1,"31002":1}}`,
		string(call("GET", "/relay-status", "operator-token", "", http.StatusOK)))

	now = now.Add(3 * time.Second)
	call("POST", "/"+first.ID+"/ssh-ready", "device-token", ready, 204)
	require.NotContains(string(call("GET", "", "device-token", "", 200)), "relay_heartbeat_at")
	a.sessions, err = loadSessionsAt(path, true, now.Add(time.Second))
	require.NoError(err)
	require.Equal("ready", a.sessions[first.ID].State)
	require.Equal(31001, a.sessions[first.ID].RelayPort)
	require.Equal(35001, a.sessions[first.ID].SSH.Port)
	require.Equal("https://relay.example.test:35002", a.sessions[first.ID].WebURL)
	require.Equal(now, a.sessions[first.ID].sshSeenAt)
	require.Equal(31002, a.sessions[second.ID].RelayPort)
	stale, err := loadSessionsAt(path, true, now.Add(11*time.Second))
	require.NoError(err)
	require.Equal("ended", stale[first.ID].State)
	call("POST", "/"+first.ID+"/end", "device-token", "", 200)
	require.JSONEq(`{"selected_port":31002,"active_by_port":{"31002":1}}`,
		string(call("GET", "/relay-status", "operator-token", "", 200)))

	offerBody, err := json.Marshal(map[string]any{
		"device_id": "device", "duration_minutes": 30, "public_key": string(ssh.MarshalAuthorizedKey(key)),
	})
	require.NoError(err)
	var offer session
	require.NoError(json.Unmarshal(call("POST", "/offer-ssh", "developer-token", string(offerBody), 201), &offer))
	require.Zero(offer.RelayPort)
	require.NoError(os.WriteFile(selector, []byte("invalid"), 0600))
	call("POST", "/"+offer.ID+"/approve-ssh", "device-token", "", http.StatusServiceUnavailable)
	require.Equal("requested", a.sessions[offer.ID].State)
	require.NoError(os.WriteFile(selector, []byte("31003"), 0600))
	require.NoError(json.Unmarshal(call("POST", "/"+offer.ID+"/approve-ssh", "device-token", "", 200), &offer))
	require.Equal(31003, offer.RelayPort)
}

func TestResumableSessionKeepsPortsAndDeadline(t *testing.T) {
	require := require.New(t)
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	deadline := now.Add(3 * time.Hour)
	s := session{ID: "session", DeviceID: "first", DeveloperID: "dev", State: "ready",
		RelayPort: 28000, ExpiresAt: deadline, SSHKey: "authorized key",
		SSH:    &sshConnection{Host: "relay.example.test", Port: 28001, User: "vos_support"},
		WebURL: "https://relay.example.test:28002", sshSeenAt: now, resumeToken: "fixture credential"}
	a := &api{
		resumeEnabled: true, keepLiveSessions: true, now: func() time.Time { return now },
		sshHost: "relay.example.test", stateFile: filepath.Join(t.TempDir(), "state.json"),
		sessions: map[string]session{s.ID: s}, devices: map[string]string{"first": "device-token", "other": "wrong-device"},
		developers: map[string]string{"dev": "developer-token"},
	}
	require.NoError(a.saveSession(s))
	call := func(method, path, bearer, body string, code int) string {
		t.Helper()
		r := httptest.NewRequest(method, basePath+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		a.routes().ServeHTTP(w, r)
		require.Equal(code, w.Code, w.Body.String())
		return w.Body.String()
	}

	now = now.Add(30 * time.Minute)
	reloaded, err := loadSessionsAt(a.stateFile, true, now)
	require.NoError(err)
	a.sessions = reloaded
	require.Contains(call("GET", "", "device-token", "", 200), `"state":"reconnecting"`)
	require.Contains(call("GET", "", "developer-token", "", 200), ":28002")
	require.NotContains(call("GET", "", "developer-token", "", 200), s.resumeToken)
	call("POST", "/session/resume", "wrong-device", "", 404)
	require.Contains(call("POST", "/session/resume", "device-token", "", 200), s.resumeToken)
	call("POST", "/session/ssh-ready", "device-token", `{"port":28122,"user":"vos_support","web_port":28002}`, 409)
	call("POST", "/session/ssh-ready", "device-token", `{"port":28001,"user":"vos_support","web_port":28002}`, 204)
	require.Equal("ready", a.sessions[s.ID].State)
	require.Equal(deadline, a.sessions[s.ID].ExpiresAt)
	now = deadline
	result := call("GET", "", "device-token", "", 200)
	require.Contains(result, `"state":"expired"`)
	call("POST", "/session/resume", "device-token", "", 409)
}
