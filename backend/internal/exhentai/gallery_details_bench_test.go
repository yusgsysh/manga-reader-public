package exhentai

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// detailsHTML builds a representative gallery page: seven metadata rows,
// rating/torrent counters and a tag list large enough to dominate parsing.
func detailsHTML(tags int) string {
	var b strings.Builder
	b.WriteString(`<html><body>`)
	b.WriteString(`<div id="gd1"><div style="background:url(https://cdn.example/cover.jpg) -0px -0px no-repeat"></div></div>`)
	b.WriteString(`<div id="gn">Test Gallery</div><div id="gj">テスト</div>`)
	b.WriteString(`<div id="gdc"><div>Doujinshi</div></div>`)
	b.WriteString(`<div id="gdn"><a href="/uploader">uploader</a></div>`)
	b.WriteString(`<div id="gdd"><table><tbody>`)
	for _, cell := range []string{"2024-01-02 03:04", "123456", "Visible", "Japanese <span>TR</span>", "12.3 MB", "24 pages", "99 times"} {
		fmt.Fprintf(&b, `<tr><td class="gdt1">label</td><td class="gdt2">%s</td></tr>`, cell)
	}
	b.WriteString(`</tbody></table></div>`)
	b.WriteString(`<div id="rating_count">321</div><div id="rating_label">Average: 4.75</div>`)
	b.WriteString(`<a onclick="return gallerytorrents.php?gid=1">Torrent Download (7)</a>`)
	b.WriteString(`<div id="taglist"><table><tbody><tr><td>artist:</td><td>`)
	for i := 0; i < tags; i++ {
		fmt.Fprintf(&b, `<div><a href="/tag/%d">tag-%d</a></div>`, i, i)
	}
	b.WriteString(`</td></tr></tbody></table></div>`)
	b.WriteString(`</body></html>`)
	return b.String()
}

func BenchmarkScrapeGalleryDetails(b *testing.B) {
	page := detailsHTML(200)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, page)
	}))
	defer srv.Close()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Unique path so the short-lived document cache does not turn the
		// benchmark into a parse-only benchmark after the first iteration.
		detail, err := ScrapeGalleryDetails(context.Background(), srv.Client(), fmt.Sprintf("%s/g/%d/tok", srv.URL, i))
		if err != nil {
			b.Fatal(err)
		}
		if detail.Title != "Test Gallery" || len(detail.Tags) != 200 {
			b.Fatalf("unexpected detail: title=%q tags=%d", detail.Title, len(detail.Tags))
		}
	}
}

// BenchmarkScrapeGalleryDetailsWarm measures the short-TTL detail cache.
func BenchmarkScrapeGalleryDetailsWarm(b *testing.B) {
	page := detailsHTML(200)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, page)
	}))
	defer srv.Close()
	url := srv.URL + "/g/9/tok"
	if _, err := ScrapeGalleryDetails(context.Background(), srv.Client(), url); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ScrapeGalleryDetails(context.Background(), srv.Client(), url); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkScrapeGalleryDetailsParseCached measures the previous warm path:
// the document is cached, but the selector pass still runs on every request.
func BenchmarkScrapeGalleryDetailsParseCached(b *testing.B) {
	page := detailsHTML(200)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, page)
	}))
	defer srv.Close()
	url := srv.URL + "/g/10/tok"
	if _, err := ScrapeGalleryDetails(context.Background(), srv.Client(), url); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := scrapeGalleryDetails(context.Background(), srv.Client(), url); err != nil {
			b.Fatal(err)
		}
	}
}
