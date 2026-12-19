// Command newborn is the whole tracker service: one binary, several modes.
//
//	newborn serve       long-running container process: health endpoint + periodic backups
//	newborn mcp         MCP server over stdio (launched per session by an MCP host via docker exec)
//	newborn migrate     apply pending migrations and exit
//	newborn backup      write and verify one snapshot now (--list to show them)
//	newborn healthcheck liveness probe used by the container healthcheck
//	newborn parents     list / add / deactivate authorized parents
//	newborn profile     create or show the baby profile (bootstrap, no WhatsApp needed)
//	newborn version     print the version
package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/applicability"
	"github.com/afdalwahyu/newborn-tracker/internal/backup"
	"github.com/afdalwahyu/newborn-tracker/internal/checkup"
	"github.com/afdalwahyu/newborn-tracker/internal/config"
	"github.com/afdalwahyu/newborn-tracker/internal/domain"
	"github.com/afdalwahyu/newborn-tracker/internal/growth"
	"github.com/afdalwahyu/newborn-tracker/internal/httpapi"
	"github.com/afdalwahyu/newborn-tracker/internal/logging"
	"github.com/afdalwahyu/newborn-tracker/internal/mcpserver"
	"github.com/afdalwahyu/newborn-tracker/internal/store"
)

// Version is the service version, overridden at build time with -X.
var Version = "dev"

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = runServe(os.Args[2:])
	case "mcp":
		err = runMCP(os.Args[2:])
	case "migrate":
		err = runMigrate(os.Args[2:])
	case "backup":
		err = runBackup(os.Args[2:])
	case "export":
		err = runExport(os.Args[2:])
	case "healthcheck":
		err = runHealthcheck(os.Args[2:])
	case "verify":
		err = runVerify(os.Args[2:])
	case "parents":
		err = runParents(os.Args[2:])
	case "profile":
		err = runProfile(os.Args[2:])
	case "growth":
		err = runGrowth(os.Args[2:])
	case "immunization":
		err = runImmunization(os.Args[2:])
	case "milestones":
		err = runMilestones(os.Args[2:])
	case "checkups":
		err = runCheckups(os.Args[2:])
	case "due":
		err = runDue(os.Args[2:])
	case "guidance":
		err = runGuidance(os.Args[2:])
	case "version", "--version", "-v":
		fmt.Println(Version)
		return
	case "help", "--help", "-h":
		usage()
		return
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "newborn %s: %v\n", cmd, err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `newborn-tracker

usage: newborn <command>

commands:
  serve                     run the container service (health + backups)
  mcp                       serve MCP over stdio (invoked by an MCP host or gateway adapter)
  migrate                   apply pending database migrations
  backup [--list]           create one verified snapshot, or list snapshots
  export --format json|csv  export the baby profile and events (read-only)
  healthcheck               exit 0 when the database answers
  verify --path <file>      integrity-check a snapshot before restoring it
  parents list|add|deactivate   manage authorized parents
  profile show|init|update  manage the baby profile
  growth [--indicator weight|length|head|bmi]  WHO growth chart JSON for the dashboard
  immunization [--json] [--schedule id] [--pack id|all] [--as-of YYYY-MM-DD]  immunization schedule status (default: active pack; Kemenkes default, IDAI comparison)
  milestones [--json] [--as-of YYYY-MM-DD] [--pack id|all] [--source source_set|all]  developmental milestone checklist status (default: active pack, Indonesia = kpsp)
  checkups [--json] [--as-of YYYY-MM-DD] [--include-weigh] [--pack id|all] [--source source_set|all]  checkup schedule status (default: active pack, Indonesia = buku_kia_2024)
  due [--json] [--as-of YYYY-MM-DD] [--pack id|all] [--limit N]  one date-ordered due timeline across immunisation, checkups and milestones (default: active pack)
  guidance [--json] [--as-of YYYY-MM-DD] [--pack id|all] [--source ref_source_id|all]  age-matched guidance cards (default: active pack)
  version                   print version
`)
}

// ---------------------------------------------------------------------------
// shared helpers
// ---------------------------------------------------------------------------

func openStore(cfg *config.Config) (*store.Store, error) {
	st, err := store.Open(context.Background(), cfg.DBPath, store.Options{
		Location:                    cfg.Location,
		MaxBackfill:                 cfg.MaxBackfill,
		FutureTolerance:             cfg.FutureTolerance,
		PreMigrateSnapshotDir:       cfg.BackupDir,
		PreMigrateSnapshotRetention: cfg.BackupRetention,
		ReferencePack:               cfg.ReferencePack,
	})
	if err != nil {
		return nil, err
	}
	if len(cfg.Parents) > 0 {
		seeds := make([]store.ParentSeed, 0, len(cfg.Parents))
		for _, p := range cfg.Parents {
			seeds = append(seeds, store.ParentSeed{
				WaID: p.WaID, AltWaIDs: p.AltWaIDs, DisplayName: p.DisplayName, Role: p.Role,
			})
		}
		if _, err := st.UpsertParents(context.Background(), seeds); err != nil {
			st.Close()
			return nil, fmt.Errorf("seed authorized parents: %w", err)
		}
	}
	return st, nil
}

func mustConfig() (*config.Config, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

// ---------------------------------------------------------------------------
// serve
// ---------------------------------------------------------------------------

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	backupOnly := fs.Bool("backup-only", false, "write one snapshot and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := mustConfig()
	if err != nil {
		return err
	}
	log := logging.New(cfg.LogLevel)

	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	bk := backup.New(st.DB(), cfg.BackupDir, cfg.BackupRetention, nil)

	// Snapshot before anything else mutates the database this run (migrations have
	// already been applied by Open; this protects the state going forward and gives
	// fresh data after a restart).
	if f, err := bk.Run(ctx); err != nil {
		log.Error("startup backup failed", "error", err.Error())
	} else {
		log.Info("startup backup written", "file", f.Name, "bytes", f.Size)
	}
	if *backupOnly {
		return nil
	}

	// Periodic backups.
	go func() {
		ticker := time.NewTicker(cfg.BackupInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if f, err := bk.Run(ctx); err != nil {
					log.Error("scheduled backup failed", "error", err.Error())
				} else {
					log.Info("scheduled backup written", "file", f.Name, "bytes", f.Size)
				}
			}
		}
	}()

	ver, _ := st.SchemaVersion(ctx)
	log.Info("newborn-tracker serving", "version", Version, "schema_version", ver,
		"timezone", cfg.TZName, "http_addr", cfg.HTTPAddr, "db", cfg.DBPath,
		"backup_dir", cfg.BackupDir, "backup_hours", cfg.BackupInterval.Hours())

	srv := httpapi.Server(cfg.HTTPAddr, httpapi.Handler(st, Version))
	errCh := make(chan error, 1)
	go func() {
		if !httpapi.LoopbackOnly(cfg.HTTPAddr) {
			log.Warn("health endpoint is not bound to loopback; it exposes no data, but consider 127.0.0.1", "addr", cfg.HTTPAddr)
		}
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, context.Canceled) && err.Error() != "http: Server closed" {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	if err := st.Checkpoint(shutdownCtx); err != nil {
		log.Warn("wal checkpoint on shutdown failed", "error", err.Error())
	}
	return nil
}

// ---------------------------------------------------------------------------
// mcp
// ---------------------------------------------------------------------------

func runMCP(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("mcp takes no arguments")
	}
	cfg, err := mustConfig()
	if err != nil {
		return err
	}
	// Fail closed: without a secret nothing can be authenticated, so the server
	// refuses to start rather than accepting unverified identities.
	if err := cfg.ValidateForMCP(); err != nil {
		return err
	}
	log := logging.New(cfg.LogLevel)

	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()

	srv := mcpserver.New(mcpserver.Options{
		Config: cfg,
		Store:  st,
		Logf: func(format string, a ...any) {
			log.Info("mcp", "detail", fmt.Sprintf(format, a...))
		},
	})
	log.Info("mcp server starting", "version", Version, "timezone", cfg.TZName)
	if err := srv.Serve(); err != nil {
		return err
	}
	log.Info("mcp server stopped")
	return nil
}

// ---------------------------------------------------------------------------
// migrate / backup / healthcheck
// ---------------------------------------------------------------------------

func runMigrate(args []string) error {
	cfg, err := mustConfig()
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	v, err := st.SchemaVersion(context.Background())
	if err != nil {
		return err
	}
	fmt.Printf("schema at version %d\n", v)
	return nil
}

func runBackup(args []string) error {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	list := fs.Bool("list", false, "list existing snapshots")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := mustConfig()
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	mgr := backup.New(st.DB(), cfg.BackupDir, cfg.BackupRetention, nil)

	if *list {
		files, err := mgr.List()
		if err != nil {
			return err
		}
		if len(files) == 0 {
			fmt.Println("no snapshots")
			return nil
		}
		for _, f := range files {
			fmt.Printf("%s  %8d bytes  %s\n", f.Name, f.Size, f.ModTime.UTC().Format(time.RFC3339))
		}
		return nil
	}

	f, err := mgr.Run(context.Background())
	if err != nil {
		return err
	}
	fmt.Printf("snapshot written and verified: %s (%d bytes)\n", f.Path, f.Size)
	return nil
}

func runExport(args []string) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	format := fs.String("format", "json", "json or csv")
	fromDate := fs.String("from", "", "first local day to include, YYYY-MM-DD")
	toDate := fs.String("to", "", "last local day to include, YYYY-MM-DD (default today)")
	outPath := fs.String("out", "", "write to this file instead of stdout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	switch *format {
	case "json", "csv":
	default:
		return fmt.Errorf("--format must be json or csv (got %q)", *format)
	}
	cfg, err := mustConfig()
	if err != nil {
		return err
	}
	ctx := context.Background()
	// Read-only intent: open without seeding parents, so export never mutates
	// the allow-list even when NEWBORN_PARENTS is set in the environment.
	st, err := store.Open(ctx, cfg.DBPath, store.Options{
		Location:        cfg.Location,
		MaxBackfill:     cfg.MaxBackfill,
		FutureTolerance: cfg.FutureTolerance,
	})
	if err != nil {
		return err
	}
	defer st.Close()

	loc := cfg.Location
	now := time.Now().In(loc)
	to := *toDate
	if to == "" {
		to = now.Format("2006-01-02")
	}
	toDay, err := time.ParseInLocation("2006-01-02", to, loc)
	if err != nil {
		return fmt.Errorf("--to must be YYYY-MM-DD: %w", err)
	}
	from := *fromDate
	if from == "" {
		from = "2000-01-01"
	}
	fromDay, err := time.ParseInLocation("2006-01-02", from, loc)
	if err != nil {
		return fmt.Errorf("--from must be YYYY-MM-DD: %w", err)
	}
	if toDay.Before(fromDay) {
		return fmt.Errorf("--to must not be before --from")
	}

	const pageSize = 200
	var events []store.Event
	for offset := 0; ; {
		page, total, err := st.QueryEvents(ctx, store.QueryFilter{
			From:  fromDay.UTC(),
			To:    toDay.AddDate(0, 0, 1).UTC(),
			Limit: pageSize, Offset: offset, IncludeVoid: true,
		})
		if err != nil {
			return err
		}
		events = append(events, page...)
		offset += len(page)
		if len(page) == 0 || offset >= total {
			break
		}
	}

	var buf []byte
	if *format == "json" {
		baby, err := st.GetBaby(ctx)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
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
			return err
		}
		buf = append(buf, '\n')
	} else {
		var sb strings.Builder
		cw := csv.NewWriter(&sb)
		header := []string{"event_id", "kind", "occurred_at", "recorded_at", "recorded_by", "status", "revision", "note",
			"feeding_mode", "breast_side", "breast_duration_min", "transfer_status", "amounts",
			"diaper_classification", "weight_g", "length_mm", "head_circumference_mm"}
		if err := cw.Write(header); err != nil {
			return err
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
				return err
			}
		}
		cw.Flush()
		if err := cw.Error(); err != nil {
			return err
		}
		buf = []byte(sb.String())
	}

	if *outPath != "" {
		if err := os.WriteFile(*outPath, buf, 0o600); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "exported %d event(s) to %s\n", len(events), *outPath)
		return nil
	}
	_, err = os.Stdout.Write(buf)
	return err
}

func runHealthcheck(args []string) error {
	cfg, err := mustConfig()
	if err != nil {
		return err
	}
	st, err := store.Open(context.Background(), cfg.DBPath, store.Options{Location: cfg.Location})
	if err != nil {
		return err
	}
	defer st.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := st.SchemaVersion(ctx); err != nil {
		return err
	}
	return nil
}

// runVerify checks a snapshot file without touching the live database.
func runVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	path := fs.String("path", "", "path to a snapshot file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *path == "" {
		return fmt.Errorf("--path is required")
	}
	if err := backup.Verify(*path); err != nil {
		return fmt.Errorf("snapshot %s is NOT usable: %w", *path, err)
	}
	fi, err := os.Stat(*path)
	if err != nil {
		return err
	}
	fmt.Printf("snapshot OK: %s (%d bytes)\n", *path, fi.Size())
	return nil
}

// ---------------------------------------------------------------------------
// parents
// ---------------------------------------------------------------------------

func runParents(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: newborn parents list|add|deactivate")
	}
	cfg, err := mustConfig()
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()

	switch args[0] {
	case "list":
		people, err := st.ListParents(ctx)
		if err != nil {
			return err
		}
		out, _ := json.MarshalIndent(people, "", "  ")
		fmt.Println(string(out))
		return nil
	case "add":
		fs := flag.NewFlagSet("parents add", flag.ContinueOnError)
		waID := fs.String("wa-id", "", "WhatsApp JID, e.g. 628123456789@s.whatsapp.net")
		name := fs.String("name", "", "display name")
		role := fs.String("role", "parent", "mother|father|parent")
		altIDs := fs.String("alt-wa-ids", "", "comma-separated additional WhatsApp JIDs (e.g. the @lid form)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *waID == "" || *name == "" {
			return fmt.Errorf("--wa-id and --name are required")
		}
		var alts []string
		for _, a := range strings.Split(*altIDs, ",") {
			if a = strings.TrimSpace(a); a != "" {
				alts = append(alts, a)
			}
		}
		n, err := st.UpsertParents(ctx, []store.ParentSeed{
			{WaID: *waID, AltWaIDs: alts, DisplayName: *name, Role: *role},
		})
		if err != nil {
			return err
		}
		fmt.Printf("%d parent row(s) upserted\n", n)
		return nil
	case "deactivate":
		fs := flag.NewFlagSet("parents deactivate", flag.ContinueOnError)
		waID := fs.String("wa-id", "", "WhatsApp JID")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *waID == "" {
			return fmt.Errorf("--wa-id is required")
		}
		if err := st.SetParentActive(ctx, *waID, false); err != nil {
			return err
		}
		fmt.Println("deactivated")
		return nil
	default:
		return fmt.Errorf("unknown parents subcommand %q", args[0])
	}
}

// ---------------------------------------------------------------------------
// profile
// ---------------------------------------------------------------------------

func runProfile(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: newborn profile show|init|update")
	}
	cfg, err := mustConfig()
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()

	switch args[0] {
	case "show":
		baby, err := st.GetBaby(ctx)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				fmt.Println(`{"profile": null}`)
				return nil
			}
			return err
		}
		out, _ := json.MarshalIndent(baby, "", "  ")
		fmt.Println(string(out))
		return nil
	case "init", "update":
		fs := flag.NewFlagSet("profile "+args[0], flag.ContinueOnError)
		name := fs.String("name", "", "baby name")
		birthAt := fs.String("birth-at", "", "RFC3339 birth time, e.g. 2026-11-10T09:12:00+07:00")
		weight := fs.Int("birth-weight-g", 0, "birth weight in grams")
		length := fs.Int("birth-length-mm", 0, "birth length in mm")
		head := fs.Int("head-circumference-mm", 0, "head circumference in mm")
		ga := fs.String("gestational-age", "", "gestational age, e.g. 38w3d")
		delivery := fs.String("delivery-mode", "", "vaginal|cesarean|assisted|unknown")
		notes := fs.String("delivery-notes", "", "delivery notes")
		sex := fs.String("sex", "", "male|female|unknown (required for WHO growth z-scores)")
		bloodType := fs.String("blood-type", "", "blood type, free text")
		birthPlace := fs.String("birth-place", "", "where the child was born")
		birthHistory := fs.String("birth-history", "", "labour/complications/resuscitation notes")
		medicalHistory := fs.String("medical-history", "", "medical history notes")
		familyHistory := fs.String("family-history", "", "family history notes")
		extraNotes := fs.String("notes", "", "free notes")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		set := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { set[f.Name] = true })

		in := domain.BabyInput{}
		if *name != "" {
			in.Name = name
		}
		if *birthAt != "" {
			t, err := time.Parse(time.RFC3339, *birthAt)
			if err != nil {
				return fmt.Errorf("--birth-at must be RFC3339 with offset: %w", err)
			}
			in.BirthAt = &t
		}
		if *weight > 0 {
			in.BirthWeightG = weight
		}
		if *length > 0 {
			in.BirthLengthMM = length
		}
		if *head > 0 {
			in.HeadCircumferenceMM = head
		}
		if *ga != "" {
			days, err := store.ParseGestationalAge(*ga)
			if err != nil {
				return err
			}
			in.GestationalAgeDays = &days
		}
		if *delivery != "" {
			dm := domain.DeliveryMode(*delivery)
			in.DeliveryMode = &dm
		}
		if *notes != "" {
			in.DeliveryNotes = notes
		}
		if set["sex"] {
			s := domain.Sex(strings.ToLower(strings.TrimSpace(*sex)))
			in.Sex = &s
		}
		for _, f := range []struct {
			name string
			val  string
			dst  **string
		}{
			{"blood-type", *bloodType, &in.BloodType},
			{"birth-place", *birthPlace, &in.BirthPlace},
			{"birth-history", *birthHistory, &in.BirthHistory},
			{"medical-history", *medicalHistory, &in.MedicalHistory},
			{"family-history", *familyHistory, &in.FamilyHistory},
			{"notes", *extraNotes, &in.Notes},
		} {
			if set[f.name] {
				v := f.val
				*f.dst = &v
			}
		}

		var baby store.Baby
		if args[0] == "init" {
			baby, err = st.CreateBaby(ctx, in, nil)
		} else {
			baby, err = st.UpdateBaby(ctx, in, nil)
		}
		if err != nil {
			return err
		}
		out, _ := json.MarshalIndent(baby, "", "  ")
		fmt.Println(string(out))
		return nil
	default:
		return fmt.Errorf("unknown profile subcommand %q", args[0])
	}
}

// ---------------------------------------------------------------------------
// growth
// ---------------------------------------------------------------------------

func runGrowth(args []string) error {
	fs := flag.NewFlagSet("growth", flag.ContinueOnError)
	indicator := fs.String("indicator", "weight", "weight|length|head|bmi")
	fromDay := fs.Int("from-day", 0, "first age in days for the reference curves")
	toDay := fs.Int("to-day", 1856, "last age in days for the reference curves")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := mustConfig()
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	baby, err := st.GetBaby(ctx)
	if err != nil {
		return err
	}
	recs, err := st.ListMeasurements(ctx)
	if err != nil {
		return err
	}
	ms := make([]growth.MeasurementPoint, 0, len(recs))
	for _, r := range recs {
		ms = append(ms, growth.MeasurementPoint{
			EventID: r.EventID, OccurredAt: r.OccurredAt,
			WeightG: r.Measurement.WeightG, LengthMM: r.Measurement.LengthMM,
			HeadCircumferenceMM: r.Measurement.HeadCircumferenceMM,
		})
	}
	sex := ""
	if baby.Sex != nil {
		sex = *baby.Sex
	}
	res := growth.BuildChart(*indicator, sex, baby.BirthAt, baby.GestationalAgeDays, cfg.Location, ms, *fromDay, *toDay)
	out, _ := json.Marshal(res)
	fmt.Println(string(out))
	return nil
}

// applicableSuffixID renders the parent-facing Indonesian condition hint for
// CLI human output, e.g. " (berlaku bila: heksavalen tersedia)", or "" when
// the row has no applicable_if tags.
func applicableSuffixID(tokens []string) string {
	hint := applicability.Hint(tokens, "id")
	if hint == "" {
		return ""
	}
	return " (" + hint + ")"
}

// ---------------------------------------------------------------------------
// immunization
// ---------------------------------------------------------------------------

func runImmunization(args []string) error {
	fs := flag.NewFlagSet("immunization", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print the full status result as JSON (for the dashboard)")
	schedule := fs.String("schedule", "", "schedule id (default: active reference pack's schedule; kemenkes_2024_amended_2026 or idai_2027 for comparison)")
	pack := fs.String("pack", "", `reference pack id, or "all" for the default schedule (default: active pack)`)
	asOfRaw := fs.String("as-of", "", "local date YYYY-MM-DD to evaluate the schedule at (default today)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := mustConfig()
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()

	asOf := time.Now()
	if *asOfRaw != "" {
		t, err := time.ParseInLocation("2006-01-02", *asOfRaw, cfg.Location)
		if err != nil {
			return fmt.Errorf("--as-of must be YYYY-MM-DD: %w", err)
		}
		asOf = t
	}
	res, err := st.GetImmunizationStatus(ctx, *schedule, *pack, asOf)
	if err != nil {
		return err
	}
	if *asJSON {
		out, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(out))
		return nil
	}
	fmt.Printf("%s (%s)\n", res.Schedule.Label, res.Schedule.ID)
	fmt.Printf("per %s, tanggal lahir %s\n", res.AsOf, res.BirthDate)
	if res.NextDueDate != "" {
		names := make([]string, 0, len(res.NextDue))
		for _, d := range res.NextDue {
			names = append(names, fmt.Sprintf("%s dosis %d (%s)%s",
				d.VaccineCode, d.DoseNo, d.AgeLabel, applicableSuffixID(d.ApplicableIf)))
		}
		fmt.Printf("jatuh tempo berikutnya %s: %s\n", res.NextDueDate, strings.Join(names, ", "))
	}
	if len(res.Overdue) == 0 {
		fmt.Println("terlambat: tidak ada")
	} else {
		fmt.Println("terlambat / terlewat:")
		for _, d := range res.Overdue {
			line := fmt.Sprintf("  %s dosis %d — %s (jatuh tempo %s, rentang berakhir %s)",
				d.VaccineCode, d.DoseNo, d.Status, d.DueDate, d.WindowEnd)
			line += applicableSuffixID(d.ApplicableIf)
			if d.CatchUp != nil {
				line += fmt.Sprintf("; kejar dari %s", d.CatchUp.EarliestNextDate)
			}
			fmt.Println(line)
		}
	}
	if len(res.Optional) > 0 {
		fmt.Printf("dosis opsional: %d\n", len(res.Optional))
	}
	return nil
}

// ---------------------------------------------------------------------------
// milestones
// ---------------------------------------------------------------------------

func parseAsOf(raw string, loc *time.Location) (time.Time, error) {
	if strings.TrimSpace(raw) == "" {
		return time.Now(), nil
	}
	t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(raw), loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("--as-of must be YYYY-MM-DD: %w", err)
	}
	return t, nil
}

func runMilestones(args []string) error {
	fs := flag.NewFlagSet("milestones", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print the full status result as JSON (for the dashboard)")
	asOfRaw := fs.String("as-of", "", "local date YYYY-MM-DD to evaluate at (default today)")
	source := fs.String("source", "", "filter by source_set (e.g. cdc, cdc2022, kpsp) or all; overrides --pack")
	pack := fs.String("pack", "", `reference pack id, or "all" to merge every seeded source (default: active pack)`)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := mustConfig()
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	asOf, err := parseAsOf(*asOfRaw, cfg.Location)
	if err != nil {
		return err
	}
	res, err := st.GetMilestoneStatus(ctx, asOf, *source, *pack, true)
	if err != nil {
		return err
	}
	if *asJSON {
		out, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(out))
		return nil
	}
	fmt.Printf("Status perkembangan per %s — usia %d bulan", res.AsOf, res.Age.Months)
	if res.Age.CorrectedAge && res.Age.CorrectedAgeMonths != nil {
		fmt.Printf(" (usia koreksi %d bulan)", *res.Age.CorrectedAgeMonths)
	}
	fmt.Println()
	for _, s := range res.Sources {
		fmt.Printf("Sumber: %s — %s\n", s.ID, s.Title)
	}
	printBucket := func(status, label string) {
		if res.Counts[status] == 0 {
			return
		}
		fmt.Printf("%s (%d):\n", label, res.Counts[status])
		for _, it := range res.Items {
			if it.Status != status {
				continue
			}
			text := it.TextOrig
			if it.TextID != nil && *it.TextID != "" {
				text = *it.TextID
			}
			line := fmt.Sprintf("  [%s] %s", it.Code, text)
			if it.Observed != nil {
				line += " (" + it.Observed.OccurredAt[:10]
				if it.Observed.AchievedAt != nil && *it.Observed.AchievedAt != "" {
					line += ", tercapai " + *it.Observed.AchievedAt
				}
				line += ")"
			}
			fmt.Println(line)
		}
	}
	printBucket("observed", "Terlihat")
	printBucket("not_observed", capFirst(res.StatusTextID))
	printBucket("upcoming", "Akan datang")
	fmt.Println("Catatan:")
	for _, n := range res.NotesID {
		fmt.Println("  " + n)
	}
	return nil
}

// capFirst upper-cases the first character of s, leaving the rest unchanged.
func capFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// ---------------------------------------------------------------------------
// checkups
// ---------------------------------------------------------------------------

// formatLocalAt renders an RFC3339 timestamp in the household timezone as a
// readable local date-time, falling back to the raw value when parsing fails.
func formatLocalAt(raw string, loc *time.Location) string {
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return raw
	}
	return t.In(loc).Format("2006-01-02 15:04")
}

func runCheckups(args []string) error {
	fs := flag.NewFlagSet("checkups", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print the full status result as JSON (for the dashboard)")
	asOfRaw := fs.String("as-of", "", "local date YYYY-MM-DD to evaluate at (default today)")
	includeWeigh := fs.Bool("include-weigh", false, "include the 60 monthly weighing rows")
	source := fs.String("source", "", "filter by source_set (buku_kia_2024, bright_futures_2025) or all; overrides --pack")
	pack := fs.String("pack", "", `reference pack id, or "all" to merge every seeded source (default: active pack)`)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := mustConfig()
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	asOf, err := parseAsOf(*asOfRaw, cfg.Location)
	if err != nil {
		return err
	}
	res, err := st.GetCheckupStatus(ctx, asOf, *source, *pack, *includeWeigh)
	if err != nil {
		return err
	}
	if *asJSON {
		out, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(out))
		return nil
	}
	fmt.Printf("Kontrol per %s (lahir %s)\n", res.AsOf, res.BirthDate)
	if res.Next != nil {
		_, statusID := checkup.StatusText(res.Next.Status)
		fmt.Printf("Berikutnya: %s — %s [%s]%s", res.Next.Code, res.Next.Title, statusID, applicableSuffixID(res.Next.ApplicableIf))
		if res.Next.DueDate != "" {
			fmt.Printf(" (tanggal %s)", res.Next.DueDate)
		}
		if res.Next.WindowStartAt != "" {
			start := formatLocalAt(res.Next.WindowStartAt, cfg.Location)
			if res.Next.WindowEndAt != "" {
				fmt.Printf(" (rentang %s s.d. %s)", start, formatLocalAt(res.Next.WindowEndAt, cfg.Location))
			} else {
				fmt.Printf(" (mulai %s)", start)
			}
		}
		fmt.Println()
	}
	for _, c := range res.Checkups {
		_, statusID := checkup.StatusText(c.Status)
		line := fmt.Sprintf("  [%s] %s — %s", c.Code, c.Title, statusID)
		if c.WindowEnd != "" || c.WindowEndAt != "" {
			start, end := c.WindowStart, c.WindowEnd
			if c.WindowStartAt != "" {
				start = formatLocalAt(c.WindowStartAt, cfg.Location)
			}
			if c.WindowEndAt != "" {
				end = formatLocalAt(c.WindowEndAt, cfg.Location)
			}
			line += fmt.Sprintf(" (rentang %s s.d. %s)", start, end)
		}
		if c.WindowSource == "tracker_convention" {
			line += " (konvensi pelacak)"
		}
		line += applicableSuffixID(c.ApplicableIf)
		fmt.Println(line)
		if c.Recorded != nil {
			fmt.Printf("      tercatat %s", c.Recorded.OccurredAt[:10])
			if c.Recorded.Facility != nil {
				fmt.Printf(" di %s", *c.Recorded.Facility)
			}
			fmt.Println()
		}
		if len(c.Evidence) > 0 {
			fmt.Printf("      bukti komponen (tidak menyelesaikan kontrol): %d\n", len(c.Evidence))
		}
	}
	fmt.Println("Catatan:")
	for _, n := range res.NotesID {
		fmt.Println("  " + n)
	}
	return nil
}

// ---------------------------------------------------------------------------
// due
// ---------------------------------------------------------------------------

func dueDomainID(domain string) string {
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

func runDue(args []string) error {
	fs := flag.NewFlagSet("due", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print the full timeline result as JSON")
	asOfRaw := fs.String("as-of", "", "local date YYYY-MM-DD to evaluate the timeline at (default today)")
	pack := fs.String("pack", "", `reference pack id, or "all" to merge every seeded source (default: active pack)`)
	limit := fs.Int("limit", 0, "maximum entries to show (default 10)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := mustConfig()
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	asOf, err := parseAsOf(*asOfRaw, cfg.Location)
	if err != nil {
		return err
	}
	res, err := st.GetDueTimeline(ctx, asOf, *pack, *limit)
	if err != nil {
		return err
	}
	if *asJSON {
		out, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(out))
		return nil
	}
	fmt.Printf("Jadwal berikutnya per %s\n", res.AsOf)
	if res.Next != nil {
		fmt.Printf("Berikutnya: %s — %s [%s] (%s)\n", res.Next.Code, res.Next.Title, res.Next.StatusTextID, res.Next.DueDate)
	} else {
		fmt.Println("Berikutnya: belum ada jadwal")
	}
	for _, it := range res.Items {
		line := fmt.Sprintf("  %s [%s] %s — %s (%s)", it.DueDate, dueDomainID(it.Domain), it.Title, it.StatusTextID, it.Code)
		if it.PendingItems > 0 {
			line += fmt.Sprintf(" — %d item", it.PendingItems)
		}
		if it.Source.Title != "" {
			line += fmt.Sprintf(" — Sumber: %s", it.Source.Title)
		}
		fmt.Println(line)
	}
	fmt.Println("Catatan:")
	for _, n := range res.NotesID {
		fmt.Println("  " + n)
	}
	return nil
}

// ---------------------------------------------------------------------------
// guidance
// ---------------------------------------------------------------------------

func guidanceTopicID(topic string) string {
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

func runGuidance(args []string) error {
	fs := flag.NewFlagSet("guidance", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print the full guidance result as JSON (for the dashboard)")
	asOfRaw := fs.String("as-of", "", "local date YYYY-MM-DD to evaluate at (default today)")
	source := fs.String("source", "", "filter by ref_source id (e.g. S_WHO_IYCF) or all; overrides --pack")
	pack := fs.String("pack", "", `reference pack id, or "all" to merge every seeded source (default: active pack)`)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := mustConfig()
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	asOf, err := parseAsOf(*asOfRaw, cfg.Location)
	if err != nil {
		return err
	}
	res, err := st.GetGuidance(ctx, asOf, *source, *pack)
	if err != nil {
		return err
	}
	if *asJSON {
		out, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(out))
		return nil
	}
	fmt.Printf("Panduan per %s — usia %d bulan\n", res.AsOf, res.AgeMonths)
	for _, t := range res.Topics {
		fmt.Printf("%s:\n", guidanceTopicID(t.Topic))
		for _, c := range t.Cards {
			fmt.Printf("  - %s%s\n", c.TextID, applicableSuffixID(c.ApplicableIf))
			fmt.Printf("    Sumber: %s", c.Source.Title)
			if c.Source.URL != "" {
				fmt.Printf(" (%s)", c.Source.URL)
			}
			fmt.Println()
			conflict := c.ConflictNoteID
			if conflict == nil || *conflict == "" {
				conflict = c.ConflictNote
			}
			if conflict != nil && *conflict != "" {
				fmt.Printf("    Catatan perbedaan pedoman: %s\n", *conflict)
			}
		}
	}
	fmt.Println("Catatan:")
	fmt.Println("  Kartu panduan disaring menurut usia dari sumber yang dikutip; ini bukan diagnosis atau resep.")
	fmt.Println("  Kartu dengan catatan perbedaan pedoman memuat perbedaan panduan profesi dan program nasional.")
	return nil
}
