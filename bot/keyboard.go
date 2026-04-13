package bot

import (
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// categoryInlineKeyboard builds an inline keyboard with categories in 3 columns.
func categoryInlineKeyboard(categories []string) tgbotapi.InlineKeyboardMarkup {
	const cols = 3
	var rows [][]tgbotapi.InlineKeyboardButton
	var row []tgbotapi.InlineKeyboardButton

	for i, cat := range categories {
		row = append(row, tgbotapi.NewInlineKeyboardButtonData(capitalize(cat), "cat:"+cat))
		if len(row) == cols || i == len(categories)-1 {
			rows = append(rows, row)
			row = nil
		}
	}
	return tgbotapi.NewInlineKeyboardMarkup(rows...)
}

// mainReplyKeyboard returns a persistent bottom keyboard with common commands.
func mainReplyKeyboard() tgbotapi.ReplyKeyboardMarkup {
	kb := tgbotapi.NewReplyKeyboard(
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton("/today"),
			tgbotapi.NewKeyboardButton("/week"),
			tgbotapi.NewKeyboardButton("/month"),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton("/add"),
			tgbotapi.NewKeyboardButton("/stats"),
			tgbotapi.NewKeyboardButton("/overpay"),
		),
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton("/saved"),
			tgbotapi.NewKeyboardButton("/undo"),
			tgbotapi.NewKeyboardButton("/export"),
		),
	)
	kb.ResizeKeyboard = true
	return kb
}
