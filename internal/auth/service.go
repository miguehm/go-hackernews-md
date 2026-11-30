package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	defaultAccessTTL  = time.Hour
	defaultRefreshTTL = 30 * 24 * time.Hour
	defaultWebTTL     = 7 * 24 * time.Hour
	defaultDeviceTTL  = 90 * 24 * time.Hour
	defaultGrace      = time.Minute
	minDeviceTTL      = time.Hour
	maxDeviceTTL      = 365 * 24 * time.Hour
)

// ServiceConfig configures the single-user auth service.
type ServiceConfig struct {
	Username     string
	PasswordHash string
	Issuer       string
	Audience     string
	Secrets      [][]byte

	AccessTTL     time.Duration
	RefreshTTL    time.Duration
	WebRefreshTTL time.Duration
	DeviceTTL     time.Duration
	Grace         time.Duration

	File        string
	MaxSessions int
	// MaxConcurrentPasswords bounds simultaneous bcrypt work. <= 0 uses 4.
	MaxConcurrentPasswords int
	Now                    func() time.Time
	Rand                   io.Reader
}

// Service combines password verification, token issue/validation and session
// persistence.
type Service struct {
	username      string
	passwordHash  string
	hasher        *PasswordHasher
	tokens        *TokenManager
	sessions      *SessionStore
	now           func() time.Time
	rand          io.Reader
	passwordSlots chan struct{}
	refreshMu     sync.Mutex

	accessTTL     time.Duration
	refreshTTL    time.Duration
	webRefreshTTL time.Duration
	deviceTTL     time.Duration
	grace         time.Duration
}

// LoginResult is the payload for a successful login or refresh.
type LoginResult struct {
	AccessToken      string
	TokenType        string
	ExpiresIn        int
	RefreshToken     string
	RefreshExpiresIn int
	DeviceToken      bool
	DeviceID         string
	User             string
}

// DeviceResult is the payload when an authenticated user creates a device
// token.
type DeviceResult struct {
	DeviceID    string
	AccessToken string
	TokenType   string
	ExpiresIn   int
	CreatedAt   time.Time
}

// Principal is the authenticated identity extracted from a JWT.
type Principal struct {
	Username  string
	SessionID string
	TokenUse  string
	ExpiresAt time.Time
}

// SessionInfo is a safe view of a session for the devices endpoint.
type SessionInfo struct {
	ID         string
	Name       string
	Kind       SessionKind
	Client     string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	ExpiresAt  time.Time
	Current    bool
}

// ConfigInfo is the public auth configuration.
type ConfigInfo struct {
	AuthEnabled          bool
	Methods              []string
	DeviceTokens         bool
	AccessTTLSeconds     int
	RefreshTTLSeconds    int
	WebRefreshTTLSeconds int
	DeviceTTLSeconds     int
}

// NewService validates the configuration, loads sessions and applies the
// password fingerprint.
func NewService(cfg ServiceConfig) (*Service, error) {
	if strings.TrimSpace(cfg.Username) == "" {
		return nil, fmt.Errorf("%w: username is empty", ErrInvalidConfig)
	}
	if strings.TrimSpace(cfg.PasswordHash) == "" {
		return nil, fmt.Errorf("%w: password hash is empty", ErrInvalidConfig)
	}
	cost, err := bcrypt.Cost([]byte(cfg.PasswordHash))
	if err != nil {
		return nil, fmt.Errorf("%w: password hash is not bcrypt: %w", ErrInvalidConfig, err)
	}
	hasher, err := NewPasswordHasher(cost)
	if err != nil {
		return nil, err
	}

	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	if cfg.AccessTTL <= 0 {
		cfg.AccessTTL = defaultAccessTTL
	}
	if cfg.RefreshTTL <= 0 {
		cfg.RefreshTTL = defaultRefreshTTL
	}
	if cfg.WebRefreshTTL <= 0 {
		cfg.WebRefreshTTL = defaultWebTTL
	}
	if cfg.DeviceTTL <= 0 {
		cfg.DeviceTTL = defaultDeviceTTL
	}
	if cfg.Grace <= 0 {
		cfg.Grace = defaultGrace
	}

	tokens, err := NewTokenManager(TokenConfig{
		Issuer:    cfg.Issuer,
		Audience:  cfg.Audience,
		AccessTTL: cfg.AccessTTL,
		DeviceTTL: cfg.DeviceTTL,
		Secrets:   cfg.Secrets,
		Now:       now,
	})
	if err != nil {
		return nil, err
	}

	sessions, err := NewSessionStore(cfg.File, SessionStoreOptions{
		Now:         now,
		MaxSessions: cfg.MaxSessions,
	})
	if err != nil {
		return nil, err
	}
	fingerprint := credentialFingerprint(cfg.PasswordHash)
	if _, err := sessions.EnsureCredential(fingerprint); err != nil {
		return nil, err
	}

	reader := cfg.Rand
	if reader == nil {
		reader = rand.Reader
	}
	maxPasswords := cfg.MaxConcurrentPasswords
	if maxPasswords <= 0 {
		maxPasswords = 4
	}
	return &Service{
		username:      cfg.Username,
		passwordHash:  cfg.PasswordHash,
		hasher:        hasher,
		tokens:        tokens,
		sessions:      sessions,
		now:           now,
		rand:          reader,
		passwordSlots: make(chan struct{}, maxPasswords),
		accessTTL:     cfg.AccessTTL,
		refreshTTL:    cfg.RefreshTTL,
		webRefreshTTL: cfg.WebRefreshTTL,
		deviceTTL:     cfg.DeviceTTL,
		grace:         cfg.Grace,
	}, nil
}

// Login verifies a username/password and creates a session.
func (s *Service) Login(username, password, client string, device bool, deviceName string) (*LoginResult, error) {
	knownUser := SecureEqual(strings.TrimSpace(username), s.username)
	s.passwordSlots <- struct{}{}
	var validPassword bool
	if knownUser {
		validPassword = s.hasher.Verify(s.passwordHash, password)
	} else {
		s.hasher.VerifyDummy(password)
	}
	<-s.passwordSlots
	if !knownUser || !validPassword {
		return nil, ErrInvalidCredentials
	}

	now := s.now().UTC()
	client = normalizeClient(client)
	if device {
		name := strings.TrimSpace(deviceName)
		if name == "" {
			return nil, ErrDeviceNameRequired
		}
		if len(name) > 64 {
			return nil, ErrInvalidDeviceName
		}
		sid, err := randomID(s.rand, "dev_")
		if err != nil {
			return nil, err
		}
		session := Session{
			ID:        sid,
			Kind:      SessionKindDevice,
			User:      s.username,
			Client:    client,
			Name:      name,
			CreatedAt: now,
			ExpiresAt: now.Add(s.deviceTTL),
		}
		if err := s.sessions.Create(session); err != nil {
			return nil, err
		}
		token, expires, err := s.tokens.Issue(s.username, sid, s.sessions.TokenVersion(), TokenUseDevice)
		if err != nil {
			_ = s.sessions.Revoke(sid)
			return nil, err
		}
		return &LoginResult{
			AccessToken: token,
			TokenType:   "Bearer",
			ExpiresIn:   secondsUntil(expires.Sub(now)),
			DeviceToken: true,
			DeviceID:    sid,
			User:        s.username,
		}, nil
	}

	sid, err := randomID(s.rand, "s_")
	if err != nil {
		return nil, err
	}
	familyID, err := randomID(s.rand, "fam_")
	if err != nil {
		return nil, err
	}
	refresh, err := randomToken(s.rand, refreshBytes)
	if err != nil {
		return nil, err
	}
	expiresAt := now.Add(s.refreshTTLFor(client))
	session := Session{
		ID:          sid,
		Kind:        SessionKindRefresh,
		User:        s.username,
		RefreshHash: HashRefreshToken(refresh),
		FamilyID:    familyID,
		Client:      client,
		CreatedAt:   now,
		ExpiresAt:   expiresAt,
	}
	if err := s.sessions.Create(session); err != nil {
		return nil, err
	}
	token, tokenExpires, err := s.tokens.Issue(s.username, sid, s.sessions.TokenVersion(), TokenUseAccess)
	if err != nil {
		_ = s.sessions.Revoke(sid)
		return nil, err
	}
	return &LoginResult{
		AccessToken:      token,
		TokenType:        "Bearer",
		ExpiresIn:        secondsUntil(tokenExpires.Sub(now)),
		RefreshToken:     refresh,
		RefreshExpiresIn: secondsUntil(expiresAt.Sub(now)),
		User:             s.username,
	}, nil
}

// Refresh rotates a refresh token and issues a new access token. The previous
// token is accepted for a short grace window.
func (s *Service) Refresh(refreshToken string) (*LoginResult, error) {
	raw := strings.TrimSpace(refreshToken)
	if raw == "" {
		return nil, ErrInvalidToken
	}

	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()

	hash := HashRefreshToken(raw)
	session, match, ok := s.sessions.FindByRefreshHash(hash)
	if !ok {
		return nil, ErrInvalidToken
	}
	now := s.now().UTC()
	if session.Kind != SessionKindRefresh || !session.Active(now) {
		return nil, ErrInvalidToken
	}
	if match == RefreshMatchPrevious && session.PreviousValidUntil != nil && now.After(*session.PreviousValidUntil) {
		_ = s.sessions.Revoke(session.ID)
		return nil, ErrInvalidToken
	}

	nextRaw, err := randomToken(s.rand, refreshBytes)
	if err != nil {
		return nil, err
	}
	graceUntil := now.Add(s.grace)
	updated, err := s.sessions.Update(session.ID, func(sess *Session) error {
		if sess.Kind != SessionKindRefresh || !sess.Active(now) {
			return ErrInvalidToken
		}
		sess.PreviousHash = sess.RefreshHash
		sess.PreviousValidUntil = &graceUntil
		sess.RefreshHash = HashRefreshToken(nextRaw)
		sess.LastUsedAt = &now
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrSessionNotFound) {
			return nil, ErrInvalidToken
		}
		return nil, err
	}

	access, expires, err := s.tokens.Issue(s.username, updated.ID, s.sessions.TokenVersion(), TokenUseAccess)
	if err != nil {
		return nil, err
	}
	return &LoginResult{
		AccessToken:      access,
		TokenType:        "Bearer",
		ExpiresIn:        secondsUntil(expires.Sub(now)),
		RefreshToken:     nextRaw,
		RefreshExpiresIn: secondsUntil(updated.ExpiresAt.Sub(now)),
		User:             s.username,
	}, nil
}

// Logout revokes the session associated with a refresh token. It is
// idempotent: unknown tokens return nil.
func (s *Service) Logout(refreshToken string) error {
	raw := strings.TrimSpace(refreshToken)
	if raw == "" {
		return nil
	}
	session, _, ok := s.sessions.FindByRefreshHash(HashRefreshToken(raw))
	if !ok {
		return nil
	}
	err := s.sessions.Revoke(session.ID)
	if errors.Is(err, ErrSessionNotFound) {
		return nil
	}
	return err
}

// LogoutAll revokes every session and bumps the token version.
func (s *Service) LogoutAll() error {
	_, err := s.sessions.RevokeAll()
	return err
}

// Authenticate validates a JWT and its active session.
func (s *Service) Authenticate(rawToken string) (*Principal, error) {
	claims, err := s.tokens.Verify(rawToken)
	if err != nil {
		return nil, err
	}
	if !SecureEqual(claims.Subject, s.username) {
		return nil, ErrInvalidToken
	}
	if claims.Version != s.sessions.TokenVersion() {
		return nil, ErrInvalidToken
	}
	now := s.now().UTC()
	session, ok := s.sessions.Get(claims.SessionID)
	if !ok || !session.Active(now) || !SecureEqual(session.User, s.username) {
		return nil, ErrInvalidToken
	}
	switch claims.TokenUse {
	case TokenUseAccess:
		if session.Kind != SessionKindRefresh {
			return nil, ErrInvalidToken
		}
	case TokenUseDevice:
		if session.Kind != SessionKindDevice {
			return nil, ErrInvalidToken
		}
	default:
		return nil, ErrInvalidToken
	}
	if claims.ExpiresAt == nil {
		return nil, ErrInvalidToken
	}
	return &Principal{
		Username:  claims.Subject,
		SessionID: claims.SessionID,
		TokenUse:  claims.TokenUse,
		ExpiresAt: claims.ExpiresAt.Time,
	}, nil
}

// CreateDevice creates a long-lived device token. ttl <= 0 uses DeviceTTL.
func (s *Service) CreateDevice(name, client string, ttl time.Duration) (*DeviceResult, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ErrDeviceNameRequired
	}
	if len(name) > 64 {
		return nil, ErrInvalidDeviceName
	}
	if ttl <= 0 {
		ttl = s.deviceTTL
	}
	if ttl < minDeviceTTL {
		ttl = minDeviceTTL
	}
	if ttl > maxDeviceTTL {
		ttl = maxDeviceTTL
	}
	client = normalizeClient(client)
	now := s.now().UTC()
	sid, err := randomID(s.rand, "dev_")
	if err != nil {
		return nil, err
	}
	session := Session{
		ID:        sid,
		Kind:      SessionKindDevice,
		User:      s.username,
		Client:    client,
		Name:      name,
		CreatedAt: now,
		ExpiresAt: now.Add(ttl),
	}
	if err := s.sessions.Create(session); err != nil {
		return nil, err
	}
	token, expires, err := s.tokens.Issue(s.username, sid, s.sessions.TokenVersion(), TokenUseDevice)
	if err != nil {
		_ = s.sessions.Revoke(sid)
		return nil, err
	}
	return &DeviceResult{
		DeviceID:    sid,
		AccessToken: token,
		TokenType:   "Bearer",
		ExpiresIn:   secondsUntil(expires.Sub(now)),
		CreatedAt:   now,
	}, nil
}

// ListSessions returns active sessions, marking currentID as current.
func (s *Service) ListSessions(currentID string) []SessionInfo {
	sessions := s.sessions.List()
	out := make([]SessionInfo, 0, len(sessions))
	for _, session := range sessions {
		name := session.Name
		if name == "" {
			name = session.Client
		}
		if name == "" {
			name = "session"
		}
		out = append(out, SessionInfo{
			ID:         session.ID,
			Name:       name,
			Kind:       session.Kind,
			Client:     session.Client,
			CreatedAt:  session.CreatedAt,
			LastUsedAt: session.LastUsedAt,
			ExpiresAt:  session.ExpiresAt,
			Current:    session.ID == currentID,
		})
	}
	return out
}

// RevokeSession revokes one session by id.
func (s *Service) RevokeSession(id string) error {
	return s.sessions.Revoke(id)
}

// TokenVersion returns the current global token version.
func (s *Service) TokenVersion() int64 { return s.sessions.TokenVersion() }

// Config returns the public auth configuration.
func (s *Service) Config() ConfigInfo {
	return ConfigInfo{
		AuthEnabled:          true,
		Methods:              []string{"jwt"},
		DeviceTokens:         true,
		AccessTTLSeconds:     int(s.accessTTL / time.Second),
		RefreshTTLSeconds:    int(s.refreshTTL / time.Second),
		WebRefreshTTLSeconds: int(s.webRefreshTTL / time.Second),
		DeviceTTLSeconds:     int(s.deviceTTL / time.Second),
	}
}

func (s *Service) refreshTTLFor(client string) time.Duration {
	if client == "web" {
		return s.webRefreshTTL
	}
	return s.refreshTTL
}

func normalizeClient(client string) string {
	switch strings.ToLower(strings.TrimSpace(client)) {
	case "web":
		return "web"
	case "capacitor":
		return "capacitor"
	case "kindle":
		return "kindle"
	case "cli":
		return "cli"
	default:
		return "other"
	}
}

func secondsUntil(d time.Duration) int {
	if d < time.Second {
		return 1
	}
	return int(d / time.Second)
}

func credentialFingerprint(passwordHash string) string {
	sum := sha256.Sum256([]byte(passwordHash))
	return hex.EncodeToString(sum[:])
}
