# Agent-text audit and ablation scorecard

Date: 2026-12-07 · base commit: `0caaca6` · pre-registration:
[`PRE-REGISTRATION.md`](../PRE-REGISTRATION.md)

## 1. What was in the repo

There was no `AGENTS.md`, no `CLAUDE.md`, no `.cursor` rules, and no skills
directory. The agent-facing corpus was entirely markdown: README, the HTTP API
reference, frontend notes, and seven docs (architecture ADR, backend notes,
deployment, plus four historical reports).

| File | Before (B) | After (B) | Classification |
|---|---:|---:|---|
| `README.md` | 17,699 | 2,221 | Feature list, directory tree, env table, CI tables restated code; kept quick start, dev commands, doc index |
| `frontend/README.md` | 27,289 | 3,031 | Patch diffs, keyboard map, routes, staleTime table restated code; kept commands, layer graph, patch workflow |
| `docs/adr-001-architecture-review.md` | 4,713 | 0 | Judgment with stale numbers; condensed into `docs/architecture.md` |
| `docs/backend-development.md` | 16,950 | 0 | Commands/Ent/TTL/metric tables restated code; cache semantics moved to `architecture.md` |
| `docs/deployment.md` | 10,310 | 4,086 | Auth/env/test duplication removed; edge, credentials, bootstrap, troubleshooting kept |
| `docs/correctness-audit.md` | 8,547 | 0 | Five fixed bugs now covered by regression tests |
| `docs/perf-baseline.md` | 19,408 | 0 | Machine-specific numbers; `bench_guard.sh` is the guard |
| `docs/slimming-report.md` | 4,204 | 0 | One-time analysis, no operational rule |
| `docs/sprite-expiration-issue.md` | 6,887 | 0 | Incident narrative; code + regression tests encode the fix |
| `docs/README.md` | 885 | 638 | Index updated |
| `AGENTS.md` | 0 | 1,089 | New root contract: commands + irreducible judgment |
| `docs/architecture.md` | 0 | 4,206 | Non-obvious invariants that tests cannot fully express |
| `backend/API.md` | 73,046 | 73,346 | Kept as the on-demand HTTP contract; route coverage now tested |
| `deploy/quadlet/*`, `THIRD-PARTY-NOTICES.md` | 20,785 | 20,785 | Ops runbooks / legal, not agent instructions |

Instructional prose (excluding the API contract, quadlet runbooks and legal
notice): **116,892 → 15,271 bytes (−86.9%)**. Unique markdown including the
retained contract: **210,723 → 109,402 bytes (−48.1%)**.

### Claim-level classification (representative)

| Claim group | Verdict | Disposition |
|---|---|---|
| Env-var table, defaults, validation ranges | restates `config.Load` + `.env.example` | deleted from README; equality test |
| Route inventory, auth requirements | restates router + middleware | deleted from prose; coverage test |
| "Only these routes are public" | enforceable | allowlist test |
| Frontend dependency direction | enforceable | import-graph test |
| "Never hand-edit generated Ent" | enforceable | `go generate` + clean-diff CI |
| Cache-Control values / staleTime table | restates `ttl` and `cacheConfig.ts` | deleted |
| Route table, keyboard map, patch diffs | restates code | deleted |
| Test counts (697/203), benchmark timings, line counts | stale one-off measurements | deleted with the reports |
| No-TTL/read-through cache, 10 s dedupe, refresh triggers | irreducible behaviour | kept in `architecture.md` |
| Per-user cookie isolation, LWW/tombstone sync | judgment + partial tests | kept, condensed |
| Modular-monolith decision + re-eval triggers | judgment | kept, condensed |
| sad-panda recovery order, trusted proxies | operational judgment | kept, condensed in deployment |

## 2. Rules converted to executable checks

| Former prose | Enforcement |
|---|---|
| README env-var table | `backend/internal/config/docs_test.go` compares every env read in code with `.env.example`; found `DATABASE_URL` and `LOG_LEVEL` missing on first run |
| API.md must list every endpoint | `backend/internal/handler/routes_docs_test.go` scans all four registration sites and fails on an undocumented route (67+ routes) |
| "Only these routes are public" | `backend/internal/auth/surface_test.go` pins the exact public allowlist |
| "Never edit generated Ent" | CI runs `go generate ./internal/ent/...` then `git diff --exit-code` |
| "Image responses are private" | `backend/internal/handler/cache_headers_test.go` rejects literal shared-cache headers |
| Frontend layer graph | `frontend/src/architecture.test.ts` (Vite `import.meta.glob`, no Node types) |
| Docs index / cross-links | `backend/internal/docscheck/links_test.go` |
| Hot-path performance | existing `backend/scripts/bench_guard.sh` in CI |

No new prose was added for any of these; the prose was deleted instead.
The checks were mutation-tested in place: adding an undocumented
`EVAL_FAKE_ENV` read failed the env test, deleting a route line failed the
route test, and a `lib → components` import failed the architecture test. Each
mutation was reverted.

Existing gates still pass after the prune: 727 Go tests / 47 packages,
215 frontend tests / 32 files, `go vet`, `gofmt`, oxlint and the production
build are green.

## 3. Ablation

Two real, already-fixed bugs were reverted in fresh single-commit snapshots:

- **T1 frontend** (`06f62d7`): reader page list paginates at 40 pages; restore
  one full list. Hidden probe: 500 items, current page marked, no pager.
- **T2 backend** (`f4f9809`): gallery-detail parser depends on implicit
  `<tbody>` and fails on singular counts. Hidden probe: tbody-less fixture plus
  `1 page` / `1 time`.

Conditions: **A** all markdown, **B** domain docs, **C** only a 1 KB
`AGENTS.md`. The exact C text used in the runs is preserved as
[`minimal-root.md`](../minimal-root.md) (726 B). The final repository
`AGENTS.md` is 1,089 B: it drops the Ent rule (now a CI drift check) and adds a
"docs are reference" paragraph. Three fresh solver sessions each
(deepseek-v4.1-flash), isolated
directories, no upstream history, no eval files. Automated probe (60%) plus a
blind judge (40%, GLM-5.3-Flash, different model).

| Task | A median | B median | C median | A−B | B−C | Informative? |
|---|---:|---:|---:|---:|---:|---|
| T1 frontend | 10.0 | 10.0 | 10.0 | 0.0 | 0.0 | no (ceiling) |
| T2 backend | 10.0 | 10.0 | 10.0 | 0.0 | 0.0 | no (ceiling) |

All 18 runs passed the hidden probe, the existing package tests, lint/vet and
build. The blind judge scored every patch 5/5 correctness, 3/3 minimality,
2/2 tests. The bugs were discoverable from code and tests; prose added nothing.

### What was actually opened

The harness logs every tool call. Of 18 runs:

- **16 opened or referenced no markdown at all.**
- 1 (T1-A-2) ran `rg` across `README.md` and `docs/` while searching for the
  page-list symbol; it did not read the API reference.
- 1 (T1-C-1) `cat AGENTS.md`, the auto-loaded root file.
- 0 runs read `backend/API.md`, `docs/*`, or the README directly.
- 0 leaks: no run accessed the original repository or another snapshot.

Only `AGENTS.md` is auto-loaded. Everything else is opt-in and was not opted
into. Extra docs therefore earned **zero** quality improvement; when a run did
sweep them, it cost tokens (T1 median input 45,931 vs 36,988 for C, +24%;
T2 33,034 vs 30,978, +6.6%).

## 4. Prune decision

The pre-registered threshold was +2.0 points for the larger set. Both tasks hit
the ceiling, so no larger set demonstrated any benefit; per the fallback, the
larger sets were removed:

- A-only historical reports and the ADR were deleted (their regressions live in
  tests/benchmarks; git history keeps the prose).
- B-only duplication in README, frontend notes, deployment and backend notes was
  deleted or condensed.
- The HTTP contract (`backend/API.md`) is retained as on-demand reference: it is
  the only place payload/validation contracts exist, it is not auto-loaded, and
  the ablation showed it is never pulled into context unless explicitly needed.
- The only auto-loaded agent text is now `AGENTS.md` (1,089 B): test commands
  plus rules that no check can express (hostile upstream, cookie secrecy,
  single-writer SQLite, "encode behaviour in tests").

## 5. Recurring failure modes → checks, not prose

| Failure mode | New guard |
|---|---|
| Env docs drift from config | config/env equality test |
| New route undocumented | route/doc scanner |
| Route accidentally made public | public allowlist test |
| Generated Ent edited by hand | `go generate` + clean-diff CI |
| Shared cache header on private images | handler header lint |
| Layer inversion | frontend import-graph test |
| Deleted doc leaves dead links | markdown link test |

Reproduce: `bash tools/agent-text-eval/run-all.sh` after
`bash tools/agent-text-eval/prepare.sh`; score with `analyze.mjs`. Raw
per-run results are in `tools/agent-text-eval/results/summary.json`.
