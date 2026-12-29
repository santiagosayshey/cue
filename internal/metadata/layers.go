package metadata

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/santiagosayshey/cue/internal/credits"
)

const (
	// SourceUser is the default highest-priority manual curation layer.
	SourceUser = "user"
	// SourceFile is the baseline layer populated strictly from read-only audio tags.
	SourceFile = "file"
)

var (
	// ErrInvalidLayer indicates a metadata layer payload violates field invariants.
	ErrInvalidLayer = errors.New("invalid metadata layer")
	// ErrInvalidPriority indicates an invalid metadata layer source or priority list.
	ErrInvalidPriority = errors.New("invalid layer priority")
)

// DefaultLayerPriority returns a fresh copy of the default metadata layer resolution order.
func DefaultLayerPriority() []string {
	return []string{SourceUser, SourceFile}
}

// ValidateSource verifies that a layer source name is non-empty and contains no whitespace.
func ValidateSource(source string) error {
	if source == "" {
		return fmt.Errorf("%w: source name must not be empty", ErrInvalidPriority)
	}
	if strings.IndexFunc(source, unicode.IsSpace) >= 0 {
		return fmt.Errorf("%w: source name %q must not contain whitespace", ErrInvalidPriority, source)
	}
	return nil
}

// ValidatePriority checks that priority is non-empty, contains valid source names, and has no duplicates.
func ValidatePriority(priority []string) error {
	if len(priority) == 0 {
		return fmt.Errorf("%w: layer priority must not be empty", ErrInvalidPriority)
	}
	seen := make(map[string]struct{}, len(priority))
	for _, source := range priority {
		if err := ValidateSource(source); err != nil {
			return err
		}
		if _, dup := seen[source]; dup {
			return fmt.Errorf("%w: duplicate layer source %q", ErrInvalidPriority, source)
		}
		seen[source] = struct{}{}
	}
	return nil
}

// AlbumLayer is a sparse metadata overlay for a canonical album.
type AlbumLayer struct {
	Title       Field[string]   `json:"title,omitzero"`
	ReleaseYear Field[int]      `json:"release_year,omitzero"`
	Genres      Field[[]string] `json:"genres,omitzero"`
}

// Validate enforces required-field and value invariants for an AlbumLayer.
func (l AlbumLayer) Validate() error {
	if err := validateRequiredString("title", l.Title); err != nil {
		return err
	}
	if err := validateOptionalPositiveInt("release_year", l.ReleaseYear); err != nil {
		return err
	}
	return validateOptionalGenres(l.Genres)
}

// Normalize returns a canonicalized copy of l with trimmed strings and normalized genres.
func (l AlbumLayer) Normalize() AlbumLayer {
	out := l
	if out.Title.State == FieldSet {
		out.Title.Value = strings.TrimSpace(out.Title.Value)
	}
	if out.Genres.State == FieldSet {
		out.Genres.Value = NormalizeGenres(out.Genres.Value)
	}
	return out
}

// AlbumVariantLayer is a sparse metadata overlay for an album variant.
type AlbumVariantLayer struct {
	Title       Field[string] `json:"title,omitzero"`
	Edition     Field[string] `json:"edition,omitzero"`
	ReleaseYear Field[int]    `json:"release_year,omitzero"`
}

// Validate enforces required-field and value invariants for an AlbumVariantLayer.
func (l AlbumVariantLayer) Validate() error {
	if err := validateRequiredString("title", l.Title); err != nil {
		return err
	}
	if err := validateOptionalNonBlankString("edition", l.Edition); err != nil {
		return err
	}
	return validateOptionalPositiveInt("release_year", l.ReleaseYear)
}

// Normalize returns a canonicalized copy of l with trimmed strings.
func (l AlbumVariantLayer) Normalize() AlbumVariantLayer {
	out := l
	if out.Title.State == FieldSet {
		out.Title.Value = strings.TrimSpace(out.Title.Value)
	}
	if out.Edition.State == FieldSet {
		out.Edition.Value = strings.TrimSpace(out.Edition.Value)
	}
	return out
}

// SongLayer is a sparse metadata overlay for a canonical song.
type SongLayer struct {
	Title Field[string] `json:"title,omitzero"`
}

// Validate enforces required-field invariants for a SongLayer.
func (l SongLayer) Validate() error {
	return validateRequiredString("title", l.Title)
}

// Normalize returns a canonicalized copy of l with trimmed strings.
func (l SongLayer) Normalize() SongLayer {
	out := l
	if out.Title.State == FieldSet {
		out.Title.Value = strings.TrimSpace(out.Title.Value)
	}
	return out
}

// TrackLayer is a sparse metadata overlay for a track on an album variant.
type TrackLayer struct {
	Title       Field[string]          `json:"title,omitzero"`
	DiscNumber  Field[int64]           `json:"disc_number,omitzero"`
	TrackNumber Field[int64]           `json:"track_number,omitzero"`
	Genres      Field[[]string]        `json:"genres,omitzero"`
	Credits     Field[[]credits.Entry] `json:"credits,omitzero"`
}

// Validate enforces required-field and value invariants for a TrackLayer.
func (l TrackLayer) Validate() error {
	if err := validateRequiredString("title", l.Title); err != nil {
		return err
	}
	if err := validateRequiredInt64Min("disc_number", l.DiscNumber, 1); err != nil {
		return err
	}
	if err := validateRequiredInt64Min("track_number", l.TrackNumber, 0); err != nil {
		return err
	}
	if err := validateOptionalGenres(l.Genres); err != nil {
		return err
	}
	return validateOptionalCredits(l.Credits)
}

// Normalize returns a canonicalized copy of l with trimmed strings, normalized genres, and normalized credits.
func (l TrackLayer) Normalize() TrackLayer {
	out := l
	if out.Title.State == FieldSet {
		out.Title.Value = strings.TrimSpace(out.Title.Value)
	}
	if out.Genres.State == FieldSet {
		out.Genres.Value = NormalizeGenres(out.Genres.Value)
	}
	if out.Credits.State == FieldSet {
		out.Credits.Value = credits.Normalize(out.Credits.Value)
	}
	return out
}

func validateRequiredString(name string, f Field[string]) error {
	switch f.State {
	case FieldUnset:
		return nil
	case FieldClear:
		return fmt.Errorf("%w: required field %q cannot be cleared", ErrInvalidLayer, name)
	case FieldSet:
		if strings.TrimSpace(f.Value) == "" {
			return fmt.Errorf("%w: required field %q must not be blank", ErrInvalidLayer, name)
		}
		return nil
	default:
		return fmt.Errorf("%w: invalid state for %q", ErrInvalidLayer, name)
	}
}

func validateOptionalNonBlankString(name string, f Field[string]) error {
	switch f.State {
	case FieldUnset, FieldClear:
		return nil
	case FieldSet:
		if strings.TrimSpace(f.Value) == "" {
			return fmt.Errorf("%w: optional field %q must not be blank when set; use clear instead", ErrInvalidLayer, name)
		}
		return nil
	default:
		return fmt.Errorf("%w: invalid state for %q", ErrInvalidLayer, name)
	}
}

func validateOptionalPositiveInt(name string, f Field[int]) error {
	switch f.State {
	case FieldUnset, FieldClear:
		return nil
	case FieldSet:
		if f.Value <= 0 {
			return fmt.Errorf("%w: field %q must be > 0, got %d", ErrInvalidLayer, name, f.Value)
		}
		return nil
	default:
		return fmt.Errorf("%w: invalid state for %q", ErrInvalidLayer, name)
	}
}

func validateRequiredInt64Min(name string, f Field[int64], minVal int64) error {
	switch f.State {
	case FieldUnset:
		return nil
	case FieldClear:
		return fmt.Errorf("%w: required field %q cannot be cleared", ErrInvalidLayer, name)
	case FieldSet:
		if f.Value < minVal {
			return fmt.Errorf("%w: required field %q must be >= %d, got %d", ErrInvalidLayer, name, minVal, f.Value)
		}
		return nil
	default:
		return fmt.Errorf("%w: invalid state for %q", ErrInvalidLayer, name)
	}
}

func validateOptionalGenres(f Field[[]string]) error {
	switch f.State {
	case FieldUnset, FieldClear, FieldSet:
		return nil
	default:
		return fmt.Errorf("%w: invalid state for \"genres\"", ErrInvalidLayer)
	}
}

func validateOptionalCredits(f Field[[]credits.Entry]) error {
	switch f.State {
	case FieldUnset, FieldClear:
		return nil
	case FieldSet:
		if err := credits.Validate(f.Value); err != nil {
			return fmt.Errorf("%w: credits: %w", ErrInvalidLayer, err)
		}
		return nil
	default:
		return fmt.Errorf("%w: invalid state for \"credits\"", ErrInvalidLayer)
	}
}
