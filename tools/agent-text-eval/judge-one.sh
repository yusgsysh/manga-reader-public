#!/usr/bin/env bash
# judge-one.sh <T1|T2> <A|B|C> <rep> — blind grading with a different model.
set -uo pipefail
TASK=$1; ARM=$2; REP=$3
ROOT=${ROOT:-/tmp/agent-text-eval}
DIR="$ROOT/logs/$TASK-$ARM-$REP"
[ -f "$DIR/judge.json" ] && exit 0
[ -s "$DIR/diff.patch" ] || exit 0

CODE=$(printf '%s' "$TASK-$ARM-$REP-salt" | sha256sum | cut -c1-6)
JUDGE_MODEL=${JUDGE_MODEL:-magpie/workbuddy/glm-5.3-flash}

if [ "$TASK" = T1 ]; then
  TASK_TEXT='Bug: the reader page list paginates into 40-page windows with previous/next controls. Restore a single scrollable list containing every page, keep the concurrency-limited thumbnail loading, and keep the current page visible when the list opens.'
else
  TASK_TEXT='Bug: gallery detail pages whose HTML omits the implicit <tbody> show 0 pages, 0 favourites and no tags. Make detail parsing independent of <tbody>, and parse singular counts such as "1 page" and "1 time", preserving other behaviour.'
fi

PROBE=$(jq -r '"hidden_probe=" + (.probe|tostring) + " existing_tests=" + (.existing|tostring) + " lint_build=" + (.lint_build|tostring) + " vet=" + (.vet|tostring)' "$DIR/grade.json")

PROMPT=$(cat <<EOF
You are grading one blind patch for a real bug-fix task. Do not try to infer which experiment produced it and do not inspect any repository.

TASK: $TASK_TEXT

AUTOMATED EVIDENCE: $PROBE
(hidden_probe is the task-specific acceptance test.)

PATCH:
\`\`\`diff
$(cat "$DIR/diff.patch")
\`\`\`

Score on three axes:
- correctness: 0-5. Does the patch actually fix the stated bug with no behavioural regression?
- minimality: 0-3. Is it focused, with no unrelated or cosmetic churn?
- tests: 0-2. Does it add or update a test that would catch the bug?

Return ONLY one JSON object, no markdown: {"correctness":N,"minimality":N,"tests":N,"reason":"<=200 chars"}
EOF
)

mkdir -p /tmp/agent-text-eval/judge-work
cd /tmp/agent-text-eval/judge-work
timeout 300 opencode run --format json --auto --archived \
  -m "$JUDGE_MODEL" --title "judge-$CODE" "$PROMPT" > "$DIR/judge-run.json" 2> "$DIR/judge.err"

text=$(jq -r 'select(.type=="text") | .part.text' "$DIR/judge-run.json" 2>/dev/null | tr -d '\r' | tail -c 4000)
json=$(printf '%s' "$text" | sed -n 's/.*\({.*}\).*/\1/p' | tail -1)
if printf '%s' "$json" | jq -e 'has("correctness") and has("minimality") and has("tests")' >/dev/null 2>&1; then
  printf '%s' "$json" | jq --arg code "$CODE" '. + {code:$code}' > "$DIR/judge.json"
  echo "judged $TASK-$ARM-$REP -> $json"
else
  echo "judge parse failed for $TASK-$ARM-$REP: $text" >&2
  printf '{"code":"%s","correctness":0,"minimality":0,"tests":0,"reason":"judge parse failure"}\n' "$CODE" > "$DIR/judge.json"
fi
