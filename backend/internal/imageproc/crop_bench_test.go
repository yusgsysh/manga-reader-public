package imageproc

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"sync"
	"testing"

	"github.com/gen2brain/webp"
)

const (
	benchSpriteCells    = 10  // 10x10 = 100 page thumbnails
	benchSpriteCellSize = 200 // 200x200 px per cell
	benchSpritePad      = 4   // transparent letterbox, like ExHentai sprites
)

var (
	benchSpriteOnce sync.Once
	benchSpriteData []byte
	benchSpriteErr  error
)

// benchmarkSprite returns one realistic 2000x2000 WebP sprite shared by all
// benchmarks. Building it once keeps encode time out of the measurements.
func benchmarkSprite(b *testing.B) []byte {
	b.Helper()
	benchSpriteOnce.Do(func() {
		size := benchSpriteCells * benchSpriteCellSize
		img := image.NewNRGBA(image.Rect(0, 0, size, size))
		for cell := range benchSpriteCells * benchSpriteCells {
			cx := (cell % benchSpriteCells) * benchSpriteCellSize
			cy := (cell / benchSpriteCells) * benchSpriteCellSize
			for y := benchSpritePad; y < benchSpriteCellSize-benchSpritePad; y++ {
				for x := benchSpritePad; x < benchSpriteCellSize-benchSpritePad; x++ {
					img.SetNRGBA(cx+x, cy+y, color.NRGBA{
						R: uint8((x * 255) / benchSpriteCellSize),
						G: uint8((y * 255) / benchSpriteCellSize),
						B: uint8((cell * 37) % 255),
						A: 255,
					})
				}
			}
		}
		var buf bytes.Buffer
		if err := webp.Encode(&buf, img, webp.Options{Quality: 80}); err != nil {
			benchSpriteErr = fmt.Errorf("encode benchmark sprite: %w", err)
			return
		}
		benchSpriteData = buf.Bytes()
	})
	if benchSpriteErr != nil {
		b.Fatal(benchSpriteErr)
	}
	return benchSpriteData
}

func BenchmarkProbeSprite(b *testing.B) {
	data := benchmarkSprite(b)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ProbeSprite(data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeSprite(b *testing.B) {
	data := benchmarkSprite(b)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := DecodeSprite(data); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkCropDecoded measures the per-cell cost when one decoded sprite is
// shared across cells (the handler's intended usage).
func BenchmarkCropDecoded(b *testing.B) {
	data := benchmarkSprite(b)
	src, err := DecodeSprite(data)
	if err != nil {
		b.Fatal(err)
	}
	rect := image.Rect(0, 0, benchSpriteCellSize, benchSpriteCellSize)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := CropDecoded(src, rect); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkDecodeAndCropPerCell measures the naive path: decoding the whole
// sprite again for every cell. The delta against BenchmarkCropDecoded is the
// cost the sprite-sharing design avoids.
func BenchmarkDecodeAndCropPerCell(b *testing.B) {
	data := benchmarkSprite(b)
	rect := image.Rect(0, 0, benchSpriteCellSize, benchSpriteCellSize)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		src, err := DecodeSprite(data)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := CropDecoded(src, rect); err != nil {
			b.Fatal(err)
		}
	}
}
