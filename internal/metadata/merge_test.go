package metadata_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/santiagosayshey/cue/internal/credits"
	"github.com/santiagosayshey/cue/internal/metadata"
)

func TestFieldJSONRoundTripOmitzero(t *testing.T) {
	t.Parallel()

	// 1. All fields unset -> empty JSON object "{}"
	empty := metadata.AlbumLayer{}
	rawEmpty, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal empty AlbumLayer: %v", err)
	}
	if string(rawEmpty) != `{}` {
		t.Errorf("empty AlbumLayer JSON = %s, want {}", string(rawEmpty))
	}

	var decodedEmpty metadata.AlbumLayer
	if err := json.Unmarshal(rawEmpty, &decodedEmpty); err != nil {
		t.Fatalf("unmarshal empty AlbumLayer: %v", err)
	}
	if decodedEmpty.Title.State != metadata.FieldUnset ||
		decodedEmpty.ReleaseYear.State != metadata.FieldUnset ||
		decodedEmpty.Genres.State != metadata.FieldUnset {
		t.Errorf("decodedEmpty states = (%v, %v, %v), want all FieldUnset",
			decodedEmpty.Title.State, decodedEmpty.ReleaseYear.State, decodedEmpty.Genres.State)
	}

	// 2. Mix of set, clear, and unset fields -> exact JSON Merge Patch shape.
	mixed := metadata.AlbumLayer{
		Title:       metadata.Set("Doolittle"),
		ReleaseYear: metadata.Clear[int](),
		Genres:      metadata.Unset[[]string](),
	}
	rawMixed, err := json.Marshal(mixed)
	if err != nil {
		t.Fatalf("marshal mixed AlbumLayer: %v", err)
	}
	wantMixed := `{"title":"Doolittle","release_year":null}`
	if string(rawMixed) != wantMixed {
		t.Errorf("mixed AlbumLayer JSON = %s, want %s", string(rawMixed), wantMixed)
	}

	var decodedMixed metadata.AlbumLayer
	if err := json.Unmarshal(rawMixed, &decodedMixed); err != nil {
		t.Fatalf("unmarshal mixed AlbumLayer: %v", err)
	}
	if decodedMixed.Title.State != metadata.FieldSet || decodedMixed.Title.Value != "Doolittle" {
		t.Errorf("decodedMixed.Title = %+v, want Set(Doolittle)", decodedMixed.Title)
	}
	if decodedMixed.ReleaseYear.State != metadata.FieldClear {
		t.Errorf("decodedMixed.ReleaseYear.State = %v, want FieldClear", decodedMixed.ReleaseYear.State)
	}
	if decodedMixed.Genres.State != metadata.FieldUnset {
		t.Errorf("decodedMixed.Genres.State = %v, want FieldUnset", decodedMixed.Genres.State)
	}

	// 3. Zero numeric value (track_number: 0) and empty slice (genres: []) must NOT be omitted or turned into null.
	track := metadata.TrackLayer{
		TrackNumber: metadata.Set[int64](0),
		Genres:      metadata.Set[[]string](nil),
	}
	rawTrack, err := json.Marshal(track)
	if err != nil {
		t.Fatalf("marshal track layer: %v", err)
	}
	wantTrack := `{"track_number":0,"genres":[]}`
	if string(rawTrack) != wantTrack {
		t.Errorf("track layer JSON = %s, want %s", string(rawTrack), wantTrack)
	}

	var decodedTrack metadata.TrackLayer
	if err := json.Unmarshal(rawTrack, &decodedTrack); err != nil {
		t.Fatalf("unmarshal track layer: %v", err)
	}
	if decodedTrack.TrackNumber.State != metadata.FieldSet || decodedTrack.TrackNumber.Value != 0 {
		t.Errorf("decodedTrack.TrackNumber = %+v, want Set(0)", decodedTrack.TrackNumber)
	}
	if decodedTrack.Genres.State != metadata.FieldSet || len(decodedTrack.Genres.Value) != 0 {
		t.Errorf("decodedTrack.Genres = %+v, want Set([])", decodedTrack.Genres)
	}
	if decodedTrack.DiscNumber.State != metadata.FieldUnset {
		t.Errorf("decodedTrack.DiscNumber.State = %v, want FieldUnset", decodedTrack.DiscNumber.State)
	}
}

func TestMergeAlbumUnsetSetClearAndListReplacement(t *testing.T) {
	t.Parallel()

	layers := map[string]metadata.AlbumLayer{
		"file": {
			Title:       metadata.Set("Doolittle (2008 MFSL SACD)"),
			ReleaseYear: metadata.Set(1989),
			Genres:      metadata.Set([]string{"Indie", "Alternative"}),
		},
		"musicbrainz": {
			Title:       metadata.Set("Doolittle"),
			ReleaseYear: metadata.Set(1989),
			Genres:      metadata.Set([]string{"Alternative Rock"}),
		},
		"user": {
			ReleaseYear: metadata.Clear[int](),
			Genres:      metadata.Set([]string{"Noise Pop", "Post-Punk"}),
		},
	}

	// Standard priority: user > musicbrainz > file.
	got := metadata.MergeAlbum(layers, []string{"user", "musicbrainz", "file"})
	if got.Title != "Doolittle" {
		t.Errorf("Title = %q, want Doolittle (fallthrough from user to musicbrainz)", got.Title)
	}
	if got.ReleaseYear != nil {
		t.Errorf("ReleaseYear = %d, want nil (explicit clear in user stops fallthrough)", *got.ReleaseYear)
	}
	wantGenres := []string{"Noise Pop", "Post-Punk"}
	if !reflect.DeepEqual(got.Genres, wantGenres) {
		t.Errorf("Genres = %v, want %v (list replaces as a unit)", got.Genres, wantGenres)
	}

	// Reversed priority: file > user (and musicbrainz omitted from priority -> ignored).
	reversed := metadata.MergeAlbum(layers, []string{"file", "user"})
	if reversed.Title != "Doolittle (2008 MFSL SACD)" {
		t.Errorf("reversed Title = %q, want Doolittle (2008 MFSL SACD)", reversed.Title)
	}
	if reversed.ReleaseYear == nil || *reversed.ReleaseYear != 1989 {
		t.Errorf("reversed ReleaseYear = %v, want 1989", reversed.ReleaseYear)
	}
	wantFileGenres := []string{"Indie", "Alternative"}
	if !reflect.DeepEqual(reversed.Genres, wantFileGenres) {
		t.Errorf("reversed Genres = %v, want %v", reversed.Genres, wantFileGenres)
	}

	// Explicit clear on genres stops fallthrough and resolves to empty non-nil slice.
	clearedGenres := metadata.MergeAlbum(map[string]metadata.AlbumLayer{
		"file": {
			Title:  metadata.Set("Test"),
			Genres: metadata.Set([]string{"Ambient", "Drone"}),
		},
		"user": {
			Genres: metadata.Clear[[]string](),
		},
	}, []string{"user", "file"})
	if clearedGenres.Genres == nil || len(clearedGenres.Genres) != 0 {
		t.Errorf("clearedGenres.Genres = %#v, want non-nil empty []string{}", clearedGenres.Genres)
	}
}

func TestMergeAlbumVariantSongAndTrack(t *testing.T) {
	t.Parallel()

	variant := metadata.MergeAlbumVariant(map[string]metadata.AlbumVariantLayer{
		"file": {
			Title:       metadata.Set("Doolittle (2008 MFSL)"),
			Edition:     metadata.Set("File Edition"),
			ReleaseYear: metadata.Set(2008),
		},
		"user": {
			Title:   metadata.Set("Doolittle"),
			Edition: metadata.Clear[string](),
		},
	}, []string{"user", "file"})
	if variant.Title != "Doolittle" {
		t.Errorf("variant.Title = %q, want Doolittle", variant.Title)
	}
	if variant.Edition != nil {
		t.Errorf("variant.Edition = %q, want nil (cleared)", *variant.Edition)
	}
	if variant.ReleaseYear == nil || *variant.ReleaseYear != 2008 {
		t.Errorf("variant.ReleaseYear = %v, want 2008", variant.ReleaseYear)
	}

	song := metadata.MergeSong(map[string]metadata.SongLayer{
		"file": {Title: metadata.Set("Debaser (Remaster)")},
		"user": {Title: metadata.Set("Debaser")},
	}, []string{"user", "file"})
	if song.Title != "Debaser" {
		t.Errorf("song.Title = %q, want Debaser", song.Title)
	}

	track := metadata.MergeTrack(map[string]metadata.TrackLayer{
		"file": {
			Title:       metadata.Set("01 - Debaser"),
			DiscNumber:  metadata.Set[int64](1),
			TrackNumber: metadata.Set[int64](1),
			Genres:      metadata.Set([]string{"Indie", "Alt"}),
		},
		"user": {
			Title:       metadata.Set("Debaser"),
			TrackNumber: metadata.Set[int64](2),
		},
	}, []string{"user", "file"})
	if track.Title != "Debaser" || track.DiscNumber != 1 || track.TrackNumber != 2 {
		t.Errorf("track = %+v, want Title=Debaser Disc=1 Track=2", track)
	}
	if !reflect.DeepEqual(track.Genres, []string{"Indie", "Alt"}) {
		t.Errorf("track.Genres = %v, want [Indie Alt]", track.Genres)
	}
}

func TestLayerValidationRejectsClearAndInvalidOnRequiredFields(t *testing.T) {
	t.Parallel()

	invalidAlbums := []struct {
		name  string
		layer metadata.AlbumLayer
	}{
		{name: "clear title", layer: metadata.AlbumLayer{Title: metadata.Clear[string]()}},
		{name: "blank title", layer: metadata.AlbumLayer{Title: metadata.Set("   ")}},
		{name: "zero release_year", layer: metadata.AlbumLayer{ReleaseYear: metadata.Set(0)}},
		{name: "negative release_year", layer: metadata.AlbumLayer{ReleaseYear: metadata.Set(-1989)}},
	}
	for _, tc := range invalidAlbums {
		t.Run("album/"+tc.name, func(t *testing.T) {
			t.Parallel()
			if err := tc.layer.Validate(); !errors.Is(err, metadata.ErrInvalidLayer) {
				t.Errorf("Validate() = %v, want ErrInvalidLayer", err)
			}
		})
	}

	invalidVariants := []struct {
		name  string
		layer metadata.AlbumVariantLayer
	}{
		{name: "clear title", layer: metadata.AlbumVariantLayer{Title: metadata.Clear[string]()}},
		{name: "blank title", layer: metadata.AlbumVariantLayer{Title: metadata.Set("")}},
		{name: "blank edition", layer: metadata.AlbumVariantLayer{Edition: metadata.Set("   ")}},
		{name: "zero release_year", layer: metadata.AlbumVariantLayer{ReleaseYear: metadata.Set(0)}},
	}
	for _, tc := range invalidVariants {
		t.Run("variant/"+tc.name, func(t *testing.T) {
			t.Parallel()
			if err := tc.layer.Validate(); !errors.Is(err, metadata.ErrInvalidLayer) {
				t.Errorf("Validate() = %v, want ErrInvalidLayer", err)
			}
		})
	}

	invalidSongs := []struct {
		name  string
		layer metadata.SongLayer
	}{
		{name: "clear title", layer: metadata.SongLayer{Title: metadata.Clear[string]()}},
		{name: "blank title", layer: metadata.SongLayer{Title: metadata.Set("\t")}},
	}
	for _, tc := range invalidSongs {
		t.Run("song/"+tc.name, func(t *testing.T) {
			t.Parallel()
			if err := tc.layer.Validate(); !errors.Is(err, metadata.ErrInvalidLayer) {
				t.Errorf("Validate() = %v, want ErrInvalidLayer", err)
			}
		})
	}

	invalidTracks := []struct {
		name  string
		layer metadata.TrackLayer
	}{
		{name: "clear title", layer: metadata.TrackLayer{Title: metadata.Clear[string]()}},
		{name: "blank title", layer: metadata.TrackLayer{Title: metadata.Set("  ")}},
		{name: "clear disc_number", layer: metadata.TrackLayer{DiscNumber: metadata.Clear[int64]()}},
		{name: "zero disc_number", layer: metadata.TrackLayer{DiscNumber: metadata.Set[int64](0)}},
		{name: "clear track_number", layer: metadata.TrackLayer{TrackNumber: metadata.Clear[int64]()}},
		{name: "negative track_number", layer: metadata.TrackLayer{TrackNumber: metadata.Set[int64](-1)}},
	}
	for _, tc := range invalidTracks {
		t.Run("track/"+tc.name, func(t *testing.T) {
			t.Parallel()
			if err := tc.layer.Validate(); !errors.Is(err, metadata.ErrInvalidLayer) {
				t.Errorf("Validate() = %v, want ErrInvalidLayer", err)
			}
		})
	}

	// Valid optional clears must pass validation.
	validAlbum := metadata.AlbumLayer{
		ReleaseYear: metadata.Clear[int](),
		Genres:      metadata.Clear[[]string](),
	}
	if err := validAlbum.Validate(); err != nil {
		t.Errorf("validAlbum.Validate() unexpected error: %v", err)
	}

	validVariant := metadata.AlbumVariantLayer{
		Edition:     metadata.Clear[string](),
		ReleaseYear: metadata.Clear[int](),
	}
	if err := validVariant.Validate(); err != nil {
		t.Errorf("validVariant.Validate() unexpected error: %v", err)
	}

	validTrack := metadata.TrackLayer{
		TrackNumber: metadata.Set[int64](0),
		Genres:      metadata.Clear[[]string](),
	}
	if err := validTrack.Validate(); err != nil {
		t.Errorf("validTrack.Validate() unexpected error: %v", err)
	}
}

func TestValidatePriorityAndSource(t *testing.T) {
	t.Parallel()

	if err := metadata.ValidatePriority(metadata.DefaultLayerPriority()); err != nil {
		t.Fatalf("DefaultLayerPriority() invalid: %v", err)
	}
	if err := metadata.ValidatePriority([]string{"user", "musicbrainz", "file"}); err != nil {
		t.Fatalf("custom priority invalid: %v", err)
	}

	badPriorities := [][]string{
		nil,
		{},
		{""},
		{"   "},
		{"user", "file "},
		{"user", "my layer"},
		{"user", "file", "user"},
	}
	for _, p := range badPriorities {
		if err := metadata.ValidatePriority(p); !errors.Is(err, metadata.ErrInvalidPriority) {
			t.Errorf("ValidatePriority(%v) = %v, want ErrInvalidPriority", p, err)
		}
	}
}

func TestTrackLayerCreditsJSONMergeAndValidation(t *testing.T) {
	t.Parallel()

	// 1. 3-state JSON Merge Patch round-trip: unset omitted, clear -> null, Set(nil) -> [].
	empty := metadata.TrackLayer{}
	rawEmpty, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal empty TrackLayer: %v", err)
	}
	if string(rawEmpty) != `{}` {
		t.Errorf("empty TrackLayer = %s, want {}", string(rawEmpty))
	}

	cleared := metadata.TrackLayer{Credits: metadata.Clear[[]credits.Entry]()}
	rawCleared, err := json.Marshal(cleared)
	if err != nil {
		t.Fatalf("marshal cleared credits: %v", err)
	}
	if string(rawCleared) != `{"credits":null}` {
		t.Errorf("cleared TrackLayer = %s, want {\"credits\":null}", string(rawCleared))
	}
	var decodedCleared metadata.TrackLayer
	if err := json.Unmarshal(rawCleared, &decodedCleared); err != nil {
		t.Fatalf("unmarshal cleared credits: %v", err)
	}
	if decodedCleared.Credits.State != metadata.FieldClear {
		t.Errorf("decodedCleared.Credits.State = %v, want FieldClear", decodedCleared.Credits.State)
	}

	emptySet := metadata.TrackLayer{Credits: metadata.Set[[]credits.Entry](nil)}
	rawEmptySet, err := json.Marshal(emptySet)
	if err != nil {
		t.Fatalf("marshal Set(nil) credits: %v", err)
	}
	if string(rawEmptySet) != `{"credits":[]}` {
		t.Errorf("Set(nil) TrackLayer = %s, want {\"credits\":[]}", string(rawEmptySet))
	}
	var decodedEmptySet metadata.TrackLayer
	if err := json.Unmarshal(rawEmptySet, &decodedEmptySet); err != nil {
		t.Fatalf("unmarshal Set(nil) credits: %v", err)
	}
	if decodedEmptySet.Credits.State != metadata.FieldSet || len(decodedEmptySet.Credits.Value) != 0 {
		t.Errorf("decodedEmptySet.Credits = %+v, want FieldSet([])", decodedEmptySet.Credits)
	}

	// 2. List replacement as a unit across priority layers, fallthrough when unset, clear stops fallthrough.
	fileCredits := []credits.Entry{
		{ArtistID: "art_01", Role: credits.RolePrimary, Position: 0},
		{ArtistID: "art_02", Role: credits.RoleFeatured, Position: 1},
	}
	userCredits := []credits.Entry{
		{ArtistID: "art_03", Role: credits.RoleGuest, Position: 0},
	}

	mergedReplace := metadata.MergeTrack(map[string]metadata.TrackLayer{
		"file": {Title: metadata.Set("Song"), Credits: metadata.Set(fileCredits)},
		"user": {Credits: metadata.Set(userCredits)},
	}, []string{"user", "file"})
	if !reflect.DeepEqual(mergedReplace.Credits, userCredits) {
		t.Errorf("mergedReplace.Credits = %+v, want %+v", mergedReplace.Credits, userCredits)
	}

	mergedFallthrough := metadata.MergeTrack(map[string]metadata.TrackLayer{
		"file": {Title: metadata.Set("Song"), Credits: metadata.Set(fileCredits)},
		"user": {Title: metadata.Set("Song (Edited)")},
	}, []string{"user", "file"})
	if !reflect.DeepEqual(mergedFallthrough.Credits, fileCredits) {
		t.Errorf("mergedFallthrough.Credits = %+v, want %+v", mergedFallthrough.Credits, fileCredits)
	}

	mergedClear := metadata.MergeTrack(map[string]metadata.TrackLayer{
		"file": {Title: metadata.Set("Song"), Credits: metadata.Set(fileCredits)},
		"user": {Credits: metadata.Clear[[]credits.Entry]()},
	}, []string{"user", "file"})
	if mergedClear.Credits == nil || len(mergedClear.Credits) != 0 {
		t.Errorf("mergedClear.Credits = %#v, want non-nil empty slice", mergedClear.Credits)
	}

	// 3. Invalid credits rejected on TrackLayer.Validate() and ResolvedTrack.Validate().
	invalidCredits := []credits.Entry{
		{ArtistID: "art_01", Role: credits.RolePrimary, Position: 0},
		{ArtistID: "art_02", Role: credits.RoleGuest, Position: 1},
	}
	invalidLayer := metadata.TrackLayer{Credits: metadata.Set(invalidCredits)}
	err = invalidLayer.Validate()
	if !errors.Is(err, metadata.ErrInvalidLayer) || !errors.Is(err, credits.ErrInvalidCredit) {
		t.Errorf("invalidLayer.Validate() = %v, want ErrInvalidLayer + ErrInvalidCredit", err)
	}

	resolvedInvalid := metadata.MergeTrack(map[string]metadata.TrackLayer{
		"user": invalidLayer,
	}, []string{"user", "file"})
	if err := resolvedInvalid.Validate(); !errors.Is(err, credits.ErrInvalidCredit) {
		t.Errorf("resolvedInvalid.Validate() = %v, want ErrInvalidCredit", err)
	}

	if err := (metadata.TrackLayer{Credits: metadata.Clear[[]credits.Entry]()}).Validate(); err != nil {
		t.Errorf("TrackLayer with cleared credits unexpected Validate() error: %v", err)
	}
}
