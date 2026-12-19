package present

import (
	"strings"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/applicability"
)

// ApplicableSuffixID renders the parent-facing Indonesian condition hint for
// CLI human output, e.g. " (berlaku bila: heksavalen tersedia)", or "" when
// the row has no applicable_if tags.
func ApplicableSuffixID(tokens []string) string {
	hint := applicability.Hint(tokens, "id")
	if hint == "" {
		return ""
	}
	return " (" + hint + ")"
}

// CapFirst upper-cases the first character of s, leaving the rest unchanged.
func CapFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// FormatLocalAt renders an RFC3339 timestamp in the household timezone as a
// readable local date-time, falling back to the raw value when parsing fails.
func FormatLocalAt(raw string, loc *time.Location) string {
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return raw
	}
	return t.In(loc).Format("2006-01-02 15:04")
}

// DueDomainID maps a due-timeline domain key to its Indonesian display label.
func DueDomainID(domain string) string {
	switch domain {
	case "checkup":
		return "Kontrol"
	case "immunization":
		return "Imunisasi"
	case "milestone":
		return "Milestone"
	default:
		return domain
	}
}

// GuidanceTopicID maps a guidance topic key to its Indonesian display label.
func GuidanceTopicID(topic string) string {
	switch topic {
	case "feeding":
		return "Pemberian makan"
	case "sleep":
		return "Tidur"
	case "oral":
		return "Kesehatan gigi"
	case "iron":
		return "Zat besi"
	case "vitamin_d":
		return "Vitamin D"
	default:
		return topic
	}
}
