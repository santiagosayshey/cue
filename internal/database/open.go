package database

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/santiagosayshey/cue/internal/database/sqlcgen"
)

// Open opens a SQLite database via modernc.org/sqlite with WAL mode, foreign keys,
// busy_timeout, and synchronous=NORMAL configured per connection.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	cleanPath := filepath.Clean(path)
	if err := os.MkdirAll(filepath.Dir(cleanPath), 0o750); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}

	dsn := buildDSN(cleanPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %q: %w", cleanPath, err)
	}

	db.SetMaxOpenConns(1)

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite %q: %w", cleanPath, err)
	}
	return db, nil
}

func buildDSN(path string) string {
	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "synchronous(NORMAL)")
	escaped := strings.NewReplacer(
		"%", "%25",
		"?", "%3F",
		"#", "%23",
	).Replace(filepath.ToSlash(path))
	return fmt.Sprintf("file:%s?%s", escaped, q.Encode())
}

// HealthChecker verifies cue.db responsiveness via generated sqlc queries.
type HealthChecker struct {
	queries *sqlcgen.Queries
}

// NewHealthChecker constructs a HealthChecker backed by cue.db.
func NewHealthChecker(db *sql.DB) *HealthChecker {
	return &HealthChecker{queries: sqlcgen.New(db)}
}

// Ping executes a lightweight query against cue.db.
func (h *HealthChecker) Ping(ctx context.Context) error {
	_, err := h.queries.Ping(ctx)
	if err != nil {
		return fmt.Errorf("cue.db ping: %w", err)
	}
	return nil
}
