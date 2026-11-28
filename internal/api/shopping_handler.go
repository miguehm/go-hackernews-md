package api

import (
	"net/http"
	"regexp"
	"time"

	"hnmd/internal/shopping"
)

const (
	shoppingBodyMaxBytes  = 64 * 1024
	shoppingDefaultLimit  = 100
	shoppingMaxLimit      = 500
	shoppingMaxBulkCreate = 100
	shoppingMaxBulkUpdate = 200
)

var shoppingItemIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// ShoppingHandler serves the /v1/shopping* JSON endpoints. Its methods are
// split by concern: shopping_read.go (indexes), shopping_write.go (item writes
// and bulk operations), shopping_params.go (request parsing) and
// shopping_response.go (response writers).
type ShoppingHandler struct {
	store            *shopping.Store
	writesAllowed    bool
	maxIndexBytes    int
	maxBodyBytes     int64
	defaultLocation  *time.Location
	fallbackModified time.Time
	now              func() time.Time
}

func NewShoppingHandlerWithLocation(st *shopping.Store, writesAllowed bool, location *time.Location) *ShoppingHandler {
	if location == nil {
		location = time.UTC
	}
	return &ShoppingHandler{
		store:            st,
		writesAllowed:    writesAllowed,
		maxIndexBytes:    indexMaxBytes,
		maxBodyBytes:     shoppingBodyMaxBytes,
		defaultLocation:  location,
		fallbackModified: time.Now().UTC(),
		now:              time.Now,
	}
}

func (h *ShoppingHandler) requireWrites(w http.ResponseWriter) bool {
	if !h.writesAllowed {
		writeShoppingError(w, http.StatusForbidden, "forbidden", "Writes require API_KEYS or SHOPPING_ALLOW_INSECURE_WRITES=true", "", "")
		return false
	}
	return true
}

func (h *ShoppingHandler) nowTime() time.Time {
	if h.now == nil {
		return time.Now()
	}
	return h.now()
}

func (h *ShoppingHandler) nowRFC3339() string {
	return h.nowTime().UTC().Format(time.RFC3339)
}
