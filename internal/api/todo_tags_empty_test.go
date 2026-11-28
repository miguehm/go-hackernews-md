package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hnmd/internal/todo"
)

func TestTodoTagsEmptyReturnsEmptyArray(t *testing.T) {
	cases := []struct {
		name  string
		seed  bool
		query string
	}{
		{name: "empty store"},
		{name: "offset beyond end", query: "?offset=10"},
		{name: "only untagged tasks", seed: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTodoTestHandler(t, true)
			if tc.seed {
				task := todo.Task{
					ID: "u1", Title: "Sin etiqueta", Tags: []string{},
					CreatedAt: "2026-11-28T10:00:00Z", UpdatedAt: "2026-11-28T10:00:00Z", Revision: 1,
				}
				if _, err := h.store.Create(task); err != nil {
					t.Fatalf("Create: %v", err)
				}
			}

			rr := httptest.NewRecorder()
			h.Tags(rr, httptest.NewRequest(http.MethodGet, "/v1/todos/tags"+tc.query, nil))
			if rr.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
			}
			// Decoding into a slice would not distinguish null from [].
			if !strings.Contains(rr.Body.String(), `"tags":[]`) {
				t.Fatalf("tags must be an empty array, body = %s", rr.Body.String())
			}
			if strings.Contains(rr.Body.String(), `"tags":null`) {
				t.Fatalf("tags must not be null, body = %s", rr.Body.String())
			}
		})
	}
}
