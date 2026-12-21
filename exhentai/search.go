package exhentai

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var foundReg = regexp.MustCompile(`Found(?: about)? ([\d,]+)\+? results?`)
var foundThousandsReg = regexp.MustCompile(`Found thousands of results`)

// BuildSearchQuery renders the upstream search query parameters for a keyword,
// category filter and optional advanced filters.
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
