package auth

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func testSession(now time.Time, id string) Session {
	return Session{
		ID:          id,
		Kind:        SessionKindRefresh,
		User:        "migue",
		RefreshHash: HashRefreshToken("refresh-" + id),
		FamilyID:    "fam_" + id,
		Client:      "web",
		CreatedAt:   now,
		ExpiresAt:   now.Add(time.Hour),
	}
}

func TestSessionStorePersistsAndReloads(t *testing.T) {
	now := time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)
	file := filepath.Join(t.TempDir(), "auth.json")
	store, err := NewSessionStore(file, SessionStoreOptions{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Create(testSession(now, "s_1")); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewSessionStore(file, SessionStoreOptions{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	session, ok := reloaded.Get("s_1")
	if !ok || session.RefreshHash != HashRefreshToken("refresh-s_1") {
		t.Fatalf("session = %+v, ok = %v", session, ok)
	}
	if !reloaded.Active("s_1") {
		t.Fatal("reloaded session is not active")
	}
}

func TestSessionStoreUpdateRevokeAndList(t *testing.T) {
	now := time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)
	store, err := NewSessionStore(filepath.Join(t.TempDir(), "auth.json"), SessionStoreOptions{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Create(testSession(now, "s_1")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Update("s_1", func(s *Session) error {
		s.PreviousHash = "old"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if session, match, ok := store.FindByRefreshHash("old"); !ok || match != RefreshMatchPrevious || session.ID != "s_1" {
		t.Fatalf("previous lookup = %+v, %d, %v", session, match, ok)
	}
	if err := store.Revoke("s_1"); err != nil {
		t.Fatal(err)
	}
	if store.Active("s_1") {
		t.Fatal("revoked session still active")
	}
	if got := store.List(); len(got) != 0 {
		t.Fatalf("List() = %+v, want empty", got)
	}
	if err := store.Revoke("missing"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("revoke missing = %v", err)
	}
}

func TestSessionStoreRevokeAllAndVersion(t *testing.T) {
	now := time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)
	store, err := NewSessionStore(filepath.Join(t.TempDir(), "auth.json"), SessionStoreOptions{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Create(testSession(now, "s_1")); err != nil {
		t.Fatal(err)
	}
	before := store.TokenVersion()
	version, err := store.RevokeAll()
	if err != nil {
		t.Fatal(err)
	}
	if version != before+1 || store.TokenVersion() != version {
		t.Fatalf("version = %d, before = %d", version, before)
	}
	if store.Active("s_1") {
		t.Fatal("session active after RevokeAll")
	}
}

func TestSessionStoreCredentialChangeRevokesAll(t *testing.T) {
	now := time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)
	store, err := NewSessionStore(filepath.Join(t.TempDir(), "auth.json"), SessionStoreOptions{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	changed, err := store.EnsureCredential("hash-a")
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("first fingerprint reported as change")
	}
	version := store.TokenVersion()
	if err := store.Create(testSession(now, "s_1")); err != nil {
		t.Fatal(err)
	}
	changed, err = store.EnsureCredential("hash-b")
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("changed fingerprint not reported")
	}
	if store.TokenVersion() != version+1 {
		t.Fatalf("version = %d, want %d", store.TokenVersion(), version+1)
	}
	if store.Active("s_1") {
		t.Fatal("session active after credential change")
	}
}

func TestSessionStoreMaxSessions(t *testing.T) {
	now := time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)
	store, err := NewSessionStore(filepath.Join(t.TempDir(), "auth.json"), SessionStoreOptions{
		Now: func() time.Time { return now }, MaxSessions: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Create(testSession(now, "s_1")); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(testSession(now, "s_2")); !errors.Is(err, ErrTooManySessions) {
		t.Fatalf("second Create() = %v, want ErrTooManySessions", err)
	}
}

func TestSessionStorePrunesExpired(t *testing.T) {
	now := time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)
	clock := newFakeClock(now)
	store, err := NewSessionStore(filepath.Join(t.TempDir(), "auth.json"), SessionStoreOptions{
		Now: clock.Now, MaxSessions: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Create(testSession(now, "s_1")); err != nil {
		t.Fatal(err)
	}
	clock.Advance(2 * time.Hour)
	if err := store.Create(testSession(clock.Now(), "s_2")); err != nil {
		t.Fatalf("expired session was not pruned: %v", err)
	}
	if store.Active("s_1") {
		t.Fatal("expired session active")
	}
}
