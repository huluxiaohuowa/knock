package knock

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDeviceEnrollment(t *testing.T) {
	const uuid = "ea16d772-b872-4ffa-8190-697311041f3e"
	const other = "03dd382c-826d-4d14-9607-6a95d0b9e91b"
	issuer, device, replacement := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	a := &api{
		devices:    map[string]string{"legacy": "legacy-token"},
		developers: map[string]string{"alice": "developer-token"},
		sessions:   make(map[string]session),
		uuids:      map[string]string{"legacy": other},
		stateFile:  filepath.Join(t.TempDir(), "sessions.json"),
		sshHost:    "relay.example.com",
		now:        time.Now,
	}
	load := func(credential string) *deviceEnrollment {
		t.Helper()
		e, err := loadDeviceEnrollment(a.stateFile, credential, a.operatorToken, a.devices, a.developers, a.uuids)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	a.enrollment = load(issuer)
	call := func(method, path, token, body string, status int) string {
		t.Helper()
		request := httptest.NewRequest(method, basePath+path, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		a.routes().ServeHTTP(response, request)
		if response.Code != status {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, response.Code, status, response.Body.String())
		}
		return response.Body.String()
	}
	enroll := func(token, id, deviceToken string, status int) {
		t.Helper()
		call(http.MethodPut, "/device-enrollment", token,
			fmt.Sprintf(`{"uuid":%q,"device_token":%q}`, id, deviceToken), status)
	}
	enroll("developer-token", uuid, device, http.StatusUnauthorized)
	enroll(issuer, uuid, "weak", http.StatusBadRequest)
	enroll(issuer, other, device, http.StatusConflict)
	enroll(issuer, uuid, device, http.StatusNoContent)
	enroll(issuer, uuid, device, http.StatusNoContent)
	enroll(issuer, uuid, replacement, http.StatusConflict)
	enroll(device, uuid, replacement, http.StatusUnauthorized)
	call(http.MethodPut, "/device-identity", device, fmt.Sprintf(`{"uuid":%q}`, uuid), http.StatusNoContent)
	call(http.MethodPut, "/device-identity", "legacy-token", fmt.Sprintf(`{"uuid":%q}`, uuid), http.StatusConflict)
	call(http.MethodPost, "/start-ssh", device, `{"duration_minutes":5}`, http.StatusCreated)
	if result := call(http.MethodGet, "/device-uuids", "developer-token", "", http.StatusOK); !strings.Contains(result, uuid) {
		t.Fatalf("developer could not see enrolled device UUID: %s", result)
	}
	data, err := os.ReadFile(a.stateFile + enrollmentSuffix)
	if err != nil || strings.Contains(string(data), device) || !strings.Contains(string(data), tokenDigest(device)) {
		t.Fatal("enrollment registry did not persist the token digest")
	}
	a.enrollment = load("")
	call(http.MethodGet, "", device, "", http.StatusOK)
	enroll(issuer, uuid, device, http.StatusNotFound)
}

func TestEnrollmentPersistenceFailureDoesNotAuthorizeDevice(t *testing.T) {
	issuer, device := strings.Repeat("d", 64), strings.Repeat("e", 64)
	const uuid = "ea16d772-b872-4ffa-8190-697311041f3e"
	stateFile := filepath.Join(t.TempDir(), "missing", "sessions.json")
	e, err := loadDeviceEnrollment(stateFile, issuer, "", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := &api{enrollment: e, now: time.Now}
	r := httptest.NewRequest(http.MethodPut, basePath+"/device-enrollment",
		strings.NewReader(fmt.Sprintf(`{"uuid":%q,"device_token":%q}`, uuid, device)))
	r.Header.Set("Authorization", "Bearer "+issuer)
	w := httptest.NewRecorder()
	a.routes().ServeHTTP(w, r)
	if w.Code != http.StatusInternalServerError || a.hasDevice(uuid) {
		t.Fatal("failed enrollment must not admit a device")
	}
}

func TestProvisioningGrantEnrollsOnlyOneDevice(t *testing.T) {
	issuer, device := strings.Repeat("d", 64), strings.Repeat("e", 64)
	const uuid = "ea16d772-b872-4ffa-8190-697311041f3e"
	const other = "03dd382c-826d-4d14-9607-6a95d0b9e91b"
	stateFile := filepath.Join(t.TempDir(), "sessions.json")
	now := time.Now().UTC()
	load := func() *deviceEnrollment {
		t.Helper()
		e, err := loadDeviceEnrollment(stateFile, issuer, "", nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	a := &api{enrollment: load(), now: func() time.Time { return now }}
	call := func(method, path, token, body string, expected int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, basePath+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		a.routes().ServeHTTP(w, r)
		if w.Code != expected {
			t.Fatalf("%s %s: got %d, want %d", method, path, w.Code, expected)
		}
		return w.Body.Bytes()
	}
	const mint = "/device-enrollment-grants"
	const enroll = "/device-enrollment"
	call(http.MethodPost, mint, device, "", http.StatusUnauthorized)
	var issued struct {
		Grant string `json:"grant"`
	}
	if err := json.Unmarshal(call(http.MethodPost, mint, issuer, "", http.StatusCreated), &issued); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"uuid":%q,"device_token":%q}`, uuid, device)
	call(http.MethodPut, enroll, issued.Grant, body, http.StatusNoContent)
	a.enrollment = load()
	call(http.MethodPut, enroll, issued.Grant, body, http.StatusNoContent)
	call(http.MethodPut, enroll, issued.Grant, fmt.Sprintf(`{"uuid":%q,"device_token":%q}`, other, strings.Repeat("f", 64)), http.StatusConflict)
	call(http.MethodPost, mint, issued.Grant, "", http.StatusUnauthorized)
	now = now.Add(enrollmentGrantTTL)
	call(http.MethodPut, enroll, issued.Grant, body, http.StatusUnauthorized)
}
