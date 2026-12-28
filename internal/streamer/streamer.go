package streamer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/santiagosayshey/cue/internal/database/sqlcgen"
)

var (
	// ErrTrackNotFound indicates no active media file could be resolved for the requested track.
	ErrTrackNotFound = errors.New("track media not found")
	// ErrPathTraversal indicates the resolved media file path escapes its library root.
	ErrPathTraversal = errors.New("media path escapes library root")
)

// StreamSource locates an audio file on disk for direct-play streaming.
type StreamSource struct {
	MediaFileID string
	RootPath    string
	RelPath     string
	Format      string
}

// SourceResolver maps a track ID to its active StreamSource.
type SourceResolver interface {
	ResolveTrack(ctx context.Context, trackID string) (StreamSource, error)
}

// SQLResolver resolves stream sources from cue.db's Read pool.
type SQLResolver struct {
	queries *sqlcgen.Queries
}

// NewSQLResolver constructs a SQLResolver backed by cue.db's Read pool.
func NewSQLResolver(readDB *sql.DB) *SQLResolver {
	return &SQLResolver{queries: sqlcgen.New(readDB)}
}

// ResolveTrack returns the active media file and library root for trackID.
func (r *SQLResolver) ResolveTrack(ctx context.Context, trackID string) (StreamSource, error) {
	row, err := r.queries.GetStreamSourceByTrackID(ctx, sql.NullString{
		String: trackID,
		Valid:  true,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return StreamSource{}, ErrTrackNotFound
	}
	if err != nil {
		return StreamSource{}, fmt.Errorf("resolve stream source for %q: %w", trackID, err)
	}
	return StreamSource{
		MediaFileID: row.MediaFileID,
		RootPath:    row.RootPath,
		RelPath:     row.RelPath,
		Format:      row.Format,
	}, nil
}

// Streamer serves read-only audio files with HTTP byte-range support via http.ServeContent.
type Streamer struct {
	resolver SourceResolver
	logger   *slog.Logger
}

// New constructs a Streamer with an injected SourceResolver and logger.
func New(resolver SourceResolver, logger *slog.Logger) *Streamer {
	return &Streamer{
		resolver: resolver,
		logger:   logger,
	}
}

// ServeTrack resolves trackID, guards against path traversal, opens the file O_RDONLY,
// and streams it using http.ServeContent.
func (s *Streamer) ServeTrack(w http.ResponseWriter, r *http.Request, trackID string) {
	ctx := r.Context()
	if s.resolver == nil {
		http.Error(w, "streamer unavailable", http.StatusServiceUnavailable)
		return
	}

	src, err := s.resolver.ResolveTrack(ctx, trackID)
	if errors.Is(err, ErrTrackNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to resolve track for streaming",
			slog.String("track_id", trackID),
			slog.String("error", err.Error()),
		)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	safePath, err := ResolveSafePath(src.RootPath, src.RelPath)
	if errors.Is(err, ErrPathTraversal) {
		s.logger.WarnContext(ctx, "blocked path traversal attempt during stream",
			slog.String("track_id", trackID),
			slog.String("rel_path", src.RelPath),
		)
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if errors.Is(err, ErrTrackNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to verify media path",
			slog.String("track_id", trackID),
			slog.String("error", err.Error()),
		)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	// #nosec G304 -- safePath is canonicalized and verified inside rootPath by ResolveSafePath
	file, err := os.OpenFile(safePath, os.O_RDONLY, 0)
	if errors.Is(err, os.ErrNotExist) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to open media file read-only",
			slog.String("track_id", trackID),
			slog.String("error", err.Error()),
		)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	defer func() { _ = file.Close() }()

	stat, err := file.Stat()
	if err != nil || stat.IsDir() {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", ContentTypeFor(src.Format, src.RelPath))
	http.ServeContent(w, r, filepath.Base(safePath), stat.ModTime(), file)
}

// ResolveSafePath verifies relPath resolves strictly inside rootPath, blocking
// parent directory traversal, absolute paths, and symlink escapes.
func ResolveSafePath(rootPath string, relPath string) (string, error) {
	trimmed := strings.TrimSpace(relPath)
	if trimmed == "" || filepath.IsAbs(trimmed) || strings.HasPrefix(trimmed, "/") {
		return "", ErrPathTraversal
	}

	cleanRel := filepath.Clean(filepath.FromSlash(trimmed))
	if cleanRel == "." || cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
		return "", ErrPathTraversal
	}

	realRoot, err := filepath.EvalSymlinks(filepath.Clean(rootPath))
	if err != nil {
		return "", fmt.Errorf("eval library root: %w", err)
	}

	candidate := filepath.Join(realRoot, cleanRel)
	realFile, err := filepath.EvalSymlinks(candidate)
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrTrackNotFound
	}
	if err != nil {
		return "", fmt.Errorf("eval media path: %w", err)
	}

	rel, err := filepath.Rel(realRoot, realFile)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", ErrPathTraversal
	}
	return realFile, nil
}

// ContentTypeFor maps a file's extension or container format to an audio MIME type.
func ContentTypeFor(format string, relPath string) string {
	switch strings.ToLower(filepath.Ext(relPath)) {
	case ".flac":
		return "audio/flac"
	case ".mp3":
		return "audio/mpeg"
	case ".m4a":
		return "audio/mp4"
	case ".ogg":
		return "audio/ogg"
	case ".opus":
		return "audio/opus"
	case ".wav":
		return "audio/wav"
	}

	switch strings.ToLower(strings.TrimSpace(format)) {
	case "flac":
		return "audio/flac"
	case "mp3", "mpeg":
		return "audio/mpeg"
	case "mp4", "m4a", "aac":
		return "audio/mp4"
	case "ogg":
		return "audio/ogg"
	case "opus":
		return "audio/opus"
	case "wav", "wave":
		return "audio/wav"
	default:
		return "application/octet-stream"
	}
}
