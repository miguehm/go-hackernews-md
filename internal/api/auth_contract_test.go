package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
)

func validateAuthContract(t *testing.T, router routers.Router, handler http.Handler, method, path, body string, headers map[string]string, want int) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, contractBase+path, reader)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	route, pathParams, err := router.FindRoute(req)
	if err != nil {
		t.Fatalf("%s %s is not in the contract: %v", method, path, err)
	}
	input := &openapi3filter.RequestValidationInput{
		Request: req, PathParams: pathParams, Route: route,
		Options: &openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc},
	}
	if want < 400 {
		if err := openapi3filter.ValidateRequest(context.Background(), input); err != nil {
			t.Fatalf("request violates the contract: %v", err)
		}
		if body != "" {
			req.Body = io.NopCloser(strings.NewReader(body))
		}
	}
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != want {
		t.Fatalf("status = %d, want %d; body = %s", rr.Code, want, rr.Body)
	}
	if err := openapi3filter.ValidateResponse(context.Background(), &openapi3filter.ResponseValidationInput{
		RequestValidationInput: input,
		Status:                 rr.Code,
		Header:                 rr.Header(),
		Body:                   io.NopCloser(bytes.NewReader(rr.Body.Bytes())),
		Options:                &openapi3filter.Options{IncludeResponseStatus: true},
	}); err != nil {
		t.Fatalf("response violates the contract: %v\nbody: %s", err, rr.Body)
	}
	return rr
}

func TestAuthResponsesMatchOpenAPIContract(t *testing.T) {
	router := loadContract(t)
	service := newAuthTestService(t)
	hn, todos, shoppingStore := contractFixtures(t)
	handler := NewRouter(RouterDeps{
		HN: hn, Todos: todos, Shopping: shoppingStore, Auth: service,
		Logger: slog.New(slog.NewJSONHandler(io.Discard, nil)),
	})
	jsonHeaders := map[string]string{"Content-Type": "application/json"}

	validateAuthContract(t, router, handler, http.MethodGet, "/auth/config", "", nil, http.StatusOK)

	login := validateAuthContract(t, router, handler, http.MethodPost, "/auth/login",
		`{"username":"migue","password":"correct horse battery staple","client":"web"}`, jsonHeaders, http.StatusOK)
	var tokens struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(login.Body.Bytes(), &tokens); err != nil {
		t.Fatal(err)
	}
	bearer := map[string]string{"Authorization": "Bearer " + tokens.AccessToken}

	validateAuthContract(t, router, handler, http.MethodGet, "/auth/me", "", bearer, http.StatusOK)
	validateAuthContract(t, router, handler, http.MethodGet, "/auth/devices", "", bearer, http.StatusOK)

	created := validateAuthContract(t, router, handler, http.MethodPost, "/auth/devices",
		`{"name":"kindle-casa","client":"kindle"}`, map[string]string{
			"Authorization": "Bearer " + tokens.AccessToken, "Content-Type": "application/json",
		}, http.StatusCreated)
	var device struct {
		ID string `json:"device_id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &device); err != nil {
		t.Fatal(err)
	}
	validateAuthContract(t, router, handler, http.MethodDelete, "/auth/devices/"+device.ID, "", bearer, http.StatusNoContent)

	refreshed := validateAuthContract(t, router, handler, http.MethodPost, "/auth/refresh",
		`{"refresh_token":"`+tokens.RefreshToken+`"}`, jsonHeaders, http.StatusOK)
	var rotated struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(refreshed.Body.Bytes(), &rotated); err != nil {
		t.Fatal(err)
	}
	validateAuthContract(t, router, handler, http.MethodPost, "/auth/logout",
		`{"refresh_token":"`+rotated.RefreshToken+`"}`, jsonHeaders, http.StatusNoContent)

	second := validateAuthContract(t, router, handler, http.MethodPost, "/auth/login",
		`{"username":"migue","password":"correct horse battery staple","client":"web"}`, jsonHeaders, http.StatusOK)
	var secondTokens struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(second.Body.Bytes(), &secondTokens); err != nil {
		t.Fatal(err)
	}
	validateAuthContract(t, router, handler, http.MethodPost, "/auth/logout-all", "",
		map[string]string{"Authorization": "Bearer " + secondTokens.AccessToken}, http.StatusNoContent)

	validateAuthContract(t, router, handler, http.MethodPost, "/auth/login",
		`{"username":"migue","password":"wrong password"}`, jsonHeaders, http.StatusUnauthorized)
	validateAuthContract(t, router, handler, http.MethodPost, "/auth/login",
		`{"username":"migue"}`, jsonHeaders, http.StatusBadRequest)
	validateAuthContract(t, router, handler, http.MethodPost, "/auth/login",
		`{"username":"migue","password":"`+strings.Repeat("x", 5000)+`"}`, jsonHeaders, http.StatusRequestEntityTooLarge)

	limited := NewRouter(RouterDeps{
		HN: hn, Todos: todos, Shopping: shoppingStore, Auth: newAuthTestService(t),
		Logger: slog.New(slog.NewJSONHandler(io.Discard, nil)),
	})
	for i := 0; i < 6; i++ {
		last := validateAuthContract(t, router, limited, http.MethodPost, "/auth/login",
			`{"username":"migue","password":"wrong password"}`, jsonHeaders, statusForAttempt(i))
		if i == 5 {
			if last.Header().Get("Retry-After") == "" {
				t.Fatal("429 response has no Retry-After")
			}
		}
	}
}

func statusForAttempt(i int) int {
	if i < 5 {
		return http.StatusUnauthorized
	}
	return http.StatusTooManyRequests
}
