package shopping

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreCreateAndRevision(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "shopping.json"), 10, "EUR")
	if err != nil {
		t.Fatal(err)
	}
	if st.MaxItems() != 10 {
		t.Fatalf("MaxItems = %d", st.MaxItems())
	}
	item := testItem("a1", "Leche", "frescos")
	item.PriceMinor = int64Ptr(120)
	created, err := st.Create(item)
	if err != nil || created.Revision != 1 || created.Currency != "EUR" {
		t.Fatalf("Create = %+v, %v", created, err)
	}
	if st.Count() != 1 {
		t.Fatalf("Count = %d", st.Count())
	}

	updated, err := st.UpdateIfRevision("a1", []int{1}, false, func(item *Item) error {
		item.Quantity = 2
		return nil
	})
	if err != nil || updated.Revision != 2 || updated.Quantity != 2 {
		t.Fatalf("Update = %+v, %v", updated, err)
	}

	_, err = st.UpdateIfRevision("a1", []int{1}, false, func(item *Item) error { return nil })
	var conflict *RevisionConflictError
	if !errors.As(err, &conflict) || conflict.CurrentRevision != 2 {
		t.Fatalf("conflict = %v", err)
	}

	if err := st.DeleteIfRevision("a1", []int{1}, false); err == nil {
		t.Fatal("want stale delete conflict")
	}
	if err := st.DeleteIfRevision("a1", []int{2}, false); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if st.Count() != 0 {
		t.Fatalf("Count = %d", st.Count())
	}
}

func TestStoreCreateManyIsOrderedAndIdempotent(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "shopping.json"), 2, "EUR")
	if err != nil {
		t.Fatal(err)
	}
	a := testItem("a", "A", "uno")
	if _, err := st.Create(a); err != nil {
		t.Fatal(err)
	}
	b := testItem("b", "B", "dos")
	result, created, existing, err := st.CreateMany([]Item{a, b})
	if err != nil {
		t.Fatal(err)
	}
	if created != 1 || existing != 1 || len(result) != 2 || result[0].ID != "a" || result[1].ID != "b" {
		t.Fatalf("CreateMany = %+v, created=%d existing=%d", result, created, existing)
	}
	if _, _, _, err := st.CreateMany([]Item{testItem("c", "C")}); !errors.Is(err, ErrItemLimit) {
		t.Fatalf("limit error = %v", err)
	}
}

func TestStoreUpdateManyPurchased(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "shopping.json"), 10, "EUR")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		if _, err := st.Create(testItem(id, id)); err != nil {
			t.Fatal(err)
		}
	}

	updated, unchanged, notFound, err := st.UpdateManyPurchased([]string{"a", "b", "missing"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(updated) != 2 || len(unchanged) != 0 || len(notFound) != 1 || notFound[0] != "missing" {
		t.Fatalf("updated=%v unchanged=%v notFound=%v", updated, unchanged, notFound)
	}
	for _, id := range []string{"a", "b"} {
		item, ok := st.Get(id)
		if !ok || !item.Purchased || item.PurchasedAt == nil || item.Revision != 2 {
			t.Fatalf("item %s = %+v", id, item)
		}
	}

	updated, unchanged, notFound, err = st.UpdateManyPurchased([]string{"a", "b"}, true)
	if err != nil || len(updated) != 0 || len(unchanged) != 2 || len(notFound) != 0 {
		t.Fatalf("second update = %v %v %v, %v", updated, unchanged, notFound, err)
	}
}

func TestStoreClearPurchasedBefore(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "shopping.json"), 10, "EUR")
	if err != nil {
		t.Fatal(err)
	}
	old := testItem("old", "Old")
	old.Purchased = true
	old.PurchasedAt = stringPtr("2026-01-01T10:00:00Z")
	recent := testItem("recent", "Recent")
	recent.Purchased = true
	recent.PurchasedAt = stringPtr("2026-06-01T10:00:00Z")
	open := testItem("open", "Open")
	for _, item := range []Item{old, recent, open} {
		if _, err := st.Create(item); err != nil {
			t.Fatal(err)
		}
	}

	before := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	deleted, err := st.ClearPurchased(&before)
	if err != nil || deleted != 1 {
		t.Fatalf("ClearPurchased = %d, %v", deleted, err)
	}
	if _, ok := st.Get("old"); ok {
		t.Fatal("old item should be deleted")
	}
	if _, ok := st.Get("recent"); !ok {
		t.Fatal("recent item should remain")
	}
	deleted, err = st.ClearPurchased(nil)
	if err != nil || deleted != 1 {
		t.Fatalf("ClearPurchased all = %d, %v", deleted, err)
	}
	if st.Count() != 1 {
		t.Fatalf("Count = %d", st.Count())
	}
}

func TestStorePersistsAndReloads(t *testing.T) {
	file := filepath.Join(t.TempDir(), "shopping.json")
	st, err := NewStore(file, 10, "EUR")
	if err != nil {
		t.Fatal(err)
	}
	item := testItem("a", "Leche", "frescos")
	item.DueDate = stringPtr("2026-11-30")
	item.Unit = stringPtr("l")
	item.PriceMinor = int64Ptr(120)
	item.Details = "Llamar antes"
	if _, err := st.Create(item); err != nil {
		t.Fatal(err)
	}

	reloaded, err := NewStore(file, 10, "USD")
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reloaded.Get("a")
	if !ok || got.Title != "Leche" || got.Currency != "USD" || got.Unit == nil || *got.Unit != "l" {
		t.Fatalf("reloaded = %+v", got)
	}
}

func TestStoreDefaultMaxItems(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "shopping.json"), 0, "EUR")
	if err != nil {
		t.Fatal(err)
	}
	if st.MaxItems() != DefaultMaxItems {
		t.Fatalf("MaxItems = %d, want %d", st.MaxItems(), DefaultMaxItems)
	}
}

func TestStoreMaxItems1000(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "shopping.json"), DefaultMaxItems, "EUR")
	if err != nil {
		t.Fatal(err)
	}
	items := make([]Item, DefaultMaxItems)
	for i := range items {
		items[i] = testItem(fmt.Sprintf("id%04d", i), "Item")
	}
	_, created, existing, err := st.CreateMany(items)
	if err != nil || created != DefaultMaxItems || existing != 0 {
		t.Fatalf("CreateMany = created %d, existing %d, err %v", created, existing, err)
	}
	if st.Count() != DefaultMaxItems {
		t.Fatalf("Count = %d", st.Count())
	}
	if _, _, _, err := st.CreateMany([]Item{testItem("overflow", "Overflow")}); !errors.Is(err, ErrItemLimit) {
		t.Fatalf("overflow error = %v", err)
	}
}
