// Package hydra talks to NZBHydra2's Newznab API (/api).
//
// Owner: work item 1 (docs/workitems/1-hydra-client.md).
// Contract: DESIGN.md, sections "Shared contract" and "NZBHydra2 side".
package hydra

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/model"
)

// SearchRequest is one search against Hydra.
type SearchRequest struct {
	// Query is the search text. Empty means "latest releases" (used for RSS).
	Query string
	// Categories are Newznab category IDs (sent as cat=3030,7020). Empty means no filter.
	Categories []int
	// Limit is the maximum number of results (0 = Hydra's default).
	Limit int
	// Offset skips results (0 = none).
	Offset int
}

// Searcher is what internal/api needs from Hydra. Tests use fakes of it.
type Searcher interface {
	// Search runs one Newznab search and returns the parsed releases.
	// The context carries the search timeout.
	Search(ctx context.Context, req SearchRequest) ([]model.Release, error)
	// Ping checks that Hydra is reachable and accepts the API key (t=caps).
	Ping(ctx context.Context) error
}

// Error is a failure reported by Hydra: an HTTP error status, or a Newznab
// <error code=".." description=".."/> document (often sent with HTTP 200).
type Error struct {
	// StatusCode is the HTTP status Hydra answered with.
	StatusCode int
	// Code is the Newznab error code ("100" = wrong API key, ...), or "".
	Code string
	// Message is a human-readable description, safe to log (no API key).
	Message string
	// RetryAfter is Hydra's Retry-After header, or "".
	RetryAfter string
}

func (e *Error) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("nzbhydra2 error %s (HTTP %d): %s", e.Code, e.StatusCode, e.Message)
	}
	return fmt.Sprintf("nzbhydra2 HTTP %d: %s", e.StatusCode, e.Message)
}

// IsAuth reports whether Hydra rejected the API key (Newznab codes 100-102, or HTTP 401/403).
func (e *Error) IsAuth() bool {
	switch e.Code {
	case "100", "101", "102":
		return true
	}
	return e.StatusCode == http.StatusUnauthorized || e.StatusCode == http.StatusForbidden
}

// ErrNotImplemented is returned by the skeleton until work item 1 lands.
var ErrNotImplemented = errors.New("hydra: not implemented")

// Options configures a Client.
type Options struct {
	// BaseURL is HYDRA_URL (no trailing slash; may include a base path).
	BaseURL *url.URL
	// APIKey is HYDRA_API_KEY. Sent only to BaseURL, as the apikey query parameter.
	APIKey string
	// Indexers optionally restricts searches (Hydra's indexers= parameter).
	Indexers []string
	// HTTPClient is the shared client (connection reuse). Never nil.
	HTTPClient *http.Client
}

// Client is the real Searcher.
type Client struct {
	opts Options
}

var _ Searcher = (*Client)(nil)

// New returns a Client.
func New(opts Options) *Client {
	return &Client{opts: opts}
}

// Search implements Searcher.
func (c *Client) Search(ctx context.Context, req SearchRequest) ([]model.Release, error) {
	return nil, ErrNotImplemented
}

// Ping implements Searcher.
func (c *Client) Ping(ctx context.Context) error {
	return ErrNotImplemented
}
