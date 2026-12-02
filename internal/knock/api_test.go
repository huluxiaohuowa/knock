package knock

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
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
	offer := map[string]any{"device_id": "first", "duration_minutes": 2160, "public_key": publicKey}
	do(http.MethodPost, "/offer-ssh", "alice", offer, 403)
	first := sessionFrom(do(http.MethodPost, "/start-ssh", "device-first", map[string]int{"duration_minutes": 1500}, 201))
	second := sessionFrom(do(http.MethodPost, "/start-ssh", "device-second", map[string]int{"duration_minutes": 5}, 201))
	if first.ID == second.ID || !regexp.MustCompile(`^[0-9]{6}$`).MatchString(first.PairingCode) ||
		!first.RespondBy.Equal(now.Add(30*time.Minute)) || first.AccessStartedAt != nil {
		t.Fatalf("unexpected first session: %+v", first)
	}
	if len(list("alice")) != 2 || len(list("device-first")) != 1 || list("device-second")[0].ID != second.ID {
		t.Fatal("developer queue or device scope is incorrect")
	}

	for _, item := range list("alice") {
		if item.PairingCode != "" {
			t.Fatal("developer list reveals the customer's pairing code")
		}
	}
	if list("device-first")[0].PairingCode != first.PairingCode {
		t.Fatal("customer list should show its own pairing code")
	}

	now = now.Add(3 * time.Minute)
	do(http.MethodPost, "/"+first.ID+"/end", "device-second", nil, 404)
	do(http.MethodPost, "/"+first.ID+"/request", "alice", nil, 409)
	claimPath := "/" + first.ID + "/request-ssh"
	do(http.MethodPost, claimPath, "alice", map[string]string{"public_key": publicKey}, 400)
	do(http.MethodPost, claimPath, "alice", map[string]string{"public_key": publicKey, "pairing_code": "1e0000"}, 400)
	wrong := "999999"
	if first.PairingCode == wrong {
		wrong = "999998"
	}
	for range maxPairingFailures {
		do(http.MethodPost, claimPath, "alice", map[string]string{"public_key": publicKey, "pairing_code": wrong}, 403)
	}
	correct := map[string]string{"public_key": publicKey, "pairing_code": first.PairingCode}
	limited := do(http.MethodPost, claimPath, "bob", correct, 429)
	if limited.Header().Get("Retry-After") != "60" {
		t.Fatal("pairing rate limit must provide a retry delay")
	}
	unclaimed := list("device-first")[0]
	if unclaimed.State != "pending" || unclaimed.SSHKey != "" || unclaimed.AccessStartedAt != nil ||
		unclaimed.DeveloperID != "" || unclaimed.RelayPort != 0 {
		t.Fatal("failed pairing changed the session or provisioned access")
	}
	now = now.Add(pairingRetryDelay)
	claim := sessionFrom(do(http.MethodPost, claimPath, "alice", correct, 200))
	if claim.PairingCode != "" || sessionFrom(do(http.MethodPost, claimPath, "alice", correct, 200)).PairingCode != "" {
		t.Fatal("claim or idempotent retry reveals the customer's pairing code")
	}
	if claim.State != "approved" || claim.AccessStartedAt == nil || !claim.AccessStartedAt.Equal(now) || !claim.ExpiresAt.Equal(now.Add(25*time.Hour)) {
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
	for range 2 {
		ended := sessionFrom(do(http.MethodPost, "/"+first.ID+"/end", "alice", nil, 200))
		if ended.PairingCode != "" {
			t.Fatal("developer ending or retry reveals the customer's pairing code")
		}
	}
	if list("device-first")[0].PairingCode != first.PairingCode {
		t.Fatal("developer redaction changed the customer record")
	}
	do(http.MethodPost, "/offer-ssh", "bob", offer, 403)
	beforeApprove := sessionFrom(do(http.MethodPost, "/offer-ssh", "alice", offer, 201))
	now = now.Add(5 * time.Minute)
	approved := sessionFrom(do(http.MethodPost, "/"+beforeApprove.ID+"/approve-ssh", "device-first", nil, 200))
	if approved.AccessStartedAt != nil || approved.DurationMinutes != 2160 {
		t.Fatalf("approval started or altered requested working time: %+v", approved)
	}
	do(http.MethodPost, "/"+beforeApprove.ID+"/ssh-ready", "device-first", endpoints, 409)
	now = now.Add(15 * time.Second)
	started := sessionFrom(do(http.MethodPost, "/"+beforeApprove.ID+"/key-installed", "device-first", nil, 200))
	if started.AccessStartedAt == nil || !started.AccessStartedAt.Equal(now) || !started.ExpiresAt.Equal(now.Add(36*time.Hour)) {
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

func TestForgetDevice(t *testing.T) {
	now := time.Now().UTC()
	stateFile := filepath.Join(t.TempDir(), "sessions.json")
	a := &api{
		sessions: map[string]session{
			"alice-history": {ID: "alice-history", DeviceID: "node", DeveloperID: "alice", State: "ended", ReadyAt: &now},
			"bob-history":   {ID: "bob-history", DeviceID: "node", DeveloperID: "bob", State: "ended", ReadyAt: &now},
			"active":        {ID: "active", DeviceID: "node", DeveloperID: "alice", State: "requested", ExpiresAt: now.Add(time.Minute)},
		},
		devices:    map[string]string{"node": "device"},
		developers: map[string]string{"alice": "alice", "bob": "bob"},
		stateFile:  stateFile,
		now:        func() time.Time { return now },
	}
	handler := a.routes()
	request := func(method, suffix, token string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, basePath+suffix, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s returned %d, want %d", suffix, w.Code, status)
		}
		return w
	}
	request(http.MethodDelete, "/devices/node", "device", 401)
	request(http.MethodDelete, "/devices/node", "alice", 409)
	delete(a.sessions, "active")
	request(http.MethodDelete, "/devices/node", "alice", 204)
	request(http.MethodDelete, "/devices/node", "alice", 404)
	persisted, err := loadSessions(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	a.sessions = persisted
	if a.hasPreviousDevice("alice", "node") || !a.hasPreviousDevice("bob", "node") {
		t.Fatal("device removal did not persist for just the requesting developer")
	}
	deviceHistory := request(http.MethodGet, "", "device", 200).Body.Bytes()
	if !bytes.Contains(deviceHistory, []byte("alice-history")) || bytes.Contains(deviceHistory, []byte("forgotten_device")) {
		t.Fatal("device removal deleted history or exposed internal state")
	}
	a.sessions["new"] = session{DeviceID: "node", DeveloperID: "alice", State: "ended", ReadyAt: &now}
	if !a.hasPreviousDevice("alice", "node") {
		t.Fatal("a newly completed session must restore the device")
	}
}

func TestDeveloperLanguagePreferenceIsPrivateAndPersists(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "sessions.json")
	a := &api{
		developers: map[string]string{"alice": "alice-token", "bob": "bob-token"},
		devices:    map[string]string{"test": "device-token"},
		stateFile:  stateFile,
	}
	handler := a.routes()
	request := func(method, token, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, basePath+"/preferences", bytes.NewBufferString(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("status = %d, expected %d", w.Code, status)
		}
		return w.Body.String()
	}
	request(http.MethodPut, "device-token", `{"locale":"en"}`, 401)
	request(http.MethodPut, "alice-token", `{"locale":"fr"}`, 400)
	request(http.MethodPut, "alice-token", `{"locale":"zh-CN"}`, 200)
	locales, err := loadDeveloperLocales(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	a.locales = locales
	if got := request(http.MethodGet, "alice-token", "", 200); got != "{\"locale\":\"zh-CN\"}\n" {
		t.Fatalf("saved language did not survive reload: %s", got)
	}
	if got := request(http.MethodGet, "bob-token", "", 200); got != "{\"locale\":\"\"}\n" {
		t.Fatal("another developer could see the preference")
	}
}

func TestReportedSSHAccounts(t *testing.T) {
	for _, tc := range []struct {
		user  string
		users []string
		valid bool
	}{
		{"legacy", nil, true},
		{"vos_support", []string{"vos_support"}, true},
		{"ictrek", []string{"ictrek"}, false},
		{"root", nil, false},
		{"ictrek", []string{"vivibit", "ictrek"}, false},
		{"vivibit", []string{"vivibit", "vivibit"}, false},
	} {
		if got := validReportedUsers(tc.user, tc.users); got != tc.valid {
			t.Errorf("validReportedUsers(%q, %v) = %v, want %v", tc.user, tc.users, got, tc.valid)
		}
	}
}

func TestDeviceAliasIsPrivateAndPersists(t *testing.T) {
	now := time.Now()
	stateFile := filepath.Join(t.TempDir(), "sessions.json")
	a := &api{
		developers: map[string]string{"alice": "alice-token", "bob": "bob-token", "other": "other-token"},
		devices:    map[string]string{"node": "node-token"},
		sessions: map[string]session{
			"alice-history": {DeviceID: "node", DeveloperID: "alice", State: "ended", ReadyAt: &now},
			"bob-history":   {DeviceID: "node", DeveloperID: "bob", State: "ended", ReadyAt: &now},
		},
		stateFile: stateFile,
		now:       func() time.Time { return now },
	}
	handler := a.routes()
	request := func(method, route, token, body string, status int) string {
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
	const route = "/devices/node/alias"
	request(http.MethodPut, route, "node-token", `{"alias":"工作站"}`, 401)
	request(http.MethodPut, route, "other-token", `{"alias":"工作站"}`, 404)
	request(http.MethodPut, route, "alice-token", `{"alias":null}`, 400)
	request(http.MethodPut, route, "alice-token", `{"alias":"a\nb"}`, 400)
	request(http.MethodPut, route, "alice-token", `{"alias":"  工作站  "}`, 204)
	request(http.MethodPut, route, "bob-token", `{"alias":"Lab"}`, 204)
	saved, err := loadDeviceAliases(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	a.aliases = saved
	if got := request(http.MethodGet, "/device-aliases", "alice-token", "", 200); got != "{\"node\":\"工作站\"}\n" {
		t.Fatalf("wrong saved alias: %s", got)
	}
	if got := request(http.MethodGet, "/device-aliases", "bob-token", "", 200); got != "{\"node\":\"Lab\"}\n" {
		t.Fatalf("alias was shared across accounts: %s", got)
	}
	if got := request(http.MethodGet, "/devices", "alice-token", "", 200); got != "[\"node\"]\n" {
		t.Fatalf("device ID changed: %s", got)
	}
	request(http.MethodPut, route, "alice-token", `{"alias":""}`, 204)
	if got := request(http.MethodGet, "/device-aliases", "alice-token", "", 200); got != "{}\n" {
		t.Fatalf("alias was not cleared: %s", got)
	}
	request(http.MethodDelete, "/devices/node", "bob-token", "", 204)
	if got := request(http.MethodGet, "/device-aliases", "bob-token", "", 200); got != "{}\n" {
		t.Fatalf("alias for a forgotten device is visible: %s", got)
	}
}

func TestAuthenticatedDeviceUUIDPreservesEnrollment(t *testing.T) {
	const first = "ea16d772-b872-4ffa-8190-697311041f3e"
	const next = "03dd382c-826d-4d14-9607-6a95d0b9e91b"
	now := time.Now()
	a := &api{
		devices:    map[string]string{"existing": "first-device", "second": "second-device"},
		developers: map[string]string{"alice": "developer-token"},
		sessions: map[string]session{
			"history": {DeviceID: "existing", DeveloperID: "alice", State: "ended", ReadyAt: &now},
		},
		aliases:   map[string]map[string]string{"alice": {"existing": "Workshop"}},
		stateFile: filepath.Join(t.TempDir(), "sessions.json"),
		sshHost:   "relay.example.com",
		now:       func() time.Time { return now },
	}
	h := a.routes()
	do := func(method, suffix, token, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, basePath+suffix, bytes.NewBufferString(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: got %d want %d: %s", suffix, w.Code, status, w.Body.String())
		}
		return w.Body.String()
	}
	const identityRoute = "/device-identity"
	do(http.MethodPut, identityRoute, "developer-token", `{"uuid":"`+first+`"}`, 401)
	do(http.MethodPut, identityRoute, "first-device", `{"uuid":"invalid"}`, 400)
	do(http.MethodPut, identityRoute, "first-device", `{"uuid":"`+first+`"}`, 204)
	do(http.MethodPut, identityRoute, "second-device", `{"uuid":"`+first+`"}`, 409)
	do(http.MethodPut, identityRoute, "first-device", `{"uuid":"`+next+`"}`, 204)
	uuids, err := loadDeviceUUIDs(a.stateFile)
	if err != nil {
		t.Fatal(err)
	}
	a.uuids = uuids
	do(http.MethodPost, "/start-ssh", "first-device", `{"duration_minutes":5}`, 201)
	if got := do(http.MethodGet, "/device-uuids", "developer-token", "", 200); got != "{\"existing\":\""+next+"\"}\n" {
		t.Fatal(got)
	}
	if got := do(http.MethodGet, "/device-aliases", "developer-token", "", 200); got != "{\"existing\":\"Workshop\"}\n" {
		t.Fatal(got)
	}
}

func TestDeveloperDeclinesAnUnclaimedCustomerRequest(t *testing.T) {
	now := time.Now()
	a := &api{
		devices:    map[string]string{"device": "device-token"},
		developers: map[string]string{"alice": "alice-token", "bob": "bob-token"},
		sessions: map[string]session{
			"waiting": {ID: "waiting", PairingCode: "012345", DeviceID: "device", Initiator: "customer", State: "pending", ExpiresAt: now.Add(time.Minute)},
			"claimed": {ID: "claimed", DeviceID: "device", DeveloperID: "alice", Initiator: "customer", State: "approved", ExpiresAt: now.Add(time.Minute)},
		},
		now:     func() time.Time { return now },
		sshHost: "relay.example.com",
	}
	h := a.routes()
	do := func(method, suffix, token, body string, status int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, basePath+suffix, bytes.NewBufferString(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: got %d want %d: %s", suffix, w.Code, status, w.Body.String())
		}
		return w.Body.Bytes()
	}
	do(http.MethodPost, "/waiting/decline-request", "device-token", "", 401)
	do(http.MethodPost, "/claimed/decline-request", "alice-token", "", 409)
	for range 2 {
		declined := do(http.MethodPost, "/waiting/decline-request", "alice-token", "", 200)
		if bytes.Contains(declined, []byte(`"pairing_code"`)) {
			t.Fatal("declining without a code must not reveal the customer's code")
		}
	}
	if bytes.Contains(do(http.MethodGet, "", "alice-token", "", 200), []byte(`"pairing_code"`)) {
		t.Fatal("developer history reveals the customer's code")
	}
	do(http.MethodPost, "/waiting/decline-request", "bob-token", "", 404)
	deviceSessions := do(http.MethodGet, "", "device-token", "", 200)
	if !bytes.Contains(deviceSessions, []byte(`"state":"denied"`)) || !bytes.Contains(deviceSessions, []byte(`"pairing_code":"012345"`)) {
		t.Fatal("the device did not receive the decline")
	}
	do(http.MethodPost, "/start-ssh", "device-token", `{"duration_minutes":5}`, 201)
}

func TestDeveloperLogoutRevokesOnlyCurrentSession(t *testing.T) {
	now := time.Now()
	token := strings.Repeat("a", 64)
	another := strings.Repeat("b", 64)
	a := &api{
		login: &developerLogin{sessions: map[string]loginSession{
			token:   {id: "alice", expires: now.Add(time.Hour)},
			another: {id: "alice", expires: now.Add(time.Hour)},
		}},
		now: func() time.Time { return now },
	}
	routes := a.routes()
	request := func(method, path, bearer string, status int) {
		t.Helper()
		r := httptest.NewRequest(method, basePath+path, nil)
		r.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s status %d, want %d", path, w.Code, status)
		}
	}
	request(http.MethodGet, "/preferences", token, 200)
	request(http.MethodPost, "/logout", token, 204)
	request(http.MethodGet, "/preferences", token, 401)
	request(http.MethodGet, "/preferences", another, 200)
}

func TestAliasWhileWaitingAndDeviceRecency(t *testing.T) {
	now := time.Now()
	older := now.Add(-time.Hour)
	newer := now.Add(-time.Minute)
	a := &api{
		developers: map[string]string{"alice": "alice-token", "bob": "bob-token"},
		devices:    map[string]string{"fresh": "fresh-token", "a": "a-token", "z": "z-token"},
		sessions: map[string]session{
			"fresh-session": {DeviceID: "fresh", Initiator: "customer", State: "pending", ExpiresAt: now.Add(time.Minute)},
			"a-history":     {DeviceID: "a", DeveloperID: "alice", State: "ended", ReadyAt: &older},
			"z-history":     {DeviceID: "z", DeveloperID: "alice", State: "ended", ReadyAt: &newer},
		},
		now: func() time.Time { return now },
	}
	h := a.routes()
	do := func(method, suffix, token, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, basePath+suffix, bytes.NewBufferString(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: got %d want %d: %s", suffix, w.Code, status, w.Body.String())
		}
		return w.Body.String()
	}
	do(http.MethodPut, "/devices/fresh/alias", "alice-token", `{"alias":"Workshop"}`, 204)
	if got := do(http.MethodGet, "/device-aliases", "alice-token", "", 200); got != "{\"fresh\":\"Workshop\"}\n" {
		t.Fatal(got)
	}
	if got := do(http.MethodGet, "/device-aliases", "bob-token", "", 200); got != "{}\n" {
		t.Fatal(got)
	}
	if got := do(http.MethodGet, "/devices", "alice-token", "", 200); got != "[\"z\",\"a\"]\n" {
		t.Fatal(got)
	}
	offer := session{ID: "offer", DeviceID: "fresh", DeveloperID: "alice", Initiator: "developer", State: "requested", ExpiresAt: now.Add(time.Minute)}
	a.sessions["offer"] = offer
	do(http.MethodPost, "/offer/received", "a-token", "", 404)
	do(http.MethodPost, "/offer/received", "fresh-token", "", 204)
	do(http.MethodPost, "/offer/received", "fresh-token", "", 204)
	if saved := a.sessions["offer"]; saved.State != "requested" || saved.ReceivedAt == nil || !saved.ReceivedAt.Equal(now) {
		t.Fatalf("incorrect offer receipt: %#v", saved)
	}
}

func TestDeveloperEndsOnlyOwnedSupport(t *testing.T) {
	now := time.Now().UTC()
	a := &api{
		now:        func() time.Time { return now },
		devices:    map[string]string{"node": "device-token"},
		developers: map[string]string{"alice": "alice-token", "bob": "bob-token"},
		sessions: map[string]session{
			"first":   {ID: "first", DeviceID: "node", DeveloperID: "alice", State: "reconnecting", ExpiresAt: now.Add(time.Hour), resumeToken: "resume"},
			"second":  {ID: "second", DeviceID: "node", DeveloperID: "bob", State: "approved", ExpiresAt: now.Add(time.Hour)},
			"waiting": {ID: "waiting", DeviceID: "node", State: "pending", ExpiresAt: now.Add(time.Hour)},
		},
	}
	routes := a.routes()
	end := func(bearer, id string, want int) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, basePath+"/"+id+"/end", nil)
		r.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("end %s: got %d, want %d", id, w.Code, want)
		}
	}
	end("alice-token", "waiting", 404)
	end("alice-token", "second", 404)
	end("alice-token", "first", 200)
	end("alice-token", "first", 200)
	if a.sessions["first"].State != "ended" || a.sessions["first"].resumeToken != "" ||
		a.sessions["second"].State != "approved" || a.sessions["waiting"].State != "pending" {
		t.Fatal("ending one session affected another or failed to revoke its resume credential")
	}
	end("device-token", "second", 200)
}
