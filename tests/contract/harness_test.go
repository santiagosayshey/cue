package contract_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/santiagosayshey/cue/internal/api"
	"github.com/santiagosayshey/cue/internal/database"
	"github.com/santiagosayshey/cue/internal/jobs"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type testEnv struct {
	ServerURL string
	Client    *http.Client
	DataDir   string
	MediaDir  string
	API       *api.Server
	Logs      *syncBuffer
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()

	ctx := context.Background()
	dataDir := t.TempDir()
	mediaDir := t.TempDir()

	logs := &syncBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	cueDBPath := filepath.Join(dataDir, "cue.db")
	backupDir := filepath.Join(dataDir, "backups")
	cueDB, err := database.Open(ctx, cueDBPath)
	if err != nil {
		t.Fatalf("open cue.db: %v", err)
	}
	if err := database.Migrate(ctx, cueDB, cueDBPath, backupDir, logger); err != nil {
		_ = cueDB.Close()
		t.Fatalf("migrate cue.db: %v", err)
	}

	jobsDBPath := filepath.Join(dataDir, "jobs.db")
	queue, err := jobs.New(ctx, jobsDBPath, logger)
	if err != nil {
		_ = cueDB.Close()
		t.Fatalf("init jobs.db: %v", err)
	}
	if err := queue.Start(ctx); err != nil {
		_ = queue.Close(ctx)
		_ = cueDB.Close()
		t.Fatalf("start jobs queue: %v", err)
	}

	apiServer := api.New(logger, database.NewHealthChecker(cueDB), queue)
	httpServer := httptest.NewServer(apiServer.Router())

	t.Cleanup(func() {
		httpServer.Close()
		if stopErr := queue.Close(context.Background()); stopErr != nil {
			t.Errorf("close jobs queue: %v", stopErr)
		}
		if closeErr := cueDB.Close(); closeErr != nil {
			t.Errorf("close cue.db: %v", closeErr)
		}
		if t.Failed() {
			t.Logf("server logs:\n%s", logs.String())
		}
	})

	return &testEnv{
		ServerURL: httpServer.URL,
		Client:    httpServer.Client(),
		DataDir:   dataDir,
		MediaDir:  mediaDir,
		API:       apiServer,
		Logs:      logs,
	}
}
