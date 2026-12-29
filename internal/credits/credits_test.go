package credits_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/santiagosayshey/cue/internal/credits"
)

func TestRoleKindRelationAndNormalize(t *testing.T) {
	t.Parallel()

	performing := []credits.Role{
		credits.RolePrimary,
		credits.RoleFeatured,
		credits.RoleGuest,
	}
	for _, r := range performing {
		if !r.IsValid() || !r.IsPerforming() || r.IsNonPerforming() {
			t.Errorf("role %q: valid=%v performing=%v nonPerforming=%v", r, r.IsValid(), r.IsPerforming(), r.IsNonPerforming())
		}
	}

	nonPerforming := []credits.Role{
		credits.RoleProducer,
		credits.RoleEngineer,
		credits.RoleMixer,
		credits.RoleComposer,
		credits.RoleLyricist,
		credits.RoleConductor,
		credits.RoleRemixer,
	}
	for _, r := range nonPerforming {
		if !r.IsValid() || r.IsPerforming() || !r.IsNonPerforming() {
			t.Errorf("role %q: valid=%v performing=%v nonPerforming=%v", r, r.IsValid(), r.IsPerforming(), r.IsNonPerforming())
		}
	}

	badRole := credits.Role("backing_vocalist")
	if badRole.IsValid() || badRole.IsPerforming() || badRole.IsNonPerforming() {
		t.Errorf("invalid role %q unexpectedly classified as valid", badRole)
	}

	for _, k := range []credits.ArtistKind{credits.KindPerson, credits.KindGroup, credits.KindPersona, credits.KindUnknown} {
		if !k.IsValid() {
			t.Errorf("kind %q should be valid", k)
		}
	}
	if credits.ArtistKind("label").IsValid() {
		t.Error("invalid kind should not be valid")
	}

	for _, rel := range []credits.RelationType{credits.RelationMember, credits.RelationPersona} {
		if !rel.IsValid() {
			t.Errorf("relation %q should be valid", rel)
		}
	}
	if credits.RelationType("collaborator").IsValid() {
		t.Error("invalid relation should not be valid")
	}

	if got := credits.NormalizeArtistName("  André 3000 \t"); got != "andré 3000" {
		t.Errorf("NormalizeArtistName = %q, want %q", got, "andré 3000")
	}
}

func TestValidateCreditsInvariants(t *testing.T) {
	t.Parallel()

	validCases := []struct {
		name    string
		entries []credits.Entry
	}{
		{
			name:    "empty credits",
			entries: nil,
		},
		{
			name: "standard primary with feature",
			entries: []credits.Entry{
				{ArtistID: "art_01", Role: credits.RolePrimary, Position: 0},
				{ArtistID: "art_02", Role: credits.RoleFeatured, Position: 1},
			},
		},
		{
			name: "guest with feature",
			entries: []credits.Entry{
				{ArtistID: "art_01", Role: credits.RoleGuest, Position: 0},
				{ArtistID: "art_02", Role: credits.RoleFeatured, Position: 1},
			},
		},
		{
			name: "team-up multiple primaries",
			entries: []credits.Entry{
				{ArtistID: "art_jayz", Role: credits.RolePrimary, Position: 0},
				{ArtistID: "art_kanye", Role: credits.RolePrimary, Position: 1},
			},
		},
		{
			name: "performing stacked with non-performing roles",
			entries: []credits.Entry{
				{ArtistID: "art_metro", Role: credits.RolePrimary, Position: 0},
				{ArtistID: "art_metro", Role: credits.RoleProducer, Position: 1},
				{ArtistID: "art_metro", Role: credits.RoleMixer, Position: 2},
				{ArtistID: "art_vox", Role: credits.RoleFeatured, Position: 3},
			},
		},
		{
			name: "non-performing only",
			entries: []credits.Entry{
				{ArtistID: "art_comp", Role: credits.RoleComposer, Position: 0},
				{ArtistID: "art_cond", Role: credits.RoleConductor, Position: 1},
			},
		},
	}

	for _, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			t.Parallel()
			if err := credits.Validate(tc.entries); err != nil {
				t.Errorf("Validate() unexpected error: %v", err)
			}
		})
	}

	invalidCases := []struct {
		name    string
		entries []credits.Entry
	}{
		{
			name: "primary and guest on same track",
			entries: []credits.Entry{
				{ArtistID: "art_frank", Role: credits.RolePrimary, Position: 0},
				{ArtistID: "art_andre", Role: credits.RoleGuest, Position: 1},
			},
		},
		{
			name: "same artist primary and featured",
			entries: []credits.Entry{
				{ArtistID: "art_01", Role: credits.RolePrimary, Position: 0},
				{ArtistID: "art_01", Role: credits.RoleFeatured, Position: 1},
			},
		},
		{
			name: "same artist guest and featured",
			entries: []credits.Entry{
				{ArtistID: "art_01", Role: credits.RoleGuest, Position: 0},
				{ArtistID: "art_01", Role: credits.RoleFeatured, Position: 1},
			},
		},
		{
			name: "duplicate artist and role",
			entries: []credits.Entry{
				{ArtistID: "art_01", Role: credits.RoleProducer, Position: 0},
				{ArtistID: "art_01", Role: credits.RoleProducer, Position: 1},
			},
		},
		{
			name: "negative position",
			entries: []credits.Entry{
				{ArtistID: "art_01", Role: credits.RolePrimary, Position: -1},
			},
		},
		{
			name: "blank artist id",
			entries: []credits.Entry{
				{ArtistID: "   ", Role: credits.RolePrimary, Position: 0},
			},
		},
		{
			name: "invalid role",
			entries: []credits.Entry{
				{ArtistID: "art_01", Role: credits.Role("dj"), Position: 0},
			},
		},
	}

	for _, tc := range invalidCases {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			t.Parallel()
			if err := credits.Validate(tc.entries); !errors.Is(err, credits.ErrInvalidCredit) {
				t.Errorf("Validate() = %v, want ErrInvalidCredit", err)
			}
		})
	}
}

func TestDeriveAlbumArtists(t *testing.T) {
	t.Parallel()

	t.Run("blonde with solo reprise guest cut", func(t *testing.T) {
		t.Parallel()
		got := credits.DeriveAlbumArtists([][]credits.TrackCredit{
			{
				{ArtistID: "art_frank", ArtistName: "Frank Ocean", Role: credits.RolePrimary, Position: 0},
				{ArtistID: "art_malay", ArtistName: "Malay", Role: credits.RoleProducer, Position: 1},
			},
			{
				{ArtistID: "art_andre", ArtistName: "André 3000", Role: credits.RoleGuest, Position: 0},
			},
			{
				{ArtistID: "art_frank", ArtistName: "Frank Ocean", Role: credits.RolePrimary, Position: 0},
				{ArtistID: "art_bey", ArtistName: "Beyoncé", Role: credits.RoleFeatured, Position: 1},
			},
		})
		wantPrimary := []credits.ArtistRef{{ID: "art_frank", Name: "Frank Ocean"}}
		wantGuest := []credits.ArtistRef{{ID: "art_andre", Name: "André 3000"}}
		if !reflect.DeepEqual(got.Primary, wantPrimary) {
			t.Errorf("Primary = %+v, want %+v", got.Primary, wantPrimary)
		}
		if !reflect.DeepEqual(got.Guest, wantGuest) {
			t.Errorf("Guest = %+v, want %+v", got.Guest, wantGuest)
		}
	})

	t.Run("school of rock zero primary soundtrack", func(t *testing.T) {
		t.Parallel()
		got := credits.DeriveAlbumArtists([][]credits.TrackCredit{
			{
				{ArtistID: "art_sor", ArtistName: "School of Rock", Role: credits.RoleGuest, Position: 0},
				{ArtistID: "art_jb", ArtistName: "Jack Black", Role: credits.RoleFeatured, Position: 1},
			},
			{
				{ArtistID: "art_acdc", ArtistName: "AC/DC", Role: credits.RoleGuest, Position: 0},
			},
			{
				{ArtistID: "art_sor", ArtistName: "School of Rock", Role: credits.RoleGuest, Position: 0},
			},
		})
		if len(got.Primary) != 0 || got.Primary == nil {
			t.Errorf("Primary = %#v, want non-nil empty slice", got.Primary)
		}
		wantGuest := []credits.ArtistRef{
			{ID: "art_sor", Name: "School of Rock"},
			{ID: "art_acdc", Name: "AC/DC"},
		}
		if !reflect.DeepEqual(got.Guest, wantGuest) {
			t.Errorf("Guest = %+v, want %+v", got.Guest, wantGuest)
		}
	})

	t.Run("explicit billing order never alphabetical", func(t *testing.T) {
		t.Parallel()
		// Pass position 1 before position 0 to prove position ordering wins over slice order and alphabet.
		got := credits.DeriveAlbumArtists([][]credits.TrackCredit{
			{
				{ArtistID: "art_alpha", ArtistName: "Alpha", Role: credits.RolePrimary, Position: 1},
				{ArtistID: "art_zed", ArtistName: "Zed", Role: credits.RolePrimary, Position: 0},
			},
		})
		wantPrimary := []credits.ArtistRef{
			{ID: "art_zed", Name: "Zed"},
			{ID: "art_alpha", Name: "Alpha"},
		}
		if !reflect.DeepEqual(got.Primary, wantPrimary) {
			t.Errorf("Primary = %+v, want %+v", got.Primary, wantPrimary)
		}
		if len(got.Guest) != 0 || got.Guest == nil {
			t.Errorf("Guest = %#v, want non-nil empty slice", got.Guest)
		}
	})

	t.Run("empty tracks returns non-nil slices", func(t *testing.T) {
		t.Parallel()
		got := credits.DeriveAlbumArtists(nil)
		if got.Primary == nil || len(got.Primary) != 0 {
			t.Errorf("Primary = %#v, want non-nil empty", got.Primary)
		}
		if got.Guest == nil || len(got.Guest) != 0 {
			t.Errorf("Guest = %#v, want non-nil empty", got.Guest)
		}
	})
}

func TestParseFileTagCredits(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		tags map[string][]string
		want []credits.RawCredit
	}{
		{
			name: "prefer multi-value ARTISTS and ALBUMARTISTS over singular",
			tags: map[string][]string{
				"ARTIST":       {"Jay-Z & Kanye West"},
				"ARTISTS":      {"Jay-Z", "Kanye West"},
				"ALBUMARTIST":  {"Jay-Z & Kanye West"},
				"ALBUMARTISTS": {"Jay-Z", "Kanye West"},
			},
			want: []credits.RawCredit{
				{ArtistName: "Jay-Z", Role: credits.RolePrimary, Position: 0},
				{ArtistName: "Kanye West", Role: credits.RolePrimary, Position: 1},
			},
		},
		{
			name: "split feat dot",
			tags: map[string][]string{
				"ARTIST": {"Dominic Fike feat. Weezer"},
			},
			want: []credits.RawCredit{
				{ArtistName: "Dominic Fike", Role: credits.RolePrimary, Position: 0},
				{ArtistName: "Weezer", Role: credits.RoleFeatured, Position: 1},
			},
		},
		{
			name: "split parenthesized ft dot",
			tags: map[string][]string{
				"ARTIST": {"Dominic Fike (ft. Weezer)"},
			},
			want: []credits.RawCredit{
				{ArtistName: "Dominic Fike", Role: credits.RolePrimary, Position: 0},
				{ArtistName: "Weezer", Role: credits.RoleFeatured, Position: 1},
			},
		},
		{
			name: "split bracketed featuring case-insensitive",
			tags: map[string][]string{
				"ARTIST": {"Daft Punk [FEATURING Pharrell Williams]"},
			},
			want: []credits.RawCredit{
				{ArtistName: "Daft Punk", Role: credits.RolePrimary, Position: 0},
				{ArtistName: "Pharrell Williams", Role: credits.RoleFeatured, Position: 1},
			},
		},
		{
			name: "never split and ampersand comma or slash",
			tags: map[string][]string{
				"ARTIST": {"Frank Black and the Catholics"},
			},
			want: []credits.RawCredit{
				{ArtistName: "Frank Black and the Catholics", Role: credits.RolePrimary, Position: 0},
			},
		},
		{
			name: "never split ampersand comma slash or embedded ft/feat words",
			tags: map[string][]string{
				"ARTISTS": {"Simon & Garfunkel", "Earth, Wind & Fire", "Tyler, The Creator", "AC/DC", "Daft Punk", "The Features"},
			},
			want: []credits.RawCredit{
				{ArtistName: "Simon & Garfunkel", Role: credits.RolePrimary, Position: 0},
				{ArtistName: "Earth, Wind & Fire", Role: credits.RolePrimary, Position: 1},
				{ArtistName: "Tyler, The Creator", Role: credits.RolePrimary, Position: 2},
				{ArtistName: "AC/DC", Role: credits.RolePrimary, Position: 3},
				{ArtistName: "Daft Punk", Role: credits.RolePrimary, Position: 4},
				{ArtistName: "The Features", Role: credits.RolePrimary, Position: 5},
			},
		},
		{
			name: "trim trailing comma or semicolon only when inline feature stripped",
			tags: map[string][]string{
				"ARTISTS": {"Artist A, feat. Artist B", "Artist C; ft. Artist D", "Tyler, The Creator, feat. Frank Ocean"},
			},
			want: []credits.RawCredit{
				{ArtistName: "Artist A", Role: credits.RolePrimary, Position: 0},
				{ArtistName: "Artist C", Role: credits.RolePrimary, Position: 1},
				{ArtistName: "Tyler, The Creator", Role: credits.RolePrimary, Position: 2},
				{ArtistName: "Artist B", Role: credits.RoleFeatured, Position: 3},
				{ArtistName: "Artist D", Role: credits.RoleFeatured, Position: 4},
				{ArtistName: "Frank Ocean", Role: credits.RoleFeatured, Position: 5},
			},
		},
		{
			name: "various artists albumartist produces guest and never stores various artists",
			tags: map[string][]string{
				"ALBUMARTIST": {"Various Artists"},
				"ARTIST":      {"Jack Black feat. Kyle Gass"},
			},
			want: []credits.RawCredit{
				{ArtistName: "Jack Black", Role: credits.RoleGuest, Position: 0},
				{ArtistName: "Kyle Gass", Role: credits.RoleFeatured, Position: 1},
			},
		},
		{
			name: "compilation flag 1 produces guest",
			tags: map[string][]string{
				"COMPILATION": {"1"},
				"ALBUMARTIST": {"School of Rock Cast"},
				"ARTIST":      {"School of Rock"},
			},
			want: []credits.RawCredit{
				{ArtistName: "School of Rock", Role: credits.RoleGuest, Position: 0},
			},
		},
		{
			name: "compilation flag true and va soundtrack detection",
			tags: map[string][]string{
				"ALBUMARTIST": {"Soundtrack"},
				"ARTIST":      {"Dick Dale"},
			},
			want: []credits.RawCredit{
				{ArtistName: "Dick Dale", Role: credits.RoleGuest, Position: 0},
			},
		},
		{
			name: "solo reprise zero overlap with albumartist becomes guest",
			tags: map[string][]string{
				"ALBUMARTIST": {"Frank Ocean"},
				"ARTIST":      {"André 3000"},
			},
			want: []credits.RawCredit{
				{ArtistName: "André 3000", Role: credits.RoleGuest, Position: 0},
			},
		},
		{
			name: "non-compilation with albumartist splits primary and additional featured",
			tags: map[string][]string{
				"ALBUMARTIST": {"Dominic Fike"},
				"ARTISTS":     {"Dominic Fike", "Weezer"},
			},
			want: []credits.RawCredit{
				{ArtistName: "Dominic Fike", Role: credits.RolePrimary, Position: 0},
				{ArtistName: "Weezer", Role: credits.RoleFeatured, Position: 1},
			},
		},
		{
			name: "timbaland primary plus producer stacks freely",
			tags: map[string][]string{
				"ARTIST":   {"Timbaland feat. Nelly Furtado"},
				"PRODUCER": {"Timbaland"},
				"ENGINEER": {"Jimmy Douglass"},
				"MIXER":    {"Jimmy Douglass"},
				"COMPOSER": {"Tim Mosley"},
			},
			want: []credits.RawCredit{
				{ArtistName: "Timbaland", Role: credits.RolePrimary, Position: 0},
				{ArtistName: "Nelly Furtado", Role: credits.RoleFeatured, Position: 1},
				{ArtistName: "Timbaland", Role: credits.RoleProducer, Position: 2},
				{ArtistName: "Jimmy Douglass", Role: credits.RoleEngineer, Position: 3},
				{ArtistName: "Jimmy Douglass", Role: credits.RoleMixer, Position: 4},
				{ArtistName: "Tim Mosley", Role: credits.RoleComposer, Position: 5},
			},
		},
		{
			name: "deduplicates same artist and prevents duplicate performing roles",
			tags: map[string][]string{
				"ARTISTS":  {"Pixies", "pixies", "Pixies feat. Pixies"},
				"PRODUCER": {"Gil Norton", "gil norton"},
			},
			want: []credits.RawCredit{
				{ArtistName: "Pixies", Role: credits.RolePrimary, Position: 0},
				{ArtistName: "Gil Norton", Role: credits.RoleProducer, Position: 1},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := credits.ParseFileTagCredits(tc.tags)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ParseFileTagCredits() = %+v, want %+v", got, tc.want)
			}

			// Every parsed result must satisfy all four credit invariants once mapped to IDs.
			entries := make([]credits.Entry, 0, len(got))
			for _, rc := range got {
				entries = append(entries, credits.Entry{
					ArtistID: "art_" + credits.NormalizeArtistName(rc.ArtistName),
					Role:     rc.Role,
					Position: rc.Position,
				})
			}
			if err := credits.Validate(entries); err != nil {
				t.Errorf("parsed credits failed Validate(): %v", err)
			}
		})
	}
}
