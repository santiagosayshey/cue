package contract_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/santiagosayshey/cue/internal/credits"
	"github.com/santiagosayshey/cue/internal/scanner"
)

type artistRefDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type trackCreditDTO struct {
	ArtistID   string `json:"artist_id"`
	ArtistName string `json:"artist_name"`
	Role       string `json:"role"`
	Position   int    `json:"position"`
}

type albumWithCreditsDTO struct {
	ID             string         `json:"id"`
	Title          string         `json:"title"`
	ReleaseYear    *int           `json:"release_year"`
	Genres         []string       `json:"genres"`
	PrimaryArtists []artistRefDTO `json:"primary_artists"`
	GuestArtists   []artistRefDTO `json:"guest_artists"`
	Tracks         []struct {
		ID          string           `json:"id"`
		Title       string           `json:"title"`
		DiscNumber  int64            `json:"disc_number"`
		TrackNumber int64            `json:"track_number"`
		DurationMs  int64            `json:"duration_ms"`
		Genres      []string         `json:"genres"`
		Credits     []trackCreditDTO `json:"credits"`
	} `json:"tracks"`
}

type albumsWithCreditsResponse struct {
	Items []albumWithCreditsDTO `json:"items"`
}

type artistSummaryDTO struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	SortName string `json:"sort_name"`
	Kind     string `json:"kind"`
}

type artistsListResponse struct {
	Items []artistSummaryDTO `json:"items"`
}

type artistRelationDTO struct {
	ArtistID   string `json:"artist_id"`
	ArtistName string `json:"artist_name"`
	Kind       string `json:"kind"`
	Relation   string `json:"relation"`
	Direction  string `json:"direction"`
}

type artistDetailResponse struct {
	ID        string                `json:"id"`
	Name      string                `json:"name"`
	SortName  string                `json:"sort_name"`
	Kind      string                `json:"kind"`
	Relations []artistRelationDTO   `json:"relations"`
	Albums    []albumWithCreditsDTO `json:"albums"`
	AppearsOn []albumWithCreditsDTO `json:"appears_on"`
}

func TestContractScanMultiArtistFixturesDerivedAlbumArtistsAndArtistEndpoints(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	env.copyFixture(t, "silent.flac", "test-album/silent.flac")
	env.copyFixture(t, "silent.mp3", "singles/silent.mp3")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	jobID := triggerScan(t, ctx, env)
	if err := env.Queue.WaitForJob(ctx, jobID); err != nil {
		t.Fatalf("WaitForJob(%d) error: %v", jobID, err)
	}

	// 1. Verify GET /api/cue/v1/albums exposes derived primary_artists, guest_artists, and track credits.
	albums := fetchAlbumsWithCredits(t, ctx, env)
	if len(albums.Items) != 2 {
		t.Fatalf("len(albums) = %d, want 2", len(albums.Items))
	}

	var flacAlbum, mp3Album *albumWithCreditsDTO
	for i := range albums.Items {
		alb := &albums.Items[i]
		if len(alb.Tracks) != 1 {
			t.Fatalf("album %q tracks = %d, want 1", alb.ID, len(alb.Tracks))
		}
		switch alb.Tracks[0].Title {
		case "Silent Track":
			flacAlbum = alb
		case "Silent MP3":
			mp3Album = alb
		}
	}
	if flacAlbum == nil || mp3Album == nil {
		t.Fatalf("missing expected albums: flac=%v mp3=%v", flacAlbum != nil, mp3Album != nil)
	}

	// silent.flac has ALBUMARTIST="Album Artist" and ARTIST=["Artist One", "Artist Two"] -> guest credits.
	if flacAlbum.PrimaryArtists == nil || len(flacAlbum.PrimaryArtists) != 0 {
		t.Errorf("flacAlbum.PrimaryArtists = %+v, want empty non-nil slice", flacAlbum.PrimaryArtists)
	}
	if len(flacAlbum.GuestArtists) != 2 ||
		flacAlbum.GuestArtists[0].Name != "Artist One" ||
		flacAlbum.GuestArtists[1].Name != "Artist Two" {
		t.Errorf("flacAlbum.GuestArtists = %+v, want [Artist One, Artist Two]", flacAlbum.GuestArtists)
	}
	if len(flacAlbum.Tracks[0].Credits) != 2 ||
		flacAlbum.Tracks[0].Credits[0].ArtistName != "Artist One" ||
		flacAlbum.Tracks[0].Credits[0].Role != "guest" ||
		flacAlbum.Tracks[0].Credits[0].Position != 0 ||
		flacAlbum.Tracks[0].Credits[1].ArtistName != "Artist Two" ||
		flacAlbum.Tracks[0].Credits[1].Role != "guest" ||
		flacAlbum.Tracks[0].Credits[1].Position != 1 {
		t.Errorf("flacAlbum track credits = %+v", flacAlbum.Tracks[0].Credits)
	}

	// silent.mp3 has ARTIST=["Artist One"] and no ALBUMARTIST -> primary credit.
	if len(mp3Album.PrimaryArtists) != 1 || mp3Album.PrimaryArtists[0].Name != "Artist One" {
		t.Errorf("mp3Album.PrimaryArtists = %+v, want [Artist One]", mp3Album.PrimaryArtists)
	}
	if mp3Album.GuestArtists == nil || len(mp3Album.GuestArtists) != 0 {
		t.Errorf("mp3Album.GuestArtists = %+v, want empty non-nil slice", mp3Album.GuestArtists)
	}
	if len(mp3Album.Tracks[0].Credits) != 1 ||
		mp3Album.Tracks[0].Credits[0].ArtistName != "Artist One" ||
		mp3Album.Tracks[0].Credits[0].Role != "primary" ||
		mp3Album.Tracks[0].Credits[0].Position != 0 {
		t.Errorf("mp3Album track credits = %+v", mp3Album.Tracks[0].Credits)
	}

	// 2. Verify GET /api/cue/v1/artists lists deduplicated artists ("Artist One" shared across both albums).
	artists := fetchArtists(t, ctx, env)
	if len(artists.Items) != 2 {
		t.Fatalf("len(artists) = %d, want 2: %+v", len(artists.Items), artists.Items)
	}
	artistByName := make(map[string]artistSummaryDTO, len(artists.Items))
	for _, a := range artists.Items {
		if !strings.HasPrefix(a.ID, "art_") {
			t.Errorf("artist ID = %q, want art_ prefix", a.ID)
		}
		if a.Kind != "unknown" {
			t.Errorf("artist %q kind = %q, want unknown", a.Name, a.Kind)
		}
		artistByName[a.Name] = a
	}

	artistOne, ok := artistByName["Artist One"]
	if !ok {
		t.Fatalf("missing Artist One in %+v", artists.Items)
	}
	artistTwo, ok := artistByName["Artist Two"]
	if !ok {
		t.Fatalf("missing Artist Two in %+v", artists.Items)
	}

	// 3. GET /api/cue/v1/artists/{artistOne.ID}: main discography has mp3Album, appears_on has flacAlbum.
	detailOne := fetchArtistDetail(t, ctx, env, artistOne.ID)
	if detailOne.ID != artistOne.ID || detailOne.Name != "Artist One" {
		t.Errorf("detailOne header = (%q, %q)", detailOne.ID, detailOne.Name)
	}
	if detailOne.Relations == nil || len(detailOne.Relations) != 0 {
		t.Errorf("detailOne.Relations = %+v, want empty non-nil", detailOne.Relations)
	}
	if len(detailOne.Albums) != 1 || detailOne.Albums[0].ID != mp3Album.ID {
		t.Errorf("detailOne.Albums = %+v, want [%s]", detailOne.Albums, mp3Album.ID)
	}
	if len(detailOne.AppearsOn) != 1 || detailOne.AppearsOn[0].ID != flacAlbum.ID {
		t.Errorf("detailOne.AppearsOn = %+v, want [%s]", detailOne.AppearsOn, flacAlbum.ID)
	}

	// 4. GET /api/cue/v1/artists/{artistTwo.ID}: zero primary albums, appears_on has flacAlbum.
	detailTwo := fetchArtistDetail(t, ctx, env, artistTwo.ID)
	if detailTwo.Albums == nil || len(detailTwo.Albums) != 0 {
		t.Errorf("detailTwo.Albums = %+v, want empty non-nil", detailTwo.Albums)
	}
	if len(detailTwo.AppearsOn) != 1 || detailTwo.AppearsOn[0].ID != flacAlbum.ID {
		t.Errorf("detailTwo.AppearsOn = %+v, want [%s]", detailTwo.AppearsOn, flacAlbum.ID)
	}

	// 5. GET /api/cue/v1/artists/{missing} returns 404 Not Found.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, env.ServerURL+"/api/cue/v1/artists/art_01000000000000000000000000", nil)
	if err != nil {
		t.Fatalf("create missing artist request: %v", err)
	}
	resp, err := env.Client.Do(req)
	if err != nil {
		t.Fatalf("GET missing artist failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET missing artist status = %d, want 404", resp.StatusCode)
	}
}

func TestContractArtistGraphDiscographyGuestCutAndZeroVariousArtists(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := env.Writer.SyncLibrary(ctx, "test-music", env.MediaDir); err != nil {
		t.Fatalf("SyncLibrary() error: %v", err)
	}

	// Seed People/Groups/Personas graph via write pipe.
	charlesID, err := env.Writer.CreateArtist(ctx, "Charles Thompson", "Thompson, Charles", credits.KindPerson)
	if err != nil {
		t.Fatalf("CreateArtist(Charles Thompson): %v", err)
	}
	frankBlackID, err := env.Writer.CreateArtist(ctx, "Frank Black", "Frank Black", credits.KindPersona)
	if err != nil {
		t.Fatalf("CreateArtist(Frank Black): %v", err)
	}
	pixiesID, err := env.Writer.CreateArtist(ctx, "Pixies", "Pixies", credits.KindGroup)
	if err != nil {
		t.Fatalf("CreateArtist(Pixies): %v", err)
	}
	if err := env.Writer.UpsertArtistRelation(ctx, charlesID, pixiesID, credits.RelationMember); err != nil {
		t.Fatalf("UpsertArtistRelation(member): %v", err)
	}
	if err := env.Writer.UpsertArtistRelation(ctx, charlesID, frankBlackID, credits.RelationPersona); err != nil {
		t.Fatalf("UpsertArtistRelation(persona): %v", err)
	}

	// Ingest Blonde (with Solo (Reprise) guest cut + featured + non-performing producer)
	// and School of Rock soundtrack (COMPILATION=1, ALBUMARTIST=Various Artists -> zero stored Various Artists).
	if err := env.Writer.IngestFiles(ctx, []scanner.FileObservation{
		{
			LibraryID:   "test-music",
			RelPath:     "frank/blonde/01_nikes.flac",
			SizeBytes:   1000,
			MtimeNs:     100,
			Title:       "Nikes",
			AlbumTitle:  "Blonde",
			DiscNumber:  1,
			TrackNumber: 1,
			DurationMs:  314000,
			Format:      "FLAC",
			Credits: credits.ParseFileTagCredits(map[string][]string{
				"ALBUMARTIST": {"Frank Ocean"},
				"ARTIST":      {"Frank Ocean"},
				"PRODUCER":    {"Malay"},
			}),
		},
		{
			LibraryID:   "test-music",
			RelPath:     "frank/blonde/03_pink_white.flac",
			SizeBytes:   1000,
			MtimeNs:     100,
			Title:       "Pink + White",
			AlbumTitle:  "Blonde",
			DiscNumber:  1,
			TrackNumber: 3,
			DurationMs:  184000,
			Format:      "FLAC",
			Credits: credits.ParseFileTagCredits(map[string][]string{
				"ALBUMARTIST": {"Frank Ocean"},
				"ARTIST":      {"Frank Ocean feat. Beyoncé"},
			}),
		},
		{
			LibraryID:   "test-music",
			RelPath:     "frank/blonde/09_solo_reprise.flac",
			SizeBytes:   1000,
			MtimeNs:     100,
			Title:       "Solo (Reprise)",
			AlbumTitle:  "Blonde",
			DiscNumber:  1,
			TrackNumber: 9,
			DurationMs:  78000,
			Format:      "FLAC",
			Credits: credits.ParseFileTagCredits(map[string][]string{
				"ALBUMARTIST": {"Frank Ocean"},
				"ARTIST":      {"André 3000"},
			}),
		},
		{
			LibraryID:   "test-music",
			RelPath:     "ost/school-of-rock/01_sor.flac",
			SizeBytes:   1000,
			MtimeNs:     100,
			Title:       "School of Rock",
			AlbumTitle:  "School of Rock Soundtrack",
			DiscNumber:  1,
			TrackNumber: 1,
			DurationMs:  252000,
			Format:      "FLAC",
			Credits: credits.ParseFileTagCredits(map[string][]string{
				"COMPILATION": {"1"},
				"ALBUMARTIST": {"Various Artists"},
				"ARTIST":      {"School of Rock feat. Jack Black"},
			}),
		},
		{
			LibraryID:   "test-music",
			RelPath:     "ost/school-of-rock/02_acdc.flac",
			SizeBytes:   1000,
			MtimeNs:     100,
			Title:       "It's a Long Way to the Top",
			AlbumTitle:  "School of Rock Soundtrack",
			DiscNumber:  1,
			TrackNumber: 2,
			DurationMs:  301000,
			Format:      "FLAC",
			Credits: credits.ParseFileTagCredits(map[string][]string{
				"ALBUMARTIST": {"Various Artists"},
				"ARTIST":      {"AC/DC"},
			}),
		},
	}); err != nil {
		t.Fatalf("IngestFiles() error: %v", err)
	}

	// Verify GET /api/cue/v1/albums derived primary and guest artists.
	albums := fetchAlbumsWithCredits(t, ctx, env)
	albumByTitle := make(map[string]albumWithCreditsDTO, len(albums.Items))
	for _, alb := range albums.Items {
		albumByTitle[alb.Title] = alb
	}

	blonde := albumByTitle["Blonde"]
	if len(blonde.PrimaryArtists) != 1 || blonde.PrimaryArtists[0].Name != "Frank Ocean" {
		t.Errorf("Blonde PrimaryArtists = %+v, want [Frank Ocean]", blonde.PrimaryArtists)
	}
	if len(blonde.GuestArtists) != 1 || blonde.GuestArtists[0].Name != "André 3000" {
		t.Errorf("Blonde GuestArtists = %+v, want [André 3000]", blonde.GuestArtists)
	}

	sor := albumByTitle["School of Rock Soundtrack"]
	if len(sor.PrimaryArtists) != 0 {
		t.Errorf("Soundtrack PrimaryArtists = %+v, want empty", sor.PrimaryArtists)
	}
	gotSORGuests := make([]string, 0, len(sor.GuestArtists))
	for _, g := range sor.GuestArtists {
		gotSORGuests = append(gotSORGuests, g.Name)
	}
	wantSORGuests := []string{"School of Rock", "AC/DC"}
	if !reflect.DeepEqual(gotSORGuests, wantSORGuests) {
		t.Errorf("Soundtrack GuestArtists = %v, want %v", gotSORGuests, wantSORGuests)
	}

	// Verify "Various Artists" does not exist in GET /api/cue/v1/artists.
	artists := fetchArtists(t, ctx, env)
	artistIDByName := make(map[string]string, len(artists.Items))
	for _, a := range artists.Items {
		if strings.EqualFold(a.Name, "various artists") {
			t.Fatalf("forbidden artist %q found in artists list", a.Name)
		}
		artistIDByName[a.Name] = a.ID
	}

	// Frank Ocean: Blonde in albums, nothing in appears_on.
	frankDetail := fetchArtistDetail(t, ctx, env, artistIDByName["Frank Ocean"])
	if len(frankDetail.Albums) != 1 || frankDetail.Albums[0].Title != "Blonde" {
		t.Errorf("Frank Ocean Albums = %+v, want [Blonde]", frankDetail.Albums)
	}
	if len(frankDetail.AppearsOn) != 0 {
		t.Errorf("Frank Ocean AppearsOn = %+v, want empty", frankDetail.AppearsOn)
	}

	// André 3000: zero main albums, Blonde in appears_on with Frank Ocean still derived as Blonde's primary artist.
	andreDetail := fetchArtistDetail(t, ctx, env, artistIDByName["André 3000"])
	if len(andreDetail.Albums) != 0 {
		t.Errorf("André 3000 Albums = %+v, want empty", andreDetail.Albums)
	}
	if len(andreDetail.AppearsOn) != 1 || andreDetail.AppearsOn[0].Title != "Blonde" {
		t.Fatalf("André 3000 AppearsOn = %+v, want [Blonde]", andreDetail.AppearsOn)
	}
	if len(andreDetail.AppearsOn[0].PrimaryArtists) != 1 || andreDetail.AppearsOn[0].PrimaryArtists[0].Name != "Frank Ocean" {
		t.Errorf("André 3000 AppearsOn[Blonde].PrimaryArtists = %+v, want [Frank Ocean]", andreDetail.AppearsOn[0].PrimaryArtists)
	}

	// Beyoncé (featured) appears on Blonde without polluting main albums.
	beyDetail := fetchArtistDetail(t, ctx, env, artistIDByName["Beyoncé"])
	if len(beyDetail.Albums) != 0 || len(beyDetail.AppearsOn) != 1 || beyDetail.AppearsOn[0].Title != "Blonde" {
		t.Errorf("Beyoncé albums=%d appears_on=%+v", len(beyDetail.Albums), beyDetail.AppearsOn)
	}

	// Malay (producer only): zero albums, zero appears_on.
	malayDetail := fetchArtistDetail(t, ctx, env, artistIDByName["Malay"])
	if len(malayDetail.Albums) != 0 || len(malayDetail.AppearsOn) != 0 {
		t.Errorf("Malay albums=%d appears_on=%d, want 0 and 0", len(malayDetail.Albums), len(malayDetail.AppearsOn))
	}

	// Charles Thompson & Pixies relations (outgoing vs incoming).
	charlesDetail := fetchArtistDetail(t, ctx, env, charlesID)
	wantCharlesRels := []artistRelationDTO{
		{ArtistID: pixiesID, ArtistName: "Pixies", Kind: "group", Relation: "member", Direction: "outgoing"},
		{ArtistID: frankBlackID, ArtistName: "Frank Black", Kind: "persona", Relation: "persona", Direction: "outgoing"},
	}
	if !reflect.DeepEqual(charlesDetail.Relations, wantCharlesRels) {
		t.Errorf("Charles Thompson Relations = %+v, want %+v", charlesDetail.Relations, wantCharlesRels)
	}

	pixiesDetail := fetchArtistDetail(t, ctx, env, pixiesID)
	wantPixiesRels := []artistRelationDTO{
		{ArtistID: charlesID, ArtistName: "Charles Thompson", Kind: "person", Relation: "member", Direction: "incoming"},
	}
	if !reflect.DeepEqual(pixiesDetail.Relations, wantPixiesRels) {
		t.Errorf("Pixies Relations = %+v, want %+v", pixiesDetail.Relations, wantPixiesRels)
	}
}

func fetchAlbumsWithCredits(t *testing.T, ctx context.Context, env *testEnv) albumsWithCreditsResponse {
	t.Helper()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, env.ServerURL+"/api/cue/v1/albums", nil)
	if err != nil {
		t.Fatalf("create GET /api/cue/v1/albums: %v", err)
	}
	resp, err := env.Client.Do(req)
	if err != nil {
		t.Fatalf("GET /api/cue/v1/albums failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET /api/cue/v1/albums status = %d, want 200, body=%s", resp.StatusCode, string(body))
	}

	var out albumsWithCreditsResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode albums response: %v", err)
	}
	return out
}

func fetchArtists(t *testing.T, ctx context.Context, env *testEnv) artistsListResponse {
	t.Helper()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, env.ServerURL+"/api/cue/v1/artists", nil)
	if err != nil {
		t.Fatalf("create GET /api/cue/v1/artists: %v", err)
	}
	resp, err := env.Client.Do(req)
	if err != nil {
		t.Fatalf("GET /api/cue/v1/artists failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET /api/cue/v1/artists status = %d, want 200, body=%s", resp.StatusCode, string(body))
	}

	var out artistsListResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode artists response: %v", err)
	}
	return out
}

func fetchArtistDetail(t *testing.T, ctx context.Context, env *testEnv, artistID string) artistDetailResponse {
	t.Helper()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, env.ServerURL+"/api/cue/v1/artists/"+artistID, nil)
	if err != nil {
		t.Fatalf("create GET /api/cue/v1/artists/%s: %v", artistID, err)
	}
	resp, err := env.Client.Do(req)
	if err != nil {
		t.Fatalf("GET /api/cue/v1/artists/%s failed: %v", artistID, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET /api/cue/v1/artists/%s status = %d, want 200, body=%s", artistID, resp.StatusCode, string(body))
	}

	var out artistDetailResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode artist detail response: %v", err)
	}
	return out
}
