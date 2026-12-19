// Package store owns the SQLite database: schema migrations, transactions and
// every query. It never formats output for humans and never knows about MCP.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/backup"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Sentinels surfaced to the MCP layer so it can emit stable error codes.
var (
	ErrNotFound      = errors.New("not found")
	ErrUnknownSender = errors.New("sender is not an authorized parent")
	ErrInactive      = errors.New("parent is deactivated")
	ErrConflict      = errors.New("conflict")
)

// TimeLayout is the on-disk timestamp format: RFC3339 UTC with milliseconds.
// Fixed width => lexicographic order == chronological order.
const TimeLayout = "2006-01-02T15:04:05.000Z"

// Store is a handle on the tracker database. One connection is used on purpose:
// the workload is two parents tapping a phone, and a single connection removes
// SQLITE_BUSY retry loops between the HTTP-side and MCP-side processes.
type Store struct {
	db  *sql.DB
	loc *time.Location
	now func() time.Time

	maxBackfill     time.Duration
	futureTolerance time.Duration

	preMigrateDir       string
	preMigrateRetention int

	// referencePack is the configured active pack (NEWBORN_PACK). Empty falls
	// back to the pack seeded with ref_pack.is_default = 1.
	referencePack string
}

// Options tune behaviour that depends on policy rather than schema.
type Options struct {
	Location        *time.Location
	MaxBackfill     time.Duration
	FutureTolerance time.Duration
	Now             func() time.Time
	// PreMigrateSnapshotDir, when set, makes Migrate write a verified snapshot
	// of an existing database before applying pending migrations. If the
	// snapshot fails the migration does not run.
	PreMigrateSnapshotDir       string
	PreMigrateSnapshotRetention int
	// ReferencePack is the active reference pack when a status call omits its
	// pack argument. Empty uses the seeded default pack (is_default = 1).
	ReferencePack string
}

// Open opens (and migrates) the database at path.
func Open(ctx context.Context, path string, opt Options) (*Store, error) {
	if opt.Location == nil {
		opt.Location = time.FixedZone("UTC", 0)
	}
	if opt.MaxBackfill == 0 {
		opt.MaxBackfill = 30 * 24 * time.Hour
	}
	if opt.FutureTolerance == 0 {
		opt.FutureTolerance = 10 * time.Minute
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}

	dsn := fmt.Sprintf(
		"file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)",
		path,
	)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	s := &Store{
		db:                  db,
		loc:                 opt.Location,
		now:                 opt.Now,
		maxBackfill:         opt.MaxBackfill,
		futureTolerance:     opt.FutureTolerance,
		preMigrateDir:       opt.PreMigrateSnapshotDir,
		preMigrateRetention: opt.PreMigrateSnapshotRetention,
		referencePack:       strings.TrimSpace(opt.ReferencePack),
	}
	if err := s.Migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the connection.
func (s *Store) Close() error { return s.db.Close() }

// DB exposes the connection for the backup/health subcommands.
func (s *Store) DB() *sql.DB { return s.db }

// Location returns the configured household timezone.
func (s *Store) Location() *time.Location { return s.loc }

// ---------------------------------------------------------------------------
// Migrations
// ---------------------------------------------------------------------------

type migration struct {
	version int
	name    string
	sql     string
}

func loadMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return nil, err
	}
	var out []migration
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".sql") {
			continue
		}
		prefix, _, ok := strings.Cut(name, "_")
		if !ok {
			return nil, fmt.Errorf("migration %q must be named <version>_<name>.sql", name)
		}
		var version int
		if _, err := fmt.Sscanf(prefix, "%d", &version); err != nil || version <= 0 {
			return nil, fmt.Errorf("migration %q has an invalid version prefix", name)
		}
		body, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version: version, name: name, sql: string(body)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	for i := 1; i < len(out); i++ {
		if out[i].version == out[i-1].version {
			return nil, fmt.Errorf("duplicate migration version %d", out[i].version)
		}
	}
	return out, nil
}

// Migrate applies pending migrations. Each migration runs in its own
// transaction, so a failure leaves the database at the last good version.
//
// Foreign-key enforcement is turned OFF on the connection for the duration of
// pending migrations and re-enabled afterwards, after a `PRAGMA foreign_key_check`.
// This is required for SQLite table rebuilds: `PRAGMA defer_foreign_keys=ON` only
// defers constraint *checking*, so `DROP TABLE events` with FK enforcement on
// still fires ON DELETE CASCADE on feeding/feeding_amount/diaper and deletes
// them. The pragma is a no-op inside a transaction, hence it runs before
// BeginTx. The pool holds one connection, so the pragma sticks for the whole
// migration pass.
func (s *Store) Migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		name TEXT NOT NULL,
		applied_at TEXT NOT NULL
	)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	applied := map[int]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return fmt.Errorf("read schema_migrations: %w", err)
	}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return err
		}
		applied[v] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	all, err := loadMigrations()
	if err != nil {
		return err
	}
	var pending []migration
	for _, m := range all {
		if !applied[m.version] {
			pending = append(pending, m)
		}
	}
	if len(pending) == 0 {
		return nil
	}

	// Only a populated database needs a rollback point; a fresh file has
	// nothing to lose and a snapshot of it would just be an empty schema.
	if s.preMigrateDir != "" && len(applied) > 0 {
		if err := s.snapshotBeforeMigration(ctx); err != nil {
			return fmt.Errorf("pre-migration snapshot: %w", err)
		}
	}

	if _, err := s.db.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return fmt.Errorf("disable foreign keys for migration: %w", err)
	}
	reEnabled := false
	defer func() {
		if !reEnabled {
			// Always restore enforcement on the pooled connection, even when the
			// migration failed halfway.
			_, _ = s.db.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`)
		}
	}()

	for _, m := range pending {
		if err := s.applyMigration(ctx, m); err != nil {
			return fmt.Errorf("migration %s: %w", m.name, err)
		}
	}
	if err := s.foreignKeyCheck(ctx); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		return fmt.Errorf("re-enable foreign keys: %w", err)
	}
	reEnabled = true
	return nil
}

func (s *Store) snapshotBeforeMigration(ctx context.Context) error {
	mgr := backup.NewWithPrefix(s.db, s.preMigrateDir, s.preMigrateRetention, "premigrate-", s.now)
	_, err := mgr.Run(ctx)
	return err
}

func (s *Store) foreignKeyCheck(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return fmt.Errorf("foreign_key_check: %w", err)
	}
	defer rows.Close()
	var problems []string
	for rows.Next() {
		var table, parent string
		var rowid, fkid sql.NullInt64
		if err := rows.Scan(&table, &rowid, &parent, &fkid); err != nil {
			return fmt.Errorf("foreign_key_check scan: %w", err)
		}
		problems = append(problems, fmt.Sprintf("%s rowid=%d -> %s (fk %d)", table, rowid.Int64, parent, fkid.Int64))
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("foreign_key_check: %w", err)
	}
	if len(problems) > 0 {
		return fmt.Errorf("foreign_key_check failed after migration: %s", strings.Join(problems, "; "))
	}
	return nil
}

func (s *Store) applyMigration(ctx context.Context, m migration) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Executing the whole file: modernc's driver accepts multiple statements.
	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)`,
		m.version, m.name, formatTime(s.now())); err != nil {
		return err
	}
	return tx.Commit()
}

// SchemaVersion returns the highest applied migration.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&v)
	if err != nil {
		return 0, err
	}
	return int(v.Int64), nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func formatTime(t time.Time) string { return t.UTC().Format(TimeLayout) }

func parseTime(s string) (time.Time, error) { return time.Parse(TimeLayout, s) }

// newID returns a random 128-bit hex identifier (no external dependency).
func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failing is fatal-level; fall back to a timestamp id so the
		// caller still gets a unique-ish key rather than a panic.
		return fmt.Sprintf("t%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant
	return hex.EncodeToString(b[:])
}

func boolToInt(b *bool) any {
	if b == nil {
		return nil
	}
	if *b {
		return 1
	}
	return 0
}

func intToBool(v sql.NullInt64) *bool {
	if !v.Valid {
		return nil
	}
	b := v.Int64 != 0
	return &b
}

func floatPtr(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	return &f
}

func intPtr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	i := int(v.Int64)
	return &i
}

func strPtr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}

// nullStr maps an absent or blank string to SQL NULL. The schema convention is
// that NULL means "not recorded"; an empty string is not a recorded note.
func nullStr(p *string) any {
	if p == nil || strings.TrimSpace(*p) == "" {
		return nil
	}
	return strings.TrimSpace(*p)
}

// dayRange returns the half-open [start, end) UTC bounds of the calendar day
// `date` (YYYY-MM-DD) in loc, plus the local date string echoed back.
func dayRange(date string, loc *time.Location, now time.Time) (time.Time, time.Time, string, error) {
	if date == "" {
		date = now.In(loc).Format("2006-01-02")
	}
	day, err := time.ParseInLocation("2006-01-02", date, loc)
	if err != nil {
		return time.Time{}, time.Time{}, "", fmt.Errorf("invalid date %q: expected YYYY-MM-DD", date)
	}
	return day.UTC(), day.AddDate(0, 0, 1).UTC(), date, nil
}

// ValidateOccurredAt rejects timestamps outside the plausible recording window.
// This is deliberately a sanity bound, not a clinical judgement.
func (s *Store) validateOccurredAt(t time.Time) error {
	now := s.now()
	if t.After(now.Add(s.futureTolerance)) {
		return fmt.Errorf("occurred_at %s is in the future (now %s, tolerance %s)",
			t.In(s.loc).Format(time.RFC3339), now.In(s.loc).Format(time.RFC3339), s.futureTolerance)
	}
	if t.Before(now.Add(-s.maxBackfill)) {
		return fmt.Errorf("occurred_at %s is older than the %s backfill window",
			t.In(s.loc).Format(time.RFC3339), s.maxBackfill)
	}
	return nil
}

// Checkpoint truncates the WAL. Called before backups and on graceful shutdown.
func (s *Store) Checkpoint(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	return err
}
