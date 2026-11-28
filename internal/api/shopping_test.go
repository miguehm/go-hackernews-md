package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hnmd/internal/shopping"
	"hnmd/internal/store"
)

func newShoppingRouter(t *testing.T, writes bool, apiKeys []string) (*shopping.Store, http.Handler) {
	t.Helper()
	st, err := shopping.NewStore(filepath.Join(t.TempDir(), "shopping.json"), 1000, "EUR")
	if err != nil {
		t.Fatal(err)
	}
	h := NewRouter(RouterDeps{
		HN:                          store.New(),
		Shopping:                    st,
		APIKeys:                     apiKeys,
		ShoppingAllowInsecureWrites: writes,
		ShoppingLocation:            testLocation(t, "Europe/Madrid"),
		Logger:                      slog.New(slog.NewJSONHandler(io.Discard, nil)),
	})
	return st, h
}

func testLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	location, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return location
}

type testRequest struct {
	method  string
	path    string
	body    string
	headers map[string]string
}

func doShoppingRequest(t *testing.T, h http.Handler, req testRequest) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if req.body != "" {
		body = strings.NewReader(req.body)
	}
	r := httptest.NewRequest(req.method, req.path, body)
	for key, value := range req.headers {
		r.Header.Set(key, value)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, r)
	return rr
}

func jsonHeaders() map[string]string {
	return map[string]string{"Content-Type": "application/json"}
}

func TestShoppingCRUDAndIdempotency(t *testing.T) {
	_, h := newShoppingRouter(t, true, nil)

	created := doShoppingRequest(t, h, testRequest{
		method:  http.MethodPost,
		path:    "/v1/shopping/items",
		body:    `{"id":"s1","text":"Leche entera #frescos #urgente","quantity":2,"unit":"l","price_minor":240,"details":"Llamar antes","due_date":"2026-12-01"}`,
		headers: jsonHeaders(),
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", created.Code, created.Body)
	}
	if got := created.Header().Get("Location"); got != "/v1/shopping/items/s1" {
		t.Fatalf("Location = %q", got)
	}
	if got := created.Header().Get("ETag"); got != `"1"` {
		t.Fatalf("ETag = %q", got)
	}
	if got := created.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	var item shopping.Item
	if err := json.NewDecoder(created.Body).Decode(&item); err != nil {
		t.Fatal(err)
	}
	if item.Title != "Leche entera" || len(item.Tags) != 2 || item.Tags[0] != "frescos" || item.Currency != "EUR" || item.Purchased || item.PurchasedAt != nil {
		t.Fatalf("item = %+v", item)
	}

	retry := doShoppingRequest(t, h, testRequest{
		method:  http.MethodPost,
		path:    "/v1/shopping/items",
		body:    `{"id":"s1","text":"Otra cosa"}`,
		headers: jsonHeaders(),
	})
	if retry.Code != http.StatusOK {
		t.Fatalf("retry status = %d, body = %s", retry.Code, retry.Body)
	}
	var retried shopping.Item
	if err := json.NewDecoder(retry.Body).Decode(&retried); err != nil {
		t.Fatal(err)
	}
	if retried.Title != "Leche entera" || retried.Revision != 1 {
		t.Fatalf("retry changed item: %+v", retried)
	}

	if rr := doShoppingRequest(t, h, testRequest{method: http.MethodGet, path: "/v1/shopping/items/s1"}); rr.Code != http.StatusOK {
		t.Fatalf("get status = %d", rr.Code)
	}

	noMatch := doShoppingRequest(t, h, testRequest{
		method: http.MethodPatch, path: "/v1/shopping/items/s1", body: `{"purchased":true}`, headers: jsonHeaders(),
	})
	if noMatch.Code != http.StatusPreconditionRequired {
		t.Fatalf("patch without If-Match = %d", noMatch.Code)
	}

	stale := doShoppingRequest(t, h, testRequest{
		method: http.MethodPatch, path: "/v1/shopping/items/s1", body: `{"purchased":true}`,
		headers: map[string]string{"Content-Type": "application/json", "If-Match": `"9"`},
	})
	if stale.Code != http.StatusPreconditionFailed || stale.Header().Get("ETag") != `"1"` {
		t.Fatalf("stale = %d, ETag = %q, body = %s", stale.Code, stale.Header().Get("ETag"), stale.Body)
	}

	patched := doShoppingRequest(t, h, testRequest{
		method: http.MethodPatch, path: "/v1/shopping/items/s1",
		body:    `{"purchased":true,"quantity":3,"unit":null,"price_minor":null,"due_date":null}`,
		headers: map[string]string{"Content-Type": "application/json", "If-Match": `"1"`},
	})
	if patched.Code != http.StatusOK {
		t.Fatalf("patch = %d, body = %s", patched.Code, patched.Body)
	}
	var updated shopping.Item
	if err := json.NewDecoder(patched.Body).Decode(&updated); err != nil {
		t.Fatal(err)
	}
	if updated.Revision != 2 || !updated.Purchased || updated.PurchasedAt == nil || updated.Quantity != 3 || updated.Unit != nil || updated.PriceMinor != nil || updated.DueDate != nil {
		t.Fatalf("updated = %+v", updated)
	}

	unpurchased := doShoppingRequest(t, h, testRequest{
		method: http.MethodPatch, path: "/v1/shopping/items/s1", body: `{"purchased":false}`,
		headers: map[string]string{"Content-Type": "application/json", "If-Match": `"2"`},
	})
	if unpurchased.Code != http.StatusOK {
		t.Fatalf("unpurchase = %d, body = %s", unpurchased.Code, unpurchased.Body)
	}
	var pending shopping.Item
	if err := json.NewDecoder(unpurchased.Body).Decode(&pending); err != nil {
		t.Fatal(err)
	}
	if pending.Revision != 3 || pending.Purchased || pending.PurchasedAt != nil {
		t.Fatalf("pending = %+v", pending)
	}

	deleteNoMatch := doShoppingRequest(t, h, testRequest{method: http.MethodDelete, path: "/v1/shopping/items/s1"})
	if deleteNoMatch.Code != http.StatusPreconditionRequired {
		t.Fatalf("delete without If-Match = %d", deleteNoMatch.Code)
	}
	deleteStale := doShoppingRequest(t, h, testRequest{
		method: http.MethodDelete, path: "/v1/shopping/items/s1", headers: map[string]string{"If-Match": `"2"`},
	})
	if deleteStale.Code != http.StatusPreconditionFailed {
		t.Fatalf("delete stale = %d", deleteStale.Code)
	}
	deleteOK := doShoppingRequest(t, h, testRequest{
		method: http.MethodDelete, path: "/v1/shopping/items/s1", headers: map[string]string{"If-Match": `"3"`},
	})
	if deleteOK.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", deleteOK.Code)
	}
	deleteAgain := doShoppingRequest(t, h, testRequest{
		method: http.MethodDelete, path: "/v1/shopping/items/s1", headers: map[string]string{"If-Match": "*"},
	})
	if deleteAgain.Code != http.StatusNoContent {
		t.Fatalf("delete again = %d", deleteAgain.Code)
	}
}

func TestShoppingBulkOperations(t *testing.T) {
	st, h := newShoppingRouter(t, true, nil)

	create := doShoppingRequest(t, h, testRequest{
		method: http.MethodPost, path: "/v1/shopping/items/bulk",
		body:    `{"items":[{"id":"b1","text":"Detergente #limpieza","price_minor":899},{"id":"b2","text":"Pilas AAA"}]}`,
		headers: jsonHeaders(),
	})
	if create.Code != http.StatusOK {
		t.Fatalf("bulk create = %d, body = %s", create.Code, create.Body)
	}
	var createResp struct {
		CreatedCount  int             `json:"created_count"`
		ExistingCount int             `json:"existing_count"`
		Items         []shopping.Item `json:"items"`
	}
	if err := json.NewDecoder(create.Body).Decode(&createResp); err != nil {
		t.Fatal(err)
	}
	if createResp.CreatedCount != 2 || createResp.ExistingCount != 0 || createResp.Items[0].ID != "b1" || createResp.Items[1].ID != "b2" {
		t.Fatalf("bulk create = %+v", createResp)
	}

	retry := doShoppingRequest(t, h, testRequest{
		method: http.MethodPost, path: "/v1/shopping/items/bulk",
		body:    `{"items":[{"id":"b1","text":"Detergente #limpieza"},{"id":"b3","text":"Nuevo"}]}`,
		headers: jsonHeaders(),
	})
	var retryResp struct {
		CreatedCount  int             `json:"created_count"`
		ExistingCount int             `json:"existing_count"`
		Items         []shopping.Item `json:"items"`
	}
	if err := json.NewDecoder(retry.Body).Decode(&retryResp); err != nil {
		t.Fatal(err)
	}
	if retry.Code != http.StatusOK || retryResp.CreatedCount != 1 || retryResp.ExistingCount != 1 || retryResp.Items[0].ID != "b1" || retryResp.Items[1].ID != "b3" {
		t.Fatalf("bulk retry = %d %+v", retry.Code, retryResp)
	}

	before := st.Count()
	invalid := doShoppingRequest(t, h, testRequest{
		method: http.MethodPost, path: "/v1/shopping/items/bulk",
		body:    `{"items":[{"id":"x1","text":"Valido"},{"id":"x2","text":""}]}`,
		headers: jsonHeaders(),
	})
	if invalid.Code != http.StatusBadRequest || !strings.Contains(invalid.Body.String(), `"field":"items[1].text"`) {
		t.Fatalf("invalid bulk = %d, body = %s", invalid.Code, invalid.Body)
	}
	if st.Count() != before {
		t.Fatalf("invalid bulk partially wrote: %d -> %d", before, st.Count())
	}

	duplicate := doShoppingRequest(t, h, testRequest{
		method: http.MethodPost, path: "/v1/shopping/items/bulk",
		body:    `{"items":[{"id":"x","text":"A"},{"id":"x","text":"B"}]}`,
		headers: jsonHeaders(),
	})
	if duplicate.Code != http.StatusBadRequest || !strings.Contains(duplicate.Body.String(), `"field":"items[1].id"`) {
		t.Fatalf("duplicate bulk = %d, body = %s", duplicate.Code, duplicate.Body)
	}

	update := doShoppingRequest(t, h, testRequest{
		method: http.MethodPatch, path: "/v1/shopping/items/bulk",
		body:    `{"ids":["b1","b2","missing"],"purchased":true}`,
		headers: jsonHeaders(),
	})
	if update.Code != http.StatusOK {
		t.Fatalf("bulk update = %d, body = %s", update.Code, update.Body)
	}
	var updateResp struct {
		Updated   []string `json:"updated"`
		Unchanged []string `json:"unchanged"`
		NotFound  []string `json:"not_found"`
	}
	if err := json.NewDecoder(update.Body).Decode(&updateResp); err != nil {
		t.Fatal(err)
	}
	if len(updateResp.Updated) != 2 || len(updateResp.Unchanged) != 0 || len(updateResp.NotFound) != 1 {
		t.Fatalf("bulk update = %+v", updateResp)
	}

	again := doShoppingRequest(t, h, testRequest{
		method: http.MethodPatch, path: "/v1/shopping/items/bulk",
		body:    `{"ids":["b1","b2"],"purchased":true}`,
		headers: jsonHeaders(),
	})
	var againResp struct {
		Updated   []string `json:"updated"`
		Unchanged []string `json:"unchanged"`
	}
	if err := json.NewDecoder(again.Body).Decode(&againResp); err != nil {
		t.Fatal(err)
	}
	if again.Code != http.StatusOK || len(againResp.Updated) != 0 || len(againResp.Unchanged) != 2 {
		t.Fatalf("bulk idempotent = %d %+v", again.Code, againResp)
	}

	missingPurchased := doShoppingRequest(t, h, testRequest{
		method: http.MethodPatch, path: "/v1/shopping/items/bulk",
		body:    `{"ids":["b1"]}`,
		headers: jsonHeaders(),
	})
	if missingPurchased.Code != http.StatusBadRequest || !strings.Contains(missingPurchased.Body.String(), `"field":"purchased"`) {
		t.Fatalf("missing purchased = %d, body = %s", missingPurchased.Code, missingPurchased.Body)
	}

	clearResp := doShoppingRequest(t, h, testRequest{method: http.MethodDelete, path: "/v1/shopping/purchased"})
	var clearBody struct {
		DeletedCount int `json:"deleted_count"`
	}
	if err := json.NewDecoder(clearResp.Body).Decode(&clearBody); err != nil {
		t.Fatal(err)
	}
	if clearResp.Code != http.StatusOK || clearBody.DeletedCount != 2 {
		t.Fatalf("clear = %d %+v", clearResp.Code, clearBody)
	}
	clearAgain := doShoppingRequest(t, h, testRequest{method: http.MethodDelete, path: "/v1/shopping/purchased"})
	if clearAgain.Code != http.StatusOK || !strings.Contains(clearAgain.Body.String(), `"deleted_count":0`) {
		t.Fatalf("clear again = %d, body = %s", clearAgain.Code, clearAgain.Body)
	}
	if _, ok := st.Get("b3"); !ok {
		t.Fatal("open item b3 should remain")
	}
}

func TestShoppingWritesForbiddenAndAuth(t *testing.T) {
	_, forbidden := newShoppingRouter(t, false, nil)
	rr := doShoppingRequest(t, forbidden, testRequest{method: http.MethodPost, path: "/v1/shopping/items", body: `{"text":"Leche"}`, headers: jsonHeaders()})
	if rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), "SHOPPING_ALLOW_INSECURE_WRITES") {
		t.Fatalf("forbidden = %d, body = %s", rr.Code, rr.Body)
	}

	_, authRouter := newShoppingRouter(t, false, []string{"secret"})
	noKey := doShoppingRequest(t, authRouter, testRequest{method: http.MethodPost, path: "/v1/shopping/items", body: `{"text":"Leche"}`, headers: jsonHeaders()})
	if noKey.Code != http.StatusUnauthorized {
		t.Fatalf("no key = %d", noKey.Code)
	}
	withKey := doShoppingRequest(t, authRouter, testRequest{
		method: http.MethodPost, path: "/v1/shopping/items", body: `{"text":"Leche"}`,
		headers: map[string]string{"Content-Type": "application/json", "Authorization": "Bearer secret"},
	})
	if withKey.Code != http.StatusCreated {
		t.Fatalf("with key = %d, body = %s", withKey.Code, withKey.Body)
	}
}

func TestShoppingPatchTags(t *testing.T) {
	_, h := newShoppingRouter(t, true, nil)
	rr := doShoppingRequest(t, h, testRequest{
		method: http.MethodPost, path: "/v1/shopping/items",
		body: `{"id":"s2","text":"Pan #casa #urgente"}`, headers: jsonHeaders(),
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create = %d, body = %s", rr.Code, rr.Body)
	}

	merge := doShoppingRequest(t, h, testRequest{
		method: http.MethodPatch, path: "/v1/shopping/items/s2", body: `{"text":"Pan integral #nuevo"}`,
		headers: map[string]string{"Content-Type": "application/json", "If-Match": `"1"`},
	})
	var merged shopping.Item
	if err := json.NewDecoder(merge.Body).Decode(&merged); err != nil {
		t.Fatal(err)
	}
	if merge.Code != http.StatusOK || merged.Title != "Pan integral" || len(merged.Tags) != 3 {
		t.Fatalf("merge = %d %+v", merge.Code, merged)
	}

	replace := doShoppingRequest(t, h, testRequest{
		method: http.MethodPatch, path: "/v1/shopping/items/s2", body: `{"text":"Pan #ignorado","tags":[]}`,
		headers: map[string]string{"Content-Type": "application/json", "If-Match": `"2"`},
	})
	var replaced shopping.Item
	if err := json.NewDecoder(replace.Body).Decode(&replaced); err != nil {
		t.Fatal(err)
	}
	if replace.Code != http.StatusOK || replaced.Title != "Pan" || len(replaced.Tags) != 0 {
		t.Fatalf("replace = %d %+v", replace.Code, replaced)
	}
}

func TestShoppingPagination(t *testing.T) {
	_, h := newShoppingRouter(t, true, nil)
	for _, body := range []string{
		`{"id":"p1","text":"Uno #a"}`,
		`{"id":"p2","text":"Dos #a"}`,
		`{"id":"p3","text":"Tres #b"}`,
	} {
		rr := doShoppingRequest(t, h, testRequest{method: http.MethodPost, path: "/v1/shopping/items", body: body, headers: jsonHeaders()})
		if rr.Code != http.StatusCreated {
			t.Fatalf("create = %d, body = %s", rr.Code, rr.Body)
		}
	}
	first := doShoppingRequest(t, h, testRequest{method: http.MethodGet, path: "/v1/shopping?status=all&limit=1"})
	var page struct {
		Offset     int             `json:"offset"`
		Limit      int             `json:"limit"`
		HasMore    bool            `json:"has_more"`
		NextOffset *int            `json:"next_offset"`
		Items      []shopping.Item `json:"items"`
	}
	if err := json.NewDecoder(first.Body).Decode(&page); err != nil {
		t.Fatal(err)
	}
	if first.Code != http.StatusOK || len(page.Items) != 1 || !page.HasMore || page.NextOffset == nil || *page.NextOffset != 1 {
		t.Fatalf("first page = %d %+v", first.Code, page)
	}
	second := doShoppingRequest(t, h, testRequest{method: http.MethodGet, path: "/v1/shopping?status=all&limit=1&offset=1"})
	if second.Code != http.StatusOK || second.Header().Get("ETag") == first.Header().Get("ETag") {
		t.Fatalf("second page = %d, ETag = %q", second.Code, second.Header().Get("ETag"))
	}
}

func TestShoppingPresentationRoutesRemoved(t *testing.T) {
	_, h := newShoppingRouter(t, true, nil)
	for _, path := range []string{
		"/v1/shopping.md",
		"/v1/shopping/tags/frescos.md",
		"/v1/shopping/top?tags=true",
	} {
		rr := doShoppingRequest(t, h, testRequest{method: http.MethodGet, path: path})
		if rr.Code != http.StatusNotFound {
			t.Fatalf("%s = %d, want 404", path, rr.Code)
		}
	}
}

func TestShoppingStatusCount(t *testing.T) {
	st, err := shopping.NewStore(filepath.Join(t.TempDir(), "shopping.json"), 10, "EUR")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(shopping.Item{ID: "a", Title: "A", Tags: []string{}, Quantity: 1, Currency: "EUR", CreatedAt: "2026-11-28T09:00:00Z", UpdatedAt: "2026-11-28T09:00:00Z", Revision: 1}); err != nil {
		t.Fatal(err)
	}
	h := NewStatusHandler(store.New(), nil, st, false, "test")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/v1/status", nil))
	var resp struct {
		ShoppingItemCount int `json:"shopping_item_count"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.ShoppingItemCount != 1 {
		t.Fatalf("shopping_item_count = %d", resp.ShoppingItemCount)
	}
}
