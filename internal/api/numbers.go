package api

import (
	"net/http"
	"strings"
	"unicode"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/hydra"
	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/model"
)

// minWordsWithoutNumbers is how many words a query must keep once its
// numbers are gone to be worth a retry: "Die 13 1/2" → "Die" is too vague.
const minWordsWithoutNumbers = 2

// withoutNumbers drops the words of a query that are numbers ("13", "1/2",
// "½", "13½", "(2019)", "#3": a digit or fraction and no letter) and reports
// whether enough words are left to search for. Words that mix letters and
// numbers ("Catch-22", "3D") stay.
func withoutNumbers(query string) (string, bool) {
	words := strings.Fields(query)
	kept := words[:0:0]
	for _, word := range words {
		if !isNumberWord(word) {
			kept = append(kept, word)
		}
	}
	if len(kept) == len(words) || len(kept) < minWordsWithoutNumbers {
		return "", false
	}
	return strings.Join(kept, " "), true
}

func isNumberWord(word string) bool {
	number := false
	for _, r := range word {
		switch {
		case unicode.IsLetter(r):
			return false
		case unicode.IsNumber(r): // digits and fractions such as ½
			number = true
		}
	}
	return number
}

// searchQuery runs a search with both umlaut spellings and, when that finds
// nothing at all and the query holds numbers, once more without them. Release
// names often spell numbers out ("13 1/2" is "dreizehneinhalb"), and indexers
// want every word of the query. A failed retry is logged and the empty
// answer of the first search stands.
func (h *Handler) searchQuery(r *http.Request, req hydra.SearchRequest) ([]model.Release, error) {
	releases, err := h.searchWithSpellings(r, req)
	if err != nil || len(releases) > 0 {
		return releases, err
	}
	query, ok := withoutNumbers(req.Query)
	if !ok {
		return releases, nil
	}
	h.opts.Logger.Debug("search found nothing, retrying without numbers")
	retry := req
	retry.Query = query
	more, err := h.searchWithSpellings(r, retry)
	if err != nil {
		h.opts.Logger.Log(r.Context(), levelFor(r, err), "nzbhydra2 call failed, keeping the empty result",
			"op", "search-without-numbers", "error", safeError(err))
		return releases, nil
	}
	return more, nil
}
