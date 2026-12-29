package writer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/santiagosayshey/cue/internal/credits"
	"github.com/santiagosayshey/cue/internal/database"
	"github.com/santiagosayshey/cue/internal/database/sqlcgen"
)

// CreateArtist inserts a new artist node via the single SQLite writer and returns its prefixed ID.
func (w *Writer) CreateArtist(
	ctx context.Context,
	name string,
	sortName string,
	kind credits.ArtistKind,
) (string, error) {
	trimmedName := strings.TrimSpace(name)
	if trimmedName == "" {
		return "", fmt.Errorf("%w: name must not be blank", credits.ErrInvalidArtist)
	}
	trimmedSort := strings.TrimSpace(sortName)
	if trimmedSort == "" {
		trimmedSort = trimmedName
	}
	if kind == "" {
		kind = credits.KindUnknown
	}
	if !kind.IsValid() {
		return "", fmt.Errorf("%w: unknown kind %q", credits.ErrInvalidArtist, kind)
	}

	artistID, err := w.ids.NewArtistID()
	if err != nil {
		return "", err
	}
	now := database.NowTimestamp()
	err = w.submit(ctx, func(txCtx context.Context, q *sqlcgen.Queries) error {
		if err := q.InsertArtist(txCtx, sqlcgen.InsertArtistParams{
			ID:             artistID,
			Name:           trimmedName,
			NormalizedName: credits.NormalizeArtistName(trimmedName),
			SortName:       trimmedSort,
			Kind:           string(kind),
			CreatedAt:      now,
			UpdatedAt:      now,
		}); err != nil {
			return fmt.Errorf("insert artist %q: %w", trimmedName, err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return artistID, nil
}

// SetArtistKind updates an existing artist's graph node kind (person, group, persona, unknown).
func (w *Writer) SetArtistKind(ctx context.Context, artistID string, kind credits.ArtistKind) error {
	if strings.TrimSpace(artistID) == "" {
		return fmt.Errorf("%w: artist_id must not be blank", credits.ErrInvalidArtist)
	}
	if !kind.IsValid() {
		return fmt.Errorf("%w: unknown kind %q", credits.ErrInvalidArtist, kind)
	}

	now := database.NowTimestamp()
	return w.submit(ctx, func(txCtx context.Context, q *sqlcgen.Queries) error {
		if _, err := q.GetArtistByID(txCtx, artistID); err != nil {
			return fmt.Errorf("load artist %q: %w", artistID, err)
		}
		if err := q.UpdateArtistKind(txCtx, sqlcgen.UpdateArtistKindParams{
			Kind:      string(kind),
			UpdatedAt: now,
			ID:        artistID,
		}); err != nil {
			return fmt.Errorf("update artist kind %q: %w", artistID, err)
		}
		return nil
	})
}

// UpsertArtistRelation idempotently inserts a directed relation between two distinct artists.
func (w *Writer) UpsertArtistRelation(
	ctx context.Context,
	sourceArtistID string,
	targetArtistID string,
	relation credits.RelationType,
) error {
	if err := validateRelationInput(sourceArtistID, targetArtistID, relation); err != nil {
		return err
	}

	now := database.NowTimestamp()
	return w.submit(ctx, func(txCtx context.Context, q *sqlcgen.Queries) error {
		if err := q.UpsertArtistRelation(txCtx, sqlcgen.UpsertArtistRelationParams{
			SourceArtistID: sourceArtistID,
			TargetArtistID: targetArtistID,
			Relation:       string(relation),
			CreatedAt:      now,
		}); err != nil {
			return fmt.Errorf("upsert artist relation (%q -> %q, %q): %w", sourceArtistID, targetArtistID, relation, err)
		}
		return nil
	})
}

// DeleteArtistRelation removes a directed relation between two artists if present.
func (w *Writer) DeleteArtistRelation(
	ctx context.Context,
	sourceArtistID string,
	targetArtistID string,
	relation credits.RelationType,
) error {
	if err := validateRelationInput(sourceArtistID, targetArtistID, relation); err != nil {
		return err
	}

	return w.submit(ctx, func(txCtx context.Context, q *sqlcgen.Queries) error {
		if _, err := q.DeleteArtistRelation(txCtx, sqlcgen.DeleteArtistRelationParams{
			SourceArtistID: sourceArtistID,
			TargetArtistID: targetArtistID,
			Relation:       string(relation),
		}); err != nil {
			return fmt.Errorf("delete artist relation (%q -> %q, %q): %w", sourceArtistID, targetArtistID, relation, err)
		}
		return nil
	})
}

func validateRelationInput(sourceArtistID string, targetArtistID string, relation credits.RelationType) error {
	src := strings.TrimSpace(sourceArtistID)
	dst := strings.TrimSpace(targetArtistID)
	if src == "" || dst == "" {
		return fmt.Errorf("%w: source and target artist IDs must not be blank", credits.ErrInvalidRelation)
	}
	if src == dst {
		return fmt.Errorf("%w: artist cannot relate to itself (%q)", credits.ErrInvalidRelation, src)
	}
	if !relation.IsValid() {
		return fmt.Errorf("%w: unknown relation %q", credits.ErrInvalidRelation, relation)
	}
	return nil
}

func (w *Writer) resolveRawCredits(
	ctx context.Context,
	q *sqlcgen.Queries,
	rawCredits []credits.RawCredit,
	now database.Timestamp,
) ([]credits.Entry, error) {
	if len(rawCredits) == 0 {
		return nil, nil
	}

	byNorm := make(map[string]string, len(rawCredits))
	entries := make([]credits.Entry, 0, len(rawCredits))

	for _, rc := range rawCredits {
		name := strings.TrimSpace(rc.ArtistName)
		norm := credits.NormalizeArtistName(name)
		if norm == "" {
			continue
		}

		artistID, ok := byNorm[norm]
		if !ok {
			existing, err := q.FindFirstArtistByNormalizedName(ctx, norm)
			switch {
			case err == nil:
				artistID = existing.ID
			case errors.Is(err, sql.ErrNoRows):
				newID, idErr := w.ids.NewArtistID()
				if idErr != nil {
					return nil, idErr
				}
				if insertErr := q.InsertArtist(ctx, sqlcgen.InsertArtistParams{
					ID:             newID,
					Name:           name,
					NormalizedName: norm,
					SortName:       name,
					Kind:           string(credits.KindUnknown),
					CreatedAt:      now,
					UpdatedAt:      now,
				}); insertErr != nil {
					return nil, fmt.Errorf("create artist %q: %w", name, insertErr)
				}
				artistID = newID
			default:
				return nil, fmt.Errorf("lookup artist %q: %w", norm, err)
			}
			byNorm[norm] = artistID
		}

		entries = append(entries, credits.Entry{
			ArtistID: artistID,
			Role:     rc.Role,
			Position: rc.Position,
		})
	}

	if err := credits.Validate(entries); err != nil {
		return nil, err
	}
	return credits.Normalize(entries), nil
}
