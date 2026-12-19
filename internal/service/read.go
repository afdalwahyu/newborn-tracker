package service

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/domain"
	"github.com/afdalwahyu/newborn-tracker/internal/store"
)

// GetDailySummary aggregates one local calendar day.
func (s *Service) GetDailySummary(ctx context.Context, date string) (store.Summary, error) {
	return s.st.DailySummary(ctx, date)
}

// QueryEventsRequest is the adapter-neutral form of query_events arguments.
type QueryEventsRequest struct {
	FromDate    string
	ToDate      string
	Kind        string
	Limit       *int
	Offset      *int
	IncludeVoid bool
	Now         time.Time
}

// QueryEventsResult is the query_events payload. Fields are declared in the
// same order encoding/json uses for the historical map[string]any payload, so
// MCP responses stay byte-identical.
type QueryEventsResult struct {
	Events        []store.Event `json:"events"`
	FromDate      string        `json:"from_date"`
	HasMore       bool          `json:"has_more"`
	Kind          string        `json:"kind"`
	Limit         int           `json:"limit"`
	Offset        int           `json:"offset"`
	Returned      int           `json:"returned"`
	Timezone      string        `json:"timezone"`
	ToDate        string        `json:"to_date"`
	TotalMatching int           `json:"total_matching"`
}

// QueryEvents validates the date window and returns one page of events.
func (s *Service) QueryEvents(ctx context.Context, req QueryEventsRequest) (QueryEventsResult, error) {
	loc := s.st.Location()
	now := req.Now
	if now.IsZero() {
		now = time.Now()
	}

	toDate := req.ToDate
	if toDate == "" {
		toDate = now.In(loc).Format("2006-01-02")
	}
	fromDate := req.FromDate
	if fromDate == "" {
		base, err := time.ParseInLocation("2006-01-02", toDate, loc)
		if err != nil {
			return QueryEventsResult{}, &domain.ValidationError{Field: "to_date", Code: "invalid_value", Message: "to_date must be YYYY-MM-DD"}
		}
		fromDate = base.AddDate(0, 0, -6).Format("2006-01-02")
	}

	from, err := time.ParseInLocation("2006-01-02", fromDate, loc)
	if err != nil {
		return QueryEventsResult{}, &domain.ValidationError{Field: "from_date", Code: "invalid_value", Message: "from_date must be YYYY-MM-DD"}
	}
	to, err := time.ParseInLocation("2006-01-02", toDate, loc)
	if err != nil {
		return QueryEventsResult{}, &domain.ValidationError{Field: "to_date", Code: "invalid_value", Message: "to_date must be YYYY-MM-DD"}
	}
	if to.Before(from) {
		return QueryEventsResult{}, &domain.ValidationError{Field: "to_date", Code: "invalid_value", Message: "to_date must not be before from_date"}
	}
	if to.Sub(from) > 400*24*time.Hour {
		return QueryEventsResult{}, &domain.ValidationError{Field: "from_date", Code: "invalid_value", Message: "range must be 400 days or less"}
	}

	kind := req.Kind
	if kind == "all" {
		kind = ""
	}
	if kind != "" && !domain.Kind(kind).Valid() {
		return QueryEventsResult{}, &domain.ValidationError{
			Field: "kind", Code: "invalid_value",
			Message: "kind must be feeding, diaper, measurement, immunization, milestone, checkup or all",
		}
	}

	limit := 50
	if req.Limit != nil {
		limit = *req.Limit
	}
	offset := 0
	if req.Offset != nil {
		offset = *req.Offset
	}

	events, total, err := s.st.QueryEvents(ctx, store.QueryFilter{
		From:        from.UTC(),
		To:          to.AddDate(0, 0, 1).UTC(),
		Kind:        kind,
		Limit:       limit,
		Offset:      offset,
		IncludeVoid: req.IncludeVoid,
	})
	if err != nil {
		return QueryEventsResult{}, err
	}
	if events == nil {
		events = []store.Event{}
	}
	return QueryEventsResult{
		Events:        events,
		FromDate:      fromDate,
		HasMore:       offset+len(events) < total,
		Kind:          orAll(kind),
		Limit:         limit,
		Offset:        offset,
		Returned:      len(events),
		Timezone:      loc.String(),
		ToDate:        toDate,
		TotalMatching: total,
	}, nil
}

func orAll(kind string) string {
	if kind == "" {
		return "all"
	}
	return kind
}

// ExportRequest is the adapter-neutral form of the export command.
type ExportRequest struct {
	Format string // json or csv
	From   string // optional local start date, YYYY-MM-DD
	To     string // optional local end date, YYYY-MM-DD (default today)
	Now    time.Time
}

// ExportResult carries the rendered export bytes and the included event count.
type ExportResult struct {
	Data       []byte
	EventCount int
	From       string
	To         string
}

// Export renders the profile and every event (including revisions and voids)
// for the requested date range as JSON or CSV.
func (s *Service) Export(ctx context.Context, req ExportRequest) (ExportResult, error) {
	loc := s.st.Location()
	now := req.Now
	if now.IsZero() {
		now = time.Now().In(loc)
	}
	to := req.To
	if to == "" {
		to = now.In(loc).Format("2006-01-02")
	}
	toDay, err := time.ParseInLocation("2006-01-02", to, loc)
	if err != nil {
		return ExportResult{}, fmt.Errorf("--to must be YYYY-MM-DD: %w", err)
	}
	from := req.From
	if from == "" {
		from = "2000-01-01"
	}
	fromDay, err := time.ParseInLocation("2006-01-02", from, loc)
	if err != nil {
		return ExportResult{}, fmt.Errorf("--from must be YYYY-MM-DD: %w", err)
	}
	if toDay.Before(fromDay) {
		return ExportResult{}, fmt.Errorf("--to must not be before --from")
	}

	const pageSize = 200
	var events []store.Event
	for offset := 0; ; {
		page, total, err := s.st.QueryEvents(ctx, store.QueryFilter{
			From:  fromDay.UTC(),
			To:    toDay.AddDate(0, 0, 1).UTC(),
			Limit: pageSize, Offset: offset, IncludeVoid: true,
		})
		if err != nil {
			return ExportResult{}, err
		}
		events = append(events, page...)
		offset += len(page)
		if len(page) == 0 || offset >= total {
			break
		}
	}

	var buf []byte
	switch req.Format {
	case "json":
		baby, err := s.st.GetBaby(ctx)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return ExportResult{}, err
		}
		type exportDoc struct {
			ExportedAt time.Time     `json:"exported_at"`
			Timezone   string        `json:"timezone"`
			From       string        `json:"from"`
			To         string        `json:"to"`
			Profile    *store.Baby   `json:"profile"`
			EventCount int           `json:"event_count"`
			Events     []store.Event `json:"events"`
		}
		doc := exportDoc{
			ExportedAt: now, Timezone: loc.String(), From: from, To: to,
			EventCount: len(events), Events: events,
		}
		if !errors.Is(err, store.ErrNotFound) && baby.Name != "" {
			doc.Profile = &baby
		}
		buf, err = json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return ExportResult{}, err
		}
		buf = append(buf, '\n')
	case "csv":
		var sb strings.Builder
		cw := csv.NewWriter(&sb)
		header := []string{"event_id", "kind", "occurred_at", "recorded_at", "recorded_by", "status", "revision", "note",
			"feeding_mode", "breast_side", "breast_duration_min", "transfer_status", "amounts",
			"diaper_classification", "weight_g", "length_mm", "head_circumference_mm"}
		if err := cw.Write(header); err != nil {
			return ExportResult{}, err
		}
		for _, ev := range events {
			row := make([]string, len(header))
			row[0], row[1] = ev.EventID, ev.Kind
			row[2] = ev.OccurredAt.In(loc).Format(time.RFC3339)
			row[3] = ev.RecordedAt.In(loc).Format(time.RFC3339)
			row[4] = ev.RecordedBy.DisplayName
			row[5] = ev.Status
			row[6] = strconv.Itoa(ev.Revision)
			if ev.Note != nil {
				row[7] = *ev.Note
			}
			if ev.Feeding != nil {
				row[8] = ev.Feeding.Mode
				if ev.Feeding.BreastSide != nil {
					row[9] = *ev.Feeding.BreastSide
				}
				if ev.Feeding.DurationMin != nil {
					row[10] = strconv.Itoa(*ev.Feeding.DurationMin)
				}
				row[11] = ev.Feeding.TransferStatus
				var parts []string
				for _, a := range ev.Feeding.Amounts {
					if a.AmountML == nil {
						parts = append(parts, a.Kind+"=?")
					} else {
						parts = append(parts, fmt.Sprintf("%s=%.1fml", a.Kind, *a.AmountML))
					}
				}
				row[12] = strings.Join(parts, " | ")
			}
			if ev.Diaper != nil {
				row[13] = ev.Diaper.Classification
			}
			if ev.Measurement != nil {
				if ev.Measurement.WeightG != nil {
					row[14] = strconv.Itoa(*ev.Measurement.WeightG)
				}
				if ev.Measurement.LengthMM != nil {
					row[15] = strconv.Itoa(*ev.Measurement.LengthMM)
				}
				if ev.Measurement.HeadCircumferenceMM != nil {
					row[16] = strconv.Itoa(*ev.Measurement.HeadCircumferenceMM)
				}
			}
			if err := cw.Write(row); err != nil {
				return ExportResult{}, err
			}
		}
		cw.Flush()
		if err := cw.Error(); err != nil {
			return ExportResult{}, err
		}
		buf = []byte(sb.String())
	default:
		return ExportResult{}, fmt.Errorf("--format must be json or csv (got %q)", req.Format)
	}
	return ExportResult{Data: buf, EventCount: len(events), From: from, To: to}, nil
}

// GetBaby returns the single baby profile.
func (s *Service) GetBaby(ctx context.Context) (store.Baby, error) {
	return s.st.GetBaby(ctx)
}

// InitBabyProfile creates the profile once.
func (s *Service) InitBabyProfile(ctx context.Context, in domain.BabyInput, actor *store.Actor) (store.Baby, error) {
	return s.st.CreateBaby(ctx, in, actor)
}

// UpdateBabyProfile amends the profile, keeping its revision history.
func (s *Service) UpdateBabyProfile(ctx context.Context, in domain.BabyInput, actor *store.Actor) (store.Baby, error) {
	return s.st.UpdateBaby(ctx, in, actor)
}

// GetBabyProfile returns the MCP-facing profile payload, including the child's
// age at now and the authorized parents. A missing profile is not an error: the
// payload carries profile:null and an explanatory message.
func (s *Service) GetBabyProfile(ctx context.Context, now time.Time) (map[string]any, error) {
	baby, err := s.st.GetBaby(ctx)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return map[string]any{
				"profile": nil,
				"message": "No baby profile has been created yet. Events cannot be recorded until one exists.",
			}, nil
		}
		return nil, err
	}
	parents, err := s.st.ListParents(ctx)
	if err != nil {
		return nil, err
	}
	loc := s.st.Location()
	age := now.In(loc).Sub(baby.BirthAt.In(loc))

	out := map[string]any{
		"profile": baby,
		"age": map[string]any{
			"days":  int(age.Hours() / 24),
			"hours": int(age.Hours()),
		},
		"timezone": loc.String(),
	}
	people := make([]map[string]any, 0, len(parents))
	for _, p := range parents {
		people = append(people, map[string]any{
			"display_name": p.DisplayName,
			"role":         p.Role,
			"active":       p.Active,
		})
	}
	out["authorized_parents"] = people
	return out, nil
}

// LookupParent resolves one authorized parent by WhatsApp id.
func (s *Service) LookupParent(ctx context.Context, waID string) (store.Parent, error) {
	return s.st.LookupParent(ctx, waID)
}

// ListParents returns every authorized parent.
func (s *Service) ListParents(ctx context.Context) ([]store.Parent, error) {
	return s.st.ListParents(ctx)
}

// UpsertParents adds or updates authorized parents.
func (s *Service) UpsertParents(ctx context.Context, seeds []store.ParentSeed) (int, error) {
	return s.st.UpsertParents(ctx, seeds)
}

// SetParentActive activates or deactivates one parent.
func (s *Service) SetParentActive(ctx context.Context, waID string, active bool) error {
	return s.st.SetParentActive(ctx, waID, active)
}
