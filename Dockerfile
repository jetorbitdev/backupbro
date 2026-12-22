# syntax=docker/dockerfile:1.7
# BackupBro: engine (Go) + panel (Bun/Hono) + restic dan alat dump database dalam satu image.

ARG ALPINE_VERSION=3.22

FROM golang:1.25-alpine AS engine
ARG VERSION=dev
WORKDIR /src
COPY engine/go.mod engine/go.sum ./
RUN go mod download
COPY engine/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/bbengine ./cmd/bbengine

FROM oven/bun:1-alpine AS panel
ARG VERSION=dev
WORKDIR /src
COPY panel/package.json panel/bun.lock ./
RUN bun install --frozen-lockfile --production
COPY panel/ ./
RUN bun build ./src/index.tsx --compile --minify --sourcemap=none \
      --define "process.env.BB_VERSION='${VERSION}'" --outfile /out/bbpanel

# restic resmi, bukan paket Alpine: 0.18.0 di Alpine 3.22 gagal menyimpan
# snapshot --stdin-from-command dengan --stdin-filename bersubfolder.
# Versi dan checksum juga dipatok di install.sh (mode tanpa Docker): samakan.
FROM alpine:${ALPINE_VERSION} AS restic
ARG RESTIC_VERSION=0.20.0
ARG TARGETARCH
RUN set -eu; \
    case "${TARGETARCH:-amd64}" in \
      amd64) sum=0ccd9fa7885074a24603b051e01bf9bd8b5e45d6a1791e9d9887e9e9372107f7 ;; \
      arm64) sum=1188daded239bccb5952a01d2ad33e77a0d3dc34f9d9fc1e7fdda618d44938ef ;; \
      *) echo "arsitektur tidak didukung: ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    wget -qO /tmp/restic.bz2 "https://github.com/restic/restic/releases/download/v${RESTIC_VERSION}/restic_${RESTIC_VERSION}_linux_${TARGETARCH:-amd64}.bz2"; \
    echo "${sum}  /tmp/restic.bz2" | sha256sum -c -; \
    bunzip2 /tmp/restic.bz2; install -m 0755 /tmp/restic /out-restic

FROM alpine:${ALPINE_VERSION}
ARG VERSION=dev
LABEL org.opencontainers.image.title="BackupBro" \
      org.opencontainers.image.description="Panel backup VPS berbasis restic" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.licenses="MIT"
RUN apk add --no-cache \
      ca-certificates tzdata tini \
      rclone openssh-client \
      mariadb-client mariadb-connector-c postgresql17-client mongodb-tools sqlite \
      util-linux-misc libstdc++ libgcc \
  && mkdir -p /data /host
COPY --from=restic /out-restic /usr/local/bin/restic
COPY --from=engine /out/bbengine /usr/local/bin/bbengine
COPY --from=panel /out/bbpanel /usr/local/bin/bbpanel
ENV BB_DATA=/data \
    BB_HOST_ROOT=/host \
    BB_LISTEN=127.0.0.1:8080 \
    BB_PANEL_BIN=/usr/local/bin/bbpanel \
    RESTIC_CACHE_DIR=/data/cache \
    GOMEMLIMIT=96MiB
VOLUME ["/data"]
HEALTHCHECK --interval=60s --timeout=5s --start-period=20s CMD ["/usr/local/bin/bbengine", "healthcheck"]
ENTRYPOINT ["/sbin/tini", "--"]
CMD ["/usr/local/bin/bbengine", "serve"]
