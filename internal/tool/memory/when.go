package memory

import (
	"strconv"
	"strings"
	"time"
)

// parseWhenWindow turns a plain-English or ISO date filter into an inclusive
// UTC time window [since, until]. An unrecognized or empty filter returns ok=false.
func parseWhenWindow(when string, now time.Time) (since time.Time, until time.Time, ok bool) {
	cleaned := strings.ToLower(strings.TrimSpace(when))
	if cleaned == "" || cleaned == "all" || cleaned == "any" {
		return time.Time{}, time.Time{}, false
	}
	base := now.UTC()
	startOfToday := time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, time.UTC)

	switch cleaned {
	case "today":
		return startOfToday, base, true
	case "yesterday":
		return startOfToday.AddDate(0, 0, -1), startOfToday.Add(-time.Second), true
	case "this week", "week", "last 7 days", "past week":
		return startOfToday.AddDate(0, 0, -7), base, true
	case "last week":
		return startOfToday.AddDate(0, 0, -14), startOfToday.AddDate(0, 0, -7), true
	case "this month", "month", "last 30 days", "past month":
		return startOfToday.AddDate(0, 0, -30), base, true
	case "last month":
		firstThisMonth := time.Date(base.Year(), base.Month(), 1, 0, 0, 0, 0, time.UTC)
		return firstThisMonth.AddDate(0, -1, 0), firstThisMonth.Add(-time.Second), true
	}

	if days, isDays := parseRelativeDays(cleaned); isDays {
		return startOfToday.AddDate(0, 0, -days), base, true
	}
	if day, err := time.Parse("2006-01-02", cleaned); err == nil {
		start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
		return start, start.Add(24*time.Hour - time.Second), true
	}
	if month, err := time.Parse("2006-01", cleaned); err == nil {
		start := time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, time.UTC)
		return start, start.AddDate(0, 1, 0).Add(-time.Second), true
	}
	return time.Time{}, time.Time{}, false
}

// parseRelativeDays reads short relative durations such as "7d", "30d", or "3 days".
func parseRelativeDays(text string) (int, bool) {
	trimmed := strings.TrimPrefix(text, "last ")
	trimmed = strings.TrimPrefix(trimmed, "past ")
	for _, suffix := range []string{" days", " day", "d"} {
		if raw, found := strings.CutSuffix(trimmed, suffix); found {
			days, err := strconv.Atoi(strings.TrimSpace(raw))
			if err == nil && days >= 1 && days <= 3650 {
				return days, true
			}
		}
	}
	return 0, false
}
