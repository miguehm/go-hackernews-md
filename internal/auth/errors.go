// Package auth implements password verification, JWT issuing/validation and
// persistent sessions for hnmd.
package auth

import "errors"

var (
	// ErrInvalidCredentials is returned for a wrong username or password. The
	// caller must not reveal which one failed.
	ErrInvalidCredentials = errors.New("invalid credentials")

	// ErrInvalidToken is returned for a malformed, revoked or otherwise
	// unacceptable token.
	ErrInvalidToken = errors.New("invalid token")

	// ErrExpiredToken is returned when a JWT is structurally valid but its
	// exp claim has passed.
	ErrExpiredToken = errors.New("token expired")

	// ErrDeviceNameRequired is returned when a device login lacks a name.
	ErrDeviceNameRequired = errors.New("device name required")

	// ErrInvalidDeviceName is returned when a device name is too long.
	ErrInvalidDeviceName = errors.New("invalid device name")

	// ErrSessionNotFound is returned when a session id does not exist.
	ErrSessionNotFound = errors.New("session not found")

	// ErrTooManySessions is returned when the active session limit is reached.
	ErrTooManySessions = errors.New("too many sessions")

	// ErrInvalidConfig is returned when the auth service is misconfigured.
	ErrInvalidConfig = errors.New("invalid auth config")

	// ErrWeakPassword is returned when a password does not meet the policy.
	ErrWeakPassword = errors.New("password must be between 12 and 72 bytes")
)
