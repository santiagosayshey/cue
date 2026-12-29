package database

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

type migrationFile struct {
	version string
	sql     string
}

// Migrate applies all embedded Atlas-generated SQL migrations to db,
// creating a VACUUM INTO backup first when pending migrations run against an initialized DB.
func Migrate(ctx context.Context, db *sql.DB, dbPath string, backupDir string, logger *slog.Logger) error {
	return MigrateFS(ctx, db, dbPath, backupDir, embeddedMigrations, logger)
}

// MigrateFS applies ordered migrations/*.sql files from fsys.
func MigrateFS(ctx context.Context, db *sql.DB, dbPath string, backupDir string, fsys fs.FS, logger *slog.Logger) error {
	migrations, err := loadMigrations(fsys)
	if err != nil {
		return err
	}
	if len(migrations) == 0 {
		return nil
	}

	initialized, err := hasExistingSchema(ctx, db)
	if err != nil {
		return err
	}

	if err := ensureMigrationsTable(ctx, db); err != nil {
		return err
	}

	applied, err := loadAppliedVersions(ctx, db)
	if err != nil {
		return err
	}

	pending := filterPending(migrations, applied)
	if len(pending) == 0 {
		return nil
	}

	if initialized && backupDir != "" {
		backupPath, err := createBackup(ctx, db, dbPath, backupDir)
		if err != nil {
			return err
		}
		logger.InfoContext(ctx, "pre-migration backup created",
			slog.String("backup_path", backupPath),
			slog.Int("pending_count", len(pending)),
		)
	}

	for _, m := range pending {
		if err := applyMigration(ctx, db, m); err != nil {
			return err
		}
		logger.InfoContext(ctx, "migration applied",
			slog.String("migration_version", m.version),
		)
	}

	return nil
}

func loadMigrations(fsys fs.FS) ([]migrationFile, error) {
	entries, err := fs.ReadDir(fsys, "migrations")
	if err != nil {
		return nil, fmt.Errorf("read migrations dir: %w", err)
	}

	var names []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)

	files := make([]migrationFile, 0, len(names))
	for _, name := range names {
		raw, err := fs.ReadFile(fsys, "migrations/"+name)
		if err != nil {
			return nil, fmt.Errorf("read migration %q: %w", name, err)
		}
		files = append(files, migrationFile{
			version: strings.TrimSuffix(name, ".sql"),
			sql:     string(raw),
		})
	}
	return files, nil
}

func hasExistingSchema(ctx context.Context, db *sql.DB) (bool, error) {
	var count int
	err := db.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`,
	).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("check existing schema: %w", err)
	}
	return count > 0, nil
}

func ensureMigrationsTable(ctx context.Context, db *sql.DB) error {
	const ddl = `CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY,
		applied_at TEXT NOT NULL
	) STRICT;`
	if _, err := db.ExecContext(ctx, ddl); err != nil {
		return fmt.Errorf("create schema_migrations table: %w", err)
	}
	return nil
}

func loadAppliedVersions(ctx context.Context, db *sql.DB) (map[string]struct{}, error) {
	rows, err := db.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("query applied migrations: %w", err)
	}
	defer func() { _ = rows.Close() }()

	applied := make(map[string]struct{})
	for rows.Next() {
		var version string
		if err := rows.Scan(&version); err != nil {
			return nil, fmt.Errorf("scan migration version: %w", err)
		}
		applied[version] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate applied migrations: %w", err)
	}
	return applied, nil
}

func filterPending(all []migrationFile, applied map[string]struct{}) []migrationFile {
	var pending []migrationFile
	for _, m := range all {
		if _, ok := applied[m.version]; !ok {
			pending = append(pending, m)
		}
	}
	return pending
}

func createBackup(ctx context.Context, db *sql.DB, dbPath string, backupDir string) (string, error) {
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		return "", fmt.Errorf("create backup dir: %w", err)
	}

	base := strings.TrimSuffix(filepath.Base(dbPath), filepath.Ext(dbPath))
	if base == "" {
		base = "cue"
	}
	stamp := time.Now().UTC().Format("20060102T150405.000000000Z")
	backupPath := filepath.Join(backupDir, fmt.Sprintf("%s-pre-migrate-%s.db", base, stamp))

	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, backupPath); err != nil {
		return "", fmt.Errorf("vacuum backup into %q: %w", backupPath, err)
	}
	return backupPath, nil
}

func applyMigration(ctx context.Context, db *sql.DB, m migrationFile) (retErr error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire migration connection %q: %w", m.version, err)
	}
	defer func() { _ = conn.Close() }()

	disableFK := needsForeignKeysDisabled(m.sql)
	if disableFK {
		if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
			return fmt.Errorf("disable foreign_keys for migration %q: %w", m.version, err)
		}
		defer func() {
			if _, restoreErr := conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA foreign_keys = ON`); restoreErr != nil {
				retErr = errors.Join(retErr, fmt.Errorf("restore foreign_keys for migration %q: %w", m.version, restoreErr))
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration %q: %w", m.version, err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		return fmt.Errorf("exec migration %q: %w", m.version, err)
	}
	if disableFK {
		if err := checkForeignKeys(ctx, tx, m.version); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
		m.version,
		time.Now().UTC().Format(time.RFC3339Nano),
	); err != nil {
		return fmt.Errorf("record migration %q: %w", m.version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %q: %w", m.version, err)
	}
	return nil
}

func needsForeignKeysDisabled(rawSQL string) bool {
	for line := range strings.SplitSeq(rawSQL, "\n") {
		trimmed := strings.ToLower(strings.TrimSpace(line))
		if trimmed == "pragma foreign_keys = off;" || trimmed == "pragma foreign_keys = 0;" {
			return true
		}
	}
	return false
}

func checkForeignKeys(ctx context.Context, tx *sql.Tx, version string) error {
	rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return fmt.Errorf("foreign_key_check for migration %q: %w", version, err)
	}
	defer func() { _ = rows.Close() }()

	if rows.Next() {
		var table, parent string
		var rowid, fkid sql.NullInt64
		if scanErr := rows.Scan(&table, &rowid, &parent, &fkid); scanErr != nil {
			return fmt.Errorf("foreign key violation in migration %q: %w", version, scanErr)
		}
		return fmt.Errorf("foreign key violation in migration %q: table=%s parent=%s", version, table, parent)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate foreign_key_check for migration %q: %w", version, err)
	}
	return nil
}
