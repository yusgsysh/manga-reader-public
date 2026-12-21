package exhentai

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"manga-reader/internal/model"
)

// benchGalleryPagesHTML serves a gallery with total pages split across
// thumbnail pages, adding a fixed per-request latency so the benchmark shows
// the effect of the walk's concurrency.
func benchGalleryPagesHTML(total, perPage int, latency time.Duration) (*httptest.Server, *atomic.Int32) {
	var links strings.Builder
	links.WriteString(`<html><body><div class="gpc">Showing 1 - `)
	links.WriteString(strconv.Itoa(perPage))
	links.WriteString(` of `)
	links.WriteString(strconv.Itoa(total))
	links.WriteString(` images</div><div id="gdt">`)
	for i := 0; i < perPage; i++ {
		fmt.Fprintf(&links, `<a href="/s/x/%d-%d">p</a>`, i, i)
	}
	links.WriteString(`</div></body></html>`)
	first := links.String()

	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		time.Sleep(latency)
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Query().Get("p") == "" {
			fmt.Fprint(w, first)
			return
		}
		var page strings.Builder
		page.WriteString(`<html><body><div id="gdt">`)
		for i := 0; i < perPage; i++ {
			fmt.Fprintf(&page, `<a href="/s/x/%d-%d">p</a>`, i, i)
		}
		page.WriteString(`</div></body></html>`)
		fmt.Fprint(w, page.String())
	}))
	return srv, &requests
}

func BenchmarkStreamGalleryPages(b *testing.B) {
	const (
		total   = 2000
		perPage = 40
	)
	srv, requests := benchGalleryPagesHTML(total, perPage, 2*time.Millisecond)
	defer srv.Close()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		count := 0
		err := StreamGalleryPages(context.Background(), srv.Client(), fmt.Sprintf("%s/g/%d/tok/", srv.URL, i+1), func(t int, urls []string, _ []model.GalleryPageThumb) error {
			count += len(urls)
			return nil
		})
		if err != nil {
			b.Fatal(err)
		}
		if count != total {
			b.Fatalf("count = %d, want %d", count, total)
		}
	}
	b.Logf("requests=%d", requests.Load())
}
