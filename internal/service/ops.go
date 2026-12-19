package service

import (
	"context"

	"github.com/afdalwahyu/newborn-tracker/internal/backup"
)

// Migrate applies any pending schema migrations.
func (s *Service) Migrate(ctx context.Context) error {
	return s.st.Migrate(ctx)
}

// SchemaVersion reports the applied schema version.
func (s *Service) SchemaVersion(ctx context.Context) (int, error) {
	return s.st.SchemaVersion(ctx)
}

// Checkpoint folds the WAL into the main database file.
func (s *Service) Checkpoint(ctx context.Context) error {
	return s.st.Checkpoint(ctx)
}

// BackupManager returns a snapshot manager for the store's database.
func (s *Service) BackupManager(dir string, retention int) *backup.Manager {
	return backup.New(s.st.DB(), dir, retention, nil)
}

// Backup writes and verifies one snapshot now.
func (s *Service) Backup(ctx context.Context, dir string, retention int) (backup.File, error) {
	return s.BackupManager(dir, retention).Run(ctx)
}

// ListBackups lists snapshots in dir, newest first.
func (s *Service) ListBackups(dir string, retention int) ([]backup.File, error) {
	return s.BackupManager(dir, retention).List()
}

// VerifySnapshot integrity-checks a snapshot file without opening the live DB.
func VerifySnapshot(path string) error {
	return backup.Verify(path)
}
