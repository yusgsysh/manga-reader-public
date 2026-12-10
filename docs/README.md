# Documentation

- [Architecture and invariants](architecture.md): monolith decision, data
  isolation, cache semantics, sync model, performance guardrails.
- [Deployment](deployment.md): TLS, credentials, admin bootstrap, passkeys/TOTP,
  health/metrics, sad-panda troubleshooting.
- [HTTP API](../backend/API.md): routes, payloads, validation.
- [WebP codec backends and SIMD](reports/webp-simd.md): the native libwebp
  default, the logged pure-Go fallback, startup ABI checks, and the benchmark
  evidence. An implementation note, not a specification.

Frontend notes: [frontend/README.md](../frontend/README.md). Podman units:
[deploy/quadlet/README.md](../deploy/quadlet/README.md).

Older performance/correctness reports were removed: their regressions are now
tests or benchmarks, and their numbers went stale. Git history keeps them.
`docs/reports/` holds implementation notes whose numbers must stay reproducible,
so each file states its date, measurement environment and how to rerun it.
