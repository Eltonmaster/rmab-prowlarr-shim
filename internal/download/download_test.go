package download

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/linkcodec"
)

const hydraKey = "HYDRA-secret-key-0123456789"

const sampleNZB = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE nzb PUBLIC "-//newzBin//DTD NZB 1.1//EN" "http://www.newzbin.com/DTD/nzb/nzb-1.1.dtd">
<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"><file subject="book"></file></nzb>
`

// syncBuffer collects log output written from server goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// recorded is one request a fake server saw.
type recorded struct {
	path   string
	query  url.Values
	raw    string
	header http.Header
}

type recorder struct {
	mu   sync.Mutex
	reqs []recorded
}

func (rc *recorder) add(r *http.Request) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.reqs = append(rc.reqs, recorded{r.URL.Path, r.URL.Query(), r.URL.RawQuery, r.Header.Clone()})
}

func (rc *recorder) all() []recorded {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return append([]recorded(nil), rc.reqs...)
}

type env struct {
	t      *testing.T
	hydra  *httptest.Server
	front  *httptest.Server
	codec  *linkcodec.Codec
	h      *Handler
	logs   *syncBuffer
	tokens []string
}

// newEnv starts a fake Hydra serving hydraMux and the download handler in front of it.
func newEnv(t *testing.T, hydraMux http.Handler, timeout time.Duration) *env {
	t.Helper()
	e := &env{t: t, logs: &syncBuffer{}}
	e.hydra = httptest.NewServer(hydraMux)
	t.Cleanup(e.hydra.Close)
	base, _ := url.Parse(e.hydra.URL)
	e.codec = linkcodec.New(linkcodec.DeriveKey("shim-key-0123456789abcdef"), base)
	e.h = New(Options{
		Links:       e.codec,
		HydraAPIKey: hydraKey,
		HTTPClient:  &http.Client{},
		Timeout:     timeout,
		Logger:      slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	e.front = httptest.NewServer(e.h)
	t.Cleanup(e.front.Close)
	t.Cleanup(e.checkLogs)
	return e
}

// token encodes a Hydra link as Hydra would advertise it (other host, own apikey).
func (e *env) token(pathAndQuery string) string {
	e.t.Helper()
	sep := "?"
	if strings.Contains(pathAndQuery, "?") {
		sep = "&"
	}
	tok, err := e.codec.Encode("https://hydra.public.example" + pathAndQuery + sep + "apikey=" + hydraKey)
	if err != nil {
		e.t.Fatalf("Encode: %v", err)
	}
	e.tokens = append(e.tokens, tok)
	return tok
}

func (e *env) get(token, file string) (*http.Response, []byte, error) {
	e.t.Helper()
	q := "link=" + url.QueryEscape(token)
	if file != "" {
		q += "&file=" + url.QueryEscape(file)
	}
	resp, err := http.Get(e.front.URL + "/1/download?" + q + "&apikey=shim-key-0123456789abcdef")
	if err != nil {
		e.t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return resp, body, err
}

// checkLogs asserts nothing secret was logged.
func (e *env) checkLogs() {
	logs := e.logs.String()
	for _, secret := range append([]string{hydraKey, "apikey", "getnzb"}, e.tokens...) {
		if strings.Contains(logs, secret) {
			e.t.Errorf("logs contain %q:\n%s", secret, logs)
		}
	}
}

func assertNoKey(t *testing.T, where string, r recorded) {
	t.Helper()
	if strings.Contains(r.raw, hydraKey) || strings.Contains(r.path, hydraKey) {
		t.Errorf("%s: Hydra key in URL %q?%q", where, r.path, r.raw)
	}
	for name, values := range r.header {
		for _, v := range values {
			if strings.Contains(v, hydraKey) {
				t.Errorf("%s: Hydra key in header %s: %q", where, name, v)
			}
		}
	}
}

func assertJSONError(t *testing.T, resp *http.Response, body []byte, status int) {
	t.Helper()
	if resp.StatusCode != status {
		t.Fatalf("status = %d, want %d (body %s)", resp.StatusCode, status, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want JSON", ct)
	}
	if !bytes.HasPrefix(body, []byte(`{"message":"`)) {
		t.Errorf("body = %s, want {\"message\": ...}", body)
	}
	for _, leak := range []string{hydraKey, "UPSTREAM-BODY", "127.0.0.1", "getnzb"} {
		if bytes.Contains(body, []byte(leak)) {
			t.Errorf("error body leaks %q: %s", leak, body)
		}
	}
}

func TestSuccessStreamsWithHeaders(t *testing.T) {
	var rec recorder
	mux := http.NewServeMux()
	mux.HandleFunc("/getnzb/api/42", func(w http.ResponseWriter, r *http.Request) {
		rec.add(r)
		w.Header().Set("Content-Type", "application/x-nzb; charset=UTF-8")
		w.Header().Set("Content-Disposition", `attachment; filename="Upstream Name.nzb"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(sampleNZB)))
		w.Header().Set("Set-Cookie", "hydra=1")
		_, _ = io.WriteString(w, sampleNZB)
	})
	e := newEnv(t, mux, 5*time.Second)

	resp, body, err := e.get(e.token("/getnzb/api/42?t=get&id=a%2Fb"), "Some Book.nzb")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || string(body) != sampleNZB {
		t.Fatalf("got %d %q", resp.StatusCode, body)
	}
	for name, want := range map[string]string{
		"Content-Type":        "application/x-nzb; charset=UTF-8",
		"Content-Disposition": `attachment; filename="Upstream Name.nzb"`,
		"Content-Length":      strconv.Itoa(len(sampleNZB)),
		"Set-Cookie":          "",
	} {
		if got := resp.Header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}

	reqs := rec.all()
	if len(reqs) != 1 {
		t.Fatalf("Hydra saw %d requests, want 1", len(reqs))
	}
	r := reqs[0]
	if got := r.query["apikey"]; len(got) != 1 || got[0] != hydraKey {
		t.Errorf("Hydra apikey = %q, want exactly one %q", got, hydraKey)
	}
	if r.raw != "t=get&id=a%2Fb&apikey="+hydraKey {
		t.Errorf("Hydra query = %q", r.raw)
	}
	if r.header.Get("X-Api-Key") != "" || r.header.Get("Referer") != "" {
		t.Errorf("unexpected headers to Hydra: %v", r.header)
	}
}

func TestDefaultHeaders(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/getnzb/1", func(w http.ResponseWriter, r *http.Request) {
		w.Header()["Content-Type"] = nil // suppress sniffing
		_, _ = io.WriteString(w, sampleNZB)
		w.(http.Flusher).Flush() // chunked: no Content-Length
	})
	e := newEnv(t, mux, 5*time.Second)

	resp, body, err := e.get(e.token("/getnzb/1"), `My "Book" Ünïcode/1.nzb`)
	if err != nil || resp.StatusCode != 200 || string(body) != sampleNZB {
		t.Fatalf("got %d %q %v", resp.StatusCode, body, err)
	}
	if got := resp.Header.Get("Content-Type"); got != "application/x-nzb" {
		t.Errorf("Content-Type = %q", got)
	}
	// The front server may add its own Content-Length for small bodies; the
	// handler itself must not invent one when Hydra sent none.
	rr := httptest.NewRecorder()
	e.h.ServeHTTP(rr, httptest.NewRequest("GET", "/1/download?link="+url.QueryEscape(e.token("/getnzb/1")), nil))
	if rr.Code != 200 || rr.Header().Get("Content-Length") != "" {
		t.Errorf("handler: status %d, Content-Length %q, want 200 and none", rr.Code, rr.Header().Get("Content-Length"))
	}
	want := `attachment; filename="My _Book_ _n_code_1.nzb"; filename*=UTF-8''My%20_Book_%20%C3%9Cn%C3%AFcode_1.nzb`
	if got := resp.Header.Get("Content-Disposition"); got != want {
		t.Errorf("Content-Disposition = %q, want %q", got, want)
	}
}

func TestContentDisposition(t *testing.T) {
	for in, want := range map[string]string{
		"Book.nzb":           `attachment; filename="Book.nzb"`,
		"":                   `attachment; filename="download.nzb"`,
		"..":                 `attachment; filename="download.nzb"`,
		"a\r\nSet-Cookie: x": `attachment; filename="aSet-Cookie: x"`,
		`..\..\evil.nzb`:     `attachment; filename=".._.._evil.nzb"`,
	} {
		if got := contentDisposition(in); got != want {
			t.Errorf("contentDisposition(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestRedirectNeverCarriesHydraKey is the redirect-key test: Hydra's
// "redirect" access mode sends the client to the indexer, which must never
// see Hydra's key (not in the URL, not in Referer or any other header).
func TestRedirectNeverCarriesHydraKey(t *testing.T) {
	var indexerRec recorder
	indexer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		indexerRec.add(r)
		w.Header().Set("Content-Type", "application/x-nzb")
		_, _ = io.WriteString(w, sampleNZB)
	}))
	defer indexer.Close()
	indexerURL := strings.Replace(indexer.URL, "127.0.0.1", "localhost", 1) // different host

	target := indexerURL + "/api?t=get&id=7&apikey=indexer-own-key"
	mux := http.NewServeMux()
	mux.HandleFunc("/getnzb/direct", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target, http.StatusFound)
	})
	mux.HandleFunc("/getnzb/viahop", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/hop", http.StatusMovedPermanently) // same host first
	})
	mux.HandleFunc("/hop", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target, http.StatusTemporaryRedirect)
	})
	e := newEnv(t, mux, 5*time.Second)

	for i, p := range []string{"/getnzb/direct", "/getnzb/viahop"} {
		resp, body, err := e.get(e.token(p), "b.nzb")
		if err != nil || resp.StatusCode != 200 || string(body) != sampleNZB {
			t.Fatalf("%s: got %d %q %v", p, resp.StatusCode, body, err)
		}
		reqs := indexerRec.all()
		if len(reqs) != i+1 {
			t.Fatalf("%s: indexer saw %d requests, want %d", p, len(reqs), i+1)
		}
		r := reqs[i]
		assertNoKey(t, p, r)
		if got := r.query.Get("apikey"); got != "indexer-own-key" {
			t.Errorf("%s: indexer apikey = %q, want the indexer's own key", p, got)
		}
		if ref := r.header.Get("Referer"); ref != "" {
			t.Errorf("%s: Referer sent to redirect target: %q", p, ref)
		}
	}
}

func TestRedirectEchoingKeyToOtherHostRefused(t *testing.T) {
	var indexerRec recorder
	indexer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		indexerRec.add(r)
		_, _ = io.WriteString(w, sampleNZB)
	}))
	defer indexer.Close()
	indexerURL := strings.Replace(indexer.URL, "127.0.0.1", "localhost", 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/getnzb/1", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, indexerURL+"/x?"+r.URL.RawQuery, http.StatusFound)
	})
	e := newEnv(t, mux, 5*time.Second)

	resp, body, _ := e.get(e.token("/getnzb/1"), "")
	assertJSONError(t, resp, body, http.StatusBadGateway)
	if n := len(indexerRec.all()); n != 0 {
		t.Errorf("indexer was contacted %d times", n)
	}
}

func TestRedirectLimit(t *testing.T) {
	mux := http.NewServeMux()
	// /r/{n} redirects n more times, then serves the NZB.
	mux.HandleFunc("/r/{n}", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.PathValue("n"))
		if n == 0 {
			_, _ = io.WriteString(w, sampleNZB)
			return
		}
		http.Redirect(w, r, "/r/"+strconv.Itoa(n-1), http.StatusFound)
	})
	mux.HandleFunc("/ftp", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "ftp://example.com/x.nzb", http.StatusFound)
	})
	e := newEnv(t, mux, 5*time.Second)

	resp, body, err := e.get(e.token("/r/5"), "")
	if err != nil || resp.StatusCode != 200 || string(body) != sampleNZB {
		t.Fatalf("5 redirects: got %d %q %v", resp.StatusCode, body, err)
	}
	resp, body, _ = e.get(e.token("/r/6"), "")
	assertJSONError(t, resp, body, http.StatusBadGateway)
	resp, body, _ = e.get(e.token("/ftp"), "")
	assertJSONError(t, resp, body, http.StatusBadGateway)
}

func TestUpstreamStatusMapping(t *testing.T) {
	tests := []struct {
		upstream   int
		retryAfter string
		want       int
		wantRetry  string
	}{
		{404, "", 404, ""},
		{429, "30", 429, "30"},
		{429, "", 429, ""},
		{429, "garbage\r\nX: y", 429, ""},
		{503, "Wed, 21 Oct 2026 07:28:00 GMT", 503, "Wed, 21 Oct 2026 07:28:00 GMT"},
		{503, "", 503, ""},
		{500, "10", 502, ""},
		{401, "", 502, ""},
		{403, "", 502, ""},
		{304, "", 502, ""},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.upstream)+"/"+tt.retryAfter, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/getnzb/1", func(w http.ResponseWriter, r *http.Request) {
				if tt.retryAfter != "" {
					w.Header()["Retry-After"] = []string{tt.retryAfter}
				}
				w.WriteHeader(tt.upstream)
				_, _ = io.WriteString(w, "UPSTREAM-BODY "+r.URL.String())
			})
			e := newEnv(t, mux, 5*time.Second)
			resp, body, _ := e.get(e.token("/getnzb/1"), "")
			assertJSONError(t, resp, body, tt.want)
			if got := resp.Header.Get("Retry-After"); got != tt.wantRetry {
				t.Errorf("Retry-After = %q, want %q", got, tt.wantRetry)
			}
		})
	}
}

func TestNewznabErrorOn200(t *testing.T) {
	bodies := []string{
		`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<error code="100" description="Incorrect user credentials"/>`,
		"\xef\xbb\xbf  <error code=\"429\" description=\"Request limit reached\"/>",
		`<error code="300" description="No such item"></error>`,
		`<error>`,
	}
	for i, b := range bodies {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/getnzb/1", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/xml")
				_, _ = io.WriteString(w, b)
			})
			e := newEnv(t, mux, 5*time.Second)
			resp, body, _ := e.get(e.token("/getnzb/1"), "")
			assertJSONError(t, resp, body, http.StatusBadGateway)
		})
	}
}

func TestIsNewznabError(t *testing.T) {
	for in, want := range map[string]bool{
		`<error code="1"/>`:                     true,
		`<?xml version="1.0"?><error/>`:         true,
		sampleNZB:                               false,
		`<errors/>`:                             false,
		`<?xml version="1.0"?>`:                 false,
		`<?xml version="1.0"`:                   false,
		`<nzb><!-- <error code="1"/> --></nzb>`: false,
		"":                                      false,
		`<?xml version="1.0"?>` + "\r\n\t<error>x": true,
	} {
		if got := isNewznabError([]byte(in)); got != want {
			t.Errorf("isNewznabError(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestEmptyBodyIs502(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/getnzb/1", func(w http.ResponseWriter, r *http.Request) {})
	e := newEnv(t, mux, 5*time.Second)
	resp, body, _ := e.get(e.token("/getnzb/1"), "")
	assertJSONError(t, resp, body, http.StatusBadGateway)
}

func TestTimeoutBeforeHeaders(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/getnzb/1", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	e := newEnv(t, mux, 150*time.Millisecond)
	start := time.Now()
	resp, body, _ := e.get(e.token("/getnzb/1"), "")
	assertJSONError(t, resp, body, http.StatusGatewayTimeout)
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("took %v, timeout not enforced", d)
	}
}

func TestTimeoutDuringBodyAborts(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/getnzb/1", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("x", sniffLen*2))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	e := newEnv(t, mux, 300*time.Millisecond)
	resp, _, err := e.get(e.token("/getnzb/1"), "")
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200 then abort", resp.StatusCode)
	}
	if err == nil {
		t.Fatal("truncated body was delivered as complete")
	}
}

func TestConnectionErrorIs502(t *testing.T) {
	e := newEnv(t, http.NotFoundHandler(), 5*time.Second)
	tok := e.token("/getnzb/1")
	e.hydra.Close()
	resp, body, _ := e.get(tok, "")
	assertJSONError(t, resp, body, http.StatusBadGateway)
}

func TestInvalidTokenIs400(t *testing.T) {
	var rec recorder
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		rec.add(r)
		_, _ = io.WriteString(w, sampleNZB)
	})
	e := newEnv(t, mux, 5*time.Second)

	good := e.token("/getnzb/1")
	payload, sig, _ := strings.Cut(good, ".")
	other := linkcodec.New(linkcodec.DeriveKey("attacker-guess-0123456789"), mustParse(t, e.hydra.URL))
	forged, err := other.Encode("http://x/admin/config")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, forged)

	for name, tok := range map[string]string{
		"missing":       "",
		"garbage":       "not-a-token",
		"forged mac":    forged,
		"swapped body":  "L2FkbWluL2NvbmZpZw." + sig, // base64url("/admin/config")
		"truncated mac": payload + "." + sig[:10],
	} {
		t.Run(name, func(t *testing.T) {
			resp, body, _ := e.get(tok, "x.nzb")
			assertJSONError(t, resp, body, http.StatusBadRequest)
			if !bytes.Equal(body, []byte(`{"message":"invalid link"}`)) {
				t.Errorf("body = %s", body)
			}
		})
	}
	if n := len(rec.all()); n != 0 {
		t.Errorf("Hydra was contacted %d times for invalid tokens", n)
	}
}

func mustParse(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestSizeCap(t *testing.T) {
	const capBytes = 4096
	mux := http.NewServeMux()
	mux.HandleFunc("/known/{n}", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.PathValue("n"))
		w.Header().Set("Content-Length", strconv.Itoa(n))
		_, _ = w.Write(bytes.Repeat([]byte("x"), n))
	})
	mux.HandleFunc("/chunked/{n}", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.PathValue("n"))
		w.Header().Set("Content-Type", "application/x-nzb")
		for i := 0; i < n; i += 512 {
			_, _ = w.Write(bytes.Repeat([]byte("x"), min(512, n-i)))
			w.(http.Flusher).Flush()
		}
	})
	e := newEnv(t, mux, 5*time.Second)
	e.h.maxBytes = capBytes

	resp, body, _ := e.get(e.token("/known/"+strconv.Itoa(capBytes+1)), "")
	assertJSONError(t, resp, body, http.StatusBadGateway)

	for _, p := range []string{"/known/", "/chunked/"} {
		resp, body, err := e.get(e.token(p+strconv.Itoa(capBytes)), "")
		if err != nil || resp.StatusCode != 200 || len(body) != capBytes {
			t.Errorf("%s at cap: got %d, %d bytes, %v", p, resp.StatusCode, len(body), err)
		}
	}

	resp, body, err := e.get(e.token("/chunked/"+strconv.Itoa(capBytes*3)), "")
	if err == nil {
		t.Errorf("over-cap chunked body delivered completely: %d, %d bytes", resp.StatusCode, len(body))
	}
	if len(body) > capBytes {
		t.Errorf("delivered %d bytes, cap is %d", len(body), capBytes)
	}
}

func TestDefaultCap(t *testing.T) {
	if h := New(Options{}); h.maxBytes != 100<<20 {
		t.Errorf("maxBytes = %d, want 100 MiB", h.maxBytes)
	}
}

func TestSharedClientNotModified(t *testing.T) {
	shared := &http.Client{}
	New(Options{HTTPClient: shared})
	if shared.CheckRedirect != nil {
		t.Error("New modified the shared client's CheckRedirect")
	}
}
