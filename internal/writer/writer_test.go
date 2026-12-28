package writer_test

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/santiagosayshey/cue/internal/database"
	"github.com/santiagosayshey/cue/internal/scanner"
	"github.com/santiagosayshey/cue/internal/writer"
)

func TestWriterIdempotentRescanAndInPlaceUpdate(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "cue.db")
	logger := slog.New(slog.DiscardHandler)

	cueDB, err := database.OpenCue(ctx, dbPath)
	if err != nil {
		t.Fatalf("OpenCue() error: %v", err)
	}
	defer func() { _ = cueDB.Close() }()

	if err := database.Migrate(ctx, cueDB.Write, dbPath, filepath.Join(tmpDir, "backups"), logger); err != nil {
		t.Fatalf("Migrate() error: %v", err)
	}

	w := writer.New(cueDB.Write, database.NewIDGenerator(), 16)
	w.Start()
	defer func() {
		if closeErr := w.Close(); closeErr != nil {
			t.Errorf("writer.Close() error: %v", closeErr)
		}
	}()

	if err := w.SyncLibrary(ctx, "main", "/media/music"); err != nil {
		t.Fatalf("SyncLibrary() error: %v", err)
	}

	batch := []scanner.FileObservation{
		{
			LibraryID:   "main",
			RelPath:     "album1/01_track.flac",
			SizeBytes:   1000,
			MtimeNs:     100,
			Title:       "Track One",
			AlbumTitle:  "Test Album",
			DiscNumber:  1,
			TrackNumber: 1,
			DurationMs:  120000,
			Format:      "FLAC",
			BitRate:     900,
			SampleRate:  44100,
			BitDepth:    16,
			Channels:    2,
		},
		{
			LibraryID:   "main",
			RelPath:     "album1/02_track.flac",
			SizeBytes:   2000,
			MtimeNs:     200,
			Title:       "Track Two",
			AlbumTitle:  "Test Album",
			DiscNumber:  1,
			TrackNumber: 2,
			DurationMs:  180000,
			Format:      "FLAC",
			BitRate:     920,
			SampleRate:  44100,
			BitDepth:    16,
			Channels:    2,
		},
		{
			LibraryID:   "main",
			RelPath:     "loose.mp3",
			SizeBytes:   500,
			MtimeNs:     300,
			Title:       "",
			AlbumTitle:  "",
			DiscNumber:  0,
			TrackNumber: 0,
			DurationMs:  60000,
			Format:      "MPEG",
			BitRate:     128,
			SampleRate:  44100,
			BitDepth:    0,
			Channels:    2,
		},
	}

	if err := w.IngestFiles(ctx, batch); err != nil {
		t.Fatalf("first IngestFiles() error: %v", err)
	}

	// Re-ingest exact same batch: zero duplicate rows should be created.
	if err := w.IngestFiles(ctx, batch); err != nil {
		t.Fatalf("second IngestFiles() error: %v", err)
	}

	assertRowCount := func(table string, want int) {
		t.Helper()
		var got int
		if err := cueDB.Read.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&got); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if got != want {
			t.Errorf("COUNT(%s) = %d, want %d", table, got, want)
		}
	}

	// Two albums ("Test Album" for album1/* and fallback "Unknown Album" for loose.mp3).
	assertRowCount("libraries", 1)
	assertRowCount("albums", 2)
	assertRowCount("album_variants", 2)
	assertRowCount("songs", 3)
	assertRowCount("tracks", 3)
	assertRowCount("media_files", 3)

	// Modify file metadata and re-ingest: should update in place with zero duplicates.
	updated := batch[0]
	updated.SizeBytes = 1500
	updated.MtimeNs = 999
	updated.Title = "Track One (Remastered)"
	if err := w.IngestFile(ctx, updated); err != nil {
		t.Fatalf("updated IngestFile() error: %v", err)
	}

	assertRowCount("albums", 2)
	assertRowCount("tracks", 3)
	assertRowCount("media_files", 3)

	var gotTitle string
	var gotSize int64
	if err := cueDB.Read.QueryRowContext(
		ctx,
		`SELECT t.title, mf.size_bytes
		 FROM media_files mf
		 JOIN tracks t ON t.id = mf.track_id
		 WHERE mf.library_id = 'main' AND mf.rel_path = 'album1/01_track.flac'`,
	).Scan(&gotTitle, &gotSize); err != nil {
		t.Fatalf("query updated track: %v", err)
	}
	if gotTitle != "Track One (Remastered)" || gotSize != 1500 {
		t.Errorf("updated row = (%q, %d), want (%q, 1500)", gotTitle, gotSize, "Track One (Remastered)")
	}

	// Verify FileStateReader reflects stored file states.
	stateReader := writer.NewFileStateReader(cueDB.Read)
	states, err := stateReader.ListLibraryFiles(ctx, "main")
	if err != nil {
		t.Fatalf("ListLibraryFiles() error: %v", err)
	}
	if len(states) != 3 {
		t.Fatalf("len(states) = %d, want 3", len(states))
	}
	if st := states["album1/01_track.flac"]; st.SizeBytes != 1500 || st.MtimeNs != 999 {
		t.Errorf("state for updated file = %+v, want {1500 999}", st)
	}
}

func TestWriterCloseBeforeStartAndSubmitAfterClose(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "cue.db")
	logger := slog.New(slog.DiscardHandler)

	cueDB, err := database.OpenCue(ctx, dbPath)
	if err != nil {
		t.Fatalf("OpenCue() error: %v", err)
	}
	defer func() { _ = cueDB.Close() }()

	if err := database.Migrate(ctx, cueDB.Write, dbPath, filepath.Join(tmpDir, "backups"), logger); err != nil {
		t.Fatalf("Migrate() error: %v", err)
	}

	// 1. Closing before Start must not deadlock, and later writes return ErrWriterClosed.
	unstarted := writer.New(cueDB.Write, database.NewIDGenerator(), 4)
	if err := unstarted.Close(); err != nil {
		t.Fatalf("Close() before Start() error: %v", err)
	}
	unstarted.Start()
	if err := unstarted.SyncLibrary(ctx, "main", "/media/music"); !errors.Is(err, writer.ErrWriterClosed) {
		t.Errorf("SyncLibrary after Close (unstarted) = %v, want ErrWriterClosed", err)
	}

	// 2. Closing after Start rejects subsequent submissions with ErrWriterClosed.
	started := writer.New(cueDB.Write, database.NewIDGenerator(), 4)
	started.Start()
	if err := started.Close(); err != nil {
		t.Fatalf("Close() after Start() error: %v", err)
	}
	if err := started.IngestFile(ctx, scanner.FileObservation{
		LibraryID: "main",
		RelPath:   "track.flac",
	}); !errors.Is(err, writer.ErrWriterClosed) {
		t.Errorf("IngestFile after Close (started) = %v, want ErrWriterClosed", err)
	}
}
