package bot

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"finance/config"
	"finance/models"
	"finance/service"
)

type Handler struct {
	bot *tgbotapi.BotAPI
	svc *service.FinanceService
	cfg *config.Config
}

func New(token string, svc *service.FinanceService, cfg *config.Config) (*Handler, error) {
	bot, err := tgbotapi.NewBotAPI(token)
	if err != nil {
		return nil, err
	}
	return &Handler{bot: bot, svc: svc, cfg: cfg}, nil
}

func (h *Handler) Run() {
	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60
	updates := h.bot.GetUpdatesChan(u)
	for update := range updates {
		if update.Message == nil {
			continue
		}
		h.handle(update.Message)
	}
}

func (h *Handler) send(chatID int64, text string) {
	msg := tgbotapi.NewMessage(chatID, text)
	h.bot.Send(msg) //nolint:errcheck
}

func (h *Handler) handle(msg *tgbotapi.Message) {
	parts := strings.Fields(msg.Text)
	if len(parts) == 0 {
		return
	}

	cmd := strings.SplitN(parts[0], "@", 2)[0]
	args := parts[1:]
	chatID := msg.Chat.ID

	switch cmd {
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
	default:
		h.send(chatID, "Unknown command.\n\nCommands: /add /today /week /month /overpay /saved /limits /stats /goal /range")
	}
}

// /add <category> <amount> [comment]
func (h *Handler) handleAdd(chatID int64, args []string) {
	if len(args) < 2 {
		h.send(chatID, "Usage: /add <category> <amount> [comment]")
		return
	}

	category := args[0]

	amount, err := models.ParseMoney(args[1])
	if err != nil || !amount.IsPositive() {
		h.send(chatID, "Invalid amount")
		return
	}

	valid := false
	for _, cat := range h.cfg.Categories {
		if cat == category {
			valid = true
			break
		}
	}
	if !valid {
		h.send(chatID, "Unknown category.\nValid: "+strings.Join(h.cfg.Categories, ", "))
		return
	}

	comment := ""
	if len(args) > 2 {
		comment = strings.Join(args[2:], " ")
	}

	if err := h.svc.AddExpense(category, amount, comment); err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}

	h.send(chatID, fmt.Sprintf("Added: %s %s", category, amount))
}

// /today
func (h *Handler) handleToday(chatID int64) {
	expenses, err := h.svc.GetToday()
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}

	if len(expenses) == 0 {
		h.send(chatID, "No expenses today")
		return
	}

	breakdown := service.CategoryBreakdown(expenses)
	total := service.TotalAmount(expenses)

	var sb strings.Builder
	sb.WriteString("Today:\n")
	for _, e := range sortedBreakdown(breakdown) {
		sb.WriteString(fmt.Sprintf("%s: %s\n", capitalize(e.k), e.v))
	}
	sb.WriteString(fmt.Sprintf("Total: %s\n", total))

	overpay := h.svc.CalcOverpay(expenses, expenses)
	if overpay.DayOverpay.IsPositive() {
		sb.WriteString(fmt.Sprintf("\nOverpay: +%s", overpay.DayOverpay))
	}
	saved := h.svc.CalcSaved(expenses)
	sb.WriteString(fmt.Sprintf("\nSaved: %s", saved))

	if h.svc.FragmentationDetection(expenses) {
		sb.WriteString("\n\n[food fragmentation: >2 entries]")
	}
	if h.svc.IsControlledDay(expenses) {
		sb.WriteString("\nControlled: yes")
	} else {
		sb.WriteString("\nControlled: no")
	}

	h.send(chatID, sb.String())
}

// /week
func (h *Handler) handleWeek(chatID int64) {
	expenses, err := h.svc.GetWeek()
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}

	total := service.TotalAmount(expenses)
	avg := h.svc.DailyAverage(expenses, 7)
	limit := h.cfg.Limits.WeeklyTotal

	var sb strings.Builder
	sb.WriteString("Week:\n")
	sb.WriteString(fmt.Sprintf("Total: %s\n", total))
	sb.WriteString(fmt.Sprintf("Daily avg: %s\n", avg))
	sb.WriteString(fmt.Sprintf("Limit: %s\n", limit))

	if total.GreaterThan(limit) {
		sb.WriteString(fmt.Sprintf("Overpay: +%s", total.Sub(limit)))
	} else {
		sb.WriteString(fmt.Sprintf("Under limit: %s", limit.Sub(total)))
	}

	h.send(chatID, sb.String())
}

// /month
func (h *Handler) handleMonth(chatID int64) {
	expenses, err := h.svc.GetMonth()
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}

	if len(expenses) == 0 {
		h.send(chatID, "No expenses this month")
		return
	}

	breakdown := service.CategoryBreakdown(expenses)
	total := service.TotalAmount(expenses)

	var sb strings.Builder
	sb.WriteString("Month:\n")
	for _, e := range sortedBreakdown(breakdown) {
		sb.WriteString(fmt.Sprintf("%s: %s\n", capitalize(e.k), e.v))
	}
	sb.WriteString(fmt.Sprintf("Total: %s", total))

	h.send(chatID, sb.String())
}

// /overpay
func (h *Handler) handleOverpay(chatID int64) {
	todayExp, err := h.svc.GetToday()
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}
	monthExp, err := h.svc.GetMonth()
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}

	result := h.svc.CalcOverpay(todayExp, monthExp)

	var sb strings.Builder
	sb.WriteString("Overpay:\n")

	hasAny := false
	if result.FoodOverpay.IsPositive() {
		sb.WriteString(fmt.Sprintf("Food today: +%s\n", result.FoodOverpay))
		hasAny = true
	}
	if result.DayOverpay.IsPositive() {
		sb.WriteString(fmt.Sprintf("Day total: +%s\n", result.DayOverpay))
		hasAny = true
	}
	for cat, amt := range result.MonthOverpay {
		sb.WriteString(fmt.Sprintf("%s month: +%s\n", capitalize(cat), amt))
		hasAny = true
	}
	if !hasAny {
		sb.WriteString("No overpay\n")
	}

	if recovery := h.svc.RecoveryDays(todayExp); recovery > 0 {
		sb.WriteString(fmt.Sprintf("\nRecovery: %d days at baseline", recovery))
	}

	if comfortTax := h.svc.ComfortTax(todayExp); comfortTax.IsPositive() {
		sb.WriteString(fmt.Sprintf("\nComfort tax: %s", comfortTax))
	}

	h.send(chatID, sb.String())
}

// /saved
func (h *Handler) handleSaved(chatID int64) {
	todayExp, err := h.svc.GetToday()
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}
	h.send(chatID, fmt.Sprintf("Saved:\nToday: %s", h.svc.CalcSaved(todayExp)))
}

// /limits
func (h *Handler) handleLimits(chatID int64) {
	l := h.cfg.Limits
	var sb strings.Builder
	sb.WriteString("Limits:\n")
	sb.WriteString(fmt.Sprintf("Daily total: %s\n", l.DailyTotal))
	sb.WriteString(fmt.Sprintf("Weekly total: %s\n", l.WeeklyTotal))
	sb.WriteString(fmt.Sprintf("Food daily: %s\n", l.FoodDaily))
	sb.WriteString(fmt.Sprintf("Taxi monthly: %s\n", l.TaxiMonthly))
	sb.WriteString(fmt.Sprintf("Clothes monthly: %s\n", l.ClothesMonthly))
	sb.WriteString(fmt.Sprintf("Nicotine monthly: %s\n", l.NicotineMonthly))
	sb.WriteString(fmt.Sprintf("Subscriptions monthly: %s\n", l.SubscriptionsMonthly))
	sb.WriteString(fmt.Sprintf("Medicine monthly: %s", l.MedicineMonthly))
	h.send(chatID, sb.String())
}

// /stats
func (h *Handler) handleStats(chatID int64) {
	monthExp, err := h.svc.GetMonth()
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}

	stats := h.svc.CalcStats(monthExp)

	var sb strings.Builder
	sb.WriteString("Stats:\n")
	sb.WriteString(fmt.Sprintf("Month total: %s\n", stats.TotalMonth))
	sb.WriteString(fmt.Sprintf("Burn rate: %s/day\n", stats.BurnRate))
	sb.WriteString(fmt.Sprintf("Runway: %d days\n", stats.Runway))
	sb.WriteString(fmt.Sprintf("Monthly pressure: %s\n", stats.MonthlyPressure))
	sb.WriteString(fmt.Sprintf("Uncontrolled budget: %s\n", stats.UncontrolledBudget))

	if len(stats.BiggestCategories) > 0 {
		sb.WriteString("\nTop categories:\n")
		for _, cat := range stats.BiggestCategories {
			sb.WriteString(fmt.Sprintf("%s: %s\n", capitalize(cat.Category), cat.Amount))
		}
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
	h.send(chatID, fmt.Sprintf("Goal: %s in %d days\nSave per day: %s", amount, days, perDay))
}

// /range <period> | /range <from> <to>
// Period: 3d, 3m, 3y
// Date range: 13-04-2026 30-04-2026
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
		period := args[0]
		if len(period) < 2 {
			h.send(chatID, "Invalid period")
			return
		}
		n, err := strconv.Atoi(period[:len(period)-1])
		if err != nil || n <= 0 {
			h.send(chatID, "Invalid period number")
			return
		}
		to = today
		switch period[len(period)-1] {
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

	expenses, err := h.svc.GetRange(from, to)
	if err != nil {
		h.send(chatID, "Error: "+err.Error())
		return
	}

	if len(expenses) == 0 {
		h.send(chatID, "No expenses in range")
		return
	}

	days := int(to.Sub(from).Hours()/24) + 1
	total := service.TotalAmount(expenses)
	avg := h.svc.DailyAverage(expenses, days)

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Range %s - %s:\n", from.Format("02.01.2006"), to.Format("02.01.2006")))
	for _, e := range sortedBreakdown(service.CategoryBreakdown(expenses)) {
		sb.WriteString(fmt.Sprintf("%s: %s\n", capitalize(e.k), e.v))
	}
	sb.WriteString(fmt.Sprintf("Total: %s\n", total))
	sb.WriteString(fmt.Sprintf("Daily avg: %s", avg))

	h.send(chatID, sb.String())
}

type entry struct {
	k string
	v models.Money
}

func sortedBreakdown(m map[string]models.Money) []entry {
	result := make([]entry, 0, len(m))
	for k, v := range m {
		result = append(result, entry{k, v})
	}
	for i := 1; i < len(result); i++ {
		for j := i; j > 0 && result[j].v.GreaterThan(result[j-1].v); j-- {
			result[j], result[j-1] = result[j-1], result[j]
		}
	}
	return result
}

func capitalize(s string) string {
	if len(s) == 0 {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
