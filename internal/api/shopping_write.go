package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"hnmd/internal/shopping"
	"hnmd/internal/todo"
)

type createShoppingItemRequest struct {
	ID         string   `json:"id"`
	Text       string   `json:"text"`
	Tags       []string `json:"tags"`
	Details    string   `json:"details"`
	DueDate    *string  `json:"due_date"`
	Quantity   *float64 `json:"quantity"`
	Unit       *string  `json:"unit"`
	PriceMinor *int64   `json:"price_minor"`
	Purchased  bool     `json:"purchased"`
}

type createShoppingItemsBulkRequest struct {
	Items []createShoppingItemRequest `json:"items"`
}

type updateShoppingItemRequest struct {
	Text       *string         `json:"text"`
	Tags       *[]string       `json:"tags"`
	Details    *string         `json:"details"`
	DueDate    json.RawMessage `json:"due_date"`
	Quantity   *float64        `json:"quantity"`
	Unit       json.RawMessage `json:"unit"`
	PriceMinor json.RawMessage `json:"price_minor"`
	Purchased  *bool           `json:"purchased"`
}

type updateShoppingItemsBulkRequest struct {
	IDs       []string `json:"ids"`
	Purchased *bool    `json:"purchased"`
}

func (h *ShoppingHandler) Items(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeShoppingMethodNotAllowed(w, http.MethodPost)
		return
	}
	h.CreateItem(w, r)
}

func (h *ShoppingHandler) CreateItem(w http.ResponseWriter, r *http.Request) {
	if !h.requireWrites(w) {
		return
	}
	var req createShoppingItemRequest
	if !h.decodeShoppingJSON(w, r, &req) {
		return
	}

	item, err := h.buildCreateItem(req, h.nowRFC3339())
	if err != nil {
		writeShoppingValidationError(w, err)
		return
	}

	providedID := strings.TrimSpace(req.ID)
	var created shopping.Item
	status := http.StatusCreated
	if providedID == "" {
		created, err = h.store.Create(item)
	} else {
		var wasCreated bool
		created, wasCreated, err = h.store.CreateWithID(item)
		if !wasCreated {
			status = http.StatusOK
		}
	}
	if errors.Is(err, shopping.ErrItemLimit) {
		writeShoppingError(w, http.StatusBadRequest, "invalid_request", "shopping item limit reached", "items", "")
		return
	}
	if err != nil {
		writeShoppingError(w, http.StatusInternalServerError, "internal_error", "failed to save shopping item", "", "")
		return
	}

	data, err := json.Marshal(created)
	if err != nil {
		writeShoppingError(w, http.StatusInternalServerError, "internal_error", "failed to encode response", "", "")
		return
	}
	w.Header().Set("Location", "/v1/shopping/items/"+created.ID)
	w.Header().Set("ETag", `"`+strconv.Itoa(created.Revision)+`"`)
	writeShoppingJSON(w, status, data)
}

func (h *ShoppingHandler) buildCreateItem(req createShoppingItemRequest, now string) (shopping.Item, error) {
	title, tags, err := todo.ParseText(req.Text, req.Tags)
	if err != nil {
		return shopping.Item{}, err
	}
	details := todo.NormalizeDetails(req.Details)
	if err := todo.ValidateDetails(details); err != nil {
		return shopping.Item{}, err
	}
	dueDate, err := todo.NormalizeDueDate(req.DueDate)
	if err != nil {
		return shopping.Item{}, err
	}
	quantity := 1.0
	if req.Quantity != nil {
		quantity, err = shopping.NormalizeQuantity(*req.Quantity)
		if err != nil {
			return shopping.Item{}, err
		}
	}
	unit, err := shopping.NormalizeUnit(req.Unit)
	if err != nil {
		return shopping.Item{}, err
	}
	price, err := shopping.NormalizePriceMinor(req.PriceMinor)
	if err != nil {
		return shopping.Item{}, err
	}

	providedID := strings.TrimSpace(req.ID)
	if providedID != "" && !shoppingItemIDPattern.MatchString(providedID) {
		return shopping.Item{}, &todo.ValidationError{Field: "id", Message: "invalid shopping item id"}
	}
	id := providedID
	if id == "" {
		id, err = shopping.NewID()
		if err != nil {
			return shopping.Item{}, fmt.Errorf("generate shopping item id: %w", err)
		}
	}

	item := shopping.Item{
		ID:         id,
		Title:      title,
		Tags:       tags,
		Details:    details,
		DueDate:    dueDate,
		Quantity:   quantity,
		Unit:       unit,
		PriceMinor: price,
		Currency:   h.shoppingCurrency(),
		Purchased:  req.Purchased,
		CreatedAt:  now,
		UpdatedAt:  now,
		Revision:   1,
	}
	if req.Purchased {
		value := now
		item.PurchasedAt = &value
	}
	return item, nil
}

func (h *ShoppingHandler) Item(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.GetItem(w, r)
	case http.MethodPatch:
		h.UpdateItem(w, r)
	case http.MethodDelete:
		h.DeleteItem(w, r)
	default:
		writeShoppingMethodNotAllowed(w, "GET, PATCH, DELETE")
	}
}

func (h *ShoppingHandler) GetItem(w http.ResponseWriter, r *http.Request) {
	id, ok := parseShoppingItemID(r.PathValue("id"))
	if !ok {
		writeShoppingError(w, http.StatusNotFound, "not_found", "Shopping item not found", "", r.PathValue("id"))
		return
	}
	item, found := h.store.Get(id)
	if !found {
		writeShoppingError(w, http.StatusNotFound, "not_found", "Shopping item not found", "", id)
		return
	}
	data, err := json.Marshal(item)
	if err != nil {
		writeShoppingError(w, http.StatusInternalServerError, "internal_error", "failed to encode response", "", "")
		return
	}
	w.Header().Set("ETag", `"`+strconv.Itoa(item.Revision)+`"`)
	w.Header().Set("Last-Modified", httpTimeFromRFC3339(item.UpdatedAt))
	writeShoppingJSON(w, http.StatusOK, data)
}

func mergeShoppingTextTags(existing, parsed []string) ([]string, error) {
	if len(parsed) == 0 {
		return existing, nil
	}
	return todo.NormalizeTags(append(append([]string(nil), existing...), parsed...))
}

func (h *ShoppingHandler) UpdateItem(w http.ResponseWriter, r *http.Request) {
	if !h.requireWrites(w) {
		return
	}
	id, ok := parseShoppingItemID(r.PathValue("id"))
	if !ok {
		writeShoppingError(w, http.StatusNotFound, "not_found", "Shopping item not found", "", r.PathValue("id"))
		return
	}
	condition, hasCondition, err := parseShoppingIfMatch(r)
	if err != nil {
		writeShoppingValidationError(w, err)
		return
	}
	if !hasCondition {
		writeShoppingIfMatchRequired(w)
		return
	}

	var req updateShoppingItemRequest
	if !h.decodeShoppingJSON(w, r, &req) {
		return
	}
	if req.Text == nil && req.Tags == nil && req.Details == nil && len(req.DueDate) == 0 &&
		req.Quantity == nil && len(req.Unit) == 0 && len(req.PriceMinor) == 0 && req.Purchased == nil {
		writeShoppingError(w, http.StatusBadRequest, "invalid_request", "at least one field is required", "body", "")
		return
	}

	updated, err := h.store.UpdateIfRevision(id, condition.revisions, condition.force, func(item *shopping.Item) error {
		if req.Text != nil {
			title, parsedTags, err := todo.ParseText(*req.Text, nil)
			if err != nil {
				return err
			}
			item.Title = title
			if req.Tags == nil {
				tags, err := mergeShoppingTextTags(item.Tags, parsedTags)
				if err != nil {
					return err
				}
				item.Tags = tags
			}
		}
		if req.Tags != nil {
			tags, err := todo.NormalizeTags(*req.Tags)
			if err != nil {
				return err
			}
			item.Tags = tags
		}
		if req.Details != nil {
			details := todo.NormalizeDetails(*req.Details)
			if err := todo.ValidateDetails(details); err != nil {
				return err
			}
			item.Details = details
		}
		if len(req.DueDate) > 0 {
			var value *string
			if err := json.Unmarshal(req.DueDate, &value); err != nil {
				return &todo.ValidationError{Field: "due_date", Message: "due_date must be a date string or null"}
			}
			dueDate, err := todo.NormalizeDueDate(value)
			if err != nil {
				return err
			}
			item.DueDate = dueDate
		}
		if req.Quantity != nil {
			quantity, err := shopping.NormalizeQuantity(*req.Quantity)
			if err != nil {
				return err
			}
			item.Quantity = quantity
		}
		if len(req.Unit) > 0 {
			var value *string
			if err := json.Unmarshal(req.Unit, &value); err != nil {
				return &todo.ValidationError{Field: "unit", Message: "unit must be a string or null"}
			}
			unit, err := shopping.NormalizeUnit(value)
			if err != nil {
				return err
			}
			item.Unit = unit
		}
		if len(req.PriceMinor) > 0 {
			var value *int64
			if err := json.Unmarshal(req.PriceMinor, &value); err != nil {
				return &todo.ValidationError{Field: "price_minor", Message: "price_minor must be an integer or null"}
			}
			price, err := shopping.NormalizePriceMinor(value)
			if err != nil {
				return err
			}
			item.PriceMinor = price
		}
		if req.Purchased != nil {
			if *req.Purchased != item.Purchased {
				item.Purchased = *req.Purchased
				if *req.Purchased {
					now := h.nowRFC3339()
					item.PurchasedAt = &now
				} else {
					item.PurchasedAt = nil
				}
			}
		}
		return nil
	})
	if errors.Is(err, shopping.ErrNotFound) {
		writeShoppingError(w, http.StatusNotFound, "not_found", "Shopping item not found", "", id)
		return
	}
	var conflict *shopping.RevisionConflictError
	if errors.As(err, &conflict) {
		writeShoppingRevisionConflict(w, conflict.CurrentRevision)
		return
	}
	if err != nil {
		writeShoppingValidationError(w, err)
		return
	}

	data, err := json.Marshal(updated)
	if err != nil {
		writeShoppingError(w, http.StatusInternalServerError, "internal_error", "failed to encode response", "", "")
		return
	}
	w.Header().Set("ETag", `"`+strconv.Itoa(updated.Revision)+`"`)
	w.Header().Set("Last-Modified", httpTimeFromRFC3339(updated.UpdatedAt))
	writeShoppingJSON(w, http.StatusOK, data)
}

func (h *ShoppingHandler) DeleteItem(w http.ResponseWriter, r *http.Request) {
	if !h.requireWrites(w) {
		return
	}
	id, ok := parseShoppingItemID(r.PathValue("id"))
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	condition, hasCondition, err := parseShoppingIfMatch(r)
	if err != nil {
		writeShoppingValidationError(w, err)
		return
	}
	if !hasCondition {
		writeShoppingIfMatchRequired(w)
		return
	}
	if err := h.store.DeleteIfRevision(id, condition.revisions, condition.force); err != nil {
		var conflict *shopping.RevisionConflictError
		if errors.As(err, &conflict) {
			writeShoppingRevisionConflict(w, conflict.CurrentRevision)
			return
		}
		writeShoppingError(w, http.StatusInternalServerError, "internal_error", "failed to delete shopping item", "", "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *ShoppingHandler) ItemsBulk(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		h.CreateItemsBulk(w, r)
	case http.MethodPatch:
		h.UpdateItemsBulk(w, r)
	default:
		writeShoppingMethodNotAllowed(w, "POST, PATCH")
	}
}

func (h *ShoppingHandler) CreateItemsBulk(w http.ResponseWriter, r *http.Request) {
	if !h.requireWrites(w) {
		return
	}
	var req createShoppingItemsBulkRequest
	if !h.decodeShoppingJSON(w, r, &req) {
		return
	}
	if len(req.Items) == 0 {
		writeShoppingError(w, http.StatusBadRequest, "invalid_request", "items is required", "items", "")
		return
	}
	if len(req.Items) > shoppingMaxBulkCreate {
		writeShoppingError(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("at most %d items are allowed", shoppingMaxBulkCreate), "items", "")
		return
	}

	now := h.nowRFC3339()
	items := make([]shopping.Item, 0, len(req.Items))
	seen := make(map[string]bool, len(req.Items))
	for i, raw := range req.Items {
		item, err := h.buildCreateItem(raw, now)
		if err != nil {
			writeShoppingValidationError(w, prefixItemError(err, i))
			return
		}
		if seen[item.ID] {
			writeShoppingError(w, http.StatusBadRequest, "invalid_request", "duplicate item id in batch", fmt.Sprintf("items[%d].id", i), "")
			return
		}
		seen[item.ID] = true
		items = append(items, item)
	}

	result, createdCount, existingCount, err := h.store.CreateMany(items)
	if errors.Is(err, shopping.ErrItemLimit) {
		writeShoppingError(w, http.StatusBadRequest, "invalid_request", "shopping item limit reached", "items", "")
		return
	}
	if err != nil {
		writeShoppingError(w, http.StatusInternalServerError, "internal_error", "failed to save shopping items", "", "")
		return
	}
	resp := struct {
		CreatedCount  int             `json:"created_count"`
		ExistingCount int             `json:"existing_count"`
		Items         []shopping.Item `json:"items"`
	}{
		CreatedCount:  createdCount,
		ExistingCount: existingCount,
		Items:         result,
	}
	data, err := json.Marshal(resp)
	if err != nil {
		writeShoppingError(w, http.StatusInternalServerError, "internal_error", "failed to encode response", "", "")
		return
	}
	writeShoppingJSON(w, http.StatusOK, data)
}

func prefixItemError(err error, index int) error {
	var validationErr *todo.ValidationError
	if errors.As(err, &validationErr) {
		field := fmt.Sprintf("items[%d]", index)
		if validationErr.Field != "" {
			field += "." + validationErr.Field
		}
		return &todo.ValidationError{Field: field, Message: validationErr.Message}
	}
	return err
}

func (h *ShoppingHandler) UpdateItemsBulk(w http.ResponseWriter, r *http.Request) {
	if !h.requireWrites(w) {
		return
	}
	var req updateShoppingItemsBulkRequest
	if !h.decodeShoppingJSON(w, r, &req) {
		return
	}
	if len(req.IDs) == 0 {
		writeShoppingError(w, http.StatusBadRequest, "invalid_request", "ids is required", "ids", "")
		return
	}
	if len(req.IDs) > shoppingMaxBulkUpdate {
		writeShoppingError(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("at most %d ids are allowed", shoppingMaxBulkUpdate), "ids", "")
		return
	}
	seen := make(map[string]bool, len(req.IDs))
	for i, id := range req.IDs {
		if !shoppingItemIDPattern.MatchString(id) {
			writeShoppingError(w, http.StatusBadRequest, "invalid_request", "invalid shopping item id", fmt.Sprintf("ids[%d]", i), "")
			return
		}
		if seen[id] {
			writeShoppingError(w, http.StatusBadRequest, "invalid_request", "duplicate id in batch", fmt.Sprintf("ids[%d]", i), "")
			return
		}
		seen[id] = true
	}
	if req.Purchased == nil {
		writeShoppingError(w, http.StatusBadRequest, "invalid_request", "purchased is required", "purchased", "")
		return
	}

	updated, unchanged, notFound, err := h.store.UpdateManyPurchased(req.IDs, *req.Purchased)
	if err != nil {
		writeShoppingError(w, http.StatusInternalServerError, "internal_error", "failed to update shopping items", "", "")
		return
	}
	if updated == nil {
		updated = []string{}
	}
	if unchanged == nil {
		unchanged = []string{}
	}
	if notFound == nil {
		notFound = []string{}
	}
	resp := struct {
		Updated   []string `json:"updated"`
		Unchanged []string `json:"unchanged"`
		NotFound  []string `json:"not_found"`
	}{
		Updated:   updated,
		Unchanged: unchanged,
		NotFound:  notFound,
	}
	data, err := json.Marshal(resp)
	if err != nil {
		writeShoppingError(w, http.StatusInternalServerError, "internal_error", "failed to encode response", "", "")
		return
	}
	writeShoppingJSON(w, http.StatusOK, data)
}

func (h *ShoppingHandler) Purchased(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeShoppingMethodNotAllowed(w, http.MethodDelete)
		return
	}
	if !h.requireWrites(w) {
		return
	}
	before, err := parsePurchasedBefore(r)
	if err != nil {
		writeShoppingValidationError(w, err)
		return
	}
	deleted, err := h.store.ClearPurchased(before)
	if err != nil {
		writeShoppingError(w, http.StatusInternalServerError, "internal_error", "failed to clear purchased items", "", "")
		return
	}
	resp := struct {
		DeletedCount int `json:"deleted_count"`
	}{DeletedCount: deleted}
	data, err := json.Marshal(resp)
	if err != nil {
		writeShoppingError(w, http.StatusInternalServerError, "internal_error", "failed to encode response", "", "")
		return
	}
	writeShoppingJSON(w, http.StatusOK, data)
}
