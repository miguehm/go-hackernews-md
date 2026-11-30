package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hnmd/internal/todo"
)

func postTodoJSON(t *testing.T, mux http.Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/todos/tasks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	return rr
}

func decodeTodoView(t *testing.T, rr *httptest.ResponseRecorder) todo.TaskView {
	t.Helper()
	var view todo.TaskView
	if err := json.NewDecoder(rr.Body).Decode(&view); err != nil {
		t.Fatalf("decode task: %v; body = %s", err, rr.Body.String())
	}
	return view
}

func TestTodoHierarchyCRUDAndProgress(t *testing.T) {
	h := newTodoTestHandler(t, true)
	mux := todoTestMux(h)

	parentRR := postTodoJSON(t, mux, `{"text":"Proyecto #casa"}`)
	if parentRR.Code != http.StatusCreated {
		t.Fatalf("create parent = %d, body = %s", parentRR.Code, parentRR.Body.String())
	}
	parent := decodeTodoView(t, parentRR)
	if parent.ParentID != nil || parent.Position != 0 || parent.ChildrenTotal != 0 {
		t.Fatalf("parent = %+v", parent)
	}

	childRR := postTodoJSON(t, mux, `{"text":"Subtarea","parent_id":"`+parent.ID+`"}`)
	if childRR.Code != http.StatusCreated {
		t.Fatalf("create child = %d, body = %s", childRR.Code, childRR.Body.String())
	}
	child := decodeTodoView(t, childRR)
	if child.ParentID == nil || *child.ParentID != parent.ID || child.Position != 0 {
		t.Fatalf("child = %+v", child)
	}

	grandRR := postTodoJSON(t, mux, `{"text":"Nieta","parent_id":"`+child.ID+`"}`)
	if grandRR.Code != http.StatusBadRequest || !strings.Contains(grandRR.Body.String(), `"field":"parent_id"`) {
		t.Fatalf("grandchild = %d, body = %s", grandRR.Code, grandRR.Body.String())
	}
	orphanRR := postTodoJSON(t, mux, `{"text":"Huérfana","parent_id":"missing"}`)
	if orphanRR.Code != http.StatusBadRequest || !strings.Contains(orphanRR.Body.String(), `"field":"parent_id"`) {
		t.Fatalf("orphan = %d, body = %s", orphanRR.Code, orphanRR.Body.String())
	}

	getRR := httptest.NewRecorder()
	mux.ServeHTTP(getRR, httptest.NewRequest(http.MethodGet, "/v1/todos/tasks/"+parent.ID, nil))
	parentView := decodeTodoView(t, getRR)
	if parentView.ChildrenTotal != 1 || parentView.ChildrenOpen != 1 || parentView.ChildrenDone != 0 {
		t.Fatalf("parent progress = %+v", parentView)
	}

	indexRR := httptest.NewRecorder()
	mux.ServeHTTP(indexRR, httptest.NewRequest(http.MethodGet, "/v1/todos?status=all", nil))
	var index struct {
		SchemaVersion int             `json:"schema_version"`
		Filter        todoFilterJSON  `json:"filter"`
		Items         []todo.TaskView `json:"items"`
	}
	if err := json.NewDecoder(indexRR.Body).Decode(&index); err != nil {
		t.Fatalf("decode index: %v", err)
	}
	if index.SchemaVersion != todo.APISchemaVersion || index.Filter.Sort != "position" {
		t.Fatalf("index envelope = %+v", index)
	}
	if len(index.Items) != 2 || index.Items[0].ID != parent.ID || index.Items[1].ID != child.ID {
		t.Fatalf("index items = %+v", index.Items)
	}
	if index.Items[0].ChildrenTotal != 1 || index.Items[0].ChildrenOpen != 1 {
		t.Fatalf("index parent progress = %+v", index.Items[0])
	}

	move := func(body, ifMatch string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/todos/tasks/"+child.ID+"/move", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if ifMatch != "" {
			req.Header.Set("If-Match", ifMatch)
		}
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}

	if rr := move(`{"parent_id":null,"position":0}`, ""); rr.Code != http.StatusPreconditionRequired {
		t.Fatalf("move without If-Match = %d, body = %s", rr.Code, rr.Body.String())
	}
	if rr := move(`{"parent_id":null,"position":0}`, `"9"`); rr.Code != http.StatusPreconditionFailed {
		t.Fatalf("move stale = %d, body = %s", rr.Code, rr.Body.String())
	}
	if rr := move(`{"position":0}`, `"1"`); rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), `"field":"parent_id"`) {
		t.Fatalf("move missing parent_id = %d, body = %s", rr.Code, rr.Body.String())
	}
	if rr := move(`{"parent_id":null}`, `"1"`); rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), `"field":"position"`) {
		t.Fatalf("move missing position = %d, body = %s", rr.Code, rr.Body.String())
	}
	rr := move(`{"parent_id":null,"position":0}`, `"1"`)
	if rr.Code != http.StatusOK {
		t.Fatalf("move to root = %d, body = %s", rr.Code, rr.Body.String())
	}
	moved := decodeTodoView(t, rr)
	if moved.ParentID != nil || moved.Revision != 2 {
		t.Fatalf("moved = %+v", moved)
	}

	rr = move(`{"parent_id":"`+parent.ID+`","position":0}`, `"2"`)
	if rr.Code != http.StatusOK {
		t.Fatalf("move back = %d, body = %s", rr.Code, rr.Body.String())
	}
	back := decodeTodoView(t, rr)
	if back.ParentID == nil || *back.ParentID != parent.ID || back.Position != 0 {
		t.Fatalf("moved back = %+v", back)
	}

	deleteReq := httptest.NewRequest(http.MethodDelete, "/v1/todos/tasks/"+parent.ID, nil)
	deleteReq.Header.Set("If-Match", "*")
	deleteRR := httptest.NewRecorder()
	mux.ServeHTTP(deleteRR, deleteReq)
	if deleteRR.Code != http.StatusConflict || !strings.Contains(deleteRR.Body.String(), `"error":"has_children"`) {
		t.Fatalf("delete parent = %d, body = %s", deleteRR.Code, deleteRR.Body.String())
	}

	deleteReq = httptest.NewRequest(http.MethodDelete, "/v1/todos/tasks/"+child.ID, nil)
	deleteReq.Header.Set("If-Match", "*")
	deleteRR = httptest.NewRecorder()
	mux.ServeHTTP(deleteRR, deleteReq)
	if deleteRR.Code != http.StatusNoContent {
		t.Fatalf("delete child = %d", deleteRR.Code)
	}
	deleteReq = httptest.NewRequest(http.MethodDelete, "/v1/todos/tasks/"+parent.ID, nil)
	deleteReq.Header.Set("If-Match", "*")
	deleteRR = httptest.NewRecorder()
	mux.ServeHTTP(deleteRR, deleteReq)
	if deleteRR.Code != http.StatusNoContent {
		t.Fatalf("delete parent after child = %d, body = %s", deleteRR.Code, deleteRR.Body.String())
	}
}

func TestTodoMarkdownNested(t *testing.T) {
	h := newTodoTestHandler(t, true)
	mux := todoTestMux(h)

	parentRR := postTodoJSON(t, mux, `{"text":"Proyecto #casa","details":"nota raíz"}`)
	if parentRR.Code != http.StatusCreated {
		t.Fatalf("create parent = %d, body = %s", parentRR.Code, parentRR.Body.String())
	}
	parent := decodeTodoView(t, parentRR)
	childRR := postTodoJSON(t, mux, `{"text":"Subtarea","details":"nota hija","parent_id":"`+parent.ID+`"}`)
	if childRR.Code != http.StatusCreated {
		t.Fatalf("create child = %d, body = %s", childRR.Code, childRR.Body.String())
	}

	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/v1/todos.md?status=all", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("markdown = %d, body = %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	for _, want := range []string{
		"## #casa\n- [ ] Proyecto\n  nota raíz\n  - [ ] Subtarea\n    nota hija\n",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("markdown missing %q:\n%s", want, body)
		}
	}
}

func TestTodoSortPositionAndDue(t *testing.T) {
	h := newTodoTestHandler(t, true)
	mux := todoTestMux(h)

	create := func(body string) todo.TaskView {
		rr := postTodoJSON(t, mux, body)
		if rr.Code != http.StatusCreated {
			t.Fatalf("create = %d, body = %s", rr.Code, rr.Body.String())
		}
		return decodeTodoView(t, rr)
	}
	first := create(`{"text":"Primera","due_date":"2026-12-20"}`)
	second := create(`{"text":"Segunda","due_date":"2026-11-20"}`)

	getItems := func(query string) []todo.TaskView {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/v1/todos?status=all"+query, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("index %s = %d, body = %s", query, rr.Code, rr.Body.String())
		}
		var resp struct {
			Items []todo.TaskView `json:"items"`
		}
		if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return resp.Items
	}

	items := getItems("")
	if len(items) != 2 || items[0].ID != first.ID || items[1].ID != second.ID {
		t.Fatalf("position order = %+v", items)
	}
	items = getItems("&sort=due")
	if len(items) != 2 || items[0].ID != second.ID || items[1].ID != first.ID {
		t.Fatalf("due order = %+v", items)
	}
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/v1/todos?sort=bad", nil))
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), `"field":"sort"`) {
		t.Fatalf("invalid sort = %d, body = %s", rr.Code, rr.Body.String())
	}
}
