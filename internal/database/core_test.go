package database_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/santiagosayshey/cue/internal/database"
)

func TestIDGeneratorPrefixesAndMonotonicity(t *testing.T) {
	t.Parallel()

	fixed := time.Date(2026, 12, 28, 16, 0, 0, 123_000_000, time.UTC)
	gen := database.NewIDGeneratorWithClock(func() time.Time { return fixed })

	cases := []struct {
		name   string
		prefix string
		fn     func() (string, error)
	}{
		{name: "album", prefix: database.PrefixAlbum, fn: gen.NewAlbumID},
		{name: "album_variant", prefix: database.PrefixAlbumVariant, fn: gen.NewAlbumVariantID},
		{name: "song", prefix: database.PrefixSong, fn: gen.NewSongID},
		{name: "track", prefix: database.PrefixTrack, fn: gen.NewTrackID},
		{name: "media_file", prefix: database.PrefixMediaFile, fn: gen.NewMediaFileID},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id1, err := tc.fn()
			if err != nil {
				t.Fatalf("first %s ID error: %v", tc.name, err)
			}
			id2, err := tc.fn()
			if err != nil {
				t.Fatalf("second %s ID error: %v", tc.name, err)
			}

			if !strings.HasPrefix(id1, tc.prefix) {
				t.Errorf("id1 = %q, want prefix %q", id1, tc.prefix)
			}
			if len(id1) != 30 {
				t.Errorf("len(id1) = %d, want 30 (%q)", len(id1), id1)
			}
			if id1 >= id2 {
				t.Errorf("expected monotonic order %q < %q within same millisecond", id1, id2)
			}
		})
	}
}

func TestTimestampFormatParseAndSort(t *testing.T) {
	t.Parallel()

	loc := time.FixedZone("UTC+2", 2*3600)
	t1 := database.NewTimestamp(time.Date(2026, 5, 1, 12, 0, 0, 5_999_999, loc))
	t2 := database.NewTimestamp(time.Date(2026, 5, 1, 10, 0, 0, 6_000_000, time.UTC))

	want1 := "2026-05-01T10:00:00.005Z"
	want2 := "2026-05-01T10:00:00.006Z"

	if t1.String() != want1 {
		t.Errorf("t1.String() = %q, want %q", t1.String(), want1)
	}
	if t2.String() != want2 {
		t.Errorf("t2.String() = %q, want %q", t2.String(), want2)
	}
	if t1.String() >= t2.String() {
		t.Errorf("expected lexicographical sort %q < %q", t1.String(), t2.String())
	}

	val, err := t1.Value()
	if err != nil {
		t.Fatalf("t1.Value() error: %v", err)
	}
	strVal, ok := val.(string)
	if !ok || strVal != want1 {
		t.Fatalf("t1.Value() = %#v, want %q", val, want1)
	}

	var scanned database.Timestamp
	if err := scanned.Scan(strVal); err != nil {
		t.Fatalf("Scan(%q) error: %v", strVal, err)
	}
	if scanned.String() != want1 {
		t.Errorf("scanned.String() = %q, want %q", scanned.String(), want1)
	}

	var scannedBytes database.Timestamp
	if err := scannedBytes.Scan([]byte(want2)); err != nil {
		t.Fatalf("Scan([]byte(%q)) error: %v", want2, err)
	}
	if scannedBytes.String() != want2 {
		t.Errorf("scannedBytes.String() = %q, want %q", scannedBytes.String(), want2)
	}

	invalidInputs := []string{
		"",
		"2026-05-01 10:00:00",
		"2026-05-01T10:00:00Z",
		"2026-05-01T10:00:00.005+02:00",
		"not-a-timestamp",
	}
	for _, raw := range invalidInputs {
		if _, err := database.ParseTimestamp(raw); err == nil {
			t.Errorf("ParseTimestamp(%q) expected error, got nil", raw)
		}
	}

	var zero database.Timestamp
	if _, err := zero.Value(); err == nil {
		t.Error("zero Timestamp.Value() expected error, got nil")
	}
}

func TestOpenCueReadOnlyEnforcement(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "cue.db")
	logger := slog.New(slog.DiscardHandler)

	cueDB, err := database.OpenCue(ctx, dbPath)
	if err != nil {
		t.Fatalf("OpenCue() unexpected error: %v", err)
	}
	defer func() {
		if closeErr := cueDB.Close(); closeErr != nil {
			t.Errorf("cueDB.Close() error: %v", closeErr)
		}
	}()

	if err := database.Migrate(ctx, cueDB.Write, dbPath, filepath.Join(tmpDir, "backups"), logger); err != nil {
		t.Fatalf("Migrate() unexpected error: %v", err)
	}

	var queryOnly int
	if err := cueDB.Read.QueryRowContext(ctx, `PRAGMA query_only`).Scan(&queryOnly); err != nil {
		t.Fatalf("query PRAGMA query_only on Read: %v", err)
	}
	if queryOnly != 1 {
		t.Errorf("Read PRAGMA query_only = %d, want 1", queryOnly)
	}

	now := database.NowTimestamp().String()
	if _, err := cueDB.Read.ExecContext(
		ctx,
		`INSERT INTO libraries (id, root_path, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		"music", "/media/music", now, now,
	); err == nil {
		t.Fatal("expected Read DB to reject INSERT under PRAGMA query_only = ON")
	}

	if _, err := cueDB.Write.ExecContext(
		ctx,
		`INSERT INTO libraries (id, root_path, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		"music", "/media/music", now, now,
	); err != nil {
		t.Fatalf("Write DB INSERT failed: %v", err)
	}

	var rootPath string
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT root_path FROM libraries WHERE id = ?`, "music").Scan(&rootPath); err != nil {
		t.Fatalf("Read DB SELECT failed: %v", err)
	}
	if rootPath != "/media/music" {
		t.Errorf("root_path = %q, want %q", rootPath, "/media/music")
	}
}

func TestCoreSchemaConstraintsAndUpgradeFromMigration1(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "cue.db")
	backupDir := filepath.Join(tmpDir, "backups")
	logger := slog.New(slog.DiscardHandler)

	cueDB, err := database.OpenCue(ctx, dbPath)
	if err != nil {
		t.Fatalf("OpenCue() error: %v", err)
	}
	defer func() {
		if closeErr := cueDB.Close(); closeErr != nil {
			t.Errorf("cueDB.Close() error: %v", closeErr)
		}
	}()

	// Step 1: Apply only migration #1 (simulating an existing pre-v2 DB).
	mig1Bytes, err := os.ReadFile(filepath.Join("migrations", "20261228143222_init.sql"))
	if err != nil {
		t.Fatalf("read migration 1: %v", err)
	}
	v1FS := fstest.MapFS{
		"migrations/20261228143222_init.sql": &fstest.MapFile{Data: mig1Bytes},
	}
	if err := database.MigrateFS(ctx, cueDB.Write, dbPath, backupDir, v1FS, logger); err != nil {
		t.Fatalf("MigrateFS(v1) error: %v", err)
	}
	if _, err := cueDB.Write.ExecContext(ctx, `INSERT INTO app_meta (key, value) VALUES ('schema_test', 'v1')`); err != nil {
		t.Fatalf("seed app_meta: %v", err)
	}

	// Step 2: Upgrade using embedded migrations (applies migration #2 and creates VACUUM INTO backup).
	if err := database.Migrate(ctx, cueDB.Write, dbPath, backupDir, logger); err != nil {
		t.Fatalf("Migrate(upgrade) error: %v", err)
	}
	backups := listBackupFiles(t, backupDir)
	if len(backups) != 1 {
		t.Fatalf("expected 1 VACUUM INTO backup on migration #1 -> #2 upgrade, got %d", len(backups))
	}

	// Step 3: Verify STRICT and CHECK rejections on core tables.
	gen := database.NewIDGenerator()
	albID, _ := gen.NewAlbumID()
	varID, _ := gen.NewAlbumVariantID()
	sngID, _ := gen.NewSongID()
	trkID, _ := gen.NewTrackID()
	filID, _ := gen.NewMediaFileID()
	now := database.NowTimestamp().String()

	// Seed valid parent rows.
	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO libraries (id, root_path, created_at, updated_at) VALUES ('music', '/media', ?, ?)`, now, now,
	); err != nil {
		t.Fatalf("insert valid library: %v", err)
	}
	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO albums (id, title, created_at, updated_at) VALUES (?, 'Doolittle', ?, ?)`, albID, now, now,
	); err != nil {
		t.Fatalf("insert valid album: %v", err)
	}
	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO album_variants (id, album_id, title, created_at, updated_at) VALUES (?, ?, 'Doolittle', ?, ?)`, varID, albID, now, now,
	); err != nil {
		t.Fatalf("insert valid album_variant: %v", err)
	}
	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO songs (id, title, created_at, updated_at) VALUES (?, 'Debaser', ?, ?)`, sngID, now, now,
	); err != nil {
		t.Fatalf("insert valid song: %v", err)
	}
	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO tracks (id, album_variant_id, song_id, title, disc_number, track_number, duration_ms, created_at, updated_at)
		 VALUES (?, ?, ?, 'Debaser', 1, 1, 172000, ?, ?)`, trkID, varID, sngID, now, now,
	); err != nil {
		t.Fatalf("insert valid track: %v", err)
	}
	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO media_files (id, library_id, track_id, rel_path, size_bytes, mtime_ns, format, created_at, updated_at)
		 VALUES (?, 'music', ?, 'debaser.flac', 1024, 123456, 'FLAC', ?, ?)`, filID, trkID, now, now,
	); err != nil {
		t.Fatalf("insert valid media_file: %v", err)
	}

	badAlbID, _ := gen.NewAlbumID()
	badTrkID, _ := gen.NewTrackID()
	badFilID, _ := gen.NewMediaFileID()

	rejectCases := []struct {
		name  string
		query string
		args  []any
	}{
		{
			name:  "album wrong prefix",
			query: `INSERT INTO albums (id, title, created_at, updated_at) VALUES (?, 'Bad', ?, ?)`,
			args:  []any{strings.Replace(badAlbID, "alb_", "trk_", 1), now, now},
		},
		{
			name:  "album wrong length",
			query: `INSERT INTO albums (id, title, created_at, updated_at) VALUES ('alb_short', 'Bad', ?, ?)`,
			args:  []any{now, now},
		},
		{
			name:  "album blank title",
			query: `INSERT INTO albums (id, title, created_at, updated_at) VALUES (?, '   ', ?, ?)`,
			args:  []any{badAlbID, now, now},
		},
		{
			name:  "album bad timestamp format",
			query: `INSERT INTO albums (id, title, created_at, updated_at) VALUES (?, 'Bad TS', '2026-05-01 00:00:00', ?)`,
			args:  []any{badAlbID, now},
		},
		{
			name:  "track disc_number < 1",
			query: `INSERT INTO tracks (id, album_variant_id, song_id, title, disc_number, track_number, duration_ms, created_at, updated_at) VALUES (?, ?, ?, 'T', 0, 1, 100, ?, ?)`,
			args:  []any{badTrkID, varID, sngID, now, now},
		},
		{
			name:  "track negative duration",
			query: `INSERT INTO tracks (id, album_variant_id, song_id, title, disc_number, track_number, duration_ms, created_at, updated_at) VALUES (?, ?, ?, 'T', 1, 1, -1, ?, ?)`,
			args:  []any{badTrkID, varID, sngID, now, now},
		},
		{
			name:  "track STRICT type violation",
			query: `INSERT INTO tracks (id, album_variant_id, song_id, title, disc_number, track_number, duration_ms, created_at, updated_at) VALUES (?, ?, ?, 'T', 'one', 1, 100, ?, ?)`,
			args:  []any{badTrkID, varID, sngID, now, now},
		},
		{
			name:  "media_file duplicate library_id and rel_path",
			query: `INSERT INTO media_files (id, library_id, track_id, rel_path, size_bytes, mtime_ns, format, created_at, updated_at) VALUES (?, 'music', ?, 'debaser.flac', 2048, 999, 'FLAC', ?, ?)`,
			args:  []any{badFilID, trkID, now, now},
		},
		{
			name:  "media_file foreign key violation",
			query: `INSERT INTO media_files (id, library_id, track_id, rel_path, size_bytes, mtime_ns, format, created_at, updated_at) VALUES (?, 'missing_lib', ?, 'other.flac', 2048, 999, 'FLAC', ?, ?)`,
			args:  []any{badFilID, trkID, now, now},
		},
	}

	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := cueDB.Write.ExecContext(ctx, tc.query, tc.args...); err == nil {
				t.Errorf("%s: expected SQLite constraint error, got nil", tc.name)
			}
		})
	}
}

func TestMetadataLayersMigrationUpgradeConstraintsAndCascade(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "cue.db")
	backupDir := filepath.Join(tmpDir, "backups")
	logger := slog.New(slog.DiscardHandler)

	cueDB, err := database.OpenCue(ctx, dbPath)
	if err != nil {
		t.Fatalf("OpenCue() error: %v", err)
	}
	defer func() {
		if closeErr := cueDB.Close(); closeErr != nil {
			t.Errorf("cueDB.Close() error: %v", closeErr)
		}
	}()

	// Step 1: Apply only migrations #1 and #2, then seed existing rows with foreign keys.
	mig1Bytes, err := os.ReadFile(filepath.Join("migrations", "20261228143222_init.sql"))
	if err != nil {
		t.Fatalf("read migration 1: %v", err)
	}
	mig2Bytes, err := os.ReadFile(filepath.Join("migrations", "20261228155217_core_schema.sql"))
	if err != nil {
		t.Fatalf("read migration 2: %v", err)
	}
	v2FS := fstest.MapFS{
		"migrations/20261228143222_init.sql":        &fstest.MapFile{Data: mig1Bytes},
		"migrations/20261228155217_core_schema.sql": &fstest.MapFile{Data: mig2Bytes},
	}
	if err := database.MigrateFS(ctx, cueDB.Write, dbPath, backupDir, v2FS, logger); err != nil {
		t.Fatalf("MigrateFS(v1+v2) error: %v", err)
	}

	gen := database.NewIDGenerator()
	albID, _ := gen.NewAlbumID()
	varID, _ := gen.NewAlbumVariantID()
	sngID, _ := gen.NewSongID()
	trkID, _ := gen.NewTrackID()
	filID, _ := gen.NewMediaFileID()
	now := database.NowTimestamp().String()

	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO libraries (id, root_path, created_at, updated_at) VALUES ('music', '/media', ?, ?)`, now, now,
	); err != nil {
		t.Fatalf("seed library: %v", err)
	}
	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO albums (id, title, created_at, updated_at) VALUES (?, 'Doolittle', ?, ?)`, albID, now, now,
	); err != nil {
		t.Fatalf("seed album: %v", err)
	}
	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO album_variants (id, album_id, title, created_at, updated_at) VALUES (?, ?, 'Doolittle', ?, ?)`, varID, albID, now, now,
	); err != nil {
		t.Fatalf("seed variant: %v", err)
	}
	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO songs (id, title, created_at, updated_at) VALUES (?, 'Debaser', ?, ?)`, sngID, now, now,
	); err != nil {
		t.Fatalf("seed song: %v", err)
	}
	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO tracks (id, album_variant_id, song_id, title, disc_number, track_number, duration_ms, created_at, updated_at)
		 VALUES (?, ?, ?, 'Debaser', 1, 1, 172000, ?, ?)`, trkID, varID, sngID, now, now,
	); err != nil {
		t.Fatalf("seed track: %v", err)
	}
	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO media_files (id, library_id, track_id, rel_path, size_bytes, mtime_ns, format, created_at, updated_at)
		 VALUES (?, 'music', ?, 'debaser.flac', 1024, 123456, 'FLAC', ?, ?)`, filID, trkID, now, now,
	); err != nil {
		t.Fatalf("seed media_file: %v", err)
	}

	// Step 2: Upgrade to migration #3; verify pre-migration VACUUM INTO backup and preserved data.
	if err := database.Migrate(ctx, cueDB.Write, dbPath, backupDir, logger); err != nil {
		t.Fatalf("Migrate(upgrade #2 -> #3) error: %v", err)
	}
	backups := listBackupFiles(t, backupDir)
	if len(backups) != 1 {
		t.Fatalf("expected 1 VACUUM INTO backup on migration #2 -> #3 upgrade, got %d", len(backups))
	}

	var genresJSON string
	if err := cueDB.Read.QueryRowContext(ctx, `SELECT genres_json FROM albums WHERE id = ?`, albID).Scan(&genresJSON); err != nil {
		t.Fatalf("query upgraded album: %v", err)
	}
	if genresJSON != "[]" {
		t.Errorf("upgraded album genres_json = %q, want []", genresJSON)
	}

	// Step 3: Verify foreign_keys is still enabled on Write pool after migration #3.
	var fkEnabled int
	if err := cueDB.Write.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fkEnabled); err != nil {
		t.Fatalf("query PRAGMA foreign_keys: %v", err)
	}
	if fkEnabled != 1 {
		t.Errorf("PRAGMA foreign_keys after migration = %d, want 1", fkEnabled)
	}

	// Step 4: Verify CHECK constraints on new columns and *_layers tables.
	rejectCases := []struct {
		name  string
		query string
		args  []any
	}{
		{
			name:  "album release_year <= 0",
			query: `UPDATE albums SET release_year = 0 WHERE id = ?`,
			args:  []any{albID},
		},
		{
			name:  "album invalid genres_json",
			query: `UPDATE albums SET genres_json = 'not-json' WHERE id = ?`,
			args:  []any{albID},
		},
		{
			name:  "variant blank edition",
			query: `UPDATE album_variants SET edition = '   ' WHERE id = ?`,
			args:  []any{varID},
		},
		{
			name:  "variant release_year <= 0",
			query: `UPDATE album_variants SET release_year = -5 WHERE id = ?`,
			args:  []any{varID},
		},
		{
			name:  "track invalid genres_json",
			query: `UPDATE tracks SET genres_json = '{bad' WHERE id = ?`,
			args:  []any{trkID},
		},
		{
			name:  "album_layers invalid json payload",
			query: `INSERT INTO album_layers (album_id, source, payload, updated_at) VALUES (?, 'user', '{bad', ?)`,
			args:  []any{albID, now},
		},
		{
			name:  "album_layers blank source",
			query: `INSERT INTO album_layers (album_id, source, payload, updated_at) VALUES (?, '  ', '{}', ?)`,
			args:  []any{albID, now},
		},
		{
			name:  "album_layers invalid timestamp",
			query: `INSERT INTO album_layers (album_id, source, payload, updated_at) VALUES (?, 'user', '{}', '2026-01-01')`,
			args:  []any{albID},
		},
	}
	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := cueDB.Write.ExecContext(ctx, tc.query, tc.args...); err == nil {
				t.Errorf("%s: expected constraint error, got nil", tc.name)
			}
		})
	}

	// Step 5: Seed all four *_layers tables and verify ON DELETE CASCADE.
	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO album_layers (album_id, source, payload, updated_at) VALUES (?, 'file', '{"title":"Doolittle"}', ?)`, albID, now,
	); err != nil {
		t.Fatalf("insert album_layers: %v", err)
	}
	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO album_variant_layers (album_variant_id, source, payload, updated_at) VALUES (?, 'file', '{"title":"Doolittle"}', ?)`, varID, now,
	); err != nil {
		t.Fatalf("insert album_variant_layers: %v", err)
	}
	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO song_layers (song_id, source, payload, updated_at) VALUES (?, 'file', '{"title":"Debaser"}', ?)`, sngID, now,
	); err != nil {
		t.Fatalf("insert song_layers: %v", err)
	}
	if _, err := cueDB.Write.ExecContext(ctx,
		`INSERT INTO track_layers (track_id, source, payload, updated_at) VALUES (?, 'file', '{"title":"Debaser"}', ?)`, trkID, now,
	); err != nil {
		t.Fatalf("insert track_layers: %v", err)
	}

	// Deleting album cascades to album_layers, album_variants -> album_variant_layers, tracks -> track_layers.
	if _, err := cueDB.Write.ExecContext(ctx, `DELETE FROM albums WHERE id = ?`, albID); err != nil {
		t.Fatalf("delete album: %v", err)
	}
	// Now song is no longer referenced by any track; deleting song cascades to song_layers.
	if _, err := cueDB.Write.ExecContext(ctx, `DELETE FROM songs WHERE id = ?`, sngID); err != nil {
		t.Fatalf("delete song: %v", err)
	}

	for _, table := range []string{"album_layers", "album_variant_layers", "song_layers", "track_layers"} {
		var count int
		if err := cueDB.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 0 {
			t.Errorf("%s count after parent delete = %d, want 0 (ON DELETE CASCADE)", table, count)
		}
	}
}
