# Agent instructions

## Validate changes
- Backend: `cd backend && go test ./... && go vet ./...`
- Frontend: `cd frontend && bun run lint && bun run test && bun run build`

## Non-negotiable context
- ExHentai is a hostile upstream: classify permanent 4xx and do not add blanket
  retries. Per-user cookies are secrets; never log or share them.
- Image responses are user-private: keep `private` cache headers
  (`internal/ttl`), never a shared-cache header.
- Edit `backend/internal/ent/schema`, then `go generate ./internal/ent/...`;
  never hand-edit generated ent packages.
- SQLite is single-writer. Multi-instance deployments require PostgreSQL.
- Put behavior in tests and types; do not add prose that restates code.
