package exhentai

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	parser "github.com/yusgsysh/e-hentai-parser"

	"manga-reader/internal/model"
)

func ScrapeGalleryDetails(ctx context.Context, client *http.Client, galleryURL string) (model.GalleryDetail, error) {
	// The parsed document is already shared for a short window; sharing the
	// extracted detail as well skips re-running the selector pass when several
	// components open the same gallery at once. Keyed by client so per-user
	// sessions stay isolated.
	value, err := fetchOnce(ctx, client, fetchCacheKey(client, "DETAIL", galleryURL), func(fetchCtx context.Context) (any, error) {
		return sdkDo(fetchCtx, client, galleryURL, "gallery detail", func(c *parser.Client) (model.GalleryDetail, error) {
			detail, err := c.GetGallery(fetchCtx, galleryURL)
			if err != nil {
				return model.GalleryDetail{}, err
			}
			if detail == nil {
				return model.GalleryDetail{}, fmt.Errorf("empty gallery detail")
			}
			return *detail, nil
		})
	})
	if err != nil {
		return model.GalleryDetail{}, err
	}
	return value.(model.GalleryDetail), nil
}

// fetchGalleryPages returns the parsed gallery page-list document, sharing one
// upstream fetch for a short window between page walks and total probes.
func fetchGalleryPages(ctx context.Context, client *http.Client, target string) (*parser.GalleryPages, error) {
	value, err := fetchOnce(ctx, client, fetchCacheKey(client, "PAGES", target), func(fetchCtx context.Context) (any, error) {
		return getGalleryPages(fetchCtx, client, target)
	})
	if err != nil {
		return nil, err
	}
	return value.(*parser.GalleryPages), nil
}

func getGalleryPages(ctx context.Context, client *http.Client, target string) (*parser.GalleryPages, error) {
	return sdkDo(ctx, client, target, "gallery pages", func(c *parser.Client) (*parser.GalleryPages, error) {
		pages, err := c.GetGalleryPages(ctx, target)
		if err != nil {
			return nil, err
		}
		if pages == nil {
			return nil, fmt.Errorf("empty gallery pages")
		}
		return pages, nil
	})
}

// getGalleryPagesDirect bypasses the short-lived dedup windows (both the parsed
// page cache and the SDK transport's raw gallery-document cache) so a
// single-page thumbnail fallback never joins a stuck shared page walk.
func getGalleryPagesDirect(ctx context.Context, client *http.Client, target string) (*parser.GalleryPages, error) {
	fetchCtx, cancel := context.WithTimeout(withDocCacheBypass(ctx), upstreamDocTimeout)
	defer cancel()
	return getGalleryPages(fetchCtx, client, target)
}

func galleryPagesWalkBudget(total int) time.Duration {
	d := 30*time.Second + time.Duration(total)*500*time.Millisecond
	if d < time.Minute {
		return time.Minute
	}
	if d > 10*time.Minute {
		return 10 * time.Minute
	}
	return d
}

// galleryPagesFetchConcurrency bounds how many ?p=N thumbnail pages are
// fetched at once. Four keeps the walk latency low without looking like a
// burst to the upstream host.
const galleryPagesFetchConcurrency = 4

// StreamGalleryPages fetches the full list of gallery pages (page URL plus
// sprite thumbnail geometry), walking the paginated thumbnail list when the
// gallery has more pages than fit on the first thumbnail page. Each batch is
// handed to emit as soon as it is scraped so callers can forward pages
// incrementally; total is the image count parsed from ".gpc" and is passed to
// every emit call. The pagination walk is bounded by galleryPagesWalkBudget,
// computed from that total.
//
// total == 0 means the parse failed, not an empty gallery: ExHentai galleries
// always contain at least one image, so an unparsable ".gpc" counter (or a
// document without page links) fails the scrape before anything is emitted,
// instead of letting an unknown total masquerade as a verified complete list.
//
// The returned error is nil only when the scrape is verifiably complete:
// every thumbnail page fetched without error and exactly total pages
// received. An empty thumbnail page while pages are still missing, a received
// count that overshoots total, or an emit failure (caller went away) all fail
// the scrape. Partial results are never reported as success.
func StreamGalleryPages(ctx context.Context, client *http.Client, galleryURL string, emit func(total int, pageURLs []string, thumbnails []model.GalleryPageThumb) error) error {
	first, err := fetchGalleryPages(ctx, client, galleryURL)
	if err != nil {
		return err
	}

	total, firstURLs, firstThumbs := first.Total, first.PageURLs, first.Thumbnails
	if total <= 0 {
		return fmt.Errorf("cannot determine gallery total: %q counter missing or invalid", ".gpc")
	}
	if len(firstURLs) == 0 {
		return fmt.Errorf("cannot determine gallery total: no page links in the gallery document")
	}
	if err := emit(total, firstURLs, firstThumbs); err != nil {
		return err
	}
	received := len(firstURLs)

	// The total parsed from the first document bounds the pagination walk: a
	// gallery with many pages gets more time, but a hanging or abusive walk
	// cannot run forever. The first document and the caller's cache write are
	// not covered by this budget.
	walkCtx, cancelWalk := context.WithTimeout(ctx, galleryPagesWalkBudget(total))
	defer cancelWalk()

	// Walk ?p=N until every declared page has arrived. Each thumbnail page
	// only advances the cursor, so the batch size may vary without skipping
	// or repeating pages; an empty batch while pages are still missing means
	// the upstream list disagrees with total and cannot be trusted.
	//
	// Pages are fetched in small parallel windows and emitted in page order, so
	// subscribers still see a strictly ascending list. The window is derived
	// from the first page's batch size; over-fetching one page past the end is
	// harmless because emission stops at total.
	perPage := len(firstURLs)
	for p := 1; received < total; {
		pagesLeft := (total - received + perPage - 1) / perPage
		window := min(galleryPagesFetchConcurrency, pagesLeft)
		pages := make([]*parser.GalleryPages, window)
		errs := make([]error, window)
		var wg sync.WaitGroup
		for j := 0; j < window; j++ {
			wg.Add(1)
			go func(j int) {
				defer wg.Done()
				u, _ := url.Parse(galleryURL)
				u.RawQuery = fmt.Sprintf("p=%d", p+j)
				pages[j], errs[j] = fetchGalleryPages(walkCtx, client, u.String())
			}(j)
		}
		wg.Wait()

		for j := 0; j < window; j++ {
			if errs[j] != nil {
				return errs[j]
			}
			if received >= total {
				break
			}
			page := pages[j]
			if len(page.PageURLs) == 0 {
				return fmt.Errorf("incomplete page list: thumbnail page %d is empty, got %d of %d pages", p+j, received, total)
			}
			if err := emit(total, page.PageURLs, page.Thumbnails); err != nil {
				return err
			}
			received += len(page.PageURLs)
		}
		p += window
	}

	if received != total {
		return fmt.Errorf("incomplete page list: got %d pages, want %d", received, total)
	}
	return nil
}

// ScrapeGalleryTotal fetches the gallery document and returns the ".gpc" image
// count without walking the thumbnail pages. It is a lightweight freshness probe
// used to detect a page-count change against the cache.
func ScrapeGalleryTotal(ctx context.Context, client *http.Client, galleryURL string) (int, error) {
	pages, err := fetchGalleryPages(ctx, client, galleryURL)
	if err != nil {
		return 0, err
	}
	if pages.Total <= 0 {
		return 0, fmt.Errorf("cannot determine gallery total: %q counter missing or invalid", ".gpc")
	}
	return pages.Total, nil
}

// PageURLGalleryID extracts the gallery id from an ExHentai page URL of the form
// https://exhentai.org/s/<hash>/<gallery-id>-<page>.
func PageURLGalleryID(rawURL string) (int64, bool) {
	return parser.PageURLGalleryID(rawURL)
}

// ScrapeGalleryPageThumb returns the sprite thumbnail geometry for a single
// gallery page index. Unlike ScrapeGalleryPages it fetches only the thumbnail
// page that contains the requested index instead of walking the whole gallery.
func ScrapeGalleryPageThumb(ctx context.Context, client *http.Client, galleryURL string, index int) (model.GalleryPageThumb, bool, error) {
	if index < 0 {
		return model.GalleryPageThumb{}, false, nil
	}

	first, err := getGalleryPagesDirect(ctx, client, galleryURL)
	if err != nil {
		return model.GalleryPageThumb{}, false, err
	}
	total, firstURLs, firstThumbs := first.Total, first.PageURLs, first.Thumbnails
	if total > 0 && index >= total {
		return model.GalleryPageThumb{}, false, nil
	}

	perPage := len(firstURLs)
	if perPage == 0 {
		return model.GalleryPageThumb{}, false, nil
	}
	if index < perPage {
		if index < len(firstThumbs) && firstThumbs[index].SpriteURL != "" {
			return firstThumbs[index], true, nil
		}
		return model.GalleryPageThumb{}, false, nil
	}

	u, err := url.Parse(galleryURL)
	if err != nil {
		return model.GalleryPageThumb{}, false, err
	}
	u.RawQuery = fmt.Sprintf("p=%d", index/perPage)
	batch, err := getGalleryPagesDirect(ctx, client, u.String())
	if err != nil {
		return model.GalleryPageThumb{}, false, err
	}
	thumbs := batch.Thumbnails
	if idx := index % perPage; idx < len(thumbs) && thumbs[idx].SpriteURL != "" {
		return thumbs[idx], true, nil
	}
	return model.GalleryPageThumb{}, false, nil
}
