package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"hnmd/internal/auth"
)

const authBodyMaxBytes = 4 * 1024

// AuthHandler serves the /v1/auth* endpoints.
type AuthHandler struct {
	service       *auth.Service
	apiKeyEnabled bool
	trusted       []netip.Prefix
	loginIP       *auth.Limiter
	loginUser     *auth.Limiter
	refreshIP     *auth.Limiter
}

// NewAuthHandler creates the handler. service is nil when only legacy API keys
// are configured; /auth/config still reports the effective mode.
func NewAuthHandler(service *auth.Service, apiKeyEnabled bool, trusted []netip.Prefix) *AuthHandler {
	return &AuthHandler{
		service:       service,
		apiKeyEnabled: apiKeyEnabled,
		trusted:       trusted,
		loginIP:       auth.NewLimiter(5, 5),
		loginUser:     auth.NewLimiter(5, 5),
		refreshIP:     auth.NewLimiter(30, 30),
	}
}

type authUserResponse struct {
	Username string `json:"username"`
}

type loginResponse struct {
	AccessToken      string            `json:"access_token"`
	TokenType        string            `json:"token_type"`
	ExpiresIn        int               `json:"expires_in"`
	RefreshToken     string            `json:"refresh_token,omitempty"`
	RefreshExpiresIn int               `json:"refresh_expires_in,omitempty"`
	DeviceToken      bool              `json:"device_token,omitempty"`
	DeviceID         string            `json:"device_id,omitempty"`
	User             *authUserResponse `json:"user,omitempty"`
}

type authConfigResponse struct {
	AuthEnabled          bool     `json:"auth_enabled"`
	Methods              []string `json:"methods"`
	DeviceTokens         bool     `json:"device_tokens"`
	AccessTTLSeconds     int      `json:"access_ttl_seconds,omitempty"`
	RefreshTTLSeconds    int      `json:"refresh_ttl_seconds,omitempty"`
	WebRefreshTTLSeconds int      `json:"web_refresh_ttl_seconds,omitempty"`
	DeviceTTLSeconds     int      `json:"device_ttl_seconds,omitempty"`
}

type meResponse struct {
	Username  string    `json:"username"`
	TokenUse  string    `json:"token_use"`
	SessionID string    `json:"session_id"`
	ExpiresAt time.Time `json:"expires_at"`
}

type deviceSessionResponse struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Kind       string     `json:"kind"`
	Client     string     `json:"client,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt  time.Time  `json:"expires_at"`
	Current    bool       `json:"current"`
}

type deviceListResponse struct {
	Devices []deviceSessionResponse `json:"devices"`
}

type deviceTokenResponse struct {
	DeviceID    string    `json:"device_id"`
	AccessToken string    `json:"access_token"`
	TokenType   string    `json:"token_type"`
	ExpiresIn   int       `json:"expires_in"`
	CreatedAt   time.Time `json:"created_at"`
}

// Config is public and lets clients discover the auth mode before login.
func (h *AuthHandler) Config(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAuthMethodNotAllowed(w, http.MethodGet)
		return
	}
	info := auth.ConfigInfo{
		AuthEnabled:  h.apiKeyEnabled,
		Methods:      []string{},
		DeviceTokens: false,
	}
	if h.service != nil {
		info = h.service.Config()
	}
	if h.apiKeyEnabled {
		info.Methods = append(info.Methods, "api_key")
	}
	if info.Methods == nil {
		info.Methods = []string{}
	}
	writeAuthJSON(w, http.StatusOK, authConfigResponse{
		AuthEnabled:          info.AuthEnabled,
		Methods:              info.Methods,
		DeviceTokens:         info.DeviceTokens,
		AccessTTLSeconds:     info.AccessTTLSeconds,
		RefreshTTLSeconds:    info.RefreshTTLSeconds,
		WebRefreshTTLSeconds: info.WebRefreshTTLSeconds,
		DeviceTTLSeconds:     info.DeviceTTLSeconds,
	})
}

// Login verifies username/password and emits access, refresh or device tokens.
func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAuthMethodNotAllowed(w, http.MethodPost)
		return
	}
	if h.service == nil {
		writeAuthError(w, http.StatusBadRequest, "auth_disabled", "Authentication is disabled")
		return
	}
	var req struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		Client     string `json:"client"`
		Device     bool   `json:"device"`
		DeviceName string `json:"device_name"`
	}
	if !decodeAuthJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Username) == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "username and password are required", "password", nil)
		return
	}
	if ok, retry := h.loginIP.Allow("ip:" + h.clientIP(r)); !ok {
		writeRateLimited(w, retry)
		return
	}
	if ok, retry := h.loginUser.Allow("user:" + usernameKey(req.Username)); !ok {
		writeRateLimited(w, retry)
		return
	}

	client := req.Client
	if req.Device && strings.TrimSpace(client) == "" {
		client = "kindle"
	}
	result, err := h.service.Login(req.Username, req.Password, client, req.Device, req.DeviceName)
	if err != nil {
		writeAuthServiceError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusOK, loginResultResponse(result))
}

// Refresh rotates a refresh token.
func (h *AuthHandler) Refresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAuthMethodNotAllowed(w, http.MethodPost)
		return
	}
	if h.service == nil {
		writeAuthError(w, http.StatusBadRequest, "auth_disabled", "Authentication is disabled")
		return
	}
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	if !decodeAuthJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.RefreshToken) == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "refresh_token is required", "refresh_token", nil)
		return
	}
	if ok, retry := h.refreshIP.Allow("ip:" + h.clientIP(r)); !ok {
		writeRateLimited(w, retry)
		return
	}
	result, err := h.service.Refresh(req.RefreshToken)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidToken) || errors.Is(err, auth.ErrExpiredToken) {
			writeAuthError(w, http.StatusUnauthorized, "invalid_token", "Invalid or expired refresh token")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to refresh session", "", nil)
		return
	}
	writeAuthJSON(w, http.StatusOK, loginResultResponse(result))
}

// Logout revokes the session associated with a refresh token.
func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAuthMethodNotAllowed(w, http.MethodPost)
		return
	}
	if h.service == nil {
		writeAuthNoContent(w)
		return
	}
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	if !decodeAuthJSON(w, r, &req) {
		return
	}
	if err := h.service.Logout(req.RefreshToken); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to revoke session", "", nil)
		return
	}
	writeAuthNoContent(w)
}

// LogoutAll revokes every session and bumps the token version.
func (h *AuthHandler) LogoutAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAuthMethodNotAllowed(w, http.MethodPost)
		return
	}
	if _, ok := requirePrincipal(w, r); !ok {
		return
	}
	if h.service == nil {
		writeAuthError(w, http.StatusBadRequest, "auth_disabled", "Authentication is disabled")
		return
	}
	if err := h.service.LogoutAll(); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to revoke sessions", "", nil)
		return
	}
	writeAuthNoContent(w)
}

// Me returns the current JWT principal.
func (h *AuthHandler) Me(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAuthMethodNotAllowed(w, http.MethodGet)
		return
	}
	principal, ok := requirePrincipal(w, r)
	if !ok {
		return
	}
	writeAuthJSON(w, http.StatusOK, meResponse{
		Username:  principal.Username,
		TokenUse:  principal.TokenUse,
		SessionID: principal.SessionID,
		ExpiresAt: principal.ExpiresAt,
	})
}

// Devices lists or creates device sessions.
func (h *AuthHandler) Devices(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.listDevices(w, r)
	case http.MethodPost:
		h.createDevice(w, r)
	default:
		writeAuthMethodNotAllowed(w, http.MethodGet+", "+http.MethodPost)
	}
}

func (h *AuthHandler) listDevices(w http.ResponseWriter, r *http.Request) {
	principal, ok := requirePrincipal(w, r)
	if !ok {
		return
	}
	if h.service == nil {
		writeAuthError(w, http.StatusBadRequest, "auth_disabled", "Authentication is disabled")
		return
	}
	sessions := h.service.ListSessions(principal.SessionID)
	resp := deviceListResponse{Devices: make([]deviceSessionResponse, 0, len(sessions))}
	for _, session := range sessions {
		resp.Devices = append(resp.Devices, deviceSessionResponse{
			ID:         session.ID,
			Name:       session.Name,
			Kind:       string(session.Kind),
			Client:     session.Client,
			CreatedAt:  session.CreatedAt,
			LastUsedAt: session.LastUsedAt,
			ExpiresAt:  session.ExpiresAt,
			Current:    session.Current,
		})
	}
	writeAuthJSON(w, http.StatusOK, resp)
}

func (h *AuthHandler) createDevice(w http.ResponseWriter, r *http.Request) {
	if _, ok := requirePrincipal(w, r); !ok {
		return
	}
	if h.service == nil {
		writeAuthError(w, http.StatusBadRequest, "auth_disabled", "Authentication is disabled")
		return
	}
	var req struct {
		Name             string `json:"name"`
		Client           string `json:"client"`
		ExpiresInSeconds int    `json:"expires_in_seconds"`
	}
	if !decodeAuthJSON(w, r, &req) {
		return
	}
	client := strings.TrimSpace(req.Client)
	if client == "" {
		client = "kindle"
	}
	ttl := time.Duration(req.ExpiresInSeconds) * time.Second
	result, err := h.service.CreateDevice(req.Name, client, ttl)
	if err != nil {
		writeAuthServiceError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusCreated, deviceTokenResponse{
		DeviceID:    result.DeviceID,
		AccessToken: result.AccessToken,
		TokenType:   result.TokenType,
		ExpiresIn:   result.ExpiresIn,
		CreatedAt:   result.CreatedAt,
	})
}

// Device revokes one device or session by id.
func (h *AuthHandler) Device(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeAuthMethodNotAllowed(w, http.MethodDelete)
		return
	}
	if _, ok := requirePrincipal(w, r); !ok {
		return
	}
	if h.service == nil {
		writeAuthError(w, http.StatusBadRequest, "auth_disabled", "Authentication is disabled")
		return
	}
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusNotFound, "not_found", "Device not found", "", nil)
		return
	}
	if err := h.service.RevokeSession(id); err != nil {
		if errors.Is(err, auth.ErrSessionNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "Device not found", "", nil)
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to revoke device", "", nil)
		return
	}
	writeAuthNoContent(w)
}

func (h *AuthHandler) clientIP(r *http.Request) string {
	return auth.ClientIP(r.RemoteAddr, r.Header.Get("X-Forwarded-For"), h.trusted)
}

func requirePrincipal(w http.ResponseWriter, r *http.Request) (*auth.Principal, bool) {
	principal, ok := PrincipalFrom(r.Context())
	if !ok {
		writeAuthError(w, http.StatusUnauthorized, "invalid_token", "JWT authentication required")
		return nil, false
	}
	return principal, true
}

func loginResultResponse(result *auth.LoginResult) loginResponse {
	resp := loginResponse{
		AccessToken:      result.AccessToken,
		TokenType:        result.TokenType,
		ExpiresIn:        result.ExpiresIn,
		RefreshToken:     result.RefreshToken,
		RefreshExpiresIn: result.RefreshExpiresIn,
		DeviceToken:      result.DeviceToken,
		DeviceID:         result.DeviceID,
	}
	if result.User != "" {
		resp.User = &authUserResponse{Username: result.User}
	}
	return resp
}

func writeAuthServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeAuthError(w, http.StatusUnauthorized, "invalid_credentials", "Invalid username or password")
	case errors.Is(err, auth.ErrDeviceNameRequired):
		writeError(w, http.StatusBadRequest, "invalid_request", "device_name is required", "device_name", nil)
	case errors.Is(err, auth.ErrInvalidDeviceName):
		writeError(w, http.StatusBadRequest, "invalid_request", "device_name is too long", "device_name", nil)
	case errors.Is(err, auth.ErrTooManySessions):
		writeRateLimited(w, time.Minute)
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "authentication failed", "", nil)
	}
}

func decodeAuthJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, authBodyMaxBytes)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "Request body exceeds 4 KiB", "", nil)
			return false
		}
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", "", nil)
		return false
	}
	return true
}

func writeAuthJSON(w http.ResponseWriter, status int, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to encode response", "", nil)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func writeAuthNoContent(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func writeRateLimited(w http.ResponseWriter, retry time.Duration) {
	seconds := int(math.Ceil(retry.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many authentication attempts, try again later", "", &seconds)
}

func writeAuthMethodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed", "", nil)
}

func usernameKey(username string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(username))))
	return hex.EncodeToString(sum[:])
}
