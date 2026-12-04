# rmab-prowlarr-shim: design

A small Go service that pretends to be Prowlarr for
[ReadMeABook](https://github.com/kikootwo/ReadMeABook) (RMAB) and answers from
[NZBHydra2](https://github.com/theotherp/nzbhydra2). RMAB stays unmodified: you
enter the shim's URL and key where RMAB asks for Prowlarr.

```
ReadMeABook ──(Prowlarr API, SHIM_API_KEY)──▶ shim ──(Newznab /api, HYDRA_API_KEY)──▶ NZBHydra2
```

## Goals and non-goals

- **Goals:** RMAB searches, RSS monitoring and NZB grabs work through Hydra;
  near-zero idle footprint; Hydra's key never leaves the shim.
- **v1 non-goals:** torrents (Usenet only), one RMAB indexer per Hydra indexer
  (the shim exposes a single virtual indexer, id `1`), a Prowlarr web UI,
  `/api/v1/indexerstats` (RMAB never calls it).

## Constraints

- Go standard library only. No third-party modules.
- No background goroutines, tickers or polling. The process only works while
  serving a request. (A request may start a goroutine it waits for before answering:
  the second spelling of an umlaut search, see `/api/v1/search`.)
- One shared `*http.Client` (built in `cmd/shim`) for all calls to Hydra.
- NZBs are streamed (`io.Copy`), never buffered whole.
- Never log a query string, an API key or a Hydra download URL. Log hosts and paths only.
- Image runs `FROM scratch` as non-root with `GOMEMLIMIT=32MiB`.

## Configuration (environment)

| Variable | Required | Default | Meaning |
|---|---|---|---|
| `SHIM_API_KEY` | yes | | Key RMAB must send (≥16 chars). Enter it in RMAB as the Prowlarr API key. Also seeds the link-signing key. |
| `HYDRA_URL` | yes | | Hydra base URL, e.g. `http://nzbhydra2:5076` (may include a base path). |
| `HYDRA_API_KEY` | yes | | Hydra API key. |
| `HYDRA_INDEXERS` | no | all | Comma-separated Hydra indexer names to search (Hydra's `indexers=`). |
| `SHIM_RSS_CATEGORIES` | no | from request | Comma-separated Newznab category IDs that replace the `cat` of RSS requests, e.g. `3130`. See "RSS". |
| `SHIM_INDEXER_NAME` | no | `NZBHydra2` | Name RMAB shows for the virtual indexer. |
| `SHIM_PUBLIC_URL` | no | from request | Base for download links, e.g. `http://shim:9696`. |
| `SHIM_LISTEN` | no | `:9696` | Listen address. |
| `SEARCH_TIMEOUT` | no | `150s` | Per search against Hydra. Must stay below RMAB's 180 s. |
| `DOWNLOAD_TIMEOUT` | no | `50s` | Per NZB fetch. Must stay below RMAB's 60 s. |
| `LOG_LEVEL` | no | `info` | `debug`, `info`, `warn`, `error`. |

## Package layout and ownership

| Path | Owner | Purpose |
|---|---|---|
| `cmd/shim` | skeleton | Config, wiring, graceful shutdown, `shim healthcheck` subcommand |
| `internal/model` | skeleton | `Release`, `IndexerID` (shared contract) |
| `internal/config` | skeleton | Environment parsing and validation |
| `internal/server` | skeleton | Routes, API-key check, `/{id}` check, request logging |
| `internal/hydra` | work item 1 | Newznab client and XML parser |
| `internal/api` | work item 2 | Health, indexer, search JSON, RSS XML |
| `internal/linkcodec`, `internal/download` | work item 3 | Signed link tokens, NZB proxy |
| `Dockerfile`, `.github/workflows/release.yml`, `deploy/`, `README.md` | work item 4 | Packaging and docs |

Work items only edit files they own (plus new files inside their packages). If
a shared type or signature has to change, stop and say so instead of editing it.

## Routes (all `GET`; `internal/server`)

| Route | Auth | Handler |
|---|---|---|
| `/ping` | none | `ok` (Docker health check) |
| `/api/v1/health` | key | `api.Health`: `[]`, instant, never calls Hydra |
| `/api/v1/system/status` | key | `api.SystemStatus`: fixed JSON, instant, never calls Hydra (for Narratarr) |
| `/api/v1/indexer` | key | `api.Indexers` |
| `/api/v1/search` | key | `api.Search` |
| `/1/api` | key | `api.RSS` (other ids: 404) |
| `/1/download` | key | `download.Handler` (other ids: 404) |

Key = `X-Api-Key` header, else `apikey` query parameter (constant-time compare). Failure: `401 {"message": "..."}`.

## Shared contract

```go
// internal/model
const IndexerID = 1
type Release struct {
    GUID, Title string; Size int64; PublishDate time.Time; Categories []int
    InfoURL string       // shown in the browser: never contains an API key
    DownloadURL string   // Hydra's link incl. its apikey: never leaves the shim
    SourceIndexer string // hydraIndexerName, or ""
    Grabs int
}

// internal/hydra
type SearchRequest struct { Query string; Categories []int; Limit, Offset int }
type Searcher interface {
    Search(ctx context.Context, req SearchRequest) ([]model.Release, error)
    Ping(ctx context.Context) error
}
type Error struct { StatusCode int; Code, Message, RetryAfter string } // IsAuth()

// internal/api           type LinkEncoder interface { Encode(hydraLink string) (string, error) }
// internal/download      type LinkDecoder interface { Decode(token string) (*url.URL, error) }
// internal/linkcodec     *Codec implements both; DeriveKey(SHIM_API_KEY) []byte
```

## ReadMeABook side (what RMAB sends and reads)

Facts below come from RMAB `src/lib/integrations/prowlarr.service.ts`,
`src/lib/utils/prowlarr-url.ts`, `src/lib/services/download-selection-guard.ts`
and its own fake Prowlarr `e2e/fake-arr/src/prowlarr.js` (checked Nov 2026).

### `GET /api/v1/indexer`
RMAB's "test connection" buttons call this, so it calls `Hydra.Ping` first
(5 s budget) and answers `502 {"message": ...}` when Hydra is down or rejects
the key, so a wrong `HYDRA_API_KEY` shows up in RMAB's setup. On success:

```json
[{"id": 1, "name": "<SHIM_INDEXER_NAME>", "enable": true, "protocol": "usenet",
  "priority": 25, "privacy": "private",
  "capabilities": {"supportsRss": true, "categories": [
    {"id": 3000, "name": "Audio"}, {"id": 3030, "name": "Audio/Audiobook"},
    {"id": 7000, "name": "Books"}, {"id": 7020, "name": "Books/EBook"}]},
  "fields": []}]
```

### `GET /api/v1/search`
RMAB sends `query`, `type=search`, `limit=100`, `extended=1`, repeated
`categories=3030&categories=…` and optionally repeated `indexerIds=…`.

- If `indexerIds` is present and does not contain `1`: answer `[]` without calling Hydra.
- Otherwise call `Hydra.Search` with `{Query: query, Categories: categories, Limit: limit}`
  under `SEARCH_TIMEOUT`.
- **Umlauts:** when `query` contains ä, ö, ü, Ä, Ö, Ü, ß or ẞ, also search the same request
  with them spelled out (`Tödliche` → `Toedliche`, `ß` → `ss`), at the same time and each under
  `SEARCH_TIMEOUT`. Scene release names spell umlauts out, but indexers usually fold `ö` to `o`
  in searches, so "Tödliche Spiele Suzanne Collins" finds nothing while the spelled-out query
  finds the release. Merge: results of the query as sent first, then new ones from the other
  (same release = same `GUID`, or the same link when there is no GUID). If one search fails it
  is logged (no query) and ignored; if both fail, the first one's error is answered. Costs one
  extra Hydra search, only for queries with umlauts. RSS (empty query) is unaffected.
- **Numbers:** when that finds nothing at all (no error, zero releases) and `query` has words that
  are numbers (a digit or fraction and no letter: `13`, `1/2`, `½`, `(2019)`, `#3`), search once
  more without those words, again with both umlaut spellings, if at least 2 words are left.
  Release names often spell numbers out ("Die 13 1/2 Leben des Käpt'n Blaubär" is "Die
  dreizehneinhalb Leben des Kaeptn Blaubaer") and indexers want every word of the query. Words
  that mix letters and digits ("Catch-22") stay. A failed retry is logged and the empty answer
  stands. Costs extra searches only after an empty result.
- Answer a JSON array (never `null`), one object per release:

```json
{"guid": "...", "indexerId": 1, "indexer": "<SourceIndexer or SHIM_INDEXER_NAME>",
 "title": "...", "size": 123, "publishDate": "2026-09-01T00:00:00Z",
 "protocol": "usenet", "downloadUrl": "<download link, see below>",
 "infoUrl": "<omitted when empty>", "grabs": 5,
 "categories": [{"id": 3030, "name": "Audio/Audiobook"}], "indexerFlags": []}
```

- Releases whose link cannot be encoded are skipped (debug log, title only).
- RMAB looks indexers up by `indexerId`, never by name, so `indexer` may show the real source.
- Errors: Hydra timeout → `504`; `hydra.Error` with `IsAuth()` → `502` "NZBHydra2 rejected
  the API key"; anything else → `502`. Body `{"message": "..."}`, no secrets.

### `GET /1/api` (RSS)
RMAB's RSS monitor sends `t=search&cat=3030&limit=100&extended=1&apikey=…`.
Call `Hydra.Search` with an empty query (latest releases), `cat` split on commas,
`limit`. When `SHIM_RSS_CATEGORIES` is set, its IDs replace `cat` (the request's
`cat` is then ignored, even if invalid): RMAB hardcodes `cat=3030` for RSS
(`defaultCategory` in `prowlarr.service.ts`) and ignores the per-indexer
categories it uses for searches. Those accept custom IDs such as an indexer's
3130 "German audiobooks", and the shim passes search categories through
unchanged. RMAB instances that need different RSS categories each get their
own shim container. Answer `application/rss+xml`:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
<channel><title>NZBHydra2</title>
<item>
  <title>…</title><guid>…</guid>
  <prowlarrindexer id="1">NZBgeek</prowlarrindexer>
  <link>DOWNLOAD LINK</link><comments>INFO URL (omit if empty)</comments>
  <size>123</size><pubDate>Mon, 02 Jan 2026 15:04:05 +0000</pubDate>
  <enclosure url="DOWNLOAD LINK" length="123" type="application/x-nzb"/>
  <torznab:attr name="category" value="3030"/>
</item>
</channel></rss>
```
Escape all text with `encoding/xml`. Errors as for search.

### Download links
RMAB only accepts a result link that is a magnet or matches
`<configured Prowlarr base>/<digits>/download` with a non-empty `link`
parameter, and only sends its key to such links. For RSS results RMAB has no
`protocol` field and decides Usenet vs torrent from the URL: it must **end in
`.nzb`**. So every link is:

```
<base>/1/download?link=<token>&file=<url-escaped title>.nzb
```

- `<base>` = `SHIM_PUBLIC_URL`, else `http(s)://<request Host>` (`https` when `r.TLS != nil`).
  RMAB rewrites proxy links onto its configured base anyway.
- `file` must be the **last** parameter. No `apikey` in the link (RMAB adds it when fetching).
- `<token>` (`linkcodec`): `base64url(pathAndQuery) + "." + base64url(HMAC-SHA256(key, pathAndQuery))`,
  where `pathAndQuery` is Hydra's link minus its scheme, host and every `apikey`
  parameter (case-insensitive). `key = HMAC-SHA256(SHIM_API_KEY, "rmab-prowlarr-shim/link/v1")`.
- `Decode` verifies the MAC in constant time, rejects anything malformed, a
  path not starting with a single `/`, or one containing `..` segments, and returns
  `HYDRA_URL`'s scheme and host + the path and query. Because the host always
  comes from `HYDRA_URL`, the shim cannot be used to fetch arbitrary URLs, and a
  Hydra that advertises a different external URL still works.

### `GET /1/download?link=<token>[&file=…][&apikey=…]`
1. Decode `link`; on error `400 {"message": "invalid link"}`.
2. GET the decoded URL plus `apikey=<HYDRA_API_KEY>` (query parameter only: no
   `X-Api-Key` header, because Go forwards custom headers on redirects).
   Whole fetch bounded by `DOWNLOAD_TIMEOUT`.
3. Redirects (Hydra's "redirect" NZB access mode): follow at most 5, http(s) only.
   The Hydra key is in the first URL only and is never added to a redirect target.
4. Upstream 2xx: if the body starts with an XML Newznab `<error`, map like an
   error (502). Otherwise copy `Content-Type` (default `application/x-nzb`),
   `Content-Length` when known, and `Content-Disposition` (default
   `attachment; filename="<file>"`), then stream with `io.Copy`. Cap at 100 MiB.
5. Upstream errors: `404` → `404`; `429` and `503` → same status plus
   `Retry-After` if Hydra sent one (RMAB retries those); everything else,
   timeouts and connection errors → `502` (or `504` for timeouts).
   Never echo upstream bodies or URLs.

## Narratarr side

[Narratarr](https://github.com/narratarr/narratarr) (`narratarr/sources/prowlarr.py`,
checked Dec 2026) is a second Prowlarr client. It sends `X-Api-Key` on API calls.

- **Test button:** `GET /api/v1/system/status` (reads `version`), then `GET /api/v1/indexer`
  (counts entries with `enable`, matches its ebook categories against
  `capabilities.categories[].id` and `subCategories[].id`). Any status ≥ 400 fails the test.
  The shim answers `{"appName": "Prowlarr", "instanceName": "<SHIM_INDEXER_NAME>", "version": "1.0.0-shim"}`.
- **Search and "latest":** `GET /api/v1/search?query=…&type=search&limit=100&categories=…`;
  "latest" sends an empty `query`. Keeps results with `protocol` usenet and a `downloadUrl`.
- **Grab:** strips `apikey` from `downloadUrl`, adds it back as a query parameter when the
  link's scheme and host equal its configured Prowlarr URL, follows up to 5 redirects and
  expects `<nzb` in the first 4 KiB. Download links therefore need the base Narratarr uses
  (request `Host`, or a matching `SHIM_PUBLIC_URL`).

## NZBHydra2 side

- Search: `GET <HYDRA_URL>/api?t=search&q=<query>&cat=3030,7020&limit=100&extended=1&apikey=<key>`
  plus `&indexers=a,b` when `HYDRA_INDEXERS` is set; `q` omitted when the query is empty.
  `offset` only when > 0.
- Ping: `GET <HYDRA_URL>/api?t=caps&apikey=<key>`; any 200 that is not a Newznab error is OK.
  (Hydra ≥9 also has `/externalapi/v1/ping`, but `t=caps` works on all versions.)
- Response: RSS 2.0 with `newznab:attr` elements. Per `<item>`: `title`, `guid`,
  `link` (NZB URL, `…/getnzb/api/<id>?apikey=…`), `comments`, `pubDate` (RFC 1123
  with numeric zone), `size`, `enclosure url/length/type`, `category`, and attrs
  `size`, `category` (repeated), `grabs`, `hydraIndexerName`. Prefer the `size` attr,
  then `enclosure@length`, then `<size>`; prefer `enclosure@url`, then `link`.
- Errors: `<error code="100" description="Incorrect user credentials"/>`, often
  with HTTP 200. Map to `*hydra.Error`.
- Drop an `InfoURL` that contains `apikey`. Skip items without title or link.
- Exact formats must be checked against a real response: see
  `internal/hydra/testdata/README.md`.

## Testing

- Every package has table-driven unit tests with `httptest`; `go test ./...`,
  `go vet ./...` and `gofmt -l .` must be clean (CI enforces it).
- Work item 1 tests against a recorded Hydra response (fixture).
- Work item 2 tests against a fake `hydra.Searcher` and a fake `LinkEncoder`, and
  pins the JSON field names above.
- Work item 3 tests against an `httptest` "Hydra" incl. redirects, errors and a
  token-forgery case.
- After merging: an end-to-end test (`cmd/shim` against a fake Hydra), then a
  manual test against real Hydra and RMAB.
