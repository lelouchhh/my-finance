package config

import (
	"os"
	"time"

	"github.com/shopspring/decimal"
	"gopkg.in/yaml.v3"
)

type Money = decimal.Decimal

const (
	TypeRequired = "required"
	TypeFlexible = "flexible"
	TypeOptional = "optional"
)

// CategoryConfig describes a spending category with priority and compression limits.
type CategoryConfig struct {
	Name         string `yaml:"name"`
	Type         string `yaml:"type"`          // required | flexible | optional
	MonthlyLimit Money  `yaml:"monthly_limit"` // comfortable upper bound
	DailyLimit   Money  `yaml:"daily_limit"`   // 0 = no daily limit
	MinMonthly   Money  `yaml:"min_monthly"`   // survival mode floor (0 = can skip)
}

type AggregateLimits struct {
	DailyTotal  Money `yaml:"daily_total"`
	WeeklyTotal Money `yaml:"weekly_total"`
}

type BigPurchase struct {
	Amount       Money `yaml:"amount"`
	PeriodMonths int   `yaml:"period_months"`
}

type GoalsConfig struct {
	Enabled                                bool `yaml:"enabled"`
	IncludeDirectSpendingAsProgress        bool `yaml:"include_direct_spending_as_progress"`
	DefaultSafeGoalSharePercent            int  `yaml:"default_safe_goal_share_percent"`
	WarnIfGoalSpendingBreaksRequiredBudget bool `yaml:"warn_if_goal_spending_breaks_required_budget"`
}

type Config struct {
	MonthlyIncome       Money                  `yaml:"monthly_income"`
	SalaryDays          []int                  `yaml:"salary_days"` // days of month: [10, 25]
	UncontrolledPercent int                    `yaml:"uncontrolled_percent"`
	Limits              AggregateLimits        `yaml:"limits"`
	BigPurchases        map[string]BigPurchase `yaml:"big_purchases"`
	Categories          []CategoryConfig       `yaml:"categories"`
	Timezone            string                 `yaml:"timezone"`
	ReportTime          string                 `yaml:"report_time"`
	Goals               GoalsConfig            `yaml:"goals"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg Config
	return &cfg, yaml.Unmarshal(data, &cfg)
}

// CategoryNames returns names in config order.
func (c *Config) CategoryNames() []string {
	names := make([]string, len(c.Categories))
	for i, cat := range c.Categories {
		names[i] = cat.Name
	}
	return names
}

// Category looks up a category by name.
func (c *Config) Category(name string) (CategoryConfig, bool) {
	for _, cat := range c.Categories {
		if cat.Name == name {
			return cat, true
		}
	}
	return CategoryConfig{}, false
}

// ByType returns all categories of a given type.
func (c *Config) ByType(t string) []CategoryConfig {
	var out []CategoryConfig
	for _, cat := range c.Categories {
		if cat.Type == t {
			out = append(out, cat)
		}
	}
	return out
}

// RequiredMinTotal is the non-negotiable monthly floor.
func (c *Config) RequiredMinTotal() Money {
	total := decimal.Zero
	for _, cat := range c.ByType(TypeRequired) {
		total = total.Add(cat.MinMonthly)
	}
	return total
}

// FlexibleMinTotal is the minimum comfortable monthly floor.
func (c *Config) FlexibleMinTotal() Money {
	total := decimal.Zero
	for _, cat := range c.ByType(TypeFlexible) {
		total = total.Add(cat.MinMonthly)
	}
	return total
}

// MinimalMonthlyTotal = required_min + flexible_min (true survival floor).
func (c *Config) MinimalMonthlyTotal() Money {
	return c.RequiredMinTotal().Add(c.FlexibleMinTotal())
}

// ComfortMonthlyTotal = sum of all monthly_limit (full lifestyle cost).
func (c *Config) ComfortMonthlyTotal() Money {
	total := decimal.Zero
	for _, cat := range c.Categories {
		total = total.Add(cat.MonthlyLimit)
	}
	return total
}

// NextSalaryDate returns the nearest upcoming salary date strictly after `from`.
func (c *Config) NextSalaryDate(from time.Time, loc *time.Location) time.Time {
	if len(c.SalaryDays) == 0 {
		return time.Date(from.Year(), from.Month()+1, 1, 0, 0, 0, 0, loc)
	}
	var best time.Time
	for _, day := range c.SalaryDays {
		candidate := time.Date(from.Year(), from.Month(), day, 0, 0, 0, 0, loc)
		if candidate.After(from) && (best.IsZero() || candidate.Before(best)) {
			best = candidate
		}
	}
	if best.IsZero() {
		// All salary days passed — use first salary day of next month.
		minDay := c.SalaryDays[0]
		for _, d := range c.SalaryDays {
			if d < minDay {
				minDay = d
			}
		}
		best = time.Date(from.Year(), from.Month()+1, minDay, 0, 0, 0, 0, loc)
	}
	return best
}
