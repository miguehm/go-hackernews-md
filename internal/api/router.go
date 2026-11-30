package api

import (
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"hnmd/internal/auth"
	"hnmd/internal/shopping"
	"hnmd/internal/store"
	"hnmd/internal/todo"
)

// RouterDeps holds everything NewRouter needs to build the HTTP handler.
type RouterDeps struct {
	HN       *store.Store
	Todos    *todo.Store
	Shopping *shopping.Store

	APIKeys       []string
	ProtectHealth bool
	CORSOrigins   []string

	Auth               *auth.Service
	AuthTrustedProxies []netip.Prefix

	PublicBaseURL               string
	TodoAllowInsecureWrites     bool
	TodoLocation                *time.Location
	ShoppingAllowInsecureWrites bool
	ShoppingLocation            *time.Location

	Version string
	Logger  *slog.Logger
}

// NewRouter registers every route and wraps the mux in the middleware chain.
// With Auth set, protected routes accept a JWT and, while legacy APIKeys are
// configured, an API key too. Without Auth, APIKeys keeps the old behavior.
// CORS preflights are answered before auth.
func NewRouter(d RouterDeps) http.Handler {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	authEnabled := d.Auth != nil || len(d.APIKeys) > 0

	hn := New(d.HN, DefaultWarmupRetryAfter)
	todos := NewTodoHandlerWithLocation(d.Todos, d.PublicBaseURL, authEnabled || d.TodoAllowInsecureWrites, d.TodoLocation)
	shoppingHandler := NewShoppingHandlerWithLocation(d.Shopping, authEnabled || d.ShoppingAllowInsecureWrites, d.ShoppingLocation)
	status := NewStatusHandler(d.HN, d.Todos, d.Shopping, authEnabled, d.Version)
	authHandler := NewAuthHandler(d.Auth, len(d.APIKeys) > 0, d.AuthTrustedProxies)

	protect := func(h http.Handler) http.Handler { return h }
	if d.Auth != nil {
		protect = CombinedAuth(d.Auth, d.APIKeys)
	} else if len(d.APIKeys) > 0 {
		protect = BearerAPIKeyAuth(d.APIKeys)
	}

	mux := http.NewServeMux()
	// Public auth endpoints. Preflights still bypass them through CORS.
	mux.Handle("/v1/auth/config", http.HandlerFunc(authHandler.Config))
	mux.Handle("/v1/auth/login", http.HandlerFunc(authHandler.Login))
	mux.Handle("/v1/auth/refresh", http.HandlerFunc(authHandler.Refresh))
	mux.Handle("/v1/auth/logout", http.HandlerFunc(authHandler.Logout))

	routes := []struct {
		pattern string
		handler http.HandlerFunc
	}{
		{"/v1/auth/logout-all", authHandler.LogoutAll},
		{"/v1/auth/me", authHandler.Me},
		{"/v1/auth/devices", authHandler.Devices},
		{"/v1/auth/devices/{id}", authHandler.Device},
		{"/v1/status", status.ServeHTTP},
		{"/v1/top", hn.Index},
		{"/v1/articles/{itemId}", hn.Article},
		{"/top", hn.Top},
		{"/v1/todos", todos.Index},
		{"/v1/todos.md", todos.Markdown},
		{"/v1/todos/tags", todos.Tags},
		{"/v1/todos/tags/{tag}", todos.TagsMarkdown},
		{"/v1/todos/top", todos.Top},
		{"/v1/todos/tasks", todos.Tasks},
		{"/v1/todos/tasks/{id}", todos.Task},
		{"/v1/todos/tasks/{id}/move", todos.MoveTask},
		{"/v1/shopping", shoppingHandler.Index},
		{"/v1/shopping/tags", shoppingHandler.Tags},
		{"/v1/shopping/items", shoppingHandler.Items},
		{"/v1/shopping/items/bulk", shoppingHandler.ItemsBulk},
		{"/v1/shopping/items/{id}", shoppingHandler.Item},
		{"/v1/shopping/purchased", shoppingHandler.Purchased},
	}
	for _, route := range routes {
		mux.Handle(route.pattern, protect(route.handler))
	}

	var health http.Handler = http.HandlerFunc(healthHandler)
	// JWT mode leaves /health public: the distroless healthcheck cannot log in.
	// In dual mode with legacy keys, protect it with the API key as before.
	if d.ProtectHealth && len(d.APIKeys) > 0 {
		health = protect(health)
	}
	mux.Handle("/health", health)

	// Order matters: Recover wraps Gzip so a panic never leaves a partial
	// response; AccessLog sits outside Recover to log the resulting 500.
	return securityHeaders(RequestID(
		AccessLog(logger)(
			Recover(logger)(
				GzipMiddleware(CORS(d.CORSOrigins)(mux))))))
}

func healthHandler(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}
