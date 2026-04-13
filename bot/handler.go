package bot

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"finance/config"
	"finance/models"
	"finance/service"
)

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
/stats    — full report with last-month comparison
/overpay  — limit breaches + comfort tax
/saved    — savings vs baseline
/limits   — all limits
/goal <amount> <days> — daily savings target
/range <3d|3m|3y> or <dd-mm-yyyy dd-mm-yyyy>
/undo     — remove last today's expense
/export   — download this month as CSV`)
}

// /add [category] [amount] [comment]
func (h *Handler) handleAdd(chatID int64, args []string) {
	if len(args) == 0 {
		// Interactive: show category inline keyboard.
		msg := tgbotapi.NewMessage(chatID, "Select category:")
		msg.ReplyMarkup = categoryInlineKeyboard(h.cfg.Categories)
		h.bot.Send(msg) //nolint:errcheck
		return
	}

	category := args[0]
	if !h.validCategory(category) {
		h.send(chatID, "Unknown category.\nValid: "+strings.Join(h.cfg.Categories, ", "))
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
	l := h.cfg.Limits
	var sb strings.Builder
	sb.WriteString("Limits:\n")
	sb.WriteString(fmt.Sprintf("Daily total:           %s\n", fmtM(l.DailyTotal)))
	sb.WriteString(fmt.Sprintf("Weekly total:          %s\n", fmtM(l.WeeklyTotal)))
	sb.WriteString(fmt.Sprintf("Food daily:            %s\n", fmtM(l.FoodDaily)))
	sb.WriteString(fmt.Sprintf("Taxi monthly:          %s\n", fmtM(l.TaxiMonthly)))
	sb.WriteString(fmt.Sprintf("Clothes monthly:       %s\n", fmtM(l.ClothesMonthly)))
	sb.WriteString(fmt.Sprintf("Nicotine monthly:      %s\n", fmtM(l.NicotineMonthly)))
	sb.WriteString(fmt.Sprintf("Subscriptions monthly: %s\n", fmtM(l.SubscriptionsMonthly)))
	sb.WriteString(fmt.Sprintf("Medicine monthly:      %s", fmtM(l.MedicineMonthly)))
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

	stats := h.svc.CalcStats(monthExp, prevExp)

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

func (h *Handler) validCategory(cat string) bool {
	for _, c := range h.cfg.Categories {
		if c == cat {
			return true
		}
	}
	return false
}
