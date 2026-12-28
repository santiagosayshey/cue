package contract_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestHealthEndpoint(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, env.ServerURL+"/api/cue/health", nil)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}

	resp, err := env.Client.Do(req)
	if err != nil {
		t.Fatalf("GET /api/cue/health failed: %v", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			t.Errorf("close response body: %v", closeErr)
		}
	}()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var payload struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode JSON body: %v", err)
	}
	if payload.Status != "ok" {
		t.Errorf("status field = %q, want %q", payload.Status, "ok")
	}
}

func TestOpenAPISpecMatchesCommitted(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)

	liveSpec, err := env.API.OpenAPIYAML()
	if err != nil {
		t.Fatalf("OpenAPIYAML() error: %v", err)
	}

	committedPath := filepath.Join("..", "..", "openapi.yaml")
	committedSpec, err := os.ReadFile(committedPath)
	if err != nil {
		t.Fatalf("read committed %q: %v", committedPath, err)
	}

	if !bytes.Equal(bytes.TrimSpace(liveSpec), bytes.TrimSpace(committedSpec)) {
		t.Errorf("live OpenAPI spec differs from committed openapi.yaml; run `just openapi`")
	}
}
