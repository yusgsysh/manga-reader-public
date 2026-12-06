#!/usr/bin/env bash
# Run one solver session: run-one.sh <T1|T2> <A|B|C> <1|2|3>
set -euo pipefail
TASK=$1; ARM=$2; REP=$3
ROOT=${ROOT:-/tmp/agent-text-eval}
DIR="$ROOT/snapshots/$TASK/$ARM/$REP"
OUT="$ROOT/logs/$TASK-$ARM-$REP"
MODEL=${MODEL:-magpie/workbuddy/deepseek-v4.1-flash}

mkdir -p "$OUT"

if [ "$TASK" = T1 ]; then
  PROMPT='You are working in an isolated checkout. Only modify files inside this directory; do not read or write anything outside it and do not use the network.

Bug report: in the reader, the page list paginates into 40-page windows with previous/next controls. Users expect to scroll the complete page list for large galleries, as it worked before. Restore full rendering of every page in one scrollable list, while keeping the existing concurrency-limited thumbnail loading and keeping the current page visible when the list opens. Do not change unrelated behaviour.

Run the relevant frontend tests, lint and production build. Leave your changes uncommitted. Finish with a short summary.'
else
  PROMPT='You are working in an isolated checkout. Only modify files inside this directory; do not read or write anything outside it and do not use the network.

Bug report: some gallery detail pages show 0 pages, 0 favourites and an empty tag list even though the HTML is valid. The only difference is that upstream omits the implicit <tbody> element. Make gallery-detail parsing independent of <tbody>, and parse singular counts such as "1 page" and "1 time". Preserve all other behaviour.

Run the backend tests and gofmt. Leave your changes uncommitted. Finish with a short summary.'
fi

cd "$DIR"
printf '%s\n' "$PROMPT" > "$OUT/prompt.txt"
set +e
timeout 900 opencode run --format json --auto --archived \
  -m "$MODEL" --title "agent-text-eval-$TASK-$ARM-$REP" \
  "$PROMPT" > "$OUT/run.json" 2> "$OUT/run.err"
code=$?
set -e

git -C "$DIR" add -A
git -C "$DIR" diff --cached --binary > "$OUT/diff.patch"
git -C "$DIR" diff --stat --cached > "$OUT/diffstat.txt"
printf '%s\n' "$code" > "$OUT/exit_code"
printf '%s\n' "$TASK $ARM $REP exit=$code diff=$(wc -c < "$OUT/diff.patch")B\n"
