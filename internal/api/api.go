// Package api serves the Prowlarr-compatible endpoints ReadMeABook calls:
// health, indexer list, search (JSON) and the per-indexer RSS feed (XML).
//
// Owner: work item 2 (docs/workitems/2-api-handlers.md).
// Contract: DESIGN.md, section "ReadMeABook side".
package api

import (
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/hydra"
)

// LinkEncoder turns a Hydra NZB link into a signed token (implemented by internal/linkcodec).
type LinkEncoder interface {
	Encode(hydraLink string) (string, error)
}

// Options configures a Handler.
type Options struct {
	Hydra hydra.Searcher
	Links LinkEncoder
	// IndexerName is the virtual indexer's name (SHIM_INDEXER_NAME).
	IndexerName string
	// PublicURL fixes the download-link base; nil = derive from the request.
	PublicURL *url.URL
	// SearchTimeout bounds each call to Hydra.
	SearchTimeout time.Duration
	Logger        *slog.Logger
}

// Handler implements the endpoints. Authentication and the /{id} check
// happen in internal/server before these are called.
type Handler struct {
	opts Options
}

// New returns a Handler.
func New(opts Options) *Handler {
	return &Handler{opts: opts}
}

// Health serves GET /api/v1/health. It must stay instant: no call to Hydra.
func (h *Handler) Health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write([]byte("[]"))
}

// Indexers serves GET /api/v1/indexer.
func (h *Handler) Indexers(w http.ResponseWriter, r *http.Request) {
	http.Error(w, "not implemented", http.StatusNotImplemented)
}

// Search serves GET /api/v1/search.
func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	http.Error(w, "not implemented", http.StatusNotImplemented)
}

// RSS serves GET /1/api (the id is already checked).
func (h *Handler) RSS(w http.ResponseWriter, r *http.Request) {
	http.Error(w, "not implemented", http.StatusNotImplemented)
}
