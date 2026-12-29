package database

import (
	"crypto/rand"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"
)

const (
	// PrefixAlbum is the ID prefix for canonical albums.
	PrefixAlbum = "alb_"
	// PrefixAlbumVariant is the ID prefix for album variants.
	PrefixAlbumVariant = "var_"
	// PrefixSong is the ID prefix for canonical songs.
	PrefixSong = "sng_"
	// PrefixTrack is the ID prefix for variant tracks.
	PrefixTrack = "trk_"
	// PrefixMediaFile is the ID prefix for media_files rows.
	PrefixMediaFile = "fil_"
	// PrefixArtist is the ID prefix for artists rows.
	PrefixArtist = "art_"
)

// IDGenerator produces thread-safe, monotonic prefixed ULIDs without package globals.
type IDGenerator struct {
	mu      sync.Mutex
	entropy io.Reader
	now     func() time.Time
}

// NewIDGenerator creates an IDGenerator using crypto/rand monotonic entropy and time.Now.
func NewIDGenerator() *IDGenerator {
	return NewIDGeneratorWithClock(time.Now)
}

// NewIDGeneratorWithClock creates an IDGenerator with an injected clock function.
func NewIDGeneratorWithClock(now func() time.Time) *IDGenerator {
	if now == nil {
		now = time.Now
	}
	return &IDGenerator{
		entropy: ulid.Monotonic(rand.Reader, 0),
		now:     now,
	}
}

// New generates a monotonic ULID with the supplied prefix.
func (g *IDGenerator) New(prefix string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	id, err := ulid.New(ulid.Timestamp(g.now().UTC()), g.entropy)
	if err != nil {
		return "", fmt.Errorf("generate ulid for %q: %w", prefix, err)
	}
	return prefix + id.String(), nil
}

// NewAlbumID generates a prefixed album ID (alb_...).
func (g *IDGenerator) NewAlbumID() (string, error) {
	return g.New(PrefixAlbum)
}

// NewAlbumVariantID generates a prefixed album variant ID (var_...).
func (g *IDGenerator) NewAlbumVariantID() (string, error) {
	return g.New(PrefixAlbumVariant)
}

// NewSongID generates a prefixed song ID (sng_...).
func (g *IDGenerator) NewSongID() (string, error) {
	return g.New(PrefixSong)
}

// NewTrackID generates a prefixed track ID (trk_...).
func (g *IDGenerator) NewTrackID() (string, error) {
	return g.New(PrefixTrack)
}

// NewMediaFileID generates a prefixed media file ID (fil_...).
func (g *IDGenerator) NewMediaFileID() (string, error) {
	return g.New(PrefixMediaFile)
}

// NewArtistID generates a prefixed artist ID (art_...).
func (g *IDGenerator) NewArtistID() (string, error) {
	return g.New(PrefixArtist)
}
