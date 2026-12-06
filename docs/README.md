# Documentation

- [Architecture and invariants](architecture.md): monolith decision, data
  isolation, cache semantics, sync model, performance guardrails.
- [Deployment](deployment.md): TLS, credentials, admin bootstrap, passkeys/TOTP,
  health/metrics, sad-panda troubleshooting.
- [HTTP API](../backend/API.md): routes, payloads, validation.

Frontend notes: [frontend/README.md](../frontend/README.md). Podman units:
[deploy/quadlet/README.md](../deploy/quadlet/README.md).

Historical performance/correctness reports were removed: their regressions are
now tests or benchmarks, and their numbers went stale. Git history keeps them.
