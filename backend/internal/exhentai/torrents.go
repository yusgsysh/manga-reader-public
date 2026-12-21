package exhentai

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	parser "github.com/yusgsysh/e-hentai-parser"

	"manga-reader/internal/metrics"
	"manga-reader/internal/model"
)

// maxTorrentBytes caps a torrent download; real .torrent files are tiny (the
// source limits uploads to 10 MB).
const maxTorrentBytes = 10 << 20

// TorrentsURLAt is the gallery-torrents page for a gallery on the given site.
func TorrentsURLAt(base, id, token string) string {
	return base + "/gallerytorrents.php?gid=" + url.QueryEscape(id) + "&t=" + url.QueryEscape(token)
}

// TorrentInfoResult is the expanded "Information" view plus the raw personal
// and redistributable download links (not exposed to API clients; the handler
// proxies them).
type TorrentInfoResult = parser.TorrentInfo

// ScrapeGalleryTorrents fetches the gallery's torrents page and parses each
// torrent block. It returns an empty slice when the gallery has no torrents.
func ScrapeGalleryTorrents(ctx context.Context, client *http.Client, base, id, token string) ([]model.GalleryTorrent, error) {
	galleryURL := GalleryURLAt(base, id, token)
	value, err := fetchOnce(ctx, client, fetchCacheKey(client, "TORRENTS", galleryURL), func(fetchCtx context.Context) (any, error) {
		torrents, err := sdkDo(fetchCtx, client, galleryURL, "gallery torrents", func(c *parser.Client) ([]model.GalleryTorrent, error) {
			return c.GetTorrents(fetchCtx, galleryURL)
		})
		if err != nil {
			return nil, err
		}
		if torrents == nil {
			torrents = []model.GalleryTorrent{}
		}
		return torrents, nil
	})
	if err != nil {
		return nil, err
	}
	return value.([]model.GalleryTorrent), nil
}

// ScrapeGalleryTorrentInfo POSTs the "Information" action for one torrent and
// parses the stats/comments plus the personal and redistributable links.
func ScrapeGalleryTorrentInfo(ctx context.Context, client *http.Client, base, id, token, gtid string) (TorrentInfoResult, error) {
	form := url.Values{}
	form.Set("gtid", gtid)
	form.Set("torrent_info", "Information")

	data, err := httpPostFormPage(ctx, client, TorrentsURLAt(base, id, token), form)
	if err != nil {
		return TorrentInfoResult{}, err
	}

	result, err := parser.ParseGalleryTorrentInfoWithError(data)
	if err != nil {
		return TorrentInfoResult{}, wrapParsingFailed(err)
	}
	return result, nil
}

// FetchTorrent downloads a .torrent file from the upstream, live (no cache).
func FetchTorrent(ctx context.Context, client *http.Client, rawURL string) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "https" || !isTorrentHost(u.Hostname()) {
		return nil, fmt.Errorf("refusing to fetch torrent from %q", u.Host)
	}

	ctx, cancel := context.WithTimeout(ctx, upstreamDocTimeout)
	defer cancel()

	req, err := upstreamRequest(ctx, "GET", rawURL, nil)
	if err != nil {
		return nil, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		metrics.ObserveClassification(metrics.Endpoint(rawURL), metrics.OutcomeHTTPError, resp.StatusCode)
		return nil, fmt.Errorf("torrent fetch failed with status %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxTorrentBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxTorrentBytes {
		return nil, fmt.Errorf("torrent exceeds %d bytes", maxTorrentBytes)
	}
	return data, nil
}

func isTorrentHost(host string) bool {
	host = strings.ToLower(host)
	return host == "exhentai.org" || host == "e-hentai.org"
}

// TorrentFilename derives a safe .torrent filename from the torrent name.
func TorrentFilename(name, gtid string) string {
	name = strings.TrimSpace(name)
	name = strings.TrimSuffix(name, ".torrent")
	name = strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', '"', '\r', '\n', '\t':
			return '_'
		}
		return r
	}, name)
	if name == "" {
		name = "torrent-" + gtid
	}
	return name + ".torrent"
}
