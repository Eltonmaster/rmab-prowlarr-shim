package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/hydra"
	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/model"
)

const hydraKey = "hydrasecretkey123"

// fakeHydra is a hydra.Searcher that records its calls.
type fakeHydra struct {
	releases []model.Release
	err      error
	pingErr  error

	searches    []hydra.SearchRequest
	pings       int
	deadline    time.Duration // remaining time on the last call's context
	hadDeadline bool
}

func (f *fakeHydra) Search(ctx context.Context, req hydra.SearchRequest) ([]model.Release, error) {
	f.searches = append(f.searches, req)
	f.noteDeadline(ctx)
	return f.releases, f.err
}

func (f *fakeHydra) Ping(ctx context.Context) error {
	f.pings++
	f.noteDeadline(ctx)
	return f.pingErr
}

func (f *fakeHydra) noteDeadline(ctx context.Context) {
	d, ok := ctx.Deadline()
	f.hadDeadline = ok
	if ok {
		f.deadline = time.Until(d)
	}
}

// fakeLinks encodes a Hydra link as "tok-" + its path's last segment, and
// fails for links containing "unencodable".
type fakeLinks struct{}

func (fakeLinks) Encode(link string) (string, error) {
	if strings.Contains(link, "unencodable") {
		return "", fmt.Errorf("cannot encode %s", link)
	}
	u, err := url.Parse(link)
	if err != nil {
		return "", err
	}
	return "tok-" + u.Path[strings.LastIndex(u.Path, "/")+1:], nil
}

var pubDate = time.Date(2026, 9, 1, 12, 30, 0, 0, time.FixedZone("CEST", 2*3600))

func release(id, title string) model.Release {
	return model.Release{
		GUID:          "guid-" + id,
		Title:         title,
		Size:          123456,
		PublishDate:   pubDate,
		Categories:    []int{3030},
		InfoURL:       "http://hydra:5076/details/" + id,
		DownloadURL:   "http://hydra:5076/getnzb/api/" + id + "?apikey=" + hydraKey,
		SourceIndexer: "NZBgeek",
		Grabs:         5,
	}
}

type testEnv struct {
	hydra *fakeHydra
	h     *Handler
	logs  *bytes.Buffer
}

func newEnv(t *testing.T, fh *fakeHydra, publicURL string) testEnv {
	t.Helper()
	if fh == nil {
		fh = &fakeHydra{}
	}
	var pub *url.URL
	if publicURL != "" {
		var err error
		if pub, err = url.Parse(publicURL); err != nil {
			t.Fatal(err)
		}
	}
	logs := &bytes.Buffer{}
	h := New(Options{
		Hydra:         fh,
		Links:         fakeLinks{},
		IndexerName:   "NZBHydra2",
		PublicURL:     pub,
		SearchTimeout: 150 * time.Second,
		Logger:        slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	return testEnv{hydra: fh, h: h, logs: logs}
}

func serve(handler http.HandlerFunc, target string, configure ...func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for _, c := range configure {
		c(req)
	}
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func assertNoSecrets(t *testing.T, where, s string) {
	t.Helper()
	for _, secret := range []string{hydraKey, "apikey", "getnzb"} {
		if strings.Contains(s, secret) {
			t.Errorf("%s contains %q: %s", where, secret, s)
		}
	}
}

func messageOf(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Message *string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Message == nil {
		t.Fatalf("body %q is not {\"message\": ...}: %v", rec.Body.String(), err)
	}
	return *body.Message
}

// hydraErrors are the failure cases shared by all handlers that call Hydra.
var hydraErrors = []struct {
	name       string
	err        error
	wantStatus int // for search and RSS; Indexers always answers 502
	wantMsg    string
}{
	{"deadline", context.DeadlineExceeded, http.StatusGatewayTimeout, "NZBHydra2 did not answer in time"},
	{"wrapped url timeout", &url.Error{Op: "Get", URL: "http://hydra:5076/api?t=search&apikey=" + hydraKey, Err: context.DeadlineExceeded}, http.StatusGatewayTimeout, "NZBHydra2 did not answer in time"},
	{"auth code", &hydra.Error{StatusCode: 200, Code: "100", Message: "Incorrect user credentials"}, http.StatusBadGateway, "NZBHydra2 rejected the API key"},
	{"auth status", fmt.Errorf("search: %w", &hydra.Error{StatusCode: 401, Message: "Unauthorized"}), http.StatusBadGateway, "NZBHydra2 rejected the API key"},
	{"hydra error", &hydra.Error{StatusCode: 200, Code: "900", Message: "Unknown error"}, http.StatusBadGateway, "NZBHydra2 error: Unknown error"},
	{"connection refused", &url.Error{Op: "Get", URL: "http://hydra:5076/api?apikey=" + hydraKey, Err: errors.New("connection refused")}, http.StatusBadGateway, "NZBHydra2 request failed"},
}

func TestSystemStatus(t *testing.T) {
	env := newEnv(t, nil, "")
	rec := serve(env.h.SystemStatus, "/api/v1/system/status")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != jsonContentType {
		t.Errorf("Content-Type %q", ct)
	}
	if env.hydra.pings != 0 || len(env.hydra.searches) != 0 {
		t.Errorf("system status called Hydra (pings %d, searches %d)", env.hydra.pings, len(env.hydra.searches))
	}
	want := `{"appName":"Prowlarr","instanceName":"NZBHydra2","version":"1.0.0-shim"}`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body\n got %s\nwant %s", got, want)
	}
}

func TestIndexers(t *testing.T) {
	env := newEnv(t, nil, "")
	rec := serve(env.h.Indexers, "/api/v1/indexer")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != jsonContentType {
		t.Errorf("Content-Type %q", ct)
	}
	if env.hydra.pings != 1 {
		t.Errorf("pings = %d, want 1", env.hydra.pings)
	}
	if !env.hydra.hadDeadline || env.hydra.deadline > pingTimeout || env.hydra.deadline < pingTimeout-time.Second {
		t.Errorf("ping deadline %v (set %v), want about %v", env.hydra.deadline, env.hydra.hadDeadline, pingTimeout)
	}
	want := `[{"id":1,"name":"NZBHydra2","enable":true,"protocol":"usenet","priority":25,"privacy":"private",` +
		`"capabilities":{"supportsRss":true,"categories":[{"id":3000,"name":"Audio"},{"id":3030,"name":"Audio/Audiobook"},` +
		`{"id":7000,"name":"Books"},{"id":7020,"name":"Books/EBook"}]},"fields":[]}]`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body\n got %s\nwant %s", got, want)
	}
}

func TestIndexersHydraErrors(t *testing.T) {
	for _, tc := range hydraErrors {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t, &fakeHydra{pingErr: tc.err}, "")
			rec := serve(env.h.Indexers, "/api/v1/indexer")
			if rec.Code != http.StatusBadGateway {
				t.Errorf("status %d, want 502", rec.Code)
			}
			if got := messageOf(t, rec); got != tc.wantMsg {
				t.Errorf("message %q, want %q", got, tc.wantMsg)
			}
			assertNoSecrets(t, "body", rec.Body.String())
			assertNoSecrets(t, "log", env.logs.String())
		})
	}
}

func TestSearchRequestParsing(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		wantCalled bool
		want       hydra.SearchRequest
	}{
		{
			name:       "rmab search",
			query:      "query=Project+Hail+Mary&type=search&limit=100&extended=1&categories=3030&categories=7020",
			wantCalled: true,
			want:       hydra.SearchRequest{Query: "Project Hail Mary", Categories: []int{3030, 7020}, Limit: 100},
		},
		{
			name:       "comma categories",
			query:      "query=x&categories=3030,7020",
			wantCalled: true,
			want:       hydra.SearchRequest{Query: "x", Categories: []int{3030, 7020}},
		},
		{
			name:       "indexerIds includes 1",
			query:      "query=x&indexerIds=7&indexerIds=1&categories=3030",
			wantCalled: true,
			want:       hydra.SearchRequest{Query: "x", Categories: []int{3030}},
		},
		{
			name:       "no categories, no limit",
			query:      "query=x",
			wantCalled: true,
			want:       hydra.SearchRequest{Query: "x"},
		},
		{name: "indexerIds excludes 1", query: "query=x&indexerIds=2&indexerIds=3"},
		{name: "empty indexerIds", query: "query=x&indexerIds="},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t, &fakeHydra{releases: []model.Release{release("1", "A")}}, "")
			rec := serve(env.h.Search, "/api/v1/search?"+tc.query)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d, body %s", rec.Code, rec.Body)
			}
			if !tc.wantCalled {
				if len(env.hydra.searches) != 0 {
					t.Errorf("Hydra was called: %+v", env.hydra.searches)
				}
				if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
					t.Errorf("body %s, want []", got)
				}
				return
			}
			if len(env.hydra.searches) != 1 {
				t.Fatalf("searches = %d, want 1", len(env.hydra.searches))
			}
			if got := env.hydra.searches[0]; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("request %+v, want %+v", got, tc.want)
			}
			if !env.hydra.hadDeadline || env.hydra.deadline > 150*time.Second || env.hydra.deadline < 149*time.Second {
				t.Errorf("search deadline %v, want about 150s", env.hydra.deadline)
			}
		})
	}
}

func TestBadParameters(t *testing.T) {
	tests := []struct {
		name    string
		handler func(*Handler) http.HandlerFunc
		target  string
		wantMsg string
	}{
		{"search category", func(h *Handler) http.HandlerFunc { return h.Search }, "/api/v1/search?query=x&categories=audio", "invalid categories"},
		{"search indexerIds", func(h *Handler) http.HandlerFunc { return h.Search }, "/api/v1/search?query=x&indexerIds=one", "invalid indexerIds"},
		{"search limit", func(h *Handler) http.HandlerFunc { return h.Search }, "/api/v1/search?query=x&limit=-1", "invalid limit"},
		{"rss cat", func(h *Handler) http.HandlerFunc { return h.RSS }, "/1/api?t=search&cat=3030,x", "invalid cat"},
		{"rss limit", func(h *Handler) http.HandlerFunc { return h.RSS }, "/1/api?t=search&limit=many", "invalid limit"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t, nil, "")
			rec := serve(tc.handler(env.h), tc.target)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status %d, want 400", rec.Code)
			}
			if got := messageOf(t, rec); got != tc.wantMsg {
				t.Errorf("message %q, want %q", got, tc.wantMsg)
			}
			if len(env.hydra.searches) != 0 {
				t.Error("Hydra was called")
			}
		})
	}
}

// TestSearchJSONShape pins the field names and values RMAB's
// ProwlarrSearchResult reads.
func TestSearchJSONShape(t *testing.T) {
	noInfo := release("2", "No Info")
	noInfo.InfoURL = ""
	noInfo.SourceIndexer = ""
	noInfo.Categories = nil
	noInfo.Grabs = 0

	env := newEnv(t, &fakeHydra{releases: []model.Release{release("1", "Project Hail Mary"), noInfo}}, "http://shim:9696")
	rec := serve(env.h.Search, "/api/v1/search?query=x&categories=3030")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != jsonContentType {
		t.Errorf("Content-Type %q", ct)
	}
	var got []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d results, want 2", len(got))
	}

	want := map[string]any{
		"guid":         "guid-1",
		"indexerId":    float64(1),
		"indexer":      "NZBgeek",
		"title":        "Project Hail Mary",
		"size":         float64(123456),
		"publishDate":  "2026-09-01T10:30:00Z",
		"protocol":     "usenet",
		"downloadUrl":  "http://shim:9696/1/download?link=tok-1&file=Project+Hail+Mary.nzb",
		"infoUrl":      "http://hydra:5076/details/1",
		"grabs":        float64(5),
		"categories":   []any{map[string]any{"id": float64(3030), "name": "Audio/Audiobook"}},
		"indexerFlags": []any{},
	}
	if !reflect.DeepEqual(got[0], want) {
		t.Errorf("result\n got %#v\nwant %#v", got[0], want)
	}

	second := got[1]
	if _, ok := second["infoUrl"]; ok {
		t.Errorf("infoUrl present although empty: %v", second["infoUrl"])
	}
	if second["indexer"] != "NZBHydra2" {
		t.Errorf("indexer %v, want fallback NZBHydra2", second["indexer"])
	}
	if cats, ok := second["categories"].([]any); !ok || len(cats) != 0 {
		t.Errorf("categories %#v, want []", second["categories"])
	}
	var keys []string
	for k := range second {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	wantKeys := []string{"categories", "downloadUrl", "grabs", "guid", "indexer", "indexerFlags", "indexerId", "protocol", "publishDate", "size", "title"}
	if !reflect.DeepEqual(keys, wantKeys) {
		t.Errorf("keys %v, want %v", keys, wantKeys)
	}
	assertNoSecrets(t, "body", rec.Body.String())
}

func TestSearchEmptyAndSkipped(t *testing.T) {
	tests := []struct {
		name      string
		releases  []model.Release
		wantTitle []string
	}{
		{name: "nil from hydra", releases: nil},
		{name: "empty from hydra", releases: []model.Release{}},
		{
			name: "unencodable and linkless skipped",
			releases: []model.Release{
				release("unencodable", "Bad"),
				{GUID: "g", Title: "No Link"},
				release("3", "Good"),
			},
			wantTitle: []string{"Good"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t, &fakeHydra{releases: tc.releases}, "")
			rec := serve(env.h.Search, "/api/v1/search?query=x")
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			if len(tc.wantTitle) == 0 && strings.TrimSpace(rec.Body.String()) != "[]" {
				t.Errorf("body %s, want [] (never null)", rec.Body)
			}
			var got []searchResult
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			var titles []string
			for _, r := range got {
				titles = append(titles, r.Title)
			}
			if !reflect.DeepEqual(titles, tc.wantTitle) {
				t.Errorf("titles %v, want %v", titles, tc.wantTitle)
			}
			assertNoSecrets(t, "log", env.logs.String())
		})
	}
}

func TestSearchHydraErrors(t *testing.T) {
	for _, tc := range hydraErrors {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t, &fakeHydra{err: tc.err}, "")
			rec := serve(env.h.Search, "/api/v1/search?query=x")
			if rec.Code != tc.wantStatus {
				t.Errorf("status %d, want %d", rec.Code, tc.wantStatus)
			}
			if got := messageOf(t, rec); got != tc.wantMsg {
				t.Errorf("message %q, want %q", got, tc.wantMsg)
			}
			assertNoSecrets(t, "body", rec.Body.String())
			assertNoSecrets(t, "log", env.logs.String())
		})
	}
}

var downloadLinkRE = regexp.MustCompile(`^https?://[^/]+/1/download\?link=[^&]+&file=.+\.nzb$`)

// TestDownloadLinks covers the link base and the escaping of titles: every
// link must match what RMAB accepts and end in ".nzb".
func TestDownloadLinks(t *testing.T) {
	tests := []struct {
		name      string
		publicURL string
		host      string
		tls       bool
		title     string
		want      string
	}{
		{"host derived", "", "shim.local:9696", false, "Plain", "http://shim.local:9696/1/download?link=tok-1&file=Plain.nzb"},
		{"host derived tls", "", "shim.example", true, "Plain", "https://shim.example/1/download?link=tok-1&file=Plain.nzb"},
		{"public url wins", "https://books.example", "ignored:1", false, "Plain", "https://books.example/1/download?link=tok-1&file=Plain.nzb"},
		{"public url trailing slash", "http://shim:9696/", "ignored", false, "Plain", "http://shim:9696/1/download?link=tok-1&file=Plain.nzb"},
		{"spaces", "http://shim:9696", "", false, "Andy Weir - Project Hail Mary", "http://shim:9696/1/download?link=tok-1&file=Andy+Weir+-+Project+Hail+Mary.nzb"},
		{"query metacharacters", "http://shim:9696", "", false, "A&B=C?#%+/D", "http://shim:9696/1/download?link=tok-1&file=A%26B%3DC%3F%23%25%2B%2FD.nzb"},
		{"unicode", "http://shim:9696", "", false, "Märchen – Ö", "http://shim:9696/1/download?link=tok-1&file=M%C3%A4rchen+%E2%80%93+%C3%96.nzb"},
		{"already .nzb", "http://shim:9696", "", false, "Book.NZB", "http://shim:9696/1/download?link=tok-1&file=Book.nzb"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t, &fakeHydra{releases: []model.Release{release("1", tc.title)}}, tc.publicURL)
			configure := func(r *http.Request) {
				r.Host = tc.host
				if tc.tls {
					r.TLS = &tls.ConnectionState{}
				}
			}

			rec := serve(env.h.Search, "/api/v1/search?query=x", configure)
			var results []searchResult
			if err := json.Unmarshal(rec.Body.Bytes(), &results); err != nil || len(results) != 1 {
				t.Fatalf("search body %s: %v", rec.Body, err)
			}
			rss := parseFeed(t, serve(env.h.RSS, "/1/api?t=search", configure))
			if len(rss.Channel.Items) != 1 {
				t.Fatalf("rss items %d, want 1", len(rss.Channel.Items))
			}
			item := rss.Channel.Items[0]

			for where, link := range map[string]string{
				"search downloadUrl": results[0].DownloadURL,
				"rss link":           item.Link,
				"rss enclosure":      item.Enclosure.URL,
			} {
				if link != tc.want {
					t.Errorf("%s = %q, want %q", where, link, tc.want)
				}
				if !downloadLinkRE.MatchString(link) || !strings.HasSuffix(link, ".nzb") {
					t.Errorf("%s %q does not match %s", where, link, downloadLinkRE)
				}
				u, err := url.Parse(link)
				if err != nil {
					t.Fatalf("%s: %v", where, err)
				}
				if got := u.Query().Get("file"); got != nzbBaseName(tc.title)+".nzb" {
					t.Errorf("%s file param decodes to %q", where, got)
				}
				if u.Query().Get("link") != "tok-1" || u.Query().Has("apikey") {
					t.Errorf("%s has wrong parameters: %v", where, u.Query())
				}
			}
		})
	}
}

func TestDownloadLinkEmptyTitle(t *testing.T) {
	link := downloadLink("http://shim", "tok", "  ")
	if link != "http://shim/1/download?link=tok&file=release.nzb" || !downloadLinkRE.MatchString(link) {
		t.Errorf("link %q", link)
	}
}

func TestCategoryName(t *testing.T) {
	tests := map[int]string{3030: "Audio/Audiobook", 7020: "Books/EBook", 3090: "Audio", 100042: "100042", 0: "0"}
	for id, want := range tests {
		if got := categoryName(id); got != want {
			t.Errorf("categoryName(%d) = %q, want %q", id, got, want)
		}
	}
}
