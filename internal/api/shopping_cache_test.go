package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"hnmd/internal/shopping"
	"hnmd/internal/store"
)

func TestShoppingIndexCacheFiltersAndMarkdown(t *testing.T) {
	st, h := newShoppingRouter(t, true, nil)
	create := func(body string) {
		t.Helper()
		rr := doShoppingRequest(t, h, testRequest{method: http.MethodPost, path: "/v1/shopping/items", body: body, headers: jsonHeaders()})
		if rr.Code != http.StatusCreated {
			t.Fatalf("create status = %d, body = %s", rr.Code, rr.Body)
		}
	}
	create(`{"id":"a","text":"Patatas #frescos","quantity":2,"unit":"kg","price_minor":240,"due_date":"2030-11-30"}`)
	create(`{"id":"b","text":"Leche #frescos","price_minor":120}`)
	create(`{"id":"c","text":"Pilas AAA"}`)
	create(`{"id":"d","text":"Detergente #limpieza","price_minor":899}`)
	rr := doShoppingRequest(t, h, testRequest{
		method: http.MethodPatch, path: "/v1/shopping/items/b", body: `{"purchased":true}`,
		headers: map[string]string{"Content-Type": "application/json", "If-Match": `"1"`},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("purchase = %d, body = %s", rr.Code, rr.Body)
	}

	index := doShoppingRequest(t, h, testRequest{method: http.MethodGet, path: "/v1/shopping?status=all"})
	if index.Code != http.StatusOK {
		t.Fatalf("index = %d, body = %s", index.Code, index.Body)
	}
	if got := index.Header().Get("Cache-Control"); got != "private, no-cache" {
		t.Fatalf("Cache-Control = %q", got)
	}
	etag := index.Header().Get("ETag")
	if !strings.HasPrefix(etag, `W/"`) {
		t.Fatalf("ETag = %q", etag)
	}
	var body struct {
		Counts shopping.Counts     `json:"counts"`
		Totals shopping.Totals     `json:"totals"`
		Tags   []shopping.TagCount `json:"tags"`
		Items  []shopping.Item     `json:"items"`
	}
	if err := json.NewDecoder(index.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Counts.Open != 3 || body.Counts.Purchased != 1 || body.Counts.Total != 4 {
		t.Fatalf("counts = %+v", body.Counts)
	}
	if body.Totals.OpenMinor != 1139 || body.Totals.PurchasedMinor != 120 || body.Totals.TotalMinor != 1259 || body.Totals.UnpricedOpen != 1 {
		t.Fatalf("totals = %+v", body.Totals)
	}
	if len(body.Tags) != 2 || body.Tags[0].Tag != "frescos" || body.Tags[1].Tag != "limpieza" {
		t.Fatalf("tags = %+v", body.Tags)
	}
	if len(body.Items) != 4 || body.Items[3].ID != "b" {
		t.Fatalf("items = %+v", body.Items)
	}

	notModified := doShoppingRequest(t, h, testRequest{
		method: http.MethodGet, path: "/v1/shopping?status=all", headers: map[string]string{"If-None-Match": etag},
	})
	if notModified.Code != http.StatusNotModified || notModified.Body.Len() != 0 {
		t.Fatalf("304 = %d, body = %q", notModified.Code, notModified.Body.String())
	}

	tagsIndex := doShoppingRequest(t, h, testRequest{method: http.MethodGet, path: "/v1/shopping/tags"})
	tagsETag := tagsIndex.Header().Get("ETag")
	if tagsETag == "" {
		t.Fatal("tags index has no ETag")
	}
	item := doShoppingRequest(t, h, testRequest{method: http.MethodGet, path: "/v1/shopping/items/a"})
	if item.Code != http.StatusOK || item.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("item = %d, Cache-Control = %q", item.Code, item.Header().Get("Cache-Control"))
	}
	tagsNotModified := doShoppingRequest(t, h, testRequest{
		method: http.MethodGet, path: "/v1/shopping/tags", headers: map[string]string{"If-None-Match": tagsETag},
	})
	if tagsNotModified.Code != http.StatusNotModified || tagsNotModified.Body.Len() != 0 {
		t.Fatalf("tags 304 = %d, body = %q", tagsNotModified.Code, tagsNotModified.Body.String())
	}

	create(`{"id":"e","text":"Nuevo"}`)
	changed := doShoppingRequest(t, h, testRequest{method: http.MethodGet, path: "/v1/shopping?status=all"})
	if changed.Header().Get("ETag") == etag {
		t.Fatal("ETag did not change after write")
	}

	filtered := doShoppingRequest(t, h, testRequest{method: http.MethodGet, path: "/v1/shopping?tag=frescos&status=open"})
	var filteredBody struct {
		Items []shopping.Item `json:"items"`
	}
	if err := json.NewDecoder(filtered.Body).Decode(&filteredBody); err != nil {
		t.Fatal(err)
	}
	if len(filteredBody.Items) != 1 || filteredBody.Items[0].ID != "a" {
		t.Fatalf("filtered items = %+v", filteredBody.Items)
	}

	tags := doShoppingRequest(t, h, testRequest{method: http.MethodGet, path: "/v1/shopping/tags"})
	var tagsBody struct {
		Untagged shopping.Counts `json:"untagged"`
	}
	if err := json.NewDecoder(tags.Body).Decode(&tagsBody); err != nil {
		t.Fatal(err)
	}
	if tagsBody.Untagged.Total != 2 {
		t.Fatalf("untagged = %+v", tagsBody.Untagged)
	}

	head := doShoppingRequest(t, h, testRequest{method: http.MethodHead, path: "/v1/shopping.md"})
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Fatalf("HEAD = %d, body = %q", head.Code, head.Body.String())
	}
	if head.Header().Get("Content-Length") == "" || head.Header().Get("Content-Disposition") != `inline; filename="shopping.md"` {
		t.Fatalf("HEAD headers = %+v", head.Header())
	}
	if got := head.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("HEAD Cache-Control = %q", got)
	}

	tagMarkdown := doShoppingRequest(t, h, testRequest{method: http.MethodGet, path: "/v1/shopping/tags/frescos.md"})
	if tagMarkdown.Code != http.StatusOK || !strings.Contains(tagMarkdown.Body.String(), "# Compra — #frescos") {
		t.Fatalf("tag markdown = %d, body = %s", tagMarkdown.Code, tagMarkdown.Body)
	}
	if strings.Contains(tagMarkdown.Body.String(), "Patatas #frescos") {
		t.Fatalf("tag markdown repeats filtered tag: %s", tagMarkdown.Body)
	}

	top := doShoppingRequest(t, h, testRequest{method: http.MethodGet, path: "/v1/shopping/top?tags=true"})
	if top.Code != http.StatusOK {
		t.Fatalf("top = %d", top.Code)
	}
	var topBody struct {
		Items []store.IndexItem `json:"items"`
	}
	if err := json.NewDecoder(top.Body).Decode(&topBody); err != nil {
		t.Fatal(err)
	}
	if len(topBody.Items) < 2 || topBody.Items[0].ID != "shopping" || topBody.Items[0].Type != "shopping" {
		t.Fatalf("top items = %+v", topBody.Items)
	}
	if _, ok := st.Get("a"); !ok {
		t.Fatal("store lost item a")
	}
}
