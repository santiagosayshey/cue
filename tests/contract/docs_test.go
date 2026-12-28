package contract_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAPIDocsEnabledByDefault(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	ctx := context.Background()

	// 1. GET /api/cue/docs returns 200 text/html.
	docsReq, err := http.NewRequestWithContext(ctx, http.MethodGet, env.ServerURL+"/api/cue/docs", nil)
	if err != nil {
		t.Fatalf("create GET /api/cue/docs request: %v", err)
	}
	docsResp, err := env.Client.Do(docsReq)
	if err != nil {
		t.Fatalf("GET /api/cue/docs failed: %v", err)
	}
	defer func() {
		if closeErr := docsResp.Body.Close(); closeErr != nil {
			t.Errorf("close docs response body: %v", closeErr)
		}
	}()

	if docsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/cue/docs status = %d, want %d", docsResp.StatusCode, http.StatusOK)
	}
	if ct := docsResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("GET /api/cue/docs Content-Type = %q, want text/html prefix", ct)
	}
	docsBody, err := io.ReadAll(docsResp.Body)
	if err != nil {
		t.Fatalf("read docs body: %v", err)
	}
	if !strings.Contains(string(docsBody), "/api/cue/openapi") {
		t.Errorf("docs HTML does not reference /api/cue/openapi")
	}

	// 2. GET /api/cue/openapi.json returns 200 valid OpenAPI 3.1 JSON.
	specReq, err := http.NewRequestWithContext(ctx, http.MethodGet, env.ServerURL+"/api/cue/openapi.json", nil)
	if err != nil {
		t.Fatalf("create GET /api/cue/openapi.json request: %v", err)
	}
	specResp, err := env.Client.Do(specReq)
	if err != nil {
		t.Fatalf("GET /api/cue/openapi.json failed: %v", err)
	}
	defer func() {
		if closeErr := specResp.Body.Close(); closeErr != nil {
			t.Errorf("close openapi.json response body: %v", closeErr)
		}
	}()

	if specResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/cue/openapi.json status = %d, want %d", specResp.StatusCode, http.StatusOK)
	}
	if ct := specResp.Header.Get("Content-Type"); !strings.Contains(ct, "json") {
		t.Errorf("GET /api/cue/openapi.json Content-Type = %q, want json", ct)
	}

	var spec struct {
		OpenAPI string `json:"openapi"`
		Info    struct {
			Title string `json:"title"`
		} `json:"info"`
	}
	if err := json.NewDecoder(specResp.Body).Decode(&spec); err != nil {
		t.Fatalf("decode openapi.json: %v", err)
	}
	if spec.OpenAPI != "3.1.0" {
		t.Errorf("openapi version = %q, want %q", spec.OpenAPI, "3.1.0")
	}
	if spec.Info.Title != "cue API" {
		t.Errorf("openapi title = %q, want %q", spec.Info.Title, "cue API")
	}

	// 3. GET /api/cue/openapi.yaml returns 200 YAML.
	yamlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, env.ServerURL+"/api/cue/openapi.yaml", nil)
	if err != nil {
		t.Fatalf("create GET /api/cue/openapi.yaml request: %v", err)
	}
	yamlResp, err := env.Client.Do(yamlReq)
	if err != nil {
		t.Fatalf("GET /api/cue/openapi.yaml failed: %v", err)
	}
	defer func() {
		if closeErr := yamlResp.Body.Close(); closeErr != nil {
			t.Errorf("close openapi.yaml response body: %v", closeErr)
		}
	}()

	if yamlResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/cue/openapi.yaml status = %d, want %d", yamlResp.StatusCode, http.StatusOK)
	}
	if ct := yamlResp.Header.Get("Content-Type"); !strings.Contains(ct, "yaml") {
		t.Errorf("GET /api/cue/openapi.yaml Content-Type = %q, want yaml", ct)
	}
}

func TestAPIDocsDisabledReturns404(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t, withDocs(false))
	ctx := context.Background()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, env.ServerURL+"/api/cue/docs", nil)
	if err != nil {
		t.Fatalf("create GET /api/cue/docs request: %v", err)
	}
	resp, err := env.Client.Do(req)
	if err != nil {
		t.Fatalf("GET /api/cue/docs failed: %v", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			t.Errorf("close docs response body: %v", closeErr)
		}
	}()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /api/cue/docs with docs disabled status = %d, want %d", resp.StatusCode, http.StatusNotFound)
	}
}
