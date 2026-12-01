package knock

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestSupportWorkflow(t *testing.T) {
	now := time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
	a := &api{
		sessions:   make(map[string]session),
		devices:    map[string]string{"first": "device-first", "second": "device-second"},
		developers: map[string]string{"alice": "alice", "bob": "bob"},
		stateFile:  filepath.Join(t.TempDir(), "sessions.json"),
		sshHost:    "relay.example.test",
		now:        func() time.Time { return now },
	}
	h := a.routes()
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	publicKey := string(ssh.MarshalAuthorizedKey(key))
	do := func(method, suffix, token string, body any, expected int) *httptest.ResponseRecorder {
		t.Helper()
		var data []byte
		if body != nil {
			data, err = json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, basePath+suffix, bytes.NewReader(data))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != expected {
			t.Fatalf("%s %s returned %d, want %d: %s", method, suffix, rec.Code, expected, rec.Body)
		}
		return rec
	}
	sessionFrom := func(rec *httptest.ResponseRecorder) session {
		t.Helper()
		var s session
		if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	list := func(token string) []session {
		t.Helper()
		var values []session
		if err := json.Unmarshal(do(http.MethodGet, "", token, nil, 200).Body.Bytes(), &values); err != nil {
			t.Fatal(err)
		}
		return values
	}
	offer := map[string]any{"device_id": "first", "duration_minutes": 21, "public_key": publicKey}
	do(http.MethodPost, "/offer-ssh", "alice", offer, 403)
	first := sessionFrom(do(http.MethodPost, "/start-ssh", "device-first", map[string]int{"duration_minutes": 17}, 201))
	second := sessionFrom(do(http.MethodPost, "/start-ssh", "device-second", map[string]int{"duration_minutes": 5}, 201))
	if first.ID == second.ID || !regexp.MustCompile(`^[0-9]{6}$`).MatchString(first.PairingCode) ||
		!first.RespondBy.Equal(now.Add(30*time.Minute)) || first.AccessStartedAt != nil {
		t.Fatalf("unexpected first session: %+v", first)
	}
	if len(list("alice")) != 2 || len(list("device-first")) != 1 || list("device-second")[0].ID != second.ID {
		t.Fatal("developer queue or device scope is incorrect")
	}

	now = now.Add(3 * time.Minute)
	do(http.MethodPost, "/"+first.ID+"/end", "device-second", nil, 404)
	claim := sessionFrom(do(http.MethodPost, "/"+first.ID+"/request-ssh", "alice", map[string]string{"public_key": publicKey}, 200))
	if claim.State != "approved" || claim.AccessStartedAt == nil || !claim.AccessStartedAt.Equal(now) || !claim.ExpiresAt.Equal(now.Add(17*time.Minute)) {
		t.Fatalf("customer clock started at the wrong event: %+v", claim)
	}
	do(http.MethodPost, "/"+first.ID+"/request-ssh", "bob", map[string]string{"public_key": publicKey}, 404)
	do(http.MethodPost, "/"+first.ID+"/ssh-ready", "device-first", map[string]any{"port": 28000, "user": "support"}, 400)
	endpoints := map[string]any{"port": 28000, "web_port": 38000, "user": "support"}
	do(http.MethodPost, "/"+first.ID+"/ssh-ready", "device-first", endpoints, 204)
	ready := list("device-first")[0]
	if ready.SSH != nil || ready.WebURL != "" {
		t.Fatal("customer response revealed a relay endpoint")
	}
	do(http.MethodPost, "/"+first.ID+"/end", "device-first", nil, 200)
	do(http.MethodPost, "/offer-ssh", "bob", offer, 403)
	beforeApprove := sessionFrom(do(http.MethodPost, "/offer-ssh", "alice", offer, 201))
	now = now.Add(5 * time.Minute)
	approved := sessionFrom(do(http.MethodPost, "/"+beforeApprove.ID+"/approve-ssh", "device-first", nil, 200))
	if approved.AccessStartedAt != nil || approved.DurationMinutes != 21 {
		t.Fatalf("approval started or altered requested working time: %+v", approved)
	}
	do(http.MethodPost, "/"+beforeApprove.ID+"/ssh-ready", "device-first", endpoints, 409)
	now = now.Add(15 * time.Second)
	started := sessionFrom(do(http.MethodPost, "/"+beforeApprove.ID+"/key-installed", "device-first", nil, 200))
	if started.AccessStartedAt == nil || !started.AccessStartedAt.Equal(now) || !started.ExpiresAt.Equal(now.Add(21*time.Minute)) {
		t.Fatalf("developer clock did not start when the key was installed: %+v", started)
	}
	do(http.MethodPost, "/"+beforeApprove.ID+"/ssh-ready", "device-first", endpoints, 204)
	saved, err := loadSessions(a.stateFile)
	if err != nil || len(saved) != 3 || saved[beforeApprove.ID].SSH != nil || saved[beforeApprove.ID].State != "ended" ||
		saved[beforeApprove.ID].ReadyAt == nil {
		t.Fatalf("history or restart cleanup incorrect: %v", err)
	}
	now = now.Add(30 * time.Minute)
	if state := list("device-second")[0].State; state != "expired" {
		t.Fatalf("response window did not expire: %s", state)
	}
}
