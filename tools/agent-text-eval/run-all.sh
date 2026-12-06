#!/usr/bin/env bash
# Run all outstanding solver sessions, 6 at a time. Restart-safe.
set -euo pipefail
ROOT=${ROOT:-/tmp/agent-text-eval}
chmod +x "$ROOT/run-one.sh"

jobs=()
for task in T1 T2; do
  for arm in A B C; do
    for rep in 1 2 3; do
      if [ -s "$ROOT/logs/$task-$arm-$rep/exit_code" ]; then
        echo "skip $task-$arm-$rep" >&2
      else
        jobs+=("$task $arm $rep")
      fi
    done
  done
done

if [ ${#jobs[@]} -eq 0 ]; then
  echo "nothing to do" >&2
  exit 0
fi

printf '%s\n' "${jobs[@]}" | xargs -P 6 -n 3 "$ROOT/run-one.sh"
