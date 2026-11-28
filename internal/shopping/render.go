package shopping

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

type RenderOptions struct {
	Filter      Filter
	Counts      Counts
	Totals      Totals
	GeneratedAt string
	Truncated   bool
}

func RenderMarkdown(items []Item, options RenderOptions) string {
	f := options.Filter.Normalized()
	ordered := SortItems(items)

	var b strings.Builder
	heading := "# Compra"
	if f.Tag != "" {
		heading += " — #" + f.Tag
	}
	fmt.Fprintf(&b, "%s\n\n", heading)
	fmt.Fprintf(&b, "> %d pendientes · %d comprados · ~%s · %d sin precio · %s\n",
		options.Counts.Open,
		options.Counts.Purchased,
		formatMoney(options.Totals.OpenMinor, options.Totals.Currency),
		options.Totals.UnpricedOpen,
		options.GeneratedAt,
	)
	if options.Truncated {
		b.WriteString("> Lista truncada.\n")
	}
	b.WriteString("\n")

	if len(ordered) == 0 {
		b.WriteString("_No hay ítems._\n")
		return strings.TrimRight(b.String(), "\n") + "\n"
	}

	open, purchased := splitByStatus(ordered)
	if f.Tag != "" {
		renderFlat(&b, ordered, f.Tag)
	} else {
		renderGroups(&b, open, purchased)
	}

	return strings.TrimRight(b.String(), "\n") + "\n"
}

func renderFlat(b *strings.Builder, items []Item, skipTag string) {
	for _, item := range items {
		writeItem(b, item, skipTag)
	}
}

func renderGroups(b *strings.Builder, open, purchased []Item) {
	wroteSection := false
	current := ""
	for _, item := range open {
		tag := primaryTag(item)
		if !wroteSection || tag != current {
			if wroteSection {
				b.WriteString("\n")
			}
			if tag == "" {
				b.WriteString("## Sin etiqueta\n")
			} else {
				fmt.Fprintf(b, "## #%s\n", tag)
			}
			current = tag
			wroteSection = true
		}
		writeItem(b, item, tag)
	}

	if len(purchased) > 0 {
		if wroteSection {
			b.WriteString("\n")
		}
		b.WriteString("## Comprados\n")
		for _, item := range purchased {
			writeItem(b, item, "")
		}
		wroteSection = true
	}
	if !wroteSection {
		b.WriteString("_No hay ítems._\n")
	}
}

func writeItem(b *strings.Builder, item Item, skipTag string) {
	marker := "[ ]"
	if item.Purchased {
		marker = "[x]"
	}
	fmt.Fprintf(b, "- %s %s", marker, formatQuantity(item.Quantity))
	if item.Unit != nil && *item.Unit != "" {
		fmt.Fprintf(b, " %s", *item.Unit)
	}
	fmt.Fprintf(b, " %s", escapeMarkdown(item.Title))
	for _, tag := range item.Tags {
		if skipTag != "" && tag == skipTag {
			continue
		}
		fmt.Fprintf(b, " #%s", tag)
	}
	if item.PriceMinor != nil {
		fmt.Fprintf(b, " — %s", formatMoney(*item.PriceMinor, item.Currency))
	}
	if due, ok := DueDateOf(item); ok {
		fmt.Fprintf(b, " (vence %s)", due)
	}
	b.WriteString("\n")
	if item.Details != "" {
		for _, line := range strings.Split(item.Details, "\n") {
			fmt.Fprintf(b, "  %s\n", escapeDetails(line))
		}
	}
}

func splitByStatus(items []Item) ([]Item, []Item) {
	var open, purchased []Item
	for _, item := range items {
		if item.Purchased {
			purchased = append(purchased, item)
		} else {
			open = append(open, item)
		}
	}
	return open, purchased
}

func formatQuantity(value float64) string {
	text := strconv.FormatFloat(value, 'f', 3, 64)
	text = strings.TrimRight(text, "0")
	text = strings.TrimRight(text, ".")
	if text == "" {
		text = "0"
	}
	return strings.ReplaceAll(text, ".", ",")
}

func formatMoney(minor int64, currency string) string {
	if currency == "" {
		currency = DefaultCurrency
	}
	digits := currencyDigits(currency)
	divisor := math.Pow(10, float64(digits))
	text := strconv.FormatFloat(float64(minor)/divisor, 'f', digits, 64)
	text = strings.ReplaceAll(text, ".", ",")
	return text + " " + currencySymbol(currency)
}

func currencyDigits(currency string) int {
	switch currency {
	case "BHD", "IQD", "JOD", "KWD", "LYD", "OMR", "TND":
		return 3
	case "BIF", "CLP", "DJF", "GNF", "ISK", "JPY", "KMF", "KRW", "PYG", "RWF", "UGX", "UYI", "VND", "VUV", "XAF", "XOF", "XPF":
		return 0
	default:
		return 2
	}
}

func currencySymbol(currency string) string {
	switch currency {
	case "EUR":
		return "€"
	case "USD":
		return "$"
	case "GBP":
		return "£"
	case "JPY":
		return "¥"
	default:
		return currency
	}
}

func escapeDetails(value string) string {
	var b strings.Builder
	for _, r := range value {
		switch r {
		case '\\', '`', '*', '_', '[', ']', '<', '>', '#':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func escapeMarkdown(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	var b strings.Builder
	for _, r := range value {
		switch r {
		case '\\', '`', '*', '_', '[', ']', '<', '>', '#':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
