package shopping

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"hnmd/internal/todo"
)

type storeFile struct {
	SchemaVersion int    `json:"schema_version"`
	UpdatedAt     string `json:"updated_at"`
	Items         []Item `json:"items"`
}

type Store struct {
	mu        sync.RWMutex
	file      string
	backup    string
	items     []Item
	maxItems  int
	currency  string
	updatedAt time.Time
}

type RevisionConflictError struct {
	CurrentRevision int
}

func (e *RevisionConflictError) Error() string {
	return "shopping item revision conflict"
}

func NewStore(file string, maxItems int, currency string) (*Store, error) {
	if file == "" {
		return nil, errors.New("shopping store file is empty")
	}
	if maxItems <= 0 {
		maxItems = DefaultMaxItems
	}
	currency = normalizeCurrency(currency)
	s := &Store{
		file:     file,
		backup:   file + ".bak",
		items:    []Item{},
		maxItems: maxItems,
		currency: currency,
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		return nil, fmt.Errorf("create shopping data dir: %w", err)
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func normalizeCurrency(currency string) string {
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if currency == "" {
		return DefaultCurrency
	}
	return currency
}

func (s *Store) load() error {
	data, err := os.ReadFile(s.file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		backup, backupErr := os.ReadFile(s.backup)
		if backupErr != nil {
			return fmt.Errorf("read shopping store: %w", err)
		}
		slog.Warn("shopping store unreadable, using backup", "file", s.file, "error", err)
		data = backup
	}

	var file storeFile
	if err := json.Unmarshal(data, &file); err != nil {
		backup, backupErr := os.ReadFile(s.backup)
		if backupErr != nil || json.Unmarshal(backup, &file) != nil {
			return fmt.Errorf("decode shopping store: %w", err)
		}
		slog.Warn("shopping store corrupt, using backup", "file", s.file, "error", err)
	}
	if file.SchemaVersion != 1 {
		return fmt.Errorf("unsupported shopping store schema version %d", file.SchemaVersion)
	}

	seen := make(map[string]bool, len(file.Items))
	for i := range file.Items {
		item := &file.Items[i]
		if item.ID == "" || seen[item.ID] {
			return fmt.Errorf("shopping store has duplicate or empty item id %q", item.ID)
		}
		seen[item.ID] = true
		if item.Title == "" {
			return fmt.Errorf("shopping item %s has an empty title", item.ID)
		}
		tags, err := todo.NormalizeTags(item.Tags)
		if err != nil {
			return fmt.Errorf("shopping item %s has invalid tags: %w", item.ID, err)
		}
		item.Tags = tags
		dueDate, err := todo.NormalizeDueDate(item.DueDate)
		if err != nil {
			return fmt.Errorf("shopping item %s has invalid due_date: %w", item.ID, err)
		}
		item.DueDate = dueDate
		if item.Quantity == 0 {
			item.Quantity = 1
		}
		quantity, err := NormalizeQuantity(item.Quantity)
		if err != nil {
			return fmt.Errorf("shopping item %s has invalid quantity: %w", item.ID, err)
		}
		item.Quantity = quantity
		unit, err := NormalizeUnit(item.Unit)
		if err != nil {
			return fmt.Errorf("shopping item %s has invalid unit: %w", item.ID, err)
		}
		item.Unit = unit
		price, err := NormalizePriceMinor(item.PriceMinor)
		if err != nil {
			return fmt.Errorf("shopping item %s has invalid price_minor: %w", item.ID, err)
		}
		item.PriceMinor = price
		item.Currency = s.currency
		if item.CreatedAt == "" {
			item.CreatedAt = nowString()
		}
		if item.UpdatedAt == "" {
			item.UpdatedAt = item.CreatedAt
		}
		if item.Revision < 1 {
			item.Revision = 1
		}
		if item.Purchased {
			if item.PurchasedAt != nil {
				if _, err := time.Parse(time.RFC3339, *item.PurchasedAt); err != nil {
					item.PurchasedAt = nil
				}
			}
			if item.PurchasedAt == nil || strings.TrimSpace(*item.PurchasedAt) == "" {
				value := item.UpdatedAt
				item.PurchasedAt = &value
			}
		} else {
			item.PurchasedAt = nil
		}
	}
	s.items = append([]Item(nil), file.Items...)
	if parsed, err := time.Parse(time.RFC3339, file.UpdatedAt); err == nil {
		s.updatedAt = parsed.UTC()
	}
	if s.updatedAt.IsZero() {
		s.updatedAt = latestItemUpdate(s.items)
	}
	return nil
}

func latestItemUpdate(items []Item) time.Time {
	var latest time.Time
	for _, item := range items {
		parsed, err := time.Parse(time.RFC3339, item.UpdatedAt)
		if err != nil {
			continue
		}
		if parsed.After(latest) {
			latest = parsed
		}
	}
	return latest
}

func (s *Store) Snapshot() []Item {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return CloneItems(s.items)
}

func (s *Store) Get(id string) (Item, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	idx := s.indexOf(id)
	if idx < 0 {
		return Item{}, false
	}
	return CloneItem(s.items[idx]), true
}

func (s *Store) LastModified() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.updatedAt
}

func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.items)
}

func (s *Store) Currency() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.currency
}

func (s *Store) MaxItems() int {
	return s.maxItems
}

func (s *Store) Create(item Item) (Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.insertLocked(item)
}

// CreateWithID inserts an item unless its ID already exists. The second return
// value reports whether the item was created; false means an existing item was
// returned unchanged.
func (s *Store) CreateWithID(item Item) (Item, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if idx := s.indexOf(item.ID); idx >= 0 {
		return CloneItem(s.items[idx]), false, nil
	}
	created, err := s.insertLocked(item)
	if err != nil {
		return Item{}, false, err
	}
	return created, true, nil
}

func (s *Store) insertLocked(item Item) (Item, error) {
	if len(s.items) >= s.maxItems {
		return Item{}, ErrItemLimit
	}
	next := s.prepareNewLocked(item)
	previousUpdatedAt := s.updatedAt
	s.items = append(s.items, next)
	s.touchLocked()
	if err := s.saveLocked(); err != nil {
		s.items = s.items[:len(s.items)-1]
		s.updatedAt = previousUpdatedAt
		return Item{}, err
	}
	return CloneItem(next), nil
}

// CreateMany inserts all new items in one file write. Existing IDs are returned
// unchanged. The result preserves the request order.
func (s *Store) CreateMany(items []Item) ([]Item, int, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	newCount := 0
	for _, item := range items {
		if s.indexOf(item.ID) < 0 {
			newCount++
		}
	}
	if len(s.items)+newCount > s.maxItems {
		return nil, 0, 0, ErrItemLimit
	}

	previousUpdatedAt := s.updatedAt
	previousLen := len(s.items)
	createdCount := 0
	existingCount := 0
	result := make([]Item, len(items))
	newPositions := make(map[int]int, newCount)

	for i, item := range items {
		if idx := s.indexOf(item.ID); idx >= 0 {
			result[i] = CloneItem(s.items[idx])
			existingCount++
			continue
		}
		next := s.prepareNewLocked(item)
		s.items = append(s.items, next)
		result[i] = CloneItem(next)
		newPositions[i] = previousLen + createdCount
		createdCount++
	}

	if createdCount > 0 {
		now := s.touchLocked().Format(time.RFC3339)
		for resultIdx, itemIdx := range newPositions {
			result[resultIdx].UpdatedAt = now
			s.items[itemIdx] = CloneItem(result[resultIdx])
		}
		if err := s.saveLocked(); err != nil {
			s.items = s.items[:previousLen]
			s.updatedAt = previousUpdatedAt
			return nil, 0, 0, err
		}
	}
	return result, createdCount, existingCount, nil
}

func (s *Store) prepareNewLocked(item Item) Item {
	next := CloneItem(item)
	next.Currency = s.currency
	if next.Revision < 1 {
		next.Revision = 1
	}
	if next.Tags == nil {
		next.Tags = []string{}
	}
	if next.CreatedAt == "" {
		next.CreatedAt = nowString()
	}
	if next.UpdatedAt == "" {
		next.UpdatedAt = next.CreatedAt
	}
	if next.Purchased && next.PurchasedAt == nil {
		value := next.UpdatedAt
		next.PurchasedAt = &value
	}
	if !next.Purchased {
		next.PurchasedAt = nil
	}
	return next
}

func (s *Store) Update(id string, mutate func(*Item) error) (Item, error) {
	return s.UpdateIfRevision(id, nil, true, mutate)
}

func (s *Store) UpdateIfRevision(id string, expected []int, force bool, mutate func(*Item) error) (Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexOf(id)
	if idx < 0 {
		return Item{}, ErrNotFound
	}
	current := s.items[idx]
	if !force && !revisionMatches(current.Revision, expected) {
		return Item{}, &RevisionConflictError{CurrentRevision: current.Revision}
	}
	next := CloneItem(current)
	if err := mutate(&next); err != nil {
		return Item{}, err
	}
	next.ID = id
	next.Currency = s.currency
	next.Revision = current.Revision + 1
	previousUpdatedAt := s.updatedAt
	now := s.touchLocked()
	next.UpdatedAt = now.Format(time.RFC3339)
	if next.Purchased && next.PurchasedAt == nil {
		value := next.UpdatedAt
		next.PurchasedAt = &value
	}
	if !next.Purchased {
		next.PurchasedAt = nil
	}

	previous := s.items[idx]
	s.items[idx] = next
	if err := s.saveLocked(); err != nil {
		s.items[idx] = previous
		s.updatedAt = previousUpdatedAt
		return Item{}, err
	}
	return CloneItem(next), nil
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
	if !force && !revisionMatches(s.items[idx].Revision, expected) {
		return &RevisionConflictError{CurrentRevision: s.items[idx].Revision}
	}
	previous := append([]Item(nil), s.items...)
	previousUpdatedAt := s.updatedAt
	s.items = append(s.items[:idx], s.items[idx+1:]...)
	s.touchLocked()
	if err := s.saveLocked(); err != nil {
		s.items = previous
		s.updatedAt = previousUpdatedAt
		return err
	}
	return nil
}

// UpdateManyPurchased marks items as purchased or pending. It never fails for
// missing IDs: those are reported in notFound. Unchanged items keep their
// revision.
func (s *Store) UpdateManyPurchased(ids []string, purchased bool) (updated, unchanged, notFound []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	type change struct {
		idx int
		id  string
	}
	changes := make([]change, 0, len(ids))
	updated = make([]string, 0, len(ids))
	unchanged = make([]string, 0, len(ids))
	notFound = make([]string, 0, len(ids))
	for _, id := range ids {
		idx := s.indexOf(id)
		if idx < 0 {
			notFound = append(notFound, id)
			continue
		}
		if s.items[idx].Purchased == purchased {
			unchanged = append(unchanged, id)
			continue
		}
		changes = append(changes, change{idx: idx, id: id})
	}
	if len(changes) == 0 {
		return updated, unchanged, notFound, nil
	}

	previous := append([]Item(nil), s.items...)
	previousUpdatedAt := s.updatedAt
	now := s.touchLocked().Format(time.RFC3339)
	for _, c := range changes {
		next := CloneItem(s.items[c.idx])
		next.Purchased = purchased
		next.Revision++
		next.UpdatedAt = now
		if purchased {
			value := now
			next.PurchasedAt = &value
		} else {
			next.PurchasedAt = nil
		}
		s.items[c.idx] = next
		updated = append(updated, c.id)
	}
	if err := s.saveLocked(); err != nil {
		s.items = previous
		s.updatedAt = previousUpdatedAt
		return nil, nil, nil, err
	}
	return updated, unchanged, notFound, nil
}

// ClearPurchased deletes purchased items. With before != nil only items whose
// purchased_at is strictly before that instant are deleted; items without a
// timestamp are kept. Without before every purchased item is deleted.
func (s *Store) ClearPurchased(before *time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	kept := make([]Item, 0, len(s.items))
	deleted := 0
	for _, item := range s.items {
		remove := item.Purchased
		if remove && before != nil {
			remove = false
			if item.PurchasedAt != nil {
				if parsed, err := time.Parse(time.RFC3339, *item.PurchasedAt); err == nil {
					remove = parsed.Before(*before)
				}
			}
		}
		if remove {
			deleted++
			continue
		}
		kept = append(kept, item)
	}
	if deleted == 0 {
		return 0, nil
	}

	previous := s.items
	previousUpdatedAt := s.updatedAt
	s.items = kept
	s.touchLocked()
	if err := s.saveLocked(); err != nil {
		s.items = previous
		s.updatedAt = previousUpdatedAt
		return 0, err
	}
	return deleted, nil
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
	for i := range s.items {
		if s.items[i].ID == id {
			return i
		}
	}
	return -1
}

func (s *Store) saveLocked() error {
	dir := filepath.Dir(s.file)
	tmp, err := os.CreateTemp(dir, ".shopping-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp shopping store: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	updatedAt := s.updatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	file := storeFile{
		SchemaVersion: 1,
		UpdatedAt:     updatedAt.Format(time.RFC3339),
		Items:         s.items,
	}
	encoder := json.NewEncoder(tmp)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(file); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("encode shopping store: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync shopping store: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close shopping store: %w", err)
	}

	if _, err := os.Stat(s.file); err == nil {
		_ = os.Remove(s.backup)
		if err := os.Rename(s.file, s.backup); err != nil {
			return fmt.Errorf("backup shopping store: %w", err)
		}
	}
	if err := os.Rename(tmpName, s.file); err != nil {
		return fmt.Errorf("replace shopping store: %w", err)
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
