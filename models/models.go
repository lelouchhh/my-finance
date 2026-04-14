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

// GoalContribution is a single funding or spending event tied to a goal.
type GoalContribution struct {
	Type      string    `json:"type"`             // "fund" | "spend"
	Amount    Money     `json:"amount"`
	Comment   string    `json:"comment,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}

// Goal tracks a funding goal with direct spending support.
// funded_amount = sum of "fund" contributions (reserved, not yet spent)
// spent_amount  = sum of "spend" contributions (real money spent on this goal)
// total_covered = funded + spent
// remaining     = target - total_covered
type Goal struct {
	Name           string             `json:"name"`
	TargetAmount   Money              `json:"target_amount"`
	TargetDays     int                `json:"target_days,omitempty"`
	CreatedAt      time.Time          `json:"created_at"`
	Status         string             `json:"status"`                   // "active" | "done"
	LinkedCategory string             `json:"linked_category,omitempty"` // e.g. "dental"
	Contributions  []GoalContribution `json:"contributions"`
}

// FundedAmount returns total reserves deposited toward the goal.
func (g *Goal) FundedAmount() Money {
	total := decimal.Zero
	for _, c := range g.Contributions {
		if c.Type == "fund" {
			total = total.Add(c.Amount)
		}
	}
	return total
}

// SpentAmount returns total direct spending on the goal.
func (g *Goal) SpentAmount() Money {
	total := decimal.Zero
	for _, c := range g.Contributions {
		if c.Type == "spend" {
			total = total.Add(c.Amount)
		}
	}
	return total
}

// TotalCovered = funded + directly spent.
func (g *Goal) TotalCovered() Money {
	return g.FundedAmount().Add(g.SpentAmount())
}

// Remaining = target - total_covered (floor 0).
func (g *Goal) Remaining() Money {
	r := g.TargetAmount.Sub(g.TotalCovered())
	if r.IsNegative() {
		return decimal.Zero
	}
	return r
}
