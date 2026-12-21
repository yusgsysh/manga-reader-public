package exhentai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	parser "github.com/yusgsysh/e-hentai-parser"

	"manga-reader/internal/model"
)

// SearchOptions is parsed/encoded by the standalone exhentai module.
type SearchOptions = parser.SearchOptions

// BuildSearchQuery renders the upstream search query parameters.
func BuildSearchQuery(keyword string, categories []string, opts *SearchOptions) url.Values {
	return parser.BuildSearchQuery(keyword, categories, opts)
}

func ScrapeSearch(ctx context.Context, client *http.Client, siteURL, keyword string, categories []string, page int, opts *SearchOptions, navOpts *ListingNavOptions) (total int, results []model.SearchResult, nav ListingNav, err error) {
	u, err := url.Parse(siteURL)
	if err != nil {
		return 0, nil, ListingNav{}, err
	}
	q := BuildSearchQuery(keyword, categories, opts)
	navOpts.Apply(q)
	u.RawQuery = q.Encode()
	firstURL := u.String()

	p, err := fetchListingPage(ctx, client, firstURL, page, true)
	if err != nil {
		if errors.Is(err, errNoNextPage) {
			if page == 0 {
				return 0, []model.SearchResult{}, ListingNav{}, nil
			}
			firstPage, ferr := scanFirstSearchPage(ctx, client, firstURL)
			if ferr != nil {
				return 0, nil, ListingNav{}, ferr
			}
			total, ok := firstPage.SearchTotal, firstPage.SearchTotalOK
			if !ok || total == 0 {
				return 0, []model.SearchResult{}, ListingNav{}, nil
			}
			return total, []model.SearchResult{}, ListingNav{}, nil
		}
		return 0, nil, ListingNav{}, err
	}

	if p.NoHits != "" {
		// A "no results" page is a successful empty outcome, not an error.
		return 0, []model.SearchResult{}, ListingNav{}, nil
	}

	total, ok := p.SearchTotal, p.SearchTotalOK
	if !ok && page > 0 {
		if firstPage, ferr := scanFirstSearchPage(ctx, client, firstURL); ferr == nil {
			total, ok = firstPage.SearchTotal, firstPage.SearchTotalOK
		}
	}
	if !ok {
		return 0, nil, ListingNav{}, fmt.Errorf("could not parse result count")
	}
	if total == 0 {
		return 0, []model.SearchResult{}, ListingNav{}, nil
	}

	if !p.ResultsFound {
		return 0, nil, ListingNav{}, fmt.Errorf("empty results table")
	}
	return total, p.Results, p.Nav, nil
}

// scanFirstSearchPage re-reads the first results page (from the short-lived
// body cache) for its result count when a later page omitted the banner.
func scanFirstSearchPage(ctx context.Context, client *http.Client, firstURL string) (parser.ListPage, error) {
	data, err := httpGetPage(ctx, client, firstURL)
	if err != nil {
		return parser.ListPage{}, err
	}
	p, err := parser.ParseListPageWithError(data, true)
	if err != nil {
		return parser.ListPage{}, wrapParsingFailed(err)
	}
	return p, nil
}
