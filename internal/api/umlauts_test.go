package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/hydra"
	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/model"
)

// queryHydra answers each query with its own releases or error. It is safe
// for the concurrent searches of an umlaut query.
type queryHydra struct {
	releases map[string][]model.Release
	errs     map[string]error

	mu       sync.Mutex
	searches []hydra.SearchRequest
}

func (f *queryHydra) Search(ctx context.Context, req hydra.SearchRequest) ([]model.Release, error) {
	f.mu.Lock()
	f.searches = append(f.searches, req)
	f.mu.Unlock()
	return f.releases[req.Query], f.errs[req.Query]
}

func (f *queryHydra) Ping(ctx context.Context) error { return nil }

func newQueryEnv(fh *queryHydra) (*Handler, *bytes.Buffer) {
	logs := &bytes.Buffer{}
	return New(Options{
		Hydra:         fh,
		Links:         fakeLinks{},
		IndexerName:   "NZBHydra2",
		SearchTimeout: 150 * time.Second,
		Logger:        slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}), logs
}

func titlesOf(t *testing.T, body []byte) []string {
	t.Helper()
	var results []struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal(body, &results); err != nil {
		t.Fatalf("decoding %s: %v", body, err)
	}
	titles := make([]string, 0, len(results))
	for _, r := range results {
		titles = append(titles, r.Title)
	}
	return titles
}

func TestSpelledOut(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		changed  bool
	}{
		{"Tödliche Spiele Suzanne Collins", "Toedliche Spiele Suzanne Collins", true},
		{"Ärger über Öl", "Aerger ueber Oel", true},
		{"Die Straße", "Die Strasse", true},
		{"Hunger Games", "Hunger Games", false},
		{"Toedliche Spiele", "Toedliche Spiele", false},
		{"Café crème", "Café crème", false}, // only German umlauts and ß
		{"", "", false},
	} {
		got, changed := spelledOut(tc.in)
		if got != tc.want || changed != tc.changed {
			t.Errorf("spelledOut(%q) = %q, %v; want %q, %v", tc.in, got, changed, tc.want, tc.changed)
		}
	}
}

func TestSearchUmlautsAlsoSearchesSpelledOut(t *testing.T) {
	fh := &queryHydra{releases: map[string][]model.Release{
		"Tödliche Spiele Suzanne Collins": {release("1", "Der Vampir 12 - Tödliche Spiele"), release("2", "Shared")},
		"Toedliche Spiele Suzanne Collins": {
			release("2", "Shared"),
			release("3", "Suzanne Collins - Die Tribute von Panem 1 Toedliche Spiele"),
		},
	}}
	h, _ := newQueryEnv(fh)
	rec := serve(h.Search, "/api/v1/search?query="+url.QueryEscape("Tödliche Spiele Suzanne Collins")+
		"&type=search&limit=100&categories=3130")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}

	want := []string{"Der Vampir 12 - Tödliche Spiele", "Shared", "Suzanne Collins - Die Tribute von Panem 1 Toedliche Spiele"}
	if got := titlesOf(t, rec.Body.Bytes()); !reflect.DeepEqual(got, want) {
		t.Errorf("titles %q, want %q", got, want)
	}

	sort.Slice(fh.searches, func(i, j int) bool { return fh.searches[i].Query < fh.searches[j].Query })
	wantSearches := []hydra.SearchRequest{
		{Query: "Toedliche Spiele Suzanne Collins", Categories: []int{3130}, Limit: 100},
		{Query: "Tödliche Spiele Suzanne Collins", Categories: []int{3130}, Limit: 100},
	}
	if !reflect.DeepEqual(fh.searches, wantSearches) {
		t.Errorf("searches %+v, want %+v", fh.searches, wantSearches)
	}
}

func TestSearchWithoutUmlautsSearchesOnce(t *testing.T) {
	fh := &queryHydra{releases: map[string][]model.Release{"Hunger Games": {release("1", "Hunger Games")}}}
	h, _ := newQueryEnv(fh)
	rec := serve(h.Search, "/api/v1/search?query=Hunger+Games&categories=3030")
	if rec.Code != http.StatusOK || len(fh.searches) != 1 {
		t.Fatalf("status %d, searches %+v", rec.Code, fh.searches)
	}
}

func TestSearchUmlautsOneSpellingFails(t *testing.T) {
	failure := &url.Error{Op: "Get", URL: "http://hydra:5076/api?apikey=" + hydraKey, Err: errors.New("connection refused")}
	for name, tc := range map[string]struct {
		failing, working, title string
	}{
		"as sent fails":     {"Tödliche Spiele", "Toedliche Spiele", "spelled out"},
		"spelled out fails": {"Toedliche Spiele", "Tödliche Spiele", "as sent"},
	} {
		t.Run(name, func(t *testing.T) {
			fh := &queryHydra{
				releases: map[string][]model.Release{tc.working: {release("1", tc.title)}},
				errs:     map[string]error{tc.failing: failure},
			}
			h, logs := newQueryEnv(fh)
			rec := serve(h.Search, "/api/v1/search?query="+url.QueryEscape("Tödliche Spiele"))
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d, body %s", rec.Code, rec.Body)
			}
			if got := titlesOf(t, rec.Body.Bytes()); !reflect.DeepEqual(got, []string{tc.title}) {
				t.Errorf("titles %q, want [%q]", got, tc.title)
			}
			if !bytes.Contains(logs.Bytes(), []byte("using the other spelling")) {
				t.Errorf("failure not logged: %s", logs)
			}
			assertNoSecrets(t, "logs", logs.String())
		})
	}
}

func TestSearchUmlautsBothFail(t *testing.T) {
	fh := &queryHydra{errs: map[string]error{
		"Tödliche Spiele":  context.DeadlineExceeded,
		"Toedliche Spiele": &hydra.Error{StatusCode: 200, Code: "900", Message: "Unknown error"},
	}}
	h, _ := newQueryEnv(fh)
	rec := serve(h.Search, "/api/v1/search?query="+url.QueryEscape("Tödliche Spiele"))
	if rec.Code != http.StatusGatewayTimeout {
		t.Errorf("status %d, want 504 (the error of the query as sent); body %s", rec.Code, rec.Body)
	}
}

func TestMergeReleasesWithoutGUID(t *testing.T) {
	a := model.Release{Title: "a", DownloadURL: "http://hydra/getnzb/1"}
	b := model.Release{Title: "b", DownloadURL: "http://hydra/getnzb/2"}
	got := mergeReleases([]model.Release{a}, []model.Release{a, b})
	if len(got) != 2 || got[0].Title != "a" || got[1].Title != "b" {
		t.Errorf("merged %+v", got)
	}
}
