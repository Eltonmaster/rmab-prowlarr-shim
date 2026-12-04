package server

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testKey = "0123456789abcdef0123"

type fakeAPI struct{ called string }

func (f *fakeAPI) Health(w http.ResponseWriter, r *http.Request) { f.called = "health" }
func (f *fakeAPI) SystemStatus(w http.ResponseWriter, r *http.Request) {
	f.called = "status"
}
func (f *fakeAPI) Indexers(w http.ResponseWriter, r *http.Request) { f.called = "indexers" }
func (f *fakeAPI) Search(w http.ResponseWriter, r *http.Request)   { f.called = "search" }
func (f *fakeAPI) RSS(w http.ResponseWriter, r *http.Request)      { f.called = "rss" }

func newTestServer(logs io.Writer) (http.Handler, *fakeAPI, *string) {
	api := &fakeAPI{}
	downloaded := new(string)
	h := New(Deps{
		APIKey: testKey,
		API:    api,
		Download: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			*downloaded = r.URL.Query().Get("link")
		}),
		Logger: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	return h, api, downloaded
}

func do(h http.Handler, target string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRoutesReachHandlers(t *testing.T) {
	h, api, downloaded := newTestServer(io.Discard)
	auth := map[string]string{"X-Api-Key": testKey}
	for target, want := range map[string]string{
		"/api/v1/health":                         "health",
		"/api/v1/system/status":                  "status",
		"/api/v1/indexer":                        "indexers",
		"/api/v1/search?query=x&categories=3030": "search",
		"/1/api?t=search&cat=3030":               "rss",
	} {
		api.called = ""
		if rec := do(h, target, auth); rec.Code != http.StatusOK || api.called != want {
			t.Errorf("%s: status %d, called %q, want %q", target, rec.Code, api.called, want)
		}
	}
	if rec := do(h, "/1/download?link=tok&apikey="+testKey, nil); rec.Code != http.StatusOK || *downloaded != "tok" {
		t.Errorf("download via apikey param: status %d, link %q", rec.Code, *downloaded)
	}
}

func TestAuth(t *testing.T) {
	h, api, _ := newTestServer(io.Discard)
	for name, header := range map[string]map[string]string{
		"missing": nil,
		"wrong":   {"X-Api-Key": "nope"},
	} {
		api.called = ""
		rec := do(h, "/api/v1/search?query=x", header)
		if rec.Code != http.StatusUnauthorized || api.called != "" {
			t.Errorf("%s key: status %d, called %q", name, rec.Code, api.called)
		}
	}
	if rec := do(h, "/ping", nil); rec.Code != http.StatusOK || rec.Body.String() != "ok" {
		t.Errorf("/ping: status %d body %q", rec.Code, rec.Body.String())
	}
}

func TestUnknownIndexerAndRoutes(t *testing.T) {
	h, api, _ := newTestServer(io.Discard)
	auth := map[string]string{"X-Api-Key": testKey}
	for _, target := range []string{"/2/api?t=search", "/2/download?link=x", "/abc/api", "/api/v1/nope", "/"} {
		api.called = ""
		if rec := do(h, target, auth); rec.Code != http.StatusNotFound || api.called != "" {
			t.Errorf("%s: status %d, called %q", target, rec.Code, api.called)
		}
	}
}

func TestLogsNeverContainQuery(t *testing.T) {
	var logs bytes.Buffer
	h, _, _ := newTestServer(&logs)
	do(h, "/1/download?link=tok&apikey="+testKey, nil)
	if strings.Contains(logs.String(), testKey) || strings.Contains(logs.String(), "tok") {
		t.Errorf("log leaked query: %s", logs.String())
	}
	if !strings.Contains(logs.String(), "/1/download") {
		t.Errorf("log missing path: %s", logs.String())
	}
}
