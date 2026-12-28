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
	"github.com/riverqueue/river/rivertype"

	"github.com/santiagosayshey/cue/internal/database"
)

// ErrJobFailed indicates a background job failed or was cancelled.
var ErrJobFailed = errors.New("background job failed")

// ScanRunner executes a scan across configured libraries.
type ScanRunner interface {
	ScanAll(ctx context.Context) error
}

// ScanFunc adapts a function into a ScanRunner.
type ScanFunc func(ctx context.Context) error

// ScanAll invokes f(ctx).
func (f ScanFunc) ScanAll(ctx context.Context) error {
	return f(ctx)
}

// ScanArgs defines the River job payload for scanning configured libraries.
type ScanArgs struct{}

// Kind returns the unique River job kind identifier.
func (ScanArgs) Kind() string { return "scan_libraries" }

// InsertOpts configures default insertion options for library scans.
func (ScanArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 1}
}

type scanWorker struct {
	river.WorkerDefaults[ScanArgs]
	runner ScanRunner
}

func (w scanWorker) Work(ctx context.Context, _ *river.Job[ScanArgs]) error {
	if w.runner == nil {
		return errors.New("scan runner is not configured")
	}
	return w.runner.ScanAll(ctx)
}

// Queue manages River background jobs backed by a dedicated jobs.db SQLite file.
type Queue struct {
	db      *sql.DB
	client  *river.Client[*sql.Tx]
	logger  *slog.Logger
	started bool
}

// New opens jobs.db with a single writer connection, applies River migrations,
// registers ScanWorker, and constructs a River client.
func New(ctx context.Context, dbPath string, runner ScanRunner, logger *slog.Logger) (*Queue, error) {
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
	river.AddWorker(workers, scanWorker{runner: runner})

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

// EnqueueScan inserts a library scan job into River and returns its job ID.
func (q *Queue) EnqueueScan(ctx context.Context) (int64, error) {
	res, err := q.client.Insert(ctx, ScanArgs{}, nil)
	if err != nil {
		return 0, fmt.Errorf("enqueue scan job: %w", err)
	}
	q.logger.InfoContext(ctx, "scan job enqueued", slog.Int64("job_id", res.Job.ID))
	return res.Job.ID, nil
}

// WaitForJob subscribes to River job completion events and waits deterministically
// until jobID completes, fails, is cancelled, or ctx expires.
func (q *Queue) WaitForJob(ctx context.Context, jobID int64) error {
	events, cancel := q.client.Subscribe(
		river.EventKindJobCompleted,
		river.EventKindJobFailed,
		river.EventKindJobCancelled,
	)
	defer cancel()

	job, err := q.client.JobGet(ctx, jobID)
	if err != nil {
		return fmt.Errorf("get job %d: %w", jobID, err)
	}
	switch job.State {
	case rivertype.JobStateCompleted:
		return nil
	case rivertype.JobStateDiscarded, rivertype.JobStateCancelled:
		return fmt.Errorf("%w: job %d state=%s", ErrJobFailed, jobID, job.State)
	default:
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev, ok := <-events:
			if !ok {
				return fmt.Errorf("%w: job %d event stream closed", ErrJobFailed, jobID)
			}
			if ev == nil || ev.Job == nil || ev.Job.ID != jobID {
				continue
			}
			switch ev.Kind {
			case river.EventKindJobCompleted:
				return nil
			case river.EventKindJobFailed, river.EventKindJobCancelled:
				return fmt.Errorf("%w: job %d event=%s", ErrJobFailed, jobID, ev.Kind)
			default:
				continue
			}
		}
	}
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
