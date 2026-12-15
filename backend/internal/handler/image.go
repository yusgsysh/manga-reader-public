package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"manga-reader/internal/ident"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/singleflight"

	"manga-reader/internal/exhentai"
	"manga-reader/internal/gallerycache"
	"manga-reader/internal/httpx"
	"manga-reader/internal/imagecache"
	"manga-reader/internal/metrics"
	"manga-reader/internal/ttl"
)

const (
	thumbnailCachePrefix = "thumbnail/"
	maxThumbnailRetries  = 2
)

var (
	thumbnailCacheControl = ttl.PrivateMaxAge(ttl.ImageThumbnailHTTP)
	liveImageCacheControl = ttl.PrivateMaxAge(ttl.ImageThumbnailHTTP)
	cacheControlHeader    = ttl.PrivateImmutableMaxAge(ttl.ImageImmutableHTTP)
)

type imageResult struct {
	data        []byte
	contentType string
	cacheHit    bool
	stored      bool
}

// logKeyPrefix renders an object-store key for logs. Cache keys are prefixes
// plus a hex digest, but slicing blindly at a fixed width would panic if the
// key layout ever changed (or a caller passed a short key), so clip instead.
func logKeyPrefix(key string) string {
	const max = 16
	if len(key) <= max {
		return key
	}
	return key[:max]
}

var cachedImageGroup singleflight.Group

func ThumbnailCacheKey(rawURL string) string {
	sum := sha256.Sum256([]byte(rawURL))
	return thumbnailCachePrefix + hex.EncodeToString(sum[:])
}

func fetchThumbnail(ctx context.Context, client *http.Client, thumbnailURL string) (data []byte, contentType string, err error) {
	data, contentType, err = exhentai.ProxyImage(ctx, client, thumbnailURL)
	if err == nil {
		return data, contentType, nil
	}
	if exhentai.IsPermanentUpstreamError(err) {
		return nil, "", err
	}
	for range maxThumbnailRetries {
		metrics.ObserveUpstreamRetry(metrics.Endpoint(thumbnailURL), "thumbnail")
		select {
		case <-ctx.Done():
			return nil, "", ctx.Err()
		case <-time.After(pageFetchRetryDelay):
		}
		data, contentType, err = exhentai.ProxyImage(ctx, client, thumbnailURL)
		if err == nil {
			return data, contentType, nil
		}
		if exhentai.IsPermanentUpstreamError(err) {
			return nil, "", err
		}
	}
	return nil, "", err
}

// writeCachedStream serves a cache hit by copying the object straight from
// the store to the client, so warm reads never allocate an in-memory copy of
// the image — this is what keeps image-heavy browsing off the heap. It
// reports whether the response was written; a miss (or any stream error)
// reports false so the caller falls back to the buffered fetch path, which
// owns error classification and the miss metric.
func (s *Server) writeCachedStream(c *gin.Context, key string, metricKind string) bool {
	rc, contentType, size, err := s.Cache.GetStream(c.Request.Context(), key)
	if err != nil {
		return false
	}
	defer rc.Close()

	metrics.ObserveImageCache(metricKind, "hit")
	c.Header("Cache-Control", cacheControlHeader)
	c.Header("Content-Type", contentType)
	c.Header("Content-Length", strconv.FormatInt(size, 10))
	c.Status(http.StatusOK)
	if _, err := io.Copy(c.Writer, io.LimitReader(rc, size)); err != nil {
		// Status and headers are already on the wire: log and cut the
		// response short rather than attempting an error body.
		slog.Error("cached stream copy failed", "key", logKeyPrefix(key), "error", err)
	}
	return true
}

func (s *Server) handleThumbnail(c *gin.Context) {
	rawURL := c.Query("url")
	if rawURL == "" {
		httpx.JSON(c, http.StatusBadRequest, gin.H{"error": "missing url parameter"})
		return
	}

	if err := exhentai.ValidateThumbnailURL(rawURL); err != nil {
		httpx.JSON(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()
	client, _, ok := s.upstreamClientForRequest(c)
	if !ok {
		return
	}

	data, contentType, err := fetchThumbnail(ctx, client, rawURL)
	if err != nil {
		httpx.JSON(c, http.StatusBadGateway, gin.H{"error": fmt.Sprintf("download thumbnail failed: %v", err)})
		return
	}

	c.Header("Cache-Control", thumbnailCacheControl)
	c.Data(http.StatusOK, contentType, data)
}

func (s *Server) handleCachedThumbnail(c *gin.Context) {
	rawURL := c.Query("url")
	if rawURL == "" {
		httpx.JSON(c, http.StatusBadRequest, gin.H{"error": "missing url parameter"})
		return
	}

	if err := exhentai.ValidateThumbnailURL(rawURL); err != nil {
		httpx.JSON(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ctx := c.Request.Context()
	uid, ok := s.requireUser(c)
	if !ok {
		return
	}
	key := ThumbnailCacheKey(rawURL)

	if s.Cache == nil {
		// MinIO is optional: fall back to the live proxy instead of failing.
		s.handleThumbnail(c)
		return
	}

	if s.writeCachedStream(c, key, "thumbnail") {
		return
	}

	result, err := s.loadOrFetchThumbnail(ctx, uid, key, rawURL)
	if err != nil {
		if imagecache.IsNotFound(err) {
			httpx.JSON(c, http.StatusNotFound, gin.H{"error": "thumbnail not found"})
			return
		}
		slog.Error("cached-thumbnail error", "key", logKeyPrefix(key), "error", err)
		httpx.JSON(c, http.StatusBadGateway, gin.H{"error": fmt.Sprintf("download thumbnail failed: %v", err)})
		return
	}

	c.Header("Cache-Control", cacheControlHeader)
	c.Data(http.StatusOK, result.contentType, result.data)
}

func (s *Server) handleCachedImage(c *gin.Context) {
	rawURL := c.Query("url")
	if rawURL == "" {
		httpx.JSON(c, http.StatusBadRequest, gin.H{"error": "missing url parameter"})
		return
	}

	if err := exhentai.ValidatePageURL(rawURL); err != nil {
		httpx.JSON(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ctx := c.Request.Context()
	uid, ok := s.requireUser(c)
	if !ok {
		return
	}
	key := imagecache.CacheKey(rawURL)

	if s.Cache == nil {
		// MinIO is optional: fall back to the live proxy instead of failing.
		s.handlePageImage(c)
		return
	}

	if s.writeCachedStream(c, key, "page_image") {
		return
	}

	result, err := s.loadOrFetchImage(ctx, uid, key, rawURL)
	if err != nil {
		if imagecache.IsNotFound(err) {
			httpx.JSON(c, http.StatusNotFound, gin.H{"error": "image not found"})
			return
		}
		slog.Error("cached-image error", "key", logKeyPrefix(key), "error", err)
		httpx.JSON(c, http.StatusBadGateway, gin.H{"error": fmt.Sprintf("download image failed: %v", err)})
		return
	}

	c.Header("Cache-Control", cacheControlHeader)
	c.Data(http.StatusOK, result.contentType, result.data)
}

// loadOrFetchImage returns the cached image for key, fetching it from the
// upstream page URL on a cache miss. Concurrent calls for the same key are
// coalesced through the shared singleflight group, so the prefill worker, the
// streaming ZIP endpoint and handleCachedImage never fetch the same URL twice.
// The returned imageResult indicates whether the data came from cache (cacheHit)
// and whether it was successfully stored (stored).
func (s *Server) loadOrFetchImage(ctx context.Context, userID ident.UUID, key string, decodedURL string) (*imageResult, error) {
	client, err := s.upstreamClient(ctx, userID)
	if err != nil {
		return nil, err
	}
	flightKey := fmt.Sprintf("%s|%s", userID, key)
	v, sfErr, _ := cachedImageGroup.Do(flightKey, func() (any, error) {
		// Use a context that won't be cancelled by the leader's cancellation
		// (e.g., client disconnect) so that the fetch is not torn down under
		// the waiters. The timeout still bounds the flight.
		flightCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
		defer cancel()

		data, contentType, getErr := s.Cache.Get(flightCtx, key)
		if getErr == nil {
			metrics.ObserveImageCache("page_image", "hit")
			return &imageResult{data: data, contentType: contentType, cacheHit: true, stored: true}, nil
		}
		if !imagecache.IsNotFound(getErr) {
			return nil, getErr
		}
		metrics.ObserveImageCache("page_image", "miss")

		data, contentType, fetchErr := exhentai.FetchPageImage(flightCtx, client, decodedURL)
		if fetchErr != nil {
			s.triggerPageRefresh(flightCtx, userID, decodedURL, fetchErr)
			return nil, fetchErr
		}

		var stored bool
		if putErr := s.Cache.Put(flightCtx, key, data, contentType, cacheControlHeader); putErr != nil {
			slog.Error("cached-image store failed", "key", logKeyPrefix(key), "error", putErr)
			stored = false
		} else {
			slog.Debug("cached-image stored", "key", logKeyPrefix(key))
			stored = true
		}

		return &imageResult{data: data, contentType: contentType, cacheHit: false, stored: stored}, nil
	})
	if sfErr != nil {
		return nil, sfErr
	}
	return v.(*imageResult), nil
}

const pageFetchRetryDelay = 500 * time.Millisecond

// loadOrFetchThumbnail returns the cached thumbnail for key, fetching it from
// the upstream on a cache miss. Concurrent calls for the same key are coalesced.
func (s *Server) loadOrFetchThumbnail(ctx context.Context, userID ident.UUID, key string, rawURL string) (*imageResult, error) {
	client, err := s.upstreamClient(ctx, userID)
	if err != nil {
		return nil, err
	}
	flightKey := fmt.Sprintf("%s|%s", userID, key)
	v, sfErr, _ := cachedImageGroup.Do(flightKey, func() (any, error) {
		flightCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
		defer cancel()

		data, contentType, getErr := s.Cache.Get(flightCtx, key)
		if getErr == nil {
			metrics.ObserveImageCache("thumbnail", "hit")
			return &imageResult{data: data, contentType: contentType, cacheHit: true, stored: true}, nil
		}
		if !imagecache.IsNotFound(getErr) {
			return nil, getErr
		}
		metrics.ObserveImageCache("thumbnail", "miss")

		data, contentType, fetchErr := fetchThumbnail(flightCtx, client, rawURL)
		if fetchErr != nil {
			return nil, fetchErr
		}

		var stored bool
		if putErr := s.Cache.PutWithMeta(flightCtx, key, data, contentType, map[string]string{
			"source-url": rawURL,
		}, cacheControlHeader); putErr != nil {
			slog.Error("cached-thumbnail store failed", "key", logKeyPrefix(key), "error", putErr)
			stored = false
		} else {
			slog.Debug("cached-thumbnail stored", "key", logKeyPrefix(key))
			stored = true
		}

		return &imageResult{data: data, contentType: contentType, cacheHit: false, stored: stored}, nil
	})
	if sfErr != nil {
		return nil, sfErr
	}
	return v.(*imageResult), nil
}

// triggerPageRefresh maps a permanently failed page URL back to its gallery and
// starts a background cache refresh so a stale cached page list self-heals.
// Transient upstream errors are ignored. The refresh is best-effort: it never
// blocks or fails the image request, and concurrent failures for the same
// gallery collapse into one walk via the fill group.
func (s *Server) triggerPageRefresh(ctx context.Context, userID ident.UUID, pageURL string, fetchErr error) {
	if !exhentai.IsPermanentUpstreamError(fetchErr) {
		return
	}
	if s.cacheDB() == nil {
		return
	}
	galleryID, ok := exhentai.PageURLGalleryID(pageURL)
	if !ok {
		return
	}
	row, found, err := gallerycache.GetByGalleryID(ctx, s.cacheDB(), galleryID)
	if err != nil || !found {
		return
	}
	slog.Info("cached page URL failed; refreshing gallery cache", "id", galleryID, "error", fetchErr)
	go s.refreshPages(ctx, userID, galleryID, row.Token)
}
func (s *Server) handlePageImage(c *gin.Context) {
	pageURL := c.Query("url")
	if pageURL == "" {
		httpx.JSON(c, http.StatusBadRequest, gin.H{"error": "missing url parameter"})
		return
	}
	// Same allowlist as the cached-page endpoint: without it this handler
	// would fetch and return arbitrary caller-chosen URLs (SSRF) at the app
	// origin with no CSP in front.
	if err := exhentai.ValidatePageURL(pageURL); err != nil {
		httpx.JSON(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()
	client, _, ok := s.upstreamClientForRequest(c)
	if !ok {
		return
	}

	// Stream the image instead of buffering it: failures are detected while
	// establishing the stream (page scrape, status, probe), so every error
	// that can still produce a JSON response happens before headers are
	// written. A mid-body upstream failure truncates the response instead.
	stream, err := exhentai.FetchPageImageStream(ctx, client, pageURL)
	if err != nil || stream == nil {
		httpx.JSON(c, http.StatusBadGateway, gin.H{"error": fmt.Sprintf("download image failed: %v", err)})
		return
	}
	defer stream.Body.Close()

	if stream.ContentType != "" {
		c.Header("Content-Type", stream.ContentType)
	}
	// Live page bytes are private library content too, not a shared public
	// asset. Use the same private lifetime as the live thumbnail proxy.
	c.Header("Cache-Control", liveImageCacheControl)
	// ProxyImageStream already rejects an upstream Content-Length above the
	// cap; clamp again defensively and never let a bogus length lift it.
	limit := int64(exhentai.MaxImageBytes)
	if stream.Size > 0 && stream.Size <= limit {
		c.Header("Content-Length", strconv.FormatInt(stream.Size, 10))
		limit = stream.Size
	}
	c.Status(http.StatusOK)
	written, copyErr := io.Copy(c.Writer, io.LimitReader(stream.Body, limit))
	if copyErr != nil {
		slog.Error("page image stream failed", "url", pageURL, "error", copyErr)
		return
	}
	if stream.Size > 0 && written != stream.Size {
		slog.Error("page image stream truncated",
			"url", pageURL, "written", written, "expected", stream.Size)
		return
	}
	if limit == int64(exhentai.MaxImageBytes) && written >= limit {
		// Unknown upstream length reached the cap. A clean handler return would
		// make the truncated body look complete to the client, so at least make
		// the failure observable in logs/metrics. (The stream is already
		// committed; buffering the whole image would defeat this endpoint.)
		slog.Error("page image exceeded size cap while streaming",
			"url", pageURL, "cap", limit)
	}
}
