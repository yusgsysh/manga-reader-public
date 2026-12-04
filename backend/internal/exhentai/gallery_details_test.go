package exhentai

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestParseGalleryDetailClassifiesAuthPages(t *testing.T) {
	cases := []struct {
		name string
		html string
		want galleryDetailClass
	}{
		{"sad panda", `<html><head></head><body></body></html>`, detailSadPanda},
		{"ip banned", `<html><body>This IP address has been temporarily banned</body></html>`, detailIPBanned},
		{"normal", `<html><body><div id="gn">ok</div></body></html>`, detailOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, got := parseGalleryDetail("https://exhentai.org/g/1/tok/", []byte(tc.html)); got != tc.want {
				t.Fatalf("class = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestParseGalleryDetailWithoutTbody covers upstream pages that omit the
// implicit <tbody> element. Browsers insert it while parsing, so the old
// goquery selectors matched, but the streaming tokenizer sees the raw source and
// must not depend on it.
func TestParseGalleryDetailWithoutTbody(t *testing.T) {
	page := strings.ReplaceAll(detailsHTML(3), "<tbody>", "")
	page = strings.ReplaceAll(page, "</tbody>", "")

	detail, class := parseGalleryDetail("https://e-hentai.org/g/123456/abcdef1234/", []byte(page))
	if class != detailOK {
		t.Fatalf("class = %d, want detailOK", class)
	}
	if detail.Length != 24 {
		t.Errorf("Length = %d, want 24", detail.Length)
	}
	if detail.Favorited != 99 {
		t.Errorf("Favorited = %d, want 99", detail.Favorited)
	}
	if detail.Posted != "2024-01-02 03:04" || detail.Language != "Japanese" || detail.Translated != "TR" {
		t.Errorf("metadata = posted %q language %q translated %q", detail.Posted, detail.Language, detail.Translated)
	}
	if len(detail.Tags) != 3 {
		t.Fatalf("tags = %d, want 3", len(detail.Tags))
	}
	if detail.Tags[0].Namespace != "artist" || detail.Tags[0].Name != "tag-0" {
		t.Errorf("tag[0] = %+v", detail.Tags[0])
	}
}

func TestParseGalleryDetailMissingFieldsDoesNotPanic(t *testing.T) {
	detail, class := parseGalleryDetail("https://exhentai.org/g/2/tok/", []byte(`<html><body><div id="gn">Only title</div></body></html>`))
	if class != detailOK || detail.Title != "Only title" || len(detail.Tags) != 0 {
		t.Fatalf("detail = %+v class=%d", detail, class)
	}
	if detail.Parent != 0 || detail.Length != 0 || detail.Favorited != 0 || detail.Rating != 0 {
		t.Fatalf("zero fields = %+v", detail)
	}
}
