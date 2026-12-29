package writer

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/santiagosayshey/cue/internal/database"
	"github.com/santiagosayshey/cue/internal/database/sqlcgen"
	"github.com/santiagosayshey/cue/internal/metadata"
	"github.com/santiagosayshey/cue/internal/scanner"
)

const appMetaLayerPriorityKey = "layer_priority"

// SetAlbumLayer validates and upserts a sparse album layer for source, then refreshes
// the album's materialized columns inside a single BEGIN IMMEDIATE transaction.
func (w *Writer) SetAlbumLayer(ctx context.Context, albumID string, source string, layer metadata.AlbumLayer) error {
	if err := metadata.ValidateSource(source); err != nil {
		return err
	}
	if err := layer.Validate(); err != nil {
		return err
	}
	payload, err := marshalLayer(layer.Normalize())
	if err != nil {
		return fmt.Errorf("marshal album layer: %w", err)
	}

	now := database.NowTimestamp()
	return w.submit(ctx, func(txCtx context.Context, q *sqlcgen.Queries) error {
		existing, err := q.GetAlbumByID(txCtx, albumID)
		if err != nil {
			return fmt.Errorf("load album %q: %w", albumID, err)
		}
		if err := q.UpsertAlbumLayer(txCtx, sqlcgen.UpsertAlbumLayerParams{
			AlbumID:   albumID,
			Source:    source,
			Payload:   payload,
			UpdatedAt: now,
		}); err != nil {
			return fmt.Errorf("upsert album layer (%q, %q): %w", albumID, source, err)
		}
		return w.rematerializeAlbum(txCtx, q, albumID, existing.Title, now)
	})
}

// DeleteAlbumLayer removes source's album layer and recomputes the album's materialized columns.
func (w *Writer) DeleteAlbumLayer(ctx context.Context, albumID string, source string) error {
	if err := metadata.ValidateSource(source); err != nil {
		return err
	}

	now := database.NowTimestamp()
	return w.submit(ctx, func(txCtx context.Context, q *sqlcgen.Queries) error {
		existing, err := q.GetAlbumByID(txCtx, albumID)
		if err != nil {
			return fmt.Errorf("load album %q: %w", albumID, err)
		}
		rowsAffected, err := q.DeleteAlbumLayer(txCtx, sqlcgen.DeleteAlbumLayerParams{
			AlbumID: albumID,
			Source:  source,
		})
		if err != nil {
			return fmt.Errorf("delete album layer (%q, %q): %w", albumID, source, err)
		}
		if rowsAffected == 0 {
			return nil
		}
		return w.rematerializeAlbum(txCtx, q, albumID, existing.Title, now)
	})
}

// SetAlbumVariantLayer validates and upserts a sparse album variant layer for source,
// then refreshes the variant's materialized columns.
func (w *Writer) SetAlbumVariantLayer(ctx context.Context, variantID string, source string, layer metadata.AlbumVariantLayer) error {
	if err := metadata.ValidateSource(source); err != nil {
		return err
	}
	if err := layer.Validate(); err != nil {
		return err
	}
	payload, err := marshalLayer(layer.Normalize())
	if err != nil {
		return fmt.Errorf("marshal album_variant layer: %w", err)
	}

	now := database.NowTimestamp()
	return w.submit(ctx, func(txCtx context.Context, q *sqlcgen.Queries) error {
		existing, err := q.GetAlbumVariantByID(txCtx, variantID)
		if err != nil {
			return fmt.Errorf("load album_variant %q: %w", variantID, err)
		}
		if err := q.UpsertAlbumVariantLayer(txCtx, sqlcgen.UpsertAlbumVariantLayerParams{
			AlbumVariantID: variantID,
			Source:         source,
			Payload:        payload,
			UpdatedAt:      now,
		}); err != nil {
			return fmt.Errorf("upsert album_variant layer (%q, %q): %w", variantID, source, err)
		}
		return w.rematerializeAlbumVariant(txCtx, q, variantID, existing.Title, now)
	})
}

// DeleteAlbumVariantLayer removes source's album variant layer and recomputes materialized columns.
func (w *Writer) DeleteAlbumVariantLayer(ctx context.Context, variantID string, source string) error {
	if err := metadata.ValidateSource(source); err != nil {
		return err
	}

	now := database.NowTimestamp()
	return w.submit(ctx, func(txCtx context.Context, q *sqlcgen.Queries) error {
		existing, err := q.GetAlbumVariantByID(txCtx, variantID)
		if err != nil {
			return fmt.Errorf("load album_variant %q: %w", variantID, err)
		}
		rowsAffected, err := q.DeleteAlbumVariantLayer(txCtx, sqlcgen.DeleteAlbumVariantLayerParams{
			AlbumVariantID: variantID,
			Source:         source,
		})
		if err != nil {
			return fmt.Errorf("delete album_variant layer (%q, %q): %w", variantID, source, err)
		}
		if rowsAffected == 0 {
			return nil
		}
		return w.rematerializeAlbumVariant(txCtx, q, variantID, existing.Title, now)
	})
}

// SetSongLayer validates and upserts a sparse song layer for source, then refreshes
// the song's materialized columns.
func (w *Writer) SetSongLayer(ctx context.Context, songID string, source string, layer metadata.SongLayer) error {
	if err := metadata.ValidateSource(source); err != nil {
		return err
	}
	if err := layer.Validate(); err != nil {
		return err
	}
	payload, err := marshalLayer(layer.Normalize())
	if err != nil {
		return fmt.Errorf("marshal song layer: %w", err)
	}

	now := database.NowTimestamp()
	return w.submit(ctx, func(txCtx context.Context, q *sqlcgen.Queries) error {
		existing, err := q.GetSongByID(txCtx, songID)
		if err != nil {
			return fmt.Errorf("load song %q: %w", songID, err)
		}
		if err := q.UpsertSongLayer(txCtx, sqlcgen.UpsertSongLayerParams{
			SongID:    songID,
			Source:    source,
			Payload:   payload,
			UpdatedAt: now,
		}); err != nil {
			return fmt.Errorf("upsert song layer (%q, %q): %w", songID, source, err)
		}
		return w.rematerializeSong(txCtx, q, songID, existing.Title, now)
	})
}

// DeleteSongLayer removes source's song layer and recomputes the song's materialized columns.
func (w *Writer) DeleteSongLayer(ctx context.Context, songID string, source string) error {
	if err := metadata.ValidateSource(source); err != nil {
		return err
	}

	now := database.NowTimestamp()
	return w.submit(ctx, func(txCtx context.Context, q *sqlcgen.Queries) error {
		existing, err := q.GetSongByID(txCtx, songID)
		if err != nil {
			return fmt.Errorf("load song %q: %w", songID, err)
		}
		rowsAffected, err := q.DeleteSongLayer(txCtx, sqlcgen.DeleteSongLayerParams{
			SongID: songID,
			Source: source,
		})
		if err != nil {
			return fmt.Errorf("delete song layer (%q, %q): %w", songID, source, err)
		}
		if rowsAffected == 0 {
			return nil
		}
		return w.rematerializeSong(txCtx, q, songID, existing.Title, now)
	})
}

// SetTrackLayer validates and upserts a sparse track layer for source, then refreshes
// the track's materialized columns.
func (w *Writer) SetTrackLayer(ctx context.Context, trackID string, source string, layer metadata.TrackLayer) error {
	if err := metadata.ValidateSource(source); err != nil {
		return err
	}
	if err := layer.Validate(); err != nil {
		return err
	}
	payload, err := marshalLayer(layer.Normalize())
	if err != nil {
		return fmt.Errorf("marshal track layer: %w", err)
	}

	now := database.NowTimestamp()
	return w.submit(ctx, func(txCtx context.Context, q *sqlcgen.Queries) error {
		existing, err := q.GetTrackByID(txCtx, trackID)
		if err != nil {
			return fmt.Errorf("load track %q: %w", trackID, err)
		}
		if err := q.UpsertTrackLayer(txCtx, sqlcgen.UpsertTrackLayerParams{
			TrackID:   trackID,
			Source:    source,
			Payload:   payload,
			UpdatedAt: now,
		}); err != nil {
			return fmt.Errorf("upsert track layer (%q, %q): %w", trackID, source, err)
		}
		return w.rematerializeTrack(txCtx, q, trackID, existing.Title, existing.DiscNumber, existing.TrackNumber, now)
	})
}

// DeleteTrackLayer removes source's track layer and recomputes the track's materialized columns.
func (w *Writer) DeleteTrackLayer(ctx context.Context, trackID string, source string) error {
	if err := metadata.ValidateSource(source); err != nil {
		return err
	}

	now := database.NowTimestamp()
	return w.submit(ctx, func(txCtx context.Context, q *sqlcgen.Queries) error {
		existing, err := q.GetTrackByID(txCtx, trackID)
		if err != nil {
			return fmt.Errorf("load track %q: %w", trackID, err)
		}
		rowsAffected, err := q.DeleteTrackLayer(txCtx, sqlcgen.DeleteTrackLayerParams{
			TrackID: trackID,
			Source:  source,
		})
		if err != nil {
			return fmt.Errorf("delete track layer (%q, %q): %w", trackID, source, err)
		}
		if rowsAffected == 0 {
			return nil
		}
		return w.rematerializeTrack(txCtx, q, trackID, existing.Title, existing.DiscNumber, existing.TrackNumber, now)
	})
}

// RecomputeAll updates the active layer priority, recomputes materialized rows for all entities
// that have stored layers (preserving existing materialized values defensively for entities with
// zero stored layers), and persists the applied priority in app_meta["layer_priority"] atomically.
func (w *Writer) RecomputeAll(ctx context.Context, priority []string) error {
	if err := metadata.ValidatePriority(priority); err != nil {
		return err
	}
	nextPriority := slices.Clone(priority)
	encodedPriority, err := json.Marshal(nextPriority)
	if err != nil {
		return fmt.Errorf("marshal layer_priority: %w", err)
	}

	now := database.NowTimestamp()
	return w.submitWithCommitHook(ctx, func(txCtx context.Context, q *sqlcgen.Queries) error {
		if err := recomputeAlbums(txCtx, q, nextPriority, now); err != nil {
			return err
		}
		if err := recomputeAlbumVariants(txCtx, q, nextPriority, now); err != nil {
			return err
		}
		if err := recomputeSongs(txCtx, q, nextPriority, now); err != nil {
			return err
		}
		if err := recomputeTracks(txCtx, q, nextPriority, now); err != nil {
			return err
		}
		if err := q.UpsertAppMeta(txCtx, sqlcgen.UpsertAppMetaParams{
			Key:   appMetaLayerPriorityKey,
			Value: string(encodedPriority),
		}); err != nil {
			return fmt.Errorf("save app_meta[%s]: %w", appMetaLayerPriorityKey, err)
		}
		return nil
	}, func() {
		w.layerPriority = nextPriority
	})
}

// SyncLayerPriority compares the configured layer priority against app_meta["layer_priority"]
// on readDB and runs RecomputeAll via w when missing or changed. It reports whether a
// recomputation was performed.
func SyncLayerPriority(ctx context.Context, readDB *sql.DB, w *Writer, priority []string) (bool, error) {
	if err := metadata.ValidatePriority(priority); err != nil {
		return false, err
	}
	encoded, err := json.Marshal(priority)
	if err != nil {
		return false, fmt.Errorf("marshal layer_priority: %w", err)
	}

	stored, err := sqlcgen.New(readDB).GetAppMeta(ctx, appMetaLayerPriorityKey)
	if err == nil && stored.Value == string(encoded) {
		return false, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("read app_meta[%s]: %w", appMetaLayerPriorityKey, err)
	}

	if err := w.RecomputeAll(ctx, priority); err != nil {
		return false, err
	}
	return true, nil
}

type touchedEntity struct {
	title         string
	releaseYear   int
	touchedTracks map[string]struct{}
}

type fileLayerBatch struct {
	albums       map[string]*touchedEntity
	albumOrder   []string
	variants     map[string]*touchedEntity
	variantOrder []string
}

func newFileLayerBatch() *fileLayerBatch {
	return &fileLayerBatch{
		albums:   make(map[string]*touchedEntity),
		variants: make(map[string]*touchedEntity),
	}
}

func (b *fileLayerBatch) record(albumID string, variantID string, trackID string, obs scanner.FileObservation) {
	alb, ok := b.albums[albumID]
	if !ok {
		alb = &touchedEntity{touchedTracks: make(map[string]struct{})}
		b.albums[albumID] = alb
		b.albumOrder = append(b.albumOrder, albumID)
	}
	alb.title = obs.AlbumTitle
	if alb.releaseYear == 0 && obs.ReleaseYear > 0 {
		alb.releaseYear = obs.ReleaseYear
	}
	alb.touchedTracks[trackID] = struct{}{}

	variant, ok := b.variants[variantID]
	if !ok {
		variant = &touchedEntity{touchedTracks: make(map[string]struct{})}
		b.variants[variantID] = variant
		b.variantOrder = append(b.variantOrder, variantID)
	}
	variant.title = obs.AlbumTitle
	if variant.releaseYear == 0 && obs.ReleaseYear > 0 {
		variant.releaseYear = obs.ReleaseYear
	}
	variant.touchedTracks[trackID] = struct{}{}
}

func (w *Writer) applyTrackAndSongFileLayers(
	ctx context.Context,
	q *sqlcgen.Queries,
	songID string,
	trackID string,
	obs scanner.FileObservation,
	now database.Timestamp,
) error {
	songLayer := metadata.SongLayer{
		Title: metadata.Set(obs.Title),
	}
	songPayload, err := marshalLayer(songLayer.Normalize())
	if err != nil {
		return fmt.Errorf("marshal song file layer: %w", err)
	}
	if err := q.UpsertSongLayer(ctx, sqlcgen.UpsertSongLayerParams{
		SongID:    songID,
		Source:    metadata.SourceFile,
		Payload:   songPayload,
		UpdatedAt: now,
	}); err != nil {
		return fmt.Errorf("upsert song file layer: %w", err)
	}
	if err := w.rematerializeSong(ctx, q, songID, obs.Title, now); err != nil {
		return err
	}

	trkLayer := metadata.TrackLayer{
		Title:       metadata.Set(obs.Title),
		DiscNumber:  metadata.Set(obs.DiscNumber),
		TrackNumber: metadata.Set(obs.TrackNumber),
	}
	if len(obs.Genres) > 0 {
		trkLayer.Genres = metadata.Set(obs.Genres)
	}
	if len(obs.Credits) > 0 {
		resolvedCredits, err := w.resolveRawCredits(ctx, q, obs.Credits, now)
		if err != nil {
			return fmt.Errorf("resolve track credits %q: %w", trackID, err)
		}
		if len(resolvedCredits) > 0 {
			trkLayer.Credits = metadata.Set(resolvedCredits)
		}
	}
	trkPayload, err := marshalLayer(trkLayer.Normalize())
	if err != nil {
		return fmt.Errorf("marshal track file layer: %w", err)
	}
	if err := q.UpsertTrackLayer(ctx, sqlcgen.UpsertTrackLayerParams{
		TrackID:   trackID,
		Source:    metadata.SourceFile,
		Payload:   trkPayload,
		UpdatedAt: now,
	}); err != nil {
		return fmt.Errorf("upsert track file layer: %w", err)
	}
	return w.rematerializeTrack(ctx, q, trackID, obs.Title, obs.DiscNumber, obs.TrackNumber, now)
}

func (w *Writer) flushBatchAlbumLayers(
	ctx context.Context,
	q *sqlcgen.Queries,
	batch *fileLayerBatch,
	now database.Timestamp,
) error {
	for _, albumID := range batch.albumOrder {
		if err := w.flushAlbumFileLayer(ctx, q, albumID, batch.albums[albumID], now); err != nil {
			return err
		}
	}
	for _, variantID := range batch.variantOrder {
		if err := w.flushAlbumVariantFileLayer(ctx, q, variantID, batch.variants[variantID], now); err != nil {
			return err
		}
	}
	return nil
}

func (w *Writer) flushAlbumFileLayer(
	ctx context.Context,
	q *sqlcgen.Queries,
	albumID string,
	touched *touchedEntity,
	now database.Timestamp,
) error {
	totalTracks, err := q.CountTracksByAlbumID(ctx, albumID)
	if err != nil {
		return fmt.Errorf("count tracks for album %q: %w", albumID, err)
	}

	releaseYear, err := resolveAlbumFileYear(ctx, q, albumID, touched, totalTracks)
	if err != nil {
		return err
	}

	genres, err := aggregateAlbumFileGenres(ctx, q, albumID)
	if err != nil {
		return err
	}

	albLayer := metadata.AlbumLayer{
		Title: metadata.Set(touched.title),
	}
	if releaseYear > 0 {
		albLayer.ReleaseYear = metadata.Set(releaseYear)
	}
	if len(genres) > 0 {
		albLayer.Genres = metadata.Set(genres)
	}

	payload, err := marshalLayer(albLayer.Normalize())
	if err != nil {
		return fmt.Errorf("marshal album file layer: %w", err)
	}
	if err := q.UpsertAlbumLayer(ctx, sqlcgen.UpsertAlbumLayerParams{
		AlbumID:   albumID,
		Source:    metadata.SourceFile,
		Payload:   payload,
		UpdatedAt: now,
	}); err != nil {
		return fmt.Errorf("upsert album file layer: %w", err)
	}
	return w.rematerializeAlbum(ctx, q, albumID, touched.title, now)
}

func (w *Writer) flushAlbumVariantFileLayer(
	ctx context.Context,
	q *sqlcgen.Queries,
	variantID string,
	touched *touchedEntity,
	now database.Timestamp,
) error {
	totalTracks, err := q.CountTracksByVariantID(ctx, variantID)
	if err != nil {
		return fmt.Errorf("count tracks for album_variant %q: %w", variantID, err)
	}

	releaseYear, err := resolveVariantFileYear(ctx, q, variantID, touched, totalTracks)
	if err != nil {
		return err
	}

	varLayer := metadata.AlbumVariantLayer{
		Title: metadata.Set(touched.title),
	}
	if releaseYear > 0 {
		varLayer.ReleaseYear = metadata.Set(releaseYear)
	}

	payload, err := marshalLayer(varLayer.Normalize())
	if err != nil {
		return fmt.Errorf("marshal album_variant file layer: %w", err)
	}
	if err := q.UpsertAlbumVariantLayer(ctx, sqlcgen.UpsertAlbumVariantLayerParams{
		AlbumVariantID: variantID,
		Source:         metadata.SourceFile,
		Payload:        payload,
		UpdatedAt:      now,
	}); err != nil {
		return fmt.Errorf("upsert album_variant file layer: %w", err)
	}
	return w.rematerializeAlbumVariant(ctx, q, variantID, touched.title, now)
}

func resolveAlbumFileYear(
	ctx context.Context,
	q *sqlcgen.Queries,
	albumID string,
	touched *touchedEntity,
	totalTracks int64,
) (int, error) {
	if touched.releaseYear > 0 {
		return touched.releaseYear, nil
	}
	if int64(len(touched.touchedTracks)) >= totalTracks {
		return 0, nil
	}
	existing, err := q.GetAlbumLayer(ctx, sqlcgen.GetAlbumLayerParams{
		AlbumID: albumID,
		Source:  metadata.SourceFile,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("load album file layer %q: %w", albumID, err)
	}
	var layer metadata.AlbumLayer
	if err := json.Unmarshal([]byte(existing.Payload), &layer); err != nil {
		return 0, fmt.Errorf("decode album file layer %q: %w", albumID, err)
	}
	if layer.ReleaseYear.State == metadata.FieldSet && layer.ReleaseYear.Value > 0 {
		return layer.ReleaseYear.Value, nil
	}
	return 0, nil
}

func resolveVariantFileYear(
	ctx context.Context,
	q *sqlcgen.Queries,
	variantID string,
	touched *touchedEntity,
	totalTracks int64,
) (int, error) {
	if touched.releaseYear > 0 {
		return touched.releaseYear, nil
	}
	if int64(len(touched.touchedTracks)) >= totalTracks {
		return 0, nil
	}
	existing, err := q.GetAlbumVariantLayer(ctx, sqlcgen.GetAlbumVariantLayerParams{
		AlbumVariantID: variantID,
		Source:         metadata.SourceFile,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("load album_variant file layer %q: %w", variantID, err)
	}
	var layer metadata.AlbumVariantLayer
	if err := json.Unmarshal([]byte(existing.Payload), &layer); err != nil {
		return 0, fmt.Errorf("decode album_variant file layer %q: %w", variantID, err)
	}
	if layer.ReleaseYear.State == metadata.FieldSet && layer.ReleaseYear.Value > 0 {
		return layer.ReleaseYear.Value, nil
	}
	return 0, nil
}

func aggregateAlbumFileGenres(ctx context.Context, q *sqlcgen.Queries, albumID string) ([]string, error) {
	rows, err := q.ListTrackFileLayersByAlbumID(ctx, albumID)
	if err != nil {
		return nil, fmt.Errorf("list track file layers for album %q: %w", albumID, err)
	}
	var combined []string
	for _, row := range rows {
		var layer metadata.TrackLayer
		if err := json.Unmarshal([]byte(row.Payload), &layer); err != nil {
			return nil, fmt.Errorf("decode track file layer %q: %w", row.TrackID, err)
		}
		if layer.Genres.State == metadata.FieldSet {
			combined = append(combined, layer.Genres.Value...)
		}
	}
	return metadata.NormalizeGenres(combined), nil
}

func (w *Writer) rematerializeAlbum(
	ctx context.Context,
	q *sqlcgen.Queries,
	albumID string,
	fallbackTitle string,
	now database.Timestamp,
) error {
	rows, err := q.ListAlbumLayersByAlbumID(ctx, albumID)
	if err != nil {
		return fmt.Errorf("list album layers %q: %w", albumID, err)
	}
	layers := make(map[string]metadata.AlbumLayer, len(rows))
	for _, row := range rows {
		var layer metadata.AlbumLayer
		if err := json.Unmarshal([]byte(row.Payload), &layer); err != nil {
			return fmt.Errorf("decode album layer (%q, %q): %w", albumID, row.Source, err)
		}
		layers[row.Source] = layer
	}
	return writeResolvedAlbum(ctx, q, albumID, metadata.MergeAlbumWithFallback(layers, w.layerPriority, fallbackTitle), now)
}

func (w *Writer) rematerializeAlbumVariant(
	ctx context.Context,
	q *sqlcgen.Queries,
	variantID string,
	fallbackTitle string,
	now database.Timestamp,
) error {
	rows, err := q.ListAlbumVariantLayersByVariantID(ctx, variantID)
	if err != nil {
		return fmt.Errorf("list album_variant layers %q: %w", variantID, err)
	}
	layers := make(map[string]metadata.AlbumVariantLayer, len(rows))
	for _, row := range rows {
		var layer metadata.AlbumVariantLayer
		if err := json.Unmarshal([]byte(row.Payload), &layer); err != nil {
			return fmt.Errorf("decode album_variant layer (%q, %q): %w", variantID, row.Source, err)
		}
		layers[row.Source] = layer
	}
	return writeResolvedAlbumVariant(ctx, q, variantID, metadata.MergeAlbumVariantWithFallback(layers, w.layerPriority, fallbackTitle), now)
}

func (w *Writer) rematerializeSong(
	ctx context.Context,
	q *sqlcgen.Queries,
	songID string,
	fallbackTitle string,
	now database.Timestamp,
) error {
	rows, err := q.ListSongLayersBySongID(ctx, songID)
	if err != nil {
		return fmt.Errorf("list song layers %q: %w", songID, err)
	}
	layers := make(map[string]metadata.SongLayer, len(rows))
	for _, row := range rows {
		var layer metadata.SongLayer
		if err := json.Unmarshal([]byte(row.Payload), &layer); err != nil {
			return fmt.Errorf("decode song layer (%q, %q): %w", songID, row.Source, err)
		}
		layers[row.Source] = layer
	}
	return writeResolvedSong(ctx, q, songID, metadata.MergeSongWithFallback(layers, w.layerPriority, fallbackTitle), now)
}

func (w *Writer) rematerializeTrack(
	ctx context.Context,
	q *sqlcgen.Queries,
	trackID string,
	fallbackTitle string,
	fallbackDisc int64,
	fallbackTrack int64,
	now database.Timestamp,
) error {
	rows, err := q.ListTrackLayersByTrackID(ctx, trackID)
	if err != nil {
		return fmt.Errorf("list track layers %q: %w", trackID, err)
	}
	layers := make(map[string]metadata.TrackLayer, len(rows))
	for _, row := range rows {
		var layer metadata.TrackLayer
		if err := json.Unmarshal([]byte(row.Payload), &layer); err != nil {
			return fmt.Errorf("decode track layer (%q, %q): %w", trackID, row.Source, err)
		}
		layers[row.Source] = layer
	}
	resolved := metadata.MergeTrackWithFallback(layers, w.layerPriority, fallbackTitle, fallbackDisc, fallbackTrack)
	return writeResolvedTrack(ctx, q, trackID, resolved, now)
}

func recomputeAlbums(ctx context.Context, q *sqlcgen.Queries, priority []string, now database.Timestamp) error {
	albums, err := q.ListAlbums(ctx)
	if err != nil {
		return fmt.Errorf("list albums for recompute: %w", err)
	}
	allLayers, err := q.ListAllAlbumLayers(ctx)
	if err != nil {
		return fmt.Errorf("list all album layers: %w", err)
	}

	byAlbum := make(map[string]map[string]metadata.AlbumLayer, len(albums))
	for _, row := range allLayers {
		var layer metadata.AlbumLayer
		if err := json.Unmarshal([]byte(row.Payload), &layer); err != nil {
			return fmt.Errorf("decode album layer (%q, %q): %w", row.AlbumID, row.Source, err)
		}
		if byAlbum[row.AlbumID] == nil {
			byAlbum[row.AlbumID] = make(map[string]metadata.AlbumLayer)
		}
		byAlbum[row.AlbumID][row.Source] = layer
	}

	for _, alb := range albums {
		layers := byAlbum[alb.ID]
		if len(layers) == 0 {
			continue
		}
		resolved := metadata.MergeAlbumWithFallback(layers, priority, alb.Title)
		if err := writeResolvedAlbum(ctx, q, alb.ID, resolved, now); err != nil {
			return err
		}
	}
	return nil
}

func recomputeAlbumVariants(ctx context.Context, q *sqlcgen.Queries, priority []string, now database.Timestamp) error {
	variants, err := q.ListAlbumVariants(ctx)
	if err != nil {
		return fmt.Errorf("list album_variants for recompute: %w", err)
	}
	allLayers, err := q.ListAllAlbumVariantLayers(ctx)
	if err != nil {
		return fmt.Errorf("list all album_variant layers: %w", err)
	}

	byVariant := make(map[string]map[string]metadata.AlbumVariantLayer, len(variants))
	for _, row := range allLayers {
		var layer metadata.AlbumVariantLayer
		if err := json.Unmarshal([]byte(row.Payload), &layer); err != nil {
			return fmt.Errorf("decode album_variant layer (%q, %q): %w", row.AlbumVariantID, row.Source, err)
		}
		if byVariant[row.AlbumVariantID] == nil {
			byVariant[row.AlbumVariantID] = make(map[string]metadata.AlbumVariantLayer)
		}
		byVariant[row.AlbumVariantID][row.Source] = layer
	}

	for _, variant := range variants {
		layers := byVariant[variant.ID]
		if len(layers) == 0 {
			continue
		}
		resolved := metadata.MergeAlbumVariantWithFallback(layers, priority, variant.Title)
		if err := writeResolvedAlbumVariant(ctx, q, variant.ID, resolved, now); err != nil {
			return err
		}
	}
	return nil
}

func recomputeSongs(ctx context.Context, q *sqlcgen.Queries, priority []string, now database.Timestamp) error {
	songs, err := q.ListSongs(ctx)
	if err != nil {
		return fmt.Errorf("list songs for recompute: %w", err)
	}
	allLayers, err := q.ListAllSongLayers(ctx)
	if err != nil {
		return fmt.Errorf("list all song layers: %w", err)
	}

	bySong := make(map[string]map[string]metadata.SongLayer, len(songs))
	for _, row := range allLayers {
		var layer metadata.SongLayer
		if err := json.Unmarshal([]byte(row.Payload), &layer); err != nil {
			return fmt.Errorf("decode song layer (%q, %q): %w", row.SongID, row.Source, err)
		}
		if bySong[row.SongID] == nil {
			bySong[row.SongID] = make(map[string]metadata.SongLayer)
		}
		bySong[row.SongID][row.Source] = layer
	}

	for _, song := range songs {
		layers := bySong[song.ID]
		if len(layers) == 0 {
			continue
		}
		resolved := metadata.MergeSongWithFallback(layers, priority, song.Title)
		if err := writeResolvedSong(ctx, q, song.ID, resolved, now); err != nil {
			return err
		}
	}
	return nil
}

func recomputeTracks(ctx context.Context, q *sqlcgen.Queries, priority []string, now database.Timestamp) error {
	tracks, err := q.ListTracks(ctx)
	if err != nil {
		return fmt.Errorf("list tracks for recompute: %w", err)
	}
	allLayers, err := q.ListAllTrackLayers(ctx)
	if err != nil {
		return fmt.Errorf("list all track layers: %w", err)
	}

	byTrack := make(map[string]map[string]metadata.TrackLayer, len(tracks))
	for _, row := range allLayers {
		var layer metadata.TrackLayer
		if err := json.Unmarshal([]byte(row.Payload), &layer); err != nil {
			return fmt.Errorf("decode track layer (%q, %q): %w", row.TrackID, row.Source, err)
		}
		if byTrack[row.TrackID] == nil {
			byTrack[row.TrackID] = make(map[string]metadata.TrackLayer)
		}
		byTrack[row.TrackID][row.Source] = layer
	}

	for _, trk := range tracks {
		layers := byTrack[trk.ID]
		if len(layers) == 0 {
			continue
		}
		resolved := metadata.MergeTrackWithFallback(layers, priority, trk.Title, trk.DiscNumber, trk.TrackNumber)
		if err := writeResolvedTrack(ctx, q, trk.ID, resolved, now); err != nil {
			return err
		}
	}
	return nil
}

func writeResolvedAlbum(
	ctx context.Context,
	q *sqlcgen.Queries,
	albumID string,
	resolved metadata.ResolvedAlbum,
	now database.Timestamp,
) error {
	genresJSON, err := encodeGenresJSON(resolved.Genres)
	if err != nil {
		return fmt.Errorf("encode album genres %q: %w", albumID, err)
	}
	if err := q.UpdateAlbumMaterialized(ctx, sqlcgen.UpdateAlbumMaterializedParams{
		Title:       resolved.Title,
		ReleaseYear: nullIntFromPtr(resolved.ReleaseYear),
		GenresJson:  genresJSON,
		UpdatedAt:   now,
		ID:          albumID,
	}); err != nil {
		return fmt.Errorf("update materialized album %q: %w", albumID, err)
	}
	return nil
}

func writeResolvedAlbumVariant(
	ctx context.Context,
	q *sqlcgen.Queries,
	variantID string,
	resolved metadata.ResolvedAlbumVariant,
	now database.Timestamp,
) error {
	if err := q.UpdateAlbumVariantMaterialized(ctx, sqlcgen.UpdateAlbumVariantMaterializedParams{
		Title:       resolved.Title,
		Edition:     nullStringFromPtr(resolved.Edition),
		ReleaseYear: nullIntFromPtr(resolved.ReleaseYear),
		UpdatedAt:   now,
		ID:          variantID,
	}); err != nil {
		return fmt.Errorf("update materialized album_variant %q: %w", variantID, err)
	}
	return nil
}

func writeResolvedSong(
	ctx context.Context,
	q *sqlcgen.Queries,
	songID string,
	resolved metadata.ResolvedSong,
	now database.Timestamp,
) error {
	if err := q.UpdateSongMaterialized(ctx, sqlcgen.UpdateSongMaterializedParams{
		Title:     resolved.Title,
		UpdatedAt: now,
		ID:        songID,
	}); err != nil {
		return fmt.Errorf("update materialized song %q: %w", songID, err)
	}
	return nil
}

func writeResolvedTrack(
	ctx context.Context,
	q *sqlcgen.Queries,
	trackID string,
	resolved metadata.ResolvedTrack,
	now database.Timestamp,
) error {
	if err := resolved.Validate(); err != nil {
		return fmt.Errorf("validate resolved track %q: %w", trackID, err)
	}
	genresJSON, err := encodeGenresJSON(resolved.Genres)
	if err != nil {
		return fmt.Errorf("encode track genres %q: %w", trackID, err)
	}
	if err := q.UpdateTrackMaterialized(ctx, sqlcgen.UpdateTrackMaterializedParams{
		Title:       resolved.Title,
		DiscNumber:  resolved.DiscNumber,
		TrackNumber: resolved.TrackNumber,
		GenresJson:  genresJSON,
		UpdatedAt:   now,
		ID:          trackID,
	}); err != nil {
		return fmt.Errorf("update materialized track %q: %w", trackID, err)
	}
	if err := q.DeleteTrackCreditsByTrackID(ctx, trackID); err != nil {
		return fmt.Errorf("clear track_credits %q: %w", trackID, err)
	}
	for _, entry := range resolved.Credits {
		if err := q.InsertTrackCredit(ctx, sqlcgen.InsertTrackCreditParams{
			TrackID:  trackID,
			ArtistID: entry.ArtistID,
			Role:     string(entry.Role),
			Position: int64(entry.Position),
		}); err != nil {
			return fmt.Errorf("insert track_credit (%q, %q, %q): %w", trackID, entry.ArtistID, entry.Role, err)
		}
	}
	return nil
}

func marshalLayer(layer any) (string, error) {
	raw, err := json.Marshal(layer)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func encodeGenresJSON(genres []string) (string, error) {
	if genres == nil {
		genres = []string{}
	}
	raw, err := json.Marshal(genres)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func nullIntFromPtr(v *int) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*v), Valid: true}
}

func nullStringFromPtr(v *string) sql.NullString {
	if v == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *v, Valid: true}
}
