package timeline

import (
	"reflect"
	"testing"
)

func strptr(s string) *string { return &s }

func item(domain, code, title, due, status string) Item {
	return Item{
		Domain:    domain,
		Code:      code,
		Title:     title,
		DueDate:   due,
		Status:    status,
		Source:    SourceInfo{ID: "S_" + domain, Title: "source " + domain},
		SourceRef: "ref " + code,
	}
}

func codes(entries []Entry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Domain + ":" + e.Code
	}
	return out
}

func TestOrderingAcrossDomainsAndTieBreak(t *testing.T) {
	in := Input{
		AsOf: "2026-12-19",
		Items: []Item{
			item(DomainMilestone, "kpsp:03m", "band", "2027-02-18", StatusUpcoming),
			item(DomainImmunization, "imm:pcv:2", "pcv dose 2", "2026-12-18", StatusDue),
			item(DomainCheckup, "kemenkes_kn2", "KN2", "2026-12-18", StatusWindowOpen),
			item(DomainImmunization, "imm:bcg:1", "bcg dose 1", "2026-12-18", StatusDue),
			item(DomainCheckup, "kemenkes_shk", "SHK", "2026-12-18", StatusWindowOpen),
			item(DomainImmunization, "imm:hepb:0", "hepb dose 0", "2026-11-19", StatusOverdue),
		},
	}
	res := Compute(in)
	want := []string{
		"immunization:imm:hepb:0",
		"checkup:kemenkes_kn2",
		"checkup:kemenkes_shk",
		"immunization:imm:bcg:1",
		"immunization:imm:pcv:2",
		"milestone:kpsp:03m",
	}
	if got := codes(res.Items); !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestNextPrefersDueOverUpcomingAndIgnoresLimit(t *testing.T) {
	in := Input{
		AsOf:  "2026-12-19",
		Limit: 1,
		Items: []Item{
			item(DomainImmunization, "imm:future", "future", "2026-12-10", StatusUpcoming),
			item(DomainCheckup, "upcoming", "upcoming checkup", "2026-12-01", StatusUpcoming),
			item(DomainCheckup, "late", "late checkup", "2026-12-05", StatusOverdue),
		},
	}
	res := Compute(in)
	if len(res.Items) != 1 {
		t.Fatalf("limit 1 returned %d items", len(res.Items))
	}
	if res.Next == nil || res.Next.Code != "late" {
		t.Fatalf("next = %#v, want the overdue checkup even though it is past the limit", res.Next)
	}
	if res.Items[0].Code != "upcoming" {
		t.Fatalf("first row = %s, want the earliest due_date", res.Items[0].Code)
	}

	// With no due/overdue/window_open row, Next is the first upcoming row.
	res = Compute(Input{
		AsOf:  "2026-12-19",
		Limit: 1,
		Items: []Item{
			item(DomainMilestone, "later", "later", "2027-02-01", StatusUpcoming),
			item(DomainImmunization, "sooner", "sooner", "2026-12-25", StatusUpcoming),
		},
	})
	if res.Next == nil || res.Next.Code != "sooner" {
		t.Fatalf("next fallback = %#v, want sooner", res.Next)
	}
}

func TestRecentNotRecordedCutoff(t *testing.T) {
	mk := func(code, windowEnd string) Item {
		it := item(DomainCheckup, code, code, "2026-11-18", StatusNotRecorded)
		it.WindowEnd = windowEnd
		return it
	}
	in := Input{
		AsOf: "2026-12-19",
		Items: []Item{
			mk("exact_14d", "2026-12-05"),
			mk("stale_15d", "2026-12-04"),
			mk("no_window_end", ""),
			mk("future_window_end", "2026-12-20"),
			mk("recent", "2026-12-18"),
		},
	}
	res := Compute(in)
	got := map[string]bool{}
	for _, e := range res.Items {
		got[e.Code] = true
	}
	for _, want := range []string{"exact_14d", "recent"} {
		if !got[want] {
			t.Errorf("missing %s in %v", want, got)
		}
	}
	for _, unwanted := range []string{"stale_15d", "no_window_end", "future_window_end"} {
		if got[unwanted] {
			t.Errorf("unexpected %s in %v", unwanted, got)
		}
	}

	// A custom RecentDays widens the cutoff.
	res = Compute(Input{
		AsOf:       "2026-12-19",
		RecentDays: 20,
		Items:      []Item{mk("stale_15d", "2026-12-04"), mk("stale_30d", "2026-11-19")},
	})
	if got := codes(res.Items); !reflect.DeepEqual(got, []string{"checkup:stale_15d"}) {
		t.Fatalf("RecentDays=20 kept %v, want only stale_15d", got)
	}
}

func TestEmptyInputAndDeterminism(t *testing.T) {
	res := Compute(Input{AsOf: "2026-12-19"})
	if res.Next != nil {
		t.Fatalf("empty input next = %#v, want nil", res.Next)
	}
	if res.Items == nil || len(res.Items) != 0 {
		t.Fatalf("empty input items = %#v, want non-nil empty slice", res.Items)
	}
	if len(res.Notes) != len(res.NotesID) || len(res.Notes) == 0 {
		t.Fatalf("notes/notes_id = %d/%d, want matching non-empty pairs", len(res.Notes), len(res.NotesID))
	}

	items := []Item{
		item(DomainCheckup, "b", "B", "2026-12-20", StatusUpcoming),
		item(DomainCheckup, "a", "A", "2026-12-20", StatusUpcoming),
		item(DomainImmunization, "z", "Z", "2026-12-19", StatusDue),
	}
	first := Compute(Input{AsOf: "2026-12-19", Items: items})
	reversed := []Item{items[2], items[1], items[0]}
	second := Compute(Input{AsOf: "2026-12-19", Items: reversed})
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("output depends on input order:\nfirst=%#v\nsecond=%#v", first, second)
	}
	if want := []string{"immunization:z", "checkup:a", "checkup:b"}; !reflect.DeepEqual(codes(first.Items), want) {
		t.Fatalf("order = %v, want %v", codes(first.Items), want)
	}
}

func TestStatusLabelsAndExtras(t *testing.T) {
	it := item(DomainMilestone, "kpsp:03m", "Milestone KPSP 3 bulan", "2027-02-18", StatusDue)
	it.TitleEn = strptr("KPSP milestones at 3 months")
	it.PendingItems = 10
	res := Compute(Input{AsOf: "2027-02-18", Items: []Item{it}})
	if len(res.Items) != 1 {
		t.Fatalf("items = %d", len(res.Items))
	}
	e := res.Items[0]
	if e.StatusText == "" || e.StatusTextID == "" {
		t.Fatalf("missing status labels: %#v", e)
	}
	if e.TitleEn == nil || *e.TitleEn != "KPSP milestones at 3 months" {
		t.Fatalf("title_en = %v", e.TitleEn)
	}
	if e.PendingItems != 10 {
		t.Fatalf("pending_items = %d, want 10", e.PendingItems)
	}
	// Unknown/empty status still yields a deterministic fallback rather than a panic.
	if en, id := StatusText(DomainCheckup, "custom"); en != "custom" || id != "custom" {
		t.Fatalf("fallback labels = %q/%q", en, id)
	}
}
