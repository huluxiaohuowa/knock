package knock

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSelfEnrollment(t *testing.T) {
	a := &api{stateFile: filepath.Join(t.TempDir(), "sessions.json"), now: time.Now}
	load := func() {
		t.Helper()
		var err error
		a.enrollment, err = loadDeviceEnrollmentWithMode(a.stateFile, "", "", nil, nil, nil, true)
		if err != nil {
			t.Fatal(err)
		}
	}
	load()
	call := func(token, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPut, basePath+"/device-self-enrollment", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		a.routes().ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("status %d, want %d: %s", w.Code, want, w.Body.String())
		}
		var response struct{ UUID string }
		_ = json.Unmarshal(w.Body.Bytes(), &response)
		return response.UUID
	}
	device, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	call(device, "", http.StatusNotFound)
	a.selfEnrollment = true
	id := call(device, "", http.StatusCreated)
	if !deviceUUID.MatchString(id) {
		t.Fatal("missing valid device UUID")
	}
	call(other, `{"uuid":"`+id+`"}`, http.StatusBadRequest)
	if call(other, "", http.StatusCreated) == id {
		t.Fatal("two device credentials share the same UUID")
	}
	load()
	if call(device, "", http.StatusOK) != id {
		t.Fatal("the registered device identity changed on restart")
	}
}
