package contract_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

type albumsResponse struct {
	Items []struct {
		ID          string   `json:"id"`
		Title       string   `json:"title"`
		ReleaseYear *int     `json:"release_year"`
		Genres      []string `json:"genres"`
		Tracks      []struct {
			ID          string   `json:"id"`
			Title       string   `json:"title"`
			DiscNumber  int64    `json:"disc_number"`
			TrackNumber int64    `json:"track_number"`
			DurationMs  int64    `json:"duration_ms"`
			Genres      []string `json:"genres"`
		} `json:"tracks"`
	} `json:"items"`
}

func TestVerticalSliceScanBrowseStreamAndIdempotency(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	flacBytes := env.copyFixture(t, "silent.flac", "test-album/silent.flac")
	mp3Bytes := env.copyFixture(t, "silent.mp3", "singles/silent.mp3")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 1. Trigger scan via POST /api/cue/v1/scans -> 202 Accepted + await River completion.
	jobID1 := triggerScan(t, ctx, env)
	if err := env.Queue.WaitForJob(ctx, jobID1); err != nil {
		t.Fatalf("WaitForJob(%d) error: %v", jobID1, err)
	}

	// 2. Browse albums via GET /api/cue/v1/albums.
	albums1 := fetchAlbums(t, ctx, env)
	if len(albums1.Items) != 2 {
		t.Fatalf("len(albums) = %d, want 2: %+v", len(albums1.Items), albums1.Items)
	}

	var flacTrackID, mp3TrackID string
	for _, alb := range albums1.Items {
		if !strings.HasPrefix(alb.ID, "alb_") {
			t.Errorf("album ID = %q, want alb_ prefix", alb.ID)
		}
		for _, trk := range alb.Tracks {
			if !strings.HasPrefix(trk.ID, "trk_") {
				t.Errorf("track ID = %q, want trk_ prefix", trk.ID)
			}
			if trk.DurationMs <= 0 {
				t.Errorf("track %q duration_ms = %d, want > 0", trk.Title, trk.DurationMs)
			}
			switch trk.Title {
			case "Silent Track":
				if alb.Title != "Test Album" {
					t.Errorf("Silent Track album = %q, want Test Album", alb.Title)
				}
				wantGenres := []string{"Ambient", "Drone"}
				if !reflect.DeepEqual(alb.Genres, wantGenres) {
					t.Errorf("Silent Track album genres = %v, want %v", alb.Genres, wantGenres)
				}
				if !reflect.DeepEqual(trk.Genres, wantGenres) {
					t.Errorf("Silent Track genres = %v, want %v", trk.Genres, wantGenres)
				}
				flacTrackID = trk.ID
			case "Silent MP3":
				if alb.Title != "Test Album" {
					t.Errorf("Silent MP3 album = %q, want Test Album", alb.Title)
				}
				if alb.Genres == nil {
					t.Errorf("Silent MP3 album genres = nil, want non-nil slice")
				}
				if trk.Genres == nil {
					t.Errorf("Silent MP3 track genres = nil, want non-nil slice")
				}
				mp3TrackID = trk.ID
			}
		}
	}

	if flacTrackID == "" {
		t.Fatalf("did not find Silent Track in albums response: %+v", albums1)
	}
	if mp3TrackID == "" {
		t.Fatalf("did not find Silent MP3 in albums response: %+v", albums1)
	}

	// 3. Stream full FLAC via GET /api/cue/v1/stream/{id} -> 200 OK exact fixture bytes.
	fullResp := doStreamRequest(t, ctx, env, flacTrackID, "")
	defer func() { _ = fullResp.Body.Close() }()

	if fullResp.StatusCode != http.StatusOK {
		t.Fatalf("full FLAC stream status = %d, want 200", fullResp.StatusCode)
	}
	if ct := fullResp.Header.Get("Content-Type"); ct != "audio/flac" {
		t.Errorf("FLAC Content-Type = %q, want audio/flac", ct)
	}
	if ar := fullResp.Header.Get("Accept-Ranges"); ar != "bytes" {
		t.Errorf("Accept-Ranges = %q, want bytes", ar)
	}
	gotFlac, err := io.ReadAll(fullResp.Body)
	if err != nil {
		t.Fatalf("read full FLAC stream: %v", err)
	}
	if !bytes.Equal(gotFlac, flacBytes) {
		t.Errorf("full FLAC bytes mismatch: got %d bytes, want %d", len(gotFlac), len(flacBytes))
	}

	// 4. Stream partial byte range -> 206 Partial Content + exact 512 bytes + Content-Range.
	rangeResp := doStreamRequest(t, ctx, env, flacTrackID, "bytes=0-511")
	defer func() { _ = rangeResp.Body.Close() }()

	if rangeResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("range stream status = %d, want 206", rangeResp.StatusCode)
	}
	wantRange := fmt.Sprintf("bytes 0-511/%d", len(flacBytes))
	if gotRange := rangeResp.Header.Get("Content-Range"); gotRange != wantRange {
		t.Errorf("Content-Range = %q, want %q", gotRange, wantRange)
	}
	gotSlice, err := io.ReadAll(rangeResp.Body)
	if err != nil {
		t.Fatalf("read range stream: %v", err)
	}
	if len(gotSlice) != 512 || !bytes.Equal(gotSlice, flacBytes[:512]) {
		t.Errorf("range stream bytes mismatch: got %d bytes", len(gotSlice))
	}

	// 5. Verify MP3 stream returns exact fixture bytes and audio/mpeg Content-Type.
	mp3Resp := doStreamRequest(t, ctx, env, mp3TrackID, "")
	defer func() { _ = mp3Resp.Body.Close() }()

	if mp3Resp.StatusCode != http.StatusOK {
		t.Fatalf("MP3 stream status = %d, want 200", mp3Resp.StatusCode)
	}
	if ct := mp3Resp.Header.Get("Content-Type"); ct != "audio/mpeg" {
		t.Errorf("MP3 Content-Type = %q, want audio/mpeg", ct)
	}
	gotMP3, err := io.ReadAll(mp3Resp.Body)
	if err != nil {
		t.Fatalf("read MP3 stream: %v", err)
	}
	if !bytes.Equal(gotMP3, mp3Bytes) {
		t.Errorf("MP3 bytes mismatch: got %d bytes, want %d", len(gotMP3), len(mp3Bytes))
	}

	// 6. Unknown track returns 404 Not Found.
	missingResp := doStreamRequest(t, ctx, env, "trk_01000000000000000000000000", "")
	defer func() { _ = missingResp.Body.Close() }()
	if missingResp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown track status = %d, want 404", missingResp.StatusCode)
	}

	// 7. Re-triggering scan produces zero duplicate albums or tracks.
	jobID2 := triggerScan(t, ctx, env)
	if err := env.Queue.WaitForJob(ctx, jobID2); err != nil {
		t.Fatalf("WaitForJob(%d) second scan error: %v", jobID2, err)
	}

	albums2 := fetchAlbums(t, ctx, env)
	if len(albums2.Items) != len(albums1.Items) {
		t.Fatalf("rescan album count = %d, want %d", len(albums2.Items), len(albums1.Items))
	}
	for i := range albums1.Items {
		if albums2.Items[i].ID != albums1.Items[i].ID {
			t.Errorf("rescan album[%d].ID = %q, want %q", i, albums2.Items[i].ID, albums1.Items[i].ID)
		}
		if len(albums2.Items[i].Tracks) != len(albums1.Items[i].Tracks) {
			t.Errorf("rescan album[%d] tracks = %d, want %d", i, len(albums2.Items[i].Tracks), len(albums1.Items[i].Tracks))
		}
	}
}

func triggerScan(t *testing.T, ctx context.Context, env *testEnv) int64 {
	t.Helper()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, env.ServerURL+"/api/cue/v1/scans", nil)
	if err != nil {
		t.Fatalf("create POST /api/cue/v1/scans: %v", err)
	}
	resp, err := env.Client.Do(req)
	if err != nil {
		t.Fatalf("POST /api/cue/v1/scans failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusAccepted {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST /api/cue/v1/scans status = %d, want 202, body=%s", resp.StatusCode, string(body))
	}

	var payload struct {
		JobID int64 `json:"job_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode scan response: %v", err)
	}
	if payload.JobID <= 0 {
		t.Fatalf("job_id = %d, want > 0", payload.JobID)
	}
	return payload.JobID
}

func fetchAlbums(t *testing.T, ctx context.Context, env *testEnv) albumsResponse {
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

	var out albumsResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode albums response: %v", err)
	}
	return out
}

func doStreamRequest(t *testing.T, ctx context.Context, env *testEnv, trackID string, rangeHeader string) *http.Response {
	t.Helper()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, env.ServerURL+"/api/cue/v1/stream/"+trackID, nil)
	if err != nil {
		t.Fatalf("create stream request: %v", err)
	}
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	resp, err := env.Client.Do(req)
	if err != nil {
		t.Fatalf("GET stream %q failed: %v", trackID, err)
	}
	return resp
}
