package writer_test

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/santiagosayshey/cue/internal/credits"
	"github.com/santiagosayshey/cue/internal/database"
	"github.com/santiagosayshey/cue/internal/metadata"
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

	w := writer.New(cueDB.Write, database.NewIDGenerator(), metadata.DefaultLayerPriority(), 16)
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
	unstarted := writer.New(cueDB.Write, database.NewIDGenerator(), metadata.DefaultLayerPriority(), 4)
	if err := unstarted.Close(); err != nil {
		t.Fatalf("Close() before Start() error: %v", err)
	}
	unstarted.Start()
	if err := unstarted.SyncLibrary(ctx, "main", "/media/music"); !errors.Is(err, writer.ErrWriterClosed) {
		t.Errorf("SyncLibrary after Close (unstarted) = %v, want ErrWriterClosed", err)
	}

	// 2. Closing after Start rejects subsequent submissions with ErrWriterClosed.
	started := writer.New(cueDB.Write, database.NewIDGenerator(), metadata.DefaultLayerPriority(), 4)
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

func TestWriterMetadataLayersOverridesClearsDeletesAndRecompute(t *testing.T) {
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

	w := writer.New(cueDB.Write, database.NewIDGenerator(), []string{"user", "file"}, 32)
	w.Start()
	defer func() {
		if closeErr := w.Close(); closeErr != nil {
			t.Errorf("writer.Close() error: %v", closeErr)
		}
	}()

	if err := w.SyncLibrary(ctx, "main", "/media/music"); err != nil {
		t.Fatalf("SyncLibrary() error: %v", err)
	}

	initial := scanner.FileObservation{
		LibraryID:   "main",
		RelPath:     "pixies/doolittle/01_debaser.flac",
		SizeBytes:   1000,
		MtimeNs:     100,
		Title:       "01 - Debaser (2008 MFSL)",
		AlbumTitle:  "Doolittle (2008 MFSL SACD)",
		DiscNumber:  1,
		TrackNumber: 1,
		DurationMs:  172000,
		ReleaseYear: 1989,
		Genres:      []string{"Indie", "Alternative"},
		Format:      "FLAC",
	}
	if err := w.IngestFile(ctx, initial); err != nil {
		t.Fatalf("IngestFile(initial) error: %v", err)
	}

	var albID, varID, sngID, trkID string
	if err := cueDB.Read.QueryRowContext(ctx, `
		SELECT av.album_id, t.album_variant_id, t.song_id, t.id
		FROM tracks t
		JOIN album_variants av ON av.id = t.album_variant_id
		LIMIT 1
	`).Scan(&albID, &varID, &sngID, &trkID); err != nil {
		t.Fatalf("lookup entity IDs: %v", err)
	}

	// Verify file layer populated materialized columns on initial scan.
	var albTitle, albGenres string
	var albYear sql.NullInt64
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT title, release_year, genres_json FROM albums WHERE id = ?`, albID).Scan(&albTitle, &albYear, &albGenres); err != nil {
		t.Fatalf("query album: %v", err)
	}
	if albTitle != "Doolittle (2008 MFSL SACD)" || !albYear.Valid || albYear.Int64 != 1989 || albGenres != `["Indie","Alternative"]` {
		t.Errorf("initial album = (%q, %+v, %q)", albTitle, albYear, albGenres)
	}

	// 1. Apply user overrides and explicit clears across all 4 entities.
	if err := w.SetAlbumLayer(ctx, albID, "user", metadata.AlbumLayer{
		Title:       metadata.Set("Doolittle"),
		ReleaseYear: metadata.Clear[int](),
		Genres:      metadata.Clear[[]string](),
	}); err != nil {
		t.Fatalf("SetAlbumLayer(user) error: %v", err)
	}
	if err := w.SetAlbumVariantLayer(ctx, varID, "user", metadata.AlbumVariantLayer{
		Title:   metadata.Set("Doolittle"),
		Edition: metadata.Set("2008 MFSL Hybrid SACD"),
	}); err != nil {
		t.Fatalf("SetAlbumVariantLayer(user) error: %v", err)
	}
	if err := w.SetSongLayer(ctx, sngID, "user", metadata.SongLayer{
		Title: metadata.Set("Debaser"),
	}); err != nil {
		t.Fatalf("SetSongLayer(user) error: %v", err)
	}
	if err := w.SetTrackLayer(ctx, trkID, "user", metadata.TrackLayer{
		Title:  metadata.Set("Debaser"),
		Genres: metadata.Set([]string{"Noise Pop"}),
	}); err != nil {
		t.Fatalf("SetTrackLayer(user) error: %v", err)
	}

	// Verify user overrides and explicit clears took effect.
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT title, release_year, genres_json FROM albums WHERE id = ?`, albID).Scan(&albTitle, &albYear, &albGenres); err != nil {
		t.Fatalf("query album after user layer: %v", err)
	}
	if albTitle != "Doolittle" || albYear.Valid || albGenres != `[]` {
		t.Errorf("after user layer album = (%q, %+v, %q), want (Doolittle, NULL, [])", albTitle, albYear, albGenres)
	}

	var varTitle string
	var varEdition sql.NullString
	var varYear sql.NullInt64
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT title, edition, release_year FROM album_variants WHERE id = ?`, varID).Scan(&varTitle, &varEdition, &varYear); err != nil {
		t.Fatalf("query variant after user layer: %v", err)
	}
	if varTitle != "Doolittle" || !varEdition.Valid || varEdition.String != "2008 MFSL Hybrid SACD" || !varYear.Valid || varYear.Int64 != 1989 {
		t.Errorf("after user layer variant = (%q, %+v, %+v)", varTitle, varEdition, varYear)
	}

	// 2. Re-scan file with updated tags: user overrides and clears MUST survive!
	rescan := initial
	rescan.SizeBytes = 1200
	rescan.MtimeNs = 200
	rescan.Title = "01 - Debaser (Updated File Tag)"
	rescan.AlbumTitle = "Doolittle (Updated File Tag)"
	rescan.ReleaseYear = 1990
	rescan.Genres = []string{"Rock"}
	if err := w.IngestFile(ctx, rescan); err != nil {
		t.Fatalf("IngestFile(rescan) error: %v", err)
	}

	if err := cueDB.Read.QueryRowContext(ctx, `SELECT title, release_year, genres_json FROM albums WHERE id = ?`, albID).Scan(&albTitle, &albYear, &albGenres); err != nil {
		t.Fatalf("query album after rescan: %v", err)
	}
	if albTitle != "Doolittle" || albYear.Valid || albGenres != `[]` {
		t.Errorf("after rescan album = (%q, %+v, %q), want user overrides/clears preserved", albTitle, albYear, albGenres)
	}
	// Variant release_year was unset in user layer, so file rescan update (1990) should fall through!
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT title, edition, release_year FROM album_variants WHERE id = ?`, varID).Scan(&varTitle, &varEdition, &varYear); err != nil {
		t.Fatalf("query variant after rescan: %v", err)
	}
	if varTitle != "Doolittle" || !varEdition.Valid || varEdition.String != "2008 MFSL Hybrid SACD" || !varYear.Valid || varYear.Int64 != 1990 {
		t.Errorf("after rescan variant = (%q, %+v, %+v), want fallthrough release_year=1990", varTitle, varEdition, varYear)
	}

	var trkTitle, trkGenres string
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT title, genres_json FROM tracks WHERE id = ?`, trkID).Scan(&trkTitle, &trkGenres); err != nil {
		t.Fatalf("query track after rescan: %v", err)
	}
	if trkTitle != "Debaser" || trkGenres != `["Noise Pop"]` {
		t.Errorf("after rescan track = (%q, %q), want (Debaser, [\"Noise Pop\"])", trkTitle, trkGenres)
	}

	// 3. RecomputeAll with reversed priority ["file", "user"] flips materialized rows without re-scanning.
	if err := w.RecomputeAll(ctx, []string{"file", "user"}); err != nil {
		t.Fatalf("RecomputeAll(file > user) error: %v", err)
	}

	if err := cueDB.Read.QueryRowContext(ctx, `SELECT title, release_year, genres_json FROM albums WHERE id = ?`, albID).Scan(&albTitle, &albYear, &albGenres); err != nil {
		t.Fatalf("query album after reversed priority: %v", err)
	}
	if albTitle != "Doolittle (Updated File Tag)" || !albYear.Valid || albYear.Int64 != 1990 || albGenres != `["Rock"]` {
		t.Errorf("after reversed priority album = (%q, %+v, %q), want file values", albTitle, albYear, albGenres)
	}
	// Edition is only set in user layer, so it still falls through under ["file", "user"].
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT edition FROM album_variants WHERE id = ?`, varID).Scan(&varEdition); err != nil {
		t.Fatalf("query variant edition after reversed priority: %v", err)
	}
	if !varEdition.Valid || varEdition.String != "2008 MFSL Hybrid SACD" {
		t.Errorf("after reversed priority variant edition = %+v, want 2008 MFSL Hybrid SACD", varEdition)
	}
	// app_meta["layer_priority"] should reflect the applied priority.
	var storedPriority string
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT value FROM app_meta WHERE key = 'layer_priority'`).Scan(&storedPriority); err != nil {
		t.Fatalf("query app_meta layer_priority: %v", err)
	}
	if storedPriority != `["file","user"]` {
		t.Errorf("app_meta[layer_priority] = %q, want [\"file\",\"user\"]", storedPriority)
	}

	// 4. Switch back to ["user", "file"], then delete user layers -> restores file values immediately.
	if err := w.RecomputeAll(ctx, []string{"user", "file"}); err != nil {
		t.Fatalf("RecomputeAll(user > file) error: %v", err)
	}
	if err := w.DeleteAlbumLayer(ctx, albID, "user"); err != nil {
		t.Fatalf("DeleteAlbumLayer(user) error: %v", err)
	}
	if err := w.DeleteAlbumVariantLayer(ctx, varID, "user"); err != nil {
		t.Fatalf("DeleteAlbumVariantLayer(user) error: %v", err)
	}
	if err := w.DeleteSongLayer(ctx, sngID, "user"); err != nil {
		t.Fatalf("DeleteSongLayer(user) error: %v", err)
	}
	if err := w.DeleteTrackLayer(ctx, trkID, "user"); err != nil {
		t.Fatalf("DeleteTrackLayer(user) error: %v", err)
	}

	if err := cueDB.Read.QueryRowContext(ctx, `SELECT title, release_year, genres_json FROM albums WHERE id = ?`, albID).Scan(&albTitle, &albYear, &albGenres); err != nil {
		t.Fatalf("query album after delete user layer: %v", err)
	}
	if albTitle != "Doolittle (Updated File Tag)" || !albYear.Valid || albYear.Int64 != 1990 || albGenres != `["Rock"]` {
		t.Errorf("after delete user layer album = (%q, %+v, %q), want file values restored", albTitle, albYear, albGenres)
	}
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT edition FROM album_variants WHERE id = ?`, varID).Scan(&varEdition); err != nil {
		t.Fatalf("query variant edition after delete user layer: %v", err)
	}
	if varEdition.Valid {
		t.Errorf("after delete user layer variant edition = %+v, want NULL", varEdition)
	}

	// 5. Validation rejects clearing required fields.
	if err := w.SetAlbumLayer(ctx, albID, "user", metadata.AlbumLayer{Title: metadata.Clear[string]()}); !errors.Is(err, metadata.ErrInvalidLayer) {
		t.Errorf("SetAlbumLayer(clear title) = %v, want ErrInvalidLayer", err)
	}
	if err := w.SetTrackLayer(ctx, trkID, "user", metadata.TrackLayer{DiscNumber: metadata.Clear[int64]()}); !errors.Is(err, metadata.ErrInvalidLayer) {
		t.Errorf("SetTrackLayer(clear disc_number) = %v, want ErrInvalidLayer", err)
	}
}

func TestWriterRecomputeAllPreservesZeroLayerEntitiesDefensively(t *testing.T) {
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

	// Seed a legacy pre-layer album directly with zero rows in album_layers.
	gen := database.NewIDGenerator()
	legacyAlbID, _ := gen.NewAlbumID()
	now := database.NowTimestamp().String()
	if _, err := cueDB.Write.ExecContext(
		ctx,
		`INSERT INTO albums (id, title, release_year, genres_json, created_at, updated_at) VALUES (?, 'Legacy Album', 1977, '["Punk"]', ?, ?)`,
		legacyAlbID, now, now,
	); err != nil {
		t.Fatalf("seed legacy album: %v", err)
	}

	w := writer.New(cueDB.Write, gen, []string{"user", "file"}, 16)
	w.Start()
	defer func() { _ = w.Close() }()

	if err := w.RecomputeAll(ctx, []string{"file", "user"}); err != nil {
		t.Fatalf("RecomputeAll() error: %v", err)
	}

	var gotTitle, gotGenres string
	var gotYear sql.NullInt64
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT title, release_year, genres_json FROM albums WHERE id = ?`, legacyAlbID).Scan(&gotTitle, &gotYear, &gotGenres); err != nil {
		t.Fatalf("query legacy album: %v", err)
	}
	if gotTitle != "Legacy Album" || !gotYear.Valid || gotYear.Int64 != 1977 || gotGenres != `["Punk"]` {
		t.Errorf("legacy album after RecomputeAll = (%q, %+v, %q), want preserved values", gotTitle, gotYear, gotGenres)
	}
}

func TestSyncLayerPriorityDetectsStartupChanges(t *testing.T) {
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

	w := writer.New(cueDB.Write, database.NewIDGenerator(), []string{"user", "file"}, 16)
	w.Start()
	defer func() { _ = w.Close() }()

	// First startup: app_meta["layer_priority"] absent -> syncs and persists.
	changed, err := writer.SyncLayerPriority(ctx, cueDB.Read, w, []string{"user", "file"})
	if err != nil {
		t.Fatalf("first SyncLayerPriority() error: %v", err)
	}
	if !changed {
		t.Error("first SyncLayerPriority() = false, want true")
	}

	// Second startup with unchanged priority -> no-op.
	changed, err = writer.SyncLayerPriority(ctx, cueDB.Read, w, []string{"user", "file"})
	if err != nil {
		t.Fatalf("second SyncLayerPriority() error: %v", err)
	}
	if changed {
		t.Error("second SyncLayerPriority() = true, want false")
	}

	// Seed a file + user override, then simulate restart with reversed priority.
	if err := w.SyncLibrary(ctx, "main", "/media/music"); err != nil {
		t.Fatalf("SyncLibrary() error: %v", err)
	}
	if err := w.IngestFile(ctx, scanner.FileObservation{
		LibraryID:   "main",
		RelPath:     "a/01.flac",
		Title:       "File Track",
		AlbumTitle:  "File Album",
		DiscNumber:  1,
		TrackNumber: 1,
		Format:      "FLAC",
	}); err != nil {
		t.Fatalf("IngestFile() error: %v", err)
	}
	var albID string
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT id FROM albums LIMIT 1`).Scan(&albID); err != nil {
		t.Fatalf("lookup album: %v", err)
	}
	if err := w.SetAlbumLayer(ctx, albID, "user", metadata.AlbumLayer{
		Title: metadata.Set("User Album"),
	}); err != nil {
		t.Fatalf("SetAlbumLayer() error: %v", err)
	}

	// Startup with reversed priority detects drift and recomputes without re-scanning.
	changed, err = writer.SyncLayerPriority(ctx, cueDB.Read, w, []string{"file", "user"})
	if err != nil {
		t.Fatalf("third SyncLayerPriority() error: %v", err)
	}
	if !changed {
		t.Error("third SyncLayerPriority() = false, want true")
	}

	var gotTitle string
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT title FROM albums WHERE id = ?`, albID).Scan(&gotTitle); err != nil {
		t.Fatalf("query album title: %v", err)
	}
	if gotTitle != "File Album" {
		t.Errorf("album title after priority change = %q, want File Album", gotTitle)
	}
}

func TestWriterMultiTrackAlbumFileLayerAggregation(t *testing.T) {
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

	w := writer.New(cueDB.Write, database.NewIDGenerator(), []string{"user", "file"}, 32)
	w.Start()
	defer func() { _ = w.Close() }()

	if err := w.SyncLibrary(ctx, "main", "/media/music"); err != nil {
		t.Fatalf("SyncLibrary() error: %v", err)
	}

	batch := []scanner.FileObservation{
		{
			LibraryID:   "main",
			RelPath:     "band/record/01_open.flac",
			SizeBytes:   1000,
			MtimeNs:     100,
			Title:       "Opener",
			AlbumTitle:  "Shared Record",
			DiscNumber:  1,
			TrackNumber: 1,
			DurationMs:  180000,
			ReleaseYear: 2023,
			Genres:      []string{"Indie", "Pop"},
			Format:      "FLAC",
		},
		{
			LibraryID:   "main",
			RelPath:     "band/record/02_mid.flac",
			SizeBytes:   1100,
			MtimeNs:     100,
			Title:       "Middle",
			AlbumTitle:  "Shared Record",
			DiscNumber:  1,
			TrackNumber: 2,
			DurationMs:  200000,
			Genres:      []string{"Rock", "pop"},
			Format:      "FLAC",
		},
		{
			LibraryID:   "main",
			RelPath:     "band/record/03_bonus.flac",
			SizeBytes:   1200,
			MtimeNs:     100,
			Title:       "Bonus Cut",
			AlbumTitle:  "Shared Record",
			DiscNumber:  1,
			TrackNumber: 3,
			DurationMs:  150000,
			Format:      "FLAC",
		},
	}
	if err := w.IngestFiles(ctx, batch); err != nil {
		t.Fatalf("IngestFiles(batch) error: %v", err)
	}

	assertSharedAlbum := func(wantYear sql.NullInt64, wantGenres string) {
		t.Helper()
		var gotYear sql.NullInt64
		var gotGenres string
		if err := cueDB.Read.QueryRowContext(
			ctx,
			`SELECT release_year, genres_json FROM albums WHERE title = 'Shared Record'`,
		).Scan(&gotYear, &gotGenres); err != nil {
			t.Fatalf("query shared album: %v", err)
		}
		if gotYear != wantYear || gotGenres != wantGenres {
			t.Errorf("shared album = (%+v, %q), want (%+v, %q)", gotYear, gotGenres, wantYear, wantGenres)
		}

		var varYear sql.NullInt64
		if err := cueDB.Read.QueryRowContext(
			ctx,
			`SELECT release_year FROM album_variants WHERE title = 'Shared Record'`,
		).Scan(&varYear); err != nil {
			t.Fatalf("query shared variant: %v", err)
		}
		if varYear != wantYear {
			t.Errorf("shared variant release_year = %+v, want %+v", varYear, wantYear)
		}
	}

	// 1. Initial multi-track batch aggregates ReleaseYear=2023 and unioned deduplicated genres.
	assertSharedAlbum(sql.NullInt64{Int64: 2023, Valid: true}, `["Indie","Pop","Rock"]`)

	// 2. Incremental single-track rescan of Track 3 (which has neither DATE nor GENRE) preserves album year and genres.
	track3Updated := batch[2]
	track3Updated.SizeBytes = 1250
	track3Updated.MtimeNs = 200
	if err := w.IngestFile(ctx, track3Updated); err != nil {
		t.Fatalf("IngestFile(track3Updated) error: %v", err)
	}
	assertSharedAlbum(sql.NullInt64{Int64: 2023, Valid: true}, `["Indie","Pop","Rock"]`)

	// 3. Updating Track 1 to remove its genres recomputes album genres from remaining tracks.
	track1Updated := batch[0]
	track1Updated.MtimeNs = 300
	track1Updated.Genres = nil
	if err := w.IngestFile(ctx, track1Updated); err != nil {
		t.Fatalf("IngestFile(track1Updated) error: %v", err)
	}
	assertSharedAlbum(sql.NullInt64{Int64: 2023, Valid: true}, `["Rock","pop"]`)

	// 4. Single-track album removing DATE and GENRE clears them cleanly on rescan.
	solo := scanner.FileObservation{
		LibraryID:   "main",
		RelPath:     "solo/single/01_only.flac",
		SizeBytes:   800,
		MtimeNs:     100,
		Title:       "Only Track",
		AlbumTitle:  "Solo Single",
		DiscNumber:  1,
		TrackNumber: 1,
		ReleaseYear: 1995,
		Genres:      []string{"Ambient"},
		Format:      "FLAC",
	}
	if err := w.IngestFile(ctx, solo); err != nil {
		t.Fatalf("IngestFile(solo) error: %v", err)
	}
	soloCleared := solo
	soloCleared.MtimeNs = 200
	soloCleared.ReleaseYear = 0
	soloCleared.Genres = nil
	if err := w.IngestFile(ctx, soloCleared); err != nil {
		t.Fatalf("IngestFile(soloCleared) error: %v", err)
	}

	var soloYear sql.NullInt64
	var soloGenres string
	if err := cueDB.Read.QueryRowContext(
		ctx,
		`SELECT release_year, genres_json FROM albums WHERE title = 'Solo Single'`,
	).Scan(&soloYear, &soloGenres); err != nil {
		t.Fatalf("query solo album: %v", err)
	}
	if soloYear.Valid || soloGenres != `[]` {
		t.Errorf("solo album after tag removal = (%+v, %q), want (NULL, [])", soloYear, soloGenres)
	}
}

func TestWriterDeleteNonExistentLayerIsNoOp(t *testing.T) {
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

	gen := database.NewIDGenerator()
	albID, _ := gen.NewAlbumID()
	varID, _ := gen.NewAlbumVariantID()
	sngID, _ := gen.NewSongID()
	trkID, _ := gen.NewTrackID()
	now := database.NowTimestamp().String()

	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO albums (id, title, release_year, genres_json, created_at, updated_at) VALUES (?, 'Legacy Album', 1977, '["Punk"]', ?, ?)`,
		albID, now, now,
	); err != nil {
		t.Fatalf("seed album: %v", err)
	}
	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO album_variants (id, album_id, title, edition, release_year, created_at, updated_at) VALUES (?, ?, 'Legacy Album', 'Original', 1977, ?, ?)`,
		varID, albID, now, now,
	); err != nil {
		t.Fatalf("seed variant: %v", err)
	}
	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO songs (id, title, created_at, updated_at) VALUES (?, 'Legacy Song', ?, ?)`,
		sngID, now, now,
	); err != nil {
		t.Fatalf("seed song: %v", err)
	}
	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO tracks (id, album_variant_id, song_id, title, disc_number, track_number, duration_ms, genres_json, created_at, updated_at)
		 VALUES (?, ?, ?, 'Legacy Song', 1, 1, 120000, '["Punk"]', ?, ?)`,
		trkID, varID, sngID, now, now,
	); err != nil {
		t.Fatalf("seed track: %v", err)
	}

	w := writer.New(cueDB.Write, gen, []string{"user", "file"}, 16)
	w.Start()
	defer func() { _ = w.Close() }()

	if err := w.DeleteAlbumLayer(ctx, albID, "user"); err != nil {
		t.Fatalf("DeleteAlbumLayer(missing) error: %v", err)
	}
	if err := w.DeleteAlbumVariantLayer(ctx, varID, "user"); err != nil {
		t.Fatalf("DeleteAlbumVariantLayer(missing) error: %v", err)
	}
	if err := w.DeleteSongLayer(ctx, sngID, "user"); err != nil {
		t.Fatalf("DeleteSongLayer(missing) error: %v", err)
	}
	if err := w.DeleteTrackLayer(ctx, trkID, "user"); err != nil {
		t.Fatalf("DeleteTrackLayer(missing) error: %v", err)
	}

	var albYear sql.NullInt64
	var albGenres string
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT release_year, genres_json FROM albums WHERE id = ?`, albID).Scan(&albYear, &albGenres); err != nil {
		t.Fatalf("query album: %v", err)
	}
	if !albYear.Valid || albYear.Int64 != 1977 || albGenres != `["Punk"]` {
		t.Errorf("album mutated by no-op delete: (%+v, %q)", albYear, albGenres)
	}

	var varEdition sql.NullString
	var varYear sql.NullInt64
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT edition, release_year FROM album_variants WHERE id = ?`, varID).Scan(&varEdition, &varYear); err != nil {
		t.Fatalf("query variant: %v", err)
	}
	if !varEdition.Valid || varEdition.String != "Original" || !varYear.Valid || varYear.Int64 != 1977 {
		t.Errorf("variant mutated by no-op delete: (%+v, %+v)", varEdition, varYear)
	}

	var trkGenres string
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT genres_json FROM tracks WHERE id = ?`, trkID).Scan(&trkGenres); err != nil {
		t.Fatalf("query track: %v", err)
	}
	if trkGenres != `["Punk"]` {
		t.Errorf("track mutated by no-op delete: %q", trkGenres)
	}
}

func TestWriterCreditsMaterializationOverridesClearsAndRecompute(t *testing.T) {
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

	w := writer.New(cueDB.Write, database.NewIDGenerator(), []string{"user", "file"}, 32)
	w.Start()
	defer func() { _ = w.Close() }()

	if err := w.SyncLibrary(ctx, "main", "/media/music"); err != nil {
		t.Fatalf("SyncLibrary() error: %v", err)
	}

	batch := []scanner.FileObservation{
		{
			LibraryID:   "main",
			RelPath:     "frank/blonde/01_nikes.flac",
			SizeBytes:   1000,
			MtimeNs:     100,
			Title:       "Nikes",
			AlbumTitle:  "Blonde",
			DiscNumber:  1,
			TrackNumber: 1,
			DurationMs:  314000,
			Format:      "FLAC",
			Credits: []credits.RawCredit{
				{ArtistName: "Frank Ocean", Role: credits.RolePrimary, Position: 0},
				{ArtistName: "Malay", Role: credits.RoleProducer, Position: 1},
			},
		},
		{
			LibraryID:   "main",
			RelPath:     "frank/blonde/09_solo_reprise.flac",
			SizeBytes:   900,
			MtimeNs:     100,
			Title:       "Solo (Reprise)",
			AlbumTitle:  "Blonde",
			DiscNumber:  1,
			TrackNumber: 9,
			DurationMs:  78000,
			Format:      "FLAC",
			Credits: []credits.RawCredit{
				{ArtistName: "André 3000", Role: credits.RoleGuest, Position: 0},
			},
		},
		{
			LibraryID:   "main",
			RelPath:     "frank/blonde/10_nights.flac",
			SizeBytes:   1100,
			MtimeNs:     100,
			Title:       "Nights",
			AlbumTitle:  "Blonde",
			DiscNumber:  1,
			TrackNumber: 10,
			DurationMs:  307000,
			Format:      "FLAC",
			Credits: []credits.RawCredit{
				{ArtistName: "frank ocean", Role: credits.RolePrimary, Position: 0},
			},
		},
	}
	if err := w.IngestFiles(ctx, batch); err != nil {
		t.Fatalf("IngestFiles() error: %v", err)
	}

	// Only 3 distinct artists should exist ("Frank Ocean" deduped case-insensitively, "Malay", "André 3000").
	var artistCount int
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM artists`).Scan(&artistCount); err != nil {
		t.Fatalf("count artists: %v", err)
	}
	if artistCount != 3 {
		t.Fatalf("COUNT(artists) = %d, want 3", artistCount)
	}

	type creditRow struct {
		artistName string
		role       string
		position   int
	}
	loadTrackCredits := func(trackID string) []creditRow {
		t.Helper()
		rows, err := cueDB.Read.QueryContext(ctx, `
			SELECT a.name, tc.role, tc.position
			FROM track_credits tc
			JOIN artists a ON a.id = tc.artist_id
			WHERE tc.track_id = ?
			ORDER BY tc.position ASC, tc.artist_id ASC
		`, trackID)
		if err != nil {
			t.Fatalf("query track_credits(%s): %v", trackID, err)
		}
		defer func() { _ = rows.Close() }()
		var out []creditRow
		for rows.Next() {
			var r creditRow
			if err := rows.Scan(&r.artistName, &r.role, &r.position); err != nil {
				t.Fatalf("scan creditRow: %v", err)
			}
			out = append(out, r)
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("iterate track_credits(%s): %v", trackID, err)
		}
		return out
	}

	var nikesID, soloID, frankID, andreID string
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT id FROM tracks WHERE title = 'Nikes'`).Scan(&nikesID); err != nil {
		t.Fatalf("lookup Nikes track: %v", err)
	}
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT id FROM tracks WHERE title = 'Solo (Reprise)'`).Scan(&soloID); err != nil {
		t.Fatalf("lookup Solo (Reprise) track: %v", err)
	}
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT id FROM artists WHERE normalized_name = 'frank ocean'`).Scan(&frankID); err != nil {
		t.Fatalf("lookup Frank Ocean: %v", err)
	}
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT id FROM artists WHERE normalized_name = 'andré 3000'`).Scan(&andreID); err != nil {
		t.Fatalf("lookup André 3000: %v", err)
	}

	wantNikes := []creditRow{
		{artistName: "Frank Ocean", role: "primary", position: 0},
		{artistName: "Malay", role: "producer", position: 1},
	}
	if got := loadTrackCredits(nikesID); !reflect.DeepEqual(got, wantNikes) {
		t.Errorf("initial Nikes credits = %+v, want %+v", got, wantNikes)
	}
	wantSolo := []creditRow{
		{artistName: "André 3000", role: "guest", position: 0},
	}
	if got := loadTrackCredits(soloID); !reflect.DeepEqual(got, wantSolo) {
		t.Errorf("initial Solo credits = %+v, want %+v", got, wantSolo)
	}

	// 1. User layer overrides Nikes credits; re-scan with different file tags preserves user override.
	if err := w.SetTrackLayer(ctx, nikesID, "user", metadata.TrackLayer{
		Credits: metadata.Set([]credits.Entry{
			{ArtistID: frankID, Role: credits.RolePrimary, Position: 0},
			{ArtistID: andreID, Role: credits.RoleFeatured, Position: 1},
		}),
	}); err != nil {
		t.Fatalf("SetTrackLayer(user override) error: %v", err)
	}

	wantOverride := []creditRow{
		{artistName: "Frank Ocean", role: "primary", position: 0},
		{artistName: "André 3000", role: "featured", position: 1},
	}
	if got := loadTrackCredits(nikesID); !reflect.DeepEqual(got, wantOverride) {
		t.Errorf("overridden Nikes credits = %+v, want %+v", got, wantOverride)
	}

	rescan := batch[0]
	rescan.MtimeNs = 200
	rescan.Credits = []credits.RawCredit{
		{ArtistName: "Frank Ocean", Role: credits.RolePrimary, Position: 0},
	}
	if err := w.IngestFile(ctx, rescan); err != nil {
		t.Fatalf("rescan Nikes error: %v", err)
	}
	if got := loadTrackCredits(nikesID); !reflect.DeepEqual(got, wantOverride) {
		t.Errorf("Nikes credits after rescan = %+v, want user override preserved %+v", got, wantOverride)
	}

	// 2. Explicit clear in user layer wipes track_credits while file layer stays intact underneath.
	if err := w.SetTrackLayer(ctx, nikesID, "user", metadata.TrackLayer{
		Credits: metadata.Clear[[]credits.Entry](),
	}); err != nil {
		t.Fatalf("SetTrackLayer(user clear) error: %v", err)
	}
	if got := loadTrackCredits(nikesID); len(got) != 0 {
		t.Errorf("Nikes credits after explicit clear = %+v, want empty", got)
	}

	// 3. RecomputeAll with file > user re-materializes track_credits from file layer.
	if err := w.RecomputeAll(ctx, []string{"file", "user"}); err != nil {
		t.Fatalf("RecomputeAll(file > user) error: %v", err)
	}
	wantFileAfterRescan := []creditRow{
		{artistName: "Frank Ocean", role: "primary", position: 0},
	}
	if got := loadTrackCredits(nikesID); !reflect.DeepEqual(got, wantFileAfterRescan) {
		t.Errorf("Nikes credits after RecomputeAll(file > user) = %+v, want %+v", got, wantFileAfterRescan)
	}

	// 4. Switch back to user > file (cleared again), then delete user layer -> restores file credits.
	if err := w.RecomputeAll(ctx, []string{"user", "file"}); err != nil {
		t.Fatalf("RecomputeAll(user > file) error: %v", err)
	}
	if got := loadTrackCredits(nikesID); len(got) != 0 {
		t.Errorf("Nikes credits after RecomputeAll(user > file) = %+v, want empty", got)
	}
	if err := w.DeleteTrackLayer(ctx, nikesID, "user"); err != nil {
		t.Fatalf("DeleteTrackLayer(user) error: %v", err)
	}
	if got := loadTrackCredits(nikesID); !reflect.DeepEqual(got, wantFileAfterRescan) {
		t.Errorf("Nikes credits after DeleteTrackLayer = %+v, want %+v", got, wantFileAfterRescan)
	}

	// 5. Invalid credits rejected before write.
	err = w.SetTrackLayer(ctx, nikesID, "user", metadata.TrackLayer{
		Credits: metadata.Set([]credits.Entry{
			{ArtistID: frankID, Role: credits.RolePrimary, Position: 0},
			{ArtistID: andreID, Role: credits.RoleGuest, Position: 1},
		}),
	})
	if !errors.Is(err, metadata.ErrInvalidLayer) || !errors.Is(err, credits.ErrInvalidCredit) {
		t.Errorf("SetTrackLayer(primary+guest) = %v, want ErrInvalidLayer + ErrInvalidCredit", err)
	}
}

func TestWriterArtistGraphOperations(t *testing.T) {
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

	w := writer.New(cueDB.Write, database.NewIDGenerator(), metadata.DefaultLayerPriority(), 16)
	w.Start()
	defer func() { _ = w.Close() }()

	charlesID, err := w.CreateArtist(ctx, "Charles Thompson", "Thompson, Charles", credits.KindPerson)
	if err != nil {
		t.Fatalf("CreateArtist(Charles Thompson) error: %v", err)
	}
	frankBlackID, err := w.CreateArtist(ctx, "Frank Black", "", credits.KindUnknown)
	if err != nil {
		t.Fatalf("CreateArtist(Frank Black) error: %v", err)
	}
	pixiesID, err := w.CreateArtist(ctx, "Pixies", "", credits.KindGroup)
	if err != nil {
		t.Fatalf("CreateArtist(Pixies) error: %v", err)
	}

	if err := w.SetArtistKind(ctx, frankBlackID, credits.KindPersona); err != nil {
		t.Fatalf("SetArtistKind() error: %v", err)
	}

	var kind string
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT kind FROM artists WHERE id = ?`, frankBlackID).Scan(&kind); err != nil {
		t.Fatalf("query artist kind: %v", err)
	}
	if kind != "persona" {
		t.Errorf("Frank Black kind = %q, want persona", kind)
	}

	if err := w.UpsertArtistRelation(ctx, charlesID, frankBlackID, credits.RelationPersona); err != nil {
		t.Fatalf("UpsertArtistRelation(persona) error: %v", err)
	}
	// Repeat upsert is idempotent.
	if err := w.UpsertArtistRelation(ctx, charlesID, frankBlackID, credits.RelationPersona); err != nil {
		t.Fatalf("repeat UpsertArtistRelation(persona) error: %v", err)
	}
	if err := w.UpsertArtistRelation(ctx, charlesID, pixiesID, credits.RelationMember); err != nil {
		t.Fatalf("UpsertArtistRelation(member) error: %v", err)
	}

	var relCount int
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM artist_relations`).Scan(&relCount); err != nil {
		t.Fatalf("count artist_relations: %v", err)
	}
	if relCount != 2 {
		t.Errorf("COUNT(artist_relations) = %d, want 2", relCount)
	}

	if err := w.DeleteArtistRelation(ctx, charlesID, pixiesID, credits.RelationMember); err != nil {
		t.Fatalf("DeleteArtistRelation() error: %v", err)
	}
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM artist_relations`).Scan(&relCount); err != nil {
		t.Fatalf("count artist_relations after delete: %v", err)
	}
	if relCount != 1 {
		t.Errorf("COUNT(artist_relations) after delete = %d, want 1", relCount)
	}

	// Reject self-relation, invalid kind, invalid relation.
	if err := w.UpsertArtistRelation(ctx, charlesID, charlesID, credits.RelationMember); !errors.Is(err, credits.ErrInvalidRelation) {
		t.Errorf("self relation error = %v, want ErrInvalidRelation", err)
	}
	if err := w.UpsertArtistRelation(ctx, charlesID, pixiesID, credits.RelationType("friend")); !errors.Is(err, credits.ErrInvalidRelation) {
		t.Errorf("invalid relation error = %v, want ErrInvalidRelation", err)
	}
	if err := w.SetArtistKind(ctx, charlesID, credits.ArtistKind("label")); !errors.Is(err, credits.ErrInvalidArtist) {
		t.Errorf("invalid kind error = %v, want ErrInvalidArtist", err)
	}
}
