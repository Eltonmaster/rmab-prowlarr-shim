# Work item 4: Docker image, release workflow, README

**Owns:** `Dockerfile`, `.dockerignore`, `.github/workflows/release.yml`,
`deploy/**`, `README.md`. Edit nothing else (not `ci.yml`, not Go code).
**Depends on:** nothing beyond the skeleton. Runs in parallel with items 1–3.

## Task
- **Dockerfile:** multi-stage. Build with the `golang` image matching `go.mod`,
  `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" ./cmd/shim`. Final stage
  `FROM scratch` with CA certificates and `/etc/passwd` for a non-root user
  (UID 65532), `ENV GOMEMLIMIT=32MiB SHIM_LISTEN=:9696`, `EXPOSE 9696`,
  `HEALTHCHECK CMD ["/shim", "healthcheck"]`, `USER 65532`. Pin base images by
  version tag (no `latest`).
- **release.yml:** on tags `v*` (and manual dispatch), build multi-arch
  (linux/amd64, linux/arm64) with Buildx and push to
  `ghcr.io/eltonmaster/rmab-prowlarr-shim` with semver tags plus `latest`.
  Use `GITHUB_TOKEN` with `packages: write`; pin actions to major versions.
- **deploy/docker-compose.example.yml:** the shim next to NZBHydra2 and
  ReadMeABook on one network, env vars from DESIGN.md with placeholder values,
  a comment that RMAB's Prowlarr URL is `http://rmab-prowlarr-shim:9696` and its
  API key is `SHIM_API_KEY`.
- **README.md:** what it is, quick start (compose), configuration table (copy from
  DESIGN.md), how to configure ReadMeABook (Prowlarr step in setup → shim URL + key;
  then add the "NZBHydra2" indexer in RMAB's indexer settings), limitations (Usenet
  only, one virtual indexer), troubleshooting (502 on test = Hydra unreachable or
  wrong Hydra key), resource footprint.

## Verify
Docker may not be installed on the dev machine. If `docker` is unavailable,
validate what you can (`docker buildx` syntax via a dry read, YAML structure)
and say clearly in your final message that the image was not built locally.

## Done when
- Files above exist and are consistent with DESIGN.md (env names, port, image name).
- If Docker is available: image builds, is < 15 MB, `docker run` without env exits
  with a clear config error, and the health check command works.
- Committed on your branch (no AI attribution lines in commit messages).
