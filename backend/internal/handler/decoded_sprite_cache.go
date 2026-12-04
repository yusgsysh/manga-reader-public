package handler

import (
	"container/list"
	"sync"
	"time"

	"manga-reader/internal/membudget"
)

// Decoded-sprite cache.
//
// A sprite sheet is decoded once per crop-cache miss. On a cold gallery, the
// browser requests many cells of the same sheet; singleflight collapses those
// concurrent decodes, but requests that arrive after the flight finished (a
// sequential scroll, or a burst larger than the first flight) would decode the
// same 4 MP sheet again. This small LRU keeps the decoded bitmap between
// flights so those later cells only pay for the crop.
//
// Each cached bitmap keeps its membudget lease reserved, so the cache can never
// hide more memory than the image budget already accounts for. The cache is
// additionally capped to a fraction of the budget (and to an absolute ceiling)
// to leave room for live decodes, and entries expire so a changed sprite sheet
// is picked up without a process restart.
const (
	decodedSpriteCacheTTL        = 30 * time.Second
	decodedSpriteCacheMaxEntries = 4
	decodedSpriteCacheMaxWeight  = 32 << 20 // 32 MiB absolute ceiling
)

type decodedSpriteCacheEntry struct {
	key       string
	sprite    *decodedSprite
	expiresAt time.Time
}

// decodedSpriteCache is a size- and time-bounded LRU. The zero value is ready
// to use: defaults are filled in on first write.
type decodedSpriteCache struct {
	mu    sync.Mutex
	items map[string]*list.Element
	lru   *list.List
	// weight is the sum of the logical bitmap weights currently held.
	weight int64

	// Overridable for tests.
	now        func() time.Time
	ttl        time.Duration
	maxEntries int
	maxWeight  int64
}

func (c *decodedSpriteCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *decodedSpriteCache) initLocked() {
	if c.items == nil {
		c.items = make(map[string]*list.Element)
	}
	if c.lru == nil {
		c.lru = list.New()
	}
	if c.ttl <= 0 {
		c.ttl = decodedSpriteCacheTTL
	}
	if c.maxEntries <= 0 {
		c.maxEntries = decodedSpriteCacheMaxEntries
	}
	if c.maxWeight <= 0 {
		c.maxWeight = decodedSpriteCacheWeightLimit()
	}
}

// decodedSpriteCacheWeightLimit picks the cache ceiling: 32 MiB, or a quarter
// of the memory budget when one is configured, whichever is smaller. Keeping
// the cache below the budget leaves room for in-flight decodes and downloads.
func decodedSpriteCacheWeightLimit() int64 {
	limit := int64(decodedSpriteCacheMaxWeight)
	if budget := membudget.Limit(); budget > 0 {
		if quarter := budget / 4; quarter < limit {
			limit = quarter
		}
	}
	if limit < 1 {
		return 1
	}
	return limit
}

// get returns a retained sprite for key and moves it to the front of the LRU.
// The caller must Release the lease when the crop is done. Expired entries are
// removed and reported as misses.
func (c *decodedSpriteCache) get(key string) (*decodedSprite, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return nil, false
	}
	entry := el.Value.(*decodedSpriteCacheEntry)
	if !c.clock().Before(entry.expiresAt) {
		c.removeLocked(el)
		return nil, false
	}
	c.lru.MoveToFront(el)
	entry.sprite.lease.Retain()
	return entry.sprite, true
}

// put inserts sprite unless the key is already present or the bitmap alone
// exceeds the cache ceiling. The cache takes its own lease reference; the
// caller keeps its existing reference for the in-flight crop.
func (c *decodedSpriteCache) put(key string, sprite *decodedSprite) {
	if sprite == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	if _, ok := c.items[key]; ok {
		return
	}
	if sprite.weight > c.maxWeight {
		return
	}

	now := c.clock()
	// Entries share a TTL and are inserted in time order, so expired entries
	// cluster at the back of the LRU.
	for el := c.lru.Back(); el != nil; {
		prev := el.Prev()
		if !now.Before(el.Value.(*decodedSpriteCacheEntry).expiresAt) {
			c.removeLocked(el)
		}
		el = prev
	}
	for len(c.items) >= c.maxEntries || c.weight+sprite.weight > c.maxWeight {
		el := c.lru.Back()
		if el == nil {
			break
		}
		c.removeLocked(el)
	}
	if c.weight+sprite.weight > c.maxWeight {
		return
	}

	sprite.lease.Retain()
	c.items[key] = c.lru.PushFront(&decodedSpriteCacheEntry{
		key:       key,
		sprite:    sprite,
		expiresAt: now.Add(c.ttl),
	})
	c.weight += sprite.weight
}

// removeLocked drops one entry and releases the cache's lease reference.
func (c *decodedSpriteCache) removeLocked(el *list.Element) {
	entry := el.Value.(*decodedSpriteCacheEntry)
	c.lru.Remove(el)
	delete(c.items, entry.key)
	c.weight -= entry.sprite.weight
	entry.sprite.lease.Release()
}

// len reports the number of live entries (diagnostics and tests).
func (c *decodedSpriteCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items)
}
