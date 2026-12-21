package exhentai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	parser "github.com/yusgsysh/e-hentai-parser"

	"manga-reader/internal/model"
	"manga-reader/internal/ttl"
)

// Listing and navigation shapes are parsed by the standalone exhentai module.
type ListingNav = parser.ListingNav
type ListingNavOptions = parser.ListingNavOptions

// errNoNextPage reports that a cursor-paginated listing has no further pages.
var errNoNextPage = errors.New("no next page")

// ExHentai paginates listings (front page, watched, popular, search) with a
// next=<gallery-id> cursor rather than ?page=N, so pages cannot be addressed
// directly. We remember each page's URL the first time we walk to it, which
// makes sequential access (the infinite-scroll case) cost one upstream request
// per page instead of re-walking from page 0 every time. The cursor lifetime
// lives in internal/ttl.

type listingCursor struct {
	url     string
	expires time.Time
}

var listingCursors = struct {
	mu sync.Mutex
	m  map[string]listingCursor
}{m: make(map[string]listingCursor)}

func listingCursorKey(firstURL string, page int) string {
	return firstURL + "\x00" + strconv.Itoa(page)
}

func getListingCursor(firstURL string, page int) (string, bool) {
	key := listingCursorKey(firstURL, page)
	listingCursors.mu.Lock()
	defer listingCursors.mu.Unlock()
	entry, ok := listingCursors.m[key]
	if !ok {
		return "", false
	}
	if time.Now().After(entry.expires) {
		delete(listingCursors.m, key)
		return "", false
	}
	return entry.url, true
}

func setListingCursor(firstURL string, page int, u string) {
	if u == "" {
		return
	}
	listingCursors.mu.Lock()
	defer listingCursors.mu.Unlock()
	if len(listingCursors.m) > 2000 {
		listingCursors.m = make(map[string]listingCursor)
	}
	listingCursors.m[listingCursorKey(firstURL, page)] = listingCursor{
		url:     u,
		expires: time.Now().Add(ttl.ListingCursor),
	}
}

// fetchListingPage returns the scanned page for the given 0-indexed page of a
// cursor-paginated listing. Cursors discovered while walking are cached so a
// later request for the next page can jump straight to it. Each fetched page
// is tokenized once; the final page's scan is reused by the caller for results
// and navigation.
// fetchListPage fetches one listing/search page through the SDK Client,
// sharing the parsed page for a short window so a cold cursor walk and the
// page-0 total fallback do not request the same URL twice. A page with no
// result table is the upstream's empty-listing shape, not a failure.
func fetchListPage(ctx context.Context, client *http.Client, target string, search bool) (parser.ListPage, error) {
	mode, op := "LISTING", "gallery listing"
	if search {
		mode, op = "SEARCH", "search"
	}
	value, err := fetchOnce(ctx, client, fetchCacheKey(client, mode, target), func(fetchCtx context.Context) (any, error) {
		p, err := sdkDo(fetchCtx, client, target, op, func(c *parser.Client) (*parser.ListPage, error) {
			if search {
				return c.GetSearchPage(fetchCtx, target)
			}
			return c.GetListingPage(fetchCtx, target)
		})
		if err != nil {
			if errors.Is(err, parser.ErrUnexpectedPage) {
				return parser.ListPage{}, nil
			}
			return parser.ListPage{}, err
		}
		if p == nil {
			return parser.ListPage{}, nil
		}
		return *p, nil
	})
	if err != nil {
		return parser.ListPage{}, err
	}
	return value.(parser.ListPage), nil
}

func fetchListingPage(ctx context.Context, client *http.Client, firstURL string, page int, search bool) (parser.ListPage, error) {
	fetch := func(target string) (parser.ListPage, error) {
		return fetchListPage(ctx, client, target, search)
	}
	if page <= 0 {
		p, err := fetch(firstURL)
		if err != nil {
			return parser.ListPage{}, err
		}
		setListingCursor(firstURL, 1, p.NextURL)
		return p, nil
	}

	if next, ok := getListingCursor(firstURL, page); ok {
		p, err := fetch(next)
		if err != nil {
			return parser.ListPage{}, err
		}
		setListingCursor(firstURL, page+1, p.NextURL)
		return p, nil
	}

	// No cached cursor for this page: walk from the first page, caching as we go.
	//
	// The walk is bounded three ways: the caller rejects absurd page numbers,
	// client cancellation aborts between hops, and a wall-clock budget caps a
	// cold walk even if the caller keeps its connection open (each hop may
	// block for upstreamDocTimeout). Progress is cached, so a retry resumes
	// from the last reached cursor instead of restarting.
	const walkBudget = 90 * time.Second
	deadline := time.Now().Add(walkBudget)
	p, err := fetch(firstURL)
	if err != nil {
		return parser.ListPage{}, err
	}
	setListingCursor(firstURL, 1, p.NextURL)
	for i := 1; i <= page; i++ {
		if err := ctx.Err(); err != nil {
			return parser.ListPage{}, err
		}
		if time.Now().After(deadline) {
			return parser.ListPage{}, fmt.Errorf("listing walk exceeded %s budget at page %d", walkBudget, i)
		}
		next, ok := getListingCursor(firstURL, i)
		if !ok {
			return parser.ListPage{}, errNoNextPage
		}
		p, err = fetch(next)
		if err != nil {
			return parser.ListPage{}, err
		}
		setListingCursor(firstURL, i+1, p.NextURL)
	}
	return p, nil
}

func ScrapeGalleryList(ctx context.Context, client *http.Client, listURL string, page int, categories []string, opts *SearchOptions, navOpts *ListingNavOptions) (results []model.SearchResult, nav ListingNav, err error) {
	u, err := url.Parse(listURL)
	if err != nil {
		return nil, ListingNav{}, err
	}

	existing := u.Query()
	if opts != nil {
		newParams := BuildSearchQuery("", categories, opts)
		for k, vs := range newParams {
			for _, v := range vs {
				existing.Set(k, v)
			}
		}
	}
	navOpts.Apply(existing)
	u.RawQuery = existing.Encode()

	p, err := fetchListingPage(ctx, client, u.String(), page, false)
	if err != nil {
		if errors.Is(err, errNoNextPage) {
			return []model.SearchResult{}, ListingNav{}, nil
		}
		return nil, ListingNav{}, err
	}

	if !p.ResultsFound {
		return []model.SearchResult{}, p.Nav, nil
	}
	return p.Results, p.Nav, nil
}
