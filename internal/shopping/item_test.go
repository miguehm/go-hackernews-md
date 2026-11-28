package shopping

import (
	"errors"
	"math"
	"testing"
	"time"

	"hnmd/internal/todo"
)

func testItem(id, title string, tags ...string) Item {
	return Item{
		ID:        id,
		Title:     title,
		Tags:      tags,
		Quantity:  1,
		Currency:  "EUR",
		CreatedAt: "2026-11-28T09:00:00Z",
		UpdatedAt: "2026-11-28T09:00:00Z",
		Revision:  1,
	}
}

func int64Ptr(v int64) *int64    { return &v }
func stringPtr(v string) *string { return &v }

func TestNormalizeQuantity(t *testing.T) {
	tests := []struct {
		name    string
		value   float64
		want    float64
		wantErr bool
	}{
		{name: "one", value: 1, want: 1},
		{name: "minimum", value: 0.001, want: 0.001},
		{name: "three decimals", value: 1.234, want: 1.234},
		{name: "maximum", value: 9999, want: 9999},
		{name: "too small", value: 0.0009, wantErr: true},
		{name: "too large", value: 10000, wantErr: true},
		{name: "four decimals", value: 1.2345, wantErr: true},
		{name: "nan", value: math.NaN(), wantErr: true},
		{name: "inf", value: math.Inf(1), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NormalizeQuantity(tt.value)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("want error, got %v", got)
				}
				var validation *todo.ValidationError
				if !errors.As(err, &validation) || validation.Field != "quantity" {
					t.Fatalf("error = %v, want quantity validation error", err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("NormalizeQuantity(%v) = %v, %v; want %v", tt.value, got, err, tt.want)
			}
		})
	}
}

func TestNormalizeUnit(t *testing.T) {
	got, err := NormalizeUnit(stringPtr(" KG "))
	if err != nil || got == nil || *got != "kg" {
		t.Fatalf("NormalizeUnit = %v, %v", got, err)
	}
	got, err = NormalizeUnit(stringPtr(""))
	if err != nil || got != nil {
		t.Fatalf("empty unit = %v, %v", got, err)
	}
	if _, err := NormalizeUnit(stringPtr("kilo gramo")); err == nil {
		t.Fatal("want invalid unit error")
	}
	if _, err := NormalizeUnit(stringPtr("a-very-long-unit-name")); err == nil {
		t.Fatal("want invalid unit error")
	}
}

func TestNormalizePriceMinor(t *testing.T) {
	got, err := NormalizePriceMinor(int64Ptr(0))
	if err != nil || got == nil || *got != 0 {
		t.Fatalf("price 0 = %v, %v", got, err)
	}
	if _, err := NormalizePriceMinor(int64Ptr(-1)); err == nil {
		t.Fatal("want invalid price error")
	}
	if _, err := NormalizePriceMinor(int64Ptr(MaxPriceMinor + 1)); err == nil {
		t.Fatal("want invalid price error")
	}
}

func TestFilterItemsAndCounts(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	items := []Item{
		testItem("1", "Patatas", "frescos"),
		testItem("2", "Leche", "frescos", "urgente"),
		testItem("3", "Detergente", "limpieza"),
		testItem("4", "Pilas"),
	}
	items[0].DueDate = stringPtr("2026-11-27")
	items[1].DueDate = stringPtr("2026-11-29")
	items[2].DueDate = stringPtr("2026-12-10")
	items[3].Purchased = true
	items[3].PurchasedAt = stringPtr("2026-11-28T09:30:00Z")

	counts := ComputeCountsWith(items, CountOptions{Now: now})
	if counts.Open != 3 || counts.Purchased != 1 || counts.Total != 4 || counts.Overdue != 1 || counts.DueSoon != 1 {
		t.Fatalf("counts = %+v", counts)
	}

	filtered := FilterItemsAt(items, Filter{Tag: "frescos", Status: "all", Location: time.UTC}, now)
	if len(filtered) != 2 || filtered[0].ID != "1" || filtered[1].ID != "2" {
		t.Fatalf("filtered = %+v", filtered)
	}

	overdue := FilterItemsAt(items, Filter{Status: "overdue", Location: time.UTC}, now)
	if len(overdue) != 1 || overdue[0].ID != "1" {
		t.Fatalf("overdue = %+v", overdue)
	}

	purchased := FilterItemsAt(items, Filter{Status: "purchased", Location: time.UTC}, now)
	if len(purchased) != 1 || purchased[0].ID != "4" {
		t.Fatalf("purchased = %+v", purchased)
	}
}

func TestTagCountsAndTotals(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	items := []Item{
		testItem("1", "Patatas", "frescos"),
		testItem("2", "Leche", "frescos", "urgente"),
		testItem("3", "Pilas"),
	}
	items[0].PriceMinor = int64Ptr(240)
	items[1].PriceMinor = int64Ptr(120)
	items[2].Purchased = true
	items[2].PurchasedAt = stringPtr("2026-11-28T09:30:00Z")
	items[2].PriceMinor = int64Ptr(50)

	tags, counts, untagged := ComputeTagCountsWith(items, CountOptions{Now: now})
	if len(tags) != 2 || tags[0].Tag != "frescos" || tags[0].Open != 2 || tags[0].Purchased != 0 || tags[0].Total != 2 {
		t.Fatalf("tags = %+v", tags)
	}
	if tags[1].Tag != "urgente" || tags[1].Open != 1 {
		t.Fatalf("tags = %+v", tags)
	}
	if untagged.Total != 1 || untagged.Purchased != 1 {
		t.Fatalf("untagged = %+v", untagged)
	}
	if counts.Open != 2 || counts.Purchased != 1 {
		t.Fatalf("counts = %+v", counts)
	}

	totals := ComputeTotals(items, "EUR")
	if totals.OpenMinor != 360 || totals.PurchasedMinor != 50 || totals.TotalMinor != 410 || totals.UnpricedOpen != 0 {
		t.Fatalf("totals = %+v", totals)
	}
}

func TestSortItems(t *testing.T) {
	items := []Item{
		testItem("5", "B", "zeta"),
		testItem("4", "A", "alfa"),
		testItem("3", "C"),
		testItem("2", "D", "alfa"),
		testItem("1", "E", "alfa"),
	}
	items[0].Purchased = true
	items[0].PurchasedAt = stringPtr("2026-11-28T12:00:00Z")
	items[1].Purchased = true
	items[1].PurchasedAt = stringPtr("2026-11-28T13:00:00Z")
	items[2].DueDate = stringPtr("2026-11-30")
	items[3].DueDate = stringPtr("2026-11-29")
	items[4].DueDate = stringPtr("2026-11-29")

	sorted := SortItems(items)
	want := []string{"2", "1", "3", "4", "5"}
	for i, id := range want {
		if sorted[i].ID != id {
			t.Fatalf("sorted = %v, want %v", ids(sorted), want)
		}
	}
}

func ids(items []Item) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = item.ID
	}
	return out
}
