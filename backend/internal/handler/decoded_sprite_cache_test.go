package handler

import (
	"context"
	"image"
	"testing"
	"time"

	"manga-reader/internal/membudget"
)

func testDecodedSprite(weight int64) *decodedSprite {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 0xff
	}
	return &decodedSprite{img: img, lease: &membudget.Lease{}, weight: weight}
}

func TestDecodedSpriteCacheHitAndLRU(t *testing.T) {
	now := time.Unix(1000, 0)
	c := &decodedSpriteCache{
		maxEntries: 2,
		maxWeight:  1000,
		ttl:        time.Minute,
		now:        func() time.Time { return now },
	}
	a, b, d := testDecodedSprite(10), testDecodedSprite(10), testDecodedSprite(10)
	c.put("a", a)
	c.put("b", b)

	got, ok := c.get("a")
	if !ok || got != a {
		t.Fatalf("get(a) = %v, %v; want a", got, ok)
	}
	got.lease.Release()

	// "a" was just used, so inserting "c" evicts the least recently used "b".
	c.put("c", d)
	if _, ok := c.get("b"); ok {
		t.Fatal("b should have been evicted")
	}
	if _, ok := c.get("a"); !ok {
		t.Fatal("a should still be cached")
	}
	if c.len() != 2 {
		t.Fatalf("len = %d, want 2", c.len())
	}
}

func TestDecodedSpriteCacheExpiry(t *testing.T) {
	now := time.Unix(1000, 0)
	c := &decodedSpriteCache{
		maxEntries: 4,
		maxWeight:  1000,
		ttl:        time.Minute,
		now:        func() time.Time { return now },
	}
	c.put("a", testDecodedSprite(10))

	now = now.Add(59 * time.Second)
	if _, ok := c.get("a"); !ok {
		t.Fatal("entry expired too early")
	}
	now = now.Add(2 * time.Second)
	if _, ok := c.get("a"); ok {
		t.Fatal("entry should have expired")
	}
	if c.len() != 0 {
		t.Fatalf("len = %d, want 0 after expiry", c.len())
	}
}

func TestDecodedSpriteCacheWeightLimit(t *testing.T) {
	c := &decodedSpriteCache{
		maxEntries: 10,
		maxWeight:  100,
		ttl:        time.Minute,
		now:        time.Now,
	}
	c.put("a", testDecodedSprite(60))
	c.put("b", testDecodedSprite(60)) // evicts a to stay under 100

	if _, ok := c.get("a"); ok {
		t.Fatal("a should have been evicted for weight")
	}
	if _, ok := c.get("b"); !ok {
		t.Fatal("b should be cached")
	}
	if c.weight != 60 {
		t.Fatalf("weight = %d, want 60", c.weight)
	}

	// A bitmap larger than the whole cache is not inserted.
	c.put("huge", testDecodedSprite(101))
	if _, ok := c.get("huge"); ok {
		t.Fatal("oversized sprite should not be cached")
	}
}

// A cached bitmap must be used without touching the sprite bytes. Passing
// invalid WebP proves the decode path was skipped.
func TestCropSpriteUsesCachedBitmap(t *testing.T) {
	s := &Server{}
	const url = "https://example.test/sprite.webp"
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 0xff
	}
	s.spriteCache.put(url, &decodedSprite{img: img, lease: &membudget.Lease{}, weight: 8 * 8 * 4})

	crop, err := s.cropSprite(context.Background(), url, []byte("not a webp"), image.Rect(0, 0, 8, 8))
	if err != nil {
		t.Fatalf("crop from cache: %v", err)
	}
	if len(crop) == 0 {
		t.Fatal("empty crop")
	}

	// A different URL is a miss and must try (and fail) to decode the bad bytes.
	if _, err := s.cropSprite(context.Background(), url+"?other", []byte("not a webp"), image.Rect(0, 0, 8, 8)); err == nil {
		t.Fatal("expected decode error for uncached invalid sprite")
	}
}

func BenchmarkCropSpriteCached(b *testing.B) {
	s := &Server{}
	const url = "https://example.test/sprite.webp"
	img := image.NewNRGBA(image.Rect(0, 0, 200, 200))
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 0xff
	}
	s.spriteCache.put(url, &decodedSprite{img: img, lease: &membudget.Lease{}, weight: 200 * 200 * 4})
	rect := image.Rect(0, 0, 200, 200)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.cropSprite(context.Background(), url, nil, rect); err != nil {
			b.Fatal(err)
		}
	}
}
