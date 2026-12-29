package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/alecthomas/kong"

	"github.com/santiagosayshey/cue/internal/api"
	"github.com/santiagosayshey/cue/internal/config"
	"github.com/santiagosayshey/cue/internal/database"
	"github.com/santiagosayshey/cue/internal/jobs"
	"github.com/santiagosayshey/cue/internal/scanner"
	"github.com/santiagosayshey/cue/internal/streamer"
	"github.com/santiagosayshey/cue/internal/writer"
)

const buildVersion = "0.1.0-dev"

type cli struct {
	Serve   serveCmd   `cmd:"" help:"Start the cue music server."`
	Version versionCmd `cmd:"" help:"Print the cue version."`
	OpenAPI openapiCmd `cmd:"" name:"openapi" help:"Export the live OpenAPI 3.1 specification."`
}

type serveCmd struct {
	Config string `short:"c" default:"config.yaml" help:"Path to config.yaml."`
}

type versionCmd struct{}

type openapiCmd struct {
	Out string `short:"o" help:"Write YAML specification to file instead of stdout."`
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "cue: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer, stderr io.Writer) error {
	var parsed cli
	parser, err := kong.New(
		&parsed,
		kong.Name("cue"),
		kong.Description("Headless music server with layered metadata and read-only mounts."),
		kong.Writers(stdout, stderr),
	)
	if err != nil {
		return fmt.Errorf("init cli parser: %w", err)
	}

	kctx, err := parser.Parse(args)
	if err != nil {
		return fmt.Errorf("parse cli args: %w", err)
	}

	switch kctx.Command() {
	case "serve":
		return runServe(parsed.Serve, stderr)
	case "version":
		_, err := fmt.Fprintln(stdout, buildVersion)
		return err
	case "openapi":
		return runOpenAPI(parsed.OpenAPI, stdout)
	default:
		return fmt.Errorf("unknown command %q", kctx.Command())
	}
}

func runOpenAPI(cmd openapiCmd, stdout io.Writer) error {
	srv := api.New(api.Deps{
		Logger: slog.New(slog.DiscardHandler),
	})
	spec, err := srv.OpenAPIYAML()
	if err != nil {
		return err
	}
	if cmd.Out == "" {
		_, err := stdout.Write(spec)
		return err
	}
	if err := os.WriteFile(filepath.Clean(cmd.Out), spec, 0o600); err != nil {
		return fmt.Errorf("write openapi spec %q: %w", cmd.Out, err)
	}
	return nil
}

func runServe(cmd serveCmd, logOut io.Writer) error {
	cfg, err := config.Load(cmd.Config, os.LookupEnv)
	if err != nil {
		return err
	}

	logger := buildLogger(cfg.Log, logOut)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	scanner.CheckMounts(ctx, cfg.Libraries, logger)

	cueDBPath := filepath.Join(cfg.DataDir, "cue.db")
	backupDir := filepath.Join(cfg.DataDir, "backups")
	cueDB, err := database.OpenCue(ctx, cueDBPath)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := cueDB.Close(); closeErr != nil {
			logger.ErrorContext(context.Background(), "close cue.db failed", slog.String("error", closeErr.Error()))
		}
	}()

	if err := database.Migrate(ctx, cueDB.Write, cueDBPath, backupDir, logger); err != nil {
		return err
	}

	sqlWriter := writer.New(cueDB.Write, database.NewIDGenerator(), cfg.Metadata.LayerPriority, 64)
	sqlWriter.Start()
	defer func() {
		if closeErr := sqlWriter.Close(); closeErr != nil {
			logger.ErrorContext(context.Background(), "close sqlite writer failed", slog.String("error", closeErr.Error()))
		}
	}()

	recomputed, err := writer.SyncLayerPriority(ctx, cueDB.Read, sqlWriter, cfg.Metadata.LayerPriority)
	if err != nil {
		return err
	}
	if recomputed {
		logger.InfoContext(ctx, "metadata layer priority synced",
			slog.Any("layer_priority", cfg.Metadata.LayerPriority),
		)
	}

	libScanner := scanner.New(
		scanner.NewTaglibReader(),
		sqlWriter,
		writer.NewFileStateReader(cueDB.Read),
		logger,
	)
	scanRunner := jobs.ScanFunc(func(scanCtx context.Context) error {
		_, scanErr := libScanner.ScanLibraries(scanCtx, cfg.Libraries)
		return scanErr
	})

	jobsDBPath := filepath.Join(cfg.DataDir, "jobs.db")
	queue, err := jobs.New(ctx, jobsDBPath, scanRunner, logger)
	if err != nil {
		return err
	}
	if err := queue.Start(ctx); err != nil {
		_ = queue.Close(context.Background())
		return err
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if closeErr := queue.Close(shutdownCtx); closeErr != nil {
			logger.ErrorContext(shutdownCtx, "close jobs queue failed", slog.String("error", closeErr.Error()))
		}
	}()

	audioStreamer := streamer.New(streamer.NewSQLResolver(cueDB.Read), logger)
	apiServer := api.New(api.Deps{
		Logger:      logger,
		DB:          database.NewHealthChecker(cueDB.Read),
		Jobs:        queue,
		Albums:      api.NewSQLAlbumStore(cueDB.Read),
		Artists:     api.NewSQLArtistStore(cueDB.Read),
		Scans:       queue,
		Streamer:    audioStreamer,
		DocsEnabled: cfg.Server.DocsEnabled(),
	})

	return serveHTTP(ctx, cfg.Server.Addr, apiServer.Router(), logger)
}

func serveHTTP(ctx context.Context, addr string, handler http.Handler, logger *slog.Logger) error {
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.InfoContext(ctx, "server listening", slog.String("addr", addr))
		if serveErr := httpServer.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutdownBase := context.WithoutCancel(ctx)
		logger.InfoContext(shutdownBase, "server shutting down")
		shutdownCtx, cancel := context.WithTimeout(shutdownBase, 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown http server: %w", err)
		}
		return nil
	case serveErr := <-errCh:
		return serveErr
	}
}

func buildLogger(cfg config.LogConfig, out io.Writer) *slog.Logger {
	var level slog.Level
	switch strings.ToLower(cfg.Level) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}

	opts := &slog.HandlerOptions{Level: level}
	if strings.EqualFold(cfg.Format, "json") {
		return slog.New(slog.NewJSONHandler(out, opts))
	}
	return slog.New(slog.NewTextHandler(out, opts))
}
