package knock

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// The device reports whether the session key reached the host account, so the
// console can name the credential the developer has to use.
func TestKeyInstalledReportNamesTheCredential(t *testing.T) {
	now := time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
	stateFile := filepath.Join(t.TempDir(), "sessions.json")
	a := &api{
		sessions:   map[string]session{},
		devices:    map[string]string{"node": "node-token", "agent": "agent-token"},
		developers: map[string]string{"alice": "alice-token"},
		fallbackAccounts: map[string]deviceFallbackAccount{
			"node":  {Account: "vivibit", Mode: fallbackModeHostAccount},
			"agent": {Account: "vos_support", Mode: fallbackModeHostAgent},
		},
		stateFile: stateFile,
		sshHost:   "relay.example.test",
		now:       func() time.Time { return now },
	}
	handler := a.routes()
	public, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	publicKey := string(ssh.MarshalAuthorizedKey(key))
	do := func(method, route, token, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, basePath+route, bytes.NewBufferString(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s returned %d, want %d: %s", method, route, w.Code, status, w.Body.String())
		}
		return w.Body.String()
	}
	sessionOf := func(body string) session {
		t.Helper()
		var s session
		if err := json.Unmarshal([]byte(body), &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	listOf := func(body string) []session {
		t.Helper()
		var values []session
		if err := json.Unmarshal([]byte(body), &values); err != nil {
			t.Fatal(err)
		}
		return values
	}
	// claim returns an approved session for the device.
	claim := func(device, token string) session {
		t.Helper()
		started := sessionOf(do(http.MethodPost, "/start-ssh", token, `{"duration_minutes":30}`, 201))
		body, err := json.Marshal(map[string]string{
			"public_key": publicKey, "pairing_code": started.PairingCode,
		})
		if err != nil {
			t.Fatal(err)
		}
		return sessionOf(do(http.MethodPost, "/"+started.ID+"/request-ssh", "alice-token", string(body), 200))
	}
	installed := func(s session) (bool, bool) {
		t.Helper()
		if s.KeyInstalled == nil {
			return false, false
		}
		return *s.KeyInstalled, true
	}

	// A device without the host agent reports the result of the install.
	fallback := claim("node", "node-token")
	reported := sessionOf(do(http.MethodPost, "/"+fallback.ID+"/key-installed", "node-token",
		`{"installed":true}`, 200))
	if value, ok := installed(reported); !ok || !value {
		t.Fatalf("the device report was not stored: %+v", reported)
	}
	values := listOf(do(http.MethodGet, "", "alice-token", "", 200))
	if value, ok := installed(values[0]); !ok || !value {
		t.Fatalf("the console does not see the report: %+v", values[0])
	}

	// A device without the host agent keeps the password login when it
	// reports nothing, because the old device never wrote the key.
	legacy := claim("node", "node-token")
	old := sessionOf(do(http.MethodPost, "/"+legacy.ID+"/key-installed", "node-token", "", 200))
	if value, ok := installed(old); !ok || value {
		t.Fatalf("a legacy report must not claim the session key: %+v", old)
	}

	// The host agent wrote the key back then, so a legacy report keeps it.
	managed := claim("agent", "agent-token")
	written := sessionOf(do(http.MethodPost, "/"+managed.ID+"/key-installed", "agent-token", "", 200))
	if value, ok := installed(written); !ok || !value {
		t.Fatalf("a legacy report must keep the host agent key: %+v", written)
	}

	// A device that reports after the endpoint is ready still updates the
	// console, because the report can arrive after the first heartbeat.
	late := claim("node", "node-token")
	do(http.MethodPost, "/"+late.ID+"/ssh-ready", "node-token",
		`{"port":28000,"web_port":28001,"user":"vivibit"}`, 204)
	reported = sessionOf(do(http.MethodPost, "/"+late.ID+"/key-installed", "node-token",
		`{"installed":false}`, 200))
	if value, ok := installed(reported); !ok || value {
		t.Fatalf("a late report must record the failed install: %+v", reported)
	}

	// A report that names no result is rejected.
	broken := claim("node", "node-token")
	do(http.MethodPost, "/"+broken.ID+"/key-installed", "node-token", `{"installed":"yes"}`, 400)
	do(http.MethodPost, "/"+broken.ID+"/key-installed", "node-token", `{"unknown":true}`, 400)

	// The report survives a restart of the control service.
	saved, err := loadSessions(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	a.sessions = saved
	restored := listOf(do(http.MethodGet, "", "alice-token", "", 200))
	found := false
	for _, item := range restored {
		if item.ID == fallback.ID {
			found = true
			if value, ok := installed(item); !ok || !value {
				t.Fatalf("the report did not survive the restart: %+v", item)
			}
		}
	}
	if !found {
		t.Fatal("the session did not survive the restart")
	}
}
