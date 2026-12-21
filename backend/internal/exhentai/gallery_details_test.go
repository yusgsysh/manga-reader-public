package exhentai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestScrapeGalleryDetailsFields(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, detailsHTML(3))
	}))
	defer srv.Close()

	detail, err := ScrapeGalleryDetails(context.Background(), srv.Client(), srv.URL+"/g/123456/abcdef1234/")
	if err != nil {
		t.Fatalf("ScrapeGalleryDetails: %v", err)
	}
	if detail.GalleryID != 123456 || detail.Token != "abcdef1234" || detail.Domain == "" {
		t.Fatalf("identity = %+v", detail)
	}
	if detail.Cover != "https://cdn.example/cover.jpg" || detail.Title != "Test Gallery" || detail.TitleJpn != "テスト" {
		t.Fatalf("cover/title = %q %q %q", detail.Cover, detail.Title, detail.TitleJpn)
	}
	if detail.Cat != "Doujinshi" || detail.Uploader != "uploader" {
		t.Fatalf("category/uploader = %q %q", detail.Cat, detail.Uploader)
	}
	if detail.Posted != "2024-01-02 03:04" || detail.Parent != 123456 || detail.Visible != "Visible" {
		t.Fatalf("posted/parent/visible = %q %d %q", detail.Posted, detail.Parent, detail.Visible)
	}
	if detail.Language != "Japanese" || detail.Translated != "TR" {
		t.Fatalf("language/translated = %q %q", detail.Language, detail.Translated)
	}
	if detail.FileSize != "12.3 MB" || detail.Length != 24 || detail.Favorited != 99 {
		t.Fatalf("size/length/favorited = %q %d %d", detail.FileSize, detail.Length, detail.Favorited)
	}
	if detail.RatingCount != 321 || detail.Rating != 4.75 || detail.TorrentCount != 7 {
		t.Fatalf("rating/torrents = %d %v %d", detail.RatingCount, detail.Rating, detail.TorrentCount)
	}
	if len(detail.Tags) != 3 {
		t.Fatalf("tags = %d, want 3", len(detail.Tags))
	}
	for i, tag := range detail.Tags {
		if tag.Namespace != "artist" || tag.Name != fmt.Sprintf("tag-%d", i) {
			t.Fatalf("tag[%d] = %+v", i, tag)
		}
	}
}

func TestScrapeGalleryDetailsCachesResult(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, detailsHTML(2))
	}))
	defer srv.Close()

	url := srv.URL + "/g/987654/abcdef1234/"
	first, err := ScrapeGalleryDetails(context.Background(), srv.Client(), url)
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	second, err := ScrapeGalleryDetails(context.Background(), srv.Client(), url)
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("upstream requests = %d, want 1", got)
	}
	if second.Title != first.Title || len(second.Tags) != len(first.Tags) {
		t.Fatalf("cached result differs: %+v vs %+v", second, first)
	}
}

func TestScrapeGalleryDetails_EmptyBodyIsSadPanda(t *testing.T) {
	resetHealGate(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	_, err := ScrapeGalleryDetails(context.Background(), srv.Client(), srv.URL+"/g/123/tok")
	if !errors.Is(err, ErrSadPanda) {
		t.Fatalf("err = %v, want ErrSadPanda", err)
	}
}
