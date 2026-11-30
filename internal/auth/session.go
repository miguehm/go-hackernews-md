package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// SessionKind distinguishes a refresh-backed login from a long-lived device
// token.
type SessionKind string

const (
	SessionKindRefresh SessionKind = "refresh"
	SessionKindDevice  SessionKind = "device"
)

// RefreshMatch describes how a presented refresh token matched a session.
type RefreshMatch int

const (
	RefreshMatchNone RefreshMatch = iota
	RefreshMatchCurrent
	RefreshMatchPrevious
)

// Session is one persisted login or device token.
type Session struct {
	ID                 string      `json:"id"`
	Kind               SessionKind `json:"kind"`
	User               string      `json:"user"`
	RefreshHash        string      `json:"refresh_hash,omitempty"`
	PreviousHash       string      `json:"previous_hash,omitempty"`
	PreviousValidUntil *time.Time  `json:"previous_valid_until,omitempty"`
	FamilyID           string      `json:"family_id,omitempty"`
	Client             string      `json:"client,omitempty"`
	Name               string      `json:"name,omitempty"`
	CreatedAt          time.Time   `json:"created_at"`
	LastUsedAt         *time.Time  `json:"last_used_at,omitempty"`
	ExpiresAt          time.Time   `json:"expires_at"`
	RevokedAt          *time.Time  `json:"revoked_at,omitempty"`
}

// Active reports whether the session can still authenticate at now.
func (s Session) Active(now time.Time) bool {
	return s.RevokedAt == nil && now.Before(s.ExpiresAt)
}

func (s Session) clone() Session {
	out := s
	out.PreviousValidUntil = cloneTime(s.PreviousValidUntil)
	out.LastUsedAt = cloneTime(s.LastUsedAt)
	out.RevokedAt = cloneTime(s.RevokedAt)
	return out
}

func cloneTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}

// SessionStoreOptions configures a SessionStore.
type SessionStoreOptions struct {
	Now         func() time.Time
	MaxSessions int
}

type sessionFile struct {
	SchemaVersion         int       `json:"schema_version"`
	TokenVersion          int64     `json:"token_version"`
	CredentialFingerprint string    `json:"credential_fingerprint,omitempty"`
	Sessions              []Session `json:"sessions"`
}

// SessionStore persists sessions in a JSON file with atomic replacement and a
// .bak fallback. It is safe for concurrent use within one process.
type SessionStore struct {
	mu                    sync.RWMutex
	file                  string
	backup                string
	sessions              []Session
	tokenVersion          int64
	credentialFingerprint string
	maxSessions           int
	now                   func() time.Time
}

// NewSessionStore loads or creates file.
func NewSessionStore(file string, opts SessionStoreOptions) (*SessionStore, error) {
	if file == "" {
		return nil, fmt.Errorf("%w: session file is empty", ErrInvalidConfig)
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	maxSessions := opts.MaxSessions
	if maxSessions <= 0 {
		maxSessions = 20
	}
	s := &SessionStore{
		file:         file,
		backup:       file + ".bak",
		sessions:     []Session{},
		tokenVersion: 1,
		maxSessions:  maxSessions,
		now:          now,
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		return nil, fmt.Errorf("create auth data dir: %w", err)
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *SessionStore) load() error {
	data, err := os.ReadFile(s.file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		backup, backupErr := os.ReadFile(s.backup)
		if backupErr != nil {
			return fmt.Errorf("read auth store: %w", err)
		}
		slog.Warn("auth store unreadable, using backup", "file", s.file, "error", err)
		data = backup
	}

	var file sessionFile
	if err := json.Unmarshal(data, &file); err != nil {
		backup, backupErr := os.ReadFile(s.backup)
		if backupErr != nil || json.Unmarshal(backup, &file) != nil {
			return fmt.Errorf("decode auth store: %w", err)
		}
		slog.Warn("auth store corrupt, using backup", "file", s.file, "error", err)
	}
	if file.SchemaVersion != 1 {
		return fmt.Errorf("unsupported auth store schema version %d", file.SchemaVersion)
	}
	if file.TokenVersion < 1 {
		file.TokenVersion = 1
	}
	seen := make(map[string]bool, len(file.Sessions))
	for i := range file.Sessions {
		session := file.Sessions[i]
		if session.ID == "" || seen[session.ID] {
			return fmt.Errorf("auth store has duplicate or empty session id %q", session.ID)
		}
		seen[session.ID] = true
		if session.Kind != SessionKindRefresh && session.Kind != SessionKindDevice {
			return fmt.Errorf("session %s has invalid kind %q", session.ID, session.Kind)
		}
		if session.User == "" || session.CreatedAt.IsZero() || session.ExpiresAt.IsZero() {
			return fmt.Errorf("session %s is missing required fields", session.ID)
		}
		if session.Kind == SessionKindRefresh && session.RefreshHash == "" {
			return fmt.Errorf("refresh session %s has no refresh hash", session.ID)
		}
	}
	s.sessions = file.Sessions
	s.tokenVersion = file.TokenVersion
	s.credentialFingerprint = file.CredentialFingerprint
	return nil
}

// TokenVersion returns the current global credential/session version.
func (s *SessionStore) TokenVersion() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tokenVersion
}

// CredentialFingerprint returns the stored password-hash fingerprint.
func (s *SessionStore) CredentialFingerprint() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.credentialFingerprint
}

// EnsureCredential records fingerprint and, when it changes, bumps the token
// version and revokes every session. It returns true when a change happened.
func (s *SessionStore) EnsureCredential(fingerprint string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if fingerprint == "" {
		return false, fmt.Errorf("%w: credential fingerprint is empty", ErrInvalidConfig)
	}
	if s.credentialFingerprint == fingerprint {
		return false, nil
	}
	changed := s.credentialFingerprint != ""
	s.credentialFingerprint = fingerprint
	s.tokenVersion++
	now := s.now().UTC()
	for i := range s.sessions {
		if s.sessions[i].RevokedAt == nil {
			s.sessions[i].RevokedAt = cloneTime(&now)
		}
	}
	if err := s.saveLocked(); err != nil {
		return false, err
	}
	return changed, nil
}

// Create appends a session. Expired and revoked sessions are pruned first.
func (s *SessionStore) Create(session Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
	if s.activeLocked() >= s.maxSessions {
		return ErrTooManySessions
	}
	s.sessions = append(s.sessions, session.clone())
	if err := s.saveLocked(); err != nil {
		s.sessions = s.sessions[:len(s.sessions)-1]
		return err
	}
	return nil
}

// Get returns a copy of a session by id.
func (s *SessionStore) Get(id string) (Session, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.sessions {
		if s.sessions[i].ID == id {
			return s.sessions[i].clone(), true
		}
	}
	return Session{}, false
}

// FindByRefreshHash looks up a refresh session by its current or previous
// token hash. The caller decides what to do with a previous match.
func (s *SessionStore) FindByRefreshHash(hash string) (Session, RefreshMatch, bool) {
	if hash == "" {
		return Session{}, RefreshMatchNone, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.sessions {
		session := s.sessions[i]
		if session.Kind != SessionKindRefresh {
			continue
		}
		if session.RefreshHash == hash {
			return session.clone(), RefreshMatchCurrent, true
		}
		if session.PreviousHash == hash {
			return session.clone(), RefreshMatchPrevious, true
		}
	}
	return Session{}, RefreshMatchNone, false
}

// Update mutates a session and persists the result.
func (s *SessionStore) Update(id string, mutate func(*Session) error) (Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexOfLocked(id)
	if idx < 0 {
		return Session{}, ErrSessionNotFound
	}
	previous := s.sessions[idx].clone()
	next := previous.clone()
	if err := mutate(&next); err != nil {
		return Session{}, err
	}
	s.sessions[idx] = next
	if err := s.saveLocked(); err != nil {
		s.sessions[idx] = previous
		return Session{}, err
	}
	return next.clone(), nil
}

// Revoke marks one session as revoked. Revoking an already-revoked session is
// idempotent.
func (s *SessionStore) Revoke(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexOfLocked(id)
	if idx < 0 {
		return ErrSessionNotFound
	}
	if s.sessions[idx].RevokedAt != nil {
		return nil
	}
	now := s.now().UTC()
	previous := s.sessions[idx].clone()
	s.sessions[idx].RevokedAt = &now
	if err := s.saveLocked(); err != nil {
		s.sessions[idx] = previous
		return err
	}
	return nil
}

// RevokeAll revokes every active session and bumps the token version.
func (s *SessionStore) RevokeAll() (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	previous := append([]Session(nil), s.sessions...)
	previousVersion := s.tokenVersion
	for i := range s.sessions {
		if s.sessions[i].RevokedAt == nil {
			s.sessions[i].RevokedAt = cloneTime(&now)
		}
	}
	s.tokenVersion++
	if err := s.saveLocked(); err != nil {
		s.sessions = previous
		s.tokenVersion = previousVersion
		return 0, err
	}
	return s.tokenVersion, nil
}

// List returns active sessions sorted by creation time, newest first.
func (s *SessionStore) List() []Session {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := s.now().UTC()
	out := make([]Session, 0, len(s.sessions))
	for i := range s.sessions {
		if s.sessions[i].Active(now) {
			out = append(out, s.sessions[i].clone())
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}

// Active reports whether id exists and is currently usable.
func (s *SessionStore) Active(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	idx := s.indexOfLocked(id)
	return idx >= 0 && s.sessions[idx].Active(s.now().UTC())
}

func (s *SessionStore) indexOfLocked(id string) int {
	for i := range s.sessions {
		if s.sessions[i].ID == id {
			return i
		}
	}
	return -1
}

func (s *SessionStore) activeLocked() int {
	now := s.now().UTC()
	count := 0
	for i := range s.sessions {
		if s.sessions[i].Active(now) {
			count++
		}
	}
	return count
}

func (s *SessionStore) pruneLocked() {
	now := s.now().UTC()
	kept := s.sessions[:0]
	for _, session := range s.sessions {
		if session.Active(now) {
			kept = append(kept, session)
		}
	}
	s.sessions = kept
}

func (s *SessionStore) saveLocked() error {
	dir := filepath.Dir(s.file)
	tmp, err := os.CreateTemp(dir, ".auth-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp auth store: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	file := sessionFile{
		SchemaVersion:         1,
		TokenVersion:          s.tokenVersion,
		CredentialFingerprint: s.credentialFingerprint,
		Sessions:              s.sessions,
	}
	encoder := json.NewEncoder(tmp)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(file); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("encode auth store: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync auth store: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close auth store: %w", err)
	}

	if _, err := os.Stat(s.file); err == nil {
		_ = os.Remove(s.backup)
		if err := os.Rename(s.file, s.backup); err != nil {
			return fmt.Errorf("backup auth store: %w", err)
		}
	}
	if err := os.Rename(tmpName, s.file); err != nil {
		return fmt.Errorf("replace auth store: %w", err)
	}
	if d, err := os.Open(dir); err == nil { //nolint:gosec // G304: dir comes from server config, not user input
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// HashRefreshToken returns the stable hex digest stored for a refresh token.
func HashRefreshToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
