#!/usr/bin/env bash
set -euo pipefail
ROOT=${ROOT:-/tmp/agent-text-eval}
chmod +x "$ROOT/grade-one.sh"
for task in T1 T2; do
  for arm in A B C; do
    for rep in 1 2 3; do
      [ -s "$ROOT/logs/$task-$arm-$rep/exit_code" ] && echo "$task $arm $rep"
    done
  done
done | xargs -P 4 -n 3 "$ROOT/grade-one.sh"
