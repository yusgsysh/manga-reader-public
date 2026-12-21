package exhentai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	parser "github.com/yusgsysh/e-hentai-parser"
)

func TestScrapeGalleryTorrents_ParseErrors(t *testing.T) {
	t.Run("empty torrent list page", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><body><div id="torrentinfo"><h1>No torrents</h1></div></body></html>`)
		}))
		defer srv.Close()

		got, err := ScrapeGalleryTorrents(context.Background(), srv.Client(), srv.URL, "1", "tok")
		if err != nil {
			t.Fatalf("ScrapeGalleryTorrents: %v", err)
		}
		if got == nil || len(got) != 0 {
			t.Fatalf("torrents = %#v, want empty slice", got)
		}
	})

	t.Run("missing torrentinfo marker", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><body><p>unexpected upstream page</p></body></html>`)
		}))
		defer srv.Close()

		_, err := ScrapeGalleryTorrents(context.Background(), srv.Client(), srv.URL, "1", "tok")
		if !errors.Is(err, ErrParsingFailed) {
			t.Fatalf("err = %v, want ErrParsingFailed", err)
		}
		if !errors.Is(err, parser.ErrParse) {
			t.Fatalf("err = %v, want wrapped parser.ErrParse", err)
		}
	})
}
