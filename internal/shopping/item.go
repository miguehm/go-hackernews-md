package shopping

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"hnmd/internal/todo"
)

const (
	DefaultMaxItems   = 1000
	MinQuantity       = 0.001
	MaxQuantity       = 9999
	MaxPriceMinor     = 100000000
	MaxUnitLength     = 16
	DefaultCurrency   = "EUR"
	QuantityScale     = 1000
	quantityTolerance = 1e-6
)

var (
	ErrNotFound  = errors.New("shopping item not found")
	ErrItemLimit = errors.New("shopping item limit reached")

	unitPattern     = regexp.MustCompile(`^[a-z0-9]{1,16}$`)
	currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
)

// Item is one entry of the shopping list. Currency is server-owned: the store
// overwrites it on load so changing SHOPPING_CURRENCY never leaves stale data.
type Item struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Tags        []string `json:"tags"`
	Details     string   `json:"details,omitempty"`
	DueDate     *string  `json:"due_date,omitempty"`
	Quantity    float64  `json:"quantity"`
	Unit        *string  `json:"unit,omitempty"`
	PriceMinor  *int64   `json:"price_minor,omitempty"`
	Currency    string   `json:"currency"`
	Purchased   bool     `json:"purchased"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
	PurchasedAt *string  `json:"purchased_at"`
	Revision    int      `json:"revision"`
}

type Counts struct {
	Open      int `json:"open"`
	Purchased int `json:"purchased"`
	Total     int `json:"total"`
	DueSoon   int `json:"due_soon"`
	Overdue   int `json:"overdue"`
}

type TagCount struct {
	Tag       string `json:"tag"`
	Open      int    `json:"open"`
	Purchased int    `json:"purchased"`
	Total     int    `json:"total"`
	DueSoon   int    `json:"due_soon"`
	Overdue   int    `json:"overdue"`
}

type Totals struct {
	Currency       string `json:"currency"`
	OpenMinor      int64  `json:"open_minor"`
	PurchasedMinor int64  `json:"purchased_minor"`
	TotalMinor     int64  `json:"total_minor"`
	UnpricedOpen   int    `json:"unpriced_open"`
}

type Filter struct {
	Tag      string
	Status   string
	DueDays  int
	Location *time.Location
}

// CountOptions controls the reference date and horizon used for the deadline
// counters. A zero value means "now, with the default due-soon window".
type CountOptions struct {
	Now      time.Time
	DueDays  int
	Location *time.Location
}

func (o CountOptions) normalized() CountOptions {
	if o.Location == nil {
		o.Location = time.UTC
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	o.Now = o.Now.In(o.Location)
	if o.DueDays <= 0 {
		o.DueDays = todo.DefaultDueDays
	}
	return o
}

func (f Filter) Normalized() Filter {
	f.Tag = strings.ToLower(strings.TrimSpace(f.Tag))
	switch f.Status {
	case "purchased", "all", "due_soon", "overdue":
	default:
		f.Status = "open"
	}
	if f.DueDays <= 0 {
		f.DueDays = todo.DefaultDueDays
	}
	if f.Location == nil {
		f.Location = time.UTC
	}
	return f
}

// NormalizeQuantity validates the wire value and returns a value rounded to
// the three decimals the contract allows.
func NormalizeQuantity(value float64) (float64, error) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, validationError("quantity", "quantity must be a finite number")
	}
	if value < MinQuantity || value > MaxQuantity {
		return 0, validationError("quantity", fmt.Sprintf("quantity must be between %g and %d", MinQuantity, MaxQuantity))
	}
	scaled := value * QuantityScale
	rounded := math.Round(scaled)
	if math.Abs(scaled-rounded) > quantityTolerance {
		return 0, validationError("quantity", "quantity must have at most 3 decimals")
	}
	return rounded / QuantityScale, nil
}

// NormalizeUnit lowercases and validates a unit. nil and an empty string mean
// "no unit" (plain units), mirroring the contract's nullable field.
func NormalizeUnit(value *string) (*string, error) {
	if value == nil {
		return nil, nil
	}
	unit := strings.ToLower(strings.TrimSpace(*value))
	if unit == "" {
		return nil, nil
	}
	if len(unit) > MaxUnitLength || !unitPattern.MatchString(unit) {
		return nil, validationError("unit", "unit must contain 1-16 lowercase letters or digits")
	}
	return &unit, nil
}

func NormalizePriceMinor(value *int64) (*int64, error) {
	if value == nil {
		return nil, nil
	}
	if *value < 0 || *value > MaxPriceMinor {
		return nil, validationError("price_minor", fmt.Sprintf("price_minor must be between 0 and %d", MaxPriceMinor))
	}
	price := *value
	return &price, nil
}

func ValidCurrency(value string) bool {
	return currencyPattern.MatchString(value)
}

// DueDateOf exposes a stored deadline as a comparable ISO date string.
func DueDateOf(item Item) (string, bool) {
	if item.DueDate == nil {
		return "", false
	}
	value := *item.DueDate
	if _, err := time.Parse(todo.DueDateLayout, value); err != nil {
		return "", false
	}
	return value, true
}

func isOverdue(due, today string) bool {
	return due < today
}

func isDueSoon(due, today, limit string) bool {
	return due >= today && due <= limit
}

func NewID() (string, error) {
	return todo.NewID()
}

func CloneItem(item Item) Item {
	cloned := item
	if item.Tags != nil {
		cloned.Tags = append([]string(nil), item.Tags...)
	}
	if item.DueDate != nil {
		value := *item.DueDate
		cloned.DueDate = &value
	}
	if item.Unit != nil {
		value := *item.Unit
		cloned.Unit = &value
	}
	if item.PriceMinor != nil {
		value := *item.PriceMinor
		cloned.PriceMinor = &value
	}
	if item.PurchasedAt != nil {
		value := *item.PurchasedAt
		cloned.PurchasedAt = &value
	}
	if cloned.Tags == nil {
		cloned.Tags = []string{}
	}
	return cloned
}

func CloneItems(items []Item) []Item {
	out := make([]Item, len(items))
	for i, item := range items {
		out[i] = CloneItem(item)
	}
	return out
}

func validationError(field, message string) error {
	return &todo.ValidationError{Field: field, Message: message}
}
