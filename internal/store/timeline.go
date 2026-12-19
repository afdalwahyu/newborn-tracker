package store

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/checkup"
	"github.com/afdalwahyu/newborn-tracker/internal/immunization"
	"github.com/afdalwahyu/newborn-tracker/internal/timeline"
)

// GetDueTimeline merges the immunisation, checkup and milestone schedules for
// one child at asOf into a single date-ordered list. The same pack argument is
// passed to all three domain status methods ("" = active pack, "all" merges
// every seeded source, or a pack id), so the timeline respects pack selection
// and each domain's data-driven windows.
//
// Mapping rules:
//   - immunisation: every dose except given/optional; not_yet_due is shown as
//     upcoming and missed as overdue so the timeline has one status vocabulary;
//   - checkup: window_open/due/upcoming plus not_recorded rows. The recent
//     cutoff for not_recorded (WindowEnd within 14 days before AsOf) is applied
//     by timeline.Compute, which receives the row's WindowEnd. Weigh rows and
//     done rows are excluded (includeWeigh=false and an explicit status check);
//   - milestone: items with status not_observed/upcoming are folded into one
//     row per (source_set, age_months) band, with pending_items equal to the
//     number of non-observed items in the band. The band row's source comes
//     from ref_milestone JOIN ref_source for its source_set.
func (s *Store) GetDueTimeline(ctx context.Context, asOf time.Time, pack string, limit int) (timeline.Result, error) {
	if asOf.IsZero() {
		asOf = s.now()
	}

	imm, err := s.GetImmunizationStatus(ctx, "", pack, asOf)
	if err != nil {
		return timeline.Result{}, err
	}
	chk, err := s.GetCheckupStatus(ctx, asOf, "", pack, false)
	if err != nil {
		return timeline.Result{}, err
	}
	ms, err := s.GetMilestoneStatus(ctx, asOf, "", pack, true)
	if err != nil {
		return timeline.Result{}, err
	}
	milestoneSources, err := s.loadMilestoneSourceMap(ctx)
	if err != nil {
		return timeline.Result{}, err
	}

	items := make([]timeline.Item, 0, len(imm.Doses)+len(chk.Checkups)+len(ms.Items))

	immSource := timeline.SourceInfo{
		ID: imm.Schedule.Source.ID, Title: imm.Schedule.Source.Title, URL: imm.Schedule.Source.URL,
	}
	for _, d := range imm.Doses {
		if d.Status == immunization.StatusGiven || d.Status == immunization.StatusOptional || d.Optional {
			continue
		}
		title := fmt.Sprintf("%s dosis %d", d.VaccineCode, d.DoseNo)
		titleEn := fmt.Sprintf("%s dose %d", d.VaccineCode, d.DoseNo)
		items = append(items, timeline.Item{
			Domain:    timeline.DomainImmunization,
			Code:      fmt.Sprintf("imm:%s:%d", d.VaccineCode, d.DoseNo),
			Title:     title,
			TitleEn:   &titleEn,
			DueDate:   d.DueDate,
			Status:    timelineImmunizationStatus(d.Status),
			Source:    immSource,
			SourceRef: d.SourceRef,
			AgeLabel:  d.AgeLabel,
		})
	}

	for _, c := range chk.Checkups {
		if c.Kind == "weigh" {
			continue
		}
		switch c.Status {
		case checkup.StatusWindowOpen, checkup.StatusDue, checkup.StatusUpcoming, checkup.StatusNotRecorded:
		default:
			continue
		}
		items = append(items, timeline.Item{
			Domain:    timeline.DomainCheckup,
			Code:      c.Code,
			Title:     c.Title,
			TitleEn:   c.TitleEn,
			DueDate:   c.DueDate,
			WindowEnd: c.WindowEnd,
			Status:    c.Status,
			Source: timeline.SourceInfo{
				ID: c.Source.ID, Title: c.Source.Title, URL: c.Source.URL,
			},
			SourceRef: c.SourceRef,
		})
	}

	type bandKey struct {
		sourceSet string
		ageMonths int
	}
	type band struct {
		key            bandKey
		dueDate        string
		sourceRef      string
		firstCode      string
		pending        int
		anyNotObserved bool
	}
	bands := map[bandKey]*band{}
	for _, it := range ms.Items {
		if it.Status != "not_observed" && it.Status != "upcoming" {
			continue
		}
		key := bandKey{sourceSet: it.SourceSet, ageMonths: it.AgeMonths}
		b := bands[key]
		if b == nil {
			b = &band{key: key, dueDate: it.BandDueDate, sourceRef: it.SourceRef, firstCode: it.Code}
			bands[key] = b
		}
		if b.dueDate == "" {
			b.dueDate = it.BandDueDate
		}
		if it.Code < b.firstCode || b.firstCode == "" {
			b.firstCode = it.Code
			b.sourceRef = it.SourceRef
		}
		b.pending++
		if it.Status == "not_observed" {
			b.anyNotObserved = true
		}
	}
	bandKeys := make([]bandKey, 0, len(bands))
	for k := range bands {
		bandKeys = append(bandKeys, k)
	}
	sort.Slice(bandKeys, func(i, j int) bool {
		if bandKeys[i].sourceSet != bandKeys[j].sourceSet {
			return bandKeys[i].sourceSet < bandKeys[j].sourceSet
		}
		return bandKeys[i].ageMonths < bandKeys[j].ageMonths
	})
	for _, k := range bandKeys {
		b := bands[k]
		status := timeline.StatusUpcoming
		if b.anyNotObserved {
			status = timeline.StatusDue
		}
		label := strings.ToUpper(k.sourceSet)
		title := fmt.Sprintf("Pemantauan milestone %s usia %d bulan", label, k.ageMonths)
		titleEn := fmt.Sprintf("Milestone checklist %s at %d months", label, k.ageMonths)
		items = append(items, timeline.Item{
			Domain:       timeline.DomainMilestone,
			Code:         fmt.Sprintf("%s:%02dm", k.sourceSet, k.ageMonths),
			Title:        title,
			TitleEn:      &titleEn,
			DueDate:      b.dueDate,
			Status:       status,
			Source:       milestoneSources[k.sourceSet],
			SourceRef:    b.sourceRef,
			PendingItems: b.pending,
		})
	}

	return timeline.Compute(timeline.Input{
		AsOf:  s.localDate(asOf),
		Items: items,
		Limit: limit,
	}), nil
}

// timelineImmunizationStatus maps the immunisation status enum onto the shared
// timeline vocabulary; given/optional rows are filtered before this is called.
func timelineImmunizationStatus(status string) string {
	switch status {
	case immunization.StatusNotYetDue:
		return timeline.StatusUpcoming
	case immunization.StatusMissed:
		return timeline.StatusOverdue
	default:
		return status
	}
}

// loadMilestoneSourceMap builds source_set -> ref_source provenance for the
// milestone bands. One source_set maps to one ref_source in the seeded data.
func (s *Store) loadMilestoneSourceMap(ctx context.Context) (map[string]timeline.SourceInfo, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT DISTINCT r.source_set, s.id, s.title, COALESCE(s.url, '')
		 FROM ref_milestone r JOIN ref_source s ON s.id = r.ref_source_id
		 ORDER BY r.source_set`)
	if err != nil {
		return nil, fmt.Errorf("query milestone source map: %w", err)
	}
	defer rows.Close()
	out := map[string]timeline.SourceInfo{}
	for rows.Next() {
		var sourceSet string
		var src timeline.SourceInfo
		if err := rows.Scan(&sourceSet, &src.ID, &src.Title, &src.URL); err != nil {
			return nil, fmt.Errorf("scan milestone source map: %w", err)
		}
		out[sourceSet] = src
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate milestone source map: %w", err)
	}
	return out, nil
}
