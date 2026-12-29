package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"

	"github.com/santiagosayshey/cue/internal/credits"
	"github.com/santiagosayshey/cue/internal/database/sqlcgen"
)

// ArtistRefItem represents a derived artist reference on an album response.
type ArtistRefItem struct {
	ID   string `json:"id" doc:"Prefixed artist ULID." example:"art_01J00000000000000000000000"`
	Name string `json:"name" doc:"Artist display name." example:"Pixies"`
}

// TrackCreditItem represents an ordered artist credit on a track response.
type TrackCreditItem struct {
	ArtistID   string `json:"artist_id" doc:"Prefixed artist ULID." example:"art_01J00000000000000000000000"`
	ArtistName string `json:"artist_name" doc:"Artist display name." example:"Pixies"`
	Role       string `json:"role" doc:"Credit role (primary, featured, guest, producer, engineer, mixer, composer, lyricist, conductor, remixer)." example:"primary"`
	Position   int    `json:"position" doc:"0-indexed explicit billing position." example:"0"`
}

// TrackItem represents a track inside an album listing response.
type TrackItem struct {
	ID          string            `json:"id" doc:"Prefixed track ULID." example:"trk_01J00000000000000000000000"`
	Title       string            `json:"title" doc:"Track title." example:"Silent Track"`
	DiscNumber  int64             `json:"disc_number" doc:"1-indexed disc number." example:"1"`
	TrackNumber int64             `json:"track_number" doc:"Track number on disc (0 if unset)." example:"1"`
	DurationMs  int64             `json:"duration_ms" doc:"Track duration in milliseconds." example:"1000"`
	Genres      []string          `json:"genres" doc:"Resolved genres for this track."`
	Credits     []TrackCreditItem `json:"credits" doc:"Ordered artist credits on this track."`
}

// AlbumItem represents a canonical album, its derived artists, and its ordered tracks.
type AlbumItem struct {
	ID             string          `json:"id" doc:"Prefixed album ULID." example:"alb_01J00000000000000000000000"`
	Title          string          `json:"title" doc:"Album title." example:"Test Album"`
	ReleaseYear    *int            `json:"release_year,omitempty" doc:"Resolved 4-digit release year, if known." example:"1989"`
	Genres         []string        `json:"genres" doc:"Resolved genres for this album."`
	PrimaryArtists []ArtistRefItem `json:"primary_artists" doc:"Primary artists derived strictly from track credits."`
	GuestArtists   []ArtistRefItem `json:"guest_artists" doc:"Guest artists derived strictly from track credits."`
	Tracks         []TrackItem     `json:"tracks" doc:"Ordered tracks belonging to this album."`
}

// AlbumStore reads albums and tracks for HTTP browsing endpoints.
type AlbumStore interface {
	ListAlbums(ctx context.Context) ([]AlbumItem, error)
}

// SQLAlbumStore reads materialized albums, tracks, and track credits from cue.db's Read pool.
type SQLAlbumStore struct {
	db      *sql.DB
	queries *sqlcgen.Queries
}

// NewSQLAlbumStore constructs a read-only SQLAlbumStore backed by cue.db's Read pool.
func NewSQLAlbumStore(readDB *sql.DB) *SQLAlbumStore {
	return &SQLAlbumStore{
		db:      readDB,
		queries: sqlcgen.New(readDB),
	}
}

// ListAlbums returns all albums ordered by title and ID, with derived artists and ordered tracks attached.
func (s *SQLAlbumStore) ListAlbums(ctx context.Context) ([]AlbumItem, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin read tx for albums: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	q := s.queries.WithTx(tx)

	albums, err := q.ListAlbums(ctx)
	if err != nil {
		return nil, fmt.Errorf("list albums: %w", err)
	}

	tracks, err := q.ListAlbumTracks(ctx)
	if err != nil {
		return nil, fmt.Errorf("list album tracks: %w", err)
	}

	creditRows, err := q.ListAllTrackCreditsWithArtists(ctx)
	if err != nil {
		return nil, fmt.Errorf("list album track credits: %w", err)
	}

	albumRows := make([]albumRowData, len(albums))
	for i, a := range albums {
		albumRows[i] = albumRowData{
			id:          a.ID,
			title:       a.Title,
			releaseYear: a.ReleaseYear,
			genresJSON:  a.GenresJson,
		}
	}
	creditsData := make([]creditRowData, len(creditRows))
	for i, r := range creditRows {
		creditsData[i] = creditRowData{
			trackID:    r.TrackID,
			artistID:   r.ArtistID,
			artistName: r.ArtistName,
			role:       r.Role,
			position:   r.Position,
		}
	}
	return buildAlbumItems(albumRows, tracks, creditsData)
}

type albumRowData struct {
	id          string
	title       string
	releaseYear sql.NullInt64
	genresJSON  string
}

type creditRowData struct {
	trackID    string
	artistID   string
	artistName string
	role       string
	position   int64
}

func buildAlbumItems(
	albums []albumRowData,
	tracks []sqlcgen.ListAlbumTracksRow,
	creditRows []creditRowData,
) ([]AlbumItem, error) {
	creditsByTrack := make(map[string][]TrackCreditItem)
	domainCreditsByTrack := make(map[string][]credits.TrackCredit)

	for _, cr := range creditRows {
		pos := int(cr.position)
		creditsByTrack[cr.trackID] = append(creditsByTrack[cr.trackID], TrackCreditItem{
			ArtistID:   cr.artistID,
			ArtistName: cr.artistName,
			Role:       cr.role,
			Position:   pos,
		})
		domainCreditsByTrack[cr.trackID] = append(domainCreditsByTrack[cr.trackID], credits.TrackCredit{
			ArtistID:   cr.artistID,
			ArtistName: cr.artistName,
			Role:       credits.Role(cr.role),
			Position:   pos,
		})
	}

	tracksByAlbum := make(map[string][]TrackItem, len(albums))
	domainTracksByAlbum := make(map[string][][]credits.TrackCredit, len(albums))
	for _, tr := range tracks {
		genres, err := decodeGenresJSON(tr.GenresJson)
		if err != nil {
			return nil, fmt.Errorf("decode track %q genres: %w", tr.ID, err)
		}
		trkCredits := creditsByTrack[tr.ID]
		if trkCredits == nil {
			trkCredits = []TrackCreditItem{}
		}
		tracksByAlbum[tr.AlbumID] = append(tracksByAlbum[tr.AlbumID], TrackItem{
			ID:          tr.ID,
			Title:       tr.Title,
			DiscNumber:  tr.DiscNumber,
			TrackNumber: tr.TrackNumber,
			DurationMs:  tr.DurationMs,
			Genres:      genres,
			Credits:     trkCredits,
		})
		domainTracksByAlbum[tr.AlbumID] = append(domainTracksByAlbum[tr.AlbumID], domainCreditsByTrack[tr.ID])
	}

	items := make([]AlbumItem, 0, len(albums))
	for _, alb := range albums {
		albTracks := tracksByAlbum[alb.id]
		if albTracks == nil {
			albTracks = []TrackItem{}
		}
		genres, err := decodeGenresJSON(alb.genresJSON)
		if err != nil {
			return nil, fmt.Errorf("decode album %q genres: %w", alb.id, err)
		}
		derived := credits.DeriveAlbumArtists(domainTracksByAlbum[alb.id])
		items = append(items, AlbumItem{
			ID:             alb.id,
			Title:          alb.title,
			ReleaseYear:    nullInt64ToIntPtr(alb.releaseYear),
			Genres:         genres,
			PrimaryArtists: toArtistRefItems(derived.Primary),
			GuestArtists:   toArtistRefItems(derived.Guest),
			Tracks:         albTracks,
		})
	}
	return items, nil
}

func toArtistRefItems(refs []credits.ArtistRef) []ArtistRefItem {
	out := make([]ArtistRefItem, len(refs))
	for i, r := range refs {
		out[i] = ArtistRefItem{ID: r.ID, Name: r.Name}
	}
	return out
}

func decodeGenresJSON(raw string) ([]string, error) {
	if raw == "" {
		return []string{}, nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	if out == nil {
		return []string{}, nil
	}
	return out, nil
}

func nullInt64ToIntPtr(v sql.NullInt64) *int {
	if !v.Valid || v.Int64 < math.MinInt || v.Int64 > math.MaxInt {
		return nil
	}
	n := int(v.Int64)
	return &n
}
