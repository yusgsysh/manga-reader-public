#!/usr/bin/env bash
# grade-one.sh <T1|T2> <A|B|C> <rep>
set -uo pipefail
TASK=$1; ARM=$2; REP=$3
ROOT=${ROOT:-/tmp/agent-text-eval}
DIR="$ROOT/snapshots/$TASK/$ARM/$REP"
OUT="$ROOT/logs/$TASK-$ARM-$REP"
RES="$OUT/grade.json"
[ -f "$RES" ] && exit 0

probe=0; existing=0; lintbuild=0; vet=0

if [ "$TASK" = T1 ]; then
  cp "$ROOT/probes/frontend/ReaderPageList.eval.test.tsx" \
     "$DIR/frontend/src/components/reader/ReaderPageList.eval.test.tsx"
  (cd "$DIR/frontend" && bunx vitest run src/components/reader/ReaderPageList.eval.test.tsx >/dev/null 2>&1) && probe=1
  (cd "$DIR/frontend" && bunx vitest run src/components/reader/ReaderToolbarPanels.test.tsx >/dev/null 2>&1) && existing=1
  (cd "$DIR/frontend" && bun run lint >/dev/null 2>&1 && bun run build >/dev/null 2>&1) && lintbuild=1
  vet=1
else
  cp "$ROOT/probes/backend/gallery_details_eval_test.go" \
     "$DIR/backend/internal/exhentai/gallery_details_eval_test.go"
  (cd "$DIR/backend" && go test ./internal/exhentai -run 'TestEvalProbe' -count=1 >/dev/null 2>&1) && probe=1
  (cd "$DIR/backend" && go test ./internal/exhentai -count=1 >/dev/null 2>&1) && existing=1
  unformatted=$(cd "$DIR/backend" && gofmt -l internal/exhentai)
  if [ -z "$unformatted" ] && (cd "$DIR/backend" && go vet ./internal/exhentai >/dev/null 2>&1); then
    vet=1
  fi
  lintbuild=$vet
fi

printf '{"task":"%s","arm":"%s","rep":%s,"probe":%s,"existing":%s,"lint_build":%s,"vet":%s}\n' \
  "$TASK" "$ARM" "$REP" "$probe" "$existing" "$lintbuild" "$vet" > "$RES"
cat "$RES"
