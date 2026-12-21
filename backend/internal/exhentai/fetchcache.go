package exhentai

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"manga-reader/internal/metrics"
)

// Many endpoints derive different data from the same upstream page: the gallery
// HTML document carries details, the page list and the ".gpc" total; the
// torrents page carries the list and (via a POST) the Information view; the
// gdata API carries metadata. fetchOnce coalesces concurrent identical
// requests and shares the parsed result for a short window. The SDK transport
// additionally shares the raw response body of a gallery GET document through
// fetchOnceConditional, so GetGallery and GetGalleryPages derive their values
// from one upstream page fetch instead of hitting the upstream twice.
const defaultFetchCacheTTL = 10 * time.Second

// fetchCacheTTL is a var so tests can shorten the sharing window.
var fetchCacheTTL = defaultFetchCacheTTL

var fetchGroup singleflight.Group

type fetchEntry struct {
	value   any
	weight  int
	expires time.Time
}

var (
	fetchCacheMu    sync.Mutex
	fetchCache      = map[string]fetchEntry{}
	fetchCacheBytes int64
)

// fetchCacheMaxEntries bounds the shared page-body cache. Values are upstream
// response bodies keyed by request URL, and query strings are user-controlled,
// so without a cap distinct URLs would pin memory forever. Entries expire
// after fetchCacheTTL (10s), so this only needs to cover a short burst of
// distinct URLs — a few dozen, not thousands.
const fetchCacheMaxEntries = 128

// Entry count alone is not a memory bound: every cached document can be up to
// 16 MiB, so 128 large pages could pin roughly 2 GiB for only ten seconds.
// Keep the much smaller shared-body working set within 64 MiB while retaining
// entry-count and TTL limits.
var fetchCacheMaxBytes int64 = 64 << 20

// weightedCacheValue lets a cached value report its own retained size.
type weightedCacheValue interface {
	fetchCacheWeight() int
}

func fetchEntryWeight(value any) int {
	if value == nil {
		return 0
	}
	if body, ok := value.([]byte); ok {
		return len(body)
	}
	if weighted, ok := value.(weightedCacheValue); ok {
		return weighted.fetchCacheWeight()
	}
	return valueWeight(reflect.ValueOf(value), map[valueVisit]bool{})
}

type valueVisit struct {
	typ reflect.Type
	ptr uintptr
}

// valueWeight estimates the retained size of an arbitrary cached value so
// parsed detail/page/list values are charged against the same byte budget as
// raw bodies. It tracks visited pointers/slices/maps to avoid double-counting
// shared storage or recursing forever on cyclic values.
func valueWeight(v reflect.Value, seen map[valueVisit]bool) int {
	if !v.IsValid() {
		return 0
	}
	switch v.Kind() {
	case reflect.Bool:
		return 1
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128:
		return 8
	case reflect.String:
		return len(v.String())
	case reflect.Interface:
		if v.IsNil() {
			return 0
		}
		return valueWeight(v.Elem(), seen)
	case reflect.Pointer:
		if v.IsNil() {
			return 0
		}
		key := valueVisit{typ: v.Type(), ptr: v.Pointer()}
		if seen[key] {
			return 0
		}
		seen[key] = true
		return valueWeight(v.Elem(), seen)
	case reflect.Slice:
		if v.IsNil() {
			return 0
		}
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return v.Len()
		}
		key := valueVisit{typ: v.Type(), ptr: v.Pointer()}
		if key.ptr != 0 {
			if seen[key] {
				return 0
			}
			seen[key] = true
		}
		total := 24
		for i := 0; i < v.Len(); i++ {
			total += valueWeight(v.Index(i), seen)
		}
		return total
	case reflect.Array:
		total := 0
		for i := 0; i < v.Len(); i++ {
			total += valueWeight(v.Index(i), seen)
		}
		return total
	case reflect.Map:
		if v.IsNil() {
			return 0
		}
		key := valueVisit{typ: v.Type(), ptr: v.Pointer()}
		if key.ptr != 0 {
			if seen[key] {
				return 0
			}
			seen[key] = true
		}
		total := 48
		iter := v.MapRange()
		for iter.Next() {
			total += valueWeight(iter.Key(), seen)
			total += valueWeight(iter.Value(), seen)
		}
		return total
	case reflect.Struct:
		total := 0
		for i := 0; i < v.NumField(); i++ {
			total += valueWeight(v.Field(i), seen)
		}
		return total
	default:
		return 0
	}
}

// fetchOnce returns the cached value for key while fresh, otherwise runs fetch
// exactly once (concurrent callers wait on the same call) and caches the result
// for fetchCacheTTL. The fetch runs on a context detached from any single
// caller so one caller's cancellation cannot abort the shared request; it is
// still bounded by upstreamDocTimeout.
func fetchOnce(
	ctx context.Context,
	client *http.Client,
	key string,
	fetch func(ctx context.Context) (any, error),
) (any, error) {
	return fetchOnceConditional(ctx, key, func(fetchCtx context.Context) (any, bool, error) {
		result, err := fetch(fetchCtx)
		if err != nil {
			return nil, false, err
		}
		return result, true, nil
	})
}

// fetchOnceConditional is fetchOnce with a cacheable verdict from fetch.
// Uncacheable results (for example a non-200 response or a sad-panda page)
// are still shared by concurrent callers waiting on the same in-flight call,
// but are not retained in the short-lived cache. This lets the transport cache
// only clean gallery documents while leaving error pages to their normal
// classification and heal paths.
func fetchOnceConditional(
	ctx context.Context,
	key string,
	fetch func(ctx context.Context) (any, bool, error),
) (any, error) {
	if value, ok := getFetchEntry(key); ok {
		metrics.ObserveFetchCache("hit")
		return value, nil
	}

	value, err, shared := fetchGroup.Do(key, func() (any, error) {
		if cached, ok := getFetchEntry(key); ok {
			metrics.ObserveFetchCache("hit")
			return cached, nil
		}
		metrics.ObserveFetchCache("miss")
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), upstreamDocTimeout)
		defer cancel()
		result, cacheable, fetchErr := fetch(fetchCtx)
		if fetchErr != nil {
			return nil, fetchErr
		}
		if cacheable {
			setFetchEntry(key, result)
		}
		return result, nil
	})
	// shared means this caller waited on an identical in-flight fetch.
	if shared {
		metrics.ObserveFetchCache("coalesced")
	}
	if err != nil {
		return nil, err
	}
	return value, nil
}

func getFetchEntry(key string) (any, bool) {
	fetchCacheMu.Lock()
	defer fetchCacheMu.Unlock()
	entry, ok := fetchCache[key]
	if !ok {
		return nil, false
	}
	if time.Now().After(entry.expires) {
		delete(fetchCache, key)
		fetchCacheBytes -= int64(entry.weight)
		// The gauge only observes inserts otherwise, so a cache that stops
		// receiving writes would keep reporting the last inserted size while
		// every entry has actually expired.
		metrics.SetFetchCacheEntries(len(fetchCache))
		return nil, false
	}
	return entry.value, true
}

func setFetchEntry(key string, value any) {
	weight := fetchEntryWeight(value)
	// A single oversized response is still returned to its caller, but must not
	// displace the small documents that benefit most from sharing.
	if int64(weight) > fetchCacheMaxBytes {
		return
	}

	fetchCacheMu.Lock()
	defer fetchCacheMu.Unlock()
	if old, ok := fetchCache[key]; ok {
		fetchCacheBytes -= int64(old.weight)
		delete(fetchCache, key)
	}
	now := time.Now()
	for k, e := range fetchCache {
		if now.After(e.expires) {
			delete(fetchCache, k)
			fetchCacheBytes -= int64(e.weight)
		}
	}
	// Evict entries until both limits hold. All entries have the same short TTL,
	// so refetching an evicted fresh document is cheap; preserving the byte
	// bound is not. No eviction order is promised.
	for len(fetchCache) > 0 && (len(fetchCache) >= fetchCacheMaxEntries || fetchCacheBytes+int64(weight) > fetchCacheMaxBytes) {
		for k, e := range fetchCache {
			delete(fetchCache, k)
			fetchCacheBytes -= int64(e.weight)
			break
		}
	}
	fetchCache[key] = fetchEntry{value: value, weight: weight, expires: now.Add(fetchCacheTTL)}
	fetchCacheBytes += int64(weight)
	metrics.SetFetchCacheEntries(len(fetchCache))
}

// fetchCacheKey namespaces a request by client identity (cookies) and request
// shape, so results are never shared across clients with different sessions.
// The identity is a stable per-client counter rather than the pointer, so a
// garbage-collected client's address can never be reused by another session.
func fetchCacheKey(client *http.Client, method, target string) string {
	return fetchCacheKeyForClientID(clientCacheID(client), method, target)
}

func fetchCacheKeyForClientID(id, method, target string) string {
	return fmt.Sprintf("%s|%s|%s", id, method, target)
}

// ReleaseClient drops every shared fetch-cache entry and retry gate that
// belongs to client. It is called when a user's cookie changes so cached
// documents fetched with the old session cannot survive the credential.
func ReleaseClient(client *http.Client) {
	if client == nil {
		return
	}
	id := clientCacheID(client)
	prefix := id + "|"

	fetchCacheMu.Lock()
	for key, entry := range fetchCache {
		if strings.HasPrefix(key, prefix) {
			delete(fetchCache, key)
			fetchCacheBytes -= int64(entry.weight)
		}
	}
	entries := len(fetchCache)
	fetchCacheMu.Unlock()
	metrics.SetFetchCacheEntries(entries)

	healGates.Delete(id)
}
