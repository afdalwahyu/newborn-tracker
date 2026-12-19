// Package present holds pure presentation and input-formatting helpers shared
// by the CLI and MCP adapters. Nothing here touches the database or reads the
// wall clock on its own: callers pass the household location and the current
// instant explicitly, so every helper is deterministic and unit-testable.
package present

import (
	"fmt"
	"strings"
	"time"
)

// ParseError is a field-scoped input parsing error. The adapters map it onto
// their own surface error shape (MCP invalid_argument with optional hint, or a
// CLI error string).
type ParseError struct {
	Field   string
	Message string
	Hint    string
}

func (e *ParseError) Error() string { return e.Message }

// ParseOccurredAt accepts RFC3339 with an offset, or local wall-clock forms in
// the household timezone. An empty value means "now".
func ParseOccurredAt(raw string, loc *time.Location, now time.Time) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return now, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return t, nil
		}
	}
	for _, layout := range []string{"15:04:05", "15:04"} {
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return time.Date(now.In(loc).Year(), now.In(loc).Month(), now.In(loc).Day(),
				t.Hour(), t.Minute(), t.Second(), 0, loc), nil
		}
	}
	return time.Time{}, &ParseError{
		Field:   "occurred_at",
		Message: fmt.Sprintf("could not parse occurred_at %q", raw),
		Hint:    "use RFC3339 with offset (2026-11-22T03:10:00+07:00) or a local time like 2026-11-22T03:10, 2026-11-22 03:10, or 03:10 for today",
	}
}

// ParseAchievedDate parses a milestone achieved date. A full local date-time is
// truncated to its local calendar date (midnight in loc).
func ParseAchievedDate(raw string, loc *time.Location) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if t, err := time.ParseInLocation("2006-01-02", raw, loc); err == nil {
		return t, nil
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc), nil
		}
	}
	return time.Time{}, &ParseError{
		Field:   "achieved_at",
		Message: fmt.Sprintf("could not parse achieved_at %q", raw),
		Hint:    "use a local date YYYY-MM-DD (e.g. 2026-12-10)",
	}
}

// ParseAsOf evaluates a status tool at a local date or local date-time. An
// empty value means now. It is the single parser used by both the CLI flags and
// the MCP as_of arguments.
func ParseAsOf(raw string, loc *time.Location, now time.Time) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return now, nil
	}
	if t, err := time.ParseInLocation("2006-01-02", raw, loc); err == nil {
		return t, nil
	}
	parsed, err := ParseOccurredAt(raw, loc, now)
	if err != nil {
		if pe, ok := err.(*ParseError); ok {
			cp := *pe
			cp.Field = "as_of"
			return time.Time{}, &cp
		}
		return time.Time{}, err
	}
	return parsed, nil
}
