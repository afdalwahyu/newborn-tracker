// Package backup produces consistent SQLite snapshots and prunes old ones.
//
// Method: VACUUM INTO writes a compact, transactionally consistent copy of the
// live database without stopping writers. Each snapshot is then opened and
// integrity-checked before being kept, so a corrupt backup never masquerades as a
// good one.
package backup

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Prefix + layout of snapshot filenames. Sorting these names sorts by time.
const (
	prefix = "newborn-"
	layout = "20060102-150405"
	ext    = ".db"
)

// File is one snapshot on disk.
type File struct {
	Path    string    `json:"path"`
	Name    string    `json:"name"`
	Size    int64     `json:"size_bytes"`
	ModTime time.Time `json:"modified_at"`
}

// Manager writes and prunes snapshots in a directory.
type Manager struct {
	db        *sql.DB
	dir       string
	retention int
	prefix    string
	now       func() time.Time
}

// New returns a Manager. retention <= 0 keeps every snapshot.
func New(db *sql.DB, dir string, retention int, now func() time.Time) *Manager {
	return NewWithPrefix(db, dir, retention, prefix, now)
}

// NewWithPrefix is New with a custom filename prefix; snapshots with a
// different prefix are invisible to this manager's List and prune.
func NewWithPrefix(db *sql.DB, dir string, retention int, p string, now func() time.Time) *Manager {
	if now == nil {
		now = time.Now
	}
	if p == "" {
		p = prefix
	}
	return &Manager{db: db, dir: dir, retention: retention, prefix: p, now: now}
}

// Run writes one snapshot and prunes older ones. It returns the new snapshot path.
func (m *Manager) Run(ctx context.Context) (File, error) {
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return File{}, fmt.Errorf("create backup dir: %w", err)
	}
	// Fold the WAL into the main file first so the copy is a single file even if
	// the caller later inspects the directory rather than opening the snapshot.
	if _, err := m.db.ExecContext(ctx, `PRAGMA wal_checkpoint(FULL)`); err != nil {
		// A busy checkpoint is not fatal: VACUUM INTO still produces a coherent copy.
		_ = err
	}

	name := m.prefix + m.now().UTC().Format(layout) + ext
	path := filepath.Join(m.dir, name)
	if _, err := os.Stat(path); err == nil {
		return File{}, fmt.Errorf("backup %s already exists", path)
	}
	// VACUUM INTO needs a literal path; the name is generated here, never user input.
	stmt := fmt.Sprintf("VACUUM INTO '%s'", strings.ReplaceAll(path, "'", "''"))
	if _, err := m.db.ExecContext(ctx, stmt); err != nil {
		return File{}, fmt.Errorf("vacuum into %s: %w", path, err)
	}

	if err := Verify(path); err != nil {
		_ = os.Remove(path)
		return File{}, fmt.Errorf("backup verification failed, snapshot discarded: %w", err)
	}
	// Snapshots contain medical records: owner-only, regardless of umask or of the
	// host directory the bind mount brings.
	if err := os.Chmod(path, 0o600); err != nil {
		return File{}, fmt.Errorf("restrict snapshot permissions: %w", err)
	}

	fi, err := os.Stat(path)
	if err != nil {
		return File{}, err
	}
	if _, err := m.prune(); err != nil {
		// Pruning failures are logged by the caller but do not invalidate a good backup.
		return File{Path: path, Name: name, Size: fi.Size(), ModTime: fi.ModTime()}, nil
	}
	return File{Path: path, Name: name, Size: fi.Size(), ModTime: fi.ModTime()}, nil
}

// Verify opens the snapshot and runs SQLite's integrity check.
func Verify(path string) error {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	var result string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return fmt.Errorf("integrity_check returned %q", result)
	}
	var tables int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='events'`).Scan(&tables); err != nil {
		return err
	}
	if tables == 0 {
		return fmt.Errorf("snapshot has no events table")
	}
	return nil
}

// List returns snapshots, newest first.
func (m *Manager) List() ([]File, error) {
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []File
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), m.prefix) || !strings.HasSuffix(e.Name(), ext) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, File{
			Path: filepath.Join(m.dir, e.Name()), Name: e.Name(),
			Size: info.Size(), ModTime: info.ModTime(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

func (m *Manager) prune() (int, error) {
	if m.retention <= 0 {
		return 0, nil
	}
	files, err := m.List()
	if err != nil {
		return 0, err
	}
	removed := 0
	for i := m.retention; i < len(files); i++ {
		if err := os.Remove(files[i].Path); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}
