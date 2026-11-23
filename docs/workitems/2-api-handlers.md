# Work item 2: Prowlarr API handlers (indexer, search, RSS)

**Owns:** `internal/api/**`. Edit nothing else.
**Depends on:** nothing beyond the skeleton. Runs in parallel with items 1, 3, 4.

## Task
Implement `Indexers`, `Search` and `RSS` in `internal/api` (keep `Health` as
is) exactly as described in `DESIGN.md` ("ReadMeABook side" and "Download links").

- Talk to Hydra only through the `hydra.Searcher` interface and build links
  only through the `LinkEncoder` interface. In tests use fakes of both; do not
  depend on the real `hydra.Client` or `linkcodec.Codec` (they are still stubs
  on your branch).
- `Indexers`: ping with a 5 s budget, then the fixed one-indexer JSON.
- `Search`: parse repeated `categories` and `indexerIds`, `limit`; `[]` early
  when `indexerIds` excludes 1; JSON array with the exact field names in
  DESIGN.md; error mapping (504 on deadline, 502 otherwise, auth message for
  `IsAuth()`).
- `RSS`: empty-query search, `cat` comma list, XML exactly as in DESIGN.md
  (built with `encoding/xml`), `Content-Type: application/rss+xml; charset=utf-8`.
- Link building: `<base>/1/download?link=<token>&file=<escaped title>.nzb`,
  `file` last, base from `PublicURL` or the request (`r.Host`, `https` when `r.TLS != nil`).
  Skip releases whose link cannot be encoded.
- Put shared helpers (link base, JSON error writer, category names) in
  separate files inside `internal/api`.

## ReadMeABook compatibility checks
Mirror what RMAB reads (see DESIGN.md): JSON must decode into RMAB's
`ProwlarrSearchResult` fields; the RSS item must give RMAB `item.link`,
`item.size`, `item.pubDate`, `item.guid`, `item.comments` and
`item.prowlarrindexer['#text']`. Add a test asserting every download link ends
in `.nzb` and matches `^https?://[^/]+/1/download\?link=[^&]+&file=.+\.nzb$`.

## Done when
- Table-driven tests for all three handlers incl. errors, empty results, special
  characters in titles (XML and URL escaping), `PublicURL` vs Host-derived base.
- `gofmt -l .` is empty, `go vet ./...` and `go test ./...` pass.
- Committed on your branch (no AI attribution lines in commit messages).
