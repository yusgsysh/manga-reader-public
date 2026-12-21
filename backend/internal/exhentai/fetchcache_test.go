package exhentai

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	parser "github.com/yusgsysh/e-hentai-parser"

	"manga-reader/internal/metrics"
)

func TestFetchOnce_CoalescesConcurrent(t *testing.T) {
	var calls atomic.Int32
	start := make(chan struct{})
	fetch := func(context.Context) (any, error) {
		calls.Add(1)
		<-start
		return "value", nil
	}

	client := &http.Client{}
	key := t.Name()

	const n = 8
	var wg sync.WaitGroup
	results := make([]any, n)
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			v, err := fetchOnce(context.Background(), client, key, fetch)
			if err != nil {
				t.Errorf("fetchOnce: %v", err)
				return
			}
			results[i] = v
		}(i)
	}
	close(start)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("fetch calls = %d, want 1 (coalesced)", got)
	}
	for i, v := range results {
		if v != "value" {
			t.Errorf("result[%d] = %v, want value", i, v)
		}
	}
}

func TestFetchOnce_ReusesWithinTTL(t *testing.T) {
	var calls atomic.Int32
	fetch := func(context.Context) (any, error) {
		return calls.Add(1), nil
	}

	client := &http.Client{}
	key := t.Name() + "-reuse"
	for range 3 {
		if _, err := fetchOnce(context.Background(), client, key, fetch); err != nil {
			t.Fatalf("fetchOnce: %v", err)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("fetch calls = %d, want 1 (fresh entries reused)", got)
	}
}

func TestFetchOnce_ExpiresAfterTTL(t *testing.T) {
	prev := fetchCacheTTL
	fetchCacheTTL = 20 * time.Millisecond
	t.Cleanup(func() { fetchCacheTTL = prev })

	var calls atomic.Int32
	fetch := func(context.Context) (any, error) {
		return calls.Add(1), nil
	}

	client := &http.Client{}
	key := t.Name() + "-expire"
	if _, err := fetchOnce(context.Background(), client, key, fetch); err != nil {
		t.Fatalf("fetchOnce: %v", err)
	}
	if _, err := fetchOnce(context.Background(), client, key, fetch); err != nil {
		t.Fatalf("fetchOnce: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("fetch calls = %d, want 1 before expiry", got)
	}

	time.Sleep(50 * time.Millisecond)
	if _, err := fetchOnce(context.Background(), client, key, fetch); err != nil {
		t.Fatalf("fetchOnce: %v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("fetch calls = %d, want 2 after expiry", got)
	}
}

func TestFetchOnce_DistinctKeysDoNotShare(t *testing.T) {
	var calls atomic.Int32
	fetch := func(context.Context) (any, error) {
		return calls.Add(1), nil
	}

	client := &http.Client{}
	if _, err := fetchOnce(context.Background(), client, t.Name()+"-a", fetch); err != nil {
		t.Fatalf("fetchOnce: %v", err)
	}
	if _, err := fetchOnce(context.Background(), client, t.Name()+"-b", fetch); err != nil {
		t.Fatalf("fetchOnce: %v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("fetch calls = %d, want 2 (distinct keys)", got)
	}
}

// TestFetchCacheIsBounded: values are parsed upstream documents keyed by
// request URL (user-controlled query strings), so an uncapped map would pin
// memory forever as distinct URLs are fetched.
func TestFetchCacheIsBounded(t *testing.T) {
	resetFetchCacheForTest()
	t.Cleanup(resetFetchCacheForTest)

	for i := range fetchCacheMaxEntries + 64 {
		setFetchEntry(fmt.Sprintf("bounded-test:%d", i), i)
	}

	fetchCacheMu.Lock()
	n := len(fetchCache)
	fetchCacheMu.Unlock()
	if n > fetchCacheMaxEntries {
		t.Fatalf("fetchCache holds %d entries, want <= %d", n, fetchCacheMaxEntries)
	}
}

// TestFetchCacheEntriesGaugeFollowsExpiry: the gauge is only written when an
// entry is inserted, so the lazy expiry delete must refresh it too. Otherwise
// a cache that stops receiving writes keeps reporting its last inserted size
// long after every entry has expired.
func TestFetchCacheEntriesGaugeFollowsExpiry(t *testing.T) {
	metrics.ResetForTest()
	prev := fetchCacheTTL
	fetchCacheTTL = 20 * time.Millisecond
	t.Cleanup(func() { fetchCacheTTL = prev })

	resetFetchCacheForTest()
	metrics.SetFetchCacheEntries(0)
	t.Cleanup(func() {
		resetFetchCacheForTest()
		metrics.SetFetchCacheEntries(0)
	})

	setFetchEntry("gauge-expire-test", "value")
	if want := "exhentai_fetchcache_entries 1"; !strings.Contains(gatherMetrics(t), want) {
		t.Fatalf("after insert: expected %q, got:\n%s", want, gatherMetrics(t))
	}

	time.Sleep(50 * time.Millisecond)
	if _, ok := getFetchEntry("gauge-expire-test"); ok {
		t.Fatal("entry should have expired")
	}
	if want := "exhentai_fetchcache_entries 0"; !strings.Contains(gatherMetrics(t), want) {
		t.Fatalf("after expiry: expected %q, got:\n%s", want, gatherMetrics(t))
	}
}

func resetFetchCacheForTest() {
	fetchCacheMu.Lock()
	fetchCache = make(map[string]fetchEntry)
	fetchCacheBytes = 0
	fetchCacheMu.Unlock()
}

// Production clients carry a stable counter identity instead of the pointer,
// and releasing a client drops only its own cached entries and retry gate.
func TestClientIdentityPersistsAcrossPointerReuseAndReleaseScopes(t *testing.T) {
	resetFetchCacheForTest()
	t.Cleanup(resetFetchCacheForTest)
	resetHealGate(t)

	first := newHTTPClient(nil)
	second := newHTTPClient(nil)
	if firstID, secondID := clientCacheID(first), clientCacheID(second); firstID == secondID {
		t.Fatalf("two clients share cache identity %q", firstID)
	}
	key1 := fetchCacheKey(first, "GET", "https://exhentai.org/g/1/a/")
	key2 := fetchCacheKey(second, "GET", "https://exhentai.org/g/1/a/")
	if key1 == key2 {
		t.Fatalf("distinct clients share fetch cache key %q", key1)
	}
	setFetchEntry(key1, []byte("first-user"))
	setFetchEntry(key2, []byte("second-user"))
	healGateFor(first).record(false)

	ReleaseClient(first)
	if _, ok := getFetchEntry(key1); ok {
		t.Fatal("released client's fetch cache entry survived")
	}
	if got, ok := getFetchEntry(key2); !ok || string(got.([]byte)) != "second-user" {
		t.Fatalf("other client cache entry = %v/%v, want preserved", got, ok)
	}
	if _, ok := healGates.Load(clientCacheID(first)); ok {
		t.Fatal("released client's heal gate survived")
	}
}

func TestFetchCacheByteBudget(t *testing.T) {
	prev := fetchCacheMaxBytes
	fetchCacheMaxBytes = 1024
	t.Cleanup(func() { fetchCacheMaxBytes = prev })
	resetFetchCacheForTest()
	t.Cleanup(resetFetchCacheForTest)

	// One body over the entire budget is returned by the fetch path but not
	// retained by the shared cache.
	oversized := make([]byte, 1025)
	setFetchEntry("oversized", oversized)
	if _, ok := getFetchEntry("oversized"); ok || fetchCacheBytes != 0 {
		t.Fatalf("oversized entry retained: bytes=%d", fetchCacheBytes)
	}

	first := make([]byte, 600)
	second := make([]byte, 600)
	setFetchEntry("first", first)
	setFetchEntry("second", second)
	fetchCacheMu.Lock()
	entries := len(fetchCache)
	bytesHeld := fetchCacheBytes
	fetchCacheMu.Unlock()
	if entries != 1 || bytesHeld != 600 {
		t.Fatalf("budget not enforced: entries=%d bytes=%d, want 1/600", entries, bytesHeld)
	}
	if _, ok := getFetchEntry("second"); !ok {
		t.Fatal("new entry should be retained while the old one is evicted")
	}

	// Replacing a key must not charge its previous body twice.
	setFetchEntry("second", []byte("small"))
	fetchCacheMu.Lock()
	bytesHeld = fetchCacheBytes
	fetchCacheMu.Unlock()
	if bytesHeld != 5 {
		t.Fatalf("bytes after replacement = %d, want 5", bytesHeld)
	}
}

func TestFetchCacheChargesTypedValues(t *testing.T) {
	prev := fetchCacheMaxBytes
	fetchCacheMaxBytes = 1024
	t.Cleanup(func() { fetchCacheMaxBytes = prev })
	resetFetchCacheForTest()
	t.Cleanup(resetFetchCacheForTest)

	// Parsed values are not []byte, but their retained strings and slices must
	// still count against the byte budget.
	big := &parser.GalleryPages{
		PageURLs: []string{strings.Repeat("a", 600), strings.Repeat("b", 600)},
	}
	if got := fetchEntryWeight(big); got < 1200 {
		t.Fatalf("typed value weight = %d, want >= 1200", got)
	}
	setFetchEntry("typed-oversized", big)
	if _, ok := getFetchEntry("typed-oversized"); ok || fetchCacheBytes != 0 {
		t.Fatalf("oversized typed value retained: bytes=%d", fetchCacheBytes)
	}

	small := &parser.GalleryPages{PageURLs: []string{"/s/x/1-1"}}
	if got := fetchEntryWeight(small); got <= len("/s/x/1-1") {
		t.Fatalf("typed value weight = %d, want more than string payload alone", got)
	}
	if got := fetchEntryWeight([]byte("abc")); got != 3 {
		t.Fatalf("byte slice weight = %d, want exact 3", got)
	}
	setFetchEntry("typed-small", small)
	fetchCacheMu.Lock()
	bytesHeld := fetchCacheBytes
	fetchCacheMu.Unlock()
	if want := int64(fetchEntryWeight(small)); bytesHeld != want {
		t.Fatalf("bytes held = %d, want %d", bytesHeld, want)
	}
	if _, ok := getFetchEntry("typed-small"); !ok {
		t.Fatal("small typed value should be retained")
	}
}

func TestFetchCacheExpiryReleasesBytes(t *testing.T) {
	prevTTL, prevBytes := fetchCacheTTL, fetchCacheMaxBytes
	fetchCacheTTL = time.Nanosecond
	fetchCacheMaxBytes = 1024
	t.Cleanup(func() { fetchCacheTTL, fetchCacheMaxBytes = prevTTL, prevBytes })
	resetFetchCacheForTest()
	t.Cleanup(resetFetchCacheForTest)

	setFetchEntry("expires", make([]byte, 512))
	time.Sleep(time.Millisecond)
	if _, ok := getFetchEntry("expires"); ok {
		t.Fatal("entry should expire")
	}
	fetchCacheMu.Lock()
	bytesHeld := fetchCacheBytes
	fetchCacheMu.Unlock()
	if bytesHeld != 0 {
		t.Fatalf("expired bytes still charged: %d", bytesHeld)
	}
}

func BenchmarkFetchCacheRetainedBytes(b *testing.B) {
	resetFetchCacheForTest()
	defer resetFetchCacheForTest()
	body := make([]byte, 4<<20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		setFetchEntry(fmt.Sprintf("retained:%d", i), body)
	}
	fetchCacheMu.Lock()
	retained := fetchCacheBytes
	fetchCacheMu.Unlock()
	b.ReportMetric(float64(retained), "retained-bytes")
}

func gatherMetrics(t *testing.T) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics handler status = %d", rec.Code)
	}
	return rec.Body.String()
}
