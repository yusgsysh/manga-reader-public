package exhentai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"sync"
	"time"

	"manga-reader/internal/model"
	"manga-reader/internal/ttl"
)

// Listing navigation ("Jump/Seek") state is emitted by the site as plain JS
// variables. The cursor ids are embedded in the prevurl/nexturl values.
var (
	prevURLReg   = regexp.MustCompile(`var prevurl="([^"]*)"`)
	nextURLReg   = regexp.MustCompile(`var nexturl="([^"]*)"`)
	minDateReg   = regexp.MustCompile(`var mindate="([^"]*)"`)
	maxDateReg   = regexp.MustCompile(`var maxdate="([^"]*)"`)
	rangeMinReg  = regexp.MustCompile(`var rangemin=(\d+)`)
	rangeMaxReg  = regexp.MustCompile(`var rangemax=(\d+)`)
	rangeSpanReg = regexp.MustCompile(`var rangespan=(\d+)`)
)

// ListingNavOptions carries the upstream "Jump/Seek" query parameters. Seek is a
// date expression (YYYY, YY-MM or YYYY-MM-DD); Jump is a relative offset
// (e.g. 3d, 1w, 6m, 1y).
type ListingNavOptions struct {
	Seek string
	Jump string
}

// Apply merges the navigation parameters into an existing query.
func (n *ListingNavOptions) Apply(q url.Values) {
	if n == nil {
		return
	}
	if n.Seek != "" {
		q.Set("seek", n.Seek)
	}
	if n.Jump != "" {
		q.Set("jump", n.Jump)
	}
}

// ListingNav is the navigation metadata parsed from a listing page. It lets
// clients build a Jump/Seek UI: Prev/Next are the neighbouring cursor ids and
// the date/range fields describe the seekable span.
type ListingNav struct {
	Prev      string `json:"prev"`
	Next      string `json:"next"`
	MinDate   string `json:"min_date"`
	MaxDate   string `json:"max_date"`
	RangeMin  int    `json:"range_min"`
	RangeMax  int    `json:"range_max"`
	RangeSpan int    `json:"range_span"`
}

func matchGroup(re *regexp.Regexp, s string) string {
	m := re.FindStringSubmatch(s)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

func atoiOrZero(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// cursorFromURL extracts the gid cursor from a prevurl/nexturl value.
func cursorFromURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if v := u.Query().Get("next"); v != "" {
		return v
	}
	return u.Query().Get("prev")
}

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
func fetchListingPage(ctx context.Context, client *http.Client, firstURL string, page int, search bool) (listPageScan, error) {
	fetch := func(target string) (listPageScan, error) {
		data, err := httpGetPage(ctx, client, target)
		if err != nil {
			return listPageScan{}, err
		}
		return scanListPage(data, search), nil
	}
	if page <= 0 {
		p, err := fetch(firstURL)
		if err != nil {
			return listPageScan{}, err
		}
		setListingCursor(firstURL, 1, p.nextURL)
		return p, nil
	}

	if next, ok := getListingCursor(firstURL, page); ok {
		p, err := fetch(next)
		if err != nil {
			return listPageScan{}, err
		}
		setListingCursor(firstURL, page+1, p.nextURL)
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
		return listPageScan{}, err
	}
	setListingCursor(firstURL, 1, p.nextURL)
	for i := 1; i <= page; i++ {
		if err := ctx.Err(); err != nil {
			return listPageScan{}, err
		}
		if time.Now().After(deadline) {
			return listPageScan{}, fmt.Errorf("listing walk exceeded %s budget at page %d", walkBudget, i)
		}
		next, ok := getListingCursor(firstURL, i)
		if !ok {
			return listPageScan{}, errNoNextPage
		}
		p, err = fetch(next)
		if err != nil {
			return listPageScan{}, err
		}
		setListingCursor(firstURL, i+1, p.nextURL)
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

	results, ok := p.selected()
	if !ok {
		return []model.SearchResult{}, p.nav, nil
	}
	return results, p.nav, nil
}
