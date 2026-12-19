// Package timeline merges immunisation, checkup and milestone due items into
// one date-ordered list for a single evaluation date. It is pure Go: no
// database, no clock, no network, and no imports of internal/store.
//
// Responsibilities split:
//   - the store mapper selects which rows belong in the timeline (it drops
//     given/optional immunisation doses and done checkups, and folds milestone
//     items into one row per age band);
//   - Compute sorts and truncates the supplied items, derives the next item
//     from the full sorted list, attaches bilingual status wording and notes,
//     and applies the recent-not_recorded cutoff for checkup rows (a
//     not_recorded row is kept only when WindowEnd is within RecentDays before
//     AsOf; the default is 14 days).
//
// Compute never calls time.Now and never looks at a database. Any Indonesian
// wording here is descriptive presentation, never medical advice.
package timeline

import (
	"sort"
	"strings"
	"time"
)

// Domain values. These are the stable JSON enum and also drive the deterministic
// tie-break order (checkup, immunization, milestone).
const (
	DomainCheckup      = "checkup"
	DomainImmunization = "immunization"
	DomainMilestone    = "milestone"
)

// Status values used by timeline entries.
const (
	StatusDue         = "due"
	StatusOverdue     = "overdue"
	StatusWindowOpen  = "window_open"
	StatusUpcoming    = "upcoming"
	StatusNotRecorded = "not_recorded"
)

// Defaults applied by Compute when the input leaves them unset.
const (
	DefaultLimit      = 10
	DefaultRecentDays = 14
)

const dateLayout = "2006-01-02"

// SourceInfo names the reference document behind an entry.
type SourceInfo struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url,omitempty"`
}

// Item is one candidate row supplied by the store mapper.
type Item struct {
	Domain  string  `json:"domain"`
	Code    string  `json:"code"`
	Title   string  `json:"title"`
	TitleEn *string `json:"title_en,omitempty"`
	// DueDate is YYYY-MM-DD. Items with an unparseable due date are ignored.
	DueDate string `json:"due_date"`
	// WindowEnd is the checkup window end (YYYY-MM-DD) used only for the
	// recent-not_recorded cutoff. It is not copied onto Entry.
	WindowEnd    string     `json:"window_end,omitempty"`
	Status       string     `json:"status"`
	Source       SourceInfo `json:"source"`
	SourceRef    string     `json:"source_ref"`
	AgeLabel     string     `json:"age_label,omitempty"`
	PendingItems int        `json:"pending_items,omitempty"`
}

// Input is everything Compute needs.
type Input struct {
	// AsOf is the evaluation date as YYYY-MM-DD.
	AsOf  string `json:"as_of"`
	Items []Item `json:"items"`
	// Limit caps Result.Items; <= 0 means DefaultLimit (10). Next is computed
	// from the full sorted list, not from the truncated slice.
	Limit int `json:"limit,omitempty"`
	// RecentDays is how many days before AsOf a closed checkup window with no
	// record still appears; <= 0 means DefaultRecentDays (14).
	RecentDays int `json:"recent_days,omitempty"`
}

// Entry is one output row. Status is the machine enum; StatusText and
// StatusTextID are descriptive parent-facing labels.
type Entry struct {
	DueDate      string     `json:"due_date"`
	Domain       string     `json:"domain"`
	Code         string     `json:"code"`
	Title        string     `json:"title"`
	TitleEn      *string    `json:"title_en,omitempty"`
	Status       string     `json:"status"`
	StatusText   string     `json:"status_text"`
	StatusTextID string     `json:"status_text_id"`
	Source       SourceInfo `json:"source"`
	SourceRef    string     `json:"source_ref"`
	AgeLabel     string     `json:"age_label,omitempty"`
	PendingItems int        `json:"pending_items,omitempty"`
}

// Result is the rendered timeline for one date.
type Result struct {
	AsOf    string   `json:"as_of"`
	Next    *Entry   `json:"next,omitempty"`
	Items   []Entry  `json:"items"`
	Notes   []string `json:"notes"`
	NotesID []string `json:"notes_id"`
}

const (
	noteMergeEN = "This timeline merges the immunisation, checkup and milestone schedules selected by the reference pack at one date; it is not advice and not a diagnosis."
	noteMergeID = "Linimasa ini menggabungkan jadwal imunisasi, kontrol, dan milestone yang dipilih oleh paket rujukan pada satu tanggal; ini bukan saran medis dan bukan diagnosis."

	noteOverlapEN = "Overlapping items from one visit remain separate rows with their own source labels; the timeline does not merge them into one visit."
	noteOverlapID = "Item yang berdekatan dari satu kunjungan tetap ditampilkan sebagai baris terpisah dengan label sumbernya masing-masing; linimasa tidak menggabungkannya menjadi satu kunjungan."

	noteRecentEN = "Recently closed checkup windows with no record (within the recent window, default 14 days before the evaluation date) are included and labelled not_recorded."
	noteRecentID = "Masa kontrol yang baru selesai tanpa catatan (dalam rentang terbaru, bawaan 14 hari sebelum tanggal evaluasi) tetap ditampilkan dengan label tidak ada catatan."
)

// StatusText returns the English and Indonesian descriptive label for a
// (domain, status) pair. The wording is plain and non-diagnostic; it never
// gives medical advice.
func StatusText(domain, status string) (en, id string) {
	switch status {
	case StatusDue:
		switch domain {
		case DomainCheckup:
			return "due now", "saatnya kontrol"
		case DomainImmunization:
			return "dose due", "dosis jatuh tempo"
		case DomainMilestone:
			return "band due", "band usia perlu dipantau"
		default:
			return "due", "jatuh tempo"
		}
	case StatusOverdue:
		if domain == DomainImmunization {
			return "dose past due", "dosis lewat jadwal"
		}
		return "past due", "lewat jadwal"
	case StatusWindowOpen:
		return "window open", "masa kontrol berlangsung"
	case StatusUpcoming:
		return "upcoming", "akan datang"
	case StatusNotRecorded:
		return "no record; record it if it happened", "tidak ada catatan; bila sudah dilakukan, catat"
	default:
		if strings.TrimSpace(status) == "" {
			return "", ""
		}
		return status, status
	}
}

func domainRank(domain string) int {
	switch domain {
	case DomainCheckup:
		return 0
	case DomainImmunization:
		return 1
	case DomainMilestone:
		return 2
	default:
		return 3
	}
}

// Compute filters, sorts and renders the supplied items for the requested
// date. It is deterministic: the sort order is due_date ascending, then domain
// (checkup, immunization, milestone), then code, then title/source as a final
// tie-break.
func Compute(in Input) Result {
	limit := in.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	recentDays := in.RecentDays
	if recentDays <= 0 {
		recentDays = DefaultRecentDays
	}

	asOfRaw := strings.TrimSpace(in.AsOf)
	asOf, asOfErr := parseDate(asOfRaw)
	asOfOK := asOfErr == nil
	var cutoff time.Time
	if asOfOK {
		cutoff = asOf.AddDate(0, 0, -recentDays)
	}

	type row struct {
		item Item
		due  time.Time
	}
	rows := make([]row, 0, len(in.Items))
	for _, it := range in.Items {
		due, err := parseDate(it.DueDate)
		if err != nil {
			continue
		}
		if it.Status == StatusNotRecorded {
			// A closed checkup window with no record is only useful while it is
			// recent; without a valid evaluation date or window end it cannot
			// be placed, so it is omitted.
			if !asOfOK {
				continue
			}
			we, err := parseDate(it.WindowEnd)
			if err != nil {
				continue
			}
			if we.Before(cutoff) || we.After(asOf) {
				continue
			}
		}
		rows = append(rows, row{item: it, due: due})
	}

	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if !a.due.Equal(b.due) {
			return a.due.Before(b.due)
		}
		if ra, rb := domainRank(a.item.Domain), domainRank(b.item.Domain); ra != rb {
			return ra < rb
		}
		if a.item.Code != b.item.Code {
			return a.item.Code < b.item.Code
		}
		if a.item.Title != b.item.Title {
			return a.item.Title < b.item.Title
		}
		if a.item.Source.ID != b.item.Source.ID {
			return a.item.Source.ID < b.item.Source.ID
		}
		return a.item.SourceRef < b.item.SourceRef
	})

	entries := make([]Entry, 0, len(rows))
	for _, r := range rows {
		it := r.item
		en, id := StatusText(it.Domain, it.Status)
		entries = append(entries, Entry{
			DueDate:      it.DueDate,
			Domain:       it.Domain,
			Code:         it.Code,
			Title:        it.Title,
			TitleEn:      it.TitleEn,
			Status:       it.Status,
			StatusText:   en,
			StatusTextID: id,
			Source:       it.Source,
			SourceRef:    it.SourceRef,
			AgeLabel:     it.AgeLabel,
			PendingItems: it.PendingItems,
		})
	}

	// Next comes from the complete sorted list: the first due/overdue/window_open
	// entry, else the first upcoming entry. It is not affected by Limit.
	var next *Entry
	for i := range entries {
		switch entries[i].Status {
		case StatusDue, StatusOverdue, StatusWindowOpen:
			e := entries[i]
			next = &e
		}
		if next != nil {
			break
		}
	}
	if next == nil {
		for i := range entries {
			if entries[i].Status == StatusUpcoming {
				e := entries[i]
				next = &e
				break
			}
		}
	}

	if len(entries) > limit {
		entries = entries[:limit]
	}

	return Result{
		AsOf:    asOfRaw,
		Next:    next,
		Items:   entries,
		Notes:   []string{noteMergeEN, noteOverlapEN, noteRecentEN},
		NotesID: []string{noteMergeID, noteOverlapID, noteRecentID},
	}
}

func parseDate(raw string) (time.Time, error) {
	return time.Parse(dateLayout, strings.TrimSpace(raw))
}
