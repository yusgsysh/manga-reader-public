# Architecture and invariants

## Shape

A modular monolith: Go + Gin + Ent, SQLite by default and PostgreSQL optional,
MinIO/S3 for image and ZIP objects, React SPA embedded into the same binary.
This is a deliberate decision, not an unfinished split.

- One process keeps the transaction boundary, deployment unit and debug path
  short, which matches the self-hosted single-team target.
- Image decoding is CPU-heavy and runs in-process; decoded sprites are shared
  through a small in-memory LRU. Split it into workers only if P95 demands it.
- SQLite is single-writer and cannot back multiple instances. Multi-instance
  deployments must use PostgreSQL. New queries must work on both dialects.

Re-evaluate only if one of these becomes true: sustained >5k concurrent readers
or image QPS saturating CPU; multiple write regions; sync grows from progress to
collaborative editing; Ent generation/build time becomes unacceptable.

## Identity and data isolation

Authentication is mandatory for every `/api/*` route except the explicit
allowlist in `internal/auth` (enforced by `TestPublicAPISurfaceIsExact`).
A short-lived access JWT carries both `sub` and `user_id`; a separate opaque
refresh token is stored only as a hash and rotated on use. Every private table
stores `user_id` and every query derives it from the principal, never from
request input.

- Per-user ExHentai cookies are sealed with AES-256-GCM using a key derived from
  `JWT_SECRET`; only a summary is returned by the API. Logs never contain values.
- Gallery metadata and cached upstream images are shared across accounts;
  bookshelf, progress, prefill, tag preferences, passkeys and sync rows are not.
- The upstream has no user context. A cache key must never embed user identity or
  private URLs: keys are derived from the upstream URL alone, so the same object
  serves every account. `AGENTS.md` records that consequence explicitly.

## Upstream and cache semantics

`gallery_cache` has **no TTL and is read-through**. Once written it is trusted;
nothing refreshes on a timer. Online endpoints (`/api/gallery/*`) always go
upstream and never write the cache. Cached endpoints (`/api/gallery-cache/*`)
return a hit immediately and stream-fill on a miss.

- Concurrent identical upstream page/document requests are coalesced for 10 s
  (128 entries, 64 MiB body budget) in `internal/exhentai/fetchcache.go`. This is
  deduplication, not a durable cache.
- Cache refresh happens only on an explicit signal: a permanent image/URL
  failure, an expired sprite (404) during a thumbnail request, a changed `.gpc`
  page count, or a sparse page-metadata repair. 5xx is transient and must not
  trigger a refresh.
- Expired-sprite recovery is bounded to one request: refresh the gallery cache,
  re-resolve, fall back to a direct scrape when the document dedupe window still
  serves the old page, merge by index, retry once. Concurrent requests share the
  work by `galleryID:token:index`.
- Page URLs and thumbnail geometry merge by index (non-empty wins, empty keeps,
  never shrink); a page-count change replaces the whole record.
- Image bytes are private library content. Emit `private` cache headers from
  `internal/ttl`; never use a shared-cache header. Content-addressed MinIO
  responses are `private, max-age=31536000, immutable`; live proxies are
  `private, max-age=3600`; streams are `no-store`.
- Memory is bounded per cache, not globally: the decoded-sprite LRU has an
  entry and weight ceiling and the document dedupe window has a body budget,
  while in-flight decodes and 30 MiB image buffers are limited only by how many
  requests run concurrently. Size the container against peak concurrency; the
  former in-process global image budget was removed, so no global cap replaces
  this.
- WebP encode/decode runs on the codec resolved once at startup
  (`internal/webpcodec`): the system libwebp by default, or the pure-Go backend
  as a logged fallback (or an explicit `-tags nodynamic` build). A loaded
  library that fails its round trip is fatal; after `init()` the dependency
  never switches backends. See [reports/webp-simd.md](reports/webp-simd.md).

## Sync

Desktop peers connect outbound (NAT-friendly). A user-level sync key identifies
one account; private rows land under that key's account and pulls return only
that account's rows. Gallery cache is shared metadata: reads are shared across
accounts, while only an administrator sync key may write gallery cache rows or
prune the shared outbox tombstones (ordinary user keys can never mutate or
erase shared cache state).

Merge is per-row last-writer-wins on `updated_at`, deletes are tombstones, and a
first connection receives a full snapshot plus undelivered tombstones so deleted
rows cannot be resurrected. Changing `server_url` resets the cursor and forces a
full resync. SSE carries peer changes; local changes use `/api/events/changes`.

## Performance guardrails

The measured hot paths are WebP decode/crop, gallery list queries, page-list
parallel fetch, and detail parsing. Do not optimise by slogan: use the benchmark
guard (`backend/scripts/bench_guard.sh`, wired into CI) and compare before/after
on the same machine. `backend/scripts/bench_webp.sh` runs the codec matrix on
both WebP backends and refuses to present native numbers unless libwebp really
loaded. A shared decoded sprite is roughly 20× cheaper than re-decoding per
cell; the `(user_id, updated_at)` index is what keeps list pages from sorting
the user's whole table. Keep those properties covered by tests.
