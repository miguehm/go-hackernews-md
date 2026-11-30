package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hnmd/internal/auth"
)

func newAuthTestService(t *testing.T) *auth.Service {
	t.Helper()
	hasher, err := auth.NewPasswordHasher(4)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := hasher.Hash("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	secret := bytes.Repeat([]byte("a"), 32)
	service, err := auth.NewService(auth.ServiceConfig{
		Username:               "migue",
		PasswordHash:           hash,
		Issuer:                 "hnmd",
		Audience:               "hnmd",
		Secrets:                [][]byte{secret},
		AccessTTL:              time.Hour,
		RefreshTTL:             30 * 24 * time.Hour,
		WebRefreshTTL:          7 * 24 * time.Hour,
		DeviceTTL:              90 * 24 * time.Hour,
		Grace:                  time.Minute,
		File:                   filepath.Join(t.TempDir(), "auth.json"),
		MaxSessions:            5,
		MaxConcurrentPasswords: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func newAuthRouter(t *testing.T, service *auth.Service, keys []string) http.Handler {
	t.Helper()
	hn, todos, shoppingStore := contractFixtures(t)
	return NewRouter(RouterDeps{
		HN: hn, Todos: todos, Shopping: shoppingStore,
		APIKeys: keys, Auth: service,
		Logger: slog.New(slog.NewJSONHandler(io.Discard, nil)),
	})
}

func doAuthRequest(t *testing.T, handler http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "http://hnmd.test"+path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	return rr
}

type loginTestResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	ExpiresIn        int    `json:"expires_in"`
	RefreshExpiresIn int    `json:"refresh_expires_in"`
	DeviceToken      bool   `json:"device_token"`
	DeviceID         string `json:"device_id"`
}

func loginForTest(t *testing.T, handler http.Handler, body string) loginTestResponse {
	t.Helper()
	rr := doAuthRequest(t, handler, http.MethodPost, "/v1/auth/login", body, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", rr.Code, rr.Body)
	}
	var out loginTestResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.AccessToken == "" {
		t.Fatalf("login response has no access token: %s", rr.Body)
	}
	return out
}

func TestAuthConfigIsPublic(t *testing.T) {
	handler := newAuthRouter(t, newAuthTestService(t), []string{"legacy"})
	rr := doAuthRequest(t, handler, http.MethodGet, "/v1/auth/config", "", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body)
	}
	if rr.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", rr.Header().Get("Cache-Control"))
	}
	var cfg struct {
		AuthEnabled  bool     `json:"auth_enabled"`
		Methods      []string `json:"methods"`
		DeviceTokens bool     `json:"device_tokens"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	if !cfg.AuthEnabled || !cfg.DeviceTokens || len(cfg.Methods) != 2 {
		t.Fatalf("config = %+v", cfg)
	}
}

func TestAuthLoginAndMe(t *testing.T) {
	handler := newAuthRouter(t, newAuthTestService(t), nil)
	login := loginForTest(t, handler, `{"username":"migue","password":"correct horse battery staple","client":"web"}`)
	if login.RefreshToken == "" || login.ExpiresIn != 3600 || login.RefreshExpiresIn != 604800 {
		t.Fatalf("login = %+v", login)
	}
	rr := doAuthRequest(t, handler, http.MethodGet, "/v1/auth/me", "", login.AccessToken)
	if rr.Code != http.StatusOK {
		t.Fatalf("me status = %d, body = %s", rr.Code, rr.Body)
	}
	var me struct {
		Username string `json:"username"`
		TokenUse string `json:"token_use"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	if me.Username != "migue" || me.TokenUse != "access" {
		t.Fatalf("me = %+v", me)
	}
}

func TestAuthLoginRejectsInvalidCredentials(t *testing.T) {
	handler := newAuthRouter(t, newAuthTestService(t), nil)
	rr := doAuthRequest(t, handler, http.MethodPost, "/v1/auth/login", `{"username":"migue","password":"wrong password"}`, "")
	if rr.Code != http.StatusUnauthorized || !strings.Contains(rr.Body.String(), "invalid_credentials") {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body)
	}
	if rr.Header().Get("WWW-Authenticate") == "" {
		t.Fatal("missing WWW-Authenticate")
	}
}

func TestAuthDeviceTokenAndRevocation(t *testing.T) {
	handler := newAuthRouter(t, newAuthTestService(t), nil)
	login := loginForTest(t, handler, `{"username":"migue","password":"correct horse battery staple","client":"web"}`)

	rr := doAuthRequest(t, handler, http.MethodPost, "/v1/auth/devices", `{"name":"kindle-casa","client":"kindle"}`, login.AccessToken)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create device status = %d, body = %s", rr.Code, rr.Body)
	}
	var device loginTestResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &device); err != nil {
		t.Fatal(err)
	}
	if device.AccessToken == "" || device.DeviceID == "" {
		t.Fatalf("device = %+v", device)
	}
	rr = doAuthRequest(t, handler, http.MethodGet, "/v1/auth/devices", "", login.AccessToken)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "kindle-casa") {
		t.Fatalf("list devices status = %d, body = %s", rr.Code, rr.Body)
	}
	rr = doAuthRequest(t, handler, http.MethodDelete, "/v1/auth/devices/"+device.DeviceID, "", login.AccessToken)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("revoke status = %d, body = %s", rr.Code, rr.Body)
	}
	rr = doAuthRequest(t, handler, http.MethodGet, "/v1/auth/me", "", device.AccessToken)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("revoked device status = %d, body = %s", rr.Code, rr.Body)
	}
}

func TestAuthRefreshAndLogout(t *testing.T) {
	handler := newAuthRouter(t, newAuthTestService(t), nil)
	login := loginForTest(t, handler, `{"username":"migue","password":"correct horse battery staple","client":"android"}`)
	rr := doAuthRequest(t, handler, http.MethodPost, "/v1/auth/refresh", `{"refresh_token":"`+login.RefreshToken+`"}`, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("refresh status = %d, body = %s", rr.Code, rr.Body)
	}
	var rotated loginTestResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &rotated); err != nil {
		t.Fatal(err)
	}
	if rotated.RefreshToken == "" || rotated.RefreshToken == login.RefreshToken {
		t.Fatal("refresh token was not rotated")
	}
	rr = doAuthRequest(t, handler, http.MethodPost, "/v1/auth/logout", `{"refresh_token":"`+rotated.RefreshToken+`"}`, "")
	if rr.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, body = %s", rr.Code, rr.Body)
	}
	rr = doAuthRequest(t, handler, http.MethodGet, "/v1/auth/me", "", rotated.AccessToken)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("access after logout status = %d, body = %s", rr.Code, rr.Body)
	}
}

func TestAuthAPIKeyFallbackAndJWTPriority(t *testing.T) {
	handler := newAuthRouter(t, newAuthTestService(t), []string{"legacy"})
	rr := doAuthRequest(t, handler, http.MethodGet, "/v1/status", "", "legacy")
	if rr.Code != http.StatusOK {
		t.Fatalf("api key status = %d, body = %s", rr.Code, rr.Body)
	}
	rr = doAuthRequest(t, handler, http.MethodGet, "/v1/auth/me", "", "legacy")
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("api key on /auth/me status = %d, body = %s", rr.Code, rr.Body)
	}
}

func TestAuthInvalidToken(t *testing.T) {
	handler := newAuthRouter(t, newAuthTestService(t), nil)
	rr := doAuthRequest(t, handler, http.MethodGet, "/v1/status", "", "not-a-jwt")
	if rr.Code != http.StatusUnauthorized || !strings.Contains(rr.Body.String(), "invalid_token") {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body)
	}
}

func TestAuthLoginRateLimit(t *testing.T) {
	handler := newAuthRouter(t, newAuthTestService(t), nil)
	var last *httptest.ResponseRecorder
	for i := 0; i < 6; i++ {
		last = doAuthRequest(t, handler, http.MethodPost, "/v1/auth/login", `{"username":"migue","password":"wrong password"}`, "")
	}
	if last.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429; body = %s", last.Code, last.Body)
	}
	if last.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
}

func TestAuthConfigWithoutService(t *testing.T) {
	handler := newAuthRouter(t, nil, []string{"legacy"})
	rr := doAuthRequest(t, handler, http.MethodGet, "/v1/auth/config", "", "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "api_key") {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body)
	}
	rr = doAuthRequest(t, handler, http.MethodPost, "/v1/auth/login", `{"username":"x","password":"y"}`, "")
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "auth_disabled") {
		t.Fatalf("login status = %d, body = %s", rr.Code, rr.Body)
	}
}
