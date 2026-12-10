#!/usr/bin/env bash
# Catastrophic-regression guard for the image, gallery-cache, list and parser
# hot paths. Thresholds are intentionally loose (3x-5x the local baseline):
# CI runners vary, and the goal is to catch an order-of-magnitude regression,
# not to police benchmark noise.
#
# WebP benchmarks carry the backend in their sub-benchmark name
# (BenchmarkWebPDecode/libwebp/2000x2000 or .../purego/...), because the
# gen2brain/webp codec is chosen in init(): the name is the only trustworthy
# record of what the numbers measured. The limits are pure-Go upper bounds;
# the native backend is faster, so it passes them too. scripts/bench_webp.sh
# runs both backends explicitly and fails when libwebp was requested but not
# loaded.
set -euo pipefail

cd "$(dirname "$0")/.."

# name:max_ns_per_op. Names are awk regular expressions; the optional -N
# processor suffix is appended by the Go benchmark runner.
LIMITS=(
  "BenchmarkGetMany20:1500000"
  "BenchmarkGetMany100:5000000"
  "BenchmarkCropDecoded:15000000"
  "BenchmarkCropSpriteCached:8000000"
  "BenchmarkBookshelfListColdPage:8000000"
  "BenchmarkScrapeGalleryDetails:1500000"
  "BenchmarkGalleryDetailsEndpoint:50000"
  "BenchmarkCrop:3000000"
  "BenchmarkWebPDecodeConfig/(libwebp|purego)/200x282:200000"
  "BenchmarkWebPDecodeConfig/(libwebp|purego)/1000x1000:200000"
  "BenchmarkWebPDecodeConfig/(libwebp|purego)/2000x2000:200000"
  "BenchmarkWebPDecodeConfig/(libwebp|purego)/4000x4000:200000"
  "BenchmarkWebPDecode/(libwebp|purego)/200x282:8000000"
  "BenchmarkWebPDecode/(libwebp|purego)/1000x1000:120000000"
  "BenchmarkWebPDecode/(libwebp|purego)/2000x2000:450000000"
  "BenchmarkWebPDecode/(libwebp|purego)/4000x4000:1800000000"
  "BenchmarkWebPEncode/(libwebp|purego)/200x282:25000000"
  "BenchmarkWebPEncode/(libwebp|purego)/1000x1000:400000000"
  "BenchmarkWebPEncode/(libwebp|purego)/2000x2000:1500000000"
  "BenchmarkWebPEncode/(libwebp|purego)/4000x4000:6000000000"
  "BenchmarkCropParallel/(libwebp|purego)/workers=8:60000000"
)

# The 4000x4000 encode takes ~1.3s per iteration in pure Go, so its guard limit
# is wider than the others (~4.6x the local baseline) rather than a tighter 3x
# that a slower CI runner could trip on. Single-sample noise is acceptable
# here: the guard exists to catch order-of-magnitude regressions.
out="$(go test ./internal/gallerycache ./internal/imageproc ./internal/handler ./internal/exhentai \
  -run '^$' \
  -bench 'Benchmark(GetMany20|GetMany100|CropDecoded|CropSpriteCached|CropParallel|Crop|BookshelfListColdPage|ScrapeGalleryDetails|GalleryDetailsEndpoint|WebPDecodeConfig|WebPDecode|WebPEncode)$' \
  -benchmem -benchtime=1s -count=1)"
echo "$out"

fail=0
for entry in "${LIMITS[@]}"; do
  name="${entry%%:*}"
  limit="${entry##*:}"
  # Match "BenchmarkName-16   1234   567890 ns/op" and the sub-benchmark form
  # "BenchmarkName/size-16   1234   567890 ns/op".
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
