package hydra

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/model"
)

const (
	// userAgent is sent with every request to Hydra.
	userAgent = "rmab-prowlarr-shim"
	// maxBodyBytes bounds how much of a Hydra response is read.
	maxBodyBytes = 20 << 20
	// maxErrorBodyBytes bounds how much of a non-2xx body is inspected.
	maxErrorBodyBytes = 64 << 10
)

// param is one query parameter whose value is already escaped.
type param struct{ key, value string }

// search runs t=search and parses the result.
func (c *Client) search(ctx context.Context, req SearchRequest) ([]model.Release, error) {
	params := []param{{"t", "search"}}
	if q := strings.TrimSpace(req.Query); q != "" {
		params = append(params, param{"q", escape(q)})
	}
	if len(req.Categories) > 0 {
		cats := make([]string, len(req.Categories))
		for i, cat := range req.Categories {
			cats[i] = strconv.Itoa(cat)
		}
		params = append(params, param{"cat", strings.Join(cats, ",")})
	}
	if req.Limit > 0 {
		params = append(params, param{"limit", strconv.Itoa(req.Limit)})
	}
	if req.Offset > 0 {
		params = append(params, param{"offset", strconv.Itoa(req.Offset)})
	}
	params = append(params, param{"extended", "1"})
	if names := nonEmpty(c.opts.Indexers); len(names) > 0 {
		for i, name := range names {
			names[i] = escape(name)
		}
		params = append(params, param{"indexers", strings.Join(names, ",")})
	}

	var releases []model.Release
	err := c.do(ctx, params, func(body io.Reader) error {
		var err error
		releases, err = parseSearch(body)
		return err
	})
	if err != nil {
		return nil, err
	}
	return releases, nil
}

// ping runs t=caps. Any 2xx answer that is not a Newznab error is success.
func (c *Client) ping(ctx context.Context) error {
	return c.do(ctx, []param{{"t", "caps"}}, checkNotError)
}

// do sends GET <BaseURL>/api?<params>&apikey=<key> and hands a 2xx body,
// limited to maxBodyBytes, to parse. Every error it returns is free of the
// API key and of request URLs.
func (c *Client) do(ctx context.Context, params []param, parse func(io.Reader) error) error {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.apiURL(params), nil)
	if err != nil {
		return c.sanitize(fmt.Errorf("nzbhydra2: building request: %w", err))
	}
	httpReq.Header.Set("User-Agent", userAgent)

	resp, err := c.opts.HTTPClient.Do(httpReq)
	if err != nil {
		return c.requestError(ctx, err)
	}
	defer func() {
		// Drain a little so the connection can be reused, then close.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBodyBytes))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		herr := &Error{
			StatusCode: resp.StatusCode,
			Message:    http.StatusText(resp.StatusCode),
			RetryAfter: resp.Header.Get("Retry-After"),
		}
		if herr.Message == "" {
			herr.Message = "unexpected status"
		}
		// Hydra may explain the failure with a Newznab error document.
		if code, desc, ok := sniffError(io.LimitReader(resp.Body, maxErrorBodyBytes)); ok {
			herr.Code = code
			if desc != "" {
				herr.Message = desc
			}
		}
		return c.sanitizeHydra(herr)
	}

	body := &limitedReader{r: resp.Body, n: maxBodyBytes}
	if err := parse(body); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("nzbhydra2: reading response: %w", ctxErr)
		}
		var herr *Error
		switch {
		case body.exceeded:
			herr = &Error{Message: fmt.Sprintf("response larger than %d MiB", maxBodyBytes>>20)}
		case errors.As(err, &herr):
		default:
			herr = &Error{Message: "unparsable response: " + err.Error()}
		}
		herr.StatusCode = resp.StatusCode
		return c.sanitizeHydra(herr)
	}
	return nil
}

// apiURL builds <BaseURL>/api?<params>&apikey=<key>, keeping BaseURL's path.
func (c *Client) apiURL(params []param) string {
	u := c.opts.BaseURL.JoinPath("api")
	u.RawQuery = ""
	u.Fragment = ""
	var q strings.Builder
	for _, p := range params {
		q.WriteString(p.key)
		q.WriteByte('=')
		q.WriteString(p.value)
		q.WriteByte('&')
	}
	q.WriteString("apikey=")
	q.WriteString(url.QueryEscape(c.opts.APIKey))
	u.RawQuery = q.String()
	return u.String()
}

// requestError turns a transport error into one that names only Hydra's host.
// Context cancellation and deadlines stay detectable with errors.Is.
func (c *Client) requestError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("nzbhydra2: request to %s: %w", c.opts.BaseURL.Host, ctxErr)
	}
	var uerr *url.Error
	if errors.As(err, &uerr) {
		// url.Error's message contains the full URL, including the API key.
		err = uerr.Err
	}
	return c.sanitize(fmt.Errorf("nzbhydra2: request to %s: %w", c.opts.BaseURL.Host, err))
}

// sanitize hides the API key in err's message, keeping err unwrappable.
func (c *Client) sanitize(err error) error {
	msg := err.Error()
	if redacted := c.redact(msg); redacted != msg {
		return &redactedError{msg: redacted, err: err}
	}
	return err
}

// sanitizeHydra hides the API key in a Hydra error's text fields.
func (c *Client) sanitizeHydra(e *Error) *Error {
	e.Code = c.redact(e.Code)
	e.Message = stripURLs(c.redact(e.Message))
	e.RetryAfter = c.redact(e.RetryAfter)
	return e
}

func (c *Client) redact(s string) string {
	if c.opts.APIKey == "" {
		return s
	}
	s = strings.ReplaceAll(s, c.opts.APIKey, "REDACTED")
	return strings.ReplaceAll(s, url.QueryEscape(c.opts.APIKey), "REDACTED")
}

// stripURLs replaces every http(s) URL in s with "<url>": Hydra's texts are
// shown to users and logged, and a URL in them may carry credentials.
func stripURLs(s string) string {
	fields := strings.Fields(s)
	changed := false
	for i, f := range fields {
		if l := strings.ToLower(f); strings.Contains(l, "http://") || strings.Contains(l, "https://") {
			fields[i] = "<url>"
			changed = true
		}
	}
	if !changed {
		return s
	}
	return strings.Join(fields, " ")
}

// redactedError replaces an error's message but keeps the chain for errors.Is/As.
type redactedError struct {
	msg string
	err error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.err }

// limitedReader reads at most n bytes and records whether r had more.
type limitedReader struct {
	r        io.Reader
	n        int64
	exceeded bool
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		// Probe one byte to tell "exactly at the limit" from "too large".
		var b [1]byte
		if n, _ := l.r.Read(b[:]); n > 0 {
			l.exceeded = true
		}
		return 0, io.EOF
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	return n, err
}

// escape encodes a query value, with spaces as %20 rather than "+".
func escape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// nonEmpty returns a copy of names without blank entries.
func nonEmpty(names []string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out
}
