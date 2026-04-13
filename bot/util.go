package bot

import (
	"strconv"
	"strings"

	"finance/models"
)

// entry is a category+amount pair used for sorted display.
type entry struct {
	k string
	v models.Money
}

// sortedBreakdown converts a breakdown map to a slice sorted by amount descending.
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

// fmtM formats a Money value as whole rubles with thousand space separators.
// 1800 → "1 800", 290000 → "290 000", 50 → "50"
func fmtM(m models.Money) string {
	s := m.StringFixed(0)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	n := len(s)
	var b strings.Builder
	for i := 0; i < n; i++ {
		if i > 0 && (n-i)%3 == 0 {
			b.WriteByte(' ')
		}
		b.WriteByte(s[i])
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// capitalize uppercases the first character of s.
func capitalize(s string) string {
	if len(s) == 0 {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// parsePeriod parses strings like "3d", "2m", "1y" into (n, unit).
func parsePeriod(s string) (n int, unit byte, ok bool) {
	if len(s) < 2 {
		return
	}
	v, err := strconv.Atoi(s[:len(s)-1])
	if err != nil || v <= 0 {
		return
	}
	return v, s[len(s)-1], true
}
