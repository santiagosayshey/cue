package database_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/santiagosayshey/cue/internal/database"
)

func TestOpenConfiguresPRAGMAsAndEscapesSpecialPathChars(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "dir#with?special%chars", "cue.db")

	db, err := database.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open(%q) unexpected error: %v", dbPath, err)
	}
	defer func() {
		if closeErr := db.Close(); closeErr != nil {
			t.Errorf("db.Close() error: %v", closeErr)
		}
	}()

	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("expected sqlite file at literal path %q: %v", dbPath, err)
	}

	var journalMode string
	if err := db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if strings.ToLower(journalMode) != "wal" {
		t.Errorf("PRAGMA journal_mode = %q, want %q", journalMode, "wal")
	}

	var foreignKeys int
	if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
		t.Fatalf("query foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Errorf("PRAGMA foreign_keys = %d, want 1", foreignKeys)
	}

	var busyTimeout int
	if err := db.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&busyTimeout); err != nil {
		t.Fatalf("query busy_timeout: %v", err)
	}
	if busyTimeout != 5000 {
		t.Errorf("PRAGMA busy_timeout = %d, want 5000", busyTimeout)
	}

	var synchronous int
	if err := db.QueryRowContext(ctx, `PRAGMA synchronous`).Scan(&synchronous); err != nil {
		t.Fatalf("query synchronous: %v", err)
	}
	if synchronous != 1 {
		t.Errorf("PRAGMA synchronous = %d, want 1 (NORMAL)", synchronous)
	}
}

func TestMigrateFreshIdempotentAndPreMigrationBackup(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "cue.db")
	backupDir := filepath.Join(tmpDir, "backups")
	logger := slog.New(slog.DiscardHandler)

	db, err := database.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open() unexpected error: %v", err)
	}
	defer func() {
		if closeErr := db.Close(); closeErr != nil {
			t.Errorf("db.Close() error: %v", closeErr)
		}
	}()

	v1FS := fstest.MapFS{
		"migrations/20260101000001_init.sql": &fstest.MapFile{
			Data: []byte(`CREATE TABLE test_items (id INTEGER PRIMARY KEY, name TEXT NOT NULL) STRICT;`),
		},
	}

	// 1. Fresh DB migration applies v1 without creating a pre-migration backup.
	if err := database.MigrateFS(ctx, db, dbPath, backupDir, v1FS, logger); err != nil {
		t.Fatalf("MigrateFS(v1) unexpected error: %v", err)
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO test_items (id, name) VALUES (1, 'before-upgrade')`); err != nil {
		t.Fatalf("insert into test_items failed: %v", err)
	}

	backupsAfterFresh := listBackupFiles(t, backupDir)
	if len(backupsAfterFresh) != 0 {
		t.Fatalf("expected 0 backups on fresh DB migration, got %d: %v", len(backupsAfterFresh), backupsAfterFresh)
	}

	// 2. Re-running v1 is idempotent and creates no backup.
	if err := database.MigrateFS(ctx, db, dbPath, backupDir, v1FS, logger); err != nil {
		t.Fatalf("MigrateFS(v1 repeat) unexpected error: %v", err)
	}

	backupsAfterRepeat := listBackupFiles(t, backupDir)
	if len(backupsAfterRepeat) != 0 {
		t.Fatalf("expected 0 backups on idempotent re-run, got %d: %v", len(backupsAfterRepeat), backupsAfterRepeat)
	}

	// 3. Adding v2 migration triggers a VACUUM INTO backup before applying v2.
	v2FS := fstest.MapFS{
		"migrations/20260101000001_init.sql": v1FS["migrations/20260101000001_init.sql"],
		"migrations/20260101000002_add_notes.sql": &fstest.MapFile{
			Data: []byte(`CREATE TABLE test_notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL) STRICT;`),
		},
	}

	if err := database.MigrateFS(ctx, db, dbPath, backupDir, v2FS, logger); err != nil {
		t.Fatalf("MigrateFS(v2) unexpected error: %v", err)
	}

	backupsAfterV2 := listBackupFiles(t, backupDir)
	if len(backupsAfterV2) != 1 {
		t.Fatalf("expected 1 pre-migration backup on v2 upgrade, got %d: %v", len(backupsAfterV2), backupsAfterV2)
	}

	// Verify v2 table exists in main DB.
	if _, err := db.ExecContext(ctx, `INSERT INTO test_notes (id, body) VALUES (1, 'after-upgrade')`); err != nil {
		t.Fatalf("insert into test_notes failed: %v", err)
	}

	// Verify backup DB is a valid SQLite snapshot of the pre-v2 state.
	backupDB, err := database.Open(ctx, backupsAfterV2[0])
	if err != nil {
		t.Fatalf("Open(backup) unexpected error: %v", err)
	}
	defer func() {
		if closeErr := backupDB.Close(); closeErr != nil {
			t.Errorf("backupDB.Close() error: %v", closeErr)
		}
	}()

	var itemName string
	if err := backupDB.QueryRowContext(ctx, `SELECT name FROM test_items WHERE id = 1`).Scan(&itemName); err != nil {
		t.Fatalf("query backup test_items failed: %v", err)
	}
	if itemName != "before-upgrade" {
		t.Errorf("backup test_items name = %q, want %q", itemName, "before-upgrade")
	}

	var notesTableCount int
	if err := backupDB.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'test_notes'`,
	).Scan(&notesTableCount); err != nil {
		t.Fatalf("query backup sqlite_master failed: %v", err)
	}
	if notesTableCount != 0 {
		t.Errorf("backup DB should not contain v2 table test_notes, found %d", notesTableCount)
	}
}

func listBackupFiles(t *testing.T, dir string) []string {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("os.ReadDir(%q) failed: %v", dir, err)
	}

	var files []string
	for _, entry := range entries {
		if !entry.IsDir() {
			files = append(files, filepath.Join(dir, entry.Name()))
		}
	}
	return files
}

func TestMigrateForeignKeysOffFailureAndFKCheckRollback(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	logger := slog.New(slog.DiscardHandler)

	v1SQL := `
CREATE TABLE parents (id INTEGER PRIMARY KEY) STRICT;
CREATE TABLE children (
  id INTEGER PRIMARY KEY,
  parent_id INTEGER NOT NULL REFERENCES parents(id)
) STRICT;
`

	t.Run("mid-migration SQL error rolls back and restores foreign_keys", func(t *testing.T) {
		t.Parallel()

		tmpDir := t.TempDir()
		dbPath := filepath.Join(tmpDir, "cue.db")
		db, err := database.Open(ctx, dbPath)
		if err != nil {
			t.Fatalf("Open() error: %v", err)
		}
		defer func() { _ = db.Close() }()

		v1FS := fstest.MapFS{
			"migrations/20260101000001_init.sql": &fstest.MapFile{Data: []byte(v1SQL)},
		}
		if err := database.MigrateFS(ctx, db, dbPath, "", v1FS, logger); err != nil {
			t.Fatalf("MigrateFS(v1) error: %v", err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO parents (id) VALUES (1)`); err != nil {
			t.Fatalf("seed parent: %v", err)
		}

		v2BadFS := fstest.MapFS{
			"migrations/20260101000001_init.sql": v1FS["migrations/20260101000001_init.sql"],
			"migrations/20260101000002_bad.sql": &fstest.MapFile{
				Data: []byte(`
PRAGMA foreign_keys = off;
INSERT INTO parents (id) VALUES (2);
THIS IS INVALID SQL;
PRAGMA foreign_keys = on;
`),
			},
		}
		if err := database.MigrateFS(ctx, db, dbPath, "", v2BadFS, logger); err == nil {
			t.Fatal("MigrateFS(v2Bad) expected error, got nil")
		}

		var fk int
		if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil {
			t.Fatalf("query PRAGMA foreign_keys: %v", err)
		}
		if fk != 1 {
			t.Errorf("PRAGMA foreign_keys after failed migration = %d, want 1", fk)
		}

		var parentCount int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM parents`).Scan(&parentCount); err != nil {
			t.Fatalf("count parents: %v", err)
		}
		if parentCount != 1 {
			t.Errorf("parents count after rollback = %d, want 1", parentCount)
		}

		var appliedV2 int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = '20260101000002_bad'`).Scan(&appliedV2); err != nil {
			t.Fatalf("count schema_migrations: %v", err)
		}
		if appliedV2 != 0 {
			t.Errorf("failed migration recorded in schema_migrations: %d", appliedV2)
		}
	})

	t.Run("foreign_key_check violation rolls back and restores foreign_keys", func(t *testing.T) {
		t.Parallel()

		tmpDir := t.TempDir()
		dbPath := filepath.Join(tmpDir, "cue.db")
		db, err := database.Open(ctx, dbPath)
		if err != nil {
			t.Fatalf("Open() error: %v", err)
		}
		defer func() { _ = db.Close() }()

		v1FS := fstest.MapFS{
			"migrations/20260101000001_init.sql": &fstest.MapFile{Data: []byte(v1SQL)},
		}
		if err := database.MigrateFS(ctx, db, dbPath, "", v1FS, logger); err != nil {
			t.Fatalf("MigrateFS(v1) error: %v", err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO parents (id) VALUES (1)`); err != nil {
			t.Fatalf("seed parent: %v", err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO children (id, parent_id) VALUES (10, 1)`); err != nil {
			t.Fatalf("seed child: %v", err)
		}

		v2OrphanFS := fstest.MapFS{
			"migrations/20260101000001_init.sql": v1FS["migrations/20260101000001_init.sql"],
			"migrations/20260101000002_orphan.sql": &fstest.MapFile{
				Data: []byte(`
PRAGMA foreign_keys = off;
INSERT INTO children (id, parent_id) VALUES (11, 999);
PRAGMA foreign_keys = on;
`),
			},
		}
		err = database.MigrateFS(ctx, db, dbPath, "", v2OrphanFS, logger)
		if err == nil {
			t.Fatal("MigrateFS(v2Orphan) expected foreign key violation error, got nil")
		}
		if !strings.Contains(err.Error(), "foreign key violation") {
			t.Errorf("MigrateFS(v2Orphan) error = %v, want foreign key violation", err)
		}

		var fk int
		if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil {
			t.Fatalf("query PRAGMA foreign_keys: %v", err)
		}
		if fk != 1 {
			t.Errorf("PRAGMA foreign_keys after FK check failure = %d, want 1", fk)
		}

		var childCount int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM children`).Scan(&childCount); err != nil {
			t.Fatalf("count children: %v", err)
		}
		if childCount != 1 {
			t.Errorf("children count after FK violation rollback = %d, want 1", childCount)
		}
	})
}
