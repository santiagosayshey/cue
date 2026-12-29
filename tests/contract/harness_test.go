package contract_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/santiagosayshey/cue/internal/api"
	"github.com/santiagosayshey/cue/internal/config"
	"github.com/santiagosayshey/cue/internal/database"
	"github.com/santiagosayshey/cue/internal/jobs"
	"github.com/santiagosayshey/cue/internal/metadata"
	"github.com/santiagosayshey/cue/internal/scanner"
	"github.com/santiagosayshey/cue/internal/streamer"
	"github.com/santiagosayshey/cue/internal/writer"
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
	Queue     *jobs.Queue
	Writer    *writer.Writer
	Logs      *syncBuffer
}

type testEnvConfig struct {
	docsEnabled bool
}

type testEnvOption func(*testEnvConfig)

func withDocs(enabled bool) testEnvOption {
	return func(cfg *testEnvConfig) {
		cfg.docsEnabled = enabled
	}
}

func newTestEnv(t *testing.T, opts ...testEnvOption) *testEnv {
	t.Helper()

	envCfg := testEnvConfig{
		docsEnabled: (config.ServerConfig{}).DocsEnabled(),
	}
	for _, opt := range opts {
		opt(&envCfg)
	}

	ctx := context.Background()
	dataDir := t.TempDir()
	mediaDir := t.TempDir()

	logs := &syncBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	cueDBPath := filepath.Join(dataDir, "cue.db")
	backupDir := filepath.Join(dataDir, "backups")
	cueDB, err := database.OpenCue(ctx, cueDBPath)
	if err != nil {
		t.Fatalf("open cue.db: %v", err)
	}
	if err := database.Migrate(ctx, cueDB.Write, cueDBPath, backupDir, logger); err != nil {
		_ = cueDB.Close()
		t.Fatalf("migrate cue.db: %v", err)
	}

	layerPriority := metadata.DefaultLayerPriority()
	w := writer.New(cueDB.Write, database.NewIDGenerator(), layerPriority, 64)
	w.Start()
	if _, err := writer.SyncLayerPriority(ctx, cueDB.Read, w, layerPriority); err != nil {
		_ = w.Close()
		_ = cueDB.Close()
		t.Fatalf("sync layer priority: %v", err)
	}

	libs := []config.LibraryConfig{
		{Name: "test-music", Path: mediaDir, Workers: 2},
	}
	sc := scanner.New(
		scanner.NewTaglibReader(),
		w,
		writer.NewFileStateReader(cueDB.Read),
		logger,
	)
	scanRunner := jobs.ScanFunc(func(scanCtx context.Context) error {
		_, scanErr := sc.ScanLibraries(scanCtx, libs)
		return scanErr
	})

	jobsDBPath := filepath.Join(dataDir, "jobs.db")
	queue, err := jobs.New(ctx, jobsDBPath, scanRunner, logger)
	if err != nil {
		_ = w.Close()
		_ = cueDB.Close()
		t.Fatalf("init jobs.db: %v", err)
	}
	if err := queue.Start(ctx); err != nil {
		_ = queue.Close(ctx)
		_ = w.Close()
		_ = cueDB.Close()
		t.Fatalf("start jobs queue: %v", err)
	}

	audioStreamer := streamer.New(streamer.NewSQLResolver(cueDB.Read), logger)
	apiServer := api.New(api.Deps{
		Logger:      logger,
		DB:          database.NewHealthChecker(cueDB.Read),
		Jobs:        queue,
		Albums:      api.NewSQLAlbumStore(cueDB.Read),
		Artists:     api.NewSQLArtistStore(cueDB.Read),
		Scans:       queue,
		Streamer:    audioStreamer,
		DocsEnabled: envCfg.docsEnabled,
	})
	httpServer := httptest.NewServer(apiServer.Router())

	t.Cleanup(func() {
		httpServer.Close()
		if stopErr := queue.Close(context.Background()); stopErr != nil {
			t.Errorf("close jobs queue: %v", stopErr)
		}
		if writerErr := w.Close(); writerErr != nil {
			t.Errorf("close sqlite writer: %v", writerErr)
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
		Queue:     queue,
		Writer:    w,
		Logs:      logs,
	}
}

func (e *testEnv) copyFixture(t *testing.T, fixtureName string, relDest string) []byte {
	t.Helper()

	src := filepath.Join("..", "fixtures", fixtureName)
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read fixture %q: %v", src, err)
	}
	dst := filepath.Join(e.MediaDir, filepath.FromSlash(relDest))
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		t.Fatalf("mkdir %q: %v", filepath.Dir(dst), err)
	}
	if err := os.WriteFile(dst, raw, 0o600); err != nil {
		t.Fatalf("write fixture %q: %v", dst, err)
	}
	return raw
}
