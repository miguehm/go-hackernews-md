package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"

	"golang.org/x/crypto/bcrypt"
)

const (
	// DefaultBcryptCost is the default work factor for new password hashes.
	DefaultBcryptCost = 12

	// MinPasswordBytes and MaxPasswordBytes bound the bcrypt input. bcrypt
	// silently truncates at 72 bytes, so longer passwords are rejected instead
	// of producing a hash that ignores the suffix.
	MinPasswordBytes = 12
	MaxPasswordBytes = 72
)

// PasswordHasher hashes and verifies passwords and keeps a dummy hash so
// unknown usernames take the same code path as existing ones.
type PasswordHasher struct {
	cost      int
	dummyHash []byte
}

// NewPasswordHasher creates a hasher. cost <= 0 uses DefaultBcryptCost.
func NewPasswordHasher(cost int) (*PasswordHasher, error) {
	if cost <= 0 {
		cost = DefaultBcryptCost
	}
	if cost < bcrypt.MinCost || cost > bcrypt.MaxCost {
		return nil, fmt.Errorf("bcrypt cost %d outside %d..%d", cost, bcrypt.MinCost, bcrypt.MaxCost)
	}
	secret := make([]byte, 24)
	if _, err := rand.Read(secret); err != nil {
		return nil, fmt.Errorf("generate dummy password: %w", err)
	}
	dummy, err := bcrypt.GenerateFromPassword(secret, cost)
	if err != nil {
		return nil, fmt.Errorf("generate dummy hash: %w", err)
	}
	return &PasswordHasher{cost: cost, dummyHash: dummy}, nil
}

// Cost reports the bcrypt work factor used for new hashes.
func (p *PasswordHasher) Cost() int { return p.cost }

// Hash validates the policy and returns a bcrypt hash.
func (p *PasswordHasher) Hash(password string) (string, error) {
	if err := ValidatePassword(password); err != nil {
		return "", err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), p.cost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(hash), nil
}

// Verify compares password against hash. An empty or malformed hash fails.
func (p *PasswordHasher) Verify(hash, password string) bool {
	if hash == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// VerifyDummy spends the same bcrypt work as Verify for a user that does not
// exist. The result is intentionally discarded.
func (p *PasswordHasher) VerifyDummy(password string) {
	_ = bcrypt.CompareHashAndPassword(p.dummyHash, []byte(password))
}

// ValidatePassword enforces the byte-length policy.
func ValidatePassword(password string) error {
	if len(password) < MinPasswordBytes || len(password) > MaxPasswordBytes {
		return ErrWeakPassword
	}
	return nil
}

// ValidatePasswordHash checks that hash is a bcrypt hash with a supported cost.
func ValidatePasswordHash(hash string) error {
	if _, err := bcrypt.Cost([]byte(hash)); err != nil {
		return fmt.Errorf("invalid bcrypt hash: %w", err)
	}
	return nil
}

// SecureEqual compares two strings in constant time after hashing them to a
// fixed length. It is used for usernames, not for password hashes.
func SecureEqual(a, b string) bool {
	ah := sha256.Sum256([]byte(a))
	bh := sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ah[:], bh[:]) == 1
}
