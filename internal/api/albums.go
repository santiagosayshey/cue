package api

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/santiagosayshey/cue/internal/database/sqlcgen"
)

// TrackItem represents a track inside an album listing response.
type TrackItem struct {
	ID          string `json:"id" doc:"Prefixed track ULID." example:"trk_01J00000000000000000000000"`
	Title       string `json:"title" doc:"Track title." example:"Silent Track"`
	DiscNumber  int64  `json:"disc_number" doc:"1-indexed disc number." example:"1"`
	TrackNumber int64  `json:"track_number" doc:"Track number on disc (0 if unset)." example:"1"`
	DurationMs  int64  `json:"duration_ms" doc:"Track duration in milliseconds." example:"1000"`
}

// AlbumItem represents a canonical album and its ordered tracks.
type AlbumItem struct {
	ID     string      `json:"id" doc:"Prefixed album ULID." example:"alb_01J00000000000000000000000"`
	Title  string      `json:"title" doc:"Album title." example:"Test Album"`
	Tracks []TrackItem `json:"tracks" doc:"Ordered tracks belonging to this album."`
}

// AlbumStore reads albums and tracks for HTTP browsing endpoints.
type AlbumStore interface {
	ListAlbums(ctx context.Context) ([]AlbumItem, error)
}

// SQLAlbumStore reads materialized albums and tracks from cue.db's Read pool.
type SQLAlbumStore struct {
	queries *sqlcgen.Queries
}

// NewSQLAlbumStore constructs a read-only SQLAlbumStore backed by cue.db's Read pool.
func NewSQLAlbumStore(readDB *sql.DB) *SQLAlbumStore {
	return &SQLAlbumStore{queries: sqlcgen.New(readDB)}
}

// ListAlbums returns all albums ordered by title and ID, with their ordered tracks attached.
func (s *SQLAlbumStore) ListAlbums(ctx context.Context) ([]AlbumItem, error) {
	albums, err := s.queries.ListAlbums(ctx)
	if err != nil {
		return nil, fmt.Errorf("list albums: %w", err)
	}

	tracks, err := s.queries.ListAlbumTracks(ctx)
	if err != nil {
		return nil, fmt.Errorf("list album tracks: %w", err)
	}

	tracksByAlbum := make(map[string][]TrackItem, len(albums))
	for _, tr := range tracks {
		tracksByAlbum[tr.AlbumID] = append(tracksByAlbum[tr.AlbumID], TrackItem{
			ID:          tr.ID,
			Title:       tr.Title,
			DiscNumber:  tr.DiscNumber,
			TrackNumber: tr.TrackNumber,
			DurationMs:  tr.DurationMs,
		})
	}

	items := make([]AlbumItem, 0, len(albums))
	for _, alb := range albums {
		albTracks := tracksByAlbum[alb.ID]
		if albTracks == nil {
			albTracks = []TrackItem{}
		}
		items = append(items, AlbumItem{
			ID:     alb.ID,
			Title:  alb.Title,
			Tracks: albTracks,
		})
	}
	return items, nil
}
