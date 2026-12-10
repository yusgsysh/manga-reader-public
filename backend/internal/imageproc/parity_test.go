package imageproc

import (
	"bytes"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"github.com/gen2brain/webp"
)

// TestBackendParity compares the pixels that the pure-Go and system-libwebp
// codecs produce for the same input. One test binary can only load one backend
// (gen2brain/webp chooses it in init), so scripts/bench_webp.sh and CI run this
// test twice with WEBP_PARITY_DIR pointing at the same directory: the first run
// writes its decoded output, the second compares against it.
//
// Encoded bytes are deliberately not compared: different libwebp versions may
// emit different bitstreams for the same pixels. Alpha must match exactly
// (WebP stores it losslessly); RGB is compared with a small tolerance for
// version-to-version quantization noise.
func TestBackendParity(t *testing.T) {
	dir := os.Getenv("WEBP_PARITY_DIR")
	if dir == "" {
		t.Skip("WEBP_PARITY_DIR not set; run via scripts/bench_webp.sh or CI")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	backend := "purego"
	if webp.Dynamic() == nil {
		backend = "libwebp"
	}
	other := "libwebp"
	if backend == "libwebp" {
		other = "purego"
	}

	const width, height = 96, 80
	src := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			a := uint8(255)
			switch {
			case x < 8 || y < 8:
				a = 0
			case x < 16 || y < 16:
				a = 96
			}
			src.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 2), G: uint8(y * 3), B: uint8((x ^ y) * 5), A: a})
		}
	}

	var encoded bytes.Buffer
	if err := webp.Encode(&encoded, src, webp.Options{Quality: 80, Method: 0}); err != nil {
		t.Fatalf("encode: %v", err)
	}
	decoded, err := webp.Decode(bytes.NewReader(encoded.Bytes()))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	got := toNRGBA(decoded, decoded.Bounds())

	if err := os.WriteFile(filepath.Join(dir, backend+".webp"), encoded.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, backend+".rgba"), got.Pix, 0o644); err != nil {
		t.Fatal(err)
	}

	otherPix, err := os.ReadFile(filepath.Join(dir, other+".rgba"))
	if os.IsNotExist(err) {
		t.Logf("%s artifact written; run the %s backend to compare", backend, other)
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	want := width * height * 4
	if len(otherPix) != want || len(got.Pix) != want {
		t.Fatalf("pixel buffer sizes = %d/%d, want %d", len(otherPix), len(got.Pix), want)
	}

	var sumRGB, maxRGB, maxAlpha int
	for i := 0; i < want; i += 4 {
		for c := 0; c < 3; c++ {
			d := absDiff(otherPix[i+c], got.Pix[i+c])
			sumRGB += d
			if d > maxRGB {
				maxRGB = d
			}
		}
		if d := absDiff(otherPix[i+3], got.Pix[i+3]); d > maxAlpha {
			maxAlpha = d
		}
	}
	meanRGB := float64(sumRGB) / float64(width*height*3)
	t.Logf("%s vs %s: mean RGB diff %.2f, max RGB diff %d, max alpha diff %d", other, backend, meanRGB, maxRGB, maxAlpha)

	if maxAlpha != 0 {
		t.Errorf("alpha differs between backends by up to %d; alpha must be lossless", maxAlpha)
	}
	if meanRGB > 3 || maxRGB > 40 {
		t.Errorf("RGB differs too much between backends: mean %.2f, max %d", meanRGB, maxRGB)
	}
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
