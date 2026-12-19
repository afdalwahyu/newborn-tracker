package store_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/domain"
	"github.com/afdalwahyu/newborn-tracker/internal/store"
)

// TestCorrectEventMilestoneAchievedAtUsesLocalDate pins the timezone fix: a UTC
// timestamp late on one day that falls on the next Jakarta day is stored as the
// local calendar date that validation approved.
func TestCorrectEventMilestoneAchievedAtUsesLocalDate(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-TZ1")

	ev, err := st.RecordMilestone(ctx, store.RecordOptions{Actor: a, Now: fixedNow},
		domain.MilestoneInput{MilestoneCode: "cdc:02m:01"})
	if err != nil {
		t.Fatalf("record milestone: %v", err)
	}

	// 2026-11-21 18:00 UTC is 2026-11-22 01:00 WIB.
	utc := time.Date(2026, 11, 21, 18, 0, 0, 0, time.UTC)
	corr, err := st.CorrectEvent(ctx, store.RecordOptions{Actor: a, Now: fixedNow}, ev.Event.EventID, store.Correction{
		Milestone: &domain.MilestoneInput{MilestoneCode: "cdc:02m:01", AchievedAt: &utc},
		Reason:    "tanggal lokal dikoreksi",
	})
	if err != nil {
		t.Fatalf("correct milestone achieved_at: %v", err)
	}
	if corr.Event.Milestone == nil || corr.Event.Milestone.AchievedAt == nil {
		t.Fatalf("corrected milestone has no achieved_at: %+v", corr.Event.Milestone)
	}
	if got := *corr.Event.Milestone.AchievedAt; got != "2026-11-22" {
		t.Fatalf("stored achieved_at = %q, want local date 2026-11-22", got)
	}
	var dbDate string
	if err := st.DB().QueryRow(`SELECT achieved_at FROM milestone WHERE event_id = ?`, ev.Event.EventID).Scan(&dbDate); err != nil {
		t.Fatalf("read milestone achieved_at: %v", err)
	}
	if dbDate != "2026-11-22" {
		t.Fatalf("db achieved_at = %q, want 2026-11-22", dbDate)
	}
}

// TestCorrectEventMilestoneAchievedAtOutOfRange rejects achieved_at before the
// local birth date and in the future on the correction path.
func TestCorrectEventMilestoneAchievedAtOutOfRange(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-BD1")
	ev, err := st.RecordMilestone(ctx, store.RecordOptions{Actor: a, Now: fixedNow},
		domain.MilestoneInput{MilestoneCode: "cdc:02m:01"})
	if err != nil {
		t.Fatalf("record milestone: %v", err)
	}

	for _, tc := range []struct {
		name string
		at   time.Time
	}{
		{name: "before birth date rejected", at: time.Date(2026, 11, 17, 12, 0, 0, 0, jakarta)},
		{name: "future date rejected", at: time.Date(2026, 12, 1, 12, 0, 0, 0, jakarta)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := tc.at
			msg := "MSG-BD-" + strings.ReplaceAll(tc.name, " ", "-")
			ca := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", msg)
			_, err := st.CorrectEvent(ctx, store.RecordOptions{Actor: ca, Now: fixedNow}, ev.Event.EventID, store.Correction{
				Milestone: &domain.MilestoneInput{MilestoneCode: "cdc:02m:01", AchievedAt: &at},
				Reason:    tc.name,
			})
			ve, ok := domain.AsValidationError(err)
			if !ok || ve.Field != "achieved_at" || ve.Code != "out_of_range" {
				t.Fatalf("error = %v, want achieved_at/out_of_range", err)
			}
		})
	}
}

// TestCorrectEventRejectsUnknownCheckupCode returns a checkup_code validation
// error rather than a foreign-key failure when the code is absent from refs.
func TestCorrectEventRejectsUnknownCheckupCode(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-CU1")
	at := time.Date(2026, 11, 21, 9, 0, 0, 0, jakarta)

	ev, err := st.RecordCheckup(ctx, store.RecordOptions{Actor: a, OccurredAt: at, OccurredAtExplicit: true, Now: fixedNow},
		domain.CheckupInput{CheckupCode: "kemenkes_kn1"})
	if err != nil {
		t.Fatalf("record checkup: %v", err)
	}
	ca := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-CU2")
	_, err = st.CorrectEvent(ctx, store.RecordOptions{Actor: ca, Now: fixedNow}, ev.Event.EventID, store.Correction{
		Checkup: &domain.CheckupInput{CheckupCode: "kemenkes_missing"},
		Reason:  "kode tidak dikenal",
	})
	if ve, ok := domain.AsValidationError(err); !ok || ve.Field != "checkup_code" || ve.Code != "not_found" {
		t.Fatalf("error = %v, want checkup_code/not_found", err)
	}
}

// TestCorrectEventPersistsNestedNote keeps a note supplied inside the nested
// milestone or checkup payload when Correction.Note is left nil.
func TestCorrectEventPersistsNestedNote(t *testing.T) {
	for _, tc := range []struct {
		name        string
		record      func(t *testing.T, st *store.Store, a store.Actor) string
		correct     func(note string) store.Correction
		detailTable string
	}{
		{
			name: "milestone nested note persisted",
			record: func(t *testing.T, st *store.Store, a store.Actor) string {
				res, err := st.RecordMilestone(context.Background(), store.RecordOptions{Actor: a, Now: fixedNow},
					domain.MilestoneInput{MilestoneCode: "cdc:02m:01"})
				if err != nil {
					t.Fatalf("record milestone: %v", err)
				}
				return res.Event.EventID
			},
			correct: func(note string) store.Correction {
				return store.Correction{
					Milestone: &domain.MilestoneInput{MilestoneCode: "cdc:02m:01", Note: note},
					Reason:    "catatan milestone ditambahkan",
				}
			},
			detailTable: "milestone",
		},
		{
			name: "checkup nested note persisted",
			record: func(t *testing.T, st *store.Store, a store.Actor) string {
				at := time.Date(2026, 11, 21, 9, 0, 0, 0, jakarta)
				res, err := st.RecordCheckup(context.Background(),
					store.RecordOptions{Actor: a, OccurredAt: at, OccurredAtExplicit: true, Now: fixedNow},
					domain.CheckupInput{CheckupCode: "kemenkes_kn1"})
				if err != nil {
					t.Fatalf("record checkup: %v", err)
				}
				return res.Event.EventID
			},
			correct: func(note string) store.Correction {
				return store.Correction{
					Checkup: &domain.CheckupInput{CheckupCode: "kemenkes_kn1", Note: note},
					Reason:  "catatan checkup ditambahkan",
				}
			},
			detailTable: "checkup",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newStore(t)
			ctx := context.Background()
			a := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-NOTE1")
			eventID := tc.record(t, st, a)
			const note = "catatan dari payload bersarang"
			ca := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-NOTE2")
			corr, err := st.CorrectEvent(ctx, store.RecordOptions{Actor: ca, Now: fixedNow}, eventID, tc.correct(note))
			if err != nil {
				t.Fatalf("correct event: %v", err)
			}
			if corr.Event.Note == nil || *corr.Event.Note != note {
				t.Fatalf("event note = %v, want %q", corr.Event.Note, note)
			}
			var detailNote string
			q := `SELECT COALESCE(note, '') FROM ` + tc.detailTable + ` WHERE event_id = ?`
			if err := st.DB().QueryRow(q, eventID).Scan(&detailNote); err != nil {
				t.Fatalf("read %s detail note: %v", tc.detailTable, err)
			}
			if detailNote != note {
				t.Fatalf("%s detail note = %q, want %q", tc.detailTable, detailNote, note)
			}
		})
	}
}

// TestRecordMilestoneRejectsOccurredAtBeforeBirth applies the same lower bound
// as checkups: an occurrence time earlier than the birth time is invalid.
func TestRecordMilestoneRejectsOccurredAtBeforeBirth(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	a := actor(t, st, "628111@s.whatsapp.net", "120@g.us", "group", "MSG-OB1")
	beforeBirth := time.Date(2026, 11, 17, 12, 0, 0, 0, jakarta)

	_, err := st.RecordMilestone(ctx,
		store.RecordOptions{Actor: a, OccurredAt: beforeBirth, OccurredAtExplicit: true, Now: fixedNow},
		domain.MilestoneInput{MilestoneCode: "cdc:02m:01"})
	ve, ok := domain.AsValidationError(err)
	if !ok || ve.Field != "occurred_at" || ve.Code != "out_of_range" {
		t.Fatalf("error = %v, want occurred_at/out_of_range", err)
	}
	if ve != nil && !strings.Contains(ve.Message, "before the birth time") {
		t.Fatalf("message = %q, want birth-time wording", ve.Message)
	}
}

// TestGuidanceLoaderConflictNoteIDForCards9To13 ensures the store loads
// conflict_note_id for cards 9-13, NULL-safe for the other cards.
func TestGuidanceLoaderConflictNoteIDForCards9To13(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		asOf time.Time
		ids  []int
	}{
		{name: "6 months loads iron and vitamin D cards 9, 11 and 13", asOf: time.Date(2027, 5, 18, 12, 0, 0, 0, jakarta), ids: []int{9, 11, 13}},
		{name: "18 months loads iron and vitamin D cards 10, 12 and 13", asOf: time.Date(2028, 5, 18, 12, 0, 0, 0, jakarta), ids: []int{10, 12, 13}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := st.GetGuidance(ctx, tc.asOf, "", "")
			if err != nil {
				t.Fatalf("get guidance: %v", err)
			}
			cards := map[int]struct {
				conflictID *string
				hasNote    bool
			}{}
			for _, c := range res.Cards {
				cards[c.ID] = struct {
					conflictID *string
					hasNote    bool
				}{conflictID: c.ConflictNoteID, hasNote: c.ConflictNote != nil && *c.ConflictNote != ""}
			}
			for _, id := range tc.ids {
				got, ok := cards[id]
				if !ok {
					t.Fatalf("card %d missing at %s", id, tc.name)
				}
				if got.conflictID == nil || strings.TrimSpace(*got.conflictID) == "" {
					t.Fatalf("card %d ConflictNoteID = %v, want non-empty", id, got.conflictID)
				}
				if !got.hasNote {
					t.Fatalf("card %d ConflictNote missing", id)
				}
				var want string
				if err := st.DB().QueryRow(`SELECT conflict_note_id FROM ref_guidance WHERE id = ?`, id).Scan(&want); err != nil {
					t.Fatalf("read conflict_note_id for card %d: %v", id, err)
				}
				if *got.conflictID != want {
					t.Fatalf("card %d ConflictNoteID = %q, want %q", id, *got.conflictID, want)
				}
			}
			for id, got := range cards {
				if id >= 9 && id <= 13 {
					continue
				}
				if got.conflictID != nil {
					t.Fatalf("card %d ConflictNoteID = %q, want nil", id, *got.conflictID)
				}
			}
		})
	}
}

// TestMigration0009RewritesConflictNoteText checks that after a fresh full
// migration the Indonesian conflict notes on cards 9-12 use parent-facing
// wording with no research-report phrasing or internal paths.
func TestMigration0009RewritesConflictNoteText(t *testing.T) {
	st := newStore(t)
	db := st.DB()

	const (
		ironNote = `IDAI (2011) menganjurkan suplementasi besi rutin untuk bayi: 2 mg/kg/hari untuk bayi cukup bulan sejak usia 4 bulan sampai 2 tahun, atau 3 mg/kg/hari untuk bayi berat lahir rendah/prematur sejak usia 1 bulan sampai 2 tahun. Kemenkes belum menjalankan program suplementasi besi rutin untuk semua bayi; tablet tambah darah (TTD) di Buku KIA ditujukan untuk ibu dan remaja putri. IDAI (2017) menilai efektivitasnya masih perlu diteliti. Pemberian suplemen mengikuti anjuran tenaga kesehatan; program nasional tetap menjadi acuan utama.`
		vitDNote = `Panduan IDAI sendiri saling bertentangan: artikel IDAI 2016 menganjurkan vitamin D 400 IU/hari untuk usia 0–12 bulan dan 600 IU/hari di atas 12 bulan, sedangkan artikel IDAI 2017 menyatakan bukti belum cukup untuk menganjurkan suplementasi vitamin D rutin pada anak Indonesia. Keduanya bukan program Kemenkes, dan Buku KIA 2024 tidak mencantumkan vitamin D rutin. Pemberian suplemen mengikuti anjuran tenaga kesehatan.`
	)

	for _, tc := range []struct {
		ids  []int
		want string
	}{
		{ids: []int{9, 10}, want: ironNote},
		{ids: []int{11, 12}, want: vitDNote},
	} {
		for _, id := range tc.ids {
			var got string
			if err := db.QueryRow(`SELECT COALESCE(conflict_note_id, '') FROM ref_guidance WHERE id = ?`, id).Scan(&got); err != nil {
				t.Fatalf("read conflict_note_id for card %d: %v", id, err)
			}
			if got != tc.want {
				t.Errorf("card %d conflict_note_id = %q, want %q", id, got, tc.want)
			}
			if strings.Contains(got, "research/") || strings.Contains(got, "Laporkan") {
				t.Errorf("card %d conflict_note_id leaks internal phrasing: %q", id, got)
			}
		}
	}
}

// TestMigration0008AppliesPostPhase3DataCorrections checks that a fresh full
// migration carries the 0008 wording, window and conflict-note corrections.
func TestMigration0008AppliesPostPhase3DataCorrections(t *testing.T) {
	st := newStore(t)
	db := st.DB()

	for _, tc := range []struct {
		name  string
		query string
		want  int
	}{
		{
			"bf_3_5d window restored to 72-120 hours",
			`SELECT COUNT(*) FROM ref_checkup WHERE code = 'bf_3_5d' AND age_min_hours = 72 AND age_max_hours = 120`,
			1,
		},
		{
			"cdc:02m:10 uses lengan not tangan wording",
			`SELECT COUNT(*) FROM ref_milestone WHERE code = 'cdc:02m:10' AND text_id LIKE '%kedua lengan%' AND text_id NOT LIKE '%kedua tangan%'`,
			1,
		},
		{
			"cdc:24m:12 uses bukan memanjat wording",
			`SELECT COUNT(*) FROM ref_milestone WHERE code = 'cdc:24m:12' AND text_id LIKE '%bukan memanjat%'`,
			1,
		},
		{
			"cdc:15m:08 uses Beri saya mainannya.",
			`SELECT COUNT(*) FROM ref_milestone WHERE code = 'cdc:15m:08' AND text_id LIKE '%Beri saya mainannya.%'`,
			1,
		},
		{
			"cdc:06m:01 uses orang-orang terdekat wording",
			`SELECT COUNT(*) FROM ref_milestone WHERE code = 'cdc:06m:01' AND text_id LIKE '%orang-orang terdekat%'`,
			1,
		},
		{
			"guidance card 3 has exact WHO breastfeeding wording",
			`SELECT COUNT(*) FROM ref_guidance WHERE id = 3 AND text_id = 'Lanjutkan menyusui hingga usia 2 tahun atau lebih, sesuai anjuran WHO.'`,
			1,
		},
		{
			"guidance card 8 uses kacang polong paste wording",
			`SELECT COUNT(*) FROM ref_guidance WHERE id = 8 AND text_id LIKE '%gunakan pasta gigi sebesar kacang polong%'`,
			1,
		},
		{
			"guidance card 5 names selimut pemberat",
			`SELECT COUNT(*) FROM ref_guidance WHERE id = 5 AND text_id LIKE '%selimut pemberat%'`,
			1,
		},
		{
			"guidance card 9 names tenaga kesehatan",
			`SELECT COUNT(*) FROM ref_guidance WHERE id = 9 AND text_id LIKE '%tenaga kesehatan%'`,
			1,
		},
		{
			"no weigh row still says plot hasilnya di grafik KMS",
			`SELECT COUNT(*) FROM ref_checkup WHERE code LIKE 'kemenkes_weigh_%' AND COALESCE(what_id, '') LIKE '%plot hasilnya di grafik KMS%'`,
			0,
		},
		{
			"guidance cards 9-12 have conflict_note_id",
			`SELECT COUNT(*) FROM ref_guidance WHERE id BETWEEN 9 AND 12 AND TRIM(COALESCE(conflict_note_id, '')) <> ''`,
			4,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := countRows(t, db, tc.query); got != tc.want {
				t.Fatalf("%s = %d, want %d", tc.query, got, tc.want)
			}
		})
	}
}
