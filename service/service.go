package service

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"sort"
	"time"

	"github.com/shopspring/decimal"

	"finance/config"
	"finance/models"
	"finance/storage"
)

// ---- Result types ----

type OverpayResult struct {
	FoodOverpay  models.Money            // today food vs daily_limit
	DayOverpay   models.Money            // today total vs daily_total
	MonthOverpay map[string]models.Money // category → monthly overpay
}

// GoalStatus is the full computed state of a goal.
type GoalStatus struct {
	Goal              models.Goal
	FundedAmount      models.Money
	SpentAmount       models.Money
	TotalCovered      models.Money
	Remaining         models.Money
	DaysElapsed       int
	DaysLeft          int          // -1 if no target_days set
	RecommendedPerDay models.Money // remaining / days_left
	ActualPerDay      models.Money // total_covered / days_elapsed
	IsOnTrack         bool
	SafeNow           models.Money
	SafeWeek          models.Money
	SafeMonth         models.Money
	NormalMonthly     models.Money
	MaxMonthly        models.Money
}

// SafeGoalSpending shows how much can be directed toward goals without breaking the budget.
type SafeGoalSpending struct {
	SafeNow       models.Money // can spend on goal today
	SafeWeek      models.Money // safe to spend on goals this week
	SafeMonth     models.Money // safe monthly goal allocation
	NormalMonthly models.Money // comfortable lifestyle preserved
	MaxMonthly    models.Money // maximum if cutting flex/optional to min
}

type CategoryStat struct {
	Category string
	Amount   models.Money
}

type Stats struct {
	TotalMonth         models.Money
	PrevMonthTotal     models.Money
	MonthDelta         models.Money
	BurnRate           models.Money
	Runway             int64
	BiggestCategories  []CategoryStat
	MonthlyPressure    models.Money
	UncontrolledBudget models.Money
}

type MonthRemaining struct {
	DaysLeft       int
	SpentSoFar     models.Money
	BudgetTotal    models.Money // income - required_min_total
	BudgetLeft     models.Money
	DailyAllowance models.Money
	IsOverBudget   bool
}

// BudgetBreakdown shows the three-tier budget model.
type BudgetBreakdown struct {
	Income        models.Money
	// Limits (monthly_limit sums)
	RequiredLimit models.Money
	FlexibleLimit models.Money
	OptionalLimit models.Money
	ComfortTotal  models.Money
	// Minimums (min_monthly sums)
	RequiredMin   models.Money
	FlexibleMin   models.Money
	MinimalTotal  models.Money
	// Optimization potential = limit - min
	Compressible  models.Money
	// Current month spending by type
	RequiredSpent models.Money
	FlexibleSpent models.Money
	OptionalSpent models.Money
}

// SurvivalStatus is the real-time state of survival mode.
type SurvivalStatus struct {
	State          *storage.SurvivalState
	DaysLeft       int
	SpentSince     models.Money // total spent since activation
	Remaining      models.Money // initial_amount - spent_since
	DailyBudget    models.Money // remaining / days_left
	RequiredDaily  models.Money // required min / 30 (approx daily floor)
	FlexibleDaily  models.Money // flexible min / 30
	CanSurvive     bool
	Deficit        models.Money
	CutSuggestions []CutSuggestion
}

type CutSuggestion struct {
	Category string
	Type     string
	Spent    models.Money
	CanCut   models.Money // spent - min_monthly (excess above minimum)
}

// ---- Service ----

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

func (f *FinanceService) now() time.Time       { return time.Now().In(f.loc) }
func (f *FinanceService) Loc() *time.Location  { return f.loc }
func (f *FinanceService) Cfg() *config.Config  { return f.cfg }

func (f *FinanceService) today() time.Time {
	now := f.now()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, f.loc)
}

// ---- User registration ----

func (f *FinanceService) RegisterChat(chatID int64) error { return f.storage.RegisterChat(chatID) }
func (f *FinanceService) AllChatIDs() ([]int64, error)    { return f.storage.AllChatIDs() }

// ---- Expense CRUD ----

func (f *FinanceService) AddExpense(chatID int64, category string, amount models.Money, comment string) error {
	return f.storage.AddExpense(chatID, f.today(), models.Expense{
		Category:  category,
		Amount:    amount,
		Comment:   comment,
		Timestamp: f.now(),
	})
}

func (f *FinanceService) RemoveLast(chatID int64) (*models.Expense, error) {
	return f.storage.RemoveLast(chatID, f.today())
}

// ---- Getters ----

func (f *FinanceService) GetToday(chatID int64) ([]models.Expense, error) {
	return f.storage.GetByDate(chatID, f.today())
}

func (f *FinanceService) GetWeek(chatID int64) ([]models.Expense, error) {
	today := f.today()
	return f.storage.GetRange(chatID, today.AddDate(0, 0, -6), today)
}

func (f *FinanceService) GetMonth(chatID int64) ([]models.Expense, error) {
	today := f.today()
	start := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, f.loc)
	return f.storage.GetRange(chatID, start, today)
}

func (f *FinanceService) GetLastMonth(chatID int64) ([]models.Expense, error) {
	today := f.today()
	firstOfThis := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, f.loc)
	lastMonth := firstOfThis.AddDate(0, -1, 0)
	firstOfLast := time.Date(lastMonth.Year(), lastMonth.Month(), 1, 0, 0, 0, 0, f.loc)
	return f.storage.GetRange(chatID, firstOfLast, firstOfThis.AddDate(0, 0, -1))
}

func (f *FinanceService) GetRange(chatID int64, from, to time.Time) ([]models.Expense, error) {
	return f.storage.GetRange(chatID, from, to)
}

// ---- Analytics ----

func (f *FinanceService) CalcOverpay(todayExpenses, monthExpenses []models.Expense) OverpayResult {
	result := OverpayResult{MonthOverpay: make(map[string]models.Money)}

	// Food daily overpay.
	if food, ok := f.cfg.Category("food"); ok && !food.DailyLimit.IsZero() {
		foodToday := CategoryTotal(todayExpenses, "food")
		if foodToday.GreaterThan(food.DailyLimit) {
			result.FoodOverpay = foodToday.Sub(food.DailyLimit)
		}
	}

	// Day total overpay.
	dayTotal := TotalAmount(todayExpenses)
	if dayTotal.GreaterThan(f.cfg.Limits.DailyTotal) {
		result.DayOverpay = dayTotal.Sub(f.cfg.Limits.DailyTotal)
	}

	// Per-category monthly overpay — dynamic, driven by config.
	monthBreakdown := CategoryBreakdown(monthExpenses)
	for _, cat := range f.cfg.Categories {
		if cat.MonthlyLimit.IsZero() {
			continue
		}
		spent := monthBreakdown[cat.Name]
		if spent.GreaterThan(cat.MonthlyLimit) {
			result.MonthOverpay[cat.Name] = spent.Sub(cat.MonthlyLimit)
		}
	}
	return result
}

func (f *FinanceService) CalcSaved(todayExpenses []models.Expense) models.Money {
	// Baseline = food category's daily_limit (or zero if not configured).
	food, ok := f.cfg.Category("food")
	if !ok || food.DailyLimit.IsZero() {
		return decimal.Zero
	}
	dayTotal := TotalAmount(todayExpenses)
	if dayTotal.LessThan(food.DailyLimit) {
		return food.DailyLimit.Sub(dayTotal)
	}
	return decimal.Zero
}

// GetEffectiveIncome returns the user's income override if set, otherwise config income.
func (f *FinanceService) GetEffectiveIncome(chatID int64) models.Money {
	override, err := f.storage.LoadIncomeOverride(chatID)
	if err == nil && override != nil && override.MonthlyIncome.IsPositive() {
		return override.MonthlyIncome
	}
	return f.cfg.MonthlyIncome
}

// SetIncomeOverride stores a per-user monthly income override.
func (f *FinanceService) SetIncomeOverride(chatID int64, amount models.Money, note string) error {
	return f.storage.SaveIncomeOverride(chatID, &storage.IncomeOverride{
		MonthlyIncome: amount,
		UpdatedAt:     f.now(),
		Note:          note,
	})
}

// GetIncomeOverride returns the stored override, or nil if not set.
func (f *FinanceService) GetIncomeOverride(chatID int64) (*storage.IncomeOverride, error) {
	return f.storage.LoadIncomeOverride(chatID)
}

// ClearIncomeOverride removes the user income override (reverts to config value).
func (f *FinanceService) ClearIncomeOverride(chatID int64) error {
	return f.storage.SaveIncomeOverride(chatID, &storage.IncomeOverride{})
}

func (f *FinanceService) CalcStats(chatID int64, monthExpenses, prevMonthExpenses []models.Expense) Stats {
	income := f.GetEffectiveIncome(chatID)
	dayOfMonth := decimal.NewFromInt(int64(f.today().Day()))
	totalMonth := TotalAmount(monthExpenses)
	prevMonthTotal := TotalAmount(prevMonthExpenses)

	burnRate := totalMonth.Div(dayOfMonth).RoundBank(2)

	var runway int64
	if burnRate.IsPositive() {
		runway = income.Div(burnRate).IntPart()
	}

	var monthlyPressure models.Money
	for _, bp := range f.cfg.BigPurchases {
		monthlyPressure = monthlyPressure.Add(
			bp.Amount.Div(decimal.NewFromInt(int64(bp.PeriodMonths))).RoundBank(0),
		)
	}

	pct := decimal.NewFromInt(int64(f.cfg.UncontrolledPercent))
	uncontrolled := income.Mul(pct).Div(decimal.NewFromInt(100)).RoundBank(0)

	return Stats{
		TotalMonth:         totalMonth,
		PrevMonthTotal:     prevMonthTotal,
		MonthDelta:         totalMonth.Sub(prevMonthTotal),
		BurnRate:           burnRate,
		Runway:             runway,
		BiggestCategories:  CategoryPressure(monthExpenses),
		MonthlyPressure:    monthlyPressure,
		UncontrolledBudget: uncontrolled,
	}
}

func (f *FinanceService) CalcBudgetBreakdown(chatID int64) (*BudgetBreakdown, error) {
	monthExp, err := f.GetMonth(chatID)
	if err != nil {
		return nil, err
	}
	breakdown := CategoryBreakdown(monthExp)

	b := &BudgetBreakdown{
		Income:       f.GetEffectiveIncome(chatID),
		RequiredMin:  f.cfg.RequiredMinTotal(),
		FlexibleMin:  f.cfg.FlexibleMinTotal(),
		MinimalTotal: f.cfg.MinimalMonthlyTotal(),
		ComfortTotal: f.cfg.ComfortMonthlyTotal(),
	}
	for _, cat := range f.cfg.ByType(config.TypeRequired) {
		b.RequiredLimit = b.RequiredLimit.Add(cat.MonthlyLimit)
		b.RequiredSpent = b.RequiredSpent.Add(breakdown[cat.Name])
	}
	for _, cat := range f.cfg.ByType(config.TypeFlexible) {
		b.FlexibleLimit = b.FlexibleLimit.Add(cat.MonthlyLimit)
		b.FlexibleSpent = b.FlexibleSpent.Add(breakdown[cat.Name])
	}
	for _, cat := range f.cfg.ByType(config.TypeOptional) {
		b.OptionalLimit = b.OptionalLimit.Add(cat.MonthlyLimit)
		b.OptionalSpent = b.OptionalSpent.Add(breakdown[cat.Name])
	}
	b.Compressible = b.ComfortTotal.Sub(b.MinimalTotal)
	return b, nil
}

func (f *FinanceService) CalcMonthRemaining(chatID int64) (MonthRemaining, error) {
	today := f.today()
	lastDay := time.Date(today.Year(), today.Month()+1, 0, 0, 0, 0, 0, f.loc)
	daysLeft := int(lastDay.Day()-today.Day()) + 1

	monthExp, err := f.GetMonth(chatID)
	if err != nil {
		return MonthRemaining{}, err
	}
	spentSoFar := TotalAmount(monthExp)

	// Budget = income minus the survival floor (truly non-negotiable).
	budgetTotal := f.GetEffectiveIncome(chatID).Sub(f.cfg.RequiredMinTotal())
	budgetLeft := budgetTotal.Sub(spentSoFar)
	isOver := budgetLeft.IsNegative()

	var dailyAllowance models.Money
	if daysLeft > 0 && !isOver {
		dailyAllowance = budgetLeft.Div(decimal.NewFromInt(int64(daysLeft))).RoundBank(0)
	}
	return MonthRemaining{
		DaysLeft:       daysLeft,
		SpentSoFar:     spentSoFar,
		BudgetTotal:    budgetTotal,
		BudgetLeft:     budgetLeft,
		DailyAllowance: dailyAllowance,
		IsOverBudget:   isOver,
	}, nil
}

func (f *FinanceService) DailyAverage(expenses []models.Expense, days int) models.Money {
	if days == 0 {
		return decimal.Zero
	}
	return TotalAmount(expenses).Div(decimal.NewFromInt(int64(days))).RoundBank(0)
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
	food, ok := f.cfg.Category("food")
	if !ok || food.DailyLimit.IsZero() {
		return 0
	}
	return dayTotal.Sub(f.cfg.Limits.DailyTotal).Div(food.DailyLimit).Ceil().IntPart()
}

func (f *FinanceService) ComfortTax(expenses []models.Expense) models.Money {
	total := CategoryTotal(expenses, "taxi")
	food, ok := f.cfg.Category("food")
	if ok && !food.DailyLimit.IsZero() {
		foodTotal := CategoryTotal(expenses, "food")
		if foodTotal.GreaterThan(food.DailyLimit) {
			total = total.Add(foodTotal.Sub(food.DailyLimit))
		}
	}
	return total
}

func (f *FinanceService) GoalSavings(amount models.Money, days int64) models.Money {
	if days == 0 {
		return decimal.Zero
	}
	return amount.Div(decimal.NewFromInt(days)).RoundBank(0)
}

func (f *FinanceService) ExportCSV(chatID int64, from, to time.Time) (string, error) {
	expenses, err := f.storage.GetRange(chatID, from, to)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"date", "category", "amount", "comment"})
	for _, e := range expenses {
		_ = w.Write([]string{
			e.Timestamp.In(f.loc).Format("2006-01-02"),
			e.Category,
			e.Amount.StringFixed(0),
			e.Comment,
		})
	}
	w.Flush()
	return buf.String(), w.Error()
}

// ---- Survival mode ----

func (f *FinanceService) GetSurvivalState(chatID int64) (*storage.SurvivalState, error) {
	return f.storage.LoadSurvival(chatID)
}

func (f *FinanceService) ActivateSurvival(chatID int64, amount models.Money) error {
	nextSalary := f.cfg.NextSalaryDate(f.today(), f.loc)
	state := &storage.SurvivalState{
		Active:      true,
		Amount:      amount,
		TargetDate:  nextSalary,
		ActivatedAt: f.now(),
	}
	return f.storage.SaveSurvival(chatID, state)
}

func (f *FinanceService) DeactivateSurvival(chatID int64) error {
	return f.storage.SaveSurvival(chatID, &storage.SurvivalState{Active: false})
}

func (f *FinanceService) CalcSurvivalStatus(chatID int64) (*SurvivalStatus, error) {
	state, err := f.storage.LoadSurvival(chatID)
	if err != nil || !state.Active {
		return nil, err
	}

	today := f.today()
	activatedDay := time.Date(
		state.ActivatedAt.Year(), state.ActivatedAt.Month(), state.ActivatedAt.Day(),
		0, 0, 0, 0, f.loc,
	)

	// All expenses since activation.
	expenses, err := f.storage.GetRange(chatID, activatedDay, today)
	if err != nil {
		return nil, err
	}
	spentSince := TotalAmount(expenses)
	remaining := state.Amount.Sub(spentSince)

	// Days until salary (including today).
	daysLeft := int(state.TargetDate.Sub(today).Hours()/24) + 1
	if daysLeft < 1 {
		daysLeft = 1
	}

	var dailyBudget models.Money
	if !remaining.IsNegative() {
		dailyBudget = remaining.Div(decimal.NewFromInt(int64(daysLeft))).RoundBank(0)
	}

	// Daily minimums (required + flexible min / 30 days as rough daily rate).
	reqDaily := f.cfg.RequiredMinTotal().Div(decimal.NewFromInt(30)).RoundBank(0)
	flexDaily := f.cfg.FlexibleMinTotal().Div(decimal.NewFromInt(30)).RoundBank(0)

	canSurvive := dailyBudget.GreaterThanOrEqual(reqDaily)
	var deficit models.Money
	if !canSurvive {
		deficit = reqDaily.Sub(dailyBudget)
	}

	// Cut suggestions: categories where spent > min_monthly.
	breakdown := CategoryBreakdown(expenses)
	var cuts []CutSuggestion
	for _, cat := range f.cfg.Categories {
		spent := breakdown[cat.Name]
		if spent.IsZero() {
			continue
		}
		canCut := spent.Sub(cat.MinMonthly)
		if canCut.IsPositive() {
			cuts = append(cuts, CutSuggestion{
				Category: cat.Name,
				Type:     cat.Type,
				Spent:    spent,
				CanCut:   canCut,
			})
		}
	}
	// Sort by cut potential descending.
	sort.Slice(cuts, func(i, j int) bool {
		return cuts[i].CanCut.GreaterThan(cuts[j].CanCut)
	})

	return &SurvivalStatus{
		State:          state,
		DaysLeft:       daysLeft,
		SpentSince:     spentSince,
		Remaining:      remaining,
		DailyBudget:    dailyBudget,
		RequiredDaily:  reqDaily,
		FlexibleDaily:  flexDaily,
		CanSurvive:     canSurvive,
		Deficit:        deficit,
		CutSuggestions: cuts,
	}, nil
}

// ---- Goals ----

// CreateGoal creates a new active goal for the user.
func (f *FinanceService) CreateGoal(chatID int64, name string, targetAmount models.Money, targetDays int, linkedCategory string) error {
	goals, err := f.storage.LoadGoals(chatID)
	if err != nil {
		return err
	}
	for _, g := range goals {
		if g.Name == name && g.Status == "active" {
			return fmt.Errorf("goal %q already exists", name)
		}
	}
	goals = append(goals, models.Goal{
		Name:           name,
		TargetAmount:   targetAmount,
		TargetDays:     targetDays,
		CreatedAt:      f.now(),
		Status:         "active",
		LinkedCategory: linkedCategory,
		Contributions:  nil,
	})
	return f.storage.SaveGoals(chatID, goals)
}

// FundGoal adds a reserve contribution to a goal (money set aside, not yet spent).
func (f *FinanceService) FundGoal(chatID int64, goalName string, amount models.Money) error {
	goals, err := f.storage.LoadGoals(chatID)
	if err != nil {
		return err
	}
	idx := f.findGoalIndex(goals, goalName)
	if idx < 0 {
		return fmt.Errorf("goal %q not found", goalName)
	}
	goals[idx].Contributions = append(goals[idx].Contributions, models.GoalContribution{
		Type:      "fund",
		Amount:    amount,
		Timestamp: f.now(),
	})
	if goals[idx].Remaining().IsZero() {
		goals[idx].Status = "done"
	}
	return f.storage.SaveGoals(chatID, goals)
}

// SpendOnGoal records a direct spend on a goal and (if linked category exists) also
// records it as a regular expense so budget tracking stays consistent.
func (f *FinanceService) SpendOnGoal(chatID int64, goalName string, amount models.Money, comment string) error {
	goals, err := f.storage.LoadGoals(chatID)
	if err != nil {
		return err
	}
	idx := f.findGoalIndex(goals, goalName)
	if idx < 0 {
		return fmt.Errorf("goal %q not found", goalName)
	}
	goals[idx].Contributions = append(goals[idx].Contributions, models.GoalContribution{
		Type:      "spend",
		Amount:    amount,
		Comment:   comment,
		Timestamp: f.now(),
	})
	if goals[idx].Remaining().IsZero() {
		goals[idx].Status = "done"
	}
	if err := f.storage.SaveGoals(chatID, goals); err != nil {
		return err
	}
	// Also record as a regular expense in the linked category (if configured)
	// so the budget model reflects the real spend.
	cat := goals[idx].LinkedCategory
	if cat != "" {
		if _, ok := f.cfg.Category(cat); ok {
			expComment := comment
			if expComment == "" {
				expComment = "goal:" + goalName
			}
			_ = f.storage.AddExpense(chatID, f.today(), models.Expense{
				Category:  cat,
				Amount:    amount,
				Comment:   expComment,
				Timestamp: f.now(),
			})
		}
	}
	return nil
}

// ListGoals returns all goals for the user.
func (f *FinanceService) ListGoals(chatID int64) ([]models.Goal, error) {
	return f.storage.LoadGoals(chatID)
}

// GetGoal finds an active goal by name.
func (f *FinanceService) GetGoal(chatID int64, name string) (*models.Goal, error) {
	goals, err := f.storage.LoadGoals(chatID)
	if err != nil {
		return nil, err
	}
	idx := f.findGoalIndex(goals, name)
	if idx < 0 {
		return nil, nil
	}
	g := goals[idx]
	return &g, nil
}

func (f *FinanceService) findGoalIndex(goals []models.Goal, name string) int {
	for i, g := range goals {
		if g.Name == name {
			return i
		}
	}
	return -1
}

// CalcSafeGoalSpending computes how much can be directed toward goals
// without disrupting the budget.
func (f *FinanceService) CalcSafeGoalSpending(chatID int64) (SafeGoalSpending, error) {
	income := f.GetEffectiveIncome(chatID)
	comfortTotal := f.cfg.ComfortMonthlyTotal()
	minimalTotal := f.cfg.MinimalMonthlyTotal()

	// normal_monthly: income after comfortable lifestyle
	normalMonthly := income.Sub(comfortTotal)
	if normalMonthly.IsNegative() {
		normalMonthly = decimal.Zero
	}

	// max_monthly: income after cutting everything to survival floor
	maxMonthly := income.Sub(minimalTotal)
	if maxMonthly.IsNegative() {
		maxMonthly = decimal.Zero
	}

	// safe share: configured percent of income
	sharePct := f.cfg.Goals.DefaultSafeGoalSharePercent
	if sharePct <= 0 {
		sharePct = 15
	}
	safeMonth := income.Mul(decimal.NewFromInt(int64(sharePct))).
		Div(decimal.NewFromInt(100)).RoundBank(0)
	safeWeek := safeMonth.Mul(decimal.NewFromInt(7)).
		Div(decimal.NewFromInt(30)).RoundBank(0)
	safeNow := safeMonth.Div(decimal.NewFromInt(30)).RoundBank(0)

	return SafeGoalSpending{
		SafeNow:       safeNow,
		SafeWeek:      safeWeek,
		SafeMonth:     safeMonth,
		NormalMonthly: normalMonthly,
		MaxMonthly:    maxMonthly,
	}, nil
}

// CalcGoalStatus computes the full status of a named goal.
func (f *FinanceService) CalcGoalStatus(chatID int64, goalName string) (*GoalStatus, error) {
	goal, err := f.GetGoal(chatID, goalName)
	if err != nil {
		return nil, err
	}
	if goal == nil {
		return nil, nil
	}

	funded := goal.FundedAmount()
	spent := goal.SpentAmount()
	covered := goal.TotalCovered()
	remaining := goal.Remaining()

	today := f.today()
	createdDay := time.Date(
		goal.CreatedAt.Year(), goal.CreatedAt.Month(), goal.CreatedAt.Day(),
		0, 0, 0, 0, f.loc,
	)
	daysElapsed := int(today.Sub(createdDay).Hours()/24) + 1
	if daysElapsed < 1 {
		daysElapsed = 1
	}

	actualPerDay := covered.Div(decimal.NewFromInt(int64(daysElapsed))).RoundBank(0)

	daysLeft := -1
	var recommendedPerDay models.Money
	isOnTrack := true

	if goal.TargetDays > 0 {
		daysLeft = goal.TargetDays - daysElapsed
		if daysLeft < 0 {
			daysLeft = 0
		}
		if daysLeft > 0 && remaining.IsPositive() {
			recommendedPerDay = remaining.Div(decimal.NewFromInt(int64(daysLeft))).RoundBank(0)
		}
		// On track = covered so far >= pro-rated target
		expectedByNow := goal.TargetAmount.
			Mul(decimal.NewFromInt(int64(daysElapsed))).
			Div(decimal.NewFromInt(int64(goal.TargetDays))).
			RoundBank(0)
		isOnTrack = covered.GreaterThanOrEqual(expectedByNow)
	}

	safe, err := f.CalcSafeGoalSpending(chatID)
	if err != nil {
		return nil, err
	}

	return &GoalStatus{
		Goal:              *goal,
		FundedAmount:      funded,
		SpentAmount:       spent,
		TotalCovered:      covered,
		Remaining:         remaining,
		DaysElapsed:       daysElapsed,
		DaysLeft:          daysLeft,
		RecommendedPerDay: recommendedPerDay,
		ActualPerDay:      actualPerDay,
		IsOnTrack:         isOnTrack,
		SafeNow:           safe.SafeNow,
		SafeWeek:          safe.SafeWeek,
		SafeMonth:         safe.SafeMonth,
		NormalMonthly:     safe.NormalMonthly,
		MaxMonthly:        safe.MaxMonthly,
	}, nil
}

// ---- Package-level helpers ----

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
