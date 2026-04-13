package bot

import (
	"fmt"
	"strings"

	"github.com/shopspring/decimal"

	"finance/models"
)

const chartBarWidth = 14

// categoryChart renders an ASCII bar chart from a breakdown map.
// Returns empty string if breakdown is empty.
func categoryChart(breakdown map[string]models.Money) string {
	if len(breakdown) == 0 {
		return ""
	}

	entries := sortedBreakdown(breakdown)

	// Find max to normalize bars.
	maxAmt := entries[0].v

	var sb strings.Builder
	for _, e := range entries {
		sb.WriteString(barLine(e.k, e.v, maxAmt, chartBarWidth))
		sb.WriteByte('\n')
	}
	return sb.String()
}

func barLine(label string, amount, max models.Money, width int) string {
	filled := 0
	if !max.IsZero() {
		ratio := amount.Div(max)
		filled = int(ratio.Mul(decimal.NewFromInt(int64(width))).IntPart())
		if filled > width {
			filled = width
		}
	}
	bar := strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
	return fmt.Sprintf("%-11s|%s| %s", capitalize(label), bar, fmtM(amount))
}
