package scanner_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/santiagosayshey/cue/internal/config"
	"github.com/santiagosayshey/cue/internal/credits"
	"github.com/santiagosayshey/cue/internal/scanner"
)

type recordingSink struct {
	mu           sync.Mutex
	syncedLibs   []string
	observations []scanner.FileObservation
}

func (s *recordingSink) SyncLibrary(_ context.Context, libraryID string, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncedLibs = append(s.syncedLibs, libraryID)
	return nil
}

func (s *recordingSink) IngestFiles(_ context.Context, obs []scanner.FileObservation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.observations = append(s.observations, obs...)
	return nil
}

type staticStateStore struct {
	states map[string]scanner.FileState
}

func (s *staticStateStore) ListLibraryFiles(_ context.Context, _ string) (map[string]scanner.FileState, error) {
	out := make(map[string]scanner.FileState, len(s.states))
	for k, v := range s.states {
		out[k] = v
	}
	return out, nil
}

func TestCheckMountsWarnsOnWritableWithoutMutating(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	writableDir := t.TempDir()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	libs := []config.LibraryConfig{
		{Name: "music", Path: writableDir, Workers: 2},
	}
	scanner.CheckMounts(ctx, libs, logger)

	if !strings.Contains(logBuf.String(), `"level":"WARN"`) {
		t.Errorf("expected WARN log for writable mount, got logs: %s", logBuf.String())
	}

	entries, err := os.ReadDir(writableDir)
	if err != nil {
		t.Fatalf("ReadDir(%q): %v", writableDir, err)
	}
	if len(entries) != 0 {
		t.Errorf("CheckMounts created files in media directory: %v", entries)
	}

	if os.Geteuid() != 0 {
		roDir := t.TempDir()
		if err := os.Chmod(roDir, 0o555); err != nil {
			t.Fatalf("chmod 0555: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })

		var roLogs bytes.Buffer
		roLogger := slog.New(slog.NewJSONHandler(&roLogs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		scanner.CheckMounts(ctx, []config.LibraryConfig{{Name: "ro", Path: roDir, Workers: 2}}, roLogger)
		if strings.Contains(roLogs.String(), `"level":"WARN"`) {
			t.Errorf("expected no WARN for read-only dir, got logs: %s", roLogs.String())
		}
	}
}

func TestScannerAbortsOnMissingOrEmptyMount(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	logger := slog.New(slog.DiscardHandler)
	sink := &recordingSink{}
	sc := scanner.New(scanner.NewTaglibReader(), sink, nil, logger)

	missingPath := filepath.Join(t.TempDir(), "does-not-exist")
	_, err := sc.ScanLibrary(ctx, config.LibraryConfig{Name: "missing", Path: missingPath, Workers: 2})
	if !errors.Is(err, scanner.ErrMountUnavailable) {
		t.Errorf("missing mount error = %v, want ErrMountUnavailable", err)
	}

	emptyPath := t.TempDir()
	_, err = sc.ScanLibrary(ctx, config.LibraryConfig{Name: "empty", Path: emptyPath, Workers: 2})
	if !errors.Is(err, scanner.ErrMountEmpty) {
		t.Errorf("empty mount error = %v, want ErrMountEmpty", err)
	}

	if len(sink.syncedLibs) != 0 || len(sink.observations) != 0 {
		t.Errorf("expected zero sink calls on aborted scans, got synced=%v obs=%d", sink.syncedLibs, len(sink.observations))
	}
}

func TestScannerIngestsFixturesAndSkipsUnchanged(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	mediaDir := t.TempDir()

	// Copy real fixtures into mediaDir plus a non-audio text file.
	copyTestFixture(t, filepath.Join("..", "..", "tests", "fixtures", "silent.flac"), filepath.Join(mediaDir, "album-a", "silent.flac"))
	copyTestFixture(t, filepath.Join("..", "..", "tests", "fixtures", "silent.mp3"), filepath.Join(mediaDir, "loose", "silent.mp3"))
	if err := os.WriteFile(filepath.Join(mediaDir, "notes.txt"), []byte("ignore me"), 0o600); err != nil {
		t.Fatalf("write notes.txt: %v", err)
	}

	sink := &recordingSink{}
	stateStore := &staticStateStore{states: make(map[string]scanner.FileState)}
	sc := scanner.New(scanner.NewTaglibReader(), sink, stateStore, slog.New(slog.DiscardHandler))
	lib := config.LibraryConfig{Name: "main", Path: mediaDir, Workers: 2}

	stats1, err := sc.ScanLibrary(ctx, lib)
	if err != nil {
		t.Fatalf("first ScanLibrary() error: %v", err)
	}
	if stats1.Ingested != 2 || stats1.Skipped != 0 {
		t.Fatalf("first scan stats = %+v, want Ingested=2 Skipped=0", stats1)
	}
	if len(sink.observations) != 2 {
		t.Fatalf("observations = %d, want 2", len(sink.observations))
	}

	byPath := make(map[string]scanner.FileObservation, len(sink.observations))
	for _, obs := range sink.observations {
		byPath[obs.RelPath] = obs
		stateStore.states[obs.RelPath] = scanner.FileState{
			SizeBytes: obs.SizeBytes,
			MtimeNs:   obs.MtimeNs,
		}
	}

	flacObs, ok := byPath["album-a/silent.flac"]
	if !ok {
		t.Fatal("missing observation for album-a/silent.flac")
	}
	if flacObs.AlbumTitle != "Test Album" || flacObs.Title != "Silent Track" {
		t.Errorf("flac obs = (%q, %q), want (Test Album, Silent Track)", flacObs.AlbumTitle, flacObs.Title)
	}
	if !reflect.DeepEqual(flacObs.Genres, []string{"Ambient", "Drone"}) {
		t.Errorf("flac obs Genres = %v, want [Ambient Drone]", flacObs.Genres)
	}
	// silent.flac sets ALBUMARTIST="Album Artist" with ARTIST=["Artist One", "Artist Two"],
	// so zero overlap maps both performing artists to guest credits.
	wantFlacCredits := []credits.RawCredit{
		{ArtistName: "Artist One", Role: credits.RoleGuest, Position: 0},
		{ArtistName: "Artist Two", Role: credits.RoleGuest, Position: 1},
	}
	if !reflect.DeepEqual(flacObs.Credits, wantFlacCredits) {
		t.Errorf("flac obs Credits = %+v, want %+v", flacObs.Credits, wantFlacCredits)
	}

	mp3Obs, ok := byPath["loose/silent.mp3"]
	if !ok {
		t.Fatal("missing observation for loose/silent.mp3")
	}
	if mp3Obs.AlbumTitle != "Test Album" || mp3Obs.Title != "Silent MP3" {
		t.Errorf("mp3 obs = (%q, %q), want (Test Album, Silent MP3)", mp3Obs.AlbumTitle, mp3Obs.Title)
	}
	wantMP3Credits := []credits.RawCredit{
		{ArtistName: "Artist One", Role: credits.RolePrimary, Position: 0},
	}
	if !reflect.DeepEqual(mp3Obs.Credits, wantMP3Credits) {
		t.Errorf("mp3 obs Credits = %+v, want %+v", mp3Obs.Credits, wantMP3Credits)
	}

	// Second scan with matching {size, mtime} skips both files without re-ingesting.
	sink.observations = nil
	stats2, err := sc.ScanLibrary(ctx, lib)
	if err != nil {
		t.Fatalf("second ScanLibrary() error: %v", err)
	}
	if stats2.Skipped != 2 || stats2.Ingested != 0 {
		t.Errorf("second scan stats = %+v, want Skipped=2 Ingested=0", stats2)
	}
	if len(sink.observations) != 0 {
		t.Errorf("expected 0 ingested observations on unchanged rescan, got %d", len(sink.observations))
	}
}

func copyTestFixture(t *testing.T, src string, dst string) {
	t.Helper()
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read fixture %q: %v", src, err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		t.Fatalf("mkdir %q: %v", filepath.Dir(dst), err)
	}
	if err := os.WriteFile(dst, raw, 0o600); err != nil {
		t.Fatalf("write fixture %q: %v", dst, err)
	}
}

func TestNormalizeMetadataFallbacksAndTrackParsing(t *testing.T) {
	t.Parallel()

	sub := scanner.NormalizeMetadata("lib", "artist/live-session/02_cut.flac", 100, 200, scanner.AudioMetadata{
		Tags: map[string][]string{
			"DISCNUMBER":  {"2/3"},
			"TRACKNUMBER": {"04/12"},
		},
	})
	if sub.AlbumTitle != "live-session" {
		t.Errorf("sub AlbumTitle = %q, want live-session", sub.AlbumTitle)
	}
	if sub.Title != "02_cut" {
		t.Errorf("sub Title = %q, want 02_cut", sub.Title)
	}
	if sub.DiscNumber != 2 || sub.TrackNumber != 4 {
		t.Errorf("sub disc/track = (%d, %d), want (2, 4)", sub.DiscNumber, sub.TrackNumber)
	}

	root := scanner.NormalizeMetadata("lib", "loose.mp3", 50, 60, scanner.AudioMetadata{})
	if root.AlbumTitle != "Unknown Album" {
		t.Errorf("root AlbumTitle = %q, want Unknown Album", root.AlbumTitle)
	}
	if root.Title != "loose" {
		t.Errorf("root Title = %q, want loose", root.Title)
	}
	if root.DiscNumber != 1 || root.TrackNumber != 0 {
		t.Errorf("root disc/track = (%d, %d), want (1, 0)", root.DiscNumber, root.TrackNumber)
	}
}

func TestNormalizeMetadataReleaseYearAndGenres(t *testing.T) {
	t.Parallel()

	yearCases := []struct {
		name string
		tags map[string][]string
		want int
	}{
		{name: "plain DATE 4-digit", tags: map[string][]string{"DATE": {"1989"}}, want: 1989},
		{name: "ISO DATE", tags: map[string][]string{"DATE": {"1989-04-17"}}, want: 1989},
		{name: "YEAR fallback", tags: map[string][]string{"YEAR": {" 2008 "}}, want: 2008},
		{name: "DATE wins over YEAR", tags: map[string][]string{"DATE": {"1989-04"}, "YEAR": {"2008"}}, want: 1989},
		{name: "invalid DATE falls back to YEAR", tags: map[string][]string{"DATE": {"unknown"}, "YEAR": {"1994"}}, want: 1994},
		{name: "zero year ignored", tags: map[string][]string{"DATE": {"0000"}}, want: 0},
		{name: "short year ignored", tags: map[string][]string{"DATE": {"89"}}, want: 0},
		{name: "five digit year ignored", tags: map[string][]string{"DATE": {"19899"}}, want: 0},
		{name: "missing year", tags: map[string][]string{}, want: 0},
	}
	for _, tc := range yearCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			obs := scanner.NormalizeMetadata("lib", "a/01.flac", 10, 20, scanner.AudioMetadata{Tags: tc.tags})
			if obs.ReleaseYear != tc.want {
				t.Errorf("ReleaseYear = %d, want %d", obs.ReleaseYear, tc.want)
			}
		})
	}

	genreObs := scanner.NormalizeMetadata("lib", "a/01.flac", 10, 20, scanner.AudioMetadata{
		Tags: map[string][]string{
			"GENRE": {" Ambient ", "", "Drone", "ambient", "   ", "DRONE", "Post-Rock"},
		},
	})
	wantGenres := []string{"Ambient", "Drone", "Post-Rock"}
	if !reflect.DeepEqual(genreObs.Genres, wantGenres) {
		t.Errorf("Genres = %v, want %v", genreObs.Genres, wantGenres)
	}
}

func TestNormalizeMetadataCredits(t *testing.T) {
	t.Parallel()

	obs := scanner.NormalizeMetadata("lib", "blonde/09_solo_reprise.flac", 10, 20, scanner.AudioMetadata{
		Tags: map[string][]string{
			"ALBUM":       {"Blonde"},
			"TITLE":       {"Solo (Reprise)"},
			"ALBUMARTIST": {"Frank Ocean"},
			"ARTIST":      {"André 3000"},
			"PRODUCER":    {"James Blake"},
		},
	})
	want := []credits.RawCredit{
		{ArtistName: "André 3000", Role: credits.RoleGuest, Position: 0},
		{ArtistName: "James Blake", Role: credits.RoleProducer, Position: 1},
	}
	if !reflect.DeepEqual(obs.Credits, want) {
		t.Errorf("Credits = %+v, want %+v", obs.Credits, want)
	}

	compObs := scanner.NormalizeMetadata("lib", "ost/01.flac", 10, 20, scanner.AudioMetadata{
		Tags: map[string][]string{
			"COMPILATION": {"1"},
			"ALBUMARTIST": {"Various Artists"},
			"ARTIST":      {"Jack Black feat. Kyle Gass"},
		},
	})
	wantComp := []credits.RawCredit{
		{ArtistName: "Jack Black", Role: credits.RoleGuest, Position: 0},
		{ArtistName: "Kyle Gass", Role: credits.RoleFeatured, Position: 1},
	}
	if !reflect.DeepEqual(compObs.Credits, wantComp) {
		t.Errorf("comp Credits = %+v, want %+v", compObs.Credits, wantComp)
	}
}
