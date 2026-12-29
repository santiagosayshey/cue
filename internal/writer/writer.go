package writer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/santiagosayshey/cue/internal/database"
	"github.com/santiagosayshey/cue/internal/database/sqlcgen"
	"github.com/santiagosayshey/cue/internal/metadata"
	"github.com/santiagosayshey/cue/internal/scanner"
)

// ErrWriterClosed indicates a write was submitted after the writer shut down.
var ErrWriterClosed = errors.New("sqlite writer closed")

type writeOp struct {
	ctx      context.Context
	fn       func(ctx context.Context, q *sqlcgen.Queries) error
	onCommit func()
	errCh    chan error
}

// Writer owns the single SQLite write connection and drains all cue.db mutations
// sequentially through a channel inside BEGIN IMMEDIATE transactions.
type Writer struct {
	writeDB       *sql.DB
	ids           *database.IDGenerator
	layerPriority []string

	ch        chan writeOp
	stopping  chan struct{}
	done      chan struct{}
	startOnce sync.Once
	closeOnce sync.Once

	mu      sync.RWMutex
	started bool
	closed  bool
}

// New constructs a single-goroutine SQLite writer backed by writeDB.
func New(writeDB *sql.DB, ids *database.IDGenerator, layerPriority []string, bufferSize int) *Writer {
	if bufferSize < 1 {
		bufferSize = 32
	}
	priority := slices.Clone(layerPriority)
	if len(priority) == 0 {
		priority = metadata.DefaultLayerPriority()
	}
	return &Writer{
		writeDB:       writeDB,
		ids:           ids,
		layerPriority: priority,
		ch:            make(chan writeOp, bufferSize),
		stopping:      make(chan struct{}),
		done:          make(chan struct{}),
	}
}

// Start spawns the single SQLite writer goroutine.
func (w *Writer) Start() {
	w.startOnce.Do(func() {
		w.mu.Lock()
		if w.closed {
			w.mu.Unlock()
			return
		}
		w.started = true
		w.mu.Unlock()
		go w.loop()
	})
}

// Close stops accepting new writes, drains queued operations, and waits for the writer goroutine to exit.
func (w *Writer) Close() error {
	w.closeOnce.Do(func() {
		close(w.stopping)
		w.mu.Lock()
		w.closed = true
		wait := w.started
		close(w.ch)
		w.mu.Unlock()
		if wait {
			<-w.done
		}
	})
	return nil
}

func (w *Writer) loop() {
	defer close(w.done)
	for op := range w.ch {
		err := w.execImmediateTx(op.ctx, op.fn)
		if err == nil && op.onCommit != nil {
			op.onCommit()
		}
		op.errCh <- err
	}
}

func (w *Writer) submit(ctx context.Context, fn func(ctx context.Context, q *sqlcgen.Queries) error) error {
	return w.submitWithCommitHook(ctx, fn, nil)
}

func (w *Writer) submitWithCommitHook(
	ctx context.Context,
	fn func(ctx context.Context, q *sqlcgen.Queries) error,
	onCommit func(),
) error {
	w.mu.RLock()
	if w.closed {
		w.mu.RUnlock()
		return ErrWriterClosed
	}

	op := writeOp{
		ctx:      ctx,
		fn:       fn,
		onCommit: onCommit,
		errCh:    make(chan error, 1),
	}

	select {
	case w.ch <- op:
		w.mu.RUnlock()
	case <-w.stopping:
		w.mu.RUnlock()
		return ErrWriterClosed
	case <-ctx.Done():
		w.mu.RUnlock()
		return ctx.Err()
	}

	select {
	case err := <-op.errCh:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *Writer) execImmediateTx(ctx context.Context, fn func(ctx context.Context, q *sqlcgen.Queries) error) error {
	conn, err := w.writeDB.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire sqlite write connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("begin immediate transaction: %w", err)
	}

	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
		}
	}()

	queries := sqlcgen.New(conn)
	if err := fn(ctx, queries); err != nil {
		return err
	}

	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("commit immediate transaction: %w", err)
	}
	committed = true
	return nil
}

// SyncLibrary idempotently upserts a configured library row.
func (w *Writer) SyncLibrary(ctx context.Context, libraryID string, rootPath string) error {
	now := database.NowTimestamp()
	return w.submit(ctx, func(txCtx context.Context, q *sqlcgen.Queries) error {
		if err := q.UpsertLibrary(txCtx, sqlcgen.UpsertLibraryParams{
			ID:        libraryID,
			RootPath:  filepath.Clean(rootPath),
			CreatedAt: now,
			UpdatedAt: now,
		}); err != nil {
			return fmt.Errorf("upsert library %q: %w", libraryID, err)
		}
		return nil
	})
}

// IngestFile idempotently persists a single normalized audio file observation.
func (w *Writer) IngestFile(ctx context.Context, obs scanner.FileObservation) error {
	return w.IngestFiles(ctx, []scanner.FileObservation{obs})
}

// IngestFiles idempotently persists a batch of normalized audio file observations
// inside a single BEGIN IMMEDIATE transaction.
func (w *Writer) IngestFiles(ctx context.Context, observations []scanner.FileObservation) error {
	if len(observations) == 0 {
		return nil
	}

	return w.submit(ctx, func(txCtx context.Context, q *sqlcgen.Queries) error {
		now := database.NowTimestamp()
		batch := newFileLayerBatch()
		for _, rawObs := range observations {
			obs := sanitizeObservation(rawObs)
			if err := w.ingestOne(txCtx, q, batch, obs, now); err != nil {
				return fmt.Errorf("ingest %q/%q: %w", obs.LibraryID, obs.RelPath, err)
			}
		}
		return w.flushBatchAlbumLayers(txCtx, q, batch, now)
	})
}

func (w *Writer) ingestOne(
	ctx context.Context,
	q *sqlcgen.Queries,
	batch *fileLayerBatch,
	obs scanner.FileObservation,
	now database.Timestamp,
) error {
	existing, err := q.GetMediaFileByLibraryAndPath(ctx, sqlcgen.GetMediaFileByLibraryAndPathParams{
		LibraryID: obs.LibraryID,
		RelPath:   obs.RelPath,
	})
	if err == nil {
		return w.updateExistingFile(ctx, q, batch, existing, obs, now)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("lookup media_file: %w", err)
	}

	albumID, variantID, err := w.resolveOrCreateAlbumVariant(ctx, q, obs, now)
	if err != nil {
		return err
	}

	songID, trackID, err := w.createSongAndTrack(ctx, q, variantID, obs, now)
	if err != nil {
		return err
	}

	if err := w.applyTrackAndSongFileLayers(ctx, q, songID, trackID, obs, now); err != nil {
		return err
	}
	batch.record(albumID, variantID, trackID, obs)

	fileID, err := w.ids.NewMediaFileID()
	if err != nil {
		return err
	}

	if err := q.InsertMediaFile(ctx, sqlcgen.InsertMediaFileParams{
		ID:         fileID,
		LibraryID:  obs.LibraryID,
		TrackID:    sql.NullString{String: trackID, Valid: true},
		RelPath:    obs.RelPath,
		SizeBytes:  obs.SizeBytes,
		MtimeNs:    obs.MtimeNs,
		Format:     obs.Format,
		Bitrate:    obs.BitRate,
		SampleRate: obs.SampleRate,
		BitDepth:   obs.BitDepth,
		Channels:   obs.Channels,
		CreatedAt:  now,
		UpdatedAt:  now,
	}); err != nil {
		return fmt.Errorf("insert media_file: %w", err)
	}
	return nil
}

func (w *Writer) updateExistingFile(
	ctx context.Context,
	q *sqlcgen.Queries,
	batch *fileLayerBatch,
	existing sqlcgen.MediaFile,
	obs scanner.FileObservation,
	now database.Timestamp,
) error {
	trackID := existing.TrackID
	if trackID.Valid {
		if err := w.refreshLinkedTrack(ctx, q, batch, trackID.String, obs, now); err != nil {
			return err
		}
	} else {
		newTrackID, err := w.createLinkedTrack(ctx, q, batch, obs, now)
		if err != nil {
			return err
		}
		trackID = sql.NullString{String: newTrackID, Valid: true}
	}

	if err := q.UpdateMediaFile(ctx, sqlcgen.UpdateMediaFileParams{
		TrackID:    trackID,
		SizeBytes:  obs.SizeBytes,
		MtimeNs:    obs.MtimeNs,
		Format:     obs.Format,
		Bitrate:    obs.BitRate,
		SampleRate: obs.SampleRate,
		BitDepth:   obs.BitDepth,
		Channels:   obs.Channels,
		UpdatedAt:  now,
		ID:         existing.ID,
	}); err != nil {
		return fmt.Errorf("update media_file %q: %w", existing.ID, err)
	}
	return nil
}

func (w *Writer) refreshLinkedTrack(
	ctx context.Context,
	q *sqlcgen.Queries,
	batch *fileLayerBatch,
	trackID string,
	obs scanner.FileObservation,
	now database.Timestamp,
) error {
	track, err := q.GetTrackByID(ctx, trackID)
	if err != nil {
		return fmt.Errorf("load track %q: %w", trackID, err)
	}
	variant, err := q.GetAlbumVariantByID(ctx, track.AlbumVariantID)
	if err != nil {
		return fmt.Errorf("load album_variant %q: %w", track.AlbumVariantID, err)
	}
	if err := q.UpdateTrackDuration(ctx, sqlcgen.UpdateTrackDurationParams{
		DurationMs: obs.DurationMs,
		UpdatedAt:  now,
		ID:         track.ID,
	}); err != nil {
		return fmt.Errorf("update track duration %q: %w", track.ID, err)
	}
	if err := w.applyTrackAndSongFileLayers(ctx, q, track.SongID, track.ID, obs, now); err != nil {
		return err
	}
	batch.record(variant.AlbumID, variant.ID, track.ID, obs)
	return nil
}

func (w *Writer) createLinkedTrack(
	ctx context.Context,
	q *sqlcgen.Queries,
	batch *fileLayerBatch,
	obs scanner.FileObservation,
	now database.Timestamp,
) (string, error) {
	albumID, variantID, err := w.resolveOrCreateAlbumVariant(ctx, q, obs, now)
	if err != nil {
		return "", err
	}
	songID, newTrackID, err := w.createSongAndTrack(ctx, q, variantID, obs, now)
	if err != nil {
		return "", err
	}
	if err := w.applyTrackAndSongFileLayers(ctx, q, songID, newTrackID, obs, now); err != nil {
		return "", err
	}
	batch.record(albumID, variantID, newTrackID, obs)
	return newTrackID, nil
}

func (w *Writer) resolveOrCreateAlbumVariant(
	ctx context.Context,
	q *sqlcgen.Queries,
	obs scanner.FileObservation,
	now database.Timestamp,
) (string, string, error) {
	dirPrefix := directoryPrefix(obs.RelPath)
	row, err := q.FindAlbumVariantByDirAndTitle(ctx, sqlcgen.FindAlbumVariantByDirAndTitleParams{
		LibraryID:  obs.LibraryID,
		AlbumTitle: obs.AlbumTitle,
		DirPrefix:  dirPrefix,
	})
	if err == nil {
		return row.AlbumID, row.ID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", "", fmt.Errorf("find album variant: %w", err)
	}

	albumID, err := w.ids.NewAlbumID()
	if err != nil {
		return "", "", err
	}
	newVariantID, err := w.ids.NewAlbumVariantID()
	if err != nil {
		return "", "", err
	}

	if err := q.InsertAlbum(ctx, sqlcgen.InsertAlbumParams{
		ID:          albumID,
		Title:       obs.AlbumTitle,
		ReleaseYear: sql.NullInt64{},
		GenresJson:  "[]",
		CreatedAt:   now,
		UpdatedAt:   now,
	}); err != nil {
		return "", "", fmt.Errorf("insert album: %w", err)
	}
	if err := q.InsertAlbumVariant(ctx, sqlcgen.InsertAlbumVariantParams{
		ID:          newVariantID,
		AlbumID:     albumID,
		Title:       obs.AlbumTitle,
		Edition:     sql.NullString{},
		ReleaseYear: sql.NullInt64{},
		CreatedAt:   now,
		UpdatedAt:   now,
	}); err != nil {
		return "", "", fmt.Errorf("insert album_variant: %w", err)
	}
	return albumID, newVariantID, nil
}

func (w *Writer) createSongAndTrack(
	ctx context.Context,
	q *sqlcgen.Queries,
	variantID string,
	obs scanner.FileObservation,
	now database.Timestamp,
) (string, string, error) {
	songID, err := w.ids.NewSongID()
	if err != nil {
		return "", "", err
	}
	trackID, err := w.ids.NewTrackID()
	if err != nil {
		return "", "", err
	}

	if err := q.InsertSong(ctx, sqlcgen.InsertSongParams{
		ID:        songID,
		Title:     obs.Title,
		CreatedAt: now,
		UpdatedAt: now,
	}); err != nil {
		return "", "", fmt.Errorf("insert song: %w", err)
	}
	if err := q.InsertTrack(ctx, sqlcgen.InsertTrackParams{
		ID:             trackID,
		AlbumVariantID: variantID,
		SongID:         songID,
		Title:          obs.Title,
		DiscNumber:     obs.DiscNumber,
		TrackNumber:    obs.TrackNumber,
		DurationMs:     obs.DurationMs,
		GenresJson:     "[]",
		CreatedAt:      now,
		UpdatedAt:      now,
	}); err != nil {
		return "", "", fmt.Errorf("insert track: %w", err)
	}
	return songID, trackID, nil
}

func sanitizeObservation(obs scanner.FileObservation) scanner.FileObservation {
	obs.RelPath = filepath.ToSlash(obs.RelPath)
	obs.Title = strings.TrimSpace(obs.Title)
	if obs.Title == "" {
		base := path.Base(obs.RelPath)
		obs.Title = strings.TrimSpace(strings.TrimSuffix(base, path.Ext(base)))
	}
	if obs.Title == "" {
		obs.Title = "Unknown Track"
	}

	obs.AlbumTitle = strings.TrimSpace(obs.AlbumTitle)
	if obs.AlbumTitle == "" {
		dir := path.Dir(obs.RelPath)
		if dir != "." && dir != "/" && dir != "" {
			obs.AlbumTitle = strings.TrimSpace(path.Base(dir))
		}
	}
	if obs.AlbumTitle == "" {
		obs.AlbumTitle = "Unknown Album"
	}

	if obs.DiscNumber < 1 {
		obs.DiscNumber = 1
	}
	if obs.TrackNumber < 0 {
		obs.TrackNumber = 0
	}
	if obs.DurationMs < 0 {
		obs.DurationMs = 0
	}
	if obs.ReleaseYear < 0 {
		obs.ReleaseYear = 0
	}
	if len(obs.Genres) > 0 {
		obs.Genres = metadata.NormalizeGenres(obs.Genres)
	}
	return obs
}

func directoryPrefix(relPath string) string {
	dir := path.Dir(filepath.ToSlash(relPath))
	if dir == "." || dir == "/" || dir == "" {
		return ""
	}
	return dir + "/"
}
