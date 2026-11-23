# Work item 3: link tokens and NZB download proxy

**Owns:** `internal/linkcodec/**` and `internal/download/**`. Edit nothing else.
**Depends on:** nothing beyond the skeleton. Runs in parallel with items 1, 2, 4.

## Task
Implement `linkcodec` (`DeriveKey`, `Encode`, `Decode`) and
`download.Handler.ServeHTTP` exactly as described in `DESIGN.md` ("Download
links" and "`GET /1/download`"). This is the security-relevant part of the shim.

### linkcodec
- `DeriveKey`: HMAC-SHA256(key=SHIM_API_KEY, msg="rmab-prowlarr-shim/link/v1").
- `Encode`: parse the Hydra link (http/https only), drop scheme and host, remove
  every `apikey` parameter (case-insensitive) while keeping the rest of the
  query byte-for-byte, sign, base64url without padding.
- `Decode`: constant-time MAC check (`hmac.Equal`), reject malformed input,
  paths not starting with exactly one `/`, `..` segments, and backslashes;
  result always uses the configured Hydra scheme and host.

### download
- Follow DESIGN.md steps 1–5: decode, add Hydra key as query param, copy the
  shared client with a `CheckRedirect` that allows ≤5 http(s) hops, stream with
  `io.Copy` capped at 100 MiB, header handling, Newznab `<error` sniffing on 2xx
  (peek the first bytes without buffering the whole body), status mapping.
- Never log or return the decoded URL, the token or upstream bodies.

## Done when
- linkcodec tests: round trip, apikey removal (`apikey`, `APIKEY`, repeated, middle
  of query), forged MAC, truncated token, wrong key, path traversal, `//evil.host`
  path, host from the link ignored, base path in Hydra URL.
- download tests with an `httptest` Hydra: success streaming with headers,
  default headers, redirect to another host without the key, >5 redirects,
  404/429(+Retry-After)/503/500 mapping, Newznab error on 200, timeout → 504,
  invalid token → 400, size cap.
- A test asserts the Hydra key never reaches a redirect target.
- `gofmt -l .` is empty, `go vet ./...` and `go test ./...` pass.
- Committed on your branch (no AI attribution lines in commit messages).
