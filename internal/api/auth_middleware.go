package api

import (
	"context"
	"errors"
	"net/http"

	"hnmd/internal/auth"
)

type authPrincipalKey struct{}

// PrincipalFrom returns the authenticated JWT principal stored by CombinedAuth.
// API key authentication has no principal.
func PrincipalFrom(ctx context.Context) (*auth.Principal, bool) {
	principal, ok := ctx.Value(authPrincipalKey{}).(*auth.Principal)
	return principal, ok
}

// CombinedAuth accepts a JWT or, while AUTH_MODE=dual, a legacy API key. JWT
// failures are reported as invalid_token/token_expired so clients know when to
// refresh; the API key fallback is only tried for an invalid JWT.
func CombinedAuth(service *auth.Service, keys []string) func(http.Handler) http.Handler {
	allowed := allowedKeyDigests(keys)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := bearerToken(r.Header.Get("Authorization"))
			if !ok {
				writeAuthError(w, http.StatusUnauthorized, "unauthorized", "Invalid or missing credentials")
				return
			}
			if service != nil {
				principal, err := service.Authenticate(token)
				if err == nil {
					ctx := context.WithValue(r.Context(), authPrincipalKey{}, principal)
					next.ServeHTTP(w, r.WithContext(ctx))
					return
				}
				if errors.Is(err, auth.ErrExpiredToken) {
					writeAuthError(w, http.StatusUnauthorized, "token_expired", "Access token expired")
					return
				}
			}
			if tokenMatchesAny(token, allowed) {
				next.ServeHTTP(w, r)
				return
			}
			writeAuthError(w, http.StatusUnauthorized, "invalid_token", "Invalid access token")
		})
	}
}

func writeAuthError(w http.ResponseWriter, status int, code, message string) {
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="hnmd", error="invalid_token"`)
	}
	writeError(w, status, code, message, "", nil)
}
