// Package imageproc provides small image processing helpers used by the
// ExHentai image proxies (e.g. cropping a page thumbnail out of a sprite).
package imageproc

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"

	"github.com/gen2brain/webp"
)

// DefaultCropQuality is the WebP quality used for cropped page thumbnails.
const DefaultCropQuality = 80

// ErrOutOfBounds is returned when the requested crop rectangle is empty or not
// fully contained in the source image.
var ErrOutOfBounds = errors.New("crop rectangle out of bounds")

// alphaThreshold is the minimum alpha considered part of the visible thumbnail.
// ExHentai letterboxes page thumbnails inside their sprite cell with fully
// transparent padding; pixels below this value are treated as padding.
const alphaThreshold = 8

// ProbeSprite decodes only the WebP header and validates the sprite size.
// Callers use it to price the upcoming decode (width*height*4 bytes) before
// allocating. Compressed input is bounded upstream (30 MiB) but a 16383x16383
// WebP decodes to ~1 GB, so the check must happen before Decode.
const maxSpritePixels = 16_000_000

// ProbeSprite returns the sprite dimensions after enforcing maxSpritePixels.
func ProbeSprite(data []byte) (image.Config, error) {
	cfg, err := webp.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return image.Config{}, fmt.Errorf("decode sprite config: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxSpritePixels {
		return image.Config{}, fmt.Errorf("sprite dimensions too large: %dx%d", cfg.Width, cfg.Height)
	}
	return cfg, nil
}

// DecodeSprite decodes a full sprite into memory. The result is read-only as
// far as this package is concerned: concurrent CropDecoded calls may share
// one decoded sprite. ProbeSprite's size cap applies.
func DecodeSprite(data []byte) (image.Image, error) {
	if _, err := ProbeSprite(data); err != nil {
		return nil, err
	}
	src, err := webp.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode sprite: %w", err)
	}
	return src, nil
}

// CropDecoded crops rect out of an already-decoded sprite and re-encodes it as
// a WebP image. rect is expressed in the sprite's pixel coordinates (as parsed
// from the site's CSS background-position) and must be fully contained in the
// sprite bounds.
//
// Fully transparent padding around the cell content is trimmed so the returned
// thumbnail tightly bounds the page image, keeping consumers from rendering the
// transparent letterbox as a solid (white) border.
//
// Callers crop many cells of one sprite sheet, so they decode once with
// DecodeSprite and share that image across concurrent CropDecoded calls: that is
// what keeps a burst of grid thumbnails from decoding the same sheet once per
// cell.
func CropDecoded(src image.Image, rect image.Rectangle) ([]byte, error) {
	if rect.Empty() || !rect.In(src.Bounds()) {
		return nil, fmt.Errorf("%w: %v not in %v", ErrOutOfBounds, rect, src.Bounds())
	}

	// Find the visible part in the source's alpha plane before copying any
	// pixels: the decoded sprite already holds alpha at full resolution, so the
	// trim scan allocates nothing and the NRGBA cell below is the only
	// allocation (and the only copy) of the crop. Scanning the copied cell
	// instead would allocate the full cell and then a second, trimmed copy.
	visible := opaqueBounds(src, rect)
	if visible.Empty() {
		// Fully transparent cell: keep the requested rect, matching the
		// previous behaviour of encoding the untrimmed (empty) thumbnail.
		visible = rect
	}

	cell := toNRGBA(src, visible)

	var out bytes.Buffer
	// Method 0 is deliberate. gen2brain/webp only applies its DefaultMethod (4)
	// when Options is omitted entirely; passing an explicit Quality resets
	// Method to the zero value. Spelling 0 out preserves today's output bytes
	// and the thumbnail encoding time instead of silently switching this path
	// to the ~5x slower method-4 setting. BenchmarkWebPEncodeMethod records the
	// speed/size trade-off for every method.
	opts := webp.Options{Quality: DefaultCropQuality, Method: 0}
	if err := webp.Encode(&out, cell, opts); err != nil {
		return nil, fmt.Errorf("encode thumbnail: %w", err)
	}
	return out.Bytes(), nil
}

// toNRGBA copies the given region of src into a new opaquely-backed NRGBA image.
func toNRGBA(src image.Image, rect image.Rectangle) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	draw.Draw(dst, dst.Bounds(), src, rect.Min, draw.Src)
	return dst
}

// opaqueBounds returns the smallest rectangle within rect containing pixels
// whose alpha is at or above alphaThreshold. It returns image.Rectangle{} when
// the region is fully transparent.
//
// The fast paths read the alpha plane of the formats this package produces or
// receives (the WebP decoders yield NYCbCrA; callers may hand over NRGBA/RGBA).
// Other formats fall back to one conversion of the region.
func opaqueBounds(img image.Image, rect image.Rectangle) image.Rectangle {
	switch src := img.(type) {
	case *image.NYCbCrA:
		if len(src.A) == 0 {
			return rect
		}
		return alphaBounds(src.A, src.AStride, 1, src.Rect, rect)
	case *image.NRGBA:
		return alphaBounds(src.Pix[3:], src.Stride, 4, src.Rect, rect)
	case *image.RGBA:
		return alphaBounds(src.Pix[3:], src.Stride, 4, src.Rect, rect)
	case *image.YCbCr:
		// No alpha channel: every pixel is visible.
		return rect
	}

	// Unknown image type: convert once, then scan the converted cell. The scan
	// is in cell coordinates, so shift it back into the source coordinate space.
	cell := toNRGBA(img, rect)
	return alphaBounds(cell.Pix[3:], cell.Stride, 4, cell.Rect, cell.Rect).Add(rect.Min)
}

// alphaBounds scans the alpha bytes of pix (the first pixel's alpha is pix[0],
// one alpha byte every step bytes) for the visible extent of scan. pix belongs
// to an image whose bounds start at imgRect.Min; stride is that image's row
// stride.
func alphaBounds(pix []byte, stride, step int, imgRect, scan image.Rectangle) image.Rectangle {
	minX, minY, maxX, maxY := scan.Max.X, scan.Max.Y, scan.Min.X, scan.Min.Y

	for y := scan.Min.Y; y < scan.Max.Y; y++ {
		row := pix[(y-imgRect.Min.Y)*stride:]
		for x := scan.Min.X; x < scan.Max.X; x++ {
			if row[(x-imgRect.Min.X)*step] >= alphaThreshold {
				if x < minX {
					minX = x
				}
				if x >= maxX {
					maxX = x + 1
				}
				if y < minY {
					minY = y
				}
				if y+1 > maxY {
					maxY = y + 1
				}
			}
		}
	}

	if minX >= maxX || minY >= maxY {
		return image.Rectangle{}
	}
	return image.Rect(minX, minY, maxX, maxY)
}
