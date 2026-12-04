package exhentai

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestExtractGalleryPages_ThumbnailSprite(t *testing.T) {
	const html = `<html><body><div id="gdt" class="gt200">
	<a href="https://exhentai.org/s/aaa/1-1"><div><div title="Page 1: 01.png" style="width:200px;height:282px;background:transparent url(https://cdn.hath.network/x/1-0.webp) -0px 0 no-repeat"></div><div>Page 1</div></div></a>
	<a href="https://exhentai.org/s/bbb/1-2"><div><div title="Page 2: 02.png" style="width:200px;height:282px;background:transparent url(https://cdn.hath.network/x/1-0.webp) -200px 0 no-repeat"></div><div>Page 2</div></div></a>
	<a href="https://exhentai.org/s/ccc/1-3"><div><div>Page 3</div></div></a>
	</div></body></html>`

	pageURLs, thumbnails := extractGalleryPages([]byte(html))

	if len(pageURLs) != 3 {
		t.Fatalf("pageURLs = %d, want 3", len(pageURLs))
	}
	if pageURLs[0] != "https://exhentai.org/s/aaa/1-1" {
		t.Errorf("pageURLs[0] = %q", pageURLs[0])
	}
	thumb := thumbnails[1]
	if thumb.SpriteURL == "" {
		t.Fatal("page[1].Thumbnail is empty, want sprite geometry")
	}
	if thumb.SpriteURL != "https://cdn.hath.network/x/1-0.webp" {
		t.Errorf("sprite = %q", thumb.SpriteURL)
	}
	if thumb.X != 200 || thumb.Y != 0 || thumb.Width != 200 || thumb.Height != 282 {
		t.Errorf("thumb = %+v, want x=200 y=0 w=200 h=282", thumb)
	}
	if thumbnails[2].SpriteURL != "" {
		t.Errorf("page without sprite should have empty thumbnail, got %+v", thumbnails[2])
	}
}

func TestGalleryPagesWalkBudget(t *testing.T) {
	cases := []struct {
		total int
		want  time.Duration
	}{
		{total: 0, want: time.Minute},
		{total: 10, want: time.Minute},
		{total: 60, want: time.Minute},        // 30s base + 30s
		{total: 120, want: 90 * time.Second},  // 30s + 60s
		{total: 500, want: 280 * time.Second}, // 30s + 250s
		{total: 2000, want: 10 * time.Minute}, // capped at 10m
	}
	for _, tc := range cases {
		if got := galleryPagesWalkBudget(tc.total); got != tc.want {
			t.Errorf("galleryPagesWalkBudget(%d) = %s, want %s", tc.total, got, tc.want)
		}
	}
}

func TestScrapeGalleryPageThumb(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Query().Get("p") {
		case "", "0":
			fmt.Fprint(w, `<html><body><div class="gpc">Showing 1 - 2 of 4 images</div><div id="gdt">
			<a href="https://exhentai.org/s/a/1-1"><div><div style="width:4px;height:4px;background:transparent url(https://cdn.hath.network/1-0.webp) -0px 0 no-repeat"></div></div></a>
			<a href="https://exhentai.org/s/b/1-2"><div><div style="width:4px;height:4px;background:transparent url(https://cdn.hath.network/1-0.webp) -4px 0 no-repeat"></div></div></a>
			</div></body></html>`)
		case "1":
			fmt.Fprint(w, `<html><body><div class="gpc">Showing 3 - 4 of 4 images</div><div id="gdt">
			<a href="https://exhentai.org/s/c/1-3"><div><div style="width:4px;height:4px;background:transparent url(https://cdn.hath.network/1-1.webp) -0px 0 no-repeat"></div></div></a>
			<a href="https://exhentai.org/s/d/1-4"><div><div style="width:4px;height:4px;background:transparent url(https://cdn.hath.network/1-1.webp) -4px 0 no-repeat"></div></div></a>
			</div></body></html>`)
		default:
			fmt.Fprint(w, `<html><body></body></html>`)
		}
	}))
	t.Cleanup(srv.Close)

	thumb, found, err := ScrapeGalleryPageThumb(t.Context(), srv.Client(), srv.URL+"/g/1/tok/", 3)
	if err != nil {
		t.Fatalf("ScrapeGalleryPageThumb: %v", err)
	}
	if !found {
		t.Fatal("expected page 3 thumbnail")
	}
	if !strings.HasSuffix(thumb.SpriteURL, "1-1.webp") || thumb.X != 4 {
		t.Errorf("thumb = %+v, want sprite 1-1.webp at x=4", thumb)
	}

	if _, found, _ := ScrapeGalleryPageThumb(t.Context(), srv.Client(), srv.URL+"/g/1/tok/", 4); found {
		t.Error("index beyond total should not be found")
	}
}

func TestPageURLGalleryID(t *testing.T) {
	cases := []struct {
		url string
		id  int64
		ok  bool
	}{
		{"https://exhentai.org/s/aaa/123-38", 123, true},
		{"https://exhentai.org/s/bbb/999999-1", 999999, true},
		{"https://exhentai.org/g/123/tok/", 0, false},
		{"https://exhentai.org/s/aaa/notanumber-1", 0, false},
		{"", 0, false},
	}
	for _, tc := range cases {
		id, ok := PageURLGalleryID(tc.url)
		if ok != tc.ok || id != tc.id {
			t.Errorf("PageURLGalleryID(%q) = (%d, %v), want (%d, %v)", tc.url, id, ok, tc.id, tc.ok)
		}
	}
}

func TestScrapeGalleryTotal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><body><div class="gpc">Showing 1 - 40 of 123 images</div></body></html>`)
	}))
	t.Cleanup(srv.Close)

	total, err := ScrapeGalleryTotal(t.Context(), srv.Client(), srv.URL+"/g/1/tok/")
	if err != nil {
		t.Fatalf("ScrapeGalleryTotal: %v", err)
	}
	if total != 123 {
		t.Errorf("total = %d, want 123", total)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body>no counter</body></html>`)
	}))
	t.Cleanup(bad.Close)
	if _, err := ScrapeGalleryTotal(t.Context(), bad.Client(), bad.URL+"/g/1/tok/"); err == nil {
		t.Error("missing .gpc counter should error")
	}
}

func TestParseGalleryDocumentEdges(t *testing.T) {
	data := []byte(`<html><body>
<div class="gpc">Showing 1 - 3 of 1,234 images</div>
<div id="gdt">
<a href="https://exhentai.org/s/a/1-1?x=1&amp;y=2"><div><div style="width:200px;height:282px;background:transparent url(https://cdn.example/1-0.webp) --200px --4px no-repeat"></div></div></a>
<a href="https://exhentai.org/s/b/1-2"><div><div>no style</div></div></a>
<a href=""><div><div style="width:1px;height:1px;background:url(x) 0 0"></div></div></a>
<a href="https://exhentai.org/s/c/1-3"><div><div style="width:4px;height:4px;background:url(y) -4px 0"></div></div>
</div></body></html>`)
	total, urls, thumbs := parseGalleryDocument(data)
	if total != 1234 {
		t.Fatalf("total = %d, want 1234", total)
	}
	if len(urls) != 3 || len(thumbs) != 3 {
		t.Fatalf("urls=%d thumbs=%d, want 3/3", len(urls), len(thumbs))
	}
	if urls[0] != "https://exhentai.org/s/a/1-1?x=1&y=2" {
		t.Errorf("url[0] = %q, want entity-decoded href", urls[0])
	}
	// The escaped --200px --4px does not match the sprite regex, so the first
	// anchor keeps an empty thumbnail just like a missing style.
	if thumbs[0].SpriteURL != "" {
		t.Errorf("thumbs[0] = %+v, want empty", thumbs[0])
	}
	if thumbs[1].SpriteURL != "" {
		t.Errorf("thumbs[1] = %+v, want empty", thumbs[1])
	}
	// The final anchor has no end tag; the next start/new anchor and EOF must
	// still flush it.
	if thumbs[2].X != 4 || thumbs[2].Width != 4 || thumbs[2].Height != 4 {
		t.Errorf("thumbs[2] = %+v, want x=4 w=4 h=4", thumbs[2])
	}
}
