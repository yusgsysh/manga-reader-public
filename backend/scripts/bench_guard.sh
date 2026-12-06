#!/usr/bin/env bash
# Catastrophic-regression guard for the image, gallery-cache, list and parser
# hot paths. Thresholds are intentionally loose (3x-5x the local baseline):
# CI runners vary, and the goal is to catch an order-of-magnitude regression,
# not to police benchmark noise.
set -euo pipefail

cd "$(dirname "$0")/.."

# name:max_ns_per_op
LIMITS=(
  "BenchmarkGetMany20:1500000"
  "BenchmarkGetMany100:5000000"
  "BenchmarkCropDecoded:15000000"
  "BenchmarkCropSpriteCached:8000000"
  "BenchmarkBookshelfListColdPage:8000000"
  "BenchmarkScrapeGalleryDetails:1500000"
  "BenchmarkGalleryDetailsEndpoint:50000"
)

out="$(go test ./internal/gallerycache ./internal/imageproc ./internal/handler ./internal/exhentai \
  -run '^$' \
  -bench 'Benchmark(GetMany20|GetMany100|CropDecoded|CropSpriteCached|BookshelfListColdPage|ScrapeGalleryDetails|GalleryDetailsEndpoint)$' \
  -benchmem -benchtime=1s -count=1)"
echo "$out"

fail=0
for entry in "${LIMITS[@]}"; do
  name="${entry%%:*}"
  limit="${entry##*:}"
  # Match "BenchmarkName-16   1234   567890 ns/op".
  ns="$(awk -v n="$name" '$1 ~ "^"n"(-[0-9]+)?$" { print $3; exit }' <<<"$out")"
  if [[ -z "$ns" ]]; then
    echo "bench-guard: $name did not run" >&2
    fail=1
    continue
  fi
  if (( ns > limit )); then
    echo "bench-guard: $name = ${ns} ns/op exceeds ${limit} ns/op" >&2
    fail=1
  else
    echo "bench-guard: $name = ${ns} ns/op (limit ${limit})"
  fi
done
exit "$fail"
