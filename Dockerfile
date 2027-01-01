# syntax=docker/dockerfile:1
#
# Machinarchy server and CLI images.
#
#   docker buildx build --build-arg MACHINARCHY_COMMAND=monolith -t machinarchy-monolith .
#   docker buildx build --target cli -t machinarchy-cli .
#
# The agent wire contract (github.com/machinarchy/machinarchy-agent/protocol)
# is a tagged module version in go.mod (ADR-068); `go mod download` fetches it.
#
# Base images are pinned by digest (multi-arch index). Update them together
# with the tag in the comment; Dependabot (docker ecosystem) proposes bumps.

# The web UI (ADR-105): Node builds it here and is in no final image.
# node:24-alpine
FROM --platform=$BUILDPLATFORM node@sha256:92161bd46fb90ae229ff170d73c37f231bb152f52d2264b72b8ac5d00c760f21 AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY web ./
COPY docs/brand/tokens.css ../docs/brand/
COPY internal/cli/commands/shared/caution.json ../internal/cli/commands/shared/
RUN npm run build
COPY scripts/release/third-party-notices.sh /usr/local/bin/
RUN third-party-notices.sh npm . > /web-notices.txt

# golang:1.27.5-alpine
FROM --platform=$BUILDPLATFORM golang@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb AS build
# No defaults: a default overrides the value BuildKit sets for each platform.
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src/machinarchy
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download && go mod verify
COPY cmd ./cmd
COPY internal ./internal
COPY pkg ./pkg
COPY docs/embed.go ./docs/
# The files that `machinarchy server init` writes.
COPY deployments/production ./deployments/production
COPY docs/api/swagger.json ./docs/api/
# The CLI needs only the package to compile; build-server adds the built UI.
COPY web/embed.go ./web/
RUN mkdir -p web/dist && touch web/dist/.gitkeep
# The license files that every image carries in /licenses.
COPY LICENSE NOTICE ./
COPY scripts/release/third-party-notices.sh ./scripts/release/

# Reproducible builds: no VCS stamping, trimmed paths, and version metadata
# only from these arguments (BUILD_TIME should be the commit time).
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_TIME=unknown
ENV CGO_ENABLED=0 GOFLAGS="-trimpath -buildvcs=false"
ENV BUILDINFO=github.com/machinarchy/machinarchy/internal/platform/buildinfo

# The one agent release that this server hands to SSH hosts and to machines that
# join (ADR-075 §2, ADR-135 §3): the packed files and the installer as they were
# released, named in checksums.txt and refused on any mismatch. The program that
# the list names too is in the packed file; the server checks it at the start.
FROM --platform=$BUILDPLATFORM golang@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb AS executors
WORKDIR /executors
COPY internal/hostaccess/executor/checksums.txt /tmp/checksums.txt
RUN version=$(sed -n 's/^.*  machinarchy-agent_\(v[0-9.]*\)_linux_amd64\.tar\.gz$/\1/p' /tmp/checksums.txt) \
    && grep -E '(\.tar\.gz|  install\.sh)$' /tmp/checksums.txt > /tmp/files.txt \
    && while read -r _ name; do \
      wget -q -O "$name" "https://github.com/machinarchy/machinarchy-agent/releases/download/$version/$name" || exit 1; \
    done < /tmp/files.txt \
    && sha256sum -c /tmp/files.txt && chmod 0444 ./*

FROM build AS build-server
ARG MACHINARCHY_COMMAND=monolith
# "monolit" is the deprecated name of "monolith", accepted for one release.
RUN case "$MACHINARCHY_COMMAND" in api|controlmanager|monolith|monolit) ;; \
      *) echo "MACHINARCHY_COMMAND must be api, controlmanager or monolith (use --target cli for the CLI)" >&2; exit 1 ;; esac
COPY --from=web /src/web/dist ./web/dist
COPY --from=web /web-notices.txt /tmp/
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    command=$MACHINARCHY_COMMAND; [ "$command" = monolit ] && command=monolith; \
    GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
      -ldflags="-s -w -X ${BUILDINFO}.Version=${VERSION} -X ${BUILDINFO}.Commit=${COMMIT} -X ${BUILDINFO}.BuildTime=${BUILD_TIME}" \
      -o /out/machinarchy ./cmd/"$command" \
    && install -d -m 0700 /out/rootfs/data \
    && install -d /out/licenses && cp LICENSE NOTICE /out/licenses/ \
    && scripts/release/third-party-notices.sh go ./cmd/"$command" "$TARGETOS/$TARGETARCH" > /out/licenses/THIRD_PARTY_NOTICES.txt \
    && cat /tmp/web-notices.txt >> /out/licenses/THIRD_PARTY_NOTICES.txt

FROM build AS build-cli
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
      -ldflags="-s -w -X ${BUILDINFO}.Version=${VERSION} -X ${BUILDINFO}.Commit=${COMMIT} -X ${BUILDINFO}.BuildTime=${BUILD_TIME}" \
      -o /out/machinarchy ./cmd/machinarchy \
    && install -d /out/licenses && cp LICENSE NOTICE /out/licenses/ \
    && scripts/release/third-party-notices.sh go ./cmd/machinarchy "$TARGETOS/$TARGETARCH" > /out/licenses/THIRD_PARTY_NOTICES.txt

# gcr.io/distroless/static-debian12:nonroot
FROM gcr.io/distroless/static-debian12@sha256:d75cdd72874d4790092fcb1b058493ecf6bb5bf2b2b897045b00ff01d91843f2 AS cli
COPY --from=build-cli /out/machinarchy /machinarchy
COPY --from=build-cli /out/licenses /licenses
USER 65532:65532
ENTRYPOINT ["/machinarchy"]

# Default target: the server process selected by MACHINARCHY_COMMAND.
# gcr.io/distroless/static-debian12:nonroot
FROM gcr.io/distroless/static-debian12@sha256:d75cdd72874d4790092fcb1b058493ecf6bb5bf2b2b897045b00ff01d91843f2 AS server
COPY --from=build-server /out/machinarchy /machinarchy
COPY --from=build-server /out/licenses /licenses
# Copy the parent so /data keeps its 0700 mode (the SQLite store requires it).
COPY --from=build-server --chown=65532:65532 /out/rootfs/ /
COPY --from=executors /executors /usr/local/lib/machinarchy/executors
ENV MACHINARCHY_ENVIRONMENT=production \
    MACHINARCHY_LISTEN_ADDR=:8080 \
    MACHINARCHY_EXECUTOR_DIR=/usr/local/lib/machinarchy/executors \
    MACHINARCHY_DATABASE_ENGINE=sqlite \
    MACHINARCHY_DATABASE_PATH=/data/machinarchy.db \
    MACHINARCHY_SHUTDOWN_TIMEOUT=25s
EXPOSE 8080
USER 65532:65532
STOPSIGNAL SIGTERM
# The binary probes its own /healthz/ready (the image has no shell or curl).
HEALTHCHECK --interval=15s --timeout=5s --start-period=30s --retries=3 CMD ["/machinarchy", "healthcheck"]
ENTRYPOINT ["/machinarchy"]
