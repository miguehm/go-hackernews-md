package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"
)

// BearerAPIKeyAuth returns middleware that requires Authorization: Bearer <key>.
// Keys are compared in constant time (via SHA-256 digests) to avoid timing and length leaks.
// If keys is empty, all requests are rejected as unauthorized.
func BearerAPIKeyAuth(keys []string) func(http.Handler) http.Handler {
	allowed := allowedKeyDigests(keys)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := bearerToken(r.Header.Get("Authorization"))
			if !ok || !tokenMatchesAny(token, allowed) {
				writeUnauthorized(w)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func allowedKeyDigests(keys []string) [][32]byte {
	allowed := make([][32]byte, 0, len(keys))
	for _, key := range keys {
		allowed = append(allowed, sha256.Sum256([]byte(key)))
	}
	return allowed
}

func bearerToken(header string) (string, bool) {
	if header == "" {
		return "", false
	}
	const prefix = "Bearer "
	if len(header) < len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return "", false
	}
	token := strings.TrimSpace(header[len(prefix):])
	if token == "" || strings.ContainsAny(token, " \t") {
		return "", false
	}
	return token, true
}

func tokenMatchesAny(token string, allowed [][32]byte) bool {
	if len(allowed) == 0 {
		return false
	}
	sum := sha256.Sum256([]byte(token))
	match := 0
	for _, a := range allowed {
		if subtle.ConstantTimeCompare(sum[:], a[:]) == 1 {
			match = 1
		}
	}
	return match == 1
}

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or missing API key", "", nil)
}
