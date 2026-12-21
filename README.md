# Manga Reader

Self-hosted, multi-user ExHentai web manga reader. One image serves the Go API
and the embedded React SPA.

- Backend: Go, Gin, Ent (SQLite by default, PostgreSQL optional), optional
  MinIO/S3 cache and ZIP archive.
- Images: system libwebp (SSE2/AVX2/NEON dispatch inside the C library) with a
  logged pure-Go fallback; see [docs/reports/webp-simd.md](docs/reports/webp-simd.md).
- Frontend: Bun, React 19, Vite, TypeScript, TanStack Query, comimi reader.

## Quick start

Requires Docker and Docker Compose.

```bash
cp .env.example .env          # every variable is documented there
docker compose up -d
```

Open `http://localhost:5173`. On first visit `/setup` creates the administrator.
Each account then adds its own ExHentai cookie under **Settings → Account**; the
server encrypts it per user. The image cache is optional: without
`IMAGE_CACHE_*` credentials the app proxies images live.

Update with `docker compose pull && docker compose up -d`.

## Local development

```bash
cd backend && go run .        # API on 127.0.0.1:8080 (API-only unless dist/ is embedded)
cd frontend && bun install && bun run dev
```

The frontend talks to `VITE_API_BASE_URL` (default `http://localhost:8080`).
Checks: `go test ./... && go vet ./...` in `backend/`, and
`bun run lint && bun run test && bun run build` in `frontend/`.

`go run .` serves the API only. To see the full app locally, build the SPA and
embed it: `cd frontend && bun run build && rm -rf ../backend/internal/web/dist
&& cp -r dist ../backend/internal/web/dist`, then run the backend. Schema
changes go in `internal/ent/schema` followed by `go generate ./internal/ent/...`;
CI fails if generated code is stale.

## Documentation

- [Architecture and invariants](docs/architecture.md): monolith decision, data
  isolation, cache semantics, sync model.
- [Deployment](docs/deployment.md): HTTPS, credentials, passkeys/TOTP, metrics,
  sad-panda troubleshooting.
- [HTTP API](backend/API.md): routes, payloads and validation rules.
- [Parser library](https://github.com/yusgsysh/e-hentai-parser): standalone Go
  package for E-Hentai and ExHentai HTML parsing.
- [Frontend](frontend/README.md): commands, layer boundaries, comimi patches.
- [Quadlet](deploy/quadlet/README.md): Podman deployment units.
- [Observability](deploy/observability/): Prometheus + Grafana stack.

CI lives in [`.github/workflows/ci.yml`](.github/workflows/ci.yml) (tests, image)
and [`.forgejo/workflows/`](.forgejo/workflows/) (self-hosted build/deploy).
