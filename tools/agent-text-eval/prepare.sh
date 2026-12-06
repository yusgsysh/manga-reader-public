#!/usr/bin/env bash
# Build 18 isolated snapshots: 2 tasks x 3 arms x 3 replicates.
set -euo pipefail

REPO=${REPO:-/home/abc/code/manga-reader-public}
ROOT=${ROOT:-/tmp/agent-text-eval}
AGENTS=${AGENTS:-$ROOT/minimal-root.md}

declare -A BASE=( [T1]="0caaca6^" [T2]="1e93083^" )

keep_b() {
  case "$1" in
    README.md|backend/API.md|frontend/README.md|docs/backend-development.md|docs/deployment.md|frontend/THIRD-PARTY-NOTICES.md)
      return 0 ;;
  esac
  return 1
}

for task in T1 T2; do
  base=$(git -C "$REPO" rev-parse "${BASE[$task]}")
  for arm in A B C; do
    for rep in 1 2 3; do
      dir="$ROOT/snapshots/$task/$arm/$rep"
      rm -rf "$dir"
      mkdir -p "$dir"
      git -C "$REPO" archive "$base" | tar -x -C "$dir"

      if [ "$arm" = B ] || [ "$arm" = C ]; then
        while IFS= read -r -d '' f; do
          rel=${f#"$dir"/}
          if [ "$arm" = B ] && keep_b "$rel"; then
            continue
          fi
          rm -f "$f"
        done < <(find "$dir" \( -type f -o -type l \) -name '*.md' -print0)
      fi

      if [ "$arm" = C ]; then
        cp "$AGENTS" "$dir/AGENTS.md"
        rm -f "$dir/frontend/API.md"
      fi

      git -C "$dir" init -q -b main
      git -C "$dir" config user.email "eval@local"
      git -C "$dir" config user.name "eval"
      git -C "$dir" add -A
      git -C "$dir" commit -q -m "snapshot"
      printf '%s base=%s md=%s\n' "$dir" "$base" "$(find "$dir" -name '*.md' | wc -l)"
    done
  done
done
