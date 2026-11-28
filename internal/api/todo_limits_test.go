package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

func postTaskWithText(t *testing.T, mux http.Handler, text string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/todos/tasks", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	return rr
}

func TestTodoTextLimitsCountCharacters(t *testing.T) {
	h := newTodoTestHandler(t, true)
	mux := todoTestMux(h)

	// 300 runes with a 199-rune title (internal spaces are collapsed).
	atLimit := strings.Repeat("ñ", 99) + strings.Repeat(" ", 102) + strings.Repeat("ñ", 99)
	atLimitTitle := strings.Repeat("ñ", 99) + " " + strings.Repeat("ñ", 99)
	overLimit := strings.Repeat("ñ", 100) + strings.Repeat(" ", 102) + strings.Repeat("ñ", 99)
	emojiAtLimit := strings.Repeat("🙂", 99) + strings.Repeat(" ", 102) + strings.Repeat("🙂", 99)
	emojiTitle := strings.Repeat("🙂", 99) + " " + strings.Repeat("🙂", 99)

	cases := []struct {
		name       string
		text       string
		wantStatus int
		wantTitle  string
	}{
		{name: "text at character limit", text: atLimit, wantStatus: http.StatusCreated, wantTitle: atLimitTitle},
		{name: "text over character limit", text: overLimit, wantStatus: http.StatusBadRequest},
		{name: "title at character limit", text: strings.Repeat("ñ", 200), wantStatus: http.StatusCreated, wantTitle: strings.Repeat("ñ", 200)},
		{name: "title over character limit", text: strings.Repeat("ñ", 201), wantStatus: http.StatusBadRequest},
		{name: "emoji at character limit", text: emojiAtLimit, wantStatus: http.StatusCreated, wantTitle: emojiTitle},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := postTaskWithText(t, mux, tc.text)
			if rr.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", rr.Code, tc.wantStatus, rr.Body.String())
			}
			if tc.wantStatus != http.StatusCreated {
				if !strings.Contains(rr.Body.String(), `"field":"text"`) {
					t.Fatalf("expected field text, body = %s", rr.Body.String())
				}
				return
			}
			var task struct {
				Title string `json:"title"`
			}
			if err := json.Unmarshal(rr.Body.Bytes(), &task); err != nil {
				t.Fatalf("decode task: %v", err)
			}
			if task.Title != tc.wantTitle {
				t.Fatalf("title length = %d runes, want %d", utf8.RuneCountInString(task.Title), utf8.RuneCountInString(tc.wantTitle))
			}
		})
	}
}

func TestTodoPatchTextLimitCountsCharacters(t *testing.T) {
	h := newTodoTestHandler(t, true)
	mux := todoTestMux(h)

	for _, tc := range []struct {
		name       string
		text       string
		wantStatus int
	}{
		{name: "at limit", text: strings.Repeat("ñ", 99) + strings.Repeat(" ", 102) + strings.Repeat("ñ", 99), wantStatus: http.StatusOK},
		{name: "over limit", text: strings.Repeat("ñ", 100) + strings.Repeat(" ", 102) + strings.Repeat("ñ", 99), wantStatus: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Fresh task per case so the If-Match revision is always current.
			created := postTaskWithText(t, mux, "Comprar pan")
			if created.Code != http.StatusCreated {
				t.Fatalf("create status = %d, body = %s", created.Code, created.Body.String())
			}
			body, err := json.Marshal(map[string]string{"text": tc.text})
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			req := httptest.NewRequest(http.MethodPatch, "/v1/todos/tasks/"+taskIDFromLocation(t, created), strings.NewReader(string(body)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("If-Match", created.Header().Get("ETag"))
			rr := httptest.NewRecorder()
			mux.ServeHTTP(rr, req)
			if rr.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", rr.Code, tc.wantStatus, rr.Body.String())
			}
			if tc.wantStatus == http.StatusBadRequest && !strings.Contains(rr.Body.String(), `"field":"text"`) {
				t.Fatalf("expected field text, body = %s", rr.Body.String())
			}
		})
	}
}

func taskIDFromLocation(t *testing.T, rr *httptest.ResponseRecorder) string {
	t.Helper()
	location := rr.Header().Get("Location")
	const prefix = "/v1/todos/tasks/"
	if !strings.HasPrefix(location, prefix) {
		t.Fatalf("Location = %q, want prefix %q", location, prefix)
	}
	return strings.TrimPrefix(location, prefix)
}
