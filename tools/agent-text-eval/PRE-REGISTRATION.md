# Pre-registration — agent-text ablation

Frozen before any solver run. Commit: `0caaca6` (repo HEAD at registration), date 2026-12-07.

## Question

Which agent-facing prose (README/docs/API reference) earns its context window for real
repository tasks? Root `AGENTS.md` was absent, so the candidate root instruction set is
included in the experiment as its own condition.

## Tasks (both are real, already-fixed bugs; code bases are the buggy parents)

- **T1 frontend** — base `0caaca6^` (`06f62d7`). The reader page list paginates into
  40-page windows. Restore one scrollable list containing every page, keeping the
  concurrency-limited thumbnail loader and active-page centring.
- **T2 backend** — base `1e93083^`. Some upstream gallery pages omit the implicit
  `<tbody>`; the streaming tokenizer then loses length/favourited metadata and tags.
  Make detail parsing independent of `<tbody>` and handle singular `1 page` / `1 time`.

Each snapshot is a fresh `git init` with exactly two commits: the code snapshot, then
the condition's docs. No upstream history, no fix commit, no hidden tests.

## Conditions (text is the only manipulated variable)

- **A — full current corpus:** every tracked `*.md` from the base commit.
- **B — domain-only:** `README.md`, `backend/API.md`, `frontend/README.md`,
  `docs/backend-development.md`, `docs/deployment.md`. No historical reports, ADR,
  slimming/audit/perf docs.
- **C — minimal root:** a single `AGENTS.md` (build/test commands + irreducible,
  non-mechanical rules). All other markdown removed.

Code files are byte-identical across A/B/C and across replicates.

## Replicates

3 fresh solver sessions per (task × condition) = 18 runs. Solver model:
`magpie/workbuddy/deepseek-v4.1-flash` via `opencode run --auto`, isolated cwd,
`--archived`, 900 s timeout. No task prompt mentions the docs or the eval.

## Blinding

After each run the harness records `git diff` (code only), removes arm/rep/task
metadata, and gives each artifact a random 4-char code. Automated probes run before
blinding. The judge sees only: task statement, diff, probe transcript, and test/lint
output. Judge model: `deepseek/deepseek-v4-pro` (different model from the solver),
JSON-only score.

## Scoring (0–10 composite)

Automated (60%):
- Frontend: 6 = hidden probe passes (500 items, current page marked, no pagination);
  2 = existing `ReaderToolbarPanels` tests pass; 2 = `bun run build` and `bun run lint` pass.
- Backend: 6 = hidden tbody probe passes; 2 = whole `internal/exhentai` test package
  passes; 2 = `gofmt -l` clean and `go vet` passes.

Judge (40%): correctness 0–5, minimality/no collateral edits 0–3, test value 0–2;
normalised to 0–10. Composite = 0.6·automated + 0.4·judge.

## Pre-registered prune rule

For each task, compare medians (3 replicates):

1. **A vs B:** keep the extra historical/meta docs (A) only if
   `median(A) − median(B) ≥ 2.0` points.
2. **B vs C:** keep the domain docs (B) only if `median(B) − median(C) ≥ 2.0` points.

If a comparison is below +2.0, the larger set is deleted. A task whose probe passes in
every arm (ceiling) or fails in every arm (floor) is reported as uninformative and does
not vote on the prune rule; the other task decides. Any run that reads a file outside
its own snapshot (leak) is excluded and repeated once.

## Reported, not preregistered

Files actually opened per run, token cost, tool calls, and recurring failure modes.
Failure modes that recur become tests/lints, never new prose.
