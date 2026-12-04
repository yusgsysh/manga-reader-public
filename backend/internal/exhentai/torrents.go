package exhentai

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"manga-reader/internal/exhentai/htmlscan"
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
type TorrentInfoResult struct {
	Info               model.GalleryTorrentInfo
	PersonalizedURL    string
	RedistributableURL string
}

func parseLooseInt(raw string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(raw))
	return n
}

// ScrapeGalleryTorrents fetches the gallery's torrents page and parses each
// torrent block. It returns an empty slice when the gallery has no torrents.
func ScrapeGalleryTorrents(ctx context.Context, client *http.Client, base, id, token string) ([]model.GalleryTorrent, error) {
	data, err := httpGetPage(ctx, client, TorrentsURLAt(base, id, token))
	if err != nil {
		return nil, err
	}

	return parseGalleryTorrents(data), nil
}

// parseGalleryTorrents extracts each torrent block from the gallery-torrents
// page in one streaming pass.
func parseGalleryTorrents(data []byte) []model.GalleryTorrent {
	torrents := make([]model.GalleryTorrent, 0)
	s := htmlscan.New(data)

	var (
		block      *model.GalleryTorrent
		blockDepth int
		tdDepth    int
		tdText     strings.Builder
		spanDepth  int
		spanSeen   bool
		spanText   strings.Builder
		linkDepth  int
		linkText   strings.Builder
		linkFound  bool
	)

	finishBlock := func() {
		if block != nil && block.GTID != "" {
			torrents = append(torrents, *block)
		}
		block = nil
		blockDepth = 0
	}

	for s.Next() {
		tok := s.Token()
		switch tok.Type {
		case html.StartTagToken, html.SelfClosingTagToken:
			if tok.Tag == "div" && s.InID("torrentinfo") && s.ParentIs("form") {
				finishBlock()
				block = &model.GalleryTorrent{}
				blockDepth = s.Depth()
				continue
			}
			if block == nil {
				continue
			}
			switch tok.Tag {
			case "input":
				if block.GTID == "" && tok.AttrOr("name", "") == "gtid" {
					block.GTID = strings.TrimSpace(tok.AttrOr("value", ""))
				}
			case "td":
				tdDepth = s.Depth()
				tdText.Reset()
				spanDepth = 0
				spanSeen = false
				spanText.Reset()
			case "span":
				if tdDepth != 0 && !spanSeen {
					spanSeen = true
					spanDepth = s.Depth()
					spanText.Reset()
				}
			case "a":
				if !linkFound {
					if href, ok := tok.Attr("href"); ok && strings.Contains(href, "/torrent/") {
						linkFound = true
						linkDepth = s.Depth()
						linkText.Reset()
						block.DownloadURL = strings.TrimSpace(href)
					}
				}
			}

		case html.TextToken:
			if block == nil {
				continue
			}
			if tdDepth != 0 {
				tdText.WriteString(tok.Text)
				if spanDepth != 0 {
					spanText.WriteString(tok.Text)
				}
			}
			if linkDepth != 0 {
				linkText.WriteString(tok.Text)
			}

		case html.EndTagToken:
			if block == nil {
				continue
			}
			if tok.Tag == "span" && spanDepth != 0 && s.Depth()+1 == spanDepth {
				spanDepth = 0
			}
			if tok.Tag == "td" && tdDepth != 0 && s.Depth()+1 == tdDepth {
				label := strings.TrimSpace(spanText.String())
				value := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(tdText.String()), label))
				switch label {
				case "Posted:":
					block.Posted = value
				case "Size:":
					block.Size = value
				case "Seeds:":
					block.Seeds = parseLooseInt(value)
				case "Peers:":
					block.Peers = parseLooseInt(value)
				case "Downloads:":
					block.Downloads = parseLooseInt(value)
				case "Uploader:":
					block.Uploader = value
				}
				tdDepth = 0
			}
			if tok.Tag == "a" && linkDepth != 0 && s.Depth()+1 == linkDepth {
				block.Name = strings.TrimSpace(linkText.String())
				linkDepth = 0
			}
			if tok.Tag == "div" && blockDepth != 0 && s.Depth()+1 == blockDepth {
				finishBlock()
			}
		}
	}
	finishBlock()
	return torrents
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

	return parseGalleryTorrentInfo(data), nil
}

// parseGalleryTorrentInfo extracts the Information view from its response
// document in one streaming pass.
func parseGalleryTorrentInfo(data []byte) TorrentInfoResult {
	var result TorrentInfoResult
	s := htmlscan.New(data)

	var (
		comments     strings.Builder
		trDepth      int
		tdDepth      int
		tdText       strings.Builder
		cells        []string
		anchorDepth  int
		anchorHref   string
		anchorText   strings.Builder
		anchorActive bool
	)

	finishAnchor := func() {
		if !anchorActive {
			anchorActive = false
			return
		}
		if strings.Contains(anchorHref, "/torrent/") {
			switch strings.TrimSpace(anchorText.String()) {
			case "Personalized Torrent":
				result.PersonalizedURL = anchorHref
				result.Info.Personalized = true
			case "Redistributable Torrent":
				result.RedistributableURL = anchorHref
			}
		}
		anchorActive = false
		anchorText.Reset()
	}

	for s.Next() {
		tok := s.Token()
		switch tok.Type {
		case html.StartTagToken, html.SelfClosingTagToken:
			switch tok.Tag {
			case "tr":
				if s.InID("ett") {
					trDepth = s.Depth()
					cells = cells[:0]
				}
			case "td":
				if trDepth != 0 {
					tdDepth = s.Depth()
					tdText.Reset()
				}
			case "a":
				finishAnchor()
				anchorActive = true
				anchorDepth = s.Depth()
				anchorHref, _ = tok.Attr("href")
				anchorText.Reset()
			}

		case html.TextToken:
			if s.InID("etd") {
				comments.WriteString(tok.Text)
			}
			if tdDepth != 0 {
				tdText.WriteString(tok.Text)
			}
			if anchorActive {
				anchorText.WriteString(tok.Text)
			}

		case html.EndTagToken:
			if tok.Tag == "td" && tdDepth != 0 && s.Depth()+1 == tdDepth {
				cells = append(cells, tdText.String())
				tdDepth = 0
			}
			if tok.Tag == "a" && anchorActive && s.Depth()+1 == anchorDepth {
				finishAnchor()
			}
			if tok.Tag == "tr" && trDepth != 0 && s.Depth()+1 == trDepth {
				for i := 0; i+1 < len(cells); i += 2 {
					label := strings.TrimSpace(cells[i])
					value := strings.TrimSpace(cells[i+1])
					switch label {
					case "Posted":
						result.Info.Posted = value
					case "Seeds":
						result.Info.Seeds = parseLooseInt(value)
					case "Uploader":
						result.Info.Uploader = value
					case "DLers":
						result.Info.Dlers = parseLooseInt(value)
					case "Size":
						result.Info.Size = value
					case "Completes":
						result.Info.Completes = parseLooseInt(value)
					}
				}
				trDepth = 0
			}
		}
	}
	finishAnchor()
	result.Info.Comments = strings.TrimSpace(comments.String())
	return result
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

	req, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/139.0.0.0 Safari/537.36")
	req.Header.Set("Referer", ExhentaiURL+"/")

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
