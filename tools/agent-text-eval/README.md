# Agent-text ablation harness

Reproduces the experiment in [`results/scorecard.md`](results/scorecard.md).

It snapshots two historical buggy commits, strips their git history, applies one
of three doc sets, runs three isolated solver sessions per (task × arm), grades
with hidden probes, and scores blind diffs with a different model.

```bash
export ROOT=/tmp/agent-text-eval       # any empty writable directory
bash tools/agent-text-eval/prepare.sh  # 18 snapshots
bash tools/agent-text-eval/run-all.sh  # 18 solver sessions (6 parallel)
bash tools/agent-text-eval/grade-all.sh
bash tools/agent-text-eval/judge-all.sh
node tools/agent-text-eval/analyze.mjs
```

Requirements: `opencode` configured with the solver and judge models, `go`,
`bun`, `jq`, `git`, and network access for the first `bun install` in each
frontend snapshot. `ROOT` defaults to `/tmp/agent-text-eval`.

Arms: **A** all markdown, **B** domain docs only, **C** only
[`minimal-root.md`](minimal-root.md). The prune rule is frozen in
[`PRE-REGISTRATION.md`](PRE-REGISTRATION.md); do not edit it after a run.
Raw scores, token counts and opened-file audits are in
[`results/summary.json`](results/summary.json).
