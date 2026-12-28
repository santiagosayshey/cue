package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riversqlite"
	"github.com/riverqueue/river/rivermigrate"

	"github.com/santiagosayshey/cue/internal/database"
)

// NoopArgs is a minimal job placeholder ensuring River's default queue can start cleanly.
type NoopArgs struct{}

// Kind returns the unique River job kind identifier.
func (NoopArgs) Kind() string { return "noop" }

type noopWorker struct {
	river.WorkerDefaults[NoopArgs]
}

func (noopWorker) Work(_ context.Context, _ *river.Job[NoopArgs]) error {
	return nil
}

// Queue manages River background jobs backed by a dedicated jobs.db SQLite file.
type Queue struct {
	db      *sql.DB
	client  *river.Client[*sql.Tx]
	logger  *slog.Logger
	started bool
}

// New opens jobs.db with a single writer connection, applies River migrations,
// and constructs a River client.
func New(ctx context.Context, dbPath string, logger *slog.Logger) (*Queue, error) {
	db, err := database.Open(ctx, dbPath)
	if err != nil {
		return nil, fmt.Errorf("open jobs.db: %w", err)
	}
	db.SetMaxOpenConns(1)

	driver := riversqlite.New(db)
	migrator, err := rivermigrate.New(driver, nil)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init river migrator: %w", err)
	}
	if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate jobs.db: %w", err)
	}

	workers := river.NewWorkers()
	river.AddWorker(workers, noopWorker{})

	client, err := river.NewClient(driver, &river.Config{
		Logger:  logger,
		Workers: workers,
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 1},
		},
	})
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("create river client: %w", err)
	}

	return &Queue{
		db:     db,
		client: client,
		logger: logger,
	}, nil
}

// Start begins processing background jobs.
func (q *Queue) Start(ctx context.Context) error {
	if err := q.client.Start(ctx); err != nil {
		return fmt.Errorf("start river client: %w", err)
	}
	q.started = true
	q.logger.InfoContext(ctx, "job queue started")
	return nil
}

// Ping verifies jobs.db connectivity.
func (q *Queue) Ping(ctx context.Context) error {
	if err := q.db.PingContext(ctx); err != nil {
		return fmt.Errorf("jobs.db ping: %w", err)
	}
	return nil
}

// Close gracefully stops the River client (if started) and closes jobs.db.
func (q *Queue) Close(ctx context.Context) error {
	var stopErr error
	if q.started {
		if err := q.client.Stop(ctx); err != nil {
			stopErr = fmt.Errorf("stop river client: %w", err)
		}
		q.started = false
	}
	var closeErr error
	if err := q.db.Close(); err != nil {
		closeErr = fmt.Errorf("close jobs.db: %w", err)
	}
	return errors.Join(stopErr, closeErr)
}
