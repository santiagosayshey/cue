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

// HealthResponse is the JSON response for GET /api/cue/health.
type HealthResponse struct {
	Body struct {
		Status string `json:"status" doc:"Overall health status of the server." example:"ok"`
	}
}

// Server wires chi and Huma for the native /api/cue OpenAPI 3.1 contract.
type Server struct {
	router chi.Router
	huma   huma.API
	logger *slog.Logger
	db     HealthChecker
	jobs   HealthChecker
}

// New constructs the HTTP router and registers all /api/cue routes.
func New(logger *slog.Logger, db HealthChecker, jobs HealthChecker) *Server {
	router := chi.NewRouter()
	cfg := huma.DefaultConfig("cue API", "0.1.0")
	cfg.DocsPath = ""
	cfg.OpenAPIPath = ""
	cfg.SchemasPath = "/api/cue/schemas"

	humaAPI := humachi.New(router, cfg)

	s := &Server{
		router: router,
		huma:   humaAPI,
		logger: logger,
		db:     db,
		jobs:   jobs,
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
