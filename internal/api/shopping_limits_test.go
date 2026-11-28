package api

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestShoppingValidationAndLimits(t *testing.T) {
	_, h := newShoppingRouter(t, true, nil)

	cases := []struct {
		name  string
		body  string
		field string
	}{
		{name: "empty text", body: `{"text":""}`, field: "text"},
		{name: "quantity low", body: `{"text":"x","quantity":0}`, field: "quantity"},
		{name: "quantity decimals", body: `{"text":"x","quantity":1.2345}`, field: "quantity"},
		{name: "unit", body: `{"text":"x","unit":"k g"}`, field: "unit"},
		{name: "price", body: `{"text":"x","price_minor":-1}`, field: "price_minor"},
		{name: "due date", body: `{"text":"x","due_date":"2026-13-01"}`, field: "due_date"},
		{name: "too many tags", body: `{"text":"x","tags":["a","b","c","d","e","f","g","h","i","j","k"]}`, field: "tags"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := doShoppingRequest(t, h, testRequest{method: http.MethodPost, path: "/v1/shopping/items", body: tc.body, headers: jsonHeaders()})
			if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), `"field":"`+tc.field+`"`) {
				t.Fatalf("status = %d, body = %s", rr.Code, rr.Body)
			}
		})
	}

	for _, path := range []string{"/v1/shopping?due_days=31", "/v1/shopping?tz=Mars/Base", "/v1/shopping/tags?due_days=0"} {
		rr := doShoppingRequest(t, h, testRequest{method: http.MethodGet, path: path})
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("%s = %d, body = %s", path, rr.Code, rr.Body)
		}
	}

	rr := doShoppingRequest(t, h, testRequest{method: http.MethodDelete, path: "/v1/shopping/purchased?before=2026-13-01"})
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), `"field":"before"`) {
		t.Fatalf("before = %d, body = %s", rr.Code, rr.Body)
	}

	many := strings.Repeat(`{"id":"x","text":"a"},`, shoppingMaxBulkCreate) + `{"id":"last","text":"a"}`
	rr = doShoppingRequest(t, h, testRequest{method: http.MethodPost, path: "/v1/shopping/items/bulk", body: `{"items":[` + many + `]}`, headers: jsonHeaders()})
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), `"field":"items"`) {
		t.Fatalf("too many items = %d, body = %s", rr.Code, rr.Body)
	}

	ids := make([]string, 0, shoppingMaxBulkUpdate+1)
	for i := 0; i <= shoppingMaxBulkUpdate; i++ {
		ids = append(ids, `"id`+strconv.Itoa(i)+`"`)
	}
	rr = doShoppingRequest(t, h, testRequest{method: http.MethodPatch, path: "/v1/shopping/items/bulk", body: `{"ids":[` + strings.Join(ids, ",") + `],"purchased":true}`, headers: jsonHeaders()})
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), `"field":"ids"`) {
		t.Fatalf("too many ids = %d, body = %s", rr.Code, rr.Body)
	}

	huge := `{"text":"` + strings.Repeat("a", 70*1024) + `"}`
	rr = doShoppingRequest(t, h, testRequest{method: http.MethodPost, path: "/v1/shopping/items", body: huge, headers: jsonHeaders()})
	if rr.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("huge body = %d, body = %s", rr.Code, rr.Body)
	}

	rr = doShoppingRequest(t, h, testRequest{method: http.MethodGet, path: "/v1/shopping/items"})
	if rr.Code != http.StatusMethodNotAllowed || rr.Header().Get("Allow") != "POST" {
		t.Fatalf("method not allowed = %d, Allow = %q", rr.Code, rr.Header().Get("Allow"))
	}
}

func TestShoppingBulkExactLimits(t *testing.T) {
	_, h := newShoppingRouter(t, true, nil)
	var create strings.Builder
	create.WriteString(`{"items":[`)
	for i := 0; i < shoppingMaxBulkCreate; i++ {
		if i > 0 {
			create.WriteByte(',')
		}
		create.WriteString(`{"id":"i`)
		create.WriteString(strconv.Itoa(i))
		create.WriteString(`","text":"Item"}`)
	}
	create.WriteString(`]}`)
	rr := doShoppingRequest(t, h, testRequest{method: http.MethodPost, path: "/v1/shopping/items/bulk", body: create.String(), headers: jsonHeaders()})
	if rr.Code != http.StatusOK {
		t.Fatalf("bulk 100 = %d, body = %s", rr.Code, rr.Body)
	}

	var ids strings.Builder
	ids.WriteString(`{"ids":[`)
	for i := 0; i < shoppingMaxBulkUpdate; i++ {
		if i > 0 {
			ids.WriteByte(',')
		}
		ids.WriteString(`"i`)
		ids.WriteString(strconv.Itoa(i))
		ids.WriteString(`"`)
	}
	ids.WriteString(`],"purchased":true}`)
	rr = doShoppingRequest(t, h, testRequest{method: http.MethodPatch, path: "/v1/shopping/items/bulk", body: ids.String(), headers: jsonHeaders()})
	if rr.Code != http.StatusOK {
		t.Fatalf("bulk 200 = %d, body = %s", rr.Code, rr.Body)
	}
}
