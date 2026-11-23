# syntax=docker/dockerfile:1

# Build on the host's native architecture and cross-compile with the Go
# toolchain, so multi-arch builds need no QEMU emulation.
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine AS build

# CA certificates for HTTPS Hydra URLs, copied into the final image.
RUN apk add --no-cache ca-certificates

# Minimal passwd/group so the non-root user (UID/GID 65532) has a name.
RUN echo 'shim:x:65532:65532:shim:/nonexistent:/sbin/nologin' > /etc/passwd.shim \
 && echo 'shim:x:65532:' > /etc/group.shim

WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal

ARG TARGETOS=linux
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w" -o /out/shim ./cmd/shim

FROM scratch

COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /etc/passwd.shim /etc/passwd
COPY --from=build /etc/group.shim /etc/group
COPY --from=build /out/shim /shim

ENV GOMEMLIMIT=32MiB \
    SHIM_LISTEN=:9696

EXPOSE 9696

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD ["/shim", "healthcheck"]

USER 65532:65532

ENTRYPOINT ["/shim"]
