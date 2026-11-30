package todo

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBuildViewMapProgress(t *testing.T) {
	doneAt := "2026-11-22T14:00:00Z"
	tasks := []Task{
		{ID: "p", Title: "parent"},
		{ID: "c1", Title: "child one", ParentID: strPtr("p"), Done: true, DoneAt: &doneAt},
		{ID: "c2", Title: "child two", ParentID: strPtr("p")},
	}
	views := BuildViewMap(tasks)
	parent := views["p"]
	if parent.ChildrenTotal != 2 || parent.ChildrenOpen != 1 || parent.ChildrenDone != 1 {
		t.Fatalf("parent progress = %+v", parent)
	}
	if child := views["c1"]; child.ChildrenTotal != 0 || child.ChildrenOpen != 0 || child.ChildrenDone != 0 {
		t.Fatalf("child progress = %+v", child)
	}
}

func TestStoreHierarchyCreateMoveAndDelete(t *testing.T) {
	st := newTestStore(t, 10)
	if _, err := st.Create(makeTask("p", "parent")); err != nil {
		t.Fatalf("create parent: %v", err)
	}
	first, err := st.Create(Task{
		ID: "c1", Title: "child one", ParentID: strPtr("p"),
		CreatedAt: "2026-11-22T10:01:00Z", UpdatedAt: "2026-11-22T10:01:00Z", Revision: 1,
	})
	if err != nil {
		t.Fatalf("create child: %v", err)
	}
	if first.ParentID == nil || *first.ParentID != "p" || first.Position != 0 {
		t.Fatalf("first child = %+v", first)
	}
	second, err := st.Create(Task{
		ID: "c2", Title: "child two", ParentID: strPtr("p"),
		CreatedAt: "2026-11-22T10:02:00Z", UpdatedAt: "2026-11-22T10:02:00Z", Revision: 1,
	})
	if err != nil {
		t.Fatalf("create second child: %v", err)
	}
	if second.Position != 1 {
		t.Fatalf("second child position = %d, want 1", second.Position)
	}

	_, err = st.Create(Task{ID: "gc", Title: "grandchild", ParentID: strPtr("c1"), CreatedAt: "2026-11-22T10:03:00Z", UpdatedAt: "2026-11-22T10:03:00Z", Revision: 1})
	var validationErr *ValidationError
	if !errors.As(err, &validationErr) || validationErr.Field != "parent_id" {
		t.Fatalf("grandchild error = %v, want parent_id validation", err)
	}

	_, err = st.Create(Task{ID: "orphan", Title: "orphan", ParentID: strPtr("missing"), CreatedAt: "2026-11-22T10:04:00Z", UpdatedAt: "2026-11-22T10:04:00Z", Revision: 1})
	if !errors.As(err, &validationErr) || validationErr.Field != "parent_id" {
		t.Fatalf("orphan error = %v, want parent_id validation", err)
	}

	moved, err := st.MoveIfRevision("c2", []int{1}, false, strPtr("p"), 0)
	if err != nil {
		t.Fatalf("move child: %v", err)
	}
	if moved.Position != 0 || moved.Revision != 2 {
		t.Fatalf("moved child = %+v", moved)
	}
	snapshot := st.Snapshot()
	positions := map[string]int{}
	for _, task := range snapshot {
		positions[task.ID] = task.Position
	}
	if positions["c2"] != 0 || positions["c1"] != 1 {
		t.Fatalf("child positions = %+v", positions)
	}

	moved, err = st.MoveIfRevision("c1", []int{1}, false, nil, 0)
	if err != nil {
		t.Fatalf("move child to root: %v", err)
	}
	if moved.ParentID != nil || moved.Position != 0 {
		t.Fatalf("moved to root = %+v", moved)
	}

	_, err = st.MoveIfRevision("p", []int{1}, false, strPtr("c1"), 0)
	if !errors.As(err, &validationErr) || validationErr.Field != "parent_id" {
		t.Fatalf("moving a parent under a root = %v, want parent_id validation", err)
	}

	if err := st.DeleteIfRevision("p", []int{1}, false); !errors.Is(err, ErrHasChildren) {
		t.Fatalf("delete parent error = %v, want ErrHasChildren", err)
	}
	if err := st.Delete("c2"); err != nil {
		t.Fatalf("delete child: %v", err)
	}
	if err := st.Delete("p"); err != nil {
		t.Fatalf("delete parent after children: %v", err)
	}
}

func TestStoreChildLimit(t *testing.T) {
	st := newTestStore(t, MaxChildren+10)
	if _, err := st.Create(makeTask("p", "parent")); err != nil {
		t.Fatalf("create parent: %v", err)
	}
	for i := 0; i < MaxChildren; i++ {
		id := fmt.Sprintf("c%03d", i)
		if _, err := st.Create(Task{
			ID: id, Title: id, ParentID: strPtr("p"),
			CreatedAt: "2026-11-22T10:00:00Z", UpdatedAt: "2026-11-22T10:00:00Z", Revision: 1,
		}); err != nil {
			t.Fatalf("create child %d: %v", i, err)
		}
	}
	if _, err := st.Create(Task{
		ID: "overflow", Title: "overflow", ParentID: strPtr("p"),
		CreatedAt: "2026-11-22T10:00:00Z", UpdatedAt: "2026-11-22T10:00:00Z", Revision: 1,
	}); !errors.Is(err, ErrChildLimit) {
		t.Fatalf("overflow error = %v, want ErrChildLimit", err)
	}
}

func TestStoreSchemaV1Migration(t *testing.T) {
	file := filepath.Join(t.TempDir(), "todos.json")
	writeStoreFile(t, file, storeFile{
		SchemaVersion: 1,
		Tasks: []Task{
			{ID: "b", Title: "later", DueDate: strPtr("2026-12-01"), CreatedAt: "2026-11-02T00:00:00Z", UpdatedAt: "2026-11-02T00:00:00Z", Revision: 1},
			{ID: "a", Title: "sooner", DueDate: strPtr("2026-11-20"), CreatedAt: "2026-11-01T00:00:00Z", UpdatedAt: "2026-11-01T00:00:00Z", Revision: 1},
		},
	})
	st, err := NewStore(file, 10)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	snapshot := st.Snapshot()
	if len(snapshot) != 2 || snapshot[0].ID != "a" || snapshot[0].Position != 0 || snapshot[1].Position != 1 {
		t.Fatalf("migrated snapshot = %+v", snapshot)
	}
	if _, err := st.Create(makeTask("c", "new")); err != nil {
		t.Fatalf("create after migration: %v", err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read store: %v", err)
	}
	var fileData storeFile
	if err := json.Unmarshal(raw, &fileData); err != nil {
		t.Fatalf("decode store: %v", err)
	}
	if fileData.SchemaVersion != StoreSchemaVersion {
		t.Fatalf("saved schema version = %d, want %d", fileData.SchemaVersion, StoreSchemaVersion)
	}
	reloaded, err := NewStore(file, 10)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := reloaded.Snapshot(); len(got) != 3 || got[0].Position != 0 || got[2].Position != 2 {
		t.Fatalf("reloaded positions = %+v", got)
	}
}

func TestStoreLoadHierarchyAndRejectInvalid(t *testing.T) {
	parent := strPtr("p")
	file := filepath.Join(t.TempDir(), "todos.json")
	writeStoreFile(t, file, storeFile{
		SchemaVersion: StoreSchemaVersion,
		Tasks: []Task{
			{ID: "p", Title: "root", Position: 0, CreatedAt: "2026-11-22T10:00:00Z", UpdatedAt: "2026-11-22T10:00:00Z", Revision: 1},
			{ID: "c2", Title: "second", ParentID: parent, Position: 1, CreatedAt: "2026-11-22T10:02:00Z", UpdatedAt: "2026-11-22T10:02:00Z", Revision: 1},
			{ID: "c1", Title: "first", ParentID: parent, Position: 0, CreatedAt: "2026-11-22T10:01:00Z", UpdatedAt: "2026-11-22T10:01:00Z", Revision: 1},
		},
	})
	st, err := NewStore(file, 10)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	snapshot := st.Snapshot()
	if len(snapshot) != 3 || snapshot[0].ID != "p" || snapshot[1].ID != "c1" || snapshot[2].ID != "c2" {
		t.Fatalf("pre-order snapshot = %+v", snapshot)
	}

	writeStoreFile(t, file, storeFile{
		SchemaVersion: StoreSchemaVersion,
		Tasks: []Task{
			{ID: "p", Title: "root"},
			{ID: "c", Title: "child", ParentID: parent},
			{ID: "gc", Title: "grandchild", ParentID: strPtr("c")},
		},
	})
	if _, err := NewStore(file, 10); err == nil || !strings.Contains(err.Error(), "non-top-level parent") {
		t.Fatalf("grandchild load error = %v", err)
	}

	writeStoreFile(t, file, storeFile{
		SchemaVersion: StoreSchemaVersion,
		Tasks: []Task{
			{ID: "orphan", Title: "orphan", ParentID: strPtr("missing")},
		},
	})
	if _, err := NewStore(file, 10); err == nil || !strings.Contains(err.Error(), "missing parent") {
		t.Fatalf("orphan load error = %v", err)
	}
}

func TestFilterTasksPositionOrder(t *testing.T) {
	tasks := []Task{
		{ID: "p", Title: "parent", Position: 1, CreatedAt: "2026-11-22T10:00:00Z"},
		{ID: "c1", Title: "child one", ParentID: strPtr("p"), Position: 1, CreatedAt: "2026-11-22T10:02:00Z"},
		{ID: "c2", Title: "child two", ParentID: strPtr("p"), Position: 0, CreatedAt: "2026-11-22T10:01:00Z"},
		{ID: "other", Title: "other root", Position: 0, CreatedAt: "2026-11-22T09:00:00Z"},
	}
	got := FilterTasksAt(tasks, Filter{Status: "all", Sort: "position"}, time.Now())
	ids := make([]string, 0, len(got))
	for _, task := range got {
		ids = append(ids, task.ID)
	}
	if strings.Join(ids, ",") != "other,p,c2,c1" {
		t.Fatalf("position order = %s", strings.Join(ids, ","))
	}
}

func TestRenderMarkdownNested(t *testing.T) {
	tasks := []Task{
		{ID: "p", Title: "Proyecto", Tags: []string{"casa"}, Position: 0, CreatedAt: "2026-11-22T10:00:00Z"},
		{ID: "c1", Title: "Hija", Tags: []string{"casa"}, ParentID: strPtr("p"), Position: 1, Details: "nota", CreatedAt: "2026-11-22T10:01:00Z"},
		{ID: "c2", Title: "Otra", Tags: []string{"casa"}, ParentID: strPtr("p"), Position: 0, CreatedAt: "2026-11-22T10:02:00Z"},
	}
	md := RenderMarkdown(tasks, RenderOptions{
		Filter:      Filter{Status: "all", Sort: "position"},
		Counts:      ComputeCounts(tasks),
		GeneratedAt: "2026-11-22 15:00",
	})
	want := "## #casa\n- [ ] Proyecto\n  - [ ] Otra\n  - [ ] Hija\n    nota\n"
	if !strings.Contains(md, want) {
		t.Fatalf("nested markdown =\n%s\nwant fragment\n%s", md, want)
	}

	tagFilter := Filter{Status: "all", Tag: "casa", Sort: "position"}
	tagView := RenderMarkdown(FilterTasksAt(tasks, tagFilter, time.Now()), RenderOptions{
		Filter:      tagFilter,
		Counts:      ComputeCounts(tasks),
		GeneratedAt: "2026-11-22 15:00",
	})
	if !strings.Contains(tagView, "- [ ] Proyecto\n  - [ ] Otra\n  - [ ] Hija\n") {
		t.Fatalf("tag view =\n%s", tagView)
	}

	tasks[1].Tags = []string{"otro"}
	childFilter := Filter{Status: "all", Tag: "otro", Sort: "position"}
	childOnly := RenderMarkdown(FilterTasksAt(tasks, childFilter, time.Now()), RenderOptions{
		Filter:      childFilter,
		Counts:      ComputeCounts(tasks),
		GeneratedAt: "2026-11-22 15:00",
	})
	if !strings.Contains(childOnly, "\n- [ ] Hija\n") || strings.Contains(childOnly, "\n  - [ ] Hija") {
		t.Fatalf("promoted child view =\n%s", childOnly)
	}
}
