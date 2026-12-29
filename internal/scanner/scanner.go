package scanner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/santiagosayshey/cue/internal/config"
	"github.com/santiagosayshey/cue/internal/credits"
	"github.com/santiagosayshey/cue/internal/metadata"
)

var (
	// ErrMountUnavailable indicates a configured library root does not exist or is not a directory.
	ErrMountUnavailable = errors.New("library mount unavailable")
	// ErrMountEmpty indicates a configured library root contains zero entries.
	ErrMountEmpty = errors.New("library mount is empty")
)

// FileObservation holds normalized read-only file and tag metadata for the write pipe.
type FileObservation struct {
	LibraryID   string
	RelPath     string
	SizeBytes   int64
	MtimeNs     int64
	Title       string
	AlbumTitle  string
	DiscNumber  int64
	TrackNumber int64
	DurationMs  int64
	ReleaseYear int
	Genres      []string
	Credits     []credits.RawCredit
	Format      string
	BitRate     int64
	SampleRate  int64
	BitDepth    int64
	Channels    int64
}

// FileState holds cached file size and mtime used to skip unchanged files during scan.
type FileState struct {
	SizeBytes int64
	MtimeNs   int64
}

// IngestSink persists library definitions and normalized file observations via the write pipe.
type IngestSink interface {
	SyncLibrary(ctx context.Context, libraryID string, rootPath string) error
	IngestFiles(ctx context.Context, observations []FileObservation) error
}

// FileStateStore provides stored file states for incremental scan diffing.
type FileStateStore interface {
	ListLibraryFiles(ctx context.Context, libraryID string) (map[string]FileState, error)
}

// ScanStats summarizes a library scan run.
type ScanStats struct {
	Scanned  int
	Skipped  int
	Ingested int
}

// Scanner walks read-only media mounts, extracts audio metadata, and pushes observations to IngestSink.
type Scanner struct {
	mu        sync.Mutex
	tagReader TagReader
	sink      IngestSink
	state     FileStateStore
	logger    *slog.Logger
}

type fileCandidate struct {
	fullPath  string
	relPath   string
	sizeBytes int64
	mtimeNs   int64
}

// New constructs a Scanner with injected TagReader, IngestSink, optional FileStateStore, and logger.
func New(tagReader TagReader, sink IngestSink, state FileStateStore, logger *slog.Logger) *Scanner {
	return &Scanner{
		tagReader: tagReader,
		sink:      sink,
		state:     state,
		logger:    logger,
	}
}

// CheckMounts checks configured library mounts on startup and logs a warning if a mount is writable.
// It never fails startup and never mutates any media directory.
func CheckMounts(ctx context.Context, libs []config.LibraryConfig, logger *slog.Logger) {
	for _, lib := range libs {
		info, err := os.Stat(lib.Path)
		if err != nil || !info.IsDir() {
			logger.WarnContext(ctx, "library mount unavailable at startup",
				slog.String("library", lib.Name),
				slog.String("path", lib.Path),
			)
			continue
		}

		writable, err := IsMountWritable(lib.Path)
		if err != nil {
			logger.WarnContext(ctx, "failed to check library mount flags",
				slog.String("library", lib.Name),
				slog.String("path", lib.Path),
				slog.String("error", err.Error()),
			)
			continue
		}
		if writable {
			logger.WarnContext(ctx, "library mount is writable; mount media read-only in production",
				slog.String("library", lib.Name),
				slog.String("path", lib.Path),
			)
		}
	}
}

// ScanLibraries scans all configured libraries in order.
func (s *Scanner) ScanLibraries(ctx context.Context, libs []config.LibraryConfig) (ScanStats, error) {
	var total ScanStats
	for _, lib := range libs {
		stats, err := s.ScanLibrary(ctx, lib)
		if err != nil {
			return total, fmt.Errorf("scan library %q: %w", lib.Name, err)
		}
		total.Scanned += stats.Scanned
		total.Skipped += stats.Skipped
		total.Ingested += stats.Ingested
	}
	return total, nil
}

// ScanLibrary validates the mount, walks audio files read-only, skips unchanged files,
// extracts tags with a bounded worker pool, and pushes observations onto IngestSink.
func (s *Scanner) ScanLibrary(ctx context.Context, lib config.LibraryConfig) (ScanStats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := validateMount(lib.Path); err != nil {
		return ScanStats{}, err
	}

	if err := s.sink.SyncLibrary(ctx, lib.Name, lib.Path); err != nil {
		return ScanStats{}, fmt.Errorf("sync library %q: %w", lib.Name, err)
	}

	known, err := s.loadKnownStates(ctx, lib.Name)
	if err != nil {
		return ScanStats{}, err
	}

	candidates, skipped, err := discoverAudioFiles(ctx, lib.Path, known)
	if err != nil {
		return ScanStats{}, err
	}

	workers := lib.Workers
	if workers < 1 {
		workers = 1
	}

	observations, err := s.readCandidates(ctx, lib.Name, workers, candidates)
	if err != nil {
		return ScanStats{}, err
	}

	if len(observations) > 0 {
		if err := s.sink.IngestFiles(ctx, observations); err != nil {
			return ScanStats{}, fmt.Errorf("ingest files for %q: %w", lib.Name, err)
		}
	}

	stats := ScanStats{
		Scanned:  len(candidates) + skipped,
		Skipped:  skipped,
		Ingested: len(observations),
	}
	s.logger.InfoContext(ctx, "library scan completed",
		slog.String("library", lib.Name),
		slog.Int("scanned", stats.Scanned),
		slog.Int("skipped", stats.Skipped),
		slog.Int("ingested", stats.Ingested),
	)
	return stats, nil
}

func (s *Scanner) loadKnownStates(ctx context.Context, libraryID string) (map[string]FileState, error) {
	if s.state == nil {
		return map[string]FileState{}, nil
	}
	known, err := s.state.ListLibraryFiles(ctx, libraryID)
	if err != nil {
		return nil, fmt.Errorf("list known files for %q: %w", libraryID, err)
	}
	return known, nil
}

func validateMount(rootPath string) error {
	cleanRoot := filepath.Clean(rootPath)
	info, err := os.Stat(cleanRoot)
	if err != nil {
		return fmt.Errorf("%w: %s: %w", ErrMountUnavailable, cleanRoot, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %s is not a directory", ErrMountUnavailable, cleanRoot)
	}

	// #nosec G304 -- library root path is declared in config.yaml and opened read-only
	dir, err := os.OpenFile(cleanRoot, os.O_RDONLY, 0)
	if err != nil {
		return fmt.Errorf("%w: open %s: %w", ErrMountUnavailable, cleanRoot, err)
	}
	defer func() { _ = dir.Close() }()

	entries, err := dir.ReadDir(1)
	if errors.Is(err, io.EOF) || (err == nil && len(entries) == 0) {
		return fmt.Errorf("%w: %s", ErrMountEmpty, cleanRoot)
	}
	if err != nil {
		return fmt.Errorf("%w: read dir %s: %w", ErrMountUnavailable, cleanRoot, err)
	}
	return nil
}

func discoverAudioFiles(ctx context.Context, rootPath string, known map[string]FileState) ([]fileCandidate, int, error) {
	cleanRoot := filepath.Clean(rootPath)
	var candidates []fileCandidate
	var skipped int

	err := filepath.WalkDir(cleanRoot, func(fullPath string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		if !isSupportedAudioExt(filepath.Ext(d.Name())) {
			return nil
		}

		rel, err := filepath.Rel(cleanRoot, fullPath)
		if err != nil {
			return fmt.Errorf("rel path %q: %w", fullPath, err)
		}
		relSlash := filepath.ToSlash(rel)

		info, err := d.Info()
		if err != nil {
			return fmt.Errorf("stat %q: %w", fullPath, err)
		}
		sizeBytes := info.Size()
		mtimeNs := info.ModTime().UnixNano()

		if prev, ok := known[relSlash]; ok && prev.SizeBytes == sizeBytes && prev.MtimeNs == mtimeNs {
			skipped++
			return nil
		}

		candidates = append(candidates, fileCandidate{
			fullPath:  fullPath,
			relPath:   relSlash,
			sizeBytes: sizeBytes,
			mtimeNs:   mtimeNs,
		})
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("walk library %q: %w", cleanRoot, err)
	}

	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].relPath < candidates[j].relPath
	})
	return candidates, skipped, nil
}

func (s *Scanner) readCandidates(
	ctx context.Context,
	libraryID string,
	workers int,
	candidates []fileCandidate,
) ([]FileObservation, error) {
	if len(candidates) == 0 {
		return nil, nil
	}

	if workers > len(candidates) {
		workers = len(candidates)
	}

	jobsCh := make(chan fileCandidate, len(candidates))
	for _, c := range candidates {
		jobsCh <- c
	}
	close(jobsCh)

	var (
		mu           sync.Mutex
		observations = make([]FileObservation, 0, len(candidates))
		wg           sync.WaitGroup
	)

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for candidate := range jobsCh {
				if ctx.Err() != nil {
					return
				}
				meta, err := s.tagReader.Read(ctx, candidate.fullPath)
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					s.logger.WarnContext(ctx, "skipping unreadable audio file",
						slog.String("library", libraryID),
						slog.String("rel_path", candidate.relPath),
						slog.String("error", err.Error()),
					)
					continue
				}

				obs := NormalizeMetadata(libraryID, candidate.relPath, candidate.sizeBytes, candidate.mtimeNs, meta)
				mu.Lock()
				observations = append(observations, obs)
				mu.Unlock()
			}
		}()
	}

	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	sort.Slice(observations, func(i, j int) bool {
		return observations[i].RelPath < observations[j].RelPath
	})
	return observations, nil
}

// NormalizeMetadata converts raw TagReader output and file stats into a normalized FileObservation.
func NormalizeMetadata(libraryID string, relPath string, sizeBytes int64, mtimeNs int64, meta AudioMetadata) FileObservation {
	normRel := filepath.ToSlash(relPath)

	title := firstNonEmptyTag(meta.Tags, "TITLE")
	if title == "" {
		base := path.Base(normRel)
		title = strings.TrimSpace(strings.TrimSuffix(base, path.Ext(base)))
	}
	if title == "" {
		title = "Unknown Track"
	}

	albumTitle := firstNonEmptyTag(meta.Tags, "ALBUM")
	if albumTitle == "" {
		dir := path.Dir(normRel)
		if dir != "." && dir != "/" && dir != "" {
			albumTitle = strings.TrimSpace(path.Base(dir))
		}
	}
	if albumTitle == "" {
		albumTitle = "Unknown Album"
	}

	durationMs := meta.Duration.Milliseconds()
	if durationMs < 0 {
		durationMs = 0
	}

	return FileObservation{
		LibraryID:   libraryID,
		RelPath:     normRel,
		SizeBytes:   sizeBytes,
		MtimeNs:     mtimeNs,
		Title:       title,
		AlbumTitle:  albumTitle,
		DiscNumber:  parseIntTag(meta.Tags, 1, 1, "DISCNUMBER", "DISC"),
		TrackNumber: parseIntTag(meta.Tags, 0, 0, "TRACKNUMBER", "TRACK"),
		DurationMs:  durationMs,
		ReleaseYear: parseYearTag(meta.Tags, "DATE", "YEAR"),
		Genres:      normalizeGenreTags(meta.Tags),
		Credits:     credits.ParseFileTagCredits(meta.Tags),
		Format:      strings.TrimSpace(meta.Format),
		BitRate:     uintToInt64(meta.BitRate),
		SampleRate:  uintToInt64(meta.SampleRate),
		BitDepth:    uintToInt64(meta.BitDepth),
		Channels:    uintToInt64(meta.Channels),
	}
}

func isSupportedAudioExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".flac", ".mp3", ".m4a", ".ogg", ".opus", ".wav":
		return true
	default:
		return false
	}
}

func firstNonEmptyTag(tags map[string][]string, keys ...string) string {
	for _, key := range keys {
		for _, raw := range tags[key] {
			if trimmed := strings.TrimSpace(raw); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func parseIntTag(tags map[string][]string, defaultVal int64, minVal int64, keys ...string) int64 {
	raw := firstNonEmptyTag(tags, keys...)
	if raw == "" {
		return defaultVal
	}
	if slash := strings.IndexByte(raw, '/'); slash >= 0 {
		raw = strings.TrimSpace(raw[:slash])
	}
	parsed, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || parsed < minVal {
		return defaultVal
	}
	return parsed
}

func uintToInt64(v uint) int64 {
	if uint64(v) > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

func parseYearTag(tags map[string][]string, keys ...string) int {
	for _, key := range keys {
		for _, raw := range tags[key] {
			if year := parseLeadingFourDigitYear(raw); year > 0 {
				return year
			}
		}
	}
	return 0
}

func parseLeadingFourDigitYear(raw string) int {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < 4 {
		return 0
	}
	for i := range 4 {
		if trimmed[i] < '0' || trimmed[i] > '9' {
			return 0
		}
	}
	if len(trimmed) > 4 && trimmed[4] >= '0' && trimmed[4] <= '9' {
		return 0
	}
	year, err := strconv.Atoi(trimmed[:4])
	if err != nil || year <= 0 {
		return 0
	}
	return year
}

func normalizeGenreTags(tags map[string][]string) []string {
	genres := metadata.NormalizeGenres(tags["GENRE"])
	if len(genres) == 0 {
		return nil
	}
	return genres
}
