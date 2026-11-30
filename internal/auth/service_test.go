package auth

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const testPassword = "correct horse battery staple"

func newTestService(t *testing.T, clock *fakeClock, file, password string) *Service {
	t.Helper()
	hasher, err := NewPasswordHasher(bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := hasher.Hash(password)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewService(ServiceConfig{
		Username:      "migue",
		PasswordHash:  hash,
		Issuer:        "hnmd",
		Audience:      "hnmd",
		Secrets:       [][]byte{testSecret('a')},
		AccessTTL:     time.Hour,
		RefreshTTL:    30 * 24 * time.Hour,
		WebRefreshTTL: 7 * 24 * time.Hour,
		DeviceTTL:     90 * 24 * time.Hour,
		Grace:         time.Minute,
		File:          file,
		MaxSessions:   5,
		Now:           clock.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestServiceLoginAndAuthenticate(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC))
	service := newTestService(t, clock, filepath.Join(t.TempDir(), "auth.json"), testPassword)

	result, err := service.Login("migue", testPassword, "web", false, "")
	if err != nil {
		t.Fatal(err)
	}
	if result.AccessToken == "" || result.RefreshToken == "" || result.DeviceToken {
		t.Fatalf("result = %+v", result)
	}
	if result.ExpiresIn != 3600 || result.RefreshExpiresIn != int((7*24*time.Hour)/time.Second) {
		t.Fatalf("TTLs = %d/%d", result.ExpiresIn, result.RefreshExpiresIn)
	}
	principal, err := service.Authenticate(result.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if principal.Username != "migue" || principal.TokenUse != TokenUseAccess {
		t.Fatalf("principal = %+v", principal)
	}
}

func TestServiceLoginRejectsBadCredentials(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC))
	service := newTestService(t, clock, filepath.Join(t.TempDir(), "auth.json"), testPassword)
	for _, tc := range []struct{ user, password string }{
		{"migue", "wrong password"},
		{"other", testPassword},
	} {
		if _, err := service.Login(tc.user, tc.password, "web", false, ""); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("Login(%q, %q) error = %v", tc.user, tc.password, err)
		}
	}
}

func TestServiceDeviceLogin(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC))
	service := newTestService(t, clock, filepath.Join(t.TempDir(), "auth.json"), testPassword)

	result, err := service.Login("migue", testPassword, "kindle", true, "kindle-casa")
	if err != nil {
		t.Fatal(err)
	}
	if !result.DeviceToken || result.DeviceID == "" || result.RefreshToken != "" {
		t.Fatalf("device result = %+v", result)
	}
	if result.ExpiresIn != int((90*24*time.Hour)/time.Second) {
		t.Fatalf("device expires_in = %d", result.ExpiresIn)
	}
	principal, err := service.Authenticate(result.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if principal.TokenUse != TokenUseDevice {
		t.Fatalf("token use = %q", principal.TokenUse)
	}
	if _, err := service.Refresh(result.AccessToken); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("Refresh(device token) = %v, want ErrInvalidToken", err)
	}
}

func TestServiceRefreshRotationAndGrace(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC))
	service := newTestService(t, clock, filepath.Join(t.TempDir(), "auth.json"), testPassword)
	login, err := service.Login("migue", testPassword, "android", false, "")
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := service.Refresh(login.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	if rotated.RefreshToken == login.RefreshToken || rotated.AccessToken == "" {
		t.Fatal("refresh did not rotate tokens")
	}
	clock.Advance(30 * time.Second)
	// The previous token is still accepted inside the 60s grace window.
	if _, err := service.Refresh(login.RefreshToken); err != nil {
		t.Fatalf("previous refresh inside grace: %v", err)
	}
}

func TestServiceRefreshReuseAfterGraceRevokesSession(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC))
	service := newTestService(t, clock, filepath.Join(t.TempDir(), "auth.json"), testPassword)
	login, err := service.Login("migue", testPassword, "android", false, "")
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := service.Refresh(login.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(2 * time.Minute)
	if _, err := service.Refresh(login.RefreshToken); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("reused refresh error = %v", err)
	}
	if _, err := service.Authenticate(rotated.AccessToken); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("access token after reuse revocation = %v", err)
	}
}

func TestServiceLogoutRevokesAccess(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC))
	service := newTestService(t, clock, filepath.Join(t.TempDir(), "auth.json"), testPassword)
	login, err := service.Login("migue", testPassword, "web", false, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Logout(login.RefreshToken); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Authenticate(login.AccessToken); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("access after logout = %v", err)
	}
	// Logout is idempotent.
	if err := service.Logout(login.RefreshToken); err != nil {
		t.Fatal(err)
	}
}

func TestServiceLogoutAll(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC))
	service := newTestService(t, clock, filepath.Join(t.TempDir(), "auth.json"), testPassword)
	login, err := service.Login("migue", testPassword, "web", false, "")
	if err != nil {
		t.Fatal(err)
	}
	before := service.TokenVersion()
	if err := service.LogoutAll(); err != nil {
		t.Fatal(err)
	}
	if service.TokenVersion() != before+1 {
		t.Fatalf("version = %d, want %d", service.TokenVersion(), before+1)
	}
	if _, err := service.Authenticate(login.AccessToken); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("access after logout-all = %v", err)
	}
	if _, err := service.Refresh(login.RefreshToken); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("refresh after logout-all = %v", err)
	}
}

func TestServiceDeviceManagement(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC))
	service := newTestService(t, clock, filepath.Join(t.TempDir(), "auth.json"), testPassword)
	login, err := service.Login("migue", testPassword, "web", false, "")
	if err != nil {
		t.Fatal(err)
	}
	principal, err := service.Authenticate(login.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	device, err := service.CreateDevice("kindle-casa", "kindle", 0)
	if err != nil {
		t.Fatal(err)
	}
	sessions := service.ListSessions(principal.SessionID)
	if len(sessions) != 2 {
		t.Fatalf("sessions = %+v", sessions)
	}
	var deviceSession *SessionInfo
	for i := range sessions {
		if sessions[i].ID == device.DeviceID {
			deviceSession = &sessions[i]
		}
		if sessions[i].ID == principal.SessionID && !sessions[i].Current {
			t.Fatal("current session not marked")
		}
	}
	if deviceSession == nil || deviceSession.Name != "kindle-casa" {
		t.Fatalf("device session = %+v", deviceSession)
	}
	if err := service.RevokeSession(device.DeviceID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Authenticate(device.AccessToken); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("device token after revoke = %v", err)
	}
}

func TestServicePasswordChangeInvalidatesSessions(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC))
	file := filepath.Join(t.TempDir(), "auth.json")
	first := newTestService(t, clock, file, testPassword)
	login, err := first.Login("migue", testPassword, "web", false, "")
	if err != nil {
		t.Fatal(err)
	}

	second := newTestService(t, clock, file, "another correct horse battery")
	if _, err := second.Authenticate(login.AccessToken); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("access after password change = %v", err)
	}
	if _, err := second.Refresh(login.RefreshToken); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("refresh after password change = %v", err)
	}
	if _, err := second.Login("migue", testPassword, "web", false, ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password after change = %v", err)
	}
	if _, err := second.Login("migue", "another correct horse battery", "web", false, ""); err != nil {
		t.Fatalf("new password rejected: %v", err)
	}
}

func TestServiceExpiredAccessToken(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC))
	service := newTestService(t, clock, filepath.Join(t.TempDir(), "auth.json"), testPassword)
	login, err := service.Login("migue", testPassword, "web", false, "")
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(2 * time.Hour)
	if _, err := service.Authenticate(login.AccessToken); !errors.Is(err, ErrExpiredToken) {
		t.Fatalf("expired access = %v", err)
	}
}

func TestServiceConfig(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC))
	service := newTestService(t, clock, filepath.Join(t.TempDir(), "auth.json"), testPassword)
	info := service.Config()
	if !info.AuthEnabled || !info.DeviceTokens {
		t.Fatalf("config = %+v", info)
	}
	if info.AccessTTLSeconds != 3600 || info.RefreshTTLSeconds != 2592000 ||
		info.WebRefreshTTLSeconds != 604800 || info.DeviceTTLSeconds != 7776000 {
		t.Fatalf("TTLs = %+v", info)
	}
}
