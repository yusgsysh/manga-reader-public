package exhentai

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"

	"manga-reader/internal/exhentai/htmlscan"
	"manga-reader/internal/model"
)

var coverUrlReg = regexp.MustCompile(`url\(([^)]+)\)`)
var numReg = regexp.MustCompile(`Showing 1 - (\d+) of ([\d,]+) images?`)
var torrentCountReg = regexp.MustCompile(`Torrent Download \((\d+)\)`)

// pageThumbStyleReg parses the inline style ExHentai uses to place a page
// thumbnail inside its sprite, e.g.
// "width:200px;height:282px;background:transparent url(https://...webp) -0px 0 no-repeat".
var pageThumbStyleReg = regexp.MustCompile(`width:(\d+)px;height:(\d+)px;background:[^;]*url\(([^)]+)\)\s*(-?\d+)px\s*(-?\d+)`)

func ScrapeGalleryDetails(ctx context.Context, client *http.Client, galleryURL string) (model.GalleryDetail, error) {
	// The parsed document is already shared for a short window; sharing the
	// extracted detail as well skips re-running the selector pass when several
	// components open the same gallery at once. Keyed by client so per-user
	// sessions stay isolated.
	value, err := fetchOnce(ctx, client, fetchCacheKey(client, "DETAIL", galleryURL), func(fetchCtx context.Context) (any, error) {
		return scrapeGalleryDetails(fetchCtx, client, galleryURL)
	})
	if err != nil {
		return model.GalleryDetail{}, err
	}
	return value.(model.GalleryDetail), nil
}

// parseGalleryDocument extracts the .gpc image total, the page links under
// #gdt and their sprite thumbnail geometry in one streaming pass.
func parseGalleryDocument(data []byte) (total int, pageURLs []string, thumbnails []model.GalleryPageThumb) {
	s := htmlscan.New(data)
	var gpc strings.Builder
	anchorActive := false
	anchorDepth := 0
	anchorStyle := ""
	anchorHasThumb := false

	finishAnchor := func() {
		if !anchorActive {
			return
		}
		var thumb model.GalleryPageThumb
		if anchorHasThumb {
			if m := pageThumbStyleReg.FindStringSubmatch(anchorStyle); len(m) == 6 {
				w, _ := strconv.Atoi(m[1])
				h, _ := strconv.Atoi(m[2])
				posX, _ := strconv.Atoi(m[4])
				posY, _ := strconv.Atoi(m[5])
				thumb = model.GalleryPageThumb{
					SpriteURL: m[3],
					X:         -posX,
					Y:         -posY,
					Width:     w,
					Height:    h,
				}
			}
		}
		thumbnails = append(thumbnails, thumb)
		anchorActive = false
	}

	for s.Next() {
		tok := s.Token()
		switch tok.Type {
		case html.StartTagToken, html.SelfClosingTagToken:
			if tok.Tag == "a" && s.ParentIDIs("gdt") {
				finishAnchor()
				href, _ := tok.Attr("href")
				if href == "" {
					continue
				}
				pageURLs = append(pageURLs, href)
				anchorActive = true
				anchorDepth = s.Depth()
				anchorStyle = ""
				anchorHasThumb = false
				continue
			}
			if anchorActive && tok.Tag == "div" && !anchorHasThumb {
				if style, ok := tok.Attr("style"); ok {
					anchorStyle = style
					anchorHasThumb = true
				}
			}
			if htmlscan.HasClass(tok.Class(), "gpc") {
				gpc.Reset()
			}
		case html.EndTagToken:
			if anchorActive && tok.Tag == "a" && s.Depth()+1 == anchorDepth {
				finishAnchor()
			}
		case html.TextToken:
			if s.InClass("gpc") {
				gpc.WriteString(tok.Text)
			}
		}
	}
	finishAnchor()

	if m := numReg.FindStringSubmatch(gpc.String()); len(m) >= 3 {
		raw := strings.ReplaceAll(m[2], ",", "")
		total, _ = strconv.Atoi(raw)
	}
	return total, pageURLs, thumbnails
}

// extractGalleryPages collects gallery page links and their sprite thumbnail
// geometry from a gallery document.
func extractGalleryPages(data []byte) (pageURLs []string, thumbnails []model.GalleryPageThumb) {
	_, pageURLs, thumbnails = parseGalleryDocument(data)
	return pageURLs, thumbnails
}

// galleryTotalImages parses the total image count from the ".gpc" counter.
func galleryTotalImages(data []byte) int {
	total, _, _ := parseGalleryDocument(data)
	return total
}

// galleryPagesWalkBudget returns how long the pagination walk (?p=N) may take
// for a gallery whose ".gpc" total is known. It grows with the page count
// (30s base + 0.5s per page) and is clamped to [1m, 10m] so a large gallery
// is not cut off early while a stuck walk still terminates.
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
	data, err := httpGetPage(ctx, client, galleryURL)
	if err != nil {
		return err
	}

	total, firstURLs, firstThumbs := parseGalleryDocument(data)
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
		pages := make([][]byte, window)
		errs := make([]error, window)
		var wg sync.WaitGroup
		for j := 0; j < window; j++ {
			wg.Add(1)
			go func(j int) {
				defer wg.Done()
				u, _ := url.Parse(galleryURL)
				u.RawQuery = fmt.Sprintf("p=%d", p+j)
				pages[j], errs[j] = httpGetPage(walkCtx, client, u.String())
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
			_, batchURLs, batchThumbs := parseGalleryDocument(pages[j])
			if len(batchURLs) == 0 {
				return fmt.Errorf("incomplete page list: thumbnail page %d is empty, got %d of %d pages", p+j, received, total)
			}
			if err := emit(total, batchURLs, batchThumbs); err != nil {
				return err
			}
			received += len(batchURLs)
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
	data, err := httpGetPage(ctx, client, galleryURL)
	if err != nil {
		return 0, err
	}
	total, _, _ := parseGalleryDocument(data)
	if total <= 0 {
		return 0, fmt.Errorf("cannot determine gallery total: %q counter missing or invalid", ".gpc")
	}
	return total, nil
}

// PageURLGalleryID extracts the gallery id from an ExHentai page URL of the form
// https://exhentai.org/s/<hash>/<gallery-id>-<page>. It maps a failed cached page
// URL back to its gallery so the cache can be refreshed.
func PageURLGalleryID(rawURL string) (int64, bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return 0, false
	}
	seg := u.Path
	if i := strings.LastIndex(seg, "/"); i >= 0 {
		seg = seg[i+1:]
	}
	dash := strings.LastIndex(seg, "-")
	if dash <= 0 {
		return 0, false
	}
	id, err := strconv.ParseInt(seg[:dash], 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// ScrapeGalleryPageThumb returns the sprite thumbnail geometry for a single
// gallery page index. Unlike ScrapeGalleryPages it fetches only the thumbnail
// page that contains the requested index instead of walking the whole gallery.
func ScrapeGalleryPageThumb(ctx context.Context, client *http.Client, galleryURL string, index int) (model.GalleryPageThumb, bool, error) {
	if index < 0 {
		return model.GalleryPageThumb{}, false, nil
	}

	data, err := httpGetPageDirect(ctx, client, galleryURL)
	if err != nil {
		return model.GalleryPageThumb{}, false, err
	}

	total, firstURLs, firstThumbs := parseGalleryDocument(data)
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
	pageData, err := httpGetPageDirect(ctx, client, u.String())
	if err != nil {
		return model.GalleryPageThumb{}, false, err
	}
	_, _, batchThumbs := parseGalleryDocument(pageData)
	if idx := index % perPage; idx < len(batchThumbs) && batchThumbs[idx].SpriteURL != "" {
		return batchThumbs[idx], true, nil
	}
	return model.GalleryPageThumb{}, false, nil
}
