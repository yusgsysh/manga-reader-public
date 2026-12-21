# Manga Reader — single image: frontend embedded into the Gin binary.
#
# Build (context must be the repository root):
#   docker build -t manga-reader .
#
# Run (bind to loopback; authentication is always on, JWT_SECRET is optional
# and generated into the database on first boot when unset):
#   docker run -d -p 127.0.0.1:5173:8080 --env-file .env manga-reader
#
# Stages:
#   frontend   Bun builds the Vite production bundle
#   backend    that bundle is copied into internal/web/dist and compiled
#              into the Go binary (//go:embed), so the runtime container
#              serves API + static files from one process — no mounted
#              static files, no reverse proxy sidecar.
#
# Layer caching:
#   * manifest/lockfile copies come before source copies, so a source-only
#     change reuses the dependency layer.
#   * BuildKit cache mounts (Docker 23+ / buildx) keep Bun's download cache and
#     Go's build cache outside the image layers. They are shared between local
#     builds and self-hosted builders (a warm builder skips both downloads and
#     rebuilds). Exportable caches (`type=gha` / `type=registry`) still hold the
#     dependency layers themselves, so CI does not re-download either.

# ---- Frontend build ----
FROM oven/bun:1 AS frontend

WORKDIR /app

# Dependency layer (docker layer cache). patches/ must exist before install:
# package.json's patchedDependencies points at it, and
# `bun install --frozen-lockfile` fails without the patch files.
COPY frontend/package.json frontend/bun.lock ./
COPY frontend/patches ./patches
RUN --mount=type=cache,id=manga-bun-install,target=/root/.bun/install/cache,sharing=locked \
    bun install --frozen-lockfile

COPY frontend/ .

# Tag-translation database. EhTagTranslation publishes a new build roughly
# daily, so the image refreshes it at build time instead of shipping whatever
# was committed. TAG_DB_REV only feeds the layer key: CI passes the UTC date so
# the download (and the bundle build below it) refreshes once a day instead of
# being invalidated on every commit, while a plain `docker build` keeps the
# default and reuses the cached layer.
#
# The download is fail-soft on purpose: a third-party "latest release" URL is
# an unpinned dependency, and a GitHub outage must not block a release. On
# failure the committed snapshot in frontend/public/ ships instead, and the
# warning in the build log says which of the two is in the image.
ARG TAG_DB_REV=snapshot
RUN echo "tag database revision: ${TAG_DB_REV}" \
    && bun run db:update || echo "WARNING: tag database download failed; shipping the committed snapshot"

# Empty base URL → same-origin /api/*, independent of any local .env
ENV VITE_API_BASE_URL=""
RUN bun run build

# ---- Backend build ----
FROM golang:1.27-alpine AS builder

WORKDIR /src

# Module layer: no cache mount here on purpose — the downloaded modules must
# live in the layer so an exported image cache (gha / registry) restores them
# on a cold builder as well.
COPY exhentai/go.mod exhentai/go.sum /exhentai/
COPY backend/go.mod backend/go.sum ./
RUN go mod download

COPY exhentai/ /exhentai/
COPY backend/ .
# Drop whatever the checkout carries (placeholder or a stale local build)
# before installing the bundle from the frontend stage.
RUN rm -rf internal/web/dist
COPY --from=frontend /app/dist ./internal/web/dist

# Build static binary (modernc.org/sqlite is pure-Go, no CGO needed).
# GO_TAGS is empty by default; operators who want an explicitly pure-Go WebP
# backend pass --build-arg GO_TAGS='-tags nodynamic' (WEBP_BACKEND=purego then
# works, and the image needs no libwebp).
# The Go build cache is a mount: warm builders skip recompiling stdlib and
# unchanged packages, and it never bloats the layer cache. GOCACHE is
# concurrency-safe (content-addressed + atomic writes), so it is left at the
# default sharing=shared — locked would serialize parallel builds that share
# one builder.
ARG GO_TAGS=
RUN --mount=type=cache,id=manga-go-build,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build ${GO_TAGS} -trimpath -buildvcs=false -ldflags="-s -w" -o /out/manga-reader . \
    && CGO_ENABLED=0 go build ${GO_TAGS} -trimpath -buildvcs=false -ldflags="-s -w" -o /out/reset-admin ./cmd/reset-admin

# ---- Runtime stage ----
FROM alpine:latest

# libwebp is the native codec: a real C build whose DSP routines select SSE2,
# AVX2 or NEON at runtime. gen2brain/webp loads libwebp.so AND libwebpdemux.so
# through purego, so both runtime packages are required.
#
# INSTALL_LIBWEBP=0 builds the pure-Go variant used by CI to prove the fallback
# and the WEBP_BACKEND=libwebp failure path (and by operators who explicitly
# want a native-codec-free image).
#
# The unversioned libwebp.so/libwebpdemux.so symlinks are what the library asks
# dlopen for; the runtime packages only ship libwebp.so.7 / libwebpdemux.so.2.
#
# Note on CGO_ENABLED=0: purego imports dlopen/dlsym from the glibc soname
# "libdl.so.2", so the Go binary is dynamically linked and shows NEEDED
# libdl.so.2/libc.so.6/libpthread.so.0. Alpine has no such files, but musl
# resolves those imported symbols from its own loader/libc and starts the
# binary (verified in the WebP Native Runtime CI job). No glibc compatibility
# package or hand-made libc symlinks are installed.
ARG INSTALL_LIBWEBP=1

RUN apk add --no-cache ca-certificates tzdata \
    && if [ "$INSTALL_LIBWEBP" = "1" ]; then \
         apk add --no-cache libwebp libwebpdemux; \
       fi \
    && if [ "$INSTALL_LIBWEBP" = "1" ]; then \
         set -- /usr/lib/libwebp.so.*; \
         ln -sf "$(basename "$1")" /usr/lib/libwebp.so; \
         set -- /usr/lib/libwebpdemux.so.*; \
         ln -sf "$(basename "$1")" /usr/lib/libwebpdemux.so; \
       fi \
    && adduser -D -u 10001 appuser

WORKDIR /app
COPY --from=builder /out/manga-reader /app/manga-reader
COPY --from=builder /out/reset-admin /app/reset-admin

RUN mkdir -p /app/data && chown -R appuser:appuser /app

USER appuser

ENV EHENTAI_PORT=:8080
ENV MANGA_READER_DB_PATH=/app/data/manga-reader.db
# auto = prefer the system libwebp, warn and fall back to pure Go when it is
# missing. See WEBP_BACKEND in .env.example.
ENV WEBP_BACKEND=auto

VOLUME ["/app/data"]

EXPOSE 8080

# /healthz is deliberately exempt from JWT so container healthchecks work.
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1

ENTRYPOINT ["/app/manga-reader"]
