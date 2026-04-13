package bot

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"finance/service"
)

// Scheduler sends daily reports to all registered users at the configured time.
type Scheduler struct {
	bot *tgbotapi.BotAPI
	svc *service.FinanceService
}

func NewScheduler(bot *tgbotapi.BotAPI, svc *service.FinanceService) *Scheduler {
	return &Scheduler{bot: bot, svc: svc}
}

// Start runs the scheduler loop. Blocks until ctx is cancelled.
// reportTime is "HH:MM" format; empty string disables the scheduler.
func (s *Scheduler) Start(ctx context.Context, reportTime string) {
	if reportTime == "" {
		return
	}

	var hour, min int
	if _, err := fmt.Sscanf(reportTime, "%d:%d", &hour, &min); err != nil {
		log.Printf("scheduler: invalid report_time %q: %v", reportTime, err)
		return
	}

	loc := s.svc.Loc()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()

	var lastDate string

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			local := now.In(loc)
			if local.Hour() == hour && local.Minute() == min {
				today := local.Format("2006-01-02")
				if today != lastDate {
					s.sendAll(local)
					lastDate = today
				}
			}
		}
	}
}

func (s *Scheduler) sendAll(now time.Time) {
	ids, err := s.svc.AllChatIDs()
	if err != nil {
		log.Printf("scheduler: fetch chat IDs: %v", err)
		return
	}
	for _, chatID := range ids {
		s.sendReport(chatID, now)
	}
}

func (s *Scheduler) sendReport(chatID int64, now time.Time) {
	expenses, err := s.svc.GetToday(chatID)
	if err != nil {
		return
	}

	cfg := s.svc.Cfg()
	total := service.TotalAmount(expenses)
	breakdown := service.CategoryBreakdown(expenses)

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Daily report — %s\n\n", now.Format("02.01.2006")))

	if len(expenses) == 0 {
		sb.WriteString("No expenses today.")
	} else {
		sb.WriteString(categoryChart(breakdown))
		sb.WriteString(fmt.Sprintf("\nTotal: %s", fmtM(total)))

		limit := cfg.Limits.DailyTotal
		if total.GreaterThan(limit) {
			sb.WriteString(fmt.Sprintf("\nOverpay: +%s", fmtM(total.Sub(limit))))
		} else {
			sb.WriteString(fmt.Sprintf("\nUnder limit: %s", fmtM(limit.Sub(total))))
		}
	}

	msg := tgbotapi.NewMessage(chatID, sb.String())
	s.bot.Send(msg) //nolint:errcheck
}
