package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"hnmd/internal/shopping"
	"hnmd/internal/store"
)

// renderMarkdown renders items as of now, the request's single reference time,
// so filters, counters and the header can never straddle midnight. Header
// counters are scoped to the requested tag (all statuses), matching the
// contract examples; the JSON indexes keep global counters.
func (h *ShoppingHandler) renderMarkdown(items []shopping.Item, filter shopping.Filter, now time.Time) (string, bool) {
	filtered := shopping.FilterItemsAt(items, filter, now)
	headerItems := items
	if filter.Tag != "" {
		headerFilter := filter
		headerFilter.Status = "all"
		headerItems = shopping.FilterItemsAt(items, headerFilter, now)
	}
	counts := shopping.ComputeCountsWith(headerItems, shopping.CountOptions{Now: now, DueDays: filter.DueDays, Location: filter.Location})
	totals := shopping.ComputeTotals(headerItems, h.shoppingCurrency())
	generatedAt := displayTime(now, filter.Location)
	truncated := false
	for {
		markdown := shopping.RenderMarkdown(filtered, shopping.RenderOptions{
			Filter:      filter,
			Counts:      counts,
			Totals:      totals,
			GeneratedAt: generatedAt,
			Truncated:   truncated,
		})
		if len(markdown) <= h.maxMarkdown {
			return markdown, truncated
		}
		if len(filtered) == 0 {
			return shopping.RenderMarkdown(nil, shopping.RenderOptions{
				Filter:      filter,
				Counts:      counts,
				Totals:      totals,
				GeneratedAt: generatedAt,
				Truncated:   true,
			}), true
		}
		filtered = filtered[:len(filtered)-1]
		truncated = true
	}
}

func (h *ShoppingHandler) serveMarkdown(w http.ResponseWriter, r *http.Request, pathTag, filename string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeShoppingMethodNotAllowed(w, "GET, HEAD")
		return
	}
	filter, err := h.parseShoppingFilter(r)
	if err != nil {
		writeShoppingValidationError(w, err)
		return
	}
	if pathTag != "" {
		filter.Tag = pathTag
	}
	filter = filter.Normalized()
	if !h.validateShoppingFilter(w, filter) {
		return
	}

	items := h.store.Snapshot()
	now := h.nowTime()
	markdown, _ := h.renderMarkdown(items, filter, now)
	h.writeShoppingMarkdown(w, r, markdown, filename)
}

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

func (h *ShoppingHandler) Markdown(w http.ResponseWriter, r *http.Request) {
	h.serveMarkdown(w, r, "", "shopping.md")
}

func (h *ShoppingHandler) TagsMarkdown(w http.ResponseWriter, r *http.Request) {
	rawTag := r.PathValue("tag")
	if !strings.HasSuffix(rawTag, ".md") {
		writeShoppingError(w, http.StatusNotFound, "not_found", "Tag not found", "", "")
		return
	}
	tag := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(rawTag, ".md")))
	filename := "shopping-" + tag + ".md"
	h.serveMarkdown(w, r, tag, filename)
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

func (h *ShoppingHandler) absoluteURL(r *http.Request, path string) string {
	base := h.publicBaseURL
	if base == "" {
		scheme := "https"
		if r.TLS == nil {
			scheme = "http"
		}
		base = scheme + "://" + r.Host
	}
	return base + path
}

func (h *ShoppingHandler) Top(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeShoppingMethodNotAllowed(w, http.MethodGet)
		return
	}

	location, err := parseShoppingTimezone(r, h.defaultLocation)
	if err != nil {
		writeShoppingValidationError(w, err)
		return
	}
	items := h.store.Snapshot()
	now := h.nowTime()
	nowRFC3339 := now.UTC().Format(time.RFC3339)
	open := shopping.FilterItemsAt(items, shopping.Filter{Status: "open", Location: location}, now)
	updatedAt := nowRFC3339
	if last := h.store.LastModified(); !last.IsZero() {
		updatedAt = last.UTC().Format(time.RFC3339)
	}

	indexItems := make([]store.IndexItem, 0, 1+len(items))
	markdownAll, _ := h.renderMarkdown(items, shopping.Filter{Status: "open", Location: location}, now)
	indexItems = append(indexItems, h.topItem(r, "shopping", 1, fmt.Sprintf("Compra (%d pendientes)", len(open)), "/v1/shopping.md", "shopping.md", markdownAll, updatedAt))

	if r.URL.Query().Get("tags") == "true" {
		tagCounts, _, _ := shopping.ComputeTagCountsWith(items, shopping.CountOptions{Now: now, Location: location})
		for _, tagCount := range tagCounts {
			if tagCount.Open == 0 {
				continue
			}
			path := "/v1/shopping/tags/" + tagCount.Tag + ".md"
			filename := "shopping-" + tagCount.Tag + ".md"
			filter := shopping.Filter{Tag: tagCount.Tag, Status: "open", Location: location}
			markdown, _ := h.renderMarkdown(items, filter, now)
			id := "shopping-tag-" + tagCount.Tag
			indexItems = append(indexItems, h.topItem(r, id, len(indexItems)+1, fmt.Sprintf("#%s (%d pendientes)", tagCount.Tag, tagCount.Open), path, filename, markdown, updatedAt))
		}
	}

	resp := store.IndexResponse{
		SchemaVersion:          1,
		GeneratedAt:            nowRFC3339,
		NextRefreshAt:          nil,
		RefreshIntervalSeconds: nil,
		ReturnedCount:          len(indexItems),
		Truncated:              false,
		Items:                  indexItems,
	}
	data, _, err := marshalWithin(h.maxIndexBytes, &resp, func() bool {
		if !dropLast(&resp.Items) {
			return false
		}
		resp.ReturnedCount = len(resp.Items)
		resp.Truncated = true
		return true
	})
	if err != nil {
		writeShoppingError(w, http.StatusInternalServerError, "internal_error", "failed to encode response", "", "")
		return
	}
	writeShoppingJSON(w, http.StatusOK, data)
}

func (h *ShoppingHandler) topItem(r *http.Request, id string, rank int, title, contentPath, filename, markdown, updatedAt string) store.IndexItem {
	contentType := "text/markdown; charset=utf-8"
	contentURL := contentPath
	hnURL := h.absoluteURL(r, contentPath)
	length := len(markdown)
	return store.IndexItem{
		ID:                id,
		Rank:              rank,
		Type:              "shopping",
		Title:             title,
		HNURL:             hnURL,
		URL:               nil,
		By:                nil,
		Score:             nil,
		Descendants:       nil,
		PublishedAt:       nil,
		Domain:            nil,
		ContentStatus:     store.StatusOK,
		ContentError:      nil,
		ContentURL:        &contentURL,
		ContentType:       &contentType,
		SuggestedFilename: &filename,
		ContentLength:     &length,
		UpdatedAt:         &updatedAt,
	}
}

type shoppingFilterJSON struct {
	Tag     *string `json:"tag"`
	Status  string  `json:"status"`
	DueDays int     `json:"due_days,omitempty"`
}
