package shopping

import (
	"sort"
	"time"

	"hnmd/internal/todo"
)

func FilterItems(items []Item, filter Filter) []Item {
	return FilterItemsAt(items, filter, time.Now())
}

// FilterItemsAt is the deterministic form used by tests and by callers that
// already computed "today".
func FilterItemsAt(items []Item, filter Filter, now time.Time) []Item {
	f := filter.Normalized()
	location := f.Location
	if location == nil {
		location = time.UTC
	}
	now = now.In(location)
	today := now.Format(todo.DueDateLayout)
	limit := now.AddDate(0, 0, f.DueDays).Format(todo.DueDateLayout)
	out := make([]Item, 0, len(items))
	for _, item := range items {
		if f.Tag != "" && !containsTag(item.Tags, f.Tag) {
			continue
		}
		switch f.Status {
		case "all":
			// Every item, regardless of status.
		case "purchased":
			if !item.Purchased {
				continue
			}
		case "due_soon", "overdue":
			if item.Purchased {
				continue
			}
			due, ok := DueDateOf(item)
			if !ok {
				continue
			}
			if f.Status == "overdue" && !isOverdue(due, today) {
				continue
			}
			if f.Status == "due_soon" && !isDueSoon(due, today, limit) {
				continue
			}
		default:
			if item.Purchased {
				continue
			}
		}
		out = append(out, CloneItem(item))
	}
	return SortItems(out)
}

// SortItems puts pending items first, grouped by primary tag and then by
// deadline, and purchased items last by purchased_at descending. Grouping by
// primary tag first keeps a Markdown aisle section contiguous.
func SortItems(items []Item) []Item {
	out := CloneItems(items)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Purchased != b.Purchased {
			return !a.Purchased
		}
		if !a.Purchased {
			ta, tb := primaryTag(a), primaryTag(b)
			if ta == "" && tb != "" {
				return false
			}
			if ta != "" && tb == "" {
				return true
			}
			if ta != tb {
				return ta < tb
			}
			da, aHasDue := DueDateOf(a)
			db, bHasDue := DueDateOf(b)
			if aHasDue != bHasDue {
				return aHasDue
			}
			if aHasDue && da != db {
				return da < db
			}
			if a.Title != b.Title {
				return a.Title < b.Title
			}
			if a.CreatedAt != b.CreatedAt {
				return a.CreatedAt < b.CreatedAt
			}
			return a.ID < b.ID
		}

		if a.PurchasedAt == nil && b.PurchasedAt != nil {
			return false
		}
		if a.PurchasedAt != nil && b.PurchasedAt == nil {
			return true
		}
		if a.PurchasedAt != nil && b.PurchasedAt != nil && *a.PurchasedAt != *b.PurchasedAt {
			return *a.PurchasedAt > *b.PurchasedAt
		}
		if a.Title != b.Title {
			return a.Title < b.Title
		}
		if a.CreatedAt != b.CreatedAt {
			return a.CreatedAt < b.CreatedAt
		}
		return a.ID < b.ID
	})
	return out
}

func ComputeCounts(items []Item) Counts {
	return ComputeCountsWith(items, CountOptions{})
}

func ComputeCountsWith(items []Item, options CountOptions) Counts {
	opts := options.normalized()
	today := opts.Now.Format(todo.DueDateLayout)
	limit := opts.Now.AddDate(0, 0, opts.DueDays).Format(todo.DueDateLayout)

	var out Counts
	for _, item := range items {
		out.Total++
		if item.Purchased {
			out.Purchased++
			continue
		}
		out.Open++
		if due, ok := DueDateOf(item); ok {
			switch {
			case isOverdue(due, today):
				out.Overdue++
			case isDueSoon(due, today, limit):
				out.DueSoon++
			}
		}
	}
	return out
}

func ComputeTagCounts(items []Item) ([]TagCount, Counts, Counts) {
	return ComputeTagCountsWith(items, CountOptions{})
}

func ComputeTagCountsWith(items []Item, options CountOptions) ([]TagCount, Counts, Counts) {
	opts := options.normalized()
	today := opts.Now.Format(todo.DueDateLayout)
	limit := opts.Now.AddDate(0, 0, opts.DueDays).Format(todo.DueDateLayout)

	byTag := make(map[string]*TagCount)
	var untagged Counts

	for _, item := range items {
		due, hasDue := DueDateOf(item)
		overdue := hasDue && isOverdue(due, today)
		dueSoon := hasDue && isDueSoon(due, today, limit)

		addDue := func(overdueField, dueSoonField *int) {
			if overdue {
				*overdueField++
			} else if dueSoon {
				*dueSoonField++
			}
		}
		if len(item.Tags) == 0 {
			if item.Purchased {
				untagged.Purchased++
			} else {
				untagged.Open++
				addDue(&untagged.Overdue, &untagged.DueSoon)
			}
			untagged.Total++
			continue
		}
		for _, tag := range item.Tags {
			entry, ok := byTag[tag]
			if !ok {
				entry = &TagCount{Tag: tag}
				byTag[tag] = entry
			}
			if item.Purchased {
				entry.Purchased++
			} else {
				entry.Open++
				addDue(&entry.Overdue, &entry.DueSoon)
			}
			entry.Total++
		}
	}

	names := make([]string, 0, len(byTag))
	for name := range byTag {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]TagCount, 0, len(names))
	for _, name := range names {
		out = append(out, *byTag[name])
	}
	return out, ComputeCountsWith(items, options), untagged
}

func ComputeTotals(items []Item, currency string) Totals {
	if currency == "" {
		currency = DefaultCurrency
	}
	out := Totals{Currency: currency}
	for _, item := range items {
		if item.Purchased {
			if item.PriceMinor != nil {
				out.PurchasedMinor += *item.PriceMinor
			}
			continue
		}
		if item.PriceMinor == nil {
			out.UnpricedOpen++
			continue
		}
		out.OpenMinor += *item.PriceMinor
	}
	out.TotalMinor = out.OpenMinor + out.PurchasedMinor
	return out
}

func primaryTag(item Item) string {
	if len(item.Tags) == 0 {
		return ""
	}
	return item.Tags[0]
}

func containsTag(tags []string, wanted string) bool {
	for _, tag := range tags {
		if tag == wanted {
			return true
		}
	}
	return false
}
