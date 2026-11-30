package todo

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

type storeFile struct {
	SchemaVersion int    `json:"schema_version"`
	UpdatedAt     string `json:"updated_at"`
	Tasks         []Task `json:"tasks"`
}

type Store struct {
	mu        sync.RWMutex
	file      string
	backup    string
	tasks     []Task
	maxTasks  int
	updatedAt time.Time
}

type RevisionConflictError struct {
	CurrentRevision int
}

func (e *RevisionConflictError) Error() string {
	return "task revision conflict"
}

func NewStore(file string, maxTasks int) (*Store, error) {
	if file == "" {
		return nil, errors.New("todo store file is empty")
	}
	if maxTasks <= 0 {
		maxTasks = 1000
	}
	s := &Store{
		file:     file,
		backup:   file + ".bak",
		tasks:    []Task{},
		maxTasks: maxTasks,
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		return nil, fmt.Errorf("create todo data dir: %w", err)
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	data, err := os.ReadFile(s.file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		backup, backupErr := os.ReadFile(s.backup)
		if backupErr != nil {
			return fmt.Errorf("read todo store: %w", err)
		}
		slog.Warn("todo store unreadable, using backup", "file", s.file, "error", err)
		data = backup
	}

	var file storeFile
	if err := json.Unmarshal(data, &file); err != nil {
		backup, backupErr := os.ReadFile(s.backup)
		if backupErr != nil || json.Unmarshal(backup, &file) != nil {
			return fmt.Errorf("decode todo store: %w", err)
		}
		slog.Warn("todo store corrupt, using backup", "file", s.file, "error", err)
	}
	if file.SchemaVersion != 1 && file.SchemaVersion != StoreSchemaVersion {
		return fmt.Errorf("unsupported todo store schema version %d", file.SchemaVersion)
	}

	seen := make(map[string]bool, len(file.Tasks))
	for i := range file.Tasks {
		t := &file.Tasks[i]
		if t.ID == "" || seen[t.ID] {
			return fmt.Errorf("todo store has duplicate or empty task id %q", t.ID)
		}
		seen[t.ID] = true
		tags, err := NormalizeTags(t.Tags)
		if err != nil {
			return fmt.Errorf("task %s has invalid tags: %w", t.ID, err)
		}
		t.Tags = tags
		dueDate, err := NormalizeDueDate(t.DueDate)
		if err != nil {
			return fmt.Errorf("task %s has invalid due_date: %w", t.ID, err)
		}
		t.DueDate = dueDate
		if t.CreatedAt == "" {
			t.CreatedAt = nowString()
		}
		if t.UpdatedAt == "" {
			t.UpdatedAt = t.CreatedAt
		}
		if t.Revision < 1 {
			t.Revision = 1
		}
	}

	switch file.SchemaVersion {
	case 1:
		for i := range file.Tasks {
			if file.Tasks[i].ParentID != nil {
				return fmt.Errorf("task %s has parent_id in schema version 1", file.Tasks[i].ID)
			}
		}
		// Version 1 had no manual order. Freeze the legacy order into
		// positions; the next save writes schema version 2.
		ordered := SortTasks(file.Tasks)
		for i := range ordered {
			ordered[i].Position = i
		}
		file.Tasks = ordered
	default:
		ordered, err := normalizeHierarchy(file.Tasks)
		if err != nil {
			return fmt.Errorf("todo store hierarchy: %w", err)
		}
		file.Tasks = ordered
	}
	s.tasks = append([]Task(nil), file.Tasks...)
	if parsed, err := time.Parse(time.RFC3339, file.UpdatedAt); err == nil {
		s.updatedAt = parsed.UTC()
	}
	if s.updatedAt.IsZero() {
		s.updatedAt = latestTaskUpdate(s.tasks)
	}
	return nil
}

// normalizeHierarchy validates the one-level parent relationship and returns
// the tasks in a deterministic pre-order (root, then its children). Positions
// are renumbered from the stored order; a v1 file reaches this function with
// positions already assigned from the legacy sort.
func normalizeHierarchy(tasks []Task) ([]Task, error) {
	byID := make(map[string]int, len(tasks))
	for i := range tasks {
		byID[tasks[i].ID] = i
	}

	roots := make([]int, 0, len(tasks))
	children := make(map[string][]int, len(tasks))
	for i := range tasks {
		task := tasks[i]
		if task.ParentID == nil {
			roots = append(roots, i)
			continue
		}
		parentID := *task.ParentID
		if parentID == task.ID {
			return nil, fmt.Errorf("task %s cannot be its own parent", task.ID)
		}
		parentIdx, ok := byID[parentID]
		if !ok {
			return nil, fmt.Errorf("task %s has missing parent %q", task.ID, parentID)
		}
		if tasks[parentIdx].ParentID != nil {
			return nil, fmt.Errorf("task %s has non-top-level parent %q", task.ID, parentID)
		}
		children[parentID] = append(children[parentID], i)
	}

	sort.SliceStable(roots, func(i, j int) bool {
		return positionLess(tasks[roots[i]], tasks[roots[j]])
	})

	ordered := make([]Task, 0, len(tasks))
	for position, rootIdx := range roots {
		root := CloneTask(tasks[rootIdx])
		root.Position = position
		ordered = append(ordered, root)

		childIdx := children[root.ID]
		if len(childIdx) > MaxChildren {
			return nil, fmt.Errorf("task %s has more than %d children", root.ID, MaxChildren)
		}
		sort.SliceStable(childIdx, func(i, j int) bool {
			return positionLess(tasks[childIdx[i]], tasks[childIdx[j]])
		})
		for childPosition, idx := range childIdx {
			child := CloneTask(tasks[idx])
			child.Position = childPosition
			ordered = append(ordered, child)
		}
	}
	if len(ordered) != len(tasks) {
		return nil, errors.New("todo store has a parent cycle")
	}
	return ordered, nil
}

func positionLess(a, b Task) bool {
	if a.Position != b.Position {
		return a.Position < b.Position
	}
	if a.CreatedAt != b.CreatedAt {
		return a.CreatedAt < b.CreatedAt
	}
	return a.ID < b.ID
}

func latestTaskUpdate(tasks []Task) time.Time {
	var latest time.Time
	for _, task := range tasks {
		parsed, err := time.Parse(time.RFC3339, task.UpdatedAt)
		if err != nil {
			continue
		}
		if parsed.After(latest) {
			latest = parsed
		}
	}
	return latest
}

func (s *Store) Snapshot() []Task {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return CloneTasks(s.tasks)
}

func (s *Store) Get(id string) (Task, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	idx := s.indexOf(id)
	if idx < 0 {
		return Task{}, false
	}
	return CloneTask(s.tasks[idx]), true
}

func (s *Store) LastModified() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.updatedAt
}

func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.tasks)
}

func (s *Store) Create(task Task) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.insertLocked(task)
}

// CreateWithID inserts a task unless its ID already exists. The second return
// value reports whether the task was created; false means an existing task was
// returned unchanged.
func (s *Store) CreateWithID(task Task) (Task, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if idx := s.indexOf(task.ID); idx >= 0 {
		return CloneTask(s.tasks[idx]), false, nil
	}
	created, err := s.insertLocked(task)
	if err != nil {
		return Task{}, false, err
	}
	return created, true, nil
}

func (s *Store) insertLocked(task Task) (Task, error) {
	if len(s.tasks) >= s.maxTasks {
		return Task{}, ErrTaskLimit
	}
	if s.indexOf(task.ID) >= 0 {
		return Task{}, ErrDuplicateID
	}
	if err := s.validateParentLocked(task.ParentID); err != nil {
		return Task{}, err
	}
	previous := CloneTasks(s.tasks)
	previousUpdatedAt := s.updatedAt

	next := CloneTask(task)
	next.Position = 0
	s.tasks = append(s.tasks, next)
	s.renumberPositionsLocked()
	s.touchLocked()
	if err := s.saveLocked(); err != nil {
		s.tasks = previous
		s.updatedAt = previousUpdatedAt
		return Task{}, err
	}
	idx := s.indexOf(task.ID)
	if idx < 0 {
		return Task{}, ErrNotFound
	}
	return CloneTask(s.tasks[idx]), nil
}

// validateParentLocked enforces the one-level hierarchy: the parent must exist
// and must itself be a root.
func (s *Store) validateParentLocked(parentID *string) error {
	if parentID == nil {
		return nil
	}
	id := *parentID
	idx := s.indexOf(id)
	if idx < 0 {
		return validationError("parent_id", "parent task not found")
	}
	if s.tasks[idx].ParentID != nil {
		return validationError("parent_id", "parent must be a top-level task")
	}
	if s.childCountLocked(id) >= MaxChildren {
		return ErrChildLimit
	}
	return nil
}

func (s *Store) childCountLocked(parentID string) int {
	count := 0
	for i := range s.tasks {
		if s.tasks[i].ParentID != nil && *s.tasks[i].ParentID == parentID {
			count++
		}
	}
	return count
}

func (s *Store) renumberPositionsLocked() {
	counters := make(map[string]int, len(s.tasks))
	for i := range s.tasks {
		key := parentKey(s.tasks[i].ParentID)
		s.tasks[i].Position = counters[key]
		counters[key]++
	}
}

func parentKey(parentID *string) string {
	if parentID == nil {
		return "\x00root"
	}
	return *parentID
}

func sameParent(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func (s *Store) Update(id string, mutate func(*Task) error) (Task, error) {
	return s.UpdateIfRevision(id, nil, true, mutate)
}

func (s *Store) UpdateIfRevision(id string, expected []int, force bool, mutate func(*Task) error) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexOf(id)
	if idx < 0 {
		return Task{}, ErrNotFound
	}
	current := s.tasks[idx]
	if !force && !revisionMatches(current.Revision, expected) {
		return Task{}, &RevisionConflictError{CurrentRevision: current.Revision}
	}
	next := CloneTask(current)
	if err := mutate(&next); err != nil {
		return Task{}, err
	}
	if !sameParent(current.ParentID, next.ParentID) || current.Position != next.Position {
		return Task{}, errors.New("parent_id and position can only change through MoveIfRevision")
	}
	next.ID = id
	next.Revision = current.Revision + 1
	previousUpdatedAt := s.updatedAt
	now := s.touchLocked()
	next.UpdatedAt = now.Format(time.RFC3339)

	previous := s.tasks[idx]
	s.tasks[idx] = next
	if err := s.saveLocked(); err != nil {
		s.tasks[idx] = previous
		s.updatedAt = previousUpdatedAt
		return Task{}, err
	}
	return CloneTask(next), nil
}

func (s *Store) Delete(id string) error {
	return s.DeleteIfRevision(id, nil, true)
}

func (s *Store) DeleteIfRevision(id string, expected []int, force bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexOf(id)
	if idx < 0 {
		return nil
	}
	if !force && !revisionMatches(s.tasks[idx].Revision, expected) {
		return &RevisionConflictError{CurrentRevision: s.tasks[idx].Revision}
	}
	if s.childCountLocked(id) > 0 {
		return ErrHasChildren
	}
	previous := CloneTasks(s.tasks)
	previousUpdatedAt := s.updatedAt
	s.tasks = append(s.tasks[:idx], s.tasks[idx+1:]...)
	s.renumberPositionsLocked()
	s.touchLocked()
	if err := s.saveLocked(); err != nil {
		s.tasks = previous
		s.updatedAt = previousUpdatedAt
		return err
	}
	return nil
}

// MoveIfRevision changes the parent and/or sibling position of a task. The
// one-level invariant is enforced here, inside the lock, because it depends on
// the whole tree (parent kind and target child count).
func (s *Store) MoveIfRevision(id string, expected []int, force bool, parentID *string, position int) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	idx := s.indexOf(id)
	if idx < 0 {
		return Task{}, ErrNotFound
	}
	current := s.tasks[idx]
	if !force && !revisionMatches(current.Revision, expected) {
		return Task{}, &RevisionConflictError{CurrentRevision: current.Revision}
	}
	if parentID != nil {
		if *parentID == id {
			return Task{}, validationError("parent_id", "a task cannot be its own parent")
		}
		parentIdx := s.indexOf(*parentID)
		if parentIdx < 0 {
			return Task{}, validationError("parent_id", "parent task not found")
		}
		if s.tasks[parentIdx].ParentID != nil {
			return Task{}, validationError("parent_id", "parent must be a top-level task")
		}
		if s.childCountLocked(id) > 0 {
			return Task{}, validationError("parent_id", "a task with subtasks cannot be moved under another task")
		}
		if !sameParent(current.ParentID, parentID) && s.childCountLocked(*parentID) >= MaxChildren {
			return Task{}, ErrChildLimit
		}
	}
	if position < 0 {
		return Task{}, validationError("position", "position must be zero or greater")
	}

	previous := CloneTasks(s.tasks)
	previousUpdatedAt := s.updatedAt

	moved := CloneTask(current)
	s.tasks = append(s.tasks[:idx], s.tasks[idx+1:]...)

	siblings := make([]int, 0, len(s.tasks))
	for i := range s.tasks {
		if sameParent(s.tasks[i].ParentID, parentID) {
			siblings = append(siblings, i)
		}
	}
	if position > len(siblings) {
		position = len(siblings)
	}
	insertAt := len(s.tasks)
	if position < len(siblings) {
		insertAt = siblings[position]
	}
	moved.ParentID = cloneParent(parentID)
	s.tasks = append(s.tasks, Task{})
	copy(s.tasks[insertAt+1:], s.tasks[insertAt:])
	s.tasks[insertAt] = moved
	s.renumberPositionsLocked()

	now := s.touchLocked()
	s.tasks[insertAt].Revision = current.Revision + 1
	s.tasks[insertAt].UpdatedAt = now.Format(time.RFC3339)
	if err := s.saveLocked(); err != nil {
		s.tasks = previous
		s.updatedAt = previousUpdatedAt
		return Task{}, err
	}
	return CloneTask(s.tasks[insertAt]), nil
}

func cloneParent(parentID *string) *string {
	if parentID == nil {
		return nil
	}
	value := *parentID
	return &value
}

func revisionMatches(current int, expected []int) bool {
	for _, revision := range expected {
		if revision == current {
			return true
		}
	}
	return false
}

func (s *Store) touchLocked() time.Time {
	now := time.Now().UTC()
	if !s.updatedAt.IsZero() && !now.After(s.updatedAt) {
		now = s.updatedAt.Add(time.Second)
	}
	s.updatedAt = now
	return now
}

func (s *Store) indexOf(id string) int {
	for i := range s.tasks {
		if s.tasks[i].ID == id {
			return i
		}
	}
	return -1
}

func (s *Store) saveLocked() error {
	dir := filepath.Dir(s.file)
	tmp, err := os.CreateTemp(dir, ".todos-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp todo store: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	updatedAt := s.updatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	file := storeFile{
		SchemaVersion: StoreSchemaVersion,
		UpdatedAt:     updatedAt.Format(time.RFC3339),
		Tasks:         s.tasks,
	}
	encoder := json.NewEncoder(tmp)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(file); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("encode todo store: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync todo store: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close todo store: %w", err)
	}

	if _, err := os.Stat(s.file); err == nil {
		_ = os.Remove(s.backup)
		if err := os.Rename(s.file, s.backup); err != nil {
			return fmt.Errorf("backup todo store: %w", err)
		}
	}
	if err := os.Rename(tmpName, s.file); err != nil {
		return fmt.Errorf("replace todo store: %w", err)
	}
	if d, err := os.Open(dir); err == nil { //nolint:gosec // G304: dir comes from server config, not user input
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

func nowString() string {
	return time.Now().UTC().Format(time.RFC3339)
}
