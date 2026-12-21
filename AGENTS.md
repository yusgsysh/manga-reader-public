# Agent instructions

## Validate changes

```bash
cd backend  && go test ./... && go vet ./...
cd exhentai && go test ./... && go vet ./...
cd frontend && bun run lint && bun run test && bun run build
```

Run the narrowest test that covers your change first. `go test ./...` (in both
`backend/` and `exhentai/`) and `bun run test` are the CI gates;
`backend/scripts/bench_guard.sh` guards the benchmarked hot paths.

## Non-negotiable context (not mechanically checkable)

- ExHentai is a hostile upstream. Classify permanent 4xx instead of retrying;
  never add a blanket retry. Per-user cookies are secrets: never log or share
  them, and never move them into the environment.
- Image responses are private library content. Keep `private` cache headers
  from `internal/ttl`; never emit a shared-cache header.
- The image object store is keyed by URL only (`imagecache.CacheKey`), so the
  bytes behind a key are shared between accounts: any authenticated user who
  knows a page/thumbnail URL can read it from the cache. That is an accepted
  trade-off, not an oversight: the objects are gallery images fetched from a
  shared upstream, and a per-user key would duplicate every byte and collapse
  the hit rate. If per-account image isolation ever becomes a requirement, the
  key must gain a user dimension together with an eviction story.
- SQLite is single-writer; multi-instance deployments require PostgreSQL.
- Encode behaviour in types and tests. If a rule can be checked, add the check
  instead of prose.

## Reference docs (read on demand, not authority)

`backend/API.md` is the HTTP contract. `docs/` holds deployment and design
notes. When code and prose disagree, code and tests win; fix the prose.
