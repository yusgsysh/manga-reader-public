package exhentai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	parser "github.com/yusgsysh/e-hentai-parser"
)

// sdkSadPandaPage is the empty rejection document the SDK classifies as a
// session-expired sad panda page.
const sdkSadPandaPage = `<html><head></head><body></body></html>`

const torrentInfoHTML = `<!DOCTYPE html><html><head></head><body>
<div id="torrentinfo">
<h1>[Yanje] Test.zip</h1>
<table id="ett">
<tr><td>Posted</td><td>2026-10-02 06:30</td><td>Seeds</td><td>9</td></tr>
<tr><td>Uploader</td><td>Konazumi</td><td>DLers</td><td>5</td></tr>
<tr><td>Size</td><td>42.13 MiB</td><td>Completes</td><td>12</td></tr>
</table>
<table>
<tr><td><a href="https://exhentai.org/torrent/4225833/1234567-seg/98e51ff1f6815ede2484eb899c107545068a685e.torrent">Personalized Torrent</a></td></tr>
<tr><td><a href="https://exhentai.org/torrent/4225833/98e51ff1f6815ede2484eb899c107545068a685e.torrent">Redistributable Torrent</a></td></tr>
</table>
<div id="etd">No comments were given for this torrent.</div>
</div>
</body></html>`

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

func TestScrapeGalleryTorrentInfo_UsesSDKPostAndCaches(t *testing.T) {
	resetFetchCacheForTest()
	t.Cleanup(resetFetchCacheForTest)
	resetHealGate(t)

	var (
		requests  int
		gotMethod string
		gotPath   string
		gotQuery  url.Values
		gotForm   url.Values
		gotCT     string
		gotCookie string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotQuery = r.URL.Query()
		gotCT = r.Header.Get("Content-Type")
		_ = r.ParseForm()
		gotForm = r.PostForm
		if c, err := r.Cookie("ipb_member_id"); err == nil {
			gotCookie = c.Value
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, torrentInfoHTML)
	}))
	defer srv.Close()

	client := clientWithCookies(t, srv.URL,
		&http.Cookie{Name: "ipb_member_id", Value: "1"},
		&http.Cookie{Name: "igneous", Value: "fresh"},
	)

	for range 2 {
		info, err := ScrapeGalleryTorrentInfo(context.Background(), client, srv.URL, "4225833", "tok", "2250081")
		if err != nil {
			t.Fatalf("ScrapeGalleryTorrentInfo: %v", err)
		}
		if info.Info.Seeds != 9 || info.Info.Dlers != 5 || info.Info.Completes != 12 ||
			info.Info.Posted != "2026-10-02 06:30" || info.Info.Uploader != "Konazumi" ||
			info.Info.Size != "42.13 MiB" {
			t.Errorf("info = %+v", info.Info)
		}
		if !strings.Contains(info.Info.Comments, "No comments") {
			t.Errorf("comments = %q", info.Info.Comments)
		}
		if !info.Info.Personalized {
			t.Errorf("personalized = false, want true")
		}
		if info.PersonalizedURL == "" || info.RedistributableURL == "" {
			t.Errorf("urls = %+v", info)
		}
	}

	if requests != 1 {
		t.Fatalf("upstream requests = %d, want 1 (10s fetchOnce dedupe)", requests)
	}
	if gotMethod != http.MethodPost || gotPath != "/gallerytorrents.php" {
		t.Errorf("request = %s %s, want POST /gallerytorrents.php", gotMethod, gotPath)
	}
	if gotQuery.Get("gid") != "4225833" || gotQuery.Get("t") != "tok" {
		t.Errorf("query = %v, want gid=4225833 t=tok", gotQuery)
	}
	if gotForm.Get("gtid") != "2250081" || gotForm.Get("torrent_info") != "Information" {
		t.Errorf("form = %v, want gtid=2250081 torrent_info=Information", gotForm)
	}
	if !strings.HasPrefix(gotCT, "application/x-www-form-urlencoded") {
		t.Errorf("Content-Type = %q", gotCT)
	}
	if gotCookie != "1" {
		t.Errorf("cookie = %q, want 1", gotCookie)
	}
}

func TestScrapeGalleryTorrentInfo_HealsStaleIgneous(t *testing.T) {
	resetFetchCacheForTest()
	t.Cleanup(resetFetchCacheForTest)
	resetHealGate(t)

	var (
		requests int
		sent     []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		ig, err := r.Cookie("igneous")
		if err == nil {
			sent = append(sent, ig.Value)
		} else {
			sent = append(sent, "")
		}
		if err == nil && ig.Value == "stale" {
			http.SetCookie(w, &http.Cookie{Name: "igneous", Value: "fresh", Path: "/"})
			fmt.Fprint(w, sdkSadPandaPage)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "igneous", Value: "fresh", Path: "/"})
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, torrentInfoHTML)
	}))
	defer srv.Close()

	client := clientWithCookies(t, srv.URL,
		&http.Cookie{Name: "ipb_member_id", Value: "1"},
		&http.Cookie{Name: "igneous", Value: "stale"},
	)

	info, err := ScrapeGalleryTorrentInfo(context.Background(), client, srv.URL, "4225833", "tok", "2250081")
	if err != nil {
		t.Fatalf("ScrapeGalleryTorrentInfo: %v", err)
	}
	if info.Info.Seeds != 9 {
		t.Errorf("Seeds = %d, want 9", info.Info.Seeds)
	}
	if requests != 2 {
		t.Fatalf("upstream requests = %d, want 2 (sad panda then heal)", requests)
	}
	if len(sent) != 2 || sent[0] != "stale" || sent[1] != "" {
		t.Errorf("sent igneous values = %q, want [stale \"\"]", sent)
	}
	if !hasCookie(client, srv.URL, "igneous") {
		t.Error("retry did not leave the server-issued igneous cookie in the jar")
	}
}

func TestScrapeGalleryTorrentInfo_MapsSadPandaAndInvalidID(t *testing.T) {
	resetFetchCacheForTest()
	t.Cleanup(resetFetchCacheForTest)
	resetHealGate(t)

	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		fmt.Fprint(w, sdkSadPandaPage)
	}))
	defer srv.Close()

	// No igneous cookie means there is nothing to drop and no heal retry.
	client := clientWithCookies(t, srv.URL, &http.Cookie{Name: "ipb_member_id", Value: "1"})
	if _, err := ScrapeGalleryTorrentInfo(context.Background(), client, srv.URL, "4225833", "tok", "2250081"); !errors.Is(err, ErrSadPanda) {
		t.Fatalf("sad panda err = %v, want ErrSadPanda", err)
	}
	if requests != 1 {
		t.Fatalf("upstream requests = %d, want 1 (no igneous to drop)", requests)
	}

	before := requests
	if _, err := ScrapeGalleryTorrentInfo(context.Background(), client, srv.URL, "4225833", "tok", "bad/id"); !errors.Is(err, ErrRequestFailed) {
		t.Fatalf("invalid gtid err = %v, want ErrRequestFailed", err)
	}
	if requests != before {
		t.Fatalf("upstream requests after invalid gtid = %d, want %d", requests, before)
	}
}
