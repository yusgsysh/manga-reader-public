package exhentai

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
)

// listingHTML renders a minimal listing page whose "Next >" cursor points at
// nextHref (omit nextHref to simulate the last page).
func listingHTML(nextHref string) string {
	next := ""
	if nextHref != "" {
		next = `<a href="` + nextHref + `">Next &gt;</a>`
	}
	return `<html><head><title>x</title></head><body><div class="ido">` + next + `</div>` +
		`<table class="itg gltc"><tbody><tr><th>Title</th></tr></tbody></table></body></html>`
}

func cursorServer(t *testing.T, render func(withBanner bool, nextHref string) string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "text/html")
		n := 1
		if v := r.URL.Query().Get("next"); v != "" {
			n, _ = strconv.Atoi(v)
		}
		fmt.Fprint(w, render(r.URL.Query().Get("next") == "", fmt.Sprintf("%s/?next=%d", srv.URL, n+1)))
	}))
	t.Cleanup(srv.Close)
	return srv, &requests
}

func TestScrapeGalleryList_SequentialPagesUseCachedCursor(t *testing.T) {
	srv, requests := cursorServer(t, func(_ bool, nextHref string) string {
		return listingHTML(nextHref)
	})

	for page := range 4 {
		results, _, err := ScrapeGalleryList(t.Context(), srv.Client(), srv.URL+"/", page, nil, nil, nil)
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		if len(results) != 0 {
			t.Fatalf("page %d: expected empty results, got %d", page, len(results))
		}
	}
	if got := requests.Load(); got != 4 {
		t.Errorf("upstream requests = %d, want 4 (one per sequential page)", got)
	}
}

func TestScrapeGalleryList_RandomAccessWalksThenCaches(t *testing.T) {
	srv, requests := cursorServer(t, func(_ bool, nextHref string) string {
		return listingHTML(nextHref)
	})

	if _, _, err := ScrapeGalleryList(t.Context(), srv.Client(), srv.URL+"/", 2, nil, nil, nil); err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if got := requests.Load(); got != 3 {
		t.Errorf("after random page 2: requests = %d, want 3 (walk 0..2)", got)
	}
	if _, _, err := ScrapeGalleryList(t.Context(), srv.Client(), srv.URL+"/", 3, nil, nil, nil); err != nil {
		t.Fatalf("page 3: %v", err)
	}
	if got := requests.Load(); got != 4 {
		t.Errorf("after page 3: requests = %d, want 4 (reuse cached cursor)", got)
	}
}

func TestListingNavOptions_Apply(t *testing.T) {
	// A nil receiver is a plain paginated request: Apply must leave the query
	// untouched rather than panic.
	q := url.Values{}
	(*ListingNavOptions)(nil).Apply(q)
	if len(q) != 0 {
		t.Errorf("nil options must not modify the query, got %v", q)
	}

	nav := &ListingNavOptions{Seek: "2020-01", Jump: "1y"}
	nav.Apply(q)

	if got := q.Get("seek"); got != "2020-01" {
		t.Errorf("seek = %q, want %q", got, "2020-01")
	}
	if got := q.Get("jump"); got != "1y" {
		t.Errorf("jump = %q, want %q", got, "1y")
	}
}

func TestScrapeGalleryList_ForwardsNavParams(t *testing.T) {
	var srv *httptest.Server
	var gotJump string
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotJump = r.URL.Query().Get("jump")
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, listingHTML(""))
	}))
	t.Cleanup(srv.Close)

	results, _, err := ScrapeGalleryList(t.Context(), srv.Client(), srv.URL+"/", 0, nil, nil, &ListingNavOptions{Jump: "3d"})
	if err != nil {
		t.Fatalf("ScrapeGalleryList: %v", err)
	}
	if gotJump != "3d" {
		t.Errorf("upstream jump = %q, want %q", gotJump, "3d")
	}
	if len(results) != 0 {
		t.Errorf("results = %d, want 0", len(results))
	}
}
