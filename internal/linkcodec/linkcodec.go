// Package linkcodec turns Hydra NZB links into signed, key-free tokens and back.
//
// Owner: work item 3 (docs/workitems/3-download-proxy.md).
// Contract: DESIGN.md, section "Download links".
package linkcodec

import (
	"errors"
	"net/url"
)

// ErrInvalidToken is returned by Decode for a malformed or forged token.
var ErrInvalidToken = errors.New("linkcodec: invalid token")

// ErrNotImplemented is returned by the skeleton until work item 3 lands.
var ErrNotImplemented = errors.New("linkcodec: not implemented")

// Codec encodes and decodes link tokens. Safe for concurrent use.
type Codec struct {
	key   []byte
	hydra *url.URL
}

// DeriveKey derives the HMAC key from SHIM_API_KEY, so no extra secret has to
// be configured. (Rotating SHIM_API_KEY invalidates links ReadMeABook stored.)
func DeriveKey(apiKey string) []byte {
	// Work item 3: HMAC-SHA256(key=apiKey, msg="rmab-prowlarr-shim/link/v1").
	return []byte(apiKey)
}

// New returns a Codec signing with key; decoded links point at hydraBase's origin.
func New(key []byte, hydraBase *url.URL) *Codec {
	return &Codec{key: key, hydra: hydraBase}
}

// Encode turns a link Hydra returned into a URL-safe token.
// The token holds the link's path and query with every apikey parameter
// removed, plus an HMAC over them. The link's own scheme and host are dropped.
func (c *Codec) Encode(hydraLink string) (string, error) {
	return "", ErrNotImplemented
}

// Decode verifies a token and returns the absolute URL to fetch: the scheme
// and host of the configured Hydra URL plus the path and query from the token
// (still without apikey; the download handler adds it).
func (c *Codec) Decode(token string) (*url.URL, error) {
	return nil, ErrNotImplemented
}
