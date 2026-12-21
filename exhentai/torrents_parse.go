package exhentai

import (
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/yusgsysh/manga-reader-public/exhentai/htmlscan"
)

func parseLooseInt(raw string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(raw))
	return n
}

// ParseGalleryTorrents extracts each torrent block from the gallery-torrents
// page in one streaming pass.
func ParseGalleryTorrents(data []byte) []GalleryTorrent {
	torrents := make([]GalleryTorrent, 0)
	s := htmlscan.New(data)

	var (
		block      *GalleryTorrent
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
				block = &GalleryTorrent{}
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

// ParseGalleryTorrentInfo extracts the Information view from its response
// document in one streaming pass.
func ParseGalleryTorrentInfo(data []byte) TorrentInfo {
	result := TorrentInfo{}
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
