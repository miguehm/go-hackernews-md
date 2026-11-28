package shopping

import (
	"testing"
	"time"
)

func renderFixture() []Item {
	a := testItem("a", "Patatas", "frescos")
	a.Quantity = 2
	a.Unit = stringPtr("kg")
	a.PriceMinor = int64Ptr(240)
	a.DueDate = stringPtr("2026-11-30")

	b := testItem("b", "Leche entera", "frescos", "urgente")
	b.Unit = stringPtr("l")
	b.PriceMinor = int64Ptr(120)
	b.DueDate = stringPtr("2026-11-29")

	c := testItem("c", "Detergente", "limpieza")
	c.Unit = stringPtr("pack")
	c.PriceMinor = int64Ptr(899)

	d := testItem("d", "Pilas AAA")
	d.Tags = []string{}

	e := testItem("e", "Bote tomate frito")
	e.Tags = []string{}
	e.PriceMinor = int64Ptr(110)
	e.Purchased = true
	e.PurchasedAt = stringPtr("2026-11-28T11:00:00Z")

	return []Item{a, b, c, d, e}
}

func TestRenderMarkdown(t *testing.T) {
	items := renderFixture()
	counts := ComputeCounts(items)
	totals := ComputeTotals(items, "EUR")
	got := RenderMarkdown(items, RenderOptions{
		Filter:      Filter{Status: "all"},
		Counts:      counts,
		Totals:      totals,
		GeneratedAt: "2026-11-28 10:00",
	})
	want := `# Compra

> 4 pendientes · 1 comprados · ~12,59 € · 1 sin precio · 2026-11-28 10:00

## #frescos
- [ ] 1 l Leche entera #urgente — 1,20 € (vence 2026-11-29)
- [ ] 2 kg Patatas — 2,40 € (vence 2026-11-30)

## #limpieza
- [ ] 1 pack Detergente — 8,99 €

## Sin etiqueta
- [ ] 1 Pilas AAA

## Comprados
- [x] 1 Bote tomate frito — 1,10 €
`
	if got != want {
		t.Fatalf("markdown =\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderMarkdownByTag(t *testing.T) {
	items := renderFixture()
	filter := Filter{Tag: "frescos", Status: "all"}
	headerItems := FilterItemsAt(items, filter, time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC))
	counts := ComputeCounts(headerItems)
	totals := ComputeTotals(headerItems, "EUR")
	got := RenderMarkdown(headerItems, RenderOptions{
		Filter:      filter,
		Counts:      counts,
		Totals:      totals,
		GeneratedAt: "2026-11-28 10:00",
	})
	want := `# Compra — #frescos

> 2 pendientes · 0 comprados · ~3,60 € · 0 sin precio · 2026-11-28 10:00

- [ ] 1 l Leche entera #urgente — 1,20 € (vence 2026-11-29)
- [ ] 2 kg Patatas — 2,40 € (vence 2026-11-30)
`
	if got != want {
		t.Fatalf("markdown =\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderMarkdownEmpty(t *testing.T) {
	got := RenderMarkdown(nil, RenderOptions{
		Filter:      Filter{Status: "open"},
		Counts:      Counts{},
		Totals:      Totals{Currency: "EUR"},
		GeneratedAt: "2026-11-28 10:00",
	})
	want := `# Compra

> 0 pendientes · 0 comprados · ~0,00 € · 0 sin precio · 2026-11-28 10:00

_No hay ítems._
`
	if got != want {
		t.Fatalf("markdown =\n%s\nwant:\n%s", got, want)
	}
}

func TestFormatQuantityAndMoney(t *testing.T) {
	if got := formatQuantity(2); got != "2" {
		t.Fatalf("formatQuantity(2) = %q", got)
	}
	if got := formatQuantity(1.5); got != "1,5" {
		t.Fatalf("formatQuantity(1.5) = %q", got)
	}
	if got := formatQuantity(0.001); got != "0,001" {
		t.Fatalf("formatQuantity(0.001) = %q", got)
	}
	if got := formatMoney(240, "EUR"); got != "2,40 €" {
		t.Fatalf("formatMoney = %q", got)
	}
	if got := formatMoney(1000, "JPY"); got != "1000 ¥" {
		t.Fatalf("formatMoney JPY = %q", got)
	}
}
