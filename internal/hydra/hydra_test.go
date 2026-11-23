package hydra

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/model"
)

const testKey = "s3cr3tK3y0123456789abcdef"

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// newTestClient returns a Client pointed at srv with the given base path.
func newTestClient(t *testing.T, srv *httptest.Server, basePath string, indexers ...string) *Client {
	t.Helper()
	u, err := url.Parse(srv.URL + basePath)
	if err != nil {
		t.Fatal(err)
	}
	return New(Options{BaseURL: u, APIKey: testKey, Indexers: indexers, HTTPClient: srv.Client()})
}

// reply is a canned Hydra answer.
type reply struct {
	status int
	header map[string]string
	body   string
}

func serve(r reply) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		for k, v := range r.header {
			w.Header().Set(k, v)
		}
		if r.status == 0 {
			r.status = http.StatusOK
		}
		w.WriteHeader(r.status)
		_, _ = w.Write([]byte(r.body))
	}
}

func TestSearchRequestURL(t *testing.T) {
	tests := []struct {
		name      string
		basePath  string
		indexers  []string
		req       SearchRequest
		wantPath  string
		wantQuery string
	}{
		{
			// Indexer-specific categories (3130 = German audiobooks on some
			// indexers, mapped by a custom Hydra category) pass through unchanged.
			name:      "custom category ids are sent as-is",
			req:       SearchRequest{Query: "dune", Categories: []int{3130}},
			wantPath:  "/api",
			wantQuery: "t=search&q=dune&cat=3130&extended=1&apikey=" + testKey,
		},
		{
			name:      "standard and custom categories mixed",
			req:       SearchRequest{Categories: []int{3030, 3130}, Limit: 100},
			wantPath:  "/api",
			wantQuery: "t=search&cat=3030,3130&limit=100&extended=1&apikey=" + testKey,
		},
		{
			name:      "empty query omits q",
			req:       SearchRequest{Categories: []int{3030}, Limit: 100},
			wantPath:  "/api",
			wantQuery: "t=search&cat=3030&limit=100&extended=1&apikey=" + testKey,
		},
		{
			name:      "blank query omits q",
			req:       SearchRequest{Query: "   "},
			wantPath:  "/api",
			wantQuery: "t=search&extended=1&apikey=" + testKey,
		},
		{
			name:      "query, categories, offset and indexers are encoded",
			indexers:  []string{"NZBgeek", " Drunken Slug ", "", "a&b,c"},
			req:       SearchRequest{Query: "Tom & Jerry: 100% #1", Categories: []int{3030, 7020}, Limit: 100, Offset: 20},
			wantPath:  "/api",
			wantQuery: "t=search&q=Tom%20%26%20Jerry%3A%20100%25%20%231&cat=3030,7020&limit=100&offset=20&extended=1&indexers=NZBgeek,Drunken%20Slug,a%26b%2Cc&apikey=" + testKey,
		},
		{
			name:      "base path in HYDRA_URL is kept",
			basePath:  "/nzbhydra2",
			req:       SearchRequest{Query: "dune"},
			wantPath:  "/nzbhydra2/api",
			wantQuery: "t=search&q=dune&extended=1&apikey=" + testKey,
		},
		{
			name:      "nested base path",
			basePath:  "/apps/hydra",
			req:       SearchRequest{},
			wantPath:  "/apps/hydra/api",
			wantQuery: "t=search&extended=1&apikey=" + testKey,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got *http.Request
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r
				_, _ = w.Write([]byte(fixture(t, "empty.xml")))
			}))
			defer srv.Close()

			c := newTestClient(t, srv, tt.basePath, tt.indexers...)
			if _, err := c.Search(context.Background(), tt.req); err != nil {
				t.Fatalf("Search: %v", err)
			}
			if got.Method != http.MethodGet {
				t.Errorf("method = %s, want GET", got.Method)
			}
			if got.URL.Path != tt.wantPath {
				t.Errorf("path = %q, want %q", got.URL.Path, tt.wantPath)
			}
			if got.URL.RawQuery != tt.wantQuery {
				t.Errorf("query =\n %s\nwant\n %s", got.URL.RawQuery, tt.wantQuery)
			}
			if ua := got.Header.Get("User-Agent"); ua != "rmab-prowlarr-shim" {
				t.Errorf("User-Agent = %q", ua)
			}
			if h := got.Header.Get("X-Api-Key"); h != "" {
				t.Errorf("X-Api-Key header sent: %q", h)
			}
		})
	}
}

func TestSearchDecodedParams(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		_, _ = w.Write([]byte(fixture(t, "empty.xml")))
	}))
	defer srv.Close()

	c := newTestClient(t, srv, "", "Drunken Slug", "NZBgeek")
	if _, err := c.Search(context.Background(), SearchRequest{Query: "a+b & c", Categories: []int{3030, 7020}}); err != nil {
		t.Fatal(err)
	}
	want := url.Values{
		"t":        {"search"},
		"q":        {"a+b & c"},
		"cat":      {"3030,7020"},
		"extended": {"1"},
		"indexers": {"Drunken Slug,NZBgeek"},
		"apikey":   {testKey},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("params = %v, want %v", got, want)
	}
}

func date(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func derivedGUID(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "rmab-prowlarr-shim:" + hex.EncodeToString(sum[:16])
}

func TestSearchResponses(t *testing.T) {
	handwritten := []model.Release{
		{
			GUID:          "4810239348281717561",
			Title:         "Jane Author - The Long Book (Unabridged) [m4b]",
			Size:          123456789,
			PublishDate:   date("2026-09-01T10:34:56Z"),
			Categories:    []int{3000, 3030},
			InfoURL:       "https://indexer.example/details/abc123",
			DownloadURL:   "http://hydra:5076/getnzb/api/4810239348281717561?apikey=REDACTED",
			SourceIndexer: "NZBgeek",
			Grabs:         42,
		},
		{
			GUID:        derivedGUID("http://hydra:5076/getnzb/api/222?apikey=REDACTED"),
			Title:       "Tom & Jerry – Audio Edition",
			Size:        2048,
			PublishDate: date("2026-09-02T08:00:00Z"),
			Categories:  []int{7020},
			DownloadURL: "http://hydra:5076/getnzb/api/222?apikey=REDACTED",
		},
		{
			GUID:        "555",
			Title:       "Enclosure length only",
			Size:        5555,
			PublishDate: date("2026-09-03T10:00:00Z"),
			DownloadURL: "http://hydra:5076/getnzb/api/555?apikey=REDACTED",
		},
	}

	tests := []struct {
		name    string
		reply   reply
		want    []model.Release
		wantErr *Error // compared field by field; nil means success
	}{
		{
			name:  "hand-written fixture",
			reply: reply{body: fixture(t, "search-handwritten.xml")},
			want:  handwritten,
		},
		{
			name:  "empty result is an empty, non-nil slice",
			reply: reply{body: fixture(t, "empty.xml")},
			want:  []model.Release{},
		},
		{
			name: "undeclared newznab prefix still parses attrs",
			reply: reply{body: `<rss><channel><item><title>T</title><guid>g</guid><link>http://h/getnzb/1</link>` +
				`<newznab:attr name="size" value="7"/><newznab:attr name="category" value="3030"/></item></channel></rss>`},
			want: []model.Release{{GUID: "g", Title: "T", Size: 7, Categories: []int{3030}, DownloadURL: "http://h/getnzb/1"}},
		},
		{
			name:  "guid carrying an apikey is replaced",
			reply: reply{body: `<rss><channel><item><title>T</title><guid>http://h/details/1?apikey=REDACTED</guid><link>http://h/getnzb/1</link></item></channel></rss>`},
			want:  []model.Release{{GUID: derivedGUID("http://h/details/1?apikey=REDACTED"), Title: "T", DownloadURL: "http://h/getnzb/1"}},
		},
		{
			name:    "newznab auth error with HTTP 200",
			reply:   reply{body: fixture(t, "error-apikey.xml")},
			wantErr: &Error{StatusCode: 200, Code: "100", Message: "Incorrect user credentials"},
		},
		{
			name:    "newznab error with HTTP 401",
			reply:   reply{status: 401, body: fixture(t, "error-apikey.xml")},
			wantErr: &Error{StatusCode: 401, Code: "100", Message: "Incorrect user credentials"},
		},
		{
			name:    "HTTP 429 with Retry-After",
			reply:   reply{status: 429, header: map[string]string{"Retry-After": "120"}, body: "slow down"},
			wantErr: &Error{StatusCode: 429, Message: "Too Many Requests", RetryAfter: "120"},
		},
		{
			name:    "HTTP 500",
			reply:   reply{status: 500, body: "<html>stack trace with apikey=" + testKey + "</html>"},
			wantErr: &Error{StatusCode: 500, Message: "Internal Server Error"},
		},
		{
			name:    "malformed XML",
			reply:   reply{body: `<rss><channel><item><title>T</title></channel></rss>`},
			wantErr: &Error{StatusCode: 200},
		},
		{
			name:    "truncated XML",
			reply:   reply{body: `<rss><channel><item><title>T</title>`},
			wantErr: &Error{StatusCode: 200},
		},
		{
			name:    "HTML login page",
			reply:   reply{body: `<!DOCTYPE html><html><body>Login</body></html>`},
			wantErr: &Error{StatusCode: 200},
		},
		{
			name:    "empty body",
			reply:   reply{},
			wantErr: &Error{StatusCode: 200},
		},
		{
			name:    "error description echoing the key is redacted",
			reply:   reply{body: `<error code="101" description="Bad key ` + testKey + `"/>`},
			wantErr: &Error{StatusCode: 200, Code: "101", Message: "Bad key REDACTED"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(serve(tt.reply))
			defer srv.Close()

			got, err := newTestClient(t, srv, "").Search(context.Background(), SearchRequest{Query: "q"})
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("Search: %v", err)
				}
				if got == nil {
					t.Fatal("releases are nil")
				}
				if !reflect.DeepEqual(got, tt.want) {
					t.Errorf("releases =\n%+v\nwant\n%+v", got, tt.want)
				}
				return
			}
			if got != nil {
				t.Errorf("releases = %v, want nil on error", got)
			}
			var herr *Error
			if !errors.As(err, &herr) {
				t.Fatalf("error = %T %v, want *hydra.Error", err, err)
			}
			if herr.StatusCode != tt.wantErr.StatusCode || herr.Code != tt.wantErr.Code || herr.RetryAfter != tt.wantErr.RetryAfter {
				t.Errorf("error = %+v, want %+v", herr, tt.wantErr)
			}
			if tt.wantErr.Message != "" && herr.Message != tt.wantErr.Message {
				t.Errorf("message = %q, want %q", herr.Message, tt.wantErr.Message)
			}
			if herr.Message == "" {
				t.Error("message is empty")
			}
		})
	}
}

func TestSearchAuthErrorIsAuth(t *testing.T) {
	srv := httptest.NewServer(serve(reply{body: fixture(t, "error-apikey.xml")}))
	defer srv.Close()
	_, err := newTestClient(t, srv, "").Search(context.Background(), SearchRequest{})
	var herr *Error
	if !errors.As(err, &herr) || !herr.IsAuth() {
		t.Fatalf("error = %v, want auth *hydra.Error", err)
	}
}

func TestSearchBodyLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<rss><channel>"))
		chunk := []byte(strings.Repeat("<x/>", 1<<14))
		for written := 0; written <= maxBodyBytes; written += len(chunk) {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
		_, _ = w.Write([]byte("</channel></rss>"))
	}))
	defer srv.Close()

	_, err := newTestClient(t, srv, "").Search(context.Background(), SearchRequest{})
	var herr *Error
	if !errors.As(err, &herr) || !strings.Contains(herr.Message, "larger than") {
		t.Fatalf("error = %v, want size-limit *hydra.Error", err)
	}
}

func TestSearchContextTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := newTestClient(t, srv, "").Search(ctx, SearchRequest{Query: "slow"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context.DeadlineExceeded", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("Search took %v despite a 50ms deadline", d)
	}
	if strings.Contains(err.Error(), testKey) || strings.Contains(err.Error(), "apikey") {
		t.Errorf("error leaks the key or URL: %v", err)
	}
}

func TestSearchTimeoutWhileReadingBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<rss><channel>"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := newTestClient(t, srv, "").Search(ctx, SearchRequest{})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context.DeadlineExceeded", err)
	}
}

func TestPing(t *testing.T) {
	tests := []struct {
		name     string
		reply    reply
		wantErr  bool
		wantAuth bool
	}{
		{name: "caps", reply: reply{body: fixture(t, "caps.xml")}},
		{name: "any 200 that is not an error", reply: reply{body: "ok"}},
		{name: "newznab error with HTTP 200", reply: reply{body: fixture(t, "error-apikey.xml")}, wantErr: true, wantAuth: true},
		{name: "HTTP 401", reply: reply{status: 401}, wantErr: true, wantAuth: true},
		{name: "HTTP 503", reply: reply{status: 503, header: map[string]string{"Retry-After": "5"}}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got *http.Request
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r
				serve(tt.reply)(w, r)
			}))
			defer srv.Close()

			err := newTestClient(t, srv, "/hydra").Ping(context.Background())
			if got.URL.Path != "/hydra/api" || got.URL.RawQuery != "t=caps&apikey="+testKey {
				t.Errorf("request = %s?%s", got.URL.Path, got.URL.RawQuery)
			}
			if got.Header.Get("User-Agent") != "rmab-prowlarr-shim" {
				t.Errorf("User-Agent = %q", got.Header.Get("User-Agent"))
			}
			if (err != nil) != tt.wantErr {
				t.Fatalf("Ping error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil {
				return
			}
			var herr *Error
			if !errors.As(err, &herr) {
				t.Fatalf("error = %T, want *hydra.Error", err)
			}
			if herr.IsAuth() != tt.wantAuth {
				t.Errorf("IsAuth = %v, want %v", herr.IsAuth(), tt.wantAuth)
			}
		})
	}
}

// TestErrorsNeverContainAPIKey drives every failure path and checks that no
// Error() string carries the API key, an apikey parameter or a request URL.
func TestErrorsNeverContainAPIKey(t *testing.T) {
	replies := map[string]reply{
		"newznab error":          {body: fixture(t, "error-apikey.xml")},
		"error echoing the key":  {body: `<error code="100" description="key ` + testKey + ` rejected"/>`},
		"429":                    {status: 429, header: map[string]string{"Retry-After": testKey}},
		"500 echoing the key":    {status: 500, body: `<error code="900" description="apikey=` + testKey + `"/>`},
		"error echoing a URL":    {body: `<error code="900" description="failed http://hydra/api?t=search&amp;apikey=` + testKey + ` now"/>`},
		"malformed with the key": {body: "<rss><" + testKey + ">"},
		"wrong root":             {body: "<" + testKey + "/>"},
	}
	for name, r := range replies {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(serve(r))
			defer srv.Close()
			c := newTestClient(t, srv, "")
			_, serr := c.Search(context.Background(), SearchRequest{Query: "x"})
			perr := c.Ping(context.Background())
			for _, err := range []error{serr, perr} {
				if err != nil {
					assertNoSecret(t, err)
				}
			}
			if serr == nil {
				t.Error("Search succeeded, want an error")
			}
		})
	}

	t.Run("connection refused", func(t *testing.T) {
		srv := httptest.NewServer(serve(reply{}))
		c := newTestClient(t, srv, "")
		srv.Close()
		_, err := c.Search(context.Background(), SearchRequest{Query: "x"})
		if err == nil {
			t.Fatal("Search succeeded against a closed server")
		}
		assertNoSecret(t, err)
		if err := c.Ping(context.Background()); err == nil {
			t.Fatal("Ping succeeded against a closed server")
		} else {
			assertNoSecret(t, err)
		}
	})

	t.Run("too many redirects", func(t *testing.T) {
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, srv.URL+"/api?"+r.URL.RawQuery, http.StatusFound)
		}))
		defer srv.Close()
		_, err := newTestClient(t, srv, "").Search(context.Background(), SearchRequest{})
		if err == nil {
			t.Fatal("Search succeeded")
		}
		assertNoSecret(t, err)
	})
}

func assertNoSecret(t *testing.T, err error) {
	t.Helper()
	msg := err.Error()
	for _, bad := range []string{testKey, url.QueryEscape(testKey), "http://", "https://"} {
		if strings.Contains(msg, bad) {
			t.Errorf("error %q contains %q", msg, bad)
		}
	}
}

func TestParseDate(t *testing.T) {
	tests := []struct {
		in   string
		want string // RFC 3339, "" = not parsed
	}{
		{"Tue, 01 Sep 2026 12:34:56 +0200", "2026-09-01T10:34:56Z"},
		{"Tue, 01 Sep 2026 12:34:56 -0000", "2026-09-01T12:34:56Z"},
		{"Tue, 01 Sep 2026 12:34:56 GMT", "2026-09-01T12:34:56Z"},
		{"Tue, 01 Sep 2026 12:34:56 UTC", "2026-09-01T12:34:56Z"},
		{"Tue, 1 Sep 2026 12:34:56 +0000", "2026-09-01T12:34:56Z"},
		{"01 Sep 2026 12:34:56 +0000", "2026-09-01T12:34:56Z"},
		{"2026-09-01T12:34:56+02:00", "2026-09-01T10:34:56Z"},
		{"  Tue, 01 Sep 2026 12:34:56 +0000\n", "2026-09-01T12:34:56Z"},
		{"", ""},
		{"yesterday", ""},
	}
	for _, tt := range tests {
		got, ok := parseDate(tt.in)
		if tt.want == "" {
			if ok {
				t.Errorf("parseDate(%q) = %v, want failure", tt.in, got)
			}
			continue
		}
		if !ok || !got.Equal(date(tt.want)) || got.Location() != time.UTC {
			t.Errorf("parseDate(%q) = %v, %v; want %s", tt.in, got, ok, tt.want)
		}
	}
}

// TestRealFixture checks a response recorded from a real NZBHydra2
// (testdata/search-audiobook.xml, API key replaced with REDACTED).
func TestRealFixture(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("testdata", "search-audiobook.xml"))
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("testdata/search-audiobook.xml not recorded yet")
	}
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(serve(reply{body: string(body)}))
	defer srv.Close()

	got, err := newTestClient(t, srv, "").Search(context.Background(), SearchRequest{Query: "book", Categories: []int{3030}})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(got) != 70 {
		t.Fatalf("parsed %d releases, want 70", len(got))
	}
	// Recorded from NZBHydra2 (Nov 2026): no grabs attr, category 3130 only,
	// usenetdate and an indexer "info" URL (with the indexer's key) per item.
	first := model.Release{
		GUID:          "7268589650717752688",
		Title:         "J.K. Rowling-(Hoerbuch Mit Voller Besetzung 01)-Harry Potter Und Der Stein Der Weisen-ABOOK-WEB-DE-2026-SPOKEN",
		Size:          617250020,
		PublishDate:   date("2026-11-14T12:13:40Z"),
		Categories:    []int{3130},
		InfoURL:       "https://treasure-maps.com/details/c992c02b66dcb18dfd9f885926502fea#comments",
		DownloadURL:   "https://hydra.example.org/getnzb/api/7268589650717752688?apikey=REDACTED",
		SourceIndexer: "Treasure Maps",
	}
	if !reflect.DeepEqual(got[0], first) {
		t.Errorf("first release =\n%+v\nwant\n%+v", got[0], first)
	}
	guids := map[string]bool{}
	for i, r := range got {
		if r.Title == "" || r.GUID == "" || r.DownloadURL == "" {
			t.Errorf("release %d lacks title, guid or link: %+v", i, r)
		}
		if guids[r.GUID] {
			t.Errorf("release %d: duplicate guid %q", i, r.GUID)
		}
		guids[r.GUID] = true
		if containsAPIKey(r.InfoURL) || containsAPIKey(r.GUID) {
			t.Errorf("release %d publishes an apikey: %+v", i, r)
		}
		if r.Size <= 0 {
			t.Errorf("release %d: no size", i)
		}
		if r.PublishDate.IsZero() {
			t.Errorf("release %d: no publish date", i)
		}
		if len(r.Categories) == 0 {
			t.Errorf("release %d: no categories", i)
		}
		if r.SourceIndexer == "" {
			t.Errorf("release %d: no hydraIndexerName", i)
		}
		if !strings.Contains(r.DownloadURL, "/getnzb/api/") {
			t.Errorf("release %d: link %q is not a /getnzb/api/ link", i, r.DownloadURL)
		}
		if strings.Contains(r.DownloadURL, testKey) {
			t.Errorf("release %d: fixture contains a real-looking key", i)
		}
	}
}
