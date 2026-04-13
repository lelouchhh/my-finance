package service

import (
	"sort"
	"time"

	"github.com/shopspring/decimal"

	"finance/config"
	"finance/models"
	"finance/storage"
)

type OverpayResult struct {
	FoodOverpay  models.Money
	DayOverpay   models.Money
	MonthOverpay map[string]models.Money
}

type CategoryStat struct {
	Category string
	Amount   models.Money
}

type Stats struct {
	TotalMonth         models.Money
	BurnRate           models.Money // per day
	Runway             int64        // days
	BiggestCategories  []CategoryStat
	MonthlyPressure    models.Money
	UncontrolledBudget models.Money
}

type FinanceService struct {
	storage storage.Storage
	cfg     *config.Config
	loc     *time.Location
}

func New(s storage.Storage, cfg *config.Config) (*FinanceService, error) {
	loc, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		return nil, err
	}
	return &FinanceService{storage: s, cfg: cfg, loc: loc}, nil
}

func (f *FinanceService) now() time.Time {
	return time.Now().In(f.loc)
}

func (f *FinanceService) today() time.Time {
	now := f.now()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, f.loc)
}

func (f *FinanceService) Loc() *time.Location { return f.loc }

func (f *FinanceService) AddExpense(category string, amount models.Money, comment string) error {
	expense := models.Expense{
		Category:  category,
		Amount:    amount,
		Comment:   comment,
		Timestamp: f.now(),
	}
	return f.storage.AddExpense(f.today(), expense)
}

func (f *FinanceService) GetToday() ([]models.Expense, error) {
	return f.storage.GetByDate(f.today())
}

func (f *FinanceService) GetWeek() ([]models.Expense, error) {
	today := f.today()
	return f.storage.GetRange(today.AddDate(0, 0, -6), today)
}

func (f *FinanceService) GetMonth() ([]models.Expense, error) {
	today := f.today()
	monthStart := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, f.loc)
	return f.storage.GetRange(monthStart, today)
}

func (f *FinanceService) GetRange(from, to time.Time) ([]models.Expense, error) {
	return f.storage.GetRange(from, to)
}

func (f *FinanceService) CalcOverpay(todayExpenses, monthExpenses []models.Expense) OverpayResult {
	result := OverpayResult{MonthOverpay: make(map[string]models.Money)}

	foodToday := CategoryTotal(todayExpenses, "food")
	if foodToday.GreaterThan(f.cfg.Limits.FoodDaily) {
		result.FoodOverpay = foodToday.Sub(f.cfg.Limits.FoodDaily)
	}

	dayTotal := TotalAmount(todayExpenses)
	if dayTotal.GreaterThan(f.cfg.Limits.DailyTotal) {
		result.DayOverpay = dayTotal.Sub(f.cfg.Limits.DailyTotal)
	}

	checkMonthly := []struct {
		cat   string
		limit models.Money
	}{
		{"taxi", f.cfg.Limits.TaxiMonthly},
		{"clothes", f.cfg.Limits.ClothesMonthly},
		{"nicotine", f.cfg.Limits.NicotineMonthly},
		{"subscriptions", f.cfg.Limits.SubscriptionsMonthly},
		{"medicine", f.cfg.Limits.MedicineMonthly},
	}
	for _, c := range checkMonthly {
		spent := CategoryTotal(monthExpenses, c.cat)
		if spent.GreaterThan(c.limit) {
			result.MonthOverpay[c.cat] = spent.Sub(c.limit)
		}
	}

	return result
}

func (f *FinanceService) CalcSaved(todayExpenses []models.Expense) models.Money {
	dayTotal := TotalAmount(todayExpenses)
	if dayTotal.LessThan(f.cfg.Baseline.FoodDaily) {
		return f.cfg.Baseline.FoodDaily.Sub(dayTotal)
	}
	return decimal.Zero
}

func (f *FinanceService) CalcStats(monthExpenses []models.Expense) Stats {
	dayOfMonth := decimal.NewFromInt(int64(f.today().Day()))
	totalMonth := TotalAmount(monthExpenses)

	burnRate := totalMonth.Div(dayOfMonth).RoundBank(2)

	var runway int64
	if burnRate.IsPositive() {
		runway = f.cfg.MonthlyIncome.Div(burnRate).IntPart()
	}

	biggest := CategoryPressure(monthExpenses)

	var monthlyPressure models.Money
	for _, bp := range f.cfg.BigPurchases {
		months := decimal.NewFromInt(int64(bp.PeriodMonths))
		monthlyPressure = monthlyPressure.Add(bp.Amount.Div(months).RoundBank(2))
	}

	pct := decimal.NewFromInt(int64(f.cfg.Allocations.UncontrolledPercent))
	uncontrolled := f.cfg.MonthlyIncome.Mul(pct).Div(decimal.NewFromInt(100)).RoundBank(2)

	return Stats{
		TotalMonth:         totalMonth,
		BurnRate:           burnRate,
		Runway:             runway,
		BiggestCategories:  biggest,
		MonthlyPressure:    monthlyPressure,
		UncontrolledBudget: uncontrolled,
	}
}

func (f *FinanceService) DailyAverage(expenses []models.Expense, days int) models.Money {
	if days == 0 {
		return decimal.Zero
	}
	return TotalAmount(expenses).Div(decimal.NewFromInt(int64(days))).RoundBank(2)
}

func (f *FinanceService) FragmentationDetection(expenses []models.Expense) bool {
	count := 0
	for _, e := range expenses {
		if e.Category == "food" {
			count++
		}
	}
	return count > 2
}

func (f *FinanceService) IsControlledDay(expenses []models.Expense) bool {
	return !TotalAmount(expenses).GreaterThan(f.cfg.Limits.DailyTotal)
}

func (f *FinanceService) RecoveryDays(expenses []models.Expense) int64 {
	dayTotal := TotalAmount(expenses)
	if !dayTotal.GreaterThan(f.cfg.Limits.DailyTotal) {
		return 0
	}
	overpay := dayTotal.Sub(f.cfg.Limits.DailyTotal)
	baseline := f.cfg.Baseline.FoodDaily
	if baseline.IsZero() {
		return 0
	}
	return overpay.Div(baseline).Ceil().IntPart()
}

func (f *FinanceService) ComfortTax(expenses []models.Expense) models.Money {
	total := CategoryTotal(expenses, "taxi")
	foodTotal := CategoryTotal(expenses, "food")
	if foodTotal.GreaterThan(f.cfg.Baseline.FoodDaily) {
		total = total.Add(foodTotal.Sub(f.cfg.Baseline.FoodDaily))
	}
	return total
}

func (f *FinanceService) GoalSavings(amount models.Money, days int64) models.Money {
	if days == 0 {
		return decimal.Zero
	}
	return amount.Div(decimal.NewFromInt(days)).RoundBank(2)
}

// Package-level helpers used by bot handler.

func TotalAmount(expenses []models.Expense) models.Money {
	total := decimal.Zero
	for _, e := range expenses {
		total = total.Add(e.Amount)
	}
	return total
}

func CategoryTotal(expenses []models.Expense, category string) models.Money {
	total := decimal.Zero
	for _, e := range expenses {
		if e.Category == category {
			total = total.Add(e.Amount)
		}
	}
	return total
}

func CategoryBreakdown(expenses []models.Expense) map[string]models.Money {
	result := make(map[string]models.Money)
	for _, e := range expenses {
		result[e.Category] = result[e.Category].Add(e.Amount)
	}
	return result
}

func CategoryPressure(expenses []models.Expense) []CategoryStat {
	breakdown := CategoryBreakdown(expenses)

	type cs struct {
		cat    string
		amount models.Money
	}
	var cats []cs
	for cat, amt := range breakdown {
		cats = append(cats, cs{cat, amt})
	}
	sort.Slice(cats, func(i, j int) bool {
		return cats[i].amount.GreaterThan(cats[j].amount)
	})

	var result []CategoryStat
	for i := 0; i < 3 && i < len(cats); i++ {
		result = append(result, CategoryStat{cats[i].cat, cats[i].amount})
	}
	return result
}
