package knock

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDeviceFallbackAccountPersists(t *testing.T) {
	now := time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
	stateFile := filepath.Join(t.TempDir(), "sessions.json")
	a := &api{
		sessions:         map[string]session{},
		devices:          map[string]string{"node": "node-token"},
		developers:       map[string]string{"alice": "alice-token"},
		fallbackAccounts: map[string]deviceFallbackAccount{},
		stateFile:        stateFile,
		now:              func() time.Time { return now },
	}
	handler := a.routes()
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
	const route = "/device-fallback-account"
	do(http.MethodPut, route, "", `{"account":"vivibit","mode":"host_account"}`, 401)
	do(http.MethodPut, route, "alice-token", `{"account":"vivibit","mode":"host_account"}`, 401)
	do(http.MethodPut, route, "node-token", `{"account":"root","mode":"host_account"}`, 400)
	do(http.MethodPut, route, "node-token", `{"account":"bad user","mode":"host_account"}`, 400)
	do(http.MethodPut, route, "node-token", `{"account":"","mode":"host_account"}`, 400)
	do(http.MethodPut, route, "node-token", `{"account":"vivibit","mode":"unknown"}`, 400)
	do(http.MethodPut, route, "node-token", `{"account":"vivibit","mode":"host_account","extra":1}`, 400)
	do(http.MethodPut, route, "node-token", `{"account":"vivibit","mode":"host_account"}`, 204)

	saved, err := loadDeviceFallbackAccounts(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	a.fallbackAccounts = saved
	recorded := saved["node"]
	if recorded.Account != "vivibit" || recorded.Mode != "host_account" || !recorded.UpdatedAt.Equal(now) {
		t.Fatalf("fallback account was not stored: %+v", recorded)
	}

	now = now.Add(time.Hour)
	do(http.MethodPut, route, "node-token", `{"account":"vivibit","mode":"host_account"}`, 204)
	saved, err = loadDeviceFallbackAccounts(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	if !saved["node"].UpdatedAt.Equal(recorded.UpdatedAt) {
		t.Fatal("an unchanged report rewrote the stored update time")
	}

	do(http.MethodPut, route, "node-token", `{"account":"vos_support","mode":"host_agent"}`, 204)
	saved, err = loadDeviceFallbackAccounts(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	if saved["node"].Account != "vos_support" || saved["node"].Mode != "host_agent" ||
		!saved["node"].UpdatedAt.Equal(now) {
		t.Fatalf("a changed report did not update the stored account: %+v", saved["node"])
	}
}

func TestDeviceFallbackAccountReachesSessionResponseOnly(t *testing.T) {
	now := time.Now().UTC()
	stateFile := filepath.Join(t.TempDir(), "sessions.json")
	a := &api{
		sessions:         map[string]session{},
		devices:          map[string]string{"node": "node-token"},
		developers:       map[string]string{"alice": "alice-token"},
		fallbackAccounts: map[string]deviceFallbackAccount{},
		stateFile:        stateFile,
		sshHost:          "relay.example.test",
		now:              func() time.Time { return now },
	}
	handler := a.routes()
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
	do(http.MethodPut, "/device-fallback-account", "node-token", `{"account":"vivibit","mode":"host_account"}`, 204)
	do(http.MethodPost, "/start-ssh", "node-token", `{"duration_minutes":5}`, 201)

	listed := do(http.MethodGet, "", "alice-token", "", 200)
	if !strings.Contains(listed, `"fallback_account":"vivibit"`) ||
		!strings.Contains(listed, `"fallback_mode":"host_account"`) {
		t.Fatalf("the session response did not carry the fallback account: %s", listed)
	}
	if !strings.Contains(listed, `"ssh_host":"relay.example.test"`) {
		t.Fatalf("the session response did not carry the relay host: %s", listed)
	}
	stored, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte("fallback_account")) || bytes.Contains(stored, []byte("fallback_mode")) {
		t.Fatalf("the fallback account reached the session store: %s", stored)
	}
}

func TestDeviceFallbackAccountRegistryValidation(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "sessions.json")
	accounts, err := loadDeviceFallbackAccounts(stateFile)
	if err != nil || len(accounts) != 0 {
		t.Fatalf("a missing registry must load as empty: %v", err)
	}
	for _, content := range []string{
		`{"node":{"account":"root","mode":"host_account"}}`,
		`{"node":{"account":"vivibit","mode":"unknown"}}`,
		`{"node":{"account":"bad user","mode":"host_account"}}`,
		`{"bad device":{"account":"vivibit","mode":"host_account"}}`,
		`not json`,
	} {
		if err := os.WriteFile(stateFile+deviceFallbackAccountFileSuffix, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadDeviceFallbackAccounts(stateFile); err == nil {
			t.Fatalf("an invalid registry was accepted: %s", content)
		}
	}
}
