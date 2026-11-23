// Package download serves GET /1/download: it decodes the signed link token,
// fetches the NZB from Hydra with Hydra's key, and streams it to ReadMeABook.
//
// Owner: work item 3 (docs/workitems/3-download-proxy.md).
// Contract: DESIGN.md, section "Download links".
package download

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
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

const (
	// maxRedirects is the number of redirect hops followed (Hydra's "redirect" access mode).
	maxRedirects = 5
	// defaultMaxBytes caps one NZB. Real NZBs are a few MiB at most.
	defaultMaxBytes = 100 << 20
	// sniffLen is how much of a 2xx body is peeked for a Newznab <error>.
	sniffLen = 512
	// drainLen is how much of an error body is read so the connection can be reused.
	drainLen = 4 << 10
)

var (
	errTooManyRedirects = errors.New("too many redirects")
	errRedirectScheme   = errors.New("redirect to a non-http(s) URL")
	errRedirectLeak     = errors.New("redirect target to another host contains the Hydra API key")
)

// Handler implements http.Handler. Authentication and the /{id} check happen
// in internal/server before ServeHTTP is called.
type Handler struct {
	opts     Options
	client   *http.Client
	logger   *slog.Logger
	maxBytes int64
}

// New returns a Handler.
func New(opts Options) *Handler {
	h := &Handler{opts: opts, logger: opts.Logger, maxBytes: defaultMaxBytes}
	if h.logger == nil {
		h.logger = slog.New(slog.DiscardHandler)
	}
	base := opts.HTTPClient
	if base == nil {
		base = http.DefaultClient
	}
	c := *base
	c.CheckRedirect = h.checkRedirect
	h.client = &c
	return h
}

// checkRedirect allows at most maxRedirects http(s) hops. Hydra's key is only
// in the first request's query: Go never re-adds it, but it would put the
// previous URL (key included) into a Referer header, so that is removed. A
// redirect that would carry the key to a different host is refused.
func (h *Handler) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > maxRedirects {
		return errTooManyRedirects
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return errRedirectScheme
	}
	req.Header.Del("Referer")
	req.Header.Del("X-Api-Key")
	if len(via) > 0 && req.URL.Hostname() != via[0].URL.Hostname() && h.containsKey(req.URL) {
		return errRedirectLeak
	}
	return nil
}

func (h *Handler) containsKey(u *url.URL) bool {
	key := h.opts.HydraAPIKey
	if key == "" {
		return false
	}
	if strings.Contains(u.RawQuery, key) || strings.Contains(u.RawQuery, url.QueryEscape(key)) ||
		strings.Contains(u.Path, key) {
		return true
	}
	for _, values := range u.Query() {
		for _, v := range values {
			if strings.Contains(v, key) {
				return true
			}
		}
	}
	return false
}

// ServeHTTP serves GET /1/download?link=<token>&file=<name>.nzb.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	token := q.Get("link")
	if token == "" || h.opts.Links == nil {
		writeJSONError(w, http.StatusBadRequest, "invalid link")
		return
	}
	target, err := h.opts.Links.Decode(token)
	if err != nil || target == nil {
		h.logger.Debug("rejected download link")
		writeJSONError(w, http.StatusBadRequest, "invalid link")
		return
	}

	ctx := r.Context()
	if h.opts.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, h.opts.Timeout)
		defer cancel()
	}

	u := *target
	keyParam := "apikey=" + url.QueryEscape(h.opts.HydraAPIKey)
	if u.RawQuery == "" {
		u.RawQuery = keyParam
	} else {
		u.RawQuery += "&" + keyParam
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		h.logger.Warn("building Hydra request failed", "host", target.Host)
		writeJSONError(w, http.StatusBadGateway, "could not fetch NZB from NZBHydra2")
		return
	}
	req.Header.Set("Accept", "application/x-nzb, application/xml;q=0.9, */*;q=0.8")

	resp, err := h.client.Do(req)
	if err != nil {
		h.fail(w, target.Host, err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		h.upstreamStatus(w, target.Host, resp)
		return
	}

	if resp.ContentLength > h.maxBytes {
		h.logger.Warn("NZB too large", "host", target.Host, "bytes", resp.ContentLength)
		writeJSONError(w, http.StatusBadGateway, "NZB from NZBHydra2 is too large")
		return
	}

	body := bufio.NewReaderSize(resp.Body, sniffLen)
	head, err := body.Peek(sniffLen)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		h.fail(w, target.Host, err)
		return
	}
	if len(head) == 0 {
		h.logger.Warn("NZBHydra2 returned an empty body", "host", target.Host, "status", resp.StatusCode)
		writeJSONError(w, http.StatusBadGateway, "NZBHydra2 returned an empty NZB")
		return
	}
	if isNewznabError(head) {
		h.logger.Warn("NZBHydra2 returned a Newznab error", "host", target.Host, "status", resp.StatusCode)
		writeJSONError(w, http.StatusBadGateway, "NZBHydra2 returned an error instead of an NZB")
		return
	}

	hdr := w.Header()
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		hdr.Set("Content-Type", ct)
	} else {
		hdr.Set("Content-Type", "application/x-nzb")
	}
	if resp.ContentLength >= 0 {
		hdr.Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		hdr.Set("Content-Disposition", cd)
	} else {
		hdr.Set("Content-Disposition", contentDisposition(q.Get("file")))
	}
	hdr.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)

	n, err := io.Copy(w, io.LimitReader(body, h.maxBytes))
	if err == nil && n == h.maxBytes {
		// Exactly at the cap: fine only if the body ends here.
		if _, perr := body.Peek(1); perr == nil {
			err = errors.New("NZB exceeds size cap")
		}
	}
	if err != nil {
		// Headers are gone; abort the connection so ReadMeABook never takes
		// a truncated NZB for a complete one.
		h.logger.Warn("NZB stream aborted", "host", target.Host, "bytes", n, "error", cleanErr(err))
		panic(http.ErrAbortHandler)
	}
	h.logger.Debug("NZB streamed", "host", target.Host, "bytes", n)
}

// fail answers a transport-level failure: 504 for timeouts, else 502.
func (h *Handler) fail(w http.ResponseWriter, host string, err error) {
	if isTimeout(err) {
		h.logger.Warn("NZBHydra2 download timed out", "host", host)
		writeJSONError(w, http.StatusGatewayTimeout, "NZBHydra2 timed out")
		return
	}
	h.logger.Warn("NZBHydra2 download failed", "host", host, "error", cleanErr(err))
	writeJSONError(w, http.StatusBadGateway, "could not fetch NZB from NZBHydra2")
}

// upstreamStatus maps a non-2xx answer from Hydra. Bodies are never echoed.
func (h *Handler) upstreamStatus(w http.ResponseWriter, host string, resp *http.Response) {
	_, _ = io.CopyN(io.Discard, resp.Body, drainLen)
	h.logger.Warn("NZBHydra2 download answered an error", "host", host, "status", resp.StatusCode)
	switch resp.StatusCode {
	case http.StatusNotFound:
		writeJSONError(w, http.StatusNotFound, "NZB not found on NZBHydra2")
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		if ra := retryAfter(resp.Header.Get("Retry-After")); ra != "" {
			w.Header().Set("Retry-After", ra)
		}
		msg := "NZBHydra2 is rate limited, try again later"
		if resp.StatusCode == http.StatusServiceUnavailable {
			msg = "NZBHydra2 is unavailable, try again later"
		}
		writeJSONError(w, resp.StatusCode, msg)
	default:
		writeJSONError(w, http.StatusBadGateway, "NZBHydra2 answered status "+strconv.Itoa(resp.StatusCode))
	}
}

// retryAfter returns v if it is a valid Retry-After value (seconds or HTTP date).
func retryAfter(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if n, err := strconv.ParseUint(v, 10, 32); err == nil {
		return strconv.FormatUint(n, 10)
	}
	if t, err := http.ParseTime(v); err == nil {
		return t.UTC().Format(http.TimeFormat)
	}
	return ""
}

// isNewznabError reports whether a body starts with a Newznab <error> element,
// optionally after a BOM, whitespace and an XML declaration.
func isNewznabError(b []byte) bool {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	b = bytes.TrimLeft(b, " \t\r\n")
	if bytes.HasPrefix(b, []byte("<?xml")) {
		end := bytes.Index(b, []byte("?>"))
		if end < 0 {
			return false
		}
		b = bytes.TrimLeft(b[end+2:], " \t\r\n")
	}
	if !bytes.HasPrefix(b, []byte("<error")) {
		return false
	}
	if len(b) == len("<error") {
		return true
	}
	switch b[len("<error")] {
	case ' ', '\t', '\r', '\n', '/', '>':
		return true
	}
	return false
}

// isTimeout reports whether err is a deadline or network timeout.
func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// cleanErr strips *url.Error wrappers, whose text holds the request URL and
// with it Hydra's API key, so the rest can be logged.
func cleanErr(err error) string {
	for {
		var ue *url.Error
		if !errors.As(err, &ue) {
			break
		}
		err = ue.Err
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

// contentDisposition builds the default header from the file parameter:
// an ASCII-safe quoted filename plus an RFC 5987 filename* when needed.
func contentDisposition(name string) string {
	var ascii, clean strings.Builder
	nonASCII := false
	for _, r := range name {
		switch {
		case r < 0x20 || r == 0x7f || r == '�':
			continue
		case r == '"' || r == '\\' || r == '/':
			ascii.WriteByte('_')
			clean.WriteByte('_')
		case r > 0x7e:
			nonASCII = true
			ascii.WriteByte('_')
			clean.WriteRune(r)
		default:
			ascii.WriteRune(r)
			clean.WriteRune(r)
		}
	}
	fallback := strings.TrimSpace(ascii.String())
	if fallback == "" || strings.Trim(fallback, "._ ") == "" {
		return `attachment; filename="download.nzb"`
	}
	v := `attachment; filename="` + fallback + `"`
	if nonASCII {
		v += "; filename*=UTF-8''" + rfc5987Escape(clean.String())
	}
	return v
}

func rfc5987Escape(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9') ||
			strings.IndexByte("!#$&+-.^_`|~", c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&0xf])
	}
	return b.String()
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`{"message":` + strconv.Quote(message) + `}`))
}
