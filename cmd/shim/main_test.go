package main

import (
	"encoding/json"
	"encoding/xml"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/config"
)

const (
	shimKey  = "shim-key-0123456789abcdef"
	hydraKey = "hydra-secret-key-42"
	nzbBody  = `<?xml version="1.0" encoding="UTF-8"?><nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"><file subject="x"/></nzb>`
)

// fakeHydra serves the recorded search response (with the fake's own address
// and a real-looking key put back in), t=caps, and NZB downloads.
type fakeHydra struct {
	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	searches []url.Values
	grabs    []string
}

func newFakeHydra(t *testing.T) *fakeHydra {
	t.Helper()
	recorded, err := os.ReadFile("../../internal/hydra/testdata/search-audiobook.xml")
	if err != nil {
		t.Fatal(err)
	}
	caps, err := os.ReadFile("../../internal/hydra/testdata/caps.xml")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeHydra{t: t}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("apikey") != hydraKey {
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<error code="100" description="Incorrect user credentials"/>`)
			return
		}
		switch {
		case r.URL.Path == "/api" && q.Get("t") == "caps":
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write(caps)
		case r.URL.Path == "/api" && q.Get("t") == "search":
			f.mu.Lock()
			f.searches = append(f.searches, q)
			f.mu.Unlock()
			body := strings.ReplaceAll(string(recorded), "https://hydra.example.org", f.srv.URL)
			body = strings.ReplaceAll(body, "REDACTED", hydraKey)
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = io.WriteString(w, body)
		case strings.HasPrefix(r.URL.Path, "/getnzb/api/"):
			f.mu.Lock()
			f.grabs = append(f.grabs, r.URL.Path)
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/x-nzb")
			_, _ = io.WriteString(w, nzbBody)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func newShim(t *testing.T, hydraURL string, extra map[string]string) *httptest.Server {
	t.Helper()
	env := map[string]string{
		"SHIM_API_KEY":  shimKey,
		"HYDRA_URL":     hydraURL,
		"HYDRA_API_KEY": hydraKey,
	}
	for k, v := range extra {
		env[k] = v
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := httptest.NewServer(newHandler(cfg, &http.Client{}, logger))
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, rawURL string, withKey bool) (int, http.Header, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, rawURL, nil)
	if withKey {
		req.Header.Set("X-Api-Key", shimKey)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(body)
}

// RMAB's checks: download-selection-guard.ts accepts `/<digits>/download` with a
// non-empty link; prowlarr.service.ts treats a URL ending in .nzb as Usenet.
var rmabLink = regexp.MustCompile(`^http://[^/]+/1/download\?link=[^&]+&file=[^&]+\.nzb$`)

func TestEndToEndLikeReadMeABook(t *testing.T) {
	hydra := newFakeHydra(t)
	shim := newShim(t, hydra.srv.URL, map[string]string{"SHIM_RSS_CATEGORIES": "3130"})

	// Health and connection test.
	if code, _, body := get(t, shim.URL+"/api/v1/health", true); code != 200 || strings.TrimSpace(body) != "[]" {
		t.Fatalf("health: %d %s", code, body)
	}
	// Narratarr's "Test" button asks for system/status before the indexer list.
	if code, _, body := get(t, shim.URL+"/api/v1/system/status", true); code != 200 || !strings.Contains(body, `"version":`) {
		t.Fatalf("system status: %d %s", code, body)
	}
	code, _, body := get(t, shim.URL+"/api/v1/indexer", true)
	var indexers []struct {
		ID       int    `json:"id"`
		Name     string `json:"name"`
		Protocol string `json:"protocol"`
	}
	if err := json.Unmarshal([]byte(body), &indexers); code != 200 || err != nil || len(indexers) != 1 || indexers[0].ID != 1 || indexers[0].Protocol != "usenet" {
		t.Fatalf("indexer: %d %s (%v)", code, body, err)
	}

	// Search exactly as prowlarr.service.ts sends it.
	code, _, body = get(t, shim.URL+"/api/v1/search?query=harry+potter&type=search&limit=100&extended=1&categories=3030&categories=3130&indexerIds=1", true)
	if code != 200 {
		t.Fatalf("search: %d %s", code, body)
	}
	if strings.Contains(body, hydraKey) {
		t.Fatal("search response leaks a key")
	}
	var results []struct {
		GUID        string `json:"guid"`
		IndexerID   int    `json:"indexerId"`
		Indexer     string `json:"indexer"`
		Title       string `json:"title"`
		Size        int64  `json:"size"`
		PublishDate string `json:"publishDate"`
		Protocol    string `json:"protocol"`
		DownloadURL string `json:"downloadUrl"`
	}
	if err := json.Unmarshal([]byte(body), &results); err != nil || len(results) == 0 {
		t.Fatalf("search results: %v, %d results", err, len(results))
	}
	for _, r := range results {
		if !rmabLink.MatchString(r.DownloadURL) || r.IndexerID != 1 || r.Protocol != "usenet" ||
			r.GUID == "" || r.Title == "" || r.Size <= 0 || strings.HasPrefix(r.PublishDate, "0001") {
			t.Fatalf("bad result: %+v", r)
		}
	}
	hydra.mu.Lock()
	sq := hydra.searches[len(hydra.searches)-1]
	hydra.mu.Unlock()
	if sq.Get("q") != "harry potter" || sq.Get("cat") != "3030,3130" {
		t.Errorf("hydra search params: q=%q cat=%q", sq.Get("q"), sq.Get("cat"))
	}

	// Grab: RMAB appends its key as a query parameter to the proxy link.
	code, hdr, body := get(t, results[0].DownloadURL+"&apikey="+shimKey, false)
	if code != 200 || body != nzbBody || !strings.HasPrefix(hdr.Get("Content-Type"), "application/x-nzb") {
		t.Fatalf("download: %d %q %q", code, hdr.Get("Content-Type"), body)
	}
	hydra.mu.Lock()
	grabs := append([]string(nil), hydra.grabs...)
	hydra.mu.Unlock()
	if len(grabs) != 1 || !strings.HasPrefix(grabs[0], "/getnzb/api/") {
		t.Errorf("hydra grabs: %v", grabs)
	}

	// RSS as monitor-rss-feeds.processor.ts requests it (cat=3030 hardcoded).
	code, hdr, body = get(t, shim.URL+"/1/api?t=search&cat=3030&limit=100&extended=1&apikey="+shimKey, false)
	if code != 200 || !strings.HasPrefix(hdr.Get("Content-Type"), "application/rss+xml") || strings.Contains(body, hydraKey) {
		t.Fatalf("rss: %d %q", code, hdr.Get("Content-Type"))
	}
	var feed struct {
		Items []struct {
			Title   string `xml:"title"`
			Link    string `xml:"link"`
			Indexer struct {
				ID   string `xml:"id,attr"`
				Name string `xml:",chardata"`
			} `xml:"prowlarrindexer"`
		} `xml:"channel>item"`
	}
	if err := xml.Unmarshal([]byte(body), &feed); err != nil || len(feed.Items) == 0 {
		t.Fatalf("rss parse: %v, %d items", err, len(feed.Items))
	}
	for _, it := range feed.Items {
		if !rmabLink.MatchString(it.Link) || it.Indexer.ID != "1" || it.Indexer.Name == "" {
			t.Fatalf("bad rss item: %+v", it)
		}
	}
	hydra.mu.Lock()
	rq := hydra.searches[len(hydra.searches)-1]
	hydra.mu.Unlock()
	if rq.Has("q") || rq.Get("cat") != "3130" {
		t.Errorf("rss hydra params: q present=%v cat=%q (want SHIM_RSS_CATEGORIES 3130)", rq.Has("q"), rq.Get("cat"))
	}
}

func TestEndToEndRejections(t *testing.T) {
	hydra := newFakeHydra(t)
	shim := newShim(t, hydra.srv.URL, nil)

	if code, _, _ := get(t, shim.URL+"/api/v1/search?query=x", false); code != http.StatusUnauthorized {
		t.Errorf("no key: %d", code)
	}
	forged := shim.URL + "/1/download?link=" + url.QueryEscape("L2V2aWw.AAAA") + "&file=x.nzb"
	if code, _, _ := get(t, forged, true); code != http.StatusBadRequest {
		t.Errorf("forged link: %d", code)
	}
	if len(hydra.grabs) != 0 {
		t.Errorf("forged link reached Hydra: %v", hydra.grabs)
	}

	// Wrong Hydra key: RMAB's connection test must fail with 502.
	bad := newShim(t, hydra.srv.URL, map[string]string{"HYDRA_API_KEY": "wrong"})
	if code, _, body := get(t, bad.URL+"/api/v1/indexer", true); code != http.StatusBadGateway || !strings.Contains(body, "API key") {
		t.Errorf("wrong hydra key: %d %s", code, body)
	}
}
