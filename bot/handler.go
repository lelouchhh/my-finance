package bot

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shopspring/decimal"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"finance/config"
	"finance/models"
	"finance/service"
)

// Ensure config package constants are accessible via handler file.
var _ = config.TypeRequired

// --- State machine for /add interactive flow ---

type addStep int

const (
	stepIdle       addStep = iota
	stepAwaitAmount        // user tapped a category, waiting for amount text
)

type chatState struct {
	Step     addStep
	Category string
}

// Handler is the Telegram bot handler.
type Handler struct {
	bot    *tgbotapi.BotAPI
	svc    *service.FinanceService
	cfg    *config.Config
	states sync.Map // map[int64]*chatState
}

func New(token string, svc *service.FinanceService, cfg *config.Config) (*Handler, error) {
	bot, err := tgbotapi.NewBotAPI(token)
	if err != nil {
		return nil, err
	}
	return &Handler{bot: bot, svc: svc, cfg: cfg}, nil
}

func (h *Handler) Bot() *tgbotapi.BotAPI { return h.bot }

// Run starts the polling loop.
func (h *Handler) Run() {
	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60
	updates := h.bot.GetUpdatesChan(u)
	for update := range updates {
		switch {
		case update.Message != nil:
			h.handleMessage(update.Message)
		case update.CallbackQuery != nil:
			h.handleCallback(update.CallbackQuery)
		}
	}
}

func (h *Handler) send(chatID int64, text string) {
	msg := tgbotapi.NewMessage(chatID, text)
	h.bot.Send(msg) //nolint:errcheck
}

func (h *Handler) sendWithKeyboard(chatID int64, text string, kb interface{}) {
	msg := tgbotapi.NewMessage(chatID, text)
	msg.ReplyMarkup = kb
	h.bot.Send(msg) //nolint:errcheck
}

func (h *Handler) getState(chatID int64) *chatState {
	if v, ok := h.states.Load(chatID); ok {
		return v.(*chatState)
	}
	return nil
}

func (h *Handler) setState(chatID int64, s *chatState) {
	h.states.Store(chatID, s)
}

func (h *Handler) clearState(chatID int64) {
	h.states.Delete(chatID)
}

// handleMessage routes incoming messages.
func (h *Handler) handleMessage(msg *tgbotapi.Message) {
	chatID := msg.Chat.ID
	text := strings.TrimSpace(msg.Text)
	if text == "" {
		return
	}

	// If user is awaiting amount input (after tapping category button), intercept.
	if st := h.getState(chatID); st != nil && st.Step == stepAwaitAmount {
		if !strings.HasPrefix(text, "/") {
			h.processAmountInput(chatID, st.Category, text)
			return
		}
		// Command overrides state.
		h.clearState(chatID)
	}

	parts := strings.Fields(text)
	cmd := strings.SplitN(parts[0], "@", 2)[0]
	args := parts[1:]

	switch cmd {
	case "/start":
		h.handleStart(chatID, msg.From.FirstName)
	case "/help":
		h.handleHelp(chatID)
	case "/add":
		h.handleAdd(chatID, args)
	case "/today":
		h.handleToday(chatID)
	case "/week":
		h.handleWeek(chatID)
	case "/month":
		h.handleMonth(chatID)
	case "/overpay":
		h.handleOverpay(chatID)
	case "/saved":
		h.handleSaved(chatID)
	case "/limits":
		h.handleLimits(chatID)
	case "/stats":
		h.handleStats(chatID)
	case "/goal":
		h.handleGoal(chatID, args)
	case "/range":
		h.handleRange(chatID, args)
	case "/undo":
		h.handleUndo(chatID)
	case "/export":
		h.handleExport(chatID)
	case "/left":
		h.handleLeft(chatID)
	case "/survive":
		h.handleSurvive(chatID, args)
	case "/normal":
		h.handleNormal(chatID)
	case "/budget":
		h.handleBudget(chatID)
	case "/goal_create":
		h.handleGoalCreate(chatID, args)
	case "/goal_fund":
		h.handleGoalFund(chatID, args)
	case "/goal_spend":
		h.handleGoalSpend(chatID, args)
	case "/goal_status":
		h.handleGoalStatus(chatID, args)
	case "/goals":
		h.handleGoals(chatID)
	case "/income_set":
		h.handleIncomeSet(chatID, args)
	case "/income_status":
		h.handleIncomeStatus(chatID)
	default:
		h.send(chatID, "Unknown command. /help for list.")
	}
}

// handleCallback processes inline keyboard button taps.
func (h *Handler) handleCallback(q *tgbotapi.CallbackQuery) {
	chatID := q.Message.Chat.ID

	// Acknowledge the tap to clear the spinner.
	h.bot.Request(tgbotapi.NewCallback(q.ID, "")) //nolint:errcheck

	if strings.HasPrefix(q.Data, "cat:") {
		category := q.Data[4:]
		h.setState(chatID, &chatState{Step: stepAwaitAmount, Category: category})
		h.send(chatID, fmt.Sprintf(
			"Category: %s\nAmount? (e.g. 1800 or 1800 comment)",
			capitalize(category),
		))
	}
}

// processAmountInput parses the user's amount message and records the expense.
func (h *Handler) processAmountInput(chatID int64, category, text string) {
	h.clearState(chatID)

	parts := strings.Fields(text)
	amount, err := models.ParseMoney(parts[0])
	if err != nil || !amount.IsPositive() {
		h.send(chatID, "Invalid amount. Try again with /add")
		return
	}

	comment := ""
	if len(parts) > 1 {
		comment = strings.Join(parts[1:], " ")
	}

	h.recordExpense(chatID, category, amount, comment)
}

// recordExpense saves the expense and sends confirmation + today summary + limit alert.
func (h *Handler) recordExpense(chatID int64, category string, amount models.Money, comment string) {
	if err := h.svc.AddExpense(chatID, category, amount, comment); err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}

	// Confirmation line.
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("+ %s %s\n", capitalize(category), fmtM(amount)))

	// Today's running total.
	todayExp, _ := h.svc.GetToday(chatID)
	total := service.TotalAmount(todayExp)
	sb.WriteString(fmt.Sprintf("Today: %s / %s", fmtM(total), fmtM(h.cfg.Limits.DailyTotal)))

	// Limit alert after adding.
	monthExp, _ := h.svc.GetMonth(chatID)
	overpay := h.svc.CalcOverpay(todayExp, monthExp)
	if overpay.DayOverpay.IsPositive() {
		sb.WriteString(fmt.Sprintf("\nLimit exceeded: +%s", fmtM(overpay.DayOverpay)))
	}
	if overpay.FoodOverpay.IsPositive() {
		sb.WriteString(fmt.Sprintf("\nFood limit: +%s", fmtM(overpay.FoodOverpay)))
	}
	for cat, amt := range overpay.MonthOverpay {
		sb.WriteString(fmt.Sprintf("\n%s month limit: +%s", capitalize(cat), fmtM(amt)))
	}

	// If survival mode is active, append survival context.
	survStatus, _ := h.svc.CalcSurvivalStatus(chatID)
	if survStatus != nil {
		sb.WriteString(fmt.Sprintf("\n\n[Survival] %s left / %d days = %s/day",
			fmtM(survStatus.Remaining), survStatus.DaysLeft, fmtM(survStatus.DailyBudget),
		))
		if !survStatus.CanSurvive {
			sb.WriteString(fmt.Sprintf(" (deficit %s)", fmtM(survStatus.Deficit)))
		}
	}

	h.send(chatID, sb.String())
}

// /start
func (h *Handler) handleStart(chatID int64, name string) {
	_ = h.svc.RegisterChat(chatID)
	text := fmt.Sprintf(
		"Finance bot started, %s.\n\nUse /add to record an expense.\nSend /help for all commands.",
		name,
	)
	h.sendWithKeyboard(chatID, text, mainReplyKeyboard())
}

// /help
func (h *Handler) handleHelp(chatID int64) {
	h.send(chatID, `Commands:
/add [cat] [amount] [comment] — record expense
/today    — today's expenses + chart
/week     — weekly total + average
/month    — monthly breakdown + chart
/left     — daily allowance to survive the month
/stats    — full report with last-month comparison
/overpay  — limit breaches + comfort tax
/saved    — savings vs baseline
/limits   — all limits
/budget   — three-tier budget breakdown
/goal <amount> <days> — quick daily savings target
/range <3d|3m|3y> or <dd-mm-yyyy dd-mm-yyyy>
/undo     — remove last today's expense
/export   — download this month as CSV

Goal funding mode:
/goal_create <name> <amount> [days] — create funding goal
/goal_fund <name> <amount> — reserve money toward goal
/goal_spend <name> <amount> [comment] — record direct spend on goal
/goal_status <name> — full goal report
/goals — list all goals

Income:
/income_set <amount> [note] — update monthly income
/income_status — show current income setting`)
}

// /add [category] [amount] [comment]
func (h *Handler) handleAdd(chatID int64, args []string) {
	if len(args) == 0 {
		// Interactive: show category inline keyboard.
		msg := tgbotapi.NewMessage(chatID, "Select category:")
		msg.ReplyMarkup = categoryInlineKeyboard(h.cfg.CategoryNames())
		h.bot.Send(msg) //nolint:errcheck
		return
	}

	category := args[0]
	if !h.validCategory(category) {
		h.send(chatID, "Unknown category.\nValid: "+strings.Join(h.cfg.CategoryNames(), ", "))
		return
	}

	if len(args) < 2 {
		h.send(chatID, "Usage: /add <category> <amount> [comment]")
		return
	}

	amount, err := models.ParseMoney(args[1])
	if err != nil || !amount.IsPositive() {
		h.send(chatID, "Invalid amount")
		return
	}

	comment := ""
	if len(args) > 2 {
		comment = strings.Join(args[2:], " ")
	}

	h.recordExpense(chatID, category, amount, comment)
}

// /today
func (h *Handler) handleToday(chatID int64) {
	expenses, err := h.svc.GetToday(chatID)
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}
	if len(expenses) == 0 {
		h.send(chatID, "No expenses today.")
		return
	}

	breakdown := service.CategoryBreakdown(expenses)
	total := service.TotalAmount(expenses)
	limit := h.cfg.Limits.DailyTotal

	var sb strings.Builder
	sb.WriteString("Today:\n")
	sb.WriteString(categoryChart(breakdown))
	sb.WriteString(fmt.Sprintf("\nTotal: %s / %s", fmtM(total), fmtM(limit)))

	if total.GreaterThan(limit) {
		sb.WriteString(fmt.Sprintf("\nOverpay: +%s", fmtM(total.Sub(limit))))
	} else {
		sb.WriteString(fmt.Sprintf("\nUnder limit: %s", fmtM(limit.Sub(total))))
	}

	saved := h.svc.CalcSaved(expenses)
	if saved.IsPositive() {
		sb.WriteString(fmt.Sprintf("\nSaved: %s", fmtM(saved)))
	}

	if h.svc.FragmentationDetection(expenses) {
		sb.WriteString("\n[food: >2 entries]")
	}
	if !h.svc.IsControlledDay(expenses) {
		sb.WriteString("\nControlled: no")
	}

	h.send(chatID, sb.String())
}

// /week
func (h *Handler) handleWeek(chatID int64) {
	expenses, err := h.svc.GetWeek(chatID)
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}

	total := service.TotalAmount(expenses)
	avg := h.svc.DailyAverage(expenses, 7)
	limit := h.cfg.Limits.WeeklyTotal

	var sb strings.Builder
	sb.WriteString("Week:\n")
	sb.WriteString(fmt.Sprintf("Total: %s\n", fmtM(total)))
	sb.WriteString(fmt.Sprintf("Daily avg: %s\n", fmtM(avg)))
	sb.WriteString(fmt.Sprintf("Limit: %s\n", fmtM(limit)))

	if total.GreaterThan(limit) {
		sb.WriteString(fmt.Sprintf("Overpay: +%s", fmtM(total.Sub(limit))))
	} else {
		sb.WriteString(fmt.Sprintf("Under limit: %s", fmtM(limit.Sub(total))))
	}

	h.send(chatID, sb.String())
}

// /month
func (h *Handler) handleMonth(chatID int64) {
	expenses, err := h.svc.GetMonth(chatID)
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}
	if len(expenses) == 0 {
		h.send(chatID, "No expenses this month.")
		return
	}

	breakdown := service.CategoryBreakdown(expenses)
	total := service.TotalAmount(expenses)

	var sb strings.Builder
	sb.WriteString("Month:\n")
	sb.WriteString(categoryChart(breakdown))
	sb.WriteString(fmt.Sprintf("\nTotal: %s", fmtM(total)))

	h.send(chatID, sb.String())
}

// /overpay
func (h *Handler) handleOverpay(chatID int64) {
	todayExp, err := h.svc.GetToday(chatID)
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}
	monthExp, err := h.svc.GetMonth(chatID)
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}

	result := h.svc.CalcOverpay(todayExp, monthExp)

	var sb strings.Builder
	sb.WriteString("Overpay:\n")

	hasAny := false
	if result.FoodOverpay.IsPositive() {
		sb.WriteString(fmt.Sprintf("Food today: +%s\n", fmtM(result.FoodOverpay)))
		hasAny = true
	}
	if result.DayOverpay.IsPositive() {
		sb.WriteString(fmt.Sprintf("Day total: +%s\n", fmtM(result.DayOverpay)))
		hasAny = true
	}
	for cat, amt := range result.MonthOverpay {
		sb.WriteString(fmt.Sprintf("%s month: +%s\n", capitalize(cat), fmtM(amt)))
		hasAny = true
	}
	if !hasAny {
		sb.WriteString("No overpay.\n")
	}

	if recovery := h.svc.RecoveryDays(todayExp); recovery > 0 {
		sb.WriteString(fmt.Sprintf("\nRecovery: %d days at baseline", recovery))
	}
	if comfortTax := h.svc.ComfortTax(todayExp); comfortTax.IsPositive() {
		sb.WriteString(fmt.Sprintf("\nComfort tax: %s", fmtM(comfortTax)))
	}

	h.send(chatID, sb.String())
}

// /saved
func (h *Handler) handleSaved(chatID int64) {
	todayExp, err := h.svc.GetToday(chatID)
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}
	h.send(chatID, fmt.Sprintf("Saved:\nToday: %s", fmtM(h.svc.CalcSaved(todayExp))))
}

// /limits
func (h *Handler) handleLimits(chatID int64) {
	var sb strings.Builder
	sb.WriteString("Limits:\n")
	sb.WriteString(fmt.Sprintf("Daily total:  %s\n", fmtM(h.cfg.Limits.DailyTotal)))
	sb.WriteString(fmt.Sprintf("Weekly total: %s\n\n", fmtM(h.cfg.Limits.WeeklyTotal)))

	labels := map[string]string{
		config.TypeRequired: "Required",
		config.TypeFlexible: "Flexible",
		config.TypeOptional: "Optional",
	}
	for _, t := range []string{config.TypeRequired, config.TypeFlexible, config.TypeOptional} {
		cats := h.cfg.ByType(t)
		if len(cats) == 0 {
			continue
		}
		sb.WriteString(labels[t] + ":\n")
		for _, cat := range cats {
			line := fmt.Sprintf("  %-14s %s/mo", capitalize(cat.Name), fmtM(cat.MonthlyLimit))
			if !cat.DailyLimit.IsZero() {
				line += fmt.Sprintf("  (%s/day)", fmtM(cat.DailyLimit))
			}
			sb.WriteString(line + "\n")
		}
	}
	h.send(chatID, sb.String())
}

// /stats
func (h *Handler) handleStats(chatID int64) {
	monthExp, err := h.svc.GetMonth(chatID)
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}
	prevExp, err := h.svc.GetLastMonth(chatID)
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}

	stats := h.svc.CalcStats(chatID, monthExp, prevExp)

	var sb strings.Builder
	sb.WriteString("Stats:\n")
	sb.WriteString(fmt.Sprintf("Month total: %s\n", fmtM(stats.TotalMonth)))

	// Last-month comparison.
	if !stats.PrevMonthTotal.IsZero() {
		sign := "+"
		if stats.MonthDelta.IsNegative() {
			sign = ""
		}
		sb.WriteString(fmt.Sprintf("Last month:  %s (%s%s)\n",
			fmtM(stats.PrevMonthTotal), sign, fmtM(stats.MonthDelta)))
	}

	sb.WriteString(fmt.Sprintf("Burn rate:   %s/day\n", fmtM(stats.BurnRate)))
	sb.WriteString(fmt.Sprintf("Runway:      %d days\n", stats.Runway))
	sb.WriteString(fmt.Sprintf("Pressure:    %s/mo\n", fmtM(stats.MonthlyPressure)))
	sb.WriteString(fmt.Sprintf("Uncontrolled:%s\n", fmtM(stats.UncontrolledBudget)))

	if len(stats.BiggestCategories) > 0 {
		sb.WriteString("\nTop categories:\n")
		topBreakdown := make(map[string]models.Money, len(stats.BiggestCategories))
		for _, c := range stats.BiggestCategories {
			topBreakdown[c.Category] = c.Amount
		}
		sb.WriteString(categoryChart(topBreakdown))
	}

	// Goals summary.
	goals, _ := h.svc.ListGoals(chatID)
	var activeGoals []models.Goal
	for _, g := range goals {
		if g.Status == "active" {
			activeGoals = append(activeGoals, g)
		}
	}
	if len(activeGoals) > 0 {
		safe, _ := h.svc.CalcSafeGoalSpending(chatID)
		sb.WriteString("\n\nGoals:\n")
		for _, g := range activeGoals {
			pct := decimal.Zero
			if g.TargetAmount.IsPositive() {
				pct = g.TotalCovered().Mul(decimal.NewFromInt(100)).
					Div(g.TargetAmount).RoundBank(0)
			}
			sb.WriteString(fmt.Sprintf("  %-14s %s / %s (%s%%)\n",
				g.Name, fmtM(g.TotalCovered()), fmtM(g.TargetAmount), pct.StringFixed(0)))
		}
		sb.WriteString(fmt.Sprintf("Safe goal spending/mo: %s", fmtM(safe.SafeMonth)))
	}

	h.send(chatID, sb.String())
}

// /goal <amount> <days>
func (h *Handler) handleGoal(chatID int64, args []string) {
	if len(args) < 2 {
		h.send(chatID, "Usage: /goal <amount> <days>")
		return
	}
	amount, err := models.ParseMoney(args[0])
	if err != nil || !amount.IsPositive() {
		h.send(chatID, "Invalid amount")
		return
	}
	days, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil || days <= 0 {
		h.send(chatID, "Invalid days")
		return
	}
	perDay := h.svc.GoalSavings(amount, days)
	h.send(chatID, fmt.Sprintf("Goal: %s in %d days\nSave per day: %s", fmtM(amount), days, fmtM(perDay)))
}

// /range <period> | /range <from> <to>
func (h *Handler) handleRange(chatID int64, args []string) {
	if len(args) == 0 {
		h.send(chatID, "Usage:\n/range 3d\n/range 3m\n/range 3y\n/range 13-04-2026 30-04-2026")
		return
	}

	loc := h.svc.Loc()
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)

	var from, to time.Time

	if len(args) == 1 {
		n, unit, ok := parsePeriod(args[0])
		if !ok {
			h.send(chatID, "Invalid period. Use 3d / 3m / 3y")
			return
		}
		to = today
		switch unit {
		case 'd':
			from = today.AddDate(0, 0, -(n - 1))
		case 'm':
			from = today.AddDate(0, -n, 0)
		case 'y':
			from = today.AddDate(-n, 0, 0)
		default:
			h.send(chatID, "Invalid unit. Use d, m, y")
			return
		}
	} else if len(args) == 2 {
		var err error
		from, err = time.ParseInLocation("02-01-2006", args[0], loc)
		if err != nil {
			h.send(chatID, "Invalid from date. Use dd-mm-yyyy")
			return
		}
		to, err = time.ParseInLocation("02-01-2006", args[1], loc)
		if err != nil {
			h.send(chatID, "Invalid to date. Use dd-mm-yyyy")
			return
		}
	} else {
		h.send(chatID, "Usage: /range <period> or /range <from> <to>")
		return
	}

	if to.Before(from) {
		h.send(chatID, "to must be after from")
		return
	}

	expenses, err := h.svc.GetRange(chatID, from, to)
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}
	if len(expenses) == 0 {
		h.send(chatID, "No expenses in range.")
		return
	}

	days := int(to.Sub(from).Hours()/24) + 1
	total := service.TotalAmount(expenses)
	avg := h.svc.DailyAverage(expenses, days)
	breakdown := service.CategoryBreakdown(expenses)

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Range %s — %s:\n", from.Format("02.01"), to.Format("02.01.2006")))
	sb.WriteString(categoryChart(breakdown))
	sb.WriteString(fmt.Sprintf("\nTotal: %s\n", fmtM(total)))
	sb.WriteString(fmt.Sprintf("Daily avg: %s", fmtM(avg)))

	h.send(chatID, sb.String())
}

// /undo
func (h *Handler) handleUndo(chatID int64) {
	removed, err := h.svc.RemoveLast(chatID)
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}
	if removed == nil {
		h.send(chatID, "Nothing to undo today.")
		return
	}
	h.send(chatID, fmt.Sprintf(
		"Removed: %s %s (%s)",
		capitalize(removed.Category),
		fmtM(removed.Amount),
		removed.Comment,
	))
}

// /export — sends current month as a CSV document.
func (h *Handler) handleExport(chatID int64) {
	loc := h.svc.Loc()
	now := time.Now().In(loc)
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)

	csvContent, err := h.svc.ExportCSV(chatID, monthStart, today)
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}
	if csvContent == "" {
		h.send(chatID, "No data to export.")
		return
	}

	filename := fmt.Sprintf("expenses-%s.csv", now.Format("2006-01"))
	doc := tgbotapi.NewDocument(chatID, tgbotapi.FileReader{
		Name:   filename,
		Reader: strings.NewReader(csvContent),
	})
	h.bot.Send(doc) //nolint:errcheck
}

// /left — how much per day to survive the rest of the month.
func (h *Handler) handleLeft(chatID int64) {
	rem, err := h.svc.CalcMonthRemaining(chatID)
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Month survival:\n"))
	sb.WriteString(fmt.Sprintf("Budget:    %s\n", fmtM(rem.BudgetTotal)))
	sb.WriteString(fmt.Sprintf("Spent:     %s\n", fmtM(rem.SpentSoFar)))

	if rem.IsOverBudget {
		sb.WriteString(fmt.Sprintf("Left:      -%s  (over budget)\n", fmtM(rem.BudgetLeft.Abs())))
		sb.WriteString(fmt.Sprintf("Days left: %d\n", rem.DaysLeft))
		sb.WriteString("Daily:     0  (budget exhausted)")
	} else {
		sb.WriteString(fmt.Sprintf("Left:      %s\n", fmtM(rem.BudgetLeft)))
		sb.WriteString(fmt.Sprintf("Days left: %d\n", rem.DaysLeft))
		sb.WriteString(fmt.Sprintf("Daily:     %s", fmtM(rem.DailyAllowance)))
	}

	h.send(chatID, sb.String())
}

// /survive [amount] — activate survival mode, or show status
func (h *Handler) handleSurvive(chatID int64, args []string) {
	if len(args) == 0 {
		// Show current status.
		status, err := h.svc.CalcSurvivalStatus(chatID)
		if err != nil {
			h.send(chatID, "Error: "+err.Error())
			return
		}
		if status == nil {
			h.send(chatID, "Survival mode is off.\nActivate: /survive <amount>")
			return
		}
		h.send(chatID, h.formatSurvivalStatus(status))
		return
	}

	amount, err := models.ParseMoney(args[0])
	if err != nil || !amount.IsPositive() {
		h.send(chatID, "Invalid amount. Usage: /survive 15000")
		return
	}
	if err := h.svc.ActivateSurvival(chatID, amount); err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}

	nextSalary := h.cfg.NextSalaryDate(time.Now().In(h.svc.Loc()), h.svc.Loc())
	daysLeft := int(nextSalary.Sub(time.Now().In(h.svc.Loc())).Hours()/24) + 1
	h.send(chatID, fmt.Sprintf(
		"Survival mode ON\nAmount: %s\nNext salary: %s (%d days)\n\nUse /survive to check status.\n/normal to exit.",
		fmtM(amount), nextSalary.Format("02.01"), daysLeft,
	))
}

// /normal — exit survival mode
func (h *Handler) handleNormal(chatID int64) {
	if err := h.svc.DeactivateSurvival(chatID); err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}
	h.send(chatID, "Survival mode OFF. Back to normal.")
}

// /budget — three-tier budget breakdown
func (h *Handler) handleBudget(chatID int64) {
	b, err := h.svc.CalcBudgetBreakdown(chatID)
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Budget breakdown:\n"))
	sb.WriteString(fmt.Sprintf("Income:       %s\n\n", fmtM(b.Income)))

	sb.WriteString(fmt.Sprintf("Required:     %s limit / %s min\n", fmtM(b.RequiredLimit), fmtM(b.RequiredMin)))
	sb.WriteString(fmt.Sprintf("  spent:      %s\n", fmtM(b.RequiredSpent)))
	sb.WriteString(fmt.Sprintf("Flexible:     %s limit / %s min\n", fmtM(b.FlexibleLimit), fmtM(b.FlexibleMin)))
	sb.WriteString(fmt.Sprintf("  spent:      %s\n", fmtM(b.FlexibleSpent)))
	sb.WriteString(fmt.Sprintf("Optional:     %s limit\n", fmtM(b.OptionalLimit)))
	sb.WriteString(fmt.Sprintf("  spent:      %s\n\n", fmtM(b.OptionalSpent)))

	sb.WriteString(fmt.Sprintf("Comfort life: %s/mo\n", fmtM(b.ComfortTotal)))
	sb.WriteString(fmt.Sprintf("Survival min: %s/mo\n", fmtM(b.MinimalTotal)))
	sb.WriteString(fmt.Sprintf("Compressible: %s", fmtM(b.Compressible)))

	h.send(chatID, sb.String())
}

func (h *Handler) formatSurvivalStatus(s *service.SurvivalStatus) string {
	var sb strings.Builder
	sb.WriteString("Survival mode:\n")
	sb.WriteString(fmt.Sprintf("Until:      %s (%d days)\n", s.State.TargetDate.Format("02.01"), s.DaysLeft))
	sb.WriteString(fmt.Sprintf("Started:    %s\n", fmtM(s.State.Amount)))
	sb.WriteString(fmt.Sprintf("Spent:      %s\n", fmtM(s.SpentSince)))
	sb.WriteString(fmt.Sprintf("Remaining:  %s\n", fmtM(s.Remaining)))
	sb.WriteString(fmt.Sprintf("Daily:      %s\n", fmtM(s.DailyBudget)))
	sb.WriteString(fmt.Sprintf("Floor req:  %s/day\n", fmtM(s.RequiredDaily)))

	if s.CanSurvive {
		sb.WriteString("Status:     on track\n")
	} else {
		sb.WriteString(fmt.Sprintf("Status:     deficit %s/day\n", fmtM(s.Deficit)))
	}

	if len(s.CutSuggestions) > 0 {
		sb.WriteString("\nWhere to cut:\n")
		for i, c := range s.CutSuggestions {
			if i >= 4 {
				break
			}
			sb.WriteString(fmt.Sprintf("  %s (%s): -%s\n",
				capitalize(c.Category), c.Type, fmtM(c.CanCut)))
		}
	}
	return sb.String()
}

func (h *Handler) validCategory(cat string) bool {
	_, ok := h.cfg.Category(cat)
	return ok
}

// /goal_create <name> <amount> [days] [linked_category]
func (h *Handler) handleGoalCreate(chatID int64, args []string) {
	if len(args) < 2 {
		h.send(chatID, "Usage: /goal_create <name> <amount> [days] [category]\nExample: /goal_create dental 500000 180")
		return
	}
	name := args[0]
	amount, err := models.ParseMoney(args[1])
	if err != nil || !amount.IsPositive() {
		h.send(chatID, "Invalid amount")
		return
	}
	targetDays := 0
	linkedCat := ""
	if len(args) >= 3 {
		if d, err2 := strconv.Atoi(args[2]); err2 == nil && d > 0 {
			targetDays = d
		} else {
			// third arg is category, not days
			if h.validCategory(args[2]) {
				linkedCat = args[2]
			}
		}
	}
	if len(args) >= 4 && h.validCategory(args[3]) {
		linkedCat = args[3]
	}
	if err := h.svc.CreateGoal(chatID, name, amount, targetDays, linkedCat); err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Goal created: %s\n", name))
	sb.WriteString(fmt.Sprintf("Target: %s", fmtM(amount)))
	if targetDays > 0 {
		perDay := amount.Div(decimal.NewFromInt(int64(targetDays))).RoundBank(0)
		sb.WriteString(fmt.Sprintf("\nDeadline: %d days (%s/day)", targetDays, fmtM(perDay)))
	}
	if linkedCat != "" {
		sb.WriteString(fmt.Sprintf("\nLinked category: %s", linkedCat))
	}
	sb.WriteString("\n\nUse /goal_fund or /goal_spend to track progress.")
	h.send(chatID, sb.String())
}

// /goal_fund <name> <amount>
func (h *Handler) handleGoalFund(chatID int64, args []string) {
	if len(args) < 2 {
		h.send(chatID, "Usage: /goal_fund <name> <amount>")
		return
	}
	goalName := args[0]
	amount, err := models.ParseMoney(args[1])
	if err != nil || !amount.IsPositive() {
		h.send(chatID, "Invalid amount")
		return
	}
	if err := h.svc.FundGoal(chatID, goalName, amount); err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}
	goal, _ := h.svc.GetGoal(chatID, goalName)
	if goal == nil {
		h.send(chatID, fmt.Sprintf("Funded %s → %s", goalName, fmtM(amount)))
		return
	}
	covered := goal.TotalCovered()
	remaining := goal.Remaining()
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Funded %s: +%s\n", goalName, fmtM(amount)))
	sb.WriteString(fmt.Sprintf("Covered: %s / %s", fmtM(covered), fmtM(goal.TargetAmount)))
	if remaining.IsZero() {
		sb.WriteString("\nGoal complete!")
	} else {
		sb.WriteString(fmt.Sprintf("\nRemaining: %s", fmtM(remaining)))
	}
	h.send(chatID, sb.String())
}

// /goal_spend <name> <amount> [comment]
func (h *Handler) handleGoalSpend(chatID int64, args []string) {
	if len(args) < 2 {
		h.send(chatID, "Usage: /goal_spend <name> <amount> [comment]")
		return
	}
	goalName := args[0]
	amount, err := models.ParseMoney(args[1])
	if err != nil || !amount.IsPositive() {
		h.send(chatID, "Invalid amount")
		return
	}
	comment := ""
	if len(args) > 2 {
		comment = strings.Join(args[2:], " ")
	}
	if err := h.svc.SpendOnGoal(chatID, goalName, amount, comment); err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}
	goal, _ := h.svc.GetGoal(chatID, goalName)
	if goal == nil {
		h.send(chatID, fmt.Sprintf("Spent on %s: %s", goalName, fmtM(amount)))
		return
	}
	covered := goal.TotalCovered()
	remaining := goal.Remaining()
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Spent on %s: %s", goalName, fmtM(amount)))
	if goal.LinkedCategory != "" {
		sb.WriteString(fmt.Sprintf(" (→ %s)", goal.LinkedCategory))
	}
	sb.WriteString(fmt.Sprintf("\nCovered: %s / %s", fmtM(covered), fmtM(goal.TargetAmount)))
	if remaining.IsZero() {
		sb.WriteString("\nGoal complete!")
	} else {
		sb.WriteString(fmt.Sprintf("\nRemaining: %s", fmtM(remaining)))
	}
	h.send(chatID, sb.String())
}

// /goal_status <name>
func (h *Handler) handleGoalStatus(chatID int64, args []string) {
	if len(args) < 1 {
		h.send(chatID, "Usage: /goal_status <name>")
		return
	}
	status, err := h.svc.CalcGoalStatus(chatID, args[0])
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}
	if status == nil {
		h.send(chatID, fmt.Sprintf("Goal %q not found.", args[0]))
		return
	}
	h.send(chatID, h.formatGoalStatus(status))
}

func (h *Handler) formatGoalStatus(s *service.GoalStatus) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Goal: %s\n", s.Goal.Name))
	sb.WriteString(fmt.Sprintf("Status:   %s\n", s.Goal.Status))
	sb.WriteString(fmt.Sprintf("Target:   %s\n", fmtM(s.Goal.TargetAmount)))

	if !s.FundedAmount.IsZero() {
		sb.WriteString(fmt.Sprintf("Funded:   %s\n", fmtM(s.FundedAmount)))
	}
	if !s.SpentAmount.IsZero() {
		sb.WriteString(fmt.Sprintf("Spent:    %s\n", fmtM(s.SpentAmount)))
	}
	sb.WriteString(fmt.Sprintf("Covered:  %s\n", fmtM(s.TotalCovered)))
	sb.WriteString(fmt.Sprintf("Remaining:%s\n", fmtM(s.Remaining)))

	if s.Goal.LinkedCategory != "" {
		sb.WriteString(fmt.Sprintf("Category: %s\n", s.Goal.LinkedCategory))
	}

	sb.WriteString(fmt.Sprintf("\nDays elapsed: %d\n", s.DaysElapsed))
	if s.DaysLeft >= 0 {
		sb.WriteString(fmt.Sprintf("Days left:    %d\n", s.DaysLeft))
	}

	sb.WriteString(fmt.Sprintf("Actual pace:  %s/day\n", fmtM(s.ActualPerDay)))
	if s.RecommendedPerDay.IsPositive() {
		sb.WriteString(fmt.Sprintf("Needed pace:  %s/day\n", fmtM(s.RecommendedPerDay)))
	}

	if s.Goal.TargetDays > 0 {
		if s.IsOnTrack {
			sb.WriteString("Pace:         on track\n")
		} else {
			sb.WriteString("Pace:         behind\n")
		}
	}

	sb.WriteString("\nYou can spend on this goal now:\n")
	sb.WriteString(fmt.Sprintf("  safe today:  %s\n", fmtM(s.SafeNow)))
	sb.WriteString(fmt.Sprintf("  safe week:   %s\n", fmtM(s.SafeWeek)))
	sb.WriteString(fmt.Sprintf("  safe month:  %s\n", fmtM(s.SafeMonth)))
	sb.WriteString(fmt.Sprintf("\nNormal monthly capacity: %s\n", fmtM(s.NormalMonthly)))
	sb.WriteString(fmt.Sprintf("Max monthly capacity:    %s", fmtM(s.MaxMonthly)))

	return sb.String()
}

// /goals — list all goals
func (h *Handler) handleGoals(chatID int64) {
	goals, err := h.svc.ListGoals(chatID)
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}
	if len(goals) == 0 {
		h.send(chatID, "No goals yet.\nCreate one: /goal_create <name> <amount> [days]")
		return
	}
	var sb strings.Builder
	sb.WriteString("Goals:\n\n")
	for _, g := range goals {
		covered := g.TotalCovered()
		remaining := g.Remaining()
		pct := decimal.Zero
		if g.TargetAmount.IsPositive() {
			pct = covered.Mul(decimal.NewFromInt(100)).Div(g.TargetAmount).RoundBank(0)
		}
		icon := ""
		if g.Status == "done" {
			icon = " ✓"
		}
		sb.WriteString(fmt.Sprintf("%s%s\n", g.Name, icon))
		sb.WriteString(fmt.Sprintf("  Target:    %s\n", fmtM(g.TargetAmount)))
		sb.WriteString(fmt.Sprintf("  Covered:   %s (%s%%)\n", fmtM(covered), pct.StringFixed(0)))
		if g.Status == "active" {
			sb.WriteString(fmt.Sprintf("  Remaining: %s\n", fmtM(remaining)))
		}
		if g.TargetDays > 0 {
			sb.WriteString(fmt.Sprintf("  Deadline:  %d days from start\n", g.TargetDays))
		}
		sb.WriteString("\n")
	}
	h.send(chatID, strings.TrimRight(sb.String(), "\n"))
}

// /income_set <amount> [note]
func (h *Handler) handleIncomeSet(chatID int64, args []string) {
	if len(args) < 1 {
		h.send(chatID, "Usage: /income_set <amount> [note]\nExample: /income_set 350000 raise\nUse 0 to revert to config default.")
		return
	}
	amount, err := models.ParseMoney(args[0])
	if err != nil {
		h.send(chatID, "Invalid amount")
		return
	}
	// 0 = clear override, revert to config
	if amount.IsZero() {
		if err := h.svc.ClearIncomeOverride(chatID); err != nil {
			h.send(chatID, "Error: "+err.Error())
			return
		}
		h.send(chatID, fmt.Sprintf("Income override cleared.\nUsing config default: %s/mo", fmtM(h.cfg.MonthlyIncome)))
		return
	}
	if !amount.IsPositive() {
		h.send(chatID, "Amount must be positive (or 0 to reset)")
		return
	}
	note := ""
	if len(args) > 1 {
		note = strings.Join(args[1:], " ")
	}
	if err := h.svc.SetIncomeOverride(chatID, amount, note); err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Income updated: %s/mo\n", fmtM(amount)))
	if note != "" {
		sb.WriteString(fmt.Sprintf("Note: %s\n", note))
	}
	sb.WriteString("\nAll budget calculations (/left, /stats, /budget) now use this income.\nTo revert to config default: /income_set 0")
	h.send(chatID, sb.String())
}

// /income_status
func (h *Handler) handleIncomeStatus(chatID int64) {
	override, err := h.svc.GetIncomeOverride(chatID)
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}
	effective := h.svc.GetEffectiveIncome(chatID)
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Income: %s/mo\n", fmtM(effective)))
	if override != nil && override.MonthlyIncome.IsPositive() {
		sb.WriteString(fmt.Sprintf("Source: override (set %s)\n", override.UpdatedAt.Format("02.01.2006")))
		if override.Note != "" {
			sb.WriteString(fmt.Sprintf("Note:   %s\n", override.Note))
		}
		sb.WriteString(fmt.Sprintf("Config: %s/mo\n", fmtM(h.cfg.MonthlyIncome)))
		sb.WriteString("\nTo revert to config: /income_set 0")
	} else {
		sb.WriteString("Source: config default\n")
		sb.WriteString("\nTo change: /income_set <amount>")
	}
	h.send(chatID, sb.String())
}
