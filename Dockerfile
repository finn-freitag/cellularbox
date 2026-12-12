# CellularBox dashboard image (web UI + REST API v1 + Android phone WebSocket gateway + SQLite).
#
#   docker build -t ghcr.io/finn-freitag/cellularbox --build-arg VERSION=v1.0.0 .
#   docker buildx build --platform linux/amd64,linux/arm64 .

FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN mkdir -p /src/internal/webui/dist && npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS build
ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY docs/ docs/
COPY internal/ internal/
COPY cmd/ cmd/
COPY --from=web /src/web/dist/ internal/webui/dist/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X github.com/finn-freitag/cellularbox/internal/version.Version=${VERSION}" \
    -o /out/cellularbox ./cmd/cellularbox
RUN mkdir -p /out/data/media /out/data/tmp

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/cellularbox /cellularbox
COPY --from=build --chown=10001:10001 /out/data /data
USER 10001:10001
ENV CELLULARBOX_LISTEN=:8080 \
    CELLULARBOX_DATA_DIR=/data \
    TMPDIR=/data/tmp
VOLUME ["/data"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 CMD ["/cellularbox", "healthcheck"]
ENTRYPOINT ["/cellularbox"]
