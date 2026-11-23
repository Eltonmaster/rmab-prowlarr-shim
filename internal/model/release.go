// Package model holds the types shared by every package of the shim.
//
// Contract: see DESIGN.md, section "Shared contract". Changing a field here
// affects internal/hydra (producer) and internal/api (consumer).
package model

import "time"

// IndexerID is the numeric ID of the single virtual indexer the shim exposes
// to ReadMeABook. Routes like /{id}/api and /{id}/download only accept it.
const IndexerID = 1

// Release is one search result from NZBHydra2, independent of any wire format.
type Release struct {
	// GUID uniquely identifies the result (Hydra's <guid>). ReadMeABook dedups on it.
	GUID string
	// Title is the release name.
	Title string
	// Size in bytes (0 when Hydra did not report it).
	Size int64
	// PublishDate is the posting date (zero when unknown).
	PublishDate time.Time
	// Categories are Newznab category IDs, e.g. 3030 (Audio/Audiobook).
	Categories []int
	// InfoURL is a details page for humans (Hydra's <comments>), or "".
	// It is shown in the browser, so it must never contain an API key.
	InfoURL string
	// DownloadURL is Hydra's NZB link exactly as Hydra returned it. It usually
	// carries Hydra's API key, so it must never leave the shim: internal/api
	// passes it through the link codec instead of publishing it.
	DownloadURL string
	// SourceIndexer is the indexer Hydra got the result from (the
	// hydraIndexerName attribute), or "" when Hydra did not say.
	SourceIndexer string
	// Grabs is the grab count when Hydra reported one, else 0.
	Grabs int
}
