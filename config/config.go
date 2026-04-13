package config

import (
	"os"

	"github.com/shopspring/decimal"
	"gopkg.in/yaml.v3"
)

// Money type alias — decimal.Decimal implements encoding.TextUnmarshaler,
// so gopkg.in/yaml.v3 unmarshals YAML integers/decimals into it automatically.
type Money = decimal.Decimal

type BigPurchase struct {
	Amount       Money `yaml:"amount"`
	PeriodMonths int   `yaml:"period_months"`
}

type Limits struct {
	DailyTotal           Money `yaml:"daily_total"`
	WeeklyTotal          Money `yaml:"weekly_total"`
	FoodDaily            Money `yaml:"food_daily"`
	TaxiMonthly          Money `yaml:"taxi_monthly"`
	ClothesMonthly       Money `yaml:"clothes_monthly"`
	NicotineMonthly      Money `yaml:"nicotine_monthly"`
	SubscriptionsMonthly Money `yaml:"subscriptions_monthly"`
	MedicineMonthly      Money `yaml:"medicine_monthly"`
}

type Baseline struct {
	FoodDaily Money `yaml:"food_daily"`
}

type Allocations struct {
	UncontrolledPercent int `yaml:"uncontrolled_percent"`
}

type Fixed struct {
	Rent Money `yaml:"rent"`
}

type Config struct {
	MonthlyIncome Money                  `yaml:"monthly_income"`
	Fixed         Fixed                  `yaml:"fixed"`
	Limits        Limits                 `yaml:"limits"`
	Allocations   Allocations            `yaml:"allocations"`
	BigPurchases  map[string]BigPurchase `yaml:"big_purchases"`
	Baseline      Baseline               `yaml:"baseline"`
	Categories    []string               `yaml:"categories"`
	Timezone      string                 `yaml:"timezone"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}
