package exhentai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"manga-reader/internal/model"
)

var foundReg = regexp.MustCompile(`Found(?: about)? ([\d,]+)\+? results?`)
var foundThousandsReg = regexp.MustCompile(`Found thousands of results`)

type SearchOptions struct {
	Tags []string

	MinPages  *int
	MaxPages  *int
	MinRating *int

	HasTorrent      bool
	IncludeExpunged bool

	DisableLanguageFilter bool
	DisableUploaderFilter bool
	DisableTagFilter      bool
}

func BuildSearchQuery(keyword string, categories []string, opts *SearchOptions) url.Values {
	q := url.Values{}

	if len(categories) > 0 {
		catVal := BuildCategoryFilter(categories)
		if catVal != "" {
			q.Set("f_cats", catVal)
		}
	}

	if opts == nil {
		if keyword != "" {
			q.Set("f_search", keyword)
		}
		return q
	}

	advanced := false

	searchTerms := make([]string, 0, len(opts.Tags)+1)
	if keyword != "" {
		searchTerms = append(searchTerms, keyword)
	}
	for _, tag := range opts.Tags {
		tag = strings.TrimSpace(tag)
		if tag != "" {
			searchTerms = append(searchTerms, "tag:"+tag)
		}
	}
	if len(searchTerms) > 0 {
		q.Set("f_search", strings.Join(searchTerms, " "))
	}
	if len(opts.Tags) > 0 {
		advanced = true
	}

	// ExHentai treats empty/zero page bounds as "unset" (search_presubmit
	// disables them before submit), so only forward positive values.
	if opts.MinPages != nil && *opts.MinPages > 0 {
		q.Set("f_spf", strconv.Itoa(*opts.MinPages))
		advanced = true
	}
	if opts.MaxPages != nil && *opts.MaxPages > 0 {
		q.Set("f_spt", strconv.Itoa(*opts.MaxPages))
		advanced = true
	}
	if opts.MinRating != nil {
		q.Set("f_srdd", strconv.Itoa(*opts.MinRating))
		advanced = true
	}
	if opts.HasTorrent {
		q.Set("f_sto", "on")
		advanced = true
	}
	if opts.IncludeExpunged {
		q.Set("f_sh", "on")
		advanced = true
	}
	if opts.DisableLanguageFilter {
		q.Set("f_sfl", "on")
		advanced = true
	}
	if opts.DisableUploaderFilter {
		q.Set("f_sfu", "on")
		advanced = true
	}
	if opts.DisableTagFilter {
		q.Set("f_sft", "on")
		advanced = true
	}

	if advanced {
		q.Set("advsearch", "1")
	}

	return q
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
			total, ok := firstPage.searchTotal, firstPage.searchTotalOK
			if !ok || total == 0 {
				return 0, []model.SearchResult{}, ListingNav{}, nil
			}
			return total, []model.SearchResult{}, ListingNav{}, nil
		}
		return 0, nil, ListingNav{}, err
	}

	if p.noHits != "" {
		// A "no results" page is a successful empty outcome, not an error.
		return 0, []model.SearchResult{}, ListingNav{}, nil
	}

	total, ok := p.searchTotal, p.searchTotalOK
	if !ok && page > 0 {
		if firstPage, ferr := scanFirstSearchPage(ctx, client, firstURL); ferr == nil {
			total, ok = firstPage.searchTotal, firstPage.searchTotalOK
		}
	}
	if !ok {
		return 0, nil, ListingNav{}, fmt.Errorf("could not parse result count")
	}
	if total == 0 {
		return 0, []model.SearchResult{}, ListingNav{}, nil
	}

	results, ok = p.selected()
	if !ok {
		return 0, nil, ListingNav{}, fmt.Errorf("empty results table")
	}
	return total, results, p.nav, nil
}

// scanFirstSearchPage re-reads the first results page (from the short-lived
// body cache) for its result count when a later page omitted the banner.
func scanFirstSearchPage(ctx context.Context, client *http.Client, firstURL string) (listPageScan, error) {
	data, err := httpGetPage(ctx, client, firstURL)
	if err != nil {
		return listPageScan{}, err
	}
	return scanListPage(data, true), nil
}
