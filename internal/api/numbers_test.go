package api

import (
	"bytes"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"testing"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/model"
)

func TestWithoutNumbers(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{"Die 13 1/2 Leben des Käpt'n Blaubär", "Die Leben des Käpt'n Blaubär", true},
		{"Die 13½ Leben des Käpt'n Blaubär Walter Moers", "Die Leben des Käpt'n Blaubär Walter Moers", true},
		{"Dune (1965) Frank Herbert", "Dune Frank Herbert", true},
		{"Expanse #3 Abaddon's Gate", "Expanse Abaddon's Gate", true},
		{"Catch-22 Joseph Heller", "", false}, // "Catch-22" is a word, not a number
		{"3D Druck Praxis", "", false},
		{"Die 13 1/2", "", false}, // one word left is too vague
		{"1984", "", false},
		{"Tödliche Spiele", "", false}, // no numbers: nothing to retry
		{"", "", false},
	} {
		got, ok := withoutNumbers(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("withoutNumbers(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestSearchRetriesWithoutNumbers(t *testing.T) {
	fh := &queryHydra{releases: map[string][]model.Release{
		"Die Leben des Kaept'n Blaubaer": {release("1", "Walter Moers - Die dreizehneinhalb Leben des Kaeptn Blaubaer")},
		"Die Leben des Käpt'n Blaubär":   {release("2", "Walter Moers - Zamonien 01 - Die dreizehneinhalb Leben des Käpt'n Blaubär")},
	}}
	h, _ := newQueryEnv(fh)
	rec := serve(h.Search, "/api/v1/search?query="+url.QueryEscape("Die 13 1/2 Leben des Käpt'n Blaubär")+"&categories=3130&limit=100")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	want := []string{
		"Walter Moers - Zamonien 01 - Die dreizehneinhalb Leben des Käpt'n Blaubär",
		"Walter Moers - Die dreizehneinhalb Leben des Kaeptn Blaubaer",
	}
	if got := titlesOf(t, rec.Body.Bytes()); !reflect.DeepEqual(got, want) {
		t.Errorf("titles %q, want %q", got, want)
	}
	var queries []string
	for _, s := range fh.searches {
		queries = append(queries, s.Query)
	}
	sort.Strings(queries)
	wantQueries := []string{
		"Die 13 1/2 Leben des Kaept'n Blaubaer", "Die 13 1/2 Leben des Käpt'n Blaubär",
		"Die Leben des Kaept'n Blaubaer", "Die Leben des Käpt'n Blaubär",
	}
	if !reflect.DeepEqual(queries, wantQueries) {
		t.Errorf("queries %q, want %q", queries, wantQueries)
	}
}

func TestSearchWithNumbersAndResultsDoesNotRetry(t *testing.T) {
	fh := &queryHydra{releases: map[string][]model.Release{"Expanse 3 Abaddon": {release("1", "Expanse 3")}}}
	h, _ := newQueryEnv(fh)
	rec := serve(h.Search, "/api/v1/search?query=Expanse+3+Abaddon")
	if rec.Code != http.StatusOK || len(fh.searches) != 1 {
		t.Fatalf("status %d, searches %+v", rec.Code, fh.searches)
	}
}

func TestSearchRetryWithoutNumbersFails(t *testing.T) {
	failure := &url.Error{Op: "Get", URL: "http://hydra:5076/api?apikey=" + hydraKey, Err: errors.New("connection refused")}
	fh := &queryHydra{errs: map[string]error{"Dune Frank Herbert": failure}}
	h, logs := newQueryEnv(fh)
	rec := serve(h.Search, "/api/v1/search?query="+url.QueryEscape("Dune 1965 Frank Herbert"))
	if rec.Code != http.StatusOK || len(titlesOf(t, rec.Body.Bytes())) != 0 {
		t.Fatalf("status %d, body %s; want 200 and the first, empty answer", rec.Code, rec.Body)
	}
	if !bytes.Contains(logs.Bytes(), []byte("keeping the empty result")) {
		t.Errorf("failed retry not logged: %s", logs)
	}
	assertNoSecrets(t, "logs", logs.String())
}

func TestSearchFirstFailureIsNotRetried(t *testing.T) {
	failure := errors.New("boom")
	fh := &queryHydra{errs: map[string]error{"Dune 1965 Frank Herbert": failure}}
	h, _ := newQueryEnv(fh)
	rec := serve(h.Search, "/api/v1/search?query="+url.QueryEscape("Dune 1965 Frank Herbert"))
	if rec.Code != http.StatusBadGateway || len(fh.searches) != 1 {
		t.Errorf("status %d, searches %+v; want 502 after one search", rec.Code, fh.searches)
	}
}
