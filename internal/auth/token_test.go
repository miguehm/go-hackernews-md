package auth

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func testSecret(fill byte) []byte {
	secret := make([]byte, 32)
	for i := range secret {
		secret[i] = fill
	}
	return secret
}

func testTokens(t *testing.T, now func() time.Time, secrets ...[]byte) *TokenManager {
	t.Helper()
	if len(secrets) == 0 {
		secrets = [][]byte{testSecret('a')}
	}
	manager, err := NewTokenManager(TokenConfig{
		Issuer:    "hnmd",
		Audience:  "hnmd",
		AccessTTL: time.Hour,
		DeviceTTL: 90 * 24 * time.Hour,
		Secrets:   secrets,
		Now:       now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return manager
}

func TestTokenIssueVerify(t *testing.T) {
	now := time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)
	manager := testTokens(t, func() time.Time { return now })
	token, expires, err := manager.Issue("migue", "s_123", 4, TokenUseAccess)
	if err != nil {
		t.Fatal(err)
	}
	if !expires.Equal(now.Add(time.Hour)) {
		t.Fatalf("expires = %s", expires)
	}
	claims, err := manager.Verify(token)
	if err != nil {
		t.Fatal(err)
	}
	if claims.Subject != "migue" || claims.SessionID != "s_123" || claims.Version != 4 || claims.TokenUse != TokenUseAccess {
		t.Fatalf("claims = %+v", claims)
	}
}

func TestTokenExpired(t *testing.T) {
	issued := time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)
	manager := testTokens(t, func() time.Time { return issued })
	token, _, err := manager.Issue("migue", "s_123", 1, TokenUseAccess)
	if err != nil {
		t.Fatal(err)
	}
	later := testTokens(t, func() time.Time { return issued.Add(2 * time.Hour) })
	if _, err := later.Verify(token); !errors.Is(err, ErrExpiredToken) {
		t.Fatalf("error = %v, want ErrExpiredToken", err)
	}
}

func TestTokenRejectsWrongIssuerAndAudience(t *testing.T) {
	now := time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)
	issuer := testTokens(t, func() time.Time { return now })
	token, _, err := issuer.Issue("migue", "s_123", 1, TokenUseAccess)
	if err != nil {
		t.Fatal(err)
	}
	wrongIssuer, err := NewTokenManager(TokenConfig{
		Issuer: "other", Audience: "hnmd", AccessTTL: time.Hour, DeviceTTL: time.Hour,
		Secrets: [][]byte{testSecret('a')}, Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wrongIssuer.Verify(token); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("wrong issuer error = %v", err)
	}
	wrongAudience, err := NewTokenManager(TokenConfig{
		Issuer: "hnmd", Audience: "other", AccessTTL: time.Hour, DeviceTTL: time.Hour,
		Secrets: [][]byte{testSecret('a')}, Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wrongAudience.Verify(token); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("wrong audience error = %v", err)
	}
}

func TestTokenTamperedAndNoneAlg(t *testing.T) {
	now := time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)
	manager := testTokens(t, func() time.Time { return now })
	token, _, err := manager.Issue("migue", "s_123", 1, TokenUseAccess)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Verify(token + "x"); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("tampered error = %v", err)
	}

	none := jwt.NewWithClaims(jwt.SigningMethodNone, Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "hnmd",
			Subject:   "migue",
			Audience:  jwt.ClaimStrings{"hnmd"},
			ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour)),
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
		},
		SessionID: "s_123",
		Version:   1,
		TokenUse:  TokenUseAccess,
	})
	unsigned, err := none.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Verify(unsigned); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("alg none error = %v", err)
	}
}

func TestTokenAcceptsPreviousSecret(t *testing.T) {
	now := time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)
	oldManager := testTokens(t, func() time.Time { return now }, testSecret('b'))
	token, _, err := oldManager.Issue("migue", "s_123", 1, TokenUseAccess)
	if err != nil {
		t.Fatal(err)
	}
	rotated := testTokens(t, func() time.Time { return now }, testSecret('a'), testSecret('b'))
	if _, err := rotated.Verify(token); err != nil {
		t.Fatalf("old secret token rejected: %v", err)
	}
}

func TestParseSecret(t *testing.T) {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i)
	}
	for _, encoded := range []string{
		hex.EncodeToString(raw),
		base64.StdEncoding.EncodeToString(raw),
		base64.RawURLEncoding.EncodeToString(raw),
		string(raw),
	} {
		decoded, err := ParseSecret(encoded)
		if err != nil {
			t.Fatalf("ParseSecret(%q): %v", encoded, err)
		}
		if len(decoded) < 32 {
			t.Fatalf("decoded %q has %d bytes", encoded, len(decoded))
		}
	}
	if _, err := ParseSecret("short"); err == nil {
		t.Fatal("short secret accepted")
	}
}
