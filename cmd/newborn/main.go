// Command newborn is the whole tracker service: one binary, several modes.
//
//	newborn serve       long-running container process: health endpoint + periodic backups
//	newborn mcp         MCP server over stdio (launched per session by Hermes via docker exec)
//	newborn migrate     apply pending migrations and exit
//	newborn backup      write and verify one snapshot now (--list to show them)
//	newborn healthcheck liveness probe used by the container healthcheck
//	newborn parents     list / add / deactivate authorized parents
//	newborn profile     create or show the baby profile (bootstrap, no WhatsApp needed)
//	newborn version     print the version
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/afdal/newborn-tracker/internal/backup"
	"github.com/afdal/newborn-tracker/internal/config"
	"github.com/afdal/newborn-tracker/internal/domain"
	"github.com/afdal/newborn-tracker/internal/httpapi"
	"github.com/afdal/newborn-tracker/internal/logging"
	"github.com/afdal/newborn-tracker/internal/mcpserver"
	"github.com/afdal/newborn-tracker/internal/store"
)

// Version is the service version, overridden at build time with -X.
var Version = "1.0.0"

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
	case "healthcheck":
		err = runHealthcheck(os.Args[2:])
	case "verify":
		err = runVerify(os.Args[2:])
	case "parents":
		err = runParents(os.Args[2:])
	case "profile":
		err = runProfile(os.Args[2:])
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
  mcp                       serve MCP over stdio (invoked by the Hermes gateway)
  migrate                   apply pending database migrations
  backup [--list]           create one verified snapshot, or list snapshots
  healthcheck               exit 0 when the database answers
  verify --path <file>      integrity-check a snapshot before restoring it
  parents list|add|deactivate   manage authorized parents
  profile show|init|update  manage the baby profile
  version                   print version
`)
}

// ---------------------------------------------------------------------------
// shared helpers
// ---------------------------------------------------------------------------

func openStore(cfg *config.Config) (*store.Store, error) {
	st, err := store.Open(context.Background(), cfg.DBPath, store.Options{
		Location:        cfg.Location,
		MaxBackfill:     cfg.MaxBackfill,
		FutureTolerance: cfg.FutureTolerance,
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
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}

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
