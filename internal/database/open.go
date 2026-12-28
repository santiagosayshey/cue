package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

const defaultReadMaxOpenConns = 4

// DB holds split read and write connection pools for cue.db.
// Write is capped at one connection for the single SQLite writer goroutine.
// Read is pooled and enforces PRAGMA query_only = ON.
type DB struct {
	Read  *sql.DB
	Write *sql.DB
}

// Close closes both Read and Write pools.
func (d *DB) Close() error {
	if d == nil {
		return nil
	}
	var readErr error
	if d.Read != nil {
		readErr = d.Read.Close()
	}
	var writeErr error
	if d.Write != nil {
		writeErr = d.Write.Close()
	}
	return errors.Join(readErr, writeErr)
}

// OpenCue opens cue.db with split Write (MaxOpenConns=1) and Read (MaxOpenConns=4, query_only=1) pools.
func OpenCue(ctx context.Context, path string) (*DB, error) {
	cleanPath := filepath.Clean(path)
	writeDB, err := Open(ctx, cleanPath)
	if err != nil {
		return nil, err
	}

	readDB, err := sql.Open("sqlite", buildReadDSN(cleanPath))
	if err != nil {
		_ = writeDB.Close()
		return nil, fmt.Errorf("open sqlite read pool %q: %w", cleanPath, err)
	}
	readDB.SetMaxOpenConns(defaultReadMaxOpenConns)

	if err := readDB.PingContext(ctx); err != nil {
		_ = readDB.Close()
		_ = writeDB.Close()
		return nil, fmt.Errorf("ping sqlite read pool %q: %w", cleanPath, err)
	}

	return &DB{
		Read:  readDB,
		Write: writeDB,
	}, nil
}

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
	return formatSQLiteDSN(path, q)
}

func buildReadDSN(path string) string {
	q := url.Values{}
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "query_only(1)")
	return formatSQLiteDSN(path, q)
}

func formatSQLiteDSN(path string, q url.Values) string {
	escaped := strings.NewReplacer(
		"%", "%25",
		"?", "%3F",
		"#", "%23",
	).Replace(filepath.ToSlash(path))
	return fmt.Sprintf("file:%s?%s", escaped, q.Encode())
}

// HealthChecker verifies cue.db responsiveness.
type HealthChecker struct {
	db *sql.DB
}

// NewHealthChecker constructs a HealthChecker backed by cue.db.
func NewHealthChecker(db *sql.DB) *HealthChecker {
	return &HealthChecker{db: db}
}

// Ping executes a lightweight query against cue.db.
func (h *HealthChecker) Ping(ctx context.Context) error {
	var ok int
	if err := h.db.QueryRowContext(ctx, `SELECT 1`).Scan(&ok); err != nil {
		return fmt.Errorf("cue.db ping: %w", err)
	}
	return nil
}
