package config

import (
	"log/slog"
	"net/netip"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"hnmd/internal/auth"
)

func envFrom(m map[string]string) func(string) string {
	return func(key string) string { return m[key] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(envFrom(nil))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Config{
		Port:                       "8982",
		RefreshInterval:            30 * time.Minute,
		ScrapeTimeout:              10 * time.Second,
		HNTimeout:                  10 * time.Second,
		TopN:                       20,
		MaxConcurrency:             6,
		MaxBodySize:                5 * 1024 * 1024,
		CORSOrigins:                DefaultCORSOrigins,
		AuthMode:                   AuthModeLegacy,
		JWTIssuer:                  "hnmd",
		JWTAudience:                "hnmd",
		JWTAccessTTL:               time.Hour,
		JWTDeviceTTL:               2160 * time.Hour,
		AuthRefreshTTL:             720 * time.Hour,
		AuthWebRefreshTTL:          168 * time.Hour,
		AuthFile:                   filepath.Join("./data", "auth.json"),
		AuthMaxConcurrentPasswords: 4,
		DataDir:                    "./data",
		TodoFile:                   filepath.Join("./data", "todos.json"),
		TodoMaxTasks:               1000,
		TodoLocation:               time.UTC,
		ShoppingFile:               filepath.Join("./data", "shopping.json"),
		ShoppingMaxItems:           1000,
		ShoppingLocation:           time.UTC,
		LogLevel:                   slog.LevelInfo,
		LogFormat:                  "json",
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("cfg = %+v\nwant %+v", cfg, want)
	}
	if cfg.AuthEnabled() {
		t.Fatal("auth must be disabled without API_KEYS")
	}
}

func TestLoadOverrides(t *testing.T) {
	cfg, err := Load(envFrom(map[string]string{
		"PORT":                           "9000",
		"REFRESH_INTERVAL":               "5m",
		"SCRAPE_TIMEOUT":                 "3s",
		"HN_TIMEOUT":                     "2s",
		"TOP_N":                          "30",
		"MAX_CONCURRENCY":                "12",
		"API_KEYS":                       " k1 , ,k2 ",
		"PROTECT_HEALTH":                 "yes",
		"CORS_ORIGINS":                   "https://app.example",
		"DATA_DIR":                       "/data",
		"TODO_MAX_TASKS":                 "50",
		"TODO_ALLOW_INSECURE_WRITES":     "on",
		"TODO_TIMEZONE":                  "America/Mexico_City",
		"SHOPPING_MAX_ITEMS":             "75",
		"SHOPPING_ALLOW_INSECURE_WRITES": "yes",
		"SHOPPING_TIMEZONE":              "Europe/Madrid",
		"PUBLIC_BASE_URL":                "https://hnmd.example",
		"LOG_LEVEL":                      "debug",
		"LOG_FORMAT":                     "TEXT",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Port != "9000" || cfg.RefreshInterval != 5*time.Minute || cfg.ScrapeTimeout != 3*time.Second || cfg.HNTimeout != 2*time.Second {
		t.Fatalf("basic fields = %+v", cfg)
	}
	if cfg.TopN != 30 || cfg.MaxConcurrency != 12 || !cfg.ProtectHealth || !cfg.TodoAllowInsecureWrites || cfg.TodoMaxTasks != 50 {
		t.Fatalf("numeric/bool fields = %+v", cfg)
	}
	if !reflect.DeepEqual(cfg.APIKeys, []string{"k1", "k2"}) || !cfg.AuthEnabled() {
		t.Fatalf("APIKeys = %v", cfg.APIKeys)
	}
	if cfg.TodoFile != filepath.Join("/data", "todos.json") || cfg.TodoLocation.String() != "America/Mexico_City" {
		t.Fatalf("todo fields = %q, %v", cfg.TodoFile, cfg.TodoLocation)
	}
	if cfg.ShoppingFile != filepath.Join("/data", "shopping.json") || cfg.ShoppingMaxItems != 75 || !cfg.ShoppingAllowInsecureWrites || cfg.ShoppingLocation.String() != "Europe/Madrid" {
		t.Fatalf("shopping fields = %q, %d, %v, %v", cfg.ShoppingFile, cfg.ShoppingMaxItems, cfg.ShoppingAllowInsecureWrites, cfg.ShoppingLocation)
	}
	if cfg.LogLevel != slog.LevelDebug || cfg.LogFormat != "text" || len(cfg.Warnings) != 0 {
		t.Fatalf("log fields = %v %q, warnings %v", cfg.LogLevel, cfg.LogFormat, cfg.Warnings)
	}
}

func TestLoadJoinsAllErrors(t *testing.T) {
	_, err := Load(envFrom(map[string]string{
		"REFRESH_INTERVAL": "0s",
		"SCRAPE_TIMEOUT":   "abc",
		"HN_TIMEOUT":       "-1s",
		"TOP_N":            "0",
		"MAX_CONCURRENCY":  "1000",
		"LOG_LEVEL":        "loud",
		"LOG_FORMAT":       "xml",
	}))
	if err == nil {
		t.Fatal("want error")
	}
	for _, key := range []string{"REFRESH_INTERVAL", "SCRAPE_TIMEOUT", "HN_TIMEOUT", "TOP_N", "MAX_CONCURRENCY", "LOG_LEVEL", "LOG_FORMAT"} {
		if !strings.Contains(err.Error(), key) {
			t.Errorf("error does not mention %s:\n%v", key, err)
		}
	}
}

func TestLoadLenientValuesWarn(t *testing.T) {
	cfg, err := Load(envFrom(map[string]string{
		"TODO_MAX_TASKS": "lots",
		"PROTECT_HEALTH": "maybe",
		"TODO_TIMEZONE":  "Mars/Base",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.TodoMaxTasks != 1000 || cfg.ProtectHealth || cfg.TodoLocation != time.UTC {
		t.Fatalf("lenient defaults = %+v", cfg)
	}
	if len(cfg.Warnings) != 3 {
		t.Fatalf("warnings = %v, want 3", cfg.Warnings)
	}
}

func TestShoppingLenientFallbacks(t *testing.T) {
	cfg, err := Load(envFrom(map[string]string{
		"TODO_TIMEZONE":      "America/Mexico_City",
		"SHOPPING_TIMEZONE":  "Mars/Base",
		"SHOPPING_MAX_ITEMS": "lots",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ShoppingLocation.String() != "America/Mexico_City" || cfg.ShoppingMaxItems != 1000 {
		t.Fatalf("shopping fallbacks = %v, %d", cfg.ShoppingLocation, cfg.ShoppingMaxItems)
	}
	if len(cfg.Warnings) != 2 {
		t.Fatalf("warnings = %v, want 2", cfg.Warnings)
	}
}

func TestShoppingCurrencyIgnored(t *testing.T) {
	cfg, err := Load(envFrom(map[string]string{"SHOPPING_CURRENCY": "EUR"}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Warnings) != 1 || !strings.Contains(cfg.Warnings[0], "fixed to MXN") {
		t.Fatalf("warnings = %v", cfg.Warnings)
	}
}

func TestBooleanValues(t *testing.T) {
	for raw, want := range map[string]bool{"1": true, " TrUe ": true, "yes": true, "ON": true, "0": false, " false ": false, "No": false, "OFF": false} {
		cfg, err := Load(envFrom(map[string]string{"PROTECT_HEALTH": raw}))
		if err != nil || cfg.ProtectHealth != want || len(cfg.Warnings) != 0 {
			t.Errorf("PROTECT_HEALTH=%q: got %v (warnings %v, err %v), want %v", raw, cfg.ProtectHealth, cfg.Warnings, err, want)
		}
	}
}

func TestParseCORSOrigins(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{name: "unset uses defaults", raw: "", want: DefaultCORSOrigins},
		{name: "whitespace uses defaults", raw: "  ", want: DefaultCORSOrigins},
		{name: "wildcard only uses defaults", raw: "*", want: DefaultCORSOrigins},
		{name: "single", raw: "https://app.example", want: []string{"https://app.example"}},
		{name: "override with spaces, blanks and duplicates", raw: " web , , web , http://localhost:5173 ", want: []string{"web", "http://localhost:5173"}},
		{name: "wildcard is skipped", raw: " *, https://app.example ", want: []string{"https://app.example"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ParseCORSOrigins(tt.raw); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("ParseCORSOrigins(%q) = %v, want %v", tt.raw, got, tt.want)
			}
		})
	}
	got := ParseCORSOrigins("")
	got[0] = "mutated"
	if DefaultCORSOrigins[0] == "mutated" {
		t.Fatal("defaults must be copied")
	}
}

func TestParseList(t *testing.T) {
	if got := ParseList("   "); got != nil {
		t.Fatalf("ParseList(blank) = %v", got)
	}
	if got := ParseList(" a , ,b ,c "); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("ParseList = %v", got)
	}
}

func testPasswordHash(t *testing.T) string {
	t.Helper()
	hasher, err := auth.NewPasswordHasher(4)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := hasher.Hash("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	return hash
}

func TestAuthJWTConfig(t *testing.T) {
	secret := strings.Repeat("a", 32)
	oldSecret := strings.Repeat("b", 32)
	cfg, err := Load(envFrom(map[string]string{
		"AUTH_MODE":                     AuthModeJWT,
		"AUTH_USERNAME":                 "migue",
		"AUTH_PASSWORD_HASH":            testPasswordHash(t),
		"JWT_SECRET":                    secret,
		"JWT_SECRET_OLD":                oldSecret,
		"JWT_ISSUER":                    "hnmd-test",
		"JWT_AUDIENCE":                  "hnmd-test",
		"JWT_ACCESS_TTL":                "2h",
		"AUTH_REFRESH_TTL":              "48h",
		"AUTH_TRUSTED_PROXIES":          "127.0.0.1/32, 10.0.0.0/8",
		"AUTH_MAX_CONCURRENT_PASSWORDS": "8",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.JWTAvailable() || !cfg.AuthEnabled() || !cfg.AuthRequired() {
		t.Fatal("JWT auth must be enabled")
	}
	if len(cfg.JWTSecrets) != 2 || len(cfg.JWTSecrets[0]) != 32 || len(cfg.JWTSecrets[1]) != 32 {
		t.Fatalf("JWTSecrets = %v", cfg.JWTSecrets)
	}
	if cfg.JWTIssuer != "hnmd-test" || cfg.JWTAccessTTL != 2*time.Hour || cfg.AuthRefreshTTL != 48*time.Hour {
		t.Fatalf("JWT fields = %+v", cfg)
	}
	if !cfg.AuthTrustedProxies[0].Contains(netip.MustParseAddr("127.0.0.1")) ||
		!cfg.AuthTrustedProxies[1].Contains(netip.MustParseAddr("10.1.2.3")) {
		t.Fatalf("trusted proxies = %v", cfg.AuthTrustedProxies)
	}
	if cfg.AuthMaxConcurrentPasswords != 8 {
		t.Fatalf("max passwords = %d", cfg.AuthMaxConcurrentPasswords)
	}
}

func TestAuthDualAPIKeysOnly(t *testing.T) {
	cfg, err := Load(envFrom(map[string]string{
		"AUTH_MODE": AuthModeDual,
		"API_KEYS":  "k1",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.JWTAvailable() || !cfg.AuthEnabled() {
		t.Fatalf("JWT available = %v, auth = %v", cfg.JWTAvailable(), cfg.AuthEnabled())
	}
}

func TestAuthModeValidation(t *testing.T) {
	hash := testPasswordHash(t)
	secret := strings.Repeat("a", 32)
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{
			name: "invalid mode",
			env:  map[string]string{"AUTH_MODE": "oauth"},
			want: "AUTH_MODE",
		},
		{
			name: "jwt incomplete",
			env: map[string]string{
				"AUTH_MODE":          AuthModeJWT,
				"AUTH_USERNAME":      "migue",
				"AUTH_PASSWORD_HASH": hash,
			},
			want: "JWT_SECRET",
		},
		{
			name: "dual incomplete",
			env: map[string]string{
				"AUTH_MODE":     AuthModeDual,
				"API_KEYS":      "k1",
				"JWT_SECRET":    secret,
				"AUTH_USERNAME": "migue",
			},
			want: "AUTH_PASSWORD_HASH",
		},
		{
			name: "jwt with old secret only",
			env: map[string]string{
				"AUTH_MODE":          AuthModeJWT,
				"AUTH_USERNAME":      "migue",
				"AUTH_PASSWORD_HASH": hash,
				"JWT_SECRET_OLD":     secret,
			},
			want: "JWT_SECRET_OLD",
		},
		{
			name: "invalid password hash",
			env: map[string]string{
				"AUTH_MODE":          AuthModeJWT,
				"AUTH_USERNAME":      "migue",
				"AUTH_PASSWORD_HASH": "not-bcrypt",
				"JWT_SECRET":         secret,
			},
			want: "AUTH_PASSWORD_HASH",
		},
		{
			name: "invalid proxy",
			env: map[string]string{
				"AUTH_MODE":            AuthModeJWT,
				"AUTH_USERNAME":        "migue",
				"AUTH_PASSWORD_HASH":   hash,
				"JWT_SECRET":           secret,
				"AUTH_TRUSTED_PROXIES": "not-a-cidr",
			},
			want: "AUTH_TRUSTED_PROXIES",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(envFrom(tc.env))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load() error = %v, want mention of %s", err, tc.want)
			}
		})
	}
}

func TestAuthLegacyIgnoresJWT(t *testing.T) {
	cfg, err := Load(envFrom(map[string]string{
		"AUTH_MODE":          AuthModeLegacy,
		"API_KEYS":           "k1",
		"AUTH_USERNAME":      "migue",
		"AUTH_PASSWORD_HASH": testPasswordHash(t),
		"JWT_SECRET":         strings.Repeat("a", 32),
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.JWTAvailable() || !cfg.AuthEnabled() {
		t.Fatalf("legacy auth state = %+v", cfg)
	}
	if len(cfg.JWTSecrets) != 0 || cfg.AuthUsername != "" || cfg.AuthPasswordHash != "" {
		t.Fatalf("legacy kept JWT fields: %+v", cfg)
	}
	if len(cfg.Warnings) != 1 || !strings.Contains(cfg.Warnings[0], "AUTH_MODE=legacy") {
		t.Fatalf("warnings = %v", cfg.Warnings)
	}
}

func TestAuthJWTIgnoresAPIKeys(t *testing.T) {
	cfg, err := Load(envFrom(map[string]string{
		"AUTH_MODE":          AuthModeJWT,
		"AUTH_USERNAME":      "migue",
		"AUTH_PASSWORD_HASH": testPasswordHash(t),
		"JWT_SECRET":         strings.Repeat("a", 32),
		"API_KEYS":           "legacy",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.APIKeys) != 0 {
		t.Fatalf("API_KEYS kept in jwt mode: %v", cfg.APIKeys)
	}
	if len(cfg.Warnings) != 1 || !strings.Contains(cfg.Warnings[0], "ignores API_KEYS") {
		t.Fatalf("warnings = %v", cfg.Warnings)
	}
}
