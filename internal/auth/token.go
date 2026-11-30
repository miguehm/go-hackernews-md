package auth

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	// TokenUseAccess identifies a short-lived access token.
	TokenUseAccess = "access"
	// TokenUseDevice identifies a long-lived device token for clients without
	// refresh support, such as the KOReader plugin.
	TokenUseDevice = "device"

	jwtLeeway = 60 * time.Second
)

// Claims is the JWT payload issued by hnmd.
type Claims struct {
	jwt.RegisteredClaims
	SessionID string `json:"sid"`
	Version   int64  `json:"ver"`
	TokenUse  string `json:"token_use"`
}

// TokenConfig configures a TokenManager. Secrets are ordered: the first one
// signs new tokens, the rest are accepted for rotation.
type TokenConfig struct {
	Issuer    string
	Audience  string
	AccessTTL time.Duration
	DeviceTTL time.Duration
	Secrets   [][]byte
	Now       func() time.Time
}

// TokenManager issues and verifies HS256 JWTs.
type TokenManager struct {
	issuer    string
	audience  string
	accessTTL time.Duration
	deviceTTL time.Duration
	secrets   [][]byte
	now       func() time.Time
}

// NewTokenManager validates cfg and copies the secrets.
func NewTokenManager(cfg TokenConfig) (*TokenManager, error) {
	if strings.TrimSpace(cfg.Issuer) == "" {
		return nil, fmt.Errorf("%w: issuer is empty", ErrInvalidConfig)
	}
	if strings.TrimSpace(cfg.Audience) == "" {
		return nil, fmt.Errorf("%w: audience is empty", ErrInvalidConfig)
	}
	if cfg.AccessTTL <= 0 || cfg.DeviceTTL <= 0 {
		return nil, fmt.Errorf("%w: token TTLs must be positive", ErrInvalidConfig)
	}
	if len(cfg.Secrets) == 0 {
		return nil, fmt.Errorf("%w: no signing secret", ErrInvalidConfig)
	}
	secrets := make([][]byte, 0, len(cfg.Secrets))
	for i, secret := range cfg.Secrets {
		if len(secret) < 32 {
			return nil, fmt.Errorf("%w: secret %d must be at least 32 bytes", ErrInvalidConfig, i)
		}
		secrets = append(secrets, append([]byte(nil), secret...))
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &TokenManager{
		issuer:    cfg.Issuer,
		audience:  cfg.Audience,
		accessTTL: cfg.AccessTTL,
		deviceTTL: cfg.DeviceTTL,
		secrets:   secrets,
		now:       now,
	}, nil
}

// Issue signs a token for sessionID. use must be TokenUseAccess or
// TokenUseDevice. It returns the compact JWT and its expiry.
func (m *TokenManager) Issue(user, sessionID string, version int64, use string) (string, time.Time, error) {
	if user == "" || sessionID == "" {
		return "", time.Time{}, fmt.Errorf("%w: missing user or session", ErrInvalidConfig)
	}
	var ttl time.Duration
	switch use {
	case TokenUseAccess:
		ttl = m.accessTTL
	case TokenUseDevice:
		ttl = m.deviceTTL
	default:
		return "", time.Time{}, fmt.Errorf("%w: unknown token use %q", ErrInvalidConfig, use)
	}
	jti, err := randomID(nil, "jti_")
	if err != nil {
		return "", time.Time{}, err
	}
	now := m.now().UTC()
	expires := now.Add(ttl)
	claims := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    m.issuer,
			Subject:   user,
			Audience:  jwt.ClaimStrings{m.audience},
			ExpiresAt: jwt.NewNumericDate(expires),
			NotBefore: jwt.NewNumericDate(now),
			IssuedAt:  jwt.NewNumericDate(now),
			ID:        jti,
		},
		SessionID: sessionID,
		Version:   version,
		TokenUse:  use,
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(m.secrets[0])
	if err != nil {
		return "", time.Time{}, fmt.Errorf("sign token: %w", err)
	}
	return signed, expires, nil
}

// Verify validates the signature and registered claims, trying the current
// secret first and then any rotation secrets. It does not check the session
// store or token version; Service does that.
func (m *TokenManager) Verify(raw string) (*Claims, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, ErrInvalidToken
	}

	var expired bool
	for _, secret := range m.secrets {
		claims := &Claims{}
		token, err := jwt.ParseWithClaims(raw, claims,
			func(t *jwt.Token) (any, error) {
				if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
					return nil, fmt.Errorf("unexpected signing method %q", t.Method.Alg())
				}
				return secret, nil
			},
			jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
			jwt.WithIssuer(m.issuer),
			jwt.WithAudience(m.audience),
			jwt.WithExpirationRequired(),
			jwt.WithIssuedAt(),
			jwt.WithLeeway(jwtLeeway),
			jwt.WithTimeFunc(m.now),
		)
		if err == nil && token.Valid {
			if claims.SessionID == "" || claims.Subject == "" || claims.Version < 1 {
				return nil, ErrInvalidToken
			}
			if claims.TokenUse != TokenUseAccess && claims.TokenUse != TokenUseDevice {
				return nil, ErrInvalidToken
			}
			return claims, nil
		}
		if errors.Is(err, jwt.ErrTokenExpired) {
			expired = true
		}
	}
	if expired {
		return nil, ErrExpiredToken
	}
	return nil, ErrInvalidToken
}

// ParseSecret decodes a JWT secret from hex, base64 or raw text and requires at
// least 32 bytes.
func ParseSecret(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("%w: JWT secret is empty", ErrInvalidConfig)
	}
	if decoded, err := hex.DecodeString(raw); err == nil && len(decoded) >= 32 {
		return decoded, nil
	}
	if decoded, err := base64.StdEncoding.DecodeString(raw); err == nil && len(decoded) >= 32 {
		return decoded, nil
	}
	if decoded, err := base64.RawURLEncoding.DecodeString(raw); err == nil && len(decoded) >= 32 {
		return decoded, nil
	}
	if len(raw) >= 32 {
		return []byte(raw), nil
	}
	return nil, fmt.Errorf("%w: JWT secret must be at least 32 bytes", ErrInvalidConfig)
}
