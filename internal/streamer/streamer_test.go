package streamer_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/santiagosayshey/cue/internal/streamer"
)

type mapResolver struct {
	sources map[string]streamer.StreamSource
}

func (m *mapResolver) ResolveTrack(_ context.Context, trackID string) (streamer.StreamSource, error) {
	src, ok := m.sources[trackID]
	if !ok {
		return streamer.StreamSource{}, streamer.ErrTrackNotFound
	}
	return src, nil
}

func TestResolveSafePathGuardsTraversalAndSymlinks(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	root := filepath.Join(base, "music")
	outside := filepath.Join(base, "music-secret")

	if err := os.MkdirAll(filepath.Join(root, "album"), 0o750); err != nil {
		t.Fatalf("mkdir root: %v", err)
	}
	if err := os.MkdirAll(outside, 0o750); err != nil {
		t.Fatalf("mkdir outside: %v", err)
	}

	validFile := filepath.Join(root, "album", "track.flac")
	secretFile := filepath.Join(outside, "secret.flac")
	if err := os.WriteFile(validFile, []byte("audio"), 0o600); err != nil {
		t.Fatalf("write valid file: %v", err)
	}
	if err := os.WriteFile(secretFile, []byte("secret"), 0o600); err != nil {
		t.Fatalf("write secret file: %v", err)
	}

	escapeLink := filepath.Join(root, "escape.flac")
	if err := os.Symlink(secretFile, escapeLink); err != nil {
		t.Fatalf("create escape symlink: %v", err)
	}

	got, err := streamer.ResolveSafePath(root, "album/track.flac")
	if err != nil {
		t.Fatalf("ResolveSafePath(valid) error: %v", err)
	}
	wantReal, _ := filepath.EvalSymlinks(validFile)
	if got != wantReal {
		t.Errorf("ResolveSafePath(valid) = %q, want %q", got, wantReal)
	}

	badPaths := []string{
		"",
		".",
		"..",
		"../music-secret/secret.flac",
		"album/../../music-secret/secret.flac",
		secretFile,
		"escape.flac",
	}
	for _, rel := range badPaths {
		if _, err := streamer.ResolveSafePath(root, rel); !errors.Is(err, streamer.ErrPathTraversal) {
			t.Errorf("ResolveSafePath(%q) error = %v, want ErrPathTraversal", rel, err)
		}
	}
}

func TestStreamerServesFullByteRangeAndNotFound(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	fixturePath := filepath.Join("..", "..", "tests", "fixtures", "silent.flac")
	fixtureBytes, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "silent.flac"), fixtureBytes, 0o600); err != nil {
		t.Fatalf("write temp fixture: %v", err)
	}

	resolver := &mapResolver{
		sources: map[string]streamer.StreamSource{
			"trk_01000000000000000000000001": {
				MediaFileID: "fil_01000000000000000000000001",
				RootPath:    root,
				RelPath:     "silent.flac",
				Format:      "FLAC",
			},
			"trk_01000000000000000000000002": {
				MediaFileID: "fil_01000000000000000000000002",
				RootPath:    root,
				RelPath:     "../../etc/passwd",
				Format:      "FLAC",
			},
		},
	}
	s := streamer.New(resolver, slog.New(slog.DiscardHandler))

	// 1. Full 200 OK stream.
	ctx := context.Background()
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/cue/v1/stream/trk_01000000000000000000000001", nil)
	s.ServeTrack(rec, req, "trk_01000000000000000000000001")

	res := rec.Result()
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()

	if res.StatusCode != http.StatusOK {
		t.Fatalf("full status = %d, want 200", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); ct != "audio/flac" {
		t.Errorf("Content-Type = %q, want audio/flac", ct)
	}
	if ar := res.Header.Get("Accept-Ranges"); ar != "bytes" {
		t.Errorf("Accept-Ranges = %q, want bytes", ar)
	}
	if !bytes.Equal(body, fixtureBytes) {
		t.Errorf("full body mismatch: got %d bytes, want %d", len(body), len(fixtureBytes))
	}

	// 2. Partial 206 byte range.
	recRange := httptest.NewRecorder()
	reqRange := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/cue/v1/stream/trk_01000000000000000000000001", nil)
	reqRange.Header.Set("Range", "bytes=0-511")
	s.ServeTrack(recRange, reqRange, "trk_01000000000000000000000001")

	resRange := recRange.Result()
	rangeBody, _ := io.ReadAll(resRange.Body)
	_ = resRange.Body.Close()

	if resRange.StatusCode != http.StatusPartialContent {
		t.Fatalf("range status = %d, want 206", resRange.StatusCode)
	}
	if len(rangeBody) != 512 || !bytes.Equal(rangeBody, fixtureBytes[:512]) {
		t.Errorf("range body mismatch: len=%d", len(rangeBody))
	}

	// 3. Unknown track -> 404.
	rec404 := httptest.NewRecorder()
	req404 := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/cue/v1/stream/trk_missing", nil)
	s.ServeTrack(rec404, req404, "trk_missing")
	if rec404.Code != http.StatusNotFound {
		t.Errorf("unknown track status = %d, want 404", rec404.Code)
	}

	// 4. Traversal path -> rejected (404/403).
	recTrav := httptest.NewRecorder()
	reqTrav := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/cue/v1/stream/trk_01000000000000000000000002", nil)
	s.ServeTrack(recTrav, reqTrav, "trk_01000000000000000000000002")
	if recTrav.Code != http.StatusNotFound && recTrav.Code != http.StatusForbidden {
		t.Errorf("traversal status = %d, want 403 or 404", recTrav.Code)
	}
}
