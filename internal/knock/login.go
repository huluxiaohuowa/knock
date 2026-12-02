package knock

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type loginSession struct {
	id      string
	expires time.Time
}

type developerLogin struct {
	mu        sync.Mutex
	passwords map[string]string
	sessions  map[string]loginSession
}

const developerCookie = "__Secure-knock_session"

func developerSessionToken(r *http.Request) string {
	if authorization := r.Header.Get("Authorization"); authorization != "" {
		token, ok := strings.CutPrefix(authorization, "Bearer ")
		if ok {
			return token
		}
		return ""
	}
	if r.Method != http.MethodGet && r.Header.Get("Sec-Fetch-Site") != "same-origin" {
		return ""
	}
	if cookie, err := r.Cookie(developerCookie); err == nil {
		return cookie.Value
	}
	return ""
}

func setDeveloperCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: developerCookie, Value: value, Path: basePath,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: maxAge})
}

func loadDeveloperPasswords(path, adminPassword string) (*developerLogin, error) {
	if path == "" && adminPassword == "" {
		return nil, nil
	}
	values := make(map[string]string)
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, errors.New("cannot read the Knock developer password file")
		}
		if json.Unmarshal(raw, &values) != nil || len(values) == 0 {
			return nil, errors.New("invalid Knock developer password file")
		}
	}
	if adminPassword != "" {
		hash, err := bcrypt.GenerateFromPassword([]byte(adminPassword), bcrypt.DefaultCost)
		if err != nil {
			return nil, errors.New("invalid KNOCK_ADMIN_PASSWORD")
		}
		values["admin"] = string(hash)
	}
	for id, hash := range values {
		cost, err := bcrypt.Cost([]byte(hash))
		if !identityID.MatchString(id) || err != nil || cost < 10 || cost > 14 {
			return nil, errors.New("invalid Knock developer account or bcrypt hash")
		}
	}
	return &developerLogin{passwords: values, sessions: make(map[string]loginSession)}, nil
}

func (a *api) developer(r *http.Request) string {
	if id := identity(r, a.developers); id != "" {
		return id
	}
	if a.login == nil {
		return ""
	}
	token := developerSessionToken(r)
	if len(token) != 64 {
		return ""
	}
	a.login.mu.Lock()
	defer a.login.mu.Unlock()
	session := a.login.sessions[token]
	if !a.now().Before(session.expires) {
		delete(a.login.sessions, token)
		return ""
	}
	return session.id
}

func (a *api) loginDeveloper(w http.ResponseWriter, r *http.Request) {
	if a.login == nil {
		failure(w, http.StatusNotFound, "login_unavailable")
		return
	}
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !parseBody(w, r, &input) {
		return
	}
	hash, found := a.login.passwords[input.Username]
	if !found || bcrypt.CompareHashAndPassword([]byte(hash), []byte(input.Password)) != nil {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	a.login.mu.Lock()
	defer a.login.mu.Unlock()
	now := a.now()
	for token, session := range a.login.sessions {
		if !now.Before(session.expires) {
			delete(a.login.sessions, token)
		}
	}
	if len(a.login.sessions) >= 256 {
		failure(w, http.StatusServiceUnavailable, "login_capacity")
		return
	}
	var secret [32]byte
	rand.Read(secret[:])
	token := hex.EncodeToString(secret[:])
	a.login.sessions[token] = loginSession{id: input.Username, expires: now.Add(8 * time.Hour)}
	if r.TLS != nil && r.Header.Get("Sec-Fetch-Site") == "same-origin" {
		setDeveloperCookie(w, token, 8*60*60)
	}
	writeJSON(w, http.StatusOK, map[string]string{"access_token": token, "developer_id": input.Username})
}

func (a *api) developerLoginStatus(w http.ResponseWriter, r *http.Request) {
	if a.developer(r) == "" {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) logoutDeveloper(w http.ResponseWriter, r *http.Request) {
	if a.developer(r) == "" {
		failure(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !emptyBody(w, r) {
		return
	}
	if a.login != nil {
		token := developerSessionToken(r)
		a.login.mu.Lock()
		delete(a.login.sessions, token)
		a.login.mu.Unlock()
	}
	if r.TLS != nil && r.Header.Get("Sec-Fetch-Site") == "same-origin" {
		setDeveloperCookie(w, "", -1)
	}
	w.WriteHeader(http.StatusNoContent)
}
