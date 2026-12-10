package imageproc

import (
	"bytes"
	"fmt"
	"image"
	"io"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gen2brain/webp"
)

// webpBenchSizes cover the thumbnail path (200x282), the common page sprite
// (2000x2000) and the largest sheet worth pricing. The 4000x4000 case exists
// for manual runs; scripts/bench_guard.sh deliberately omits it because a
// single pure-Go encode is slower than the guard's whole benchtime.
var webpBenchSizes = []struct {
	name   string
	width  int
	height int
}{
	{"200x282", 200, 282},
	{"1000x1000", 1000, 1000},
	{"2000x2000", 2000, 2000},
	{"4000x4000", 4000, 4000},
}

type webpBenchFixture struct {
	name    string
	img     *image.NRGBA
	encoded []byte
}

var (
	webpFixturesOnce sync.Once
	webpFixtures     []webpBenchFixture
	webpFixturesErr  error
)

// webpBenchFixtures builds one deterministic image per size and encodes it once
// with the codec that this test binary loaded. Encoding happens in setup, so
// fixture cost never lands in the measured ns/op.
func webpBenchFixtures(b *testing.B) []webpBenchFixture {
	b.Helper()
	webpFixturesOnce.Do(func() {
		for _, size := range webpBenchSizes {
			img := patternImage(size.width, size.height)
			var buf bytes.Buffer
			if err := webp.Encode(&buf, img, webp.Options{Quality: 80}); err != nil {
				webpFixturesErr = fmt.Errorf("encode %s fixture: %w", size.name, err)
				return
			}
			webpFixtures = append(webpFixtures, webpBenchFixture{
				name:    size.name,
				img:     img,
				encoded: buf.Bytes(),
			})
		}
	})
	if webpFixturesErr != nil {
		b.Fatal(webpFixturesErr)
	}
	return webpFixtures
}

func webpBenchFixtureNamed(b *testing.B, name string) webpBenchFixture {
	b.Helper()
	for _, f := range webpBenchFixtures(b) {
		if f.name == name {
			return f
		}
	}
	b.Fatalf("no fixture named %q", name)
	return webpBenchFixture{}
}

// patternImage writes gradients plus a high-frequency term so the encoder has
// real work to do (a flat image would measure header handling).
func patternImage(width, height int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		row := img.Pix[y*img.Stride:]
		for x := range width {
			i := x * 4
			row[i+0] = uint8((x * 255) / width)
			row[i+1] = uint8((y * 255) / height)
			row[i+2] = uint8((x ^ y) * 7)
			row[i+3] = 255
		}
	}
	return img
}

// benchCodecBackend records which implementation the benchmark binary actually
// uses, so raw benchmark output is never ambiguous (run with -tags nodynamic
// for the pure-Go numbers, or LD_LIBRARY_PATH for the system library).
func benchCodecBackend() string {
	if webp.Dynamic() == nil {
		return "libwebp"
	}
	return "purego"
}

func BenchmarkWebPDecodeConfig(b *testing.B) {
	for _, f := range webpBenchFixtures(b) {
		b.Run(benchCodecBackend()+"/"+f.name, func(b *testing.B) {
			b.SetBytes(int64(len(f.encoded)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := webp.DecodeConfig(bytes.NewReader(f.encoded)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkWebPDecode(b *testing.B) {
	for _, f := range webpBenchFixtures(b) {
		b.Run(benchCodecBackend()+"/"+f.name, func(b *testing.B) {
			b.SetBytes(int64(len(f.encoded)))
			b.ReportAllocs()
			for b.Loop() {
				img, err := webp.Decode(bytes.NewReader(f.encoded))
				if err != nil {
					b.Fatal(err)
				}
				if img.Bounds().Dx() != f.img.Bounds().Dx() {
					b.Fatalf("decoded %v, want %v", img.Bounds(), f.img.Bounds())
				}
			}
		})
	}
}

func BenchmarkWebPEncode(b *testing.B) {
	for _, f := range webpBenchFixtures(b) {
		b.Run(benchCodecBackend()+"/"+f.name, func(b *testing.B) {
			b.SetBytes(int64(f.img.Bounds().Dx() * f.img.Bounds().Dy() * 4))
			b.ReportAllocs()
			for b.Loop() {
				if err := webp.Encode(io.Discard, f.img, webp.Options{Quality: 80}); err != nil {
					b.Fatal(err)
				}
			}
			// The fixture was encoded by the same backend, so the size is the
			// real q80/method-0 output size for this codec.
			b.ReportMetric(float64(len(f.encoded)), "encoded-B")
		})
	}
}

// BenchmarkWebPEncodeMethod compares the quality/speed trade-off. It exists as
// evidence for keeping DefaultMethod=4: changing the default requires the
// encoded size column, not just ns/op.
func BenchmarkWebPEncodeMethod(b *testing.B) {
	f := webpBenchFixtureNamed(b, "200x282")
	for _, method := range []int{0, 1, 2, 3, 4} {
		b.Run(fmt.Sprintf("%s/method%d", benchCodecBackend(), method), func(b *testing.B) {
			var buf bytes.Buffer
			if err := webp.Encode(&buf, f.img, webp.Options{Quality: 80, Method: method}); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if err := webp.Encode(io.Discard, f.img, webp.Options{Quality: 80, Method: method}); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(buf.Len()), "encoded-B")
		})
	}
}

// BenchmarkCrop measures the pre-encode crop stage: locating the opaque area in
// the decoded sprite and copying it into an NRGBA cell. Encode is excluded;
// BenchmarkCropDecoded is the end-to-end per-cell cost.
func BenchmarkCrop(b *testing.B) {
	data := benchmarkSprite(b)
	src, err := DecodeSprite(data)
	if err != nil {
		b.Fatal(err)
	}
	rect := image.Rect(0, 0, benchSpriteCellSize, benchSpriteCellSize)
	b.ReportAllocs()
	for b.Loop() {
		visible := opaqueBounds(src, rect)
		if visible.Empty() {
			b.Fatal("benchmark sprite cell is fully transparent")
		}
		_ = toNRGBA(src, visible)
	}
}

// BenchmarkCropParallel checks whether fanning out cells over a bounded worker
// pool helps. The HTTP handler already serves different cells concurrently, so
// this exists to size that concurrency and to prove the codec backend is safe
// under it, not to add an internal pool.
func BenchmarkCropParallel(b *testing.B) {
	data := benchmarkSprite(b)
	src, err := DecodeSprite(data)
	if err != nil {
		b.Fatal(err)
	}

	const batch = 20
	rects := make([]image.Rectangle, 0, batch)
	for cell := range batch {
		x := (cell % benchSpriteCells) * benchSpriteCellSize
		y := (cell / benchSpriteCells) * benchSpriteCellSize
		rects = append(rects, image.Rect(x, y, x+benchSpriteCellSize, y+benchSpriteCellSize))
	}

	for _, workers := range []int{1, 2, 4, 8} {
		b.Run(fmt.Sprintf("%s/workers=%d", benchCodecBackend(), workers), func(b *testing.B) {
			var failures atomic.Int32
			jobs := make(chan image.Rectangle)
			var wg sync.WaitGroup
			for range workers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for rect := range jobs {
						if _, err := CropDecoded(src, rect); err != nil {
							failures.Add(1)
						}
					}
				}()
			}

			b.ReportAllocs()
			for b.Loop() {
				for _, rect := range rects {
					jobs <- rect
				}
			}
			close(jobs)
			wg.Wait()

			if n := failures.Load(); n > 0 {
				b.Fatalf("%d concurrent crops failed", n)
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*batch), "ns/cell")
		})
	}
}
