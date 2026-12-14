package mcp

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Output limits. Every list a tool returns is paged, and every message text
// is cut, so one call never floods the client's context.
const (
	maxLimit        = 100  // the most items one call returns
	defaultMaxChars = 500  // per message text, unless max_chars says otherwise
	maxMaxChars     = 4000 // the most max_chars may ask for
	maxDataBytes    = 2000 // a message's data JSON larger than this is left out
	maxSharedGroups = 10   // shared groups listed per contact
)

// clampLimit is n within 1..maxLimit, def when n is not positive.
func clampLimit(n, def int) int {
	if n <= 0 {
		return def
	}
	return min(n, maxLimit)
}

// clampChars is the max_chars a call asked for, within bounds.
func clampChars(n int) int {
	if n <= 0 {
		return defaultMaxChars
	}
	return min(n, maxMaxChars)
}

// clip cuts s to at most max runes (never inside a UTF-8 sequence), ending
// a cut with "…", and reports whether it cut.
func clip(s string, max int) (string, bool) {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s, false
	}
	r := []rune(s)
	return string(r[:max]) + "…", true
}

// iso formats unix seconds as ISO 8601 in local time; 0 is "".
func iso(ts int64) string {
	if ts == 0 {
		return ""
	}
	return time.Unix(ts, 0).Local().Format(time.RFC3339)
}

// parseTime reads a time argument: unix seconds (or milliseconds) as a
// number or string, or ISO 8601: 2026-03-10T09:00:00+08:00, 2026-03-10
// 09:00 (local), 2026-03-10, 2026-03 or 2026. With upper, the value is an
// exclusive upper bound, so a date, month or year without a time means its
// end: until=2026-03-10 includes all of March 10th. nil or "" is 0 (open).
func parseTime(v any, upper bool) (int64, error) {
	switch x := v.(type) {
	case nil:
		return 0, nil
	case float64:
		return unixNumber(x)
	case int64:
		return unixNumber(float64(x))
	case int:
		return unixNumber(float64(x))
	case string:
		return parseTimeString(strings.TrimSpace(x), upper)
	}
	return 0, fmt.Errorf("time %v: give ISO 8601 (2026-03-10, 2026-03-10T09:00:00+08:00) or unix seconds", v)
}

func unixNumber(f float64) (int64, error) {
	if f < 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("time %v: not a unix time", f)
	}
	if f > 1e12 { // milliseconds
		f /= 1000
	}
	return int64(f), nil
}

func parseTimeString(s string, upper bool) (int64, error) {
	if s == "" {
		return 0, nil
	}
	if isDigits(s) && len(s) >= 9 {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, err
		}
		return unixNumber(f)
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04Z07:00", "2006-01-02 15:04:05Z07:00", "2006-01-02 15:04Z07:00"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Unix(), nil
		}
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t.Unix(), nil
		}
	}
	type span struct {
		layout       string
		years, month int
		days         int
	}
	for _, sp := range []span{{"2006-01-02", 0, 0, 1}, {"2006-01", 0, 1, 0}, {"2006", 1, 0, 0}} {
		if t, err := time.ParseInLocation(sp.layout, s, time.Local); err == nil {
			if upper {
				t = t.AddDate(sp.years, sp.month, sp.days)
			}
			return t.Unix(), nil
		}
	}
	return 0, fmt.Errorf("time %q: give ISO 8601 (2026-03-10, 2026-03-10T09:00:00+08:00) or unix seconds", s)
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// monthRange is the local calendar month "YYYY-MM" as [from, to).
func monthRange(month string) (int64, int64, error) {
	t, err := time.ParseInLocation("2006-01", strings.TrimSpace(month), time.Local)
	if err != nil {
		return 0, 0, fmt.Errorf("month %q: want YYYY-MM", month)
	}
	return t.Unix(), t.AddDate(0, 1, 0).Unix(), nil
}

// likePattern is a LIKE pattern (ESCAPE '\') matching s anywhere.
func likePattern(s string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s) + "%"
}

func marks(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

func ptr[T any](v T) *T { return &v }
