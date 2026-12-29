package metadata

import (
	"strings"

	"github.com/santiagosayshey/cue/internal/credits"
)

// ResolvedAlbum holds the materialized album fields produced by merging layers.
type ResolvedAlbum struct {
	Title       string
	ReleaseYear *int
	Genres      []string
}

// ResolvedAlbumVariant holds the materialized album variant fields produced by merging layers.
type ResolvedAlbumVariant struct {
	Title       string
	Edition     *string
	ReleaseYear *int
}

// ResolvedSong holds the materialized song fields produced by merging layers.
type ResolvedSong struct {
	Title string
}

// ResolvedTrack holds the materialized track fields produced by merging layers.
type ResolvedTrack struct {
	Title       string
	DiscNumber  int64
	TrackNumber int64
	Genres      []string
	Credits     []credits.Entry
}

// Validate checks resolved track invariants (including merged track credit rules).
func (r ResolvedTrack) Validate() error {
	return credits.Validate(r.Credits)
}

// MergeAlbum resolves album fields across layers ordered from highest to lowest priority.
func MergeAlbum(layers map[string]AlbumLayer, priority []string) ResolvedAlbum {
	return MergeAlbumWithFallback(layers, priority, "")
}

// MergeAlbumWithFallback resolves album fields across layers and falls back to fallbackTitle
// only if no layer in priority sets Title. Optional fields always resolve strictly from layers.
func MergeAlbumWithFallback(layers map[string]AlbumLayer, priority []string, fallbackTitle string) ResolvedAlbum {
	out := ResolvedAlbum{
		Title:  fallbackTitle,
		Genres: []string{},
	}

	if f := resolveField(priority, func(src string) Field[string] {
		return layers[src].Title
	}); f.State == FieldSet {
		if trimmed := strings.TrimSpace(f.Value); trimmed != "" {
			out.Title = trimmed
		}
	}

	if f := resolveField(priority, func(src string) Field[int] {
		return layers[src].ReleaseYear
	}); f.State == FieldSet && f.Value > 0 {
		v := f.Value
		out.ReleaseYear = &v
	}

	if f := resolveField(priority, func(src string) Field[[]string] {
		return layers[src].Genres
	}); f.State == FieldSet {
		out.Genres = NormalizeGenres(f.Value)
	}

	return out
}

// MergeAlbumVariant resolves album variant fields across layers ordered from highest to lowest priority.
func MergeAlbumVariant(layers map[string]AlbumVariantLayer, priority []string) ResolvedAlbumVariant {
	return MergeAlbumVariantWithFallback(layers, priority, "")
}

// MergeAlbumVariantWithFallback resolves album variant fields across layers and falls back to
// fallbackTitle only if no layer in priority sets Title. Optional fields always resolve strictly from layers.
func MergeAlbumVariantWithFallback(layers map[string]AlbumVariantLayer, priority []string, fallbackTitle string) ResolvedAlbumVariant {
	out := ResolvedAlbumVariant{
		Title: fallbackTitle,
	}

	if f := resolveField(priority, func(src string) Field[string] {
		return layers[src].Title
	}); f.State == FieldSet {
		if trimmed := strings.TrimSpace(f.Value); trimmed != "" {
			out.Title = trimmed
		}
	}

	if f := resolveField(priority, func(src string) Field[string] {
		return layers[src].Edition
	}); f.State == FieldSet {
		if trimmed := strings.TrimSpace(f.Value); trimmed != "" {
			out.Edition = &trimmed
		}
	}

	if f := resolveField(priority, func(src string) Field[int] {
		return layers[src].ReleaseYear
	}); f.State == FieldSet && f.Value > 0 {
		v := f.Value
		out.ReleaseYear = &v
	}

	return out
}

// MergeSong resolves canonical song fields across layers ordered from highest to lowest priority.
func MergeSong(layers map[string]SongLayer, priority []string) ResolvedSong {
	return MergeSongWithFallback(layers, priority, "")
}

// MergeSongWithFallback resolves canonical song fields across layers and falls back to fallbackTitle
// only if no layer in priority sets Title.
func MergeSongWithFallback(layers map[string]SongLayer, priority []string, fallbackTitle string) ResolvedSong {
	out := ResolvedSong{Title: fallbackTitle}

	if f := resolveField(priority, func(src string) Field[string] {
		return layers[src].Title
	}); f.State == FieldSet {
		if trimmed := strings.TrimSpace(f.Value); trimmed != "" {
			out.Title = trimmed
		}
	}

	return out
}

// MergeTrack resolves track fields across layers ordered from highest to lowest priority.
// Optional clearable fields (Genres, Credits) resolve strictly from layers.
func MergeTrack(layers map[string]TrackLayer, priority []string) ResolvedTrack {
	return MergeTrackWithFallback(layers, priority, "", 1, 0)
}

// MergeTrackWithFallback resolves track fields across layers and falls back to the provided
// required identity fields only when no layer in priority sets them.
// Optional clearable fields (Genres, Credits) always resolve strictly from layers.
func MergeTrackWithFallback(
	layers map[string]TrackLayer,
	priority []string,
	fallbackTitle string,
	fallbackDisc int64,
	fallbackTrack int64,
) ResolvedTrack {
	out := ResolvedTrack{
		Title:       fallbackTitle,
		DiscNumber:  fallbackDisc,
		TrackNumber: fallbackTrack,
		Genres:      []string{},
		Credits:     []credits.Entry{},
	}

	if f := resolveField(priority, func(src string) Field[string] {
		return layers[src].Title
	}); f.State == FieldSet {
		if trimmed := strings.TrimSpace(f.Value); trimmed != "" {
			out.Title = trimmed
		}
	}

	if f := resolveField(priority, func(src string) Field[int64] {
		return layers[src].DiscNumber
	}); f.State == FieldSet && f.Value >= 1 {
		out.DiscNumber = f.Value
	}

	if f := resolveField(priority, func(src string) Field[int64] {
		return layers[src].TrackNumber
	}); f.State == FieldSet && f.Value >= 0 {
		out.TrackNumber = f.Value
	}

	if f := resolveField(priority, func(src string) Field[[]string] {
		return layers[src].Genres
	}); f.State == FieldSet {
		out.Genres = NormalizeGenres(f.Value)
	}

	if f := resolveField(priority, func(src string) Field[[]credits.Entry] {
		return layers[src].Credits
	}); f.State == FieldSet {
		out.Credits = credits.Normalize(f.Value)
	}

	return out
}

func resolveField[T any](priority []string, get func(source string) Field[T]) Field[T] {
	for _, source := range priority {
		f := get(source)
		if f.State != FieldUnset {
			return f
		}
	}
	return Field[T]{State: FieldUnset}
}
