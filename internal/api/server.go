package api

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
)

// HealthChecker verifies that a backend dependency is reachable.
type HealthChecker interface {
	Ping(ctx context.Context) error
}

// ScanEnqueuer schedules background library scan jobs.
type ScanEnqueuer interface {
	EnqueueScan(ctx context.Context) (int64, error)
}

// TrackStreamer serves direct-play audio streams for a track ID.
type TrackStreamer interface {
	ServeTrack(w http.ResponseWriter, r *http.Request, trackID string)
}

// Deps bundles all dependencies injected into Server.
type Deps struct {
	Logger      *slog.Logger
	DB          HealthChecker
	Jobs        HealthChecker
	Albums      AlbumStore
	Scans       ScanEnqueuer
	Streamer    TrackStreamer
	DocsEnabled bool
}

// HealthResponse is the JSON response for GET /api/cue/health.
type HealthResponse struct {
	Body struct {
		Status string `json:"status" doc:"Overall health status of the server." example:"ok"`
	}
}

// TriggerScanResponse is the JSON response for POST /api/cue/v1/scans.
type TriggerScanResponse struct {
	Body struct {
		JobID int64 `json:"job_id" doc:"Enqueued River scan job identifier." example:"1"`
	}
}

// ListAlbumsResponse is the JSON response for GET /api/cue/v1/albums.
type ListAlbumsResponse struct {
	Body struct {
		Items []AlbumItem `json:"items" doc:"Albums ordered by title and ID."`
	}
}

// Server wires chi and Huma for the native /api/cue OpenAPI 3.1 contract.
type Server struct {
	router   chi.Router
	huma     huma.API
	logger   *slog.Logger
	db       HealthChecker
	jobs     HealthChecker
	albums   AlbumStore
	scans    ScanEnqueuer
	streamer TrackStreamer
}

// New constructs the HTTP router and registers all /api/cue routes.
func New(deps Deps) *Server {
	logger := deps.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	router := chi.NewRouter()
	cfg := huma.DefaultConfig("cue API", "0.1.0")
	cfg.OpenAPIPath = "/api/cue/openapi"
	cfg.DocsPath = ""
	if deps.DocsEnabled {
		cfg.DocsPath = "/api/cue/docs"
	}
	cfg.SchemasPath = "/api/cue/schemas"

	humaAPI := humachi.New(router, cfg)

	s := &Server{
		router:   router,
		huma:     humaAPI,
		logger:   logger,
		db:       deps.DB,
		jobs:     deps.Jobs,
		albums:   deps.Albums,
		scans:    deps.Scans,
		streamer: deps.Streamer,
	}
	s.registerRoutes()
	return s
}

func (s *Server) registerRoutes() {
	huma.Register(s.huma, huma.Operation{
		OperationID: "get-health",
		Method:      http.MethodGet,
		Path:        "/api/cue/health",
		Summary:     "Health check",
		Description: "Verifies server, cue.db, and jobs.db health.",
		Tags:        []string{"system"},
	}, s.handleHealth)

	huma.Register(s.huma, huma.Operation{
		OperationID:   "trigger-scan",
		Method:        http.MethodPost,
		Path:          "/api/cue/v1/scans",
		DefaultStatus: http.StatusAccepted,
		Summary:       "Trigger library scan",
		Description:   "Enqueues a background River job to scan all configured libraries.",
		Tags:          []string{"scans"},
	}, s.handleTriggerScan)

	huma.Register(s.huma, huma.Operation{
		OperationID: "list-albums",
		Method:      http.MethodGet,
		Path:        "/api/cue/v1/albums",
		Summary:     "List albums",
		Description: "Returns canonical albums and their ordered tracks.",
		Tags:        []string{"library"},
	}, s.handleListAlbums)

	s.registerStreamRoute()
}

func (s *Server) registerStreamRoute() {
	s.router.Get("/api/cue/v1/stream/{id}", s.handleStream)

	s.huma.OpenAPI().AddOperation(&huma.Operation{
		OperationID: "stream-track",
		Method:      http.MethodGet,
		Path:        "/api/cue/v1/stream/{id}",
		Summary:     "Stream track audio",
		Description: "Direct-plays a track's active read-only media file with HTTP byte-range support.",
		Tags:        []string{"streaming"},
		Parameters: []*huma.Param{
			{
				Name:        "id",
				In:          "path",
				Required:    true,
				Description: "Prefixed track ULID (trk_...).",
				Schema: &huma.Schema{
					Type:     huma.TypeString,
					Examples: []any{"trk_01J00000000000000000000000"},
				},
			},
			{
				Name:        "Range",
				In:          "header",
				Required:    false,
				Description: "Optional HTTP byte range header (for example bytes=0-511).",
				Schema: &huma.Schema{
					Type:     huma.TypeString,
					Examples: []any{"bytes=0-511"},
				},
			},
		},
		Responses: map[string]*huma.Response{
			"200": {
				Description: "Full audio stream.",
				Content: map[string]*huma.MediaType{
					"audio/*": {
						Schema: &huma.Schema{
							Type:   huma.TypeString,
							Format: "binary",
						},
					},
				},
			},
			"206": {
				Description: "Partial audio byte range.",
				Content: map[string]*huma.MediaType{
					"audio/*": {
						Schema: &huma.Schema{
							Type:   huma.TypeString,
							Format: "binary",
						},
					},
				},
			},
			"404": {
				Description: "Track or active media file not found.",
			},
			"416": {
				Description: "Requested byte range not satisfiable.",
			},
		},
	})
}

func (s *Server) handleHealth(ctx context.Context, _ *struct{}) (*HealthResponse, error) {
	if s.db != nil {
		if err := s.db.Ping(ctx); err != nil {
			s.logger.ErrorContext(ctx, "database health check failed", slog.String("error", err.Error()))
			return nil, huma.Error503ServiceUnavailable("database unavailable")
		}
	}
	if s.jobs != nil {
		if err := s.jobs.Ping(ctx); err != nil {
			s.logger.ErrorContext(ctx, "jobs health check failed", slog.String("error", err.Error()))
			return nil, huma.Error503ServiceUnavailable("jobs queue unavailable")
		}
	}

	resp := &HealthResponse{}
	resp.Body.Status = "ok"
	return resp, nil
}

func (s *Server) handleTriggerScan(ctx context.Context, _ *struct{}) (*TriggerScanResponse, error) {
	if s.scans == nil {
		return nil, huma.Error503ServiceUnavailable("scan queue unavailable")
	}

	jobID, err := s.scans.EnqueueScan(ctx)
	if err != nil {
		s.logger.ErrorContext(ctx, "enqueue scan failed", slog.String("error", err.Error()))
		return nil, huma.Error500InternalServerError("failed to enqueue scan")
	}

	resp := &TriggerScanResponse{}
	resp.Body.JobID = jobID
	return resp, nil
}

func (s *Server) handleListAlbums(ctx context.Context, _ *struct{}) (*ListAlbumsResponse, error) {
	if s.albums == nil {
		return nil, huma.Error503ServiceUnavailable("album store unavailable")
	}

	items, err := s.albums.ListAlbums(ctx)
	if err != nil {
		s.logger.ErrorContext(ctx, "list albums failed", slog.String("error", err.Error()))
		return nil, huma.Error500InternalServerError("failed to list albums")
	}
	if items == nil {
		items = []AlbumItem{}
	}

	resp := &ListAlbumsResponse{}
	resp.Body.Items = items
	return resp, nil
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	if s.streamer == nil {
		http.Error(w, "streamer unavailable", http.StatusServiceUnavailable)
		return
	}
	trackID := chi.URLParam(r, "id")
	s.streamer.ServeTrack(w, r, trackID)
}

// Router returns the configured chi router.
func (s *Server) Router() chi.Router {
	return s.router
}

// OpenAPIYAML renders the live OpenAPI 3.1 contract as YAML.
func (s *Server) OpenAPIYAML() ([]byte, error) {
	raw, err := s.huma.OpenAPI().YAML()
	if err != nil {
		return nil, fmt.Errorf("marshal openapi yaml: %w", err)
	}
	return raw, nil
}
