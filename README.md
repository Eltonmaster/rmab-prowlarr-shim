# rmab-prowlarr-shim

A tiny service that lets [ReadMeABook](https://github.com/kikootwo/ReadMeABook) (RMAB)
use [NZBHydra2](https://github.com/theotherp/nzbhydra2) as its indexer source.

RMAB only knows how to talk to Prowlarr. This shim pretends to be Prowlarr, answers
RMAB's search, RSS and download requests, and forwards them to NZBHydra2. RMAB stays
unmodified: where it asks for Prowlarr, you enter the shim's URL and key.

```
ReadMeABook ──(Prowlarr API, SHIM_API_KEY)──▶ shim ──(Newznab /api, HYDRA_API_KEY)──▶ NZBHydra2
```

- Searches, RSS monitoring and NZB grabs from RMAB all work through Hydra.
- NZBHydra2's API key never leaves the shim: NZB links given to RMAB are signed
  tokens, and the shim fetches the NZB from Hydra itself.
- Go standard library only, no background work: the process is idle unless a request is running.

The full technical contract is in [DESIGN.md](DESIGN.md).

## Quick start (Docker Compose)

The image is published for `linux/amd64` and `linux/arm64`:
`ghcr.io/eltonmaster/rmab-prowlarr-shim`.

1. Copy [`deploy/docker-compose.example.yml`](deploy/docker-compose.example.yml)
   (it runs the shim next to NZBHydra2 and ReadMeABook on one network) and change
   the values marked `CHANGE-ME`:
   - `SHIM_API_KEY`: choose a random string of at least 16 characters.
   - `HYDRA_API_KEY`: copy it from NZBHydra2 (Config → Main → API key).
2. Start it:

   ```sh
   docker compose up -d
   ```

Already have Hydra and RMAB running? Add only the shim service and put it on a network
both can reach. Or run it on its own:

```sh
docker run -d --name rmab-prowlarr-shim --restart unless-stopped \
  -e SHIM_API_KEY=choose-a-long-random-key \
  -e HYDRA_URL=http://nzbhydra2:5076 \
  -e HYDRA_API_KEY=your-hydra-api-key \
  ghcr.io/eltonmaster/rmab-prowlarr-shim:latest
```

If you start it without the required variables it exits at once and prints which
ones are missing.

## Configure ReadMeABook

1. In RMAB's setup wizard (or later under Settings), find the **Prowlarr** step and enter:
   - **URL:** `http://rmab-prowlarr-shim:9696` (use the container name when RMAB and the
     shim share a Docker network, otherwise `http://<host>:9696`)
   - **API key:** the value of `SHIM_API_KEY`
2. Run the connection test. It succeeds only if the shim can reach NZBHydra2 with your Hydra key.
3. In RMAB's indexer settings, add the indexer called **NZBHydra2** (or whatever you set
   in `SHIM_INDEXER_NAME`) and set its priority and RSS options as you like.

## Configure Narratarr

[Narratarr](https://github.com/narratarr/narratarr) can use the shim as its Prowlarr too.

1. Under Settings, find **Prowlarr** and enter the same URL and `SHIM_API_KEY` as for RMAB.
   Use the address Narratarr reaches the shim on: download links point back at it.
2. Press **Test**. It should say "Connected to Prowlarr 1.0.0-shim · 1 indexer enabled".
3. Set **Categories** to the IDs your Hydra indexers use (e.g. `3130`). Narratarr sends them
   with every search and its "latest" list; `SHIM_RSS_CATEGORIES` does not apply to it.
4. Usenet releases are sent to SABnzbd, so set up SABnzbd in Narratarr as well.

## Umlauts and numbers in searches

Release names spell German umlauts out ("Toedliche Spiele"), but most indexers search
"Tödliche" as "Todliche" and miss them. So when a search contains ä, ö, ü or ß, the shim
also searches the spelled-out version (ae, oe, ue, ss) and merges both result lists. This
helps Narratarr and RMAB alike and costs one extra Hydra search, only for such queries.

Numbers are a similar trap: release names often spell them out ("Die dreizehneinhalb Leben
des Kaeptn Blaubaer" for "Die 13 1/2 Leben des Käpt'n Blaubär"). When a search finds nothing
at all and contains numbers (`13`, `1/2`, `½`, `(2019)`), the shim searches once more without
them, as long as at least two words are left.

Clients still rank what the shim returns with their own rules. RMAB's ranking, for one, treats
"Toedliche" as a different word from "Tödliche" and insists on numbers from the title in
automatic searches, so it may still skip such releases there; its interactive search lists them.

## Configuration

All settings are environment variables.

| Variable | Required | Default | Meaning |
|---|---|---|---|
| `SHIM_API_KEY` | yes | | Key RMAB must send (≥16 chars). Enter it in RMAB as the Prowlarr API key. Also seeds the link-signing key. |
| `HYDRA_URL` | yes | | Hydra base URL, e.g. `http://nzbhydra2:5076` (may include a base path). |
| `HYDRA_API_KEY` | yes | | Hydra API key. |
| `HYDRA_INDEXERS` | no | all | Comma-separated Hydra indexer names to search (Hydra's `indexers=`). |
| `SHIM_INDEXER_NAME` | no | `NZBHydra2` | Name RMAB shows for the virtual indexer. |
| `SHIM_RSS_CATEGORIES` | no | unset | Comma-separated Newznab category IDs (e.g. `3130`) that replace the categories of RSS requests. Unset = use what RMAB sends (`3030`). Non-numeric or ≤ 0 values make the shim refuse to start. |
| `SHIM_PUBLIC_URL` | no | from request | Base for download links, e.g. `http://shim:9696`. |
| `SHIM_LISTEN` | no | `:9696` | Listen address. |
| `SEARCH_TIMEOUT` | no | `150s` | Per search against Hydra. Must stay below RMAB's 180 s. |
| `DOWNLOAD_TIMEOUT` | no | `50s` | Per NZB fetch. Must stay below RMAB's 60 s. |
| `LOG_LEVEL` | no | `info` | `debug`, `info`, `warn`, `error`. |

### Custom categories

- **Searches** honour custom categories already: in RMAB's indexer settings add the
  category (e.g. `3130`) under "Custom" and the shim passes it to Hydra unchanged.
- **RSS monitoring** is different: RMAB's RSS monitor always requests category `3030`
  and ignores the per-indexer categories. Set `SHIM_RSS_CATEGORIES=3130` (comma-separated
  for several) to make the shim use those categories for every RSS request instead.
- Running two RMAB instances that need different RSS categories takes one shim
  container per instance, each with its own `SHIM_RSS_CATEGORIES`.

Changing `SHIM_API_KEY` invalidates download links the shim handed out earlier; RMAB
just searches again.

## Limitations

- **Usenet only.** Torrent results are not supported, and the shim reports every
  release as Usenet.
- **One virtual indexer.** RMAB sees a single indexer (id `1`) that stands for all of
  Hydra, not one indexer per Hydra indexer. Use `HYDRA_INDEXERS` to narrow which ones
  are searched.
- No Prowlarr web UI, and `/api/v1/indexerstats` is not implemented (RMAB never calls it).
- Plain HTTP: put a reverse proxy in front if you need TLS between RMAB and the shim.

## Troubleshooting

- **Connection test in RMAB fails with 502:** the shim is running but cannot use
  NZBHydra2. Either `HYDRA_URL` is unreachable from the shim's container (check the
  hostname, port and shared Docker network) or `HYDRA_API_KEY` is wrong. The shim's
  logs say which one, without printing any key.
- **401 from the shim:** the key in RMAB does not match `SHIM_API_KEY`.
- **Container exits immediately:** a required variable is missing or invalid. Run
  `docker logs rmab-prowlarr-shim`; every problem is listed.
- **Searches time out:** Hydra is slow to query its indexers. `SEARCH_TIMEOUT` must
  stay below RMAB's 180 s search timeout; consider limiting `HYDRA_INDEXERS`.
- **Downloads fail:** check that NZBHydra2 can fetch the NZB from its indexer, and
  that `DOWNLOAD_TIMEOUT` stays below RMAB's 60 s.
- **More detail:** set `LOG_LEVEL=debug`. The shim never logs query strings, API keys
  or Hydra download URLs.
- **Health check:** `docker inspect --format '{{.State.Health.Status}}' rmab-prowlarr-shim`.
  The check runs `/shim healthcheck`, which asks the local `/ping` endpoint.

## Resource footprint

The image is built `FROM scratch` (a static Go binary plus CA certificates) and runs
as UID 65532 with `GOMEMLIMIT=32MiB`. It starts no background work and holds no NZBs
in memory (they are streamed), so idle CPU is zero and memory stays in the low tens
of MiB. A 64 MiB container memory limit is plenty.

## Build from source

Requires the Go version in `go.mod`.

```sh
go test ./...
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o shim ./cmd/shim
docker build -t rmab-prowlarr-shim .
```

## Releases

Pushing a tag like `v1.2.3` runs the release workflow, which builds the multi-arch
image and pushes it to GHCR as `1.2.3`, `1.2`, `1` and `latest`.
