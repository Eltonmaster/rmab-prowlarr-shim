// Package api serves the Prowlarr-compatible endpoints ReadMeABook calls:
// health, indexer list, search (JSON) and the per-indexer RSS feed (XML).
//
// Owner: work item 2 (docs/workitems/2-api-handlers.md).
// Contract: DESIGN.md, section "ReadMeABook side".
package api

import (
	"context"
	"encoding/xml"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/hydra"
	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/model"
)

// LinkEncoder turns a Hydra NZB link into a signed token (implemented by internal/linkcodec).
type LinkEncoder interface {
	Encode(hydraLink string) (string, error)
}

// Options configures a Handler.
type Options struct {
	Hydra hydra.Searcher
	Links LinkEncoder
	// IndexerName is the virtual indexer's name (SHIM_INDEXER_NAME).
	IndexerName string
	// PublicURL fixes the download-link base; nil = derive from the request.
	PublicURL *url.URL
	// SearchTimeout bounds each call to Hydra.
	SearchTimeout time.Duration
	// RSSCategories is SHIM_RSS_CATEGORIES; nil = use the request's cat.
	// RMAB's RSS monitor always sends cat=3030, so this lets a custom Hydra
	// category (e.g. 3130) drive the feed.
	RSSCategories []int
	Logger        *slog.Logger
}

// Handler implements the endpoints. Authentication and the /{id} check
// happen in internal/server before these are called.
type Handler struct {
	opts Options
}

// New returns a Handler.
func New(opts Options) *Handler {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	return &Handler{opts: opts}
}

// Health serves GET /api/v1/health. It must stay instant: no call to Hydra.
func (h *Handler) Health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write([]byte("[]"))
}

// statusVersion is the version GET /api/v1/system/status reports. It is
// semver-shaped so clients that parse Prowlarr's version still can.
const statusVersion = "1.0.0-shim"

// systemStatus is the subset of Prowlarr's /api/v1/system/status that
// clients read. Narratarr's "Test" button shows version.
type systemStatus struct {
	AppName      string `json:"appName"`
	InstanceName string `json:"instanceName"`
	Version      string `json:"version"`
}

// SystemStatus serves GET /api/v1/system/status. Like Health it is instant
// and never calls Hydra: the indexer list that clients fetch next does that.
func (h *Handler) SystemStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, systemStatus{
		AppName:      "Prowlarr",
		InstanceName: h.opts.IndexerName,
		Version:      statusVersion,
	})
}

// pingTimeout bounds the Hydra check behind RMAB's "test connection" button.
const pingTimeout = 5 * time.Second

// indexerResource is one entry of GET /api/v1/indexer.
type indexerResource struct {
	ID           int                 `json:"id"`
	Name         string              `json:"name"`
	Enable       bool                `json:"enable"`
	Protocol     string              `json:"protocol"`
	Priority     int                 `json:"priority"`
	Privacy      string              `json:"privacy"`
	Capabilities indexerCapabilities `json:"capabilities"`
	Fields       []struct{}          `json:"fields"`
}

type indexerCapabilities struct {
	SupportsRSS bool       `json:"supportsRss"`
	Categories  []category `json:"categories"`
}

// Indexers serves GET /api/v1/indexer: it checks Hydra first so a wrong
// HYDRA_API_KEY shows up in RMAB's setup, then lists the virtual indexer.
func (h *Handler) Indexers(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), pingTimeout)
	defer cancel()
	if err := h.opts.Hydra.Ping(ctx); err != nil {
		status, message := hydraErrorResponse(err)
		if status != http.StatusBadGateway {
			// DESIGN.md: the indexer check answers 502 for every Hydra failure.
			status = http.StatusBadGateway
		}
		h.opts.Logger.Log(r.Context(), levelFor(r, err), "nzbhydra2 call failed",
			"op", "ping", "status", status, "error", safeError(err))
		writeJSONError(w, status, message)
		return
	}
	writeJSON(w, http.StatusOK, []indexerResource{{
		ID:       model.IndexerID,
		Name:     h.opts.IndexerName,
		Enable:   true,
		Protocol: "usenet",
		Priority: 25,
		Privacy:  "private",
		Capabilities: indexerCapabilities{
			SupportsRSS: true,
			Categories:  toCategories(indexerCategories),
		},
		Fields: []struct{}{},
	}})
}

// searchResult is one release in GET /api/v1/search, shaped like RMAB's
// ProwlarrSearchResult. The JSON names are part of the contract.
type searchResult struct {
	GUID         string     `json:"guid"`
	IndexerID    int        `json:"indexerId"`
	Indexer      string     `json:"indexer"`
	Title        string     `json:"title"`
	Size         int64      `json:"size"`
	PublishDate  string     `json:"publishDate"`
	Protocol     string     `json:"protocol"`
	DownloadURL  string     `json:"downloadUrl"`
	InfoURL      string     `json:"infoUrl,omitempty"`
	Grabs        int        `json:"grabs"`
	Categories   []category `json:"categories"`
	IndexerFlags []string   `json:"indexerFlags"`
}

// Search serves GET /api/v1/search.
func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	categories, _, err := intList(q, "categories")
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	indexerIDs, filtered, err := intList(q, "indexerIds")
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	limit, err := limitParam(q)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if filtered && !containsInt(indexerIDs, model.IndexerID) {
		writeJSON(w, http.StatusOK, []searchResult{})
		return
	}

	releases, err := h.searchWithSpellings(r, hydra.SearchRequest{Query: q.Get("query"), Categories: categories, Limit: limit})
	if err != nil {
		h.writeHydraError(w, r, "search", err)
		return
	}

	base := h.linkBase(r)
	results := make([]searchResult, 0, len(releases))
	for _, rel := range releases {
		link, ok := h.encodeLink(base, rel)
		if !ok {
			continue
		}
		results = append(results, searchResult{
			GUID:         rel.GUID,
			IndexerID:    model.IndexerID,
			Indexer:      h.indexerName(rel),
			Title:        rel.Title,
			Size:         rel.Size,
			PublishDate:  publishTime(rel.PublishDate).Format(time.RFC3339),
			Protocol:     "usenet",
			DownloadURL:  link,
			InfoURL:      rel.InfoURL,
			Grabs:        rel.Grabs,
			Categories:   toCategories(rel.Categories),
			IndexerFlags: []string{},
		})
	}
	writeJSON(w, http.StatusOK, results)
}

// RSS serves GET /1/api (the id is already checked): the latest releases
// for RMAB's RSS monitor. When RSSCategories is set it replaces the
// request's cat, which is then not even validated.
func (h *Handler) RSS(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	categories := h.opts.RSSCategories
	if len(categories) == 0 {
		var err error
		if categories, _, err = intList(q, "cat"); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	limit, err := limitParam(q)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	releases, err := h.search(r, hydra.SearchRequest{Categories: categories, Limit: limit})
	if err != nil {
		h.writeHydraError(w, r, "rss", err)
		return
	}

	base := h.linkBase(r)
	feed := rssFeed{
		Version:   "2.0",
		TorznabNS: torznabNS,
		Channel:   rssChannel{Title: h.opts.IndexerName},
	}
	for _, rel := range releases {
		link, ok := h.encodeLink(base, rel)
		if !ok {
			continue
		}
		feed.Channel.Items = append(feed.Channel.Items, newRSSItem(rel, h.indexerName(rel), link))
	}

	w.Header().Set("Content-Type", rssContentType)
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, xml.Header)
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	if err := enc.Encode(feed); err != nil {
		h.opts.Logger.Warn("writing rss feed failed", "error", err)
	}
}

// search calls Hydra under SearchTimeout.
func (h *Handler) search(r *http.Request, req hydra.SearchRequest) ([]model.Release, error) {
	ctx := r.Context()
	if h.opts.SearchTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, h.opts.SearchTimeout)
		defer cancel()
	}
	return h.opts.Hydra.Search(ctx, req)
}

// indexerName is what RMAB shows as a release's indexer: the real source
// when Hydra named it, else the virtual indexer's name. RMAB looks indexers
// up by id, so this is display only.
func (h *Handler) indexerName(rel model.Release) string {
	if rel.SourceIndexer != "" {
		return rel.SourceIndexer
	}
	return h.opts.IndexerName
}
