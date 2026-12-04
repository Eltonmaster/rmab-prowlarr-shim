// Package server wires the routes, the API-key check and request logging.
//
// Owner: skeleton (shared). Work items must not change the route table
// without updating DESIGN.md.
package server

import (
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/model"
)

// APIHandlers is implemented by internal/api.Handler.
type APIHandlers interface {
	Health(w http.ResponseWriter, r *http.Request)
	SystemStatus(w http.ResponseWriter, r *http.Request)
	Indexers(w http.ResponseWriter, r *http.Request)
	Search(w http.ResponseWriter, r *http.Request)
	RSS(w http.ResponseWriter, r *http.Request)
}

// Deps are the server's collaborators.
type Deps struct {
	// APIKey is SHIM_API_KEY.
	APIKey   string
	API      APIHandlers
	Download http.Handler
	Logger   *slog.Logger
}

// New returns the root handler.
//
// Routes (all GET):
//
//	/ping               unauthenticated liveness check for Docker ("ok")
//	/api/v1/health      Prowlarr health
//	/api/v1/system/status Prowlarr system status (Narratarr's connection test)
//	/api/v1/indexer     Prowlarr indexer list
//	/api/v1/search      Prowlarr search
//	/{id}/api           Prowlarr per-indexer Newznab/Torznab feed (RSS)
//	/{id}/download      Prowlarr proxy download
//
// Everything else is 404.
func New(d Deps) http.Handler {
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.Handler { return requireKey(d.APIKey, h) }

	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok"))
	})
	mux.Handle("GET /api/v1/health", auth(d.API.Health))
	mux.Handle("GET /api/v1/system/status", auth(d.API.SystemStatus))
	mux.Handle("GET /api/v1/indexer", auth(d.API.Indexers))
	mux.Handle("GET /api/v1/search", auth(d.API.Search))
	mux.Handle("GET /{id}/api", auth(virtualIndexerOnly(d.API.RSS)))
	mux.Handle("GET /{id}/download", auth(virtualIndexerOnly(d.Download.ServeHTTP)))

	return logRequests(d.Logger, mux)
}

// PresentedKey returns the API key of a request: the X-Api-Key header, else
// the apikey query parameter (ReadMeABook sends both on downloads).
func PresentedKey(r *http.Request) string {
	if key := r.Header.Get("X-Api-Key"); key != "" {
		return key
	}
	return r.URL.Query().Get("apikey")
}

func requireKey(apiKey string, next http.HandlerFunc) http.Handler {
	want := []byte(apiKey)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(PresentedKey(r))
		if len(want) == 0 || subtle.ConstantTimeCompare(got, want) != 1 {
			writeJSONError(w, http.StatusUnauthorized, "invalid or missing API key")
			return
		}
		next(w, r)
	})
}

func virtualIndexerOnly(next http.HandlerFunc) http.HandlerFunc {
	want := strconv.Itoa(model.IndexerID)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != want {
			writeJSONError(w, http.StatusNotFound, "unknown indexer")
			return
		}
		next(w, r)
	}
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`{"message":` + strconv.Quote(message) + `}`))
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// logRequests logs method, path (never the query: it can hold API keys),
// status and duration at debug level, and 5xx answers at warn level.
func logRequests(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		level := slog.LevelDebug
		if rec.status >= 500 {
			level = slog.LevelWarn
		}
		logger.Log(r.Context(), level, "request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration", time.Since(start).Round(time.Millisecond),
		)
	})
}
