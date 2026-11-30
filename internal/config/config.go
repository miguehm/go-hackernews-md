// Package config loads and validates the server configuration from
// environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hnmd/internal/auth"
)

const (
	// AuthModeLegacy keeps API key authentication only.
	AuthModeLegacy = "legacy"
	// AuthModeDual accepts JWT and, when configured, API keys.
	AuthModeDual = "dual"
	// AuthModeJWT accepts JWT only.
	AuthModeJWT = "jwt"
)

// DefaultCORSOrigins is the allowlist used when CORS_ORIGINS is not set.
var DefaultCORSOrigins = []string{
	"web",
	"http://localhost:5173",
	"https://localhost",
	"capacitor://localhost",
}

const (
	maxTopN           = 500 // HN /topstories returns at most 500 ids
	maxConcurrencyCap = 64
)

// Config is the fully validated server configuration.
type Config struct {
	Port string

	RefreshInterval time.Duration
	ScrapeTimeout   time.Duration
	HNTimeout       time.Duration
	TopN            int
	MaxConcurrency  int
	MaxBodySize     int64

	APIKeys       []string
	ProtectHealth bool
	CORSOrigins   []string

	AuthMode                   string
	AuthUsername               string
	AuthPasswordHash           string
	JWTSecrets                 [][]byte
	JWTIssuer                  string
	JWTAudience                string
	JWTAccessTTL               time.Duration
	JWTDeviceTTL               time.Duration
	AuthRefreshTTL             time.Duration
	AuthWebRefreshTTL          time.Duration
	AuthFile                   string
	AuthTrustedProxies         []netip.Prefix
	AuthMaxConcurrentPasswords int

	DataDir                     string
	TodoFile                    string
	TodoMaxTasks                int
	TodoAllowInsecureWrites     bool
	TodoLocation                *time.Location
	ShoppingFile                string
	ShoppingMaxItems            int
	ShoppingAllowInsecureWrites bool
	ShoppingLocation            *time.Location
	PublicBaseURL               string

	LogLevel  slog.Level
	LogFormat string

	// Warnings lists tolerated problems (a lenient variable fell back to its
	// default). They are returned instead of logged because the logger is
	// itself built from this configuration.
	Warnings []string
}

// JWTAvailable reports whether a complete JWT configuration is present.
func (c Config) JWTAvailable() bool {
	return c.AuthUsername != "" && c.AuthPasswordHash != "" && len(c.JWTSecrets) > 0
}

// AuthEnabled reports whether any authentication method is active.
func (c Config) AuthEnabled() bool { return c.JWTAvailable() || len(c.APIKeys) > 0 }

// AuthRequired is an explicit alias for AuthEnabled used by callers that care
// about access control rather than the configured method.
func (c Config) AuthRequired() bool { return c.AuthEnabled() }

type loader struct {
	getenv   func(string) string
	errs     []error
	warnings []string
}

// Load reads the configuration through getenv (os.Getenv in production).
// Every invalid strict variable is reported, joined into one error.
func Load(getenv func(string) string) (Config, error) {
	l := &loader{getenv: getenv}
	cfg := Config{
		Port:                        l.str("PORT", "8982"),
		RefreshInterval:             l.duration("REFRESH_INTERVAL", "30m"),
		ScrapeTimeout:               l.duration("SCRAPE_TIMEOUT", "10s"),
		HNTimeout:                   l.duration("HN_TIMEOUT", "10s"),
		TopN:                        l.intRange("TOP_N", 20, 1, maxTopN),
		MaxConcurrency:              l.intRange("MAX_CONCURRENCY", 6, 1, maxConcurrencyCap),
		MaxBodySize:                 5 * 1024 * 1024,
		APIKeys:                     ParseList(l.getenv("API_KEYS")),
		ProtectHealth:               l.boolean("PROTECT_HEALTH", false),
		CORSOrigins:                 ParseCORSOrigins(l.getenv("CORS_ORIGINS")),
		AuthMode:                    l.authMode("AUTH_MODE", AuthModeLegacy),
		AuthUsername:                strings.TrimSpace(l.getenv("AUTH_USERNAME")),
		AuthPasswordHash:            strings.TrimSpace(l.getenv("AUTH_PASSWORD_HASH")),
		JWTIssuer:                   l.str("JWT_ISSUER", "hnmd"),
		JWTAudience:                 l.str("JWT_AUDIENCE", "hnmd"),
		JWTAccessTTL:                l.duration("JWT_ACCESS_TTL", "1h"),
		JWTDeviceTTL:                l.duration("JWT_DEVICE_TTL", "2160h"),
		AuthRefreshTTL:              l.duration("AUTH_REFRESH_TTL", "720h"),
		AuthWebRefreshTTL:           l.duration("AUTH_WEB_REFRESH_TTL", "168h"),
		AuthTrustedProxies:          l.prefixes("AUTH_TRUSTED_PROXIES"),
		AuthMaxConcurrentPasswords:  l.intRange("AUTH_MAX_CONCURRENT_PASSWORDS", 4, 1, 64),
		DataDir:                     l.str("DATA_DIR", "./data"),
		TodoMaxTasks:                l.lenientInt("TODO_MAX_TASKS", 1000),
		TodoAllowInsecureWrites:     l.boolean("TODO_ALLOW_INSECURE_WRITES", false),
		TodoLocation:                l.location("TODO_TIMEZONE"),
		ShoppingMaxItems:            l.lenientInt("SHOPPING_MAX_ITEMS", 1000),
		ShoppingAllowInsecureWrites: l.boolean("SHOPPING_ALLOW_INSECURE_WRITES", false),
		PublicBaseURL:               l.getenv("PUBLIC_BASE_URL"),
		LogLevel:                    l.logLevel("LOG_LEVEL"),
		LogFormat:                   l.logFormat("LOG_FORMAT"),
	}
	cfg.TodoFile = l.str("TODO_FILE", filepath.Join(cfg.DataDir, "todos.json"))
	cfg.ShoppingFile = l.str("SHOPPING_FILE", filepath.Join(cfg.DataDir, "shopping.json"))
	cfg.ShoppingLocation = l.locationFallback("SHOPPING_TIMEZONE", cfg.TodoLocation)
	cfg.AuthFile = l.str("AUTH_FILE", filepath.Join(cfg.DataDir, "auth.json"))
	if strings.TrimSpace(l.getenv("SHOPPING_CURRENCY")) != "" {
		l.warn("SHOPPING_CURRENCY is ignored; shopping currency is fixed to MXN")
	}

	// JWT secrets are parsed before validating the auth mode so a malformed
	// secret is reported together with the rest of the configuration errors.
	jwtSecret := strings.TrimSpace(l.getenv("JWT_SECRET"))
	jwtSecretOld := strings.TrimSpace(l.getenv("JWT_SECRET_OLD"))
	if jwtSecret != "" {
		secret, err := auth.ParseSecret(jwtSecret)
		if err != nil {
			l.fail("invalid JWT_SECRET: %v", err)
		} else {
			cfg.JWTSecrets = append(cfg.JWTSecrets, secret)
		}
	}
	if jwtSecretOld != "" {
		secret, err := auth.ParseSecret(jwtSecretOld)
		if err != nil {
			l.fail("invalid JWT_SECRET_OLD: %v", err)
		} else {
			cfg.JWTSecrets = append(cfg.JWTSecrets, secret)
		}
	}
	if cfg.AuthPasswordHash != "" {
		if err := auth.ValidatePasswordHash(cfg.AuthPasswordHash); err != nil {
			l.fail("invalid AUTH_PASSWORD_HASH: %v", err)
		}
	}
	l.validateAuthMode(&cfg, jwtSecret, jwtSecretOld)
	cfg.Warnings = l.warnings
	if len(l.errs) > 0 {
		return Config{}, errors.Join(l.errs...)
	}
	return cfg, nil
}

func (l *loader) authMode(key, def string) string {
	raw := strings.ToLower(strings.TrimSpace(l.getenv(key)))
	if raw == "" {
		return def
	}
	switch raw {
	case AuthModeLegacy, AuthModeDual, AuthModeJWT:
		return raw
	default:
		l.fail("invalid %s %q: want legacy, dual or jwt", key, raw)
		return def
	}
}

func (l *loader) prefixes(key string) []netip.Prefix {
	raw := strings.TrimSpace(l.getenv(key))
	if raw == "" {
		return nil
	}
	var out []netip.Prefix
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if prefix, err := netip.ParsePrefix(part); err == nil {
			out = append(out, prefix)
			continue
		}
		if addr, err := netip.ParseAddr(part); err == nil {
			out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
			continue
		}
		l.fail("invalid %s entry %q: want CIDR or IP", key, part)
	}
	return out
}

func (l *loader) validateAuthMode(cfg *Config, jwtSecret, jwtSecretOld string) {
	jwtConfigured := cfg.AuthUsername != "" || cfg.AuthPasswordHash != "" || len(cfg.JWTSecrets) > 0
	switch cfg.AuthMode {
	case AuthModeLegacy:
		if jwtConfigured {
			l.warn("AUTH_MODE=legacy ignores AUTH_USERNAME, AUTH_PASSWORD_HASH and JWT_*")
		}
		cfg.AuthUsername = ""
		cfg.AuthPasswordHash = ""
		cfg.JWTSecrets = nil
	case AuthModeDual:
		if !jwtConfigured {
			if len(cfg.APIKeys) == 0 {
				l.fail("AUTH_MODE=dual requires API_KEYS or a complete JWT configuration")
			}
			return
		}
		if cfg.AuthUsername == "" || cfg.AuthPasswordHash == "" || len(cfg.JWTSecrets) == 0 {
			l.fail("AUTH_MODE=dual requires AUTH_USERNAME, AUTH_PASSWORD_HASH and JWT_SECRET together")
		}
		if jwtSecretOld != "" && jwtSecret == "" {
			l.fail("JWT_SECRET_OLD requires JWT_SECRET")
		}
	case AuthModeJWT:
		if len(cfg.APIKeys) > 0 {
			l.warn("AUTH_MODE=jwt ignores API_KEYS")
			cfg.APIKeys = nil
		}
		if cfg.AuthUsername == "" || cfg.AuthPasswordHash == "" || len(cfg.JWTSecrets) == 0 {
			l.fail("AUTH_MODE=jwt requires AUTH_USERNAME, AUTH_PASSWORD_HASH and JWT_SECRET")
		}
		if jwtSecretOld != "" && jwtSecret == "" {
			l.fail("JWT_SECRET_OLD requires JWT_SECRET")
		}
	}
}

func (l *loader) str(key, def string) string {
	if v := l.getenv(key); v != "" {
		return v
	}
	return def
}

func (l *loader) fail(format string, args ...any) {
	l.errs = append(l.errs, fmt.Errorf(format, args...))
}

func (l *loader) warn(format string, args ...any) {
	l.warnings = append(l.warnings, fmt.Sprintf(format, args...))
}

// duration requires a strictly positive value: zero would disable HTTP
// client timeouts or panic the refresh ticker.
func (l *loader) duration(key, def string) time.Duration {
	raw := strings.TrimSpace(l.str(key, def))
	d, err := time.ParseDuration(raw)
	if err != nil {
		l.fail("invalid %s %q: %w", key, raw, err)
		return 0
	}
	if d <= 0 {
		l.fail("invalid %s %q: must be greater than zero", key, raw)
		return 0
	}
	return d
}

func (l *loader) intRange(key string, def, minimum, maximum int) int {
	raw := strings.TrimSpace(l.getenv(key))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < minimum || n > maximum {
		l.fail("invalid %s %q: must be an integer between %d and %d", key, raw, minimum, maximum)
		return def
	}
	return n
}

// lenientInt keeps the historical behavior: an invalid value falls back to
// the default with a warning instead of aborting startup.
func (l *loader) lenientInt(key string, def int) int {
	raw := strings.TrimSpace(l.getenv(key))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		l.warn("invalid %s %q, using %d", key, raw, def)
		return def
	}
	return n
}

func (l *loader) boolean(key string, def bool) bool {
	raw := l.getenv(key)
	if raw == "" {
		return def
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		l.warn("invalid %s %q, using %t", key, raw, def)
		return def
	}
}

func (l *loader) location(key string) *time.Location {
	raw := strings.TrimSpace(l.getenv(key))
	if raw == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(raw)
	if err != nil {
		l.warn("invalid %s %q (%v), using UTC", key, raw, err)
		return time.UTC
	}
	return loc
}

func (l *loader) locationFallback(key string, fallback *time.Location) *time.Location {
	if fallback == nil {
		fallback = time.UTC
	}
	raw := strings.TrimSpace(l.getenv(key))
	if raw == "" {
		return fallback
	}
	loc, err := time.LoadLocation(raw)
	if err != nil {
		l.warn("invalid %s %q (%v), using %s", key, raw, err, fallback.String())
		return fallback
	}
	return loc
}

func (l *loader) logLevel(key string) slog.Level {
	raw := strings.TrimSpace(l.getenv(key))
	var lvl slog.Level
	if raw == "" {
		return lvl
	}
	if err := lvl.UnmarshalText([]byte(raw)); err != nil {
		l.fail("invalid %s %q: want debug, info, warn or error", key, raw)
	}
	return lvl
}

func (l *loader) logFormat(key string) string {
	switch raw := strings.ToLower(strings.TrimSpace(l.getenv(key))); raw {
	case "", "json":
		return "json"
	case "text":
		return "text"
	default:
		l.fail("invalid %s %q: want json or text", key, raw)
		return "json"
	}
}

// ParseList splits a comma-separated value, trimming blanks.
func ParseList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// ParseCORSOrigins parses CORS_ORIGINS. It deduplicates, drops "*" and falls
// back to DefaultCORSOrigins when nothing usable remains.
func ParseCORSOrigins(raw string) []string {
	seen := make(map[string]bool)
	var origins []string
	for _, origin := range ParseList(raw) {
		if origin == "*" || seen[origin] {
			continue
		}
		seen[origin] = true
		origins = append(origins, origin)
	}
	if len(origins) == 0 {
		return append([]string(nil), DefaultCORSOrigins...)
	}
	return origins
}
