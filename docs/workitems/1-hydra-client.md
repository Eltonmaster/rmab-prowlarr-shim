# Work item 1: Hydra client and Newznab parser

**Owns:** `internal/hydra/**` (including `testdata/`). Edit nothing else.
**Depends on:** nothing beyond the skeleton. Runs in parallel with items 2–4.

## Task
Implement `hydra.Client.Search` and `hydra.Client.Ping` in `internal/hydra`
exactly as described in `DESIGN.md` ("NZBHydra2 side", "Shared contract").

- Build the request URL from `Options.BaseURL` (keep its base path), with
  `apikey` as a query parameter only. Use `Options.HTTPClient`; honour the
  context deadline; send a `User-Agent: rmab-prowlarr-shim`.
- Parse the RSS/Newznab XML with `encoding/xml` (namespaced `newznab:attr`
  elements, repeated `category` attrs, missing fields). Map to `[]model.Release`
  (never nil on success). Dates: RFC 1123 with numeric zone, tolerate RFC 1123 named zones.
- Map failures to `*hydra.Error`: non-2xx (with `RetryAfter`), Newznab `<error>`
  documents (also with HTTP 200), unparsable bodies. Messages must not contain the API key or URLs with it.
- Limit the response body read (e.g. 20 MiB) so a broken upstream can't exhaust memory.
- `Ping`: `t=caps`; success = 2xx and not a Newznab error.

## Real data
Ask the user to paste one raw search response (API key replaced with
`REDACTED`) and save it as `testdata/search-audiobook.xml`; see
`testdata/README.md`. Until it arrives, work from hand-written fixtures that
follow the Newznab spec, then adjust the parser to the real file. If the real
response differs from what `DESIGN.md` says (attribute names, link format),
report the differences in your final message so `DESIGN.md` can be updated.

## Done when
- Table-driven tests cover: real fixture, empty result, Newznab auth error with
  HTTP 200, HTTP 429 with Retry-After, HTTP 500, malformed XML, `indexers=` and
  `cat=` encoding, empty query (no `q`), base path in `HYDRA_URL`, context timeout.
- A test asserts the API key never appears in any `Error()` string.
- `gofmt -l .` is empty, `go vet ./...` and `go test ./...` pass.
- Committed on your branch (no AI attribution lines in commit messages).
