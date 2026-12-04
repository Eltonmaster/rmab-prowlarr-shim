package api

import (
	"net/http"
	"strings"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/hydra"
	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/model"
)

// umlautSpelling writes German umlauts and ß the way scene release names do
// ("Tödliche" → "Toedliche"). Indexers often fold "ö" to "o" in searches, so
// a query with umlauts misses releases named with "oe".
var umlautSpelling = strings.NewReplacer(
	"ä", "ae", "ö", "oe", "ü", "ue",
	"Ä", "Ae", "Ö", "Oe", "Ü", "Ue",
	"ß", "ss", "ẞ", "SS",
)

// spelledOut returns the query with umlauts spelled out, and whether that
// changed anything.
func spelledOut(query string) (string, bool) {
	alt := umlautSpelling.Replace(query)
	return alt, alt != query
}

// searchWithSpellings runs a search and, when its query has umlauts or ß, a
// second one with them spelled out, at the same time (both bounded by
// SearchTimeout and finished before it returns). The results are merged:
// the query as sent first, then new releases from the spelled-out one. One
// failed search is logged and ignored; when both fail, the first error wins.
func (h *Handler) searchWithSpellings(r *http.Request, req hydra.SearchRequest) ([]model.Release, error) {
	alt, ok := spelledOut(req.Query)
	if !ok {
		return h.search(r, req)
	}
	altReq := req
	altReq.Query = alt

	var (
		altReleases []model.Release
		altErr      error
		done        = make(chan struct{})
	)
	go func() {
		defer close(done)
		altReleases, altErr = h.search(r, altReq)
	}()
	releases, err := h.search(r, req)
	<-done

	switch {
	case err != nil && altErr != nil:
		return nil, err
	case err != nil:
		h.logIgnored(r, "search", err)
		return altReleases, nil
	case altErr != nil:
		h.logIgnored(r, "search-spelled-out", altErr)
		return releases, nil
	}
	return mergeReleases(releases, altReleases), nil
}

// logIgnored logs a failed search whose sibling search still answered.
func (h *Handler) logIgnored(r *http.Request, op string, err error) {
	h.opts.Logger.Log(r.Context(), levelFor(r, err), "nzbhydra2 call failed, using the other spelling",
		"op", op, "error", safeError(err))
}

// mergeReleases appends the releases of second that first lacks. Releases
// are the same when their GUIDs match, or, without a GUID, their links.
func mergeReleases(first, second []model.Release) []model.Release {
	seen := make(map[string]bool, len(first)+len(second))
	merged := make([]model.Release, 0, len(first)+len(second))
	for _, list := range [][]model.Release{first, second} {
		for _, rel := range list {
			key := "guid:" + rel.GUID
			if rel.GUID == "" {
				key = "link:" + rel.DownloadURL
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			merged = append(merged, rel)
		}
	}
	return merged
}
