// Package download serves GET /1/download: it decodes the signed link token,
// fetches the NZB from Hydra with Hydra's key, and streams it to ReadMeABook.
//
// Owner: work item 3 (docs/workitems/3-download-proxy.md).
// Contract: DESIGN.md, section "Download links".
package download

import (
	"log/slog"
	"net/http"
	"net/url"
	"time"
)

// LinkDecoder verifies a token and returns the Hydra URL to fetch (implemented by internal/linkcodec).
type LinkDecoder interface {
	Decode(token string) (*url.URL, error)
}

// Options configures a Handler.
type Options struct {
	Links LinkDecoder
	// HydraAPIKey is added as the apikey query parameter on the request to Hydra only.
	HydraAPIKey string
	// HTTPClient is the shared client. Copy it if you need your own CheckRedirect.
	HTTPClient *http.Client
	// Timeout bounds the whole fetch, body included.
	Timeout time.Duration
	Logger  *slog.Logger
}

// Handler implements http.Handler. Authentication and the /{id} check happen
// in internal/server before ServeHTTP is called.
type Handler struct {
	opts Options
}

// New returns a Handler.
func New(opts Options) *Handler {
	return &Handler{opts: opts}
}

// ServeHTTP serves GET /1/download?link=<token>&file=<name>.nzb.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	http.Error(w, "not implemented", http.StatusNotImplemented)
}
