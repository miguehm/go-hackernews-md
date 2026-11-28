package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"hnmd/internal/shopping"
	"hnmd/internal/todo"
)

func parseShoppingTimezone(r *http.Request, defaultLocation *time.Location) (*time.Location, error) {
	if defaultLocation == nil {
		defaultLocation = time.UTC
	}
	values, ok := r.URL.Query()["tz"]
	if !ok || len(values) == 0 || strings.TrimSpace(values[0]) == "" {
		return defaultLocation, nil
	}
	if len(values) != 1 {
		return nil, &todo.ValidationError{Field: "tz", Message: "tz must be a valid IANA timezone"}
	}
	location, err := time.LoadLocation(strings.TrimSpace(values[0]))
	if err != nil {
		return nil, &todo.ValidationError{Field: "tz", Message: "tz must be a valid IANA timezone"}
	}
	return location, nil
}

func (h *ShoppingHandler) parseShoppingFilter(r *http.Request) (shopping.Filter, error) {
	var tag, status string
	if values, ok := r.URL.Query()["tag"]; ok && len(values) > 0 {
		tag = values[0]
	}
	if values, ok := r.URL.Query()["status"]; ok && len(values) > 0 {
		status = values[0]
	}
	days, err := parseDueDays(r)
	if err != nil {
		return shopping.Filter{}, err
	}
	location, err := parseShoppingTimezone(r, h.defaultLocation)
	if err != nil {
		return shopping.Filter{}, err
	}
	return shopping.Filter{Tag: tag, Status: status, DueDays: days, Location: location}.Normalized(), nil
}

func (h *ShoppingHandler) validateShoppingFilter(w http.ResponseWriter, filter shopping.Filter) bool {
	if filter.Tag != "" && !todo.ValidTag(filter.Tag) {
		writeShoppingError(w, http.StatusBadRequest, "invalid_request", "invalid tag", "tag", "")
		return false
	}
	return true
}

func parseShoppingItemID(raw string) (string, bool) {
	if !shoppingItemIDPattern.MatchString(raw) {
		return "", false
	}
	return raw, true
}

func parseShoppingIfMatch(r *http.Request) (ifMatchCondition, bool, error) {
	values := r.Header.Values("If-Match")
	var condition ifMatchCondition
	present := false
	for _, value := range values {
		for _, raw := range strings.Split(value, ",") {
			candidate := strings.TrimSpace(raw)
			if candidate == "" {
				continue
			}
			present = true
			if candidate == "*" {
				condition.force = true
				continue
			}
			candidate = strings.TrimPrefix(candidate, "W/")
			revision, err := strconv.Atoi(strings.Trim(candidate, `"`))
			if err != nil || revision < 1 {
				return ifMatchCondition{}, true, &todo.ValidationError{Field: "if_match", Message: "If-Match must be a shopping item revision or *"}
			}
			condition.revisions = append(condition.revisions, revision)
		}
	}
	if !present {
		return ifMatchCondition{}, false, nil
	}
	if !condition.force && len(condition.revisions) == 0 {
		return ifMatchCondition{}, true, &todo.ValidationError{Field: "if_match", Message: "If-Match must be a shopping item revision or *"}
	}
	return condition, true, nil
}

func (h *ShoppingHandler) decodeShoppingJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if contentType := r.Header.Get("Content-Type"); !strings.HasPrefix(strings.ToLower(contentType), "application/json") {
		writeShoppingError(w, http.StatusBadRequest, "invalid_request", "Content-Type must be application/json", "content_type", "")
		return false
	}

	r.Body = http.MaxBytesReader(w, r.Body, h.maxBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeShoppingError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body exceeds 64 KiB", "body", "")
		} else {
			writeShoppingError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body", "body", "")
		}
		return false
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		writeShoppingError(w, http.StatusBadRequest, "invalid_request", "unexpected trailing JSON", "body", "")
		return false
	}
	return true
}

func parsePurchasedBefore(r *http.Request) (*time.Time, error) {
	values, ok := r.URL.Query()["before"]
	if !ok || len(values) == 0 || strings.TrimSpace(values[0]) == "" {
		return nil, nil
	}
	if len(values) != 1 {
		return nil, &todo.ValidationError{Field: "before", Message: "before must be a valid YYYY-MM-DD date"}
	}
	raw := strings.TrimSpace(values[0])
	parsed, err := time.Parse(todo.DueDateLayout, raw)
	if err != nil || parsed.Format(todo.DueDateLayout) != raw {
		return nil, &todo.ValidationError{Field: "before", Message: "before must be a valid YYYY-MM-DD date"}
	}
	return &parsed, nil
}
