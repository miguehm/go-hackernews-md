package auth

import (
	"errors"
	"strings"
	"testing"
)

func TestPasswordHasher(t *testing.T) {
	hasher, err := NewPasswordHasher(4)
	if err != nil {
		t.Fatal(err)
	}
	password := "correct horse battery staple"
	hash, err := hasher.Hash(password)
	if err != nil {
		t.Fatal(err)
	}
	if !hasher.Verify(hash, password) {
		t.Fatal("valid password did not verify")
	}
	if hasher.Verify(hash, password+"x") {
		t.Fatal("wrong password verified")
	}
	if hasher.Verify("", password) {
		t.Fatal("empty hash verified")
	}
	hasher.VerifyDummy(password)
}

func TestPasswordPolicy(t *testing.T) {
	hasher, err := NewPasswordHasher(4)
	if err != nil {
		t.Fatal(err)
	}
	for _, password := range []string{"short", strings.Repeat("a", 73)} {
		if _, err := hasher.Hash(password); !errors.Is(err, ErrWeakPassword) {
			t.Fatalf("Hash(%d bytes) error = %v, want ErrWeakPassword", len(password), err)
		}
	}
	if _, err := hasher.Hash(strings.Repeat("a", 12)); err != nil {
		t.Fatalf("12-byte password rejected: %v", err)
	}
}

func TestSecureEqual(t *testing.T) {
	if !SecureEqual("migue", "migue") {
		t.Fatal("equal strings differ")
	}
	if SecureEqual("migue", "migue2") || SecureEqual("", "x") {
		t.Fatal("different strings compare equal")
	}
}

func TestNewPasswordHasherRejectsInvalidCost(t *testing.T) {
	if _, err := NewPasswordHasher(99); err == nil {
		t.Fatal("invalid bcrypt cost accepted")
	}
}
