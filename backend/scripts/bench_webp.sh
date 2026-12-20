#!/usr/bin/env bash
# WebP codec benchmark matrix: the same benchmarks under the pure-Go backend
# and under the system libwebp.
#
#   bash scripts/bench_webp.sh                  # native is optional
#   bash scripts/bench_webp.sh --require-libwebp
#   bash scripts/bench_webp.sh --require-libwebp --check-limits
#
# The pure-Go pass is forced with `-tags nodynamic`, which the dependency
# supports; it does not rely on the absence of a system library. The native
# pass points the process at unversioned libwebp.so/libwebpdemux.so symlinks
# (what gen2brain/webp dlopen()s) and first asserts that the library really
# loaded, so a typo cannot silently benchmark the fallback. If no system
# libwebp is found the native pass is reported as NOT EXECUTED (or fails with
# --require-libwebp) instead of being mistaken for a result.
#
# --check-limits applies the WebP/crop limits from scripts/bench_guard.sh to
# the benchmark output this script already produced, so CI does not have to
# run the same benchmarks a second time in the guard.
#
# Environment: BENCHTIME (default 1s), BENCH_COUNT (default 1),
# LIBWEBP_PATH / LIBWEBPDEMUX_PATH to point at specific shared objects.
set -euo pipefail

require_native=0
check_limits=0
for arg in "$@"; do
  case "$arg" in
    --require-libwebp) require_native=1 ;;
    --check-limits) check_limits=1 ;;
    *)
      echo "usage: $0 [--require-libwebp] [--check-limits]" >&2
      exit 2
      ;;
  esac
done

script_dir="$(cd "$(dirname "$0")" && pwd)"
cd "$script_dir/.."

benchtime="${BENCHTIME:-1s}"
count="${BENCH_COUNT:-1}"
bench_re='Benchmark(WebPDecodeConfig|WebPDecode|WebPEncode|WebPEncodeMethod|Crop|CropDecoded|CropSpriteCached|CropParallel)$'

echo "== environment =="
go version
echo "goos/goarch: $(go env GOOS)/$(go env GOARCH)"
echo "benchtime: ${benchtime} count: ${count}"
echo

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
bench_output="$tmp/benchmarks.txt"
: >"$bench_output"

run_guard() {
  if [[ "$check_limits" == 1 ]]; then
    bash "$script_dir/bench_guard.sh" --webp-only --input "$bench_output"
  fi
}

echo "== backend: purego (forced with -tags nodynamic) =="
mkdir -p "$tmp/parity"
WEBP_PARITY_DIR="$tmp/parity" \
  go test -tags nodynamic ./internal/imageproc -run '^TestBackendParity$' -v -count=1
go test -tags nodynamic ./internal/imageproc ./internal/handler \
  -run '^$' -bench "$bench_re" -benchmem -benchtime="$benchtime" -count="$count" \
  | tee -a "$bench_output"
echo

first_lib() {
  local pattern=$1
  if [[ -n "${2:-}" ]]; then
    printf '%s\n' "$2"
    return
  fi
  local candidates=()
  if command -v ldconfig >/dev/null 2>&1; then
    candidates+=($(ldconfig -p 2>/dev/null | awk -v p="$pattern" 'index($1, p)==1 {print $NF}'))
  fi
  for dir in /usr/lib64 /usr/lib/x86_64-linux-gnu /usr/lib/aarch64-linux-gnu /usr/lib /lib64 /lib; do
    for f in "$dir"/$pattern*; do
      [[ -e "$f" ]] && candidates+=("$f")
    done
  done
  local want
  case "$(go env GOARCH)" in
    amd64) want='x86-64' ;;
    arm64) want='aarch64' ;;
    *) want='' ;;
  esac
  local c
  for c in "${candidates[@]}"; do
    [[ -e "$c" ]] || continue
    if [[ -n "$want" ]] && command -v file >/dev/null 2>&1; then
      file -b "$c" | grep -q "$want" || continue
    fi
    printf '%s\n' "$c"
    return
  done
}

libwebp="$(first_lib libwebp.so "${LIBWEBP_PATH:-}")"
libdemux="$(first_lib libwebpdemux.so "${LIBWEBPDEMUX_PATH:-}")"

if [[ -z "$libwebp" || -z "$libdemux" ]]; then
  echo "== backend: system libwebp: NOT EXECUTED ==" >&2
  echo "system libwebp not found (need libwebp.so* and libwebpdemux.so*);" >&2
  echo "set LIBWEBP_PATH/LIBWEBPDEMUX_PATH or install the libwebp runtime package." >&2
  if [[ "$require_native" == 1 ]]; then
    echo "--require-libwebp was requested, failing." >&2
    exit 1
  fi
  run_guard
  exit 0
fi

ln -s "$(readlink -f "$libwebp")" "$tmp/libwebp.so"
ln -s "$(readlink -f "$libdemux")" "$tmp/libwebpdemux.so"

echo "== backend: system libwebp ($libwebp) =="
# Prove the native library loaded before trusting the timings below.
WEBP_REQUIRE_NATIVE=1 LD_LIBRARY_PATH="$tmp${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}" \
  go test ./internal/webpcodec -run '^TestLibWebPLoads$' -count=1 -v
echo
WEBP_PARITY_DIR="$tmp/parity" LD_LIBRARY_PATH="$tmp${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}" \
  go test ./internal/imageproc -run '^TestBackendParity$' -v -count=1
echo
LD_LIBRARY_PATH="$tmp${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}" \
  go test ./internal/imageproc ./internal/handler \
  -run '^$' -bench "$bench_re" -benchmem -benchtime="$benchtime" -count="$count" \
  | tee -a "$bench_output"
echo

run_guard
