package exhentai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	parser "github.com/yusgsysh/e-hentai-parser"
)

func TestSDKRequestsUseBrowserHeaders(t *testing.T) {
	resetFetchCacheForTest()
	t.Cleanup(resetFetchCacheForTest)

	var gotUA, gotReferer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		gotReferer = r.Header.Get("Referer")
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, detailsHTML(1))
	}))
	defer srv.Close()

	if _, err := ScrapeGalleryDetails(context.Background(), srv.Client(), srv.URL+"/g/123/tok/"); err != nil {
		t.Fatalf("ScrapeGalleryDetails: %v", err)
	}
	if gotUA != upstreamUserAgent {
		t.Errorf("User-Agent = %q, want %q", gotUA, upstreamUserAgent)
	}
	if gotReferer != ExhentaiURL+"/" {
		t.Errorf("Referer = %q, want %q", gotReferer, ExhentaiURL+"/")
	}
}

func TestSDKFollowsCrossOriginRedirect(t *testing.T) {
	resetFetchCacheForTest()
	t.Cleanup(resetFetchCacheForTest)
	resetHealGate(t)

	var targetCookie, targetReferer, targetUA string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("igneous"); err == nil {
			targetCookie = c.Value
		}
		targetReferer = r.Header.Get("Referer")
		targetUA = r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, detailsHTML(1))
	}))
	defer target.Close()

	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "igneous", Value: "fresh", Path: "/"})
		http.Redirect(w, r, target.URL+r.URL.RequestURI(), http.StatusFound)
	}))
	defer redirect.Close()

	client := clientWithCookies(t, redirect.URL,
		&http.Cookie{Name: "ipb_member_id", Value: "1"},
		&http.Cookie{Name: "igneous", Value: "stale"},
	)
	detailURL := redirect.URL + "/g/123/tok/"
	detail, err := ScrapeGalleryDetails(context.Background(), client, detailURL)
	if err != nil {
		t.Fatalf("ScrapeGalleryDetails through cross-origin redirect: %v", err)
	}
	if detail.Title != "Test Gallery" {
		t.Errorf("Title = %q, want Test Gallery", detail.Title)
	}
	if targetCookie != "fresh" {
		t.Errorf("cookie on redirected request = %q, want fresh", targetCookie)
	}
	if targetReferer != detailURL {
		t.Errorf("Referer on redirected request = %q, want %q", targetReferer, detailURL)
	}
	if targetUA != upstreamUserAgent {
		t.Errorf("User-Agent on redirected request = %q, want %q", targetUA, upstreamUserAgent)
	}
}

func TestGalleryDocumentSharedAcrossDetailAndPages(t *testing.T) {
	resetFetchCacheForTest()
	t.Cleanup(resetFetchCacheForTest)

	page := strings.Replace(detailsHTML(2), "</body>",
		`<div class="gpc">Showing 1 - 2 of 2 images</div><div id="gdt"><a href="/s/x/1-1">a</a><a href="/s/x/1-2">b</a></div></body>`, 1)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, page)
	}))
	defer srv.Close()

	client := srv.Client()
	url := srv.URL + "/g/123/tok/"
	if _, err := ScrapeGalleryDetails(context.Background(), client, url); err != nil {
		t.Fatalf("ScrapeGalleryDetails: %v", err)
	}
	total, err := ScrapeGalleryTotal(context.Background(), client, url)
	if err != nil {
		t.Fatalf("ScrapeGalleryTotal: %v", err)
	}
	if total != 2 {
		t.Fatalf("total = %d, want 2", total)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("upstream requests = %d, want 1 (detail and pages share one document)", got)
	}
}

func TestGalleryPagesDirectBypassesDocumentCache(t *testing.T) {
	resetFetchCacheForTest()
	t.Cleanup(resetFetchCacheForTest)

	page := `<html><body><div class="gpc">Showing 1 - 2 of 2 images</div><div id="gdt"><a href="/s/x/1-1">a</a><a href="/s/x/1-2">b</a></div></body></html>`
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		fmt.Fprint(w, page)
	}))
	defer srv.Close()

	client := srv.Client()
	url := srv.URL + "/g/123/tok/"
	if _, err := fetchGalleryPages(context.Background(), client, url); err != nil {
		t.Fatalf("fetchGalleryPages: %v", err)
	}
	if _, err := getGalleryPagesDirect(context.Background(), client, url); err != nil {
		t.Fatalf("getGalleryPagesDirect: %v", err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("upstream requests = %d, want 2 (direct bypasses shared documents)", got)
	}
}

func TestSDKErrAccessBlockedIsNotPermanent(t *testing.T) {
	err := sdkErr("test", "https://exhentai.org/g/1/tok/", &parser.AuthError{
		State:  parser.AuthAccessBlocked,
		Reason: "bot challenge page returned",
	})
	if !errors.Is(err, ErrRequestFailed) {
		t.Fatalf("err = %v, want ErrRequestFailed", err)
	}
	if IsPermanentUpstreamError(err) {
		t.Fatalf("ErrRequestFailed wrapped access block marked permanent: %v", err)
	}
	if got := HTTPStatusCode(err); got != 0 {
		t.Fatalf("HTTPStatusCode = %d, want 0 (not a 403 status verdict)", got)
	}
}

func TestSDKErrMapsTransportFailuresToRequestFailed(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"too many redirects", parser.ErrTooManyRedirects},
		{"cross origin redirect", parser.ErrCrossOriginRedirect},
		{"response too large", parser.ErrResponseTooLarge},
		{"invalid URL", parser.ErrInvalidURL},
		{"invalid argument", parser.ErrInvalidArgument},
		{"invalid config", parser.ErrInvalidConfig},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := sdkErr("test", "https://exhentai.org/g/1/tok/", tt.err)
			if !errors.Is(err, ErrRequestFailed) {
				t.Fatalf("err = %v, want ErrRequestFailed", err)
			}
			if !errors.Is(err, tt.err) {
				t.Fatalf("err = %v, want original %v preserved", err, tt.err)
			}
			if IsPermanentUpstreamError(err) {
				t.Fatalf("transport failure marked permanent: %v", err)
			}
		})
	}
}
