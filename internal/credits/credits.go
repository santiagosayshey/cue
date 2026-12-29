package credits

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Role identifies how an artist is credited on a track.
type Role string

const (
	// RolePrimary identifies a lead artist whose credit drives album ownership and main discography.
	RolePrimary Role = "primary"
	// RoleFeatured identifies a featured performer alongside a primary or guest artist.
	RoleFeatured Role = "featured"
	// RoleGuest identifies a performer on a track that does not belong to their main album discography.
	RoleGuest Role = "guest"

	// RoleProducer identifies a track producer (non-performing).
	RoleProducer Role = "producer"
	// RoleEngineer identifies a recording or mastering engineer (non-performing).
	RoleEngineer Role = "engineer"
	// RoleMixer identifies a mixing engineer (non-performing).
	RoleMixer Role = "mixer"
	// RoleComposer identifies a musical composer (non-performing).
	RoleComposer Role = "composer"
	// RoleLyricist identifies a lyricist (non-performing).
	RoleLyricist Role = "lyricist"
	// RoleConductor identifies a conductor (non-performing).
	RoleConductor Role = "conductor"
	// RoleRemixer identifies a remixer (non-performing).
	RoleRemixer Role = "remixer"
)

// ArtistKind classifies a node in the People/Groups/Personas artist graph.
type ArtistKind string

const (
	// KindPerson represents a real person node connecting groups and solo personas.
	KindPerson ArtistKind = "person"
	// KindGroup represents a band, duo, or collective.
	KindGroup ArtistKind = "group"
	// KindPersona represents a solo stage name or alias linked to a person.
	KindPersona ArtistKind = "persona"
	// KindUnknown is the default kind for newly scanned uncurated artists.
	KindUnknown ArtistKind = "unknown"
)

// RelationType classifies a directed edge in artist_relations.
type RelationType string

const (
	// RelationMember connects a person (source) to a group (target).
	RelationMember RelationType = "member"
	// RelationPersona connects a person (source) to a solo persona (target).
	RelationPersona RelationType = "persona"
)

var (
	// ErrInvalidCredit indicates a track credit list violates credit invariants.
	ErrInvalidCredit = errors.New("invalid track credit")
	// ErrInvalidArtist indicates an artist field violates schema invariants.
	ErrInvalidArtist = errors.New("invalid artist")
	// ErrInvalidRelation indicates an artist graph relation violates invariants.
	ErrInvalidRelation = errors.New("invalid artist relation")
)

// Entry is a resolved track credit persisted in track_layers and materialized to track_credits.
type Entry struct {
	ArtistID string `json:"artist_id"`
	Role     Role   `json:"role"`
	Position int    `json:"position"`
}

// RawCredit is a scanned track credit before artist name resolution.
type RawCredit struct {
	ArtistName string
	Role       Role
	Position   int
}

// ArtistRef identifies a derived artist by ID and display name.
type ArtistRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// TrackCredit combines a resolved credit entry with the artist's display name for derivation.
type TrackCredit struct {
	ArtistID   string
	ArtistName string
	Role       Role
	Position   int
}

// DerivedAlbumArtists holds the primary and guest artists derived strictly from an album's tracks.
type DerivedAlbumArtists struct {
	Primary []ArtistRef
	Guest   []ArtistRef
}

// IsValid reports whether r is a recognized performing or non-performing role.
func (r Role) IsValid() bool {
	return r.IsPerforming() || r.IsNonPerforming()
}

// IsPerforming reports whether r is a performing role (primary, featured, or guest).
func (r Role) IsPerforming() bool {
	switch r {
	case RolePrimary, RoleFeatured, RoleGuest:
		return true
	case RoleProducer, RoleEngineer, RoleMixer, RoleComposer, RoleLyricist, RoleConductor, RoleRemixer:
		return false
	default:
		return false
	}
}

// IsNonPerforming reports whether r is a non-performing production or writing role.
func (r Role) IsNonPerforming() bool {
	switch r {
	case RoleProducer, RoleEngineer, RoleMixer, RoleComposer, RoleLyricist, RoleConductor, RoleRemixer:
		return true
	case RolePrimary, RoleFeatured, RoleGuest:
		return false
	default:
		return false
	}
}

// IsValid reports whether k is a valid artist kind.
func (k ArtistKind) IsValid() bool {
	switch k {
	case KindPerson, KindGroup, KindPersona, KindUnknown:
		return true
	default:
		return false
	}
}

// IsValid reports whether r is a valid artist relation type.
func (r RelationType) IsValid() bool {
	switch r {
	case RelationMember, RelationPersona:
		return true
	default:
		return false
	}
}

// NormalizeArtistName returns the trimmed lowercase lookup key for an artist name.
func NormalizeArtistName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// Validate enforces all four track credit invariants:
//   - every entry has a non-empty artist_id, valid role, and position >= 0
//   - no duplicate (artist_id, role) pairs
//   - primary and guest never co-occur on the same track
//   - at most one performing role per artist per track (non-performing roles stack freely)
func Validate(entries []Entry) error {
	type artistRoleKey struct {
		artistID string
		role     Role
	}

	var hasPrimary, hasGuest bool
	seenPair := make(map[artistRoleKey]struct{}, len(entries))
	performingByArtist := make(map[string]Role, len(entries))

	for i, e := range entries {
		artistID := strings.TrimSpace(e.ArtistID)
		if artistID == "" {
			return fmt.Errorf("%w: entry %d artist_id must not be blank", ErrInvalidCredit, i)
		}
		if !e.Role.IsValid() {
			return fmt.Errorf("%w: entry %d unknown role %q", ErrInvalidCredit, i, e.Role)
		}
		if e.Position < 0 {
			return fmt.Errorf("%w: entry %d position must be >= 0, got %d", ErrInvalidCredit, i, e.Position)
		}

		key := artistRoleKey{artistID: artistID, role: e.Role}
		if _, dup := seenPair[key]; dup {
			return fmt.Errorf("%w: duplicate credit (%q, %q)", ErrInvalidCredit, artistID, e.Role)
		}
		seenPair[key] = struct{}{}

		if err := checkPerformingInvariants(artistID, e.Role, performingByArtist, &hasPrimary, &hasGuest); err != nil {
			return err
		}
	}
	return nil
}

func checkPerformingInvariants(
	artistID string,
	role Role,
	performingByArtist map[string]Role,
	hasPrimary *bool,
	hasGuest *bool,
) error {
	if !role.IsPerforming() {
		return nil
	}
	if prev, exists := performingByArtist[artistID]; exists {
		return fmt.Errorf(
			"%w: artist %q cannot hold multiple performing roles (%q and %q) on the same track",
			ErrInvalidCredit, artistID, prev, role,
		)
	}
	performingByArtist[artistID] = role

	if role == RolePrimary {
		*hasPrimary = true
	}
	if role == RoleGuest {
		*hasGuest = true
	}
	if *hasPrimary && *hasGuest {
		return fmt.Errorf("%w: primary and guest credits cannot co-occur on the same track", ErrInvalidCredit)
	}
	return nil
}

// Normalize returns a non-nil copy of entries with trimmed artist IDs ordered stably by Position.
func Normalize(entries []Entry) []Entry {
	if len(entries) == 0 {
		return []Entry{}
	}
	out := make([]Entry, len(entries))
	for i, e := range entries {
		out[i] = Entry{
			ArtistID: strings.TrimSpace(e.ArtistID),
			Role:     e.Role,
			Position: e.Position,
		}
	}
	slices.SortStableFunc(out, func(a, b Entry) int {
		return cmp.Compare(a.Position, b.Position)
	})
	return out
}

// DeriveAlbumArtists computes an album's primary and guest artists strictly from its tracks'
// credits while preserving explicit billing order (never sorting alphabetically).
func DeriveAlbumArtists(tracks [][]TrackCredit) DerivedAlbumArtists {
	primary := []ArtistRef{}
	guestCandidates := []ArtistRef{}
	seenPrimary := make(map[string]struct{})
	seenGuest := make(map[string]struct{})

	for _, track := range tracks {
		ordered := slices.Clone(track)
		slices.SortStableFunc(ordered, func(a, b TrackCredit) int {
			return cmp.Compare(a.Position, b.Position)
		})
		for _, tc := range ordered {
			switch tc.Role {
			case RolePrimary:
				if _, ok := seenPrimary[tc.ArtistID]; !ok {
					seenPrimary[tc.ArtistID] = struct{}{}
					primary = append(primary, ArtistRef{ID: tc.ArtistID, Name: tc.ArtistName})
				}
			case RoleGuest:
				if _, ok := seenGuest[tc.ArtistID]; !ok {
					seenGuest[tc.ArtistID] = struct{}{}
					guestCandidates = append(guestCandidates, ArtistRef{ID: tc.ArtistID, Name: tc.ArtistName})
				}
			case RoleFeatured, RoleProducer, RoleEngineer, RoleMixer, RoleComposer, RoleLyricist, RoleConductor, RoleRemixer:
				// Featured and non-performing roles never bubble up to derived album artists.
			}
		}
	}

	guest := []ArtistRef{}
	for _, g := range guestCandidates {
		if _, isPrimary := seenPrimary[g.ID]; !isPrimary {
			guest = append(guest, g)
		}
	}

	return DerivedAlbumArtists{
		Primary: primary,
		Guest:   guest,
	}
}
