# WebP codec backends, SIMD and the native runtime

Implementation note, 2026-12. This replaces the earlier investigation that
concluded the image always used the pure-Go backend.

Scope: which WebP codec the image path runs, how the native backend is loaded
and verified, what SIMD does and does not mean here, and the numbers that
justified each change. Measurements are a snapshot from one machine, not a
contract. The contract is [`backend/scripts/bench_guard.sh`](../../backend/scripts/bench_guard.sh),
which runs in CI.

## Short version

- Default deployment: **system libwebp** via `purego` (C library, runtime
  SIMD dispatch), with the pure-Go wasm2go translation kept as a logged
  fallback. `CGO_ENABLED=0` is unchanged.
- The image installs `libwebp` + `libwebpdemux` and creates the two unversioned
  sonames `dlopen()` asks for. The runtime stage still has no compiler.
- `WEBP_BACKEND=auto` (default), `libwebp` (fail the boot if unavailable) and
  `purego` (requires a `-tags nodynamic` build).
- Startup runs a real encode/decode round trip. A loaded but ABI-incompatible
  library is fatal even in `auto` mode, because the dependency never falls back
  once it has loaded a library.
- Native encode/decode is 3–5× faster and allocates far less than the wasm2go
  path. The crop path also dropped one full-cell copy.
- Loading libwebp proves *a* SIMD-capable C build is running; it does **not**
  prove which instruction set (SSE2/SSE4.1/AVX2/NEON) the library picked.

## How the backend is selected

`github.com/gen2brain/webp` v0.6.4 chooses in package `init()`
(`webp_dynamic.go:230-269`):

1. `dlopen("libwebp.so")`, then `dlopen("libwebpdemux.so")` via purego with
   `RTLD_NOW|RTLD_GLOBAL`. Both must load (`purego_unix.go:14-30`).
2. On Linux it first checks that the executable has dynamic symbols
   (`isDynamicBinary()`, `purego_unix.go:32-51`); a fully static binary is
   rejected with "not a dynamic binary".
3. Only then is the unexported `dynamic` flag set. `Encode`, `Decode` and
   `DecodeConfig` all branch on that one flag (`webp.go:59-66`, `:93-100`,
   `:158-168`), so the process cannot mix backends and the choice cannot change
   at runtime.
4. `Dynamic()` only returns the loading error (`webp.go:235-238`). There is no
   exported setter or query for the flag.
5. `-tags nodynamic` removes the dynamic files and hard-codes the pure-Go path
   (`purego_other.go:12-14`). That build tag is the only reliable way to force
   pure Go; reading the private flag through `//go:linkname`/`unsafe` would be
   a fragile hack, so `WEBP_BACKEND=purego` requires the tag.

Because `isDynamicBinary()` only needs `.dynsym`, and purego's CGO-free Linux
imports (`dlfcn_nocgo_linux.go:11-19`) themselves force the Go linker to emit a
dynamic ELF, `CGO_ENABLED=0` binaries are dynamically linked. On glibc that is
ordinary; on musl the imported `dlopen`/`dlsym`/`pthread_*` symbols are resolved
from musl's own loader/libc, so no `libdl.so.2` file is required. This was
verified on the Alpine runtime; see *Runtime image*.

## Configuration and startup check

`backend/internal/webpcodec` owns `WEBP_BACKEND`:

| Value | Behaviour |
|---|---|
| `auto` (default) | Prefer system libwebp. If the libraries cannot be loaded: warn and use pure Go. If they load but fail the round trip: fail the boot. |
| `libwebp` | Require system libwebp. Missing library, ABI mismatch or a `nodynamic` build fails startup with a non-zero exit. |
| `purego` | Use the pure-Go backend. Requires a binary built with `-tags nodynamic`; otherwise startup fails with an explanation. |

The check is a real round trip (8×8 NRGBA, quality 80, one transparent pixel):
encode, decode, verify dimensions and alpha. This exercises
`WebPConfigInitInternal`/`WebPPictureInitInternal` with the ABI version the
dependency hard-codes, which a successful `dlopen` does not prove. The failure
message names the setting and the likely fix.

Logging (slog, `main.go`):

```text
INFO  WebP backend: libwebp backend=libwebp mode=auto arch=amd64
      library=libwebp.so demux_library=libwebpdemux.so libwebp_version=1.6.0
WARN  WebP backend: purego  backend=purego mode=auto arch=amd64
      reason="system libwebp unavailable: cannot load library: ..."
```

The native line is `INFO` like the rest of the startup banner
(`LOG_LEVEL=info`); a fallback is `WARN`, so it is visible at the default
`LOG_LEVEL=warn`. `libwebp_version` comes from `WebPGetEncoderVersion()`; it is
informational and never gates startup.

## ABI

`gen2brain/webp` v0.6.4 hard-codes (`webp.go:22-27`):

| Interface | Required version |
|---|---|
| encoder | `0x020f` |
| decoder | `0x0209` |
| demux | `0x0107` |

libwebp's own headers:

| libwebp | encoder ABI | decoder ABI | demux ABI |
|---|---|---|---|
| 1.3.2 / 1.4.0 | `0x020f` | `0x0209` | `0x0107` |
| 1.5.0 | `0x0210` | `0x0209` | `0x0107` |
| 1.6.0 (Alpine 3.25) | `0x0210` | `0x0210` | `0x0107` |

`WEBP_ABI_IS_INCOMPATIBLE(a,b)` in `src/webp/types.h` compares only the major
byte (`(a >> 8) != (b >> 8)`), so the `0x02xx` versions above are accepted. The
struct layouts the wrapper mirrors (`WebPConfig`, `WebPPicture`,
`WebPDecoderConfig`) did not change between 1.4 and 1.6; the `0x0210` encoder
bump came from `WebPAuxStats`, which the wrapper never requests. An old 0.x
library (major `0x01`) fails `WebPConfigInitInternal`, the round trip fails, and
startup is refused. Byte-identical output is not required: quality and decoded
pixels are what the tests compare.

## SIMD: what is actually claimed

libwebp's autotools build enables detection of SSE2, SSE4.1, AVX2 and NEON by
default (`configure.ac`, `--disable-*` not used by Alpine's APKBUILD). The
resulting library picks an implementation at runtime through `VP8GetCPUInfo`
(exported by the Alpine `.so`). We verified the native library is used and is
much faster, but the library does not expose which DSP path it selected, so:

- **Verified**: the native C library runs, encode/decode is 3–5× faster than
  the scalar wasm2go translation, and the outputs decode to the same pixels.
- **Not claimed**: that AVX2 (rather than SSE2/SSE4.1) was selected on a given
  host. That depends on the CPU and on the library build; both are outside the
  application's control.

The pure-Go backend has no SIMD: the WASM build is scalar (`rg -c
"i32x4|f32x4|v128|simd"` on the translated source returns 0), and the Go code
contains no assembly or `x/sys/cpu` dispatch.

## Runtime image

Runtime stage (`Dockerfile`):

- `apk add --no-cache libwebp libwebpdemux` (plus `libsharpyuv`, a package
  dependency). Installed size is about 0.6 MiB; no build toolchain, no CGO.
- `libwebp.so -> libwebp.so.7`, `libwebpdemux.so -> libwebpdemux.so.2`: the
  runtime packages only ship versioned files, while the wrapper asks for the
  unversioned names. The link target is derived from the installed files, so a
  soname bump does not silently create a dangling link.
- No glibc compatibility package and no hand-made `libdl.so.2` symlink: musl
  resolves purego's glibc-style imports itself (see above).
- `ARG INSTALL_LIBWEBP=0` builds the pure-Go variant (CI uses it to test the
  fallback and the forced-libwebp failure path).

CI (`WebP Native Runtime`) builds the real image, asserts the libraries and
symlinks, shows the binary's interpreter/`NEEDED` entries, boots it with
`LOG_LEVEL=info`, and requires `WebP backend: libwebp` in the logs. It also
boots the no-libwebp image: `auto` must warn and serve, `WEBP_BACKEND=libwebp`
must exit non-zero.

## Measurements

Environment: Intel i7-10875H (16 logical CPUs), linux/amd64, Go 1.27.4,
gen2brain/webp v0.6.4, system libwebp 1.6.0, `-benchtime=1s -count=1`,
`benchmem`. The pure-Go pass is forced with `-tags nodynamic`; the native pass
sets `LD_LIBRARY_PATH` to unversioned symlinks and first asserts
`webp.Dynamic() == nil`. Raw output is produced by `scripts/bench_webp.sh`.

### Encode/decode by size (ns/op, B/op, allocs/op)

| Benchmark | Size | pure Go | system libwebp | speedup |
|---|---|---:|---:|---:|
| DecodeConfig | 200×282 | 14.5 µs / 143 608 B / 235 | 1.15 µs / 1 016 B / 12 | 12.6× |
| DecodeConfig | 2000×2000 | 13.4 µs / 143 608 B / 235 | 1.10 µs / 1 016 B / 12 | 12.2× |
| Decode | 200×282 | 1.45 ms / 483 KB / 246 | 0.46 ms / 161 KB / 26 | 3.2× |
| Decode | 1000×1000 | 23.4 ms / 6.9 MB / 259 | 5.05 ms / 2.7 MB / 34 | 4.6× |
| Decode | 2000×2000 | 87.7 ms / 24.9 MB / 260 | 19.7 ms / 10.7 MB / 37 | 4.5× |
| Decode | 4000×4000 | 376.7 ms / 97.8 MB / 264 | 83.2 ms / 43.1 MB / 42 | 4.5× |
| Encode | 200×282 | 4.93 ms / 1.9 MB / 235 | 1.25 ms / 1.4 KB / 35 | 4.0× |
| Encode | 1000×1000 | 73.7 ms / 14.4 MB / 234 | 15.7 ms / 1.4 KB / 32 | 4.7× |
| Encode | 2000×2000 | 329.7 ms / 104.8 MB / 235 | 65.8 ms / 1.5 KB / 32 | 5.0× |
| Encode | 4000×4000 | 1372 ms / 416.8 MB / 235 | 271.3 ms / 1.9 KB / 32 | 5.1× |

The pure-Go encoder allocates a fresh WASM instance per call, which is why its
B/op grows to hundreds of megabytes on large sheets; the native path allocates
only the output buffer and small bookkeeping. Peak memory during a 4000×4000
encode is therefore dominated by the source image on the native path.

### Crop path (2000×2000 sprite, 200×200 cell)

`BenchmarkCropDecoded` (crop + trim + encode, one decode shared) before/after
the crop change; `BenchmarkCropSpriteCached` is the handler cache path (fully
opaque cell, no trim). Median of 3 runs on the same machine:

| Benchmark | Backend | Before | After | B/op before → after |
|---|---|---:|---:|---:|
| CropDecoded | pure Go | 3.32 ms / 241 allocs | 3.30 ms / 239 allocs | 1 946 464 → 1 782 560 |
| CropDecoded | libwebp | 1.266 ms / 40 allocs | 1.182 ms / 38 allocs | 314 189 → 150 245 |
| CropSpriteCached | pure Go | 3.41 ms / 239 allocs | 3.54 ms / 239 allocs | unchanged (no trim) |
| CropSpriteCached | libwebp | 0.636 ms / 38 allocs | 0.627 ms / 38 allocs | unchanged (no trim) |

The change scans the decoded sprite's alpha plane (NYCbCrA `A`, or NRGBA/RGBA
alpha byte) to find the visible rect *before* allocating, then copies the cell
once. Before, it copied the whole cell and, when the letterbox was trimmed,
copied a second trimmed cell. Decode-once and the trim result are unchanged.
`BenchmarkCrop` (scan + one copy, no encode) is a stable 147 520 B / 2 allocs.

### Encode method (200×282, quality 80)

| Method | pure Go | libwebp | encoded size |
|---:|---:|---:|---:|
| 0 | 5.48 ms | 1.16 ms | 5 726 B |
| 1 | 7.21 ms | 1.45 ms | 5 888 B |
| 2 | 10.5 ms | 2.36 ms | 7 908 B |
| 3 | 24.5 ms | 3.92 ms | 5 504 B |
| 4 | 26.6 ms | 3.95 ms | 5 502 B |

Production stays on method 0. Two reasons:

1. `webp.Encode(w, img, Options{Quality: 80})` already selects method 0: the
   dependency only applies its `DefaultMethod = 4` when `Options` is omitted,
   and an explicit quality resets `Method` to the zero value (`webp.go:132-155`).
   Spelling `Method: 0` keeps today's bytes and avoids a silent 3.4× encode
   slowdown if upstream changes that default.
2. Method 3/4 save only 4% of the bytes (~224 B on this thumbnail) for 3.4× the
   encode time; methods 1/2 are slower *and* larger.

### Parallel cells

`BenchmarkCropParallel` crops 20 cells of one shared decoded sprite with a fixed
worker pool. ns per cell (pure Go / libwebp):

| workers | pure Go | libwebp |
|---:|---:|---:|
| 1 | 3.31 ms | 1.21 ms |
| 2 | 1.79 ms | 0.67 ms |
| 4 | 1.03 ms | 0.39 ms |
| 8 | 0.70 ms | 0.26 ms |

The backend is reentrant: each call builds its own `WebPConfig`/`WebPPicture`
(or decoder config), the WASM path builds a new module, and the purego callback
is read-only per call. `-race` tests and the 4/8-worker runs report no errors.
Scaling stops around 8 workers on 16 logical CPUs.

**No internal worker pool was added.** The handler already serves different
cell requests concurrently and shares one decoded sprite (`singleflight` +
`spriteCache`); adding a pool inside `CropDecoded` would nest concurrency on
top of that. The benchmark sizes the existing fan-out instead.

First-screen estimate (cold 2000×2000 decode + 20 thumbnail crops, no cache):
pure Go ≈ 88 ms + 20×3.3 ms ≈ 154 ms sequential; native ≈ 20 ms + 20×1.2 ms
≈ 44 ms sequential, or ≈ 25 ms when the crops overlap 8-way. Actual latency
also includes the upstream fetch.

## Correctness evidence

- Startup round trip on every boot (native and pure-Go paths).
- `TestLibWebPLoads` fails under `WEBP_REQUIRE_NATIVE=1` unless the system
  library actually loaded; `scripts/bench_webp.sh` runs it before native
  benchmarks.
- `TestBackendParity` runs in both backends and compares decoded pixels:
  mean/max RGB difference and exact alpha. On this machine/version the decoded
  outputs were identical (mean 0.0, max 0, max alpha 0). Encoded bytes are not
  compared, by design.
- Crop tests cover trimming, alpha preservation, fully transparent cells,
  boundary sizes, out-of-bounds, invalid data, oversized canvas headers and
  concurrent crops. CI runs the imageproc + webpcodec tests with no tags, with
  `-tags nodynamic`, and with the system library.
- `scripts/bench_guard.sh` covers Crop, CropDecoded, CropSpriteCached,
  DecodeConfig/Decode/Encode for 200×282, 1000×1000, 2000×2000 and 4000×4000,
  and CropParallel/8. The 4000×4000 limits are wider because a single pure-Go
  encode exceeds the guard's whole `-benchtime`.

## Reproduce

```bash
cd backend

# Both backends, parity test, full size matrix; native is marked NOT EXECUTED
# when the system library is absent (or fails with --require-libwebp).
bash scripts/bench_webp.sh
bash scripts/bench_webp.sh --require-libwebp

# Pure Go only, forced by the dependency's own build tag.
go test -tags nodynamic ./internal/imageproc -run '^$' \
  -bench 'Benchmark(WebPDecode|WebPEncode)' -benchmem

# The guard CI runs.
bash scripts/bench_guard.sh
```

## Open issues

- Cross-compiling the backend with `GOARCH` on a foreign builder can pick a
  glibc interpreter path, because the Go linker probes the build host. Build
  the image with buildx per target platform (a native/musl builder) or set
  `GO_LDSO` explicitly. CI publishes only the build platform's image today.
- `WEBP_BACKEND=purego` needs a separate binary (`-tags nodynamic`); the same
  image cannot change backend at runtime. This is a limitation of the
  dependency's `init()` design, not something to fake with `unsafe`.
- The library does not report the selected SIMD path. If that becomes a hard
  requirement, libwebp would need to expose its dispatch decision (upstream
  work), or the application could benchmark once at startup (not worth the
  boot cost).
- The Forgejo deploy workflow builds the image but does not run it; the GitHub
  `WebP Native Runtime` job is the runtime gate. Mirroring that smoke test in
  Forgejo would catch a broken deploy on the self-hosted path too.
