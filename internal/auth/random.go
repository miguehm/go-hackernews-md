package auth

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
)

const (
	sessionIDBytes = 16
	refreshBytes   = 32
)

func randomToken(reader io.Reader, n int) (string, error) {
	if reader == nil {
		reader = rand.Reader
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(reader, buf); err != nil {
		return "", fmt.Errorf("generate random token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func randomID(reader io.Reader, prefix string) (string, error) {
	token, err := randomToken(reader, sessionIDBytes)
	if err != nil {
		return "", err
	}
	return prefix + token, nil
}
