package imageproc

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"sync"
	"testing"

	"github.com/gen2brain/webp"
)

// makeAlphaSprite builds an NRGBA image with a transparent border, encodes it
// as lossless WebP, and returns the encoded bytes.
func makeAlphaSprite(t *testing.T, size int, border int, c color.NRGBA) []byte {
	t.Helper()
	src := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := border; y < size-border; y++ {
		for x := border; x < size-border; x++ {
			src.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := webp.Encode(&buf, src, webp.Options{Lossless: true}); err != nil {
		t.Fatalf("encode sprite: %v", err)
	}
	return buf.Bytes()
}

func TestProbeSprite(t *testing.T) {
	cfg, err := ProbeSprite(makeSprite(t))
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if cfg.Width != 12 || cfg.Height != 4 {
		t.Fatalf("config = %dx%d, want 12x4", cfg.Width, cfg.Height)
	}
}

// webpHeader builds a 30-byte RIFF/VP8X header. DecodeConfig only needs the
// canvas size, which lets the size-cap test cover dimensions no real test
// fixture would allocate.
func webpHeader(width, height int) []byte {
	le24 := func(v int) []byte { return []byte{byte(v), byte(v >> 8), byte(v >> 16)} }
	var b bytes.Buffer
	b.WriteString("RIFF")
	b.Write([]byte{22, 0, 0, 0}) // file size - 8
	b.WriteString("WEBP")
	b.WriteString("VP8X")
	b.Write([]byte{10, 0, 0, 0}) // chunk size
	b.Write([]byte{0, 0, 0, 0})  // flags (ICCP/ALPHA/EXIF/XMP/ANIM + reserved)
	b.Write(le24(width - 1))
	b.Write(le24(height - 1))
	return b.Bytes()
}

func TestProbeSpriteRejectsOversizedCanvas(t *testing.T) {
	cfg, err := ProbeSprite(webpHeader(10, 10))
	if err != nil {
		t.Fatalf("probe small header: %v", err)
	}
	if cfg.Width != 10 || cfg.Height != 10 {
		t.Fatalf("config = %dx%d, want 10x10", cfg.Width, cfg.Height)
	}

	// 5000x5000 = 25M pixels, above maxSpritePixels, but only a header in memory.
	if _, err := ProbeSprite(webpHeader(5000, 5000)); err == nil {
		t.Fatal("expected the pixel cap to reject a 5000x5000 canvas")
	}
}

func TestProbeSpriteRejectsInvalidData(t *testing.T) {
	if _, err := ProbeSprite([]byte("not a webp")); err == nil {
		t.Fatal("expected an error for invalid data")
	}
}

func TestCropDecodedTrimsToOpaqueAreaAndKeepsAlpha(t *testing.T) {
	const size, border = 64, 3
	sprite := makeAlphaSprite(t, size, border, color.NRGBA{R: 220, G: 40, B: 40, A: 255})

	src, err := DecodeSprite(sprite)
	if err != nil {
		t.Fatalf("decode sprite: %v", err)
	}
	out, err := CropDecoded(src, image.Rect(0, 0, size, size))
	if err != nil {
		t.Fatalf("crop: %v", err)
	}

	img, err := webp.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decode crop: %v", err)
	}
	if got := img.Bounds().Size(); got.X != size-2*border || got.Y != size-2*border {
		t.Fatalf("trimmed size = %v, want %dx%d", got, size-2*border, size-2*border)
	}

	r, g, b, a := img.At((size-2*border)/2, (size-2*border)/2).RGBA()
	if a < 0xf000 {
		t.Errorf("center alpha = %d, want opaque", a)
	}
	if r < 0x8000 || r < 3*g || r < 3*b {
		t.Errorf("center pixel = (%d,%d,%d), want the red cell colour", r, g, b)
	}

	// Fully transparent input must keep the requested dimensions rather than
	// collapsing to a zero-sized image.
	blank := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	var buf bytes.Buffer
	if err := webp.Encode(&buf, blank, webp.Options{Lossless: true}); err != nil {
		t.Fatalf("encode blank sprite: %v", err)
	}
	blankSrc, err := DecodeSprite(buf.Bytes())
	if err != nil {
		t.Fatalf("decode blank sprite: %v", err)
	}
	out, err = CropDecoded(blankSrc, image.Rect(2, 2, 6, 6))
	if err != nil {
		t.Fatalf("crop blank: %v", err)
	}
	img, err = webp.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decode blank crop: %v", err)
	}
	if got := img.Bounds().Size(); got.X != 4 || got.Y != 4 {
		t.Errorf("blank crop size = %v, want 4x4", got)
	}
}

func TestCropDecodedBoundarySizes(t *testing.T) {
	const size = 9
	src := image.NewNRGBA(image.Rect(0, 0, size, size))
	for i := range size {
		src.SetNRGBA(i, i, color.NRGBA{R: 10, G: 200, B: 30, A: 255})
	}
	var sprite bytes.Buffer
	if err := webp.Encode(&sprite, src, webp.Options{Lossless: true}); err != nil {
		t.Fatalf("encode sprite: %v", err)
	}
	decoded, err := DecodeSprite(sprite.Bytes())
	if err != nil {
		t.Fatalf("decode sprite: %v", err)
	}

	rects := []image.Rectangle{
		image.Rect(0, 0, 1, 1),
		image.Rect(size-1, size-1, size, size),
		image.Rect(0, 0, 1, size),
		image.Rect(0, 0, size, 1),
		image.Rect(2, 2, 7, 8),
	}
	for _, rect := range rects {
		out, err := CropDecoded(decoded, rect)
		if err != nil {
			t.Fatalf("crop %v: %v", rect, err)
		}
		img, err := webp.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatalf("decode crop %v: %v", rect, err)
		}
		if got := img.Bounds().Size(); got.X == 0 || got.Y == 0 || got.X > rect.Dx() || got.Y > rect.Dy() {
			t.Errorf("crop %v produced size %v", rect, got)
		}
	}
}

// TestOpaqueBoundsMatchesConversion cross-checks the source-plane fast path
// against the previous implementation (convert the cell, scan it) for every
// image type it handles.
func TestOpaqueBoundsMatchesConversion(t *testing.T) {
	base := image.NewNRGBA(image.Rect(0, 0, 12, 10))
	for y := 2; y < 8; y++ {
		for x := 3; x < 9; x++ {
			base.SetNRGBA(x, y, color.NRGBA{R: 90, G: 90, B: 90, A: 255})
		}
	}
	rect := image.Rect(2, 1, 11, 9)

	naive := func(img image.Image) image.Rectangle {
		cell := toNRGBA(img, rect)
		b := cell.Bounds()
		minX, minY, maxX, maxY := b.Max.X, b.Max.Y, b.Min.X, b.Min.Y
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if _, _, _, a := cell.At(x, y).RGBA(); a>>8 >= alphaThreshold {
					minX, minY = min(minX, x), min(minY, y)
					maxX, maxY = max(maxX, x+1), max(maxY, y+1)
				}
			}
		}
		if minX >= maxX || minY >= maxY {
			return image.Rectangle{}
		}
		// The naive scan works in cell coordinates; opaqueBounds returns source
		// coordinates.
		return image.Rect(minX, minY, maxX, maxY).Add(rect.Min)
	}

	rgba := image.NewRGBA(base.Bounds())
	draw.Draw(rgba, rgba.Bounds(), base, image.Point{}, draw.Src)
	ycbcrA := image.NewNYCbCrA(base.Bounds(), image.YCbCrSubsampleRatio420)
	for y := 0; y < base.Bounds().Dy(); y++ {
		for x := 0; x < base.Bounds().Dx(); x++ {
			ycbcrA.A[ycbcrA.AOffset(x, y)] = base.NRGBAAt(x, y).A
		}
	}

	cases := map[string]image.Image{
		"nrgba":   base,
		"rgba":    rgba,
		"ycbcrA":  ycbcrA,
		"generic": struct{ image.Image }{base},
	}
	want := naive(base)
	for name, img := range cases {
		if got := opaqueBounds(img, rect); got != want {
			t.Errorf("%s: opaqueBounds = %v, want %v", name, got, want)
		}
	}
}

func TestCropDecodedConcurrent(t *testing.T) {
	const cells = 4
	const cellSize = 16
	sprite := image.NewNRGBA(image.Rect(0, 0, cells*cellSize, cellSize))

	var buf bytes.Buffer
	if err := webp.Encode(&buf, sprite, webp.Options{Lossless: true}); err != nil {
		t.Fatalf("encode sprite: %v", err)
	}
	src, err := DecodeSprite(buf.Bytes())
	if err != nil {
		t.Fatalf("decode sprite: %v", err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, cells*4)
	for i := range cells {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 4 {
				rect := image.Rect(i*cellSize, 0, (i+1)*cellSize, cellSize)
				out, err := CropDecoded(src, rect)
				if err != nil {
					errs <- err
					return
				}
				if _, err := webp.Decode(bytes.NewReader(out)); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent crop: %v", err)
	}
}
