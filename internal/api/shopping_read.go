package api

import (
	"encoding/json"
	"net/http"

	"hnmd/internal/shopping"
)

func (h *ShoppingHandler) Index(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeShoppingMethodNotAllowed(w, http.MethodGet)
		return
	}

	filter, err := h.parseShoppingFilter(r)
	if err != nil {
		writeShoppingValidationError(w, err)
		return
	}
	if !h.validateShoppingFilter(w, filter) {
		return
	}
	items := h.store.Snapshot()
	modified := h.shoppingIndexModified()
	now := h.nowTime()
	tagCounts, counts, _ := shopping.ComputeTagCountsWith(items, shopping.CountOptions{Now: now, DueDays: filter.DueDays, Location: filter.Location})
	allItems := shopping.FilterItemsAt(items, filter, now)
	if allItems == nil {
		allItems = []shopping.Item{}
	}

	limit := parseLimitParam(r, shoppingDefaultLimit, shoppingMaxLimit)
	offset := parseOffset(r)
	start, end := pageBounds(len(allItems), offset, limit)
	pageItems := append([]shopping.Item{}, allItems[start:end]...)
	hasMore := end < len(allItems)

	responseFilter := shoppingFilterJSON{Status: filter.Status, DueDays: filter.DueDays}
	if filter.Tag != "" {
		value := filter.Tag
		responseFilter.Tag = &value
	}
	resp := struct {
		SchemaVersion int                 `json:"schema_version"`
		GeneratedAt   string              `json:"generated_at"`
		Filter        shoppingFilterJSON  `json:"filter"`
		Counts        shopping.Counts     `json:"counts"`
		Totals        shopping.Totals     `json:"totals"`
		Tags          []shopping.TagCount `json:"tags"`
		Offset        int                 `json:"offset"`
		Limit         int                 `json:"limit"`
		ReturnedCount int                 `json:"returned_count"`
		Truncated     bool                `json:"truncated"`
		HasMore       bool                `json:"has_more"`
		NextOffset    *int                `json:"next_offset"`
		Items         []shopping.Item     `json:"items"`
	}{
		SchemaVersion: 1,
		GeneratedAt:   h.shoppingIndexGeneratedAt(modified),
		Filter:        responseFilter,
		Counts:        counts,
		Totals:        shopping.ComputeTotals(items, h.shoppingCurrency()),
		Tags:          tagCounts,
		Offset:        start,
		Limit:         limit,
		ReturnedCount: len(pageItems),
		HasMore:       hasMore,
		Items:         pageItems,
	}
	if hasMore {
		next := end
		resp.NextOffset = &next
	}

	// Drop items from the tail first, then tag summaries, until it fits.
	_, sizeTruncated, err := marshalWithin(h.maxIndexBytes, &resp, func() bool {
		return dropLast(&resp.Items) || dropLast(&resp.Tags)
	})
	if err != nil {
		writeShoppingError(w, http.StatusInternalServerError, "internal_error", "failed to encode response", "", "")
		return
	}
	resp.ReturnedCount = len(resp.Items)
	resp.HasMore = start+len(resp.Items) < len(allItems)
	resp.Truncated = hasMore || sizeTruncated || resp.HasMore
	resp.NextOffset = nil
	if resp.HasMore {
		next := start + len(resp.Items)
		resp.NextOffset = &next
	}
	data, err := json.Marshal(resp)
	if err != nil {
		writeShoppingError(w, http.StatusInternalServerError, "internal_error", "failed to encode response", "", "")
		return
	}
	h.writeShoppingIndexJSON(w, r, data, modified)
}

func (h *ShoppingHandler) Tags(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeShoppingMethodNotAllowed(w, http.MethodGet)
		return
	}
	days, err := parseDueDays(r)
	if err != nil {
		writeShoppingValidationError(w, err)
		return
	}
	location, err := parseShoppingTimezone(r, h.defaultLocation)
	if err != nil {
		writeShoppingValidationError(w, err)
		return
	}
	items := h.store.Snapshot()
	modified := h.shoppingIndexModified()
	allTags, counts, untagged := shopping.ComputeTagCountsWith(items, shopping.CountOptions{Now: h.nowTime(), DueDays: days, Location: location})
	limit := parseLimitParam(r, shoppingDefaultLimit, shoppingMaxLimit)
	offset := parseOffset(r)
	start, end := pageBounds(len(allTags), offset, limit)
	tags := make([]shopping.TagCount, 0, end-start)
	tags = append(tags, allTags[start:end]...)
	hasMore := end < len(allTags)
	resp := struct {
		SchemaVersion int                 `json:"schema_version"`
		GeneratedAt   string              `json:"generated_at"`
		Counts        shopping.Counts     `json:"counts"`
		Totals        shopping.Totals     `json:"totals"`
		Tags          []shopping.TagCount `json:"tags"`
		Untagged      shopping.Counts     `json:"untagged"`
		Offset        int                 `json:"offset"`
		Limit         int                 `json:"limit"`
		ReturnedCount int                 `json:"returned_count"`
		Truncated     bool                `json:"truncated"`
		HasMore       bool                `json:"has_more"`
		NextOffset    *int                `json:"next_offset"`
	}{
		SchemaVersion: 1,
		GeneratedAt:   h.shoppingIndexGeneratedAt(modified),
		Counts:        counts,
		Totals:        shopping.ComputeTotals(items, h.shoppingCurrency()),
		Tags:          tags,
		Untagged:      untagged,
		Offset:        start,
		Limit:         limit,
		ReturnedCount: len(tags),
		HasMore:       hasMore,
	}
	if hasMore {
		next := end
		resp.NextOffset = &next
	}
	_, sizeTruncated, err := marshalWithin(h.maxIndexBytes, &resp, func() bool { return dropLast(&resp.Tags) })
	if err != nil {
		writeShoppingError(w, http.StatusInternalServerError, "internal_error", "failed to encode response", "", "")
		return
	}
	resp.ReturnedCount = len(resp.Tags)
	resp.HasMore = start+len(resp.Tags) < len(allTags)
	resp.Truncated = hasMore || sizeTruncated || resp.HasMore
	resp.NextOffset = nil
	if resp.HasMore {
		next := start + len(resp.Tags)
		resp.NextOffset = &next
	}
	data, err := json.Marshal(resp)
	if err != nil {
		writeShoppingError(w, http.StatusInternalServerError, "internal_error", "failed to encode response", "", "")
		return
	}
	h.writeShoppingIndexJSON(w, r, data, modified)
}

type shoppingFilterJSON struct {
	Tag     *string `json:"tag"`
	Status  string  `json:"status"`
	DueDays int     `json:"due_days,omitempty"`
}
