package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/santiagosayshey/cue/internal/credits"
	"github.com/santiagosayshey/cue/internal/database/sqlcgen"
)

// ErrArtistNotFound indicates no artist exists for the requested ID.
var ErrArtistNotFound = errors.New("artist not found")

// ArtistItem represents a summary artist row in GET /api/cue/v1/artists.
type ArtistItem struct {
	ID       string `json:"id" doc:"Prefixed artist ULID." example:"art_01J00000000000000000000000"`
	Name     string `json:"name" doc:"Artist display name." example:"Pixies"`
	SortName string `json:"sort_name" doc:"Sort key for artist ordering." example:"Pixies"`
	Kind     string `json:"kind" doc:"Artist graph node kind (person, group, persona, unknown)." example:"group"`
}

// ArtistRelationItem represents a directed artist graph edge relative to the queried artist.
type ArtistRelationItem struct {
	ArtistID   string `json:"artist_id" doc:"Related artist ULID." example:"art_01J00000000000000000000000"`
	ArtistName string `json:"artist_name" doc:"Related artist display name." example:"Charles Thompson"`
	Kind       string `json:"kind" doc:"Related artist kind (person, group, persona, unknown)." example:"person"`
	Relation   string `json:"relation" doc:"Relation type (member, persona)." example:"member"`
	Direction  string `json:"direction" doc:"Edge direction relative to the requested artist (outgoing, incoming)." example:"incoming"`
}

// ArtistDetail is the payload returned by GET /api/cue/v1/artists/{id}.
type ArtistDetail struct {
	ID        string               `json:"id" doc:"Prefixed artist ULID." example:"art_01J00000000000000000000000"`
	Name      string               `json:"name" doc:"Artist display name." example:"Pixies"`
	SortName  string               `json:"sort_name" doc:"Sort key for artist ordering." example:"Pixies"`
	Kind      string               `json:"kind" doc:"Artist graph node kind (person, group, persona, unknown)." example:"group"`
	Relations []ArtistRelationItem `json:"relations" doc:"Graph relations connecting this artist to people, groups, or personas."`
	Albums    []AlbumItem          `json:"albums" doc:"Main discography albums where this artist holds at least one primary track credit."`
	AppearsOn []AlbumItem          `json:"appears_on" doc:"Albums where this artist holds featured or guest credits and zero primary credits."`
}

// ArtistStore reads artists, relations, and derived artist discographies for HTTP endpoints.
type ArtistStore interface {
	ListArtists(ctx context.Context) ([]ArtistItem, error)
	GetArtist(ctx context.Context, id string) (ArtistDetail, error)
}

// SQLArtistStore reads artists and derived discographies from cue.db's Read pool.
type SQLArtistStore struct {
	db      *sql.DB
	queries *sqlcgen.Queries
}

// NewSQLArtistStore constructs a read-only SQLArtistStore backed by cue.db's Read pool.
func NewSQLArtistStore(readDB *sql.DB) *SQLArtistStore {
	return &SQLArtistStore{
		db:      readDB,
		queries: sqlcgen.New(readDB),
	}
}

// ListArtists returns all artists ordered by sort_name, name, and ID.
func (s *SQLArtistStore) ListArtists(ctx context.Context) ([]ArtistItem, error) {
	rows, err := s.queries.ListArtists(ctx)
	if err != nil {
		return nil, fmt.Errorf("list artists: %w", err)
	}
	items := make([]ArtistItem, len(rows))
	for i, row := range rows {
		items[i] = ArtistItem{
			ID:       row.ID,
			Name:     row.Name,
			SortName: row.SortName,
			Kind:     row.Kind,
		}
	}
	return items, nil
}

// GetArtist returns an artist's profile, graph relations, primary discography, and appears_on albums.
func (s *SQLArtistStore) GetArtist(ctx context.Context, id string) (ArtistDetail, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ArtistDetail{}, fmt.Errorf("begin read tx for artist %q: %w", id, err)
	}
	defer func() { _ = tx.Rollback() }()

	q := s.queries.WithTx(tx)

	artist, err := q.GetArtistByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return ArtistDetail{}, ErrArtistNotFound
	}
	if err != nil {
		return ArtistDetail{}, fmt.Errorf("get artist %q: %w", id, err)
	}

	relRows, err := q.ListArtistRelations(ctx, id)
	if err != nil {
		return ArtistDetail{}, fmt.Errorf("list relations for artist %q: %w", id, err)
	}
	relations := make([]ArtistRelationItem, len(relRows))
	for i, r := range relRows {
		relations[i] = ArtistRelationItem{
			ArtistID:   r.ArtistID,
			ArtistName: r.ArtistName,
			Kind:       r.ArtistKind,
			Relation:   r.Relation,
			Direction:  r.Direction,
		}
	}

	albums, err := q.ListAlbumsForArtist(ctx, id)
	if err != nil {
		return ArtistDetail{}, fmt.Errorf("list albums for artist %q: %w", id, err)
	}
	trackRows, err := q.ListAlbumTracksForArtist(ctx, id)
	if err != nil {
		return ArtistDetail{}, fmt.Errorf("list album tracks for artist %q: %w", id, err)
	}
	creditRows, err := q.ListTrackCreditsForArtistAlbums(ctx, id)
	if err != nil {
		return ArtistDetail{}, fmt.Errorf("list track credits for artist %q: %w", id, err)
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
	tracks := make([]sqlcgen.ListAlbumTracksRow, len(trackRows))
	for i, r := range trackRows {
		tracks[i] = sqlcgen.ListAlbumTracksRow(r)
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

	assembled, err := buildAlbumItems(albumRows, tracks, creditsData)
	if err != nil {
		return ArtistDetail{}, err
	}

	mainAlbums, appearsOn := partitionArtistAlbums(id, assembled)
	return ArtistDetail{
		ID:        artist.ID,
		Name:      artist.Name,
		SortName:  artist.SortName,
		Kind:      artist.Kind,
		Relations: relations,
		Albums:    mainAlbums,
		AppearsOn: appearsOn,
	}, nil
}

func partitionArtistAlbums(artistID string, albums []AlbumItem) ([]AlbumItem, []AlbumItem) {
	mainAlbums := []AlbumItem{}
	appearsOn := []AlbumItem{}

	for _, alb := range albums {
		var hasPrimary, hasAppearance bool
		for _, trk := range alb.Tracks {
			for _, cr := range trk.Credits {
				if cr.ArtistID != artistID {
					continue
				}
				switch credits.Role(cr.Role) {
				case credits.RolePrimary:
					hasPrimary = true
				case credits.RoleFeatured, credits.RoleGuest:
					hasAppearance = true
				case credits.RoleProducer, credits.RoleEngineer, credits.RoleMixer,
					credits.RoleComposer, credits.RoleLyricist, credits.RoleConductor, credits.RoleRemixer:
				}
			}
		}
		if hasPrimary {
			mainAlbums = append(mainAlbums, alb)
		} else if hasAppearance {
			appearsOn = append(appearsOn, alb)
		}
	}
	return mainAlbums, appearsOn
}
