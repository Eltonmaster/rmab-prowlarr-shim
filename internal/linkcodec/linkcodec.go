// Package linkcodec turns Hydra NZB links into signed, key-free tokens and back.
//
// Owner: work item 3 (docs/workitems/3-download-proxy.md).
// Contract: DESIGN.md, section "Download links".
//
// Token format:
//
//	base64url(pathAndQuery) + "." + base64url(HMAC-SHA256(key, pathAndQuery))
//
// pathAndQuery is Hydra's link without scheme, host, fragment and every
// apikey parameter. Decoding always puts the configured Hydra scheme and host
// in front of it, so a token can only ever address the configured Hydra.
package linkcodec

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
)

// ErrInvalidToken is returned by Decode for a malformed or forged token.
var ErrInvalidToken = errors.New("linkcodec: invalid token")

// ErrInvalidLink is returned by Encode for a link that cannot be turned into a token.
var ErrInvalidLink = errors.New("linkcodec: invalid link")

// keyDerivationLabel is the HMAC message that turns SHIM_API_KEY into the link key.
const keyDerivationLabel = "rmab-prowlarr-shim/link/v1"

// maxTokenLen bounds the work Decode does on attacker-supplied input.
const maxTokenLen = 16 << 10

var b64 = base64.RawURLEncoding.Strict()

// Codec encodes and decodes link tokens. Safe for concurrent use.
type Codec struct {
	key   []byte
	hydra *url.URL
}

// DeriveKey derives the HMAC key from SHIM_API_KEY, so no extra secret has to
// be configured. (Rotating SHIM_API_KEY invalidates links ReadMeABook stored.)
func DeriveKey(apiKey string) []byte {
	m := hmac.New(sha256.New, []byte(apiKey))
	m.Write([]byte(keyDerivationLabel))
	return m.Sum(nil)
}

// New returns a Codec signing with key; decoded links point at hydraBase's origin.
func New(key []byte, hydraBase *url.URL) *Codec {
	return &Codec{key: key, hydra: hydraBase}
}

// Encode turns a link Hydra returned into a URL-safe token.
// The token holds the link's path and query with every apikey parameter
// removed, plus an HMAC over them. The link's own scheme and host are dropped.
func (c *Codec) Encode(hydraLink string) (string, error) {
	u, err := url.Parse(hydraLink)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Opaque != "" {
		return "", ErrInvalidLink
	}
	p := u.EscapedPath()
	if p == "" {
		p = "/"
	}
	if q := stripAPIKey(u.RawQuery); q != "" {
		p += "?" + q
	}
	if !validPathAndQuery(p) {
		return "", ErrInvalidLink
	}
	return b64.EncodeToString([]byte(p)) + "." + b64.EncodeToString(c.mac(p)), nil
}

// Decode verifies a token and returns the absolute URL to fetch: the scheme
// and host of the configured Hydra URL plus the path and query from the token
// (still without apikey; the download handler adds it).
func (c *Codec) Decode(token string) (*url.URL, error) {
	if c.hydra == nil || len(token) == 0 || len(token) > maxTokenLen {
		return nil, ErrInvalidToken
	}
	payloadPart, macPart, ok := strings.Cut(token, ".")
	if !ok || payloadPart == "" || macPart == "" {
		return nil, ErrInvalidToken
	}
	payload, err := b64.DecodeString(payloadPart)
	if err != nil {
		return nil, ErrInvalidToken
	}
	sig, err := b64.DecodeString(macPart)
	if err != nil {
		return nil, ErrInvalidToken
	}
	p := string(payload)
	if !hmac.Equal(sig, c.mac(p)) {
		return nil, ErrInvalidToken
	}
	// The MAC proves Encode produced p, and Encode only signs valid input;
	// check again anyway so a leaked key alone cannot reach other paths.
	if !validPathAndQuery(p) {
		return nil, ErrInvalidToken
	}
	ref, err := url.Parse(p)
	if err != nil || ref.Scheme != "" || ref.Host != "" || ref.User != nil || ref.Opaque != "" || ref.Fragment != "" {
		return nil, ErrInvalidToken
	}
	return &url.URL{
		Scheme:   c.hydra.Scheme,
		User:     c.hydra.User,
		Host:     c.hydra.Host,
		Path:     ref.Path,
		RawPath:  ref.RawPath,
		RawQuery: ref.RawQuery,
	}, nil
}

func (c *Codec) mac(pathAndQuery string) []byte {
	m := hmac.New(sha256.New, c.key)
	m.Write([]byte(pathAndQuery))
	return m.Sum(nil)
}

// stripAPIKey removes every apikey parameter (name compared case-insensitively
// after unescaping) and keeps all other parameters byte-for-byte, in order.
func stripAPIKey(rawQuery string) string {
	if rawQuery == "" {
		return ""
	}
	parts := strings.Split(rawQuery, "&")
	kept := parts[:0]
	for _, part := range parts {
		name, _, _ := strings.Cut(part, "=")
		if unescaped, err := url.QueryUnescape(name); err == nil {
			name = unescaped
		}
		if strings.EqualFold(strings.TrimSpace(name), "apikey") {
			continue
		}
		kept = append(kept, part)
	}
	return strings.Join(kept, "&")
}

// validPathAndQuery reports whether p is an absolute path (one leading slash,
// so it can never be read as //host) with an optional query, free of
// backslashes, control characters, fragments and dot segments, both raw and
// percent-decoded.
func validPathAndQuery(p string) bool {
	if len(p) == 0 || p[0] != '/' || (len(p) > 1 && p[1] == '/') {
		return false
	}
	for i := 0; i < len(p); i++ {
		if b := p[i]; b < 0x20 || b == 0x7f || b == '\\' || b == '#' || b == ' ' {
			return false
		}
	}
	rawPath, _, _ := strings.Cut(p, "?")
	if hasDotSegment(rawPath) {
		return false
	}
	decoded, err := url.PathUnescape(rawPath)
	if err != nil {
		return false
	}
	if strings.ContainsAny(decoded, "\\\x00") || strings.HasPrefix(decoded, "//") || hasDotSegment(decoded) {
		return false
	}
	for i := 0; i < len(decoded); i++ {
		if b := decoded[i]; b < 0x20 || b == 0x7f {
			return false
		}
	}
	return true
}

func hasDotSegment(path string) bool {
	for _, seg := range strings.Split(path, "/") {
		if seg == "." || seg == ".." {
			return true
		}
	}
	return false
}
