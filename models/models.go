package models

import (
	"time"

	"github.com/shopspring/decimal"
)

// Money is an alias for decimal.Decimal — exact decimal arithmetic, no float rounding errors.
// All monetary values in the app use this type.
type Money = decimal.Decimal

// NewMoney creates a Money value from a whole-ruble integer (user input).
func NewMoney(rubles int64) Money {
	return decimal.NewFromInt(rubles)
}

// ParseMoney parses a ruble amount from string (e.g. "1800" or "1800.50").
func ParseMoney(s string) (Money, error) {
	return decimal.NewFromString(s)
}

type Expense struct {
	Category  string    `json:"category"`
	Amount    Money     `json:"amount"`
	Comment   string    `json:"comment"`
	Timestamp time.Time `json:"timestamp"`
}

type DayData struct {
	Date     string    `json:"date"`
	Expenses []Expense `json:"expenses"`
}
