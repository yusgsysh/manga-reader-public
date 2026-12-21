package exhentai

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/yusgsysh/manga-reader-public/exhentai/htmlscan"
)

var coverURLReg = regexp.MustCompile(`url\(([^)]+)\)`)
var numReg = regexp.MustCompile(`Showing 1 - (\d+) of ([\d,]+) images?`)
var torrentCountReg = regexp.MustCompile(`Torrent Download \((\d+)\)`)

// pageThumbStyleReg parses the inline style ExHentai uses to place a page
// thumbnail inside its sprite, e.g.
// "width:200px;height:282px;background:transparent url(https://...webp) -0px 0 no-repeat".
var pageThumbStyleReg = regexp.MustCompile(`width:(\d+)px;height:(\d+)px;background:[^;]*url\(([^)]+)\)\s*(-?\d+)px\s*(-?\d+)`)

// ParseGalleryDocument extracts the .gpc image total, the page links under
// #gdt and their sprite thumbnail geometry in one streaming pass.
func ParseGalleryDocument(data []byte) (total int, pageURLs []string, thumbnails []GalleryPageThumb) {
	s := htmlscan.New(data)
	var gpc strings.Builder
	anchorActive := false
	anchorDepth := 0
	anchorStyle := ""
	anchorHasThumb := false

	finishAnchor := func() {
		if !anchorActive {
			return
		}
		var thumb GalleryPageThumb
		if anchorHasThumb {
			if m := pageThumbStyleReg.FindStringSubmatch(anchorStyle); len(m) == 6 {
				w, _ := strconv.Atoi(m[1])
				h, _ := strconv.Atoi(m[2])
				posX, _ := strconv.Atoi(m[4])
				posY, _ := strconv.Atoi(m[5])
				thumb = GalleryPageThumb{
					SpriteURL: m[3],
					X:         -posX,
					Y:         -posY,
					Width:     w,
					Height:    h,
				}
			}
		}
		thumbnails = append(thumbnails, thumb)
		anchorActive = false
	}

	for s.Next() {
		tok := s.Token()
		switch tok.Type {
		case html.StartTagToken, html.SelfClosingTagToken:
			if tok.Tag == "a" && s.ParentIDIs("gdt") {
				finishAnchor()
				href, _ := tok.Attr("href")
				if href == "" {
					continue
				}
				pageURLs = append(pageURLs, href)
				anchorActive = true
				anchorDepth = s.Depth()
				anchorStyle = ""
				anchorHasThumb = false
				continue
			}
			if anchorActive && tok.Tag == "div" && !anchorHasThumb {
				if style, ok := tok.Attr("style"); ok {
					anchorStyle = style
					anchorHasThumb = true
				}
			}
			if htmlscan.HasClass(tok.Class(), "gpc") {
				gpc.Reset()
			}
		case html.EndTagToken:
			if anchorActive && tok.Tag == "a" && s.Depth()+1 == anchorDepth {
				finishAnchor()
			}
		case html.TextToken:
			if s.InClass("gpc") {
				gpc.WriteString(tok.Text)
			}
		}
	}
	finishAnchor()

	if m := numReg.FindStringSubmatch(gpc.String()); len(m) >= 3 {
		raw := strings.ReplaceAll(m[2], ",", "")
		total, _ = strconv.Atoi(raw)
	}
	return total, pageURLs, thumbnails
}

// ExtractGalleryPages collects gallery page links and their sprite thumbnail
// geometry from a gallery document.
func ExtractGalleryPages(data []byte) (pageURLs []string, thumbnails []GalleryPageThumb) {
	_, pageURLs, thumbnails = ParseGalleryDocument(data)
	return pageURLs, thumbnails
}

// GalleryTotalImages parses the total image count from the ".gpc" counter.
func GalleryTotalImages(data []byte) int {
	total, _, _ := ParseGalleryDocument(data)
	return total
}

// PageURLGalleryID extracts the gallery id from an ExHentai page URL of the form
// https://exhentai.org/s/<hash>/<gallery-id>-<page>. It maps a failed cached page
// URL back to its gallery so the cache can be refreshed.
func PageURLGalleryID(rawURL string) (int64, bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return 0, false
	}
	seg := u.Path
	if i := strings.LastIndex(seg, "/"); i >= 0 {
		seg = seg[i+1:]
	}
	dash := strings.LastIndex(seg, "-")
	if dash <= 0 {
		return 0, false
	}
	id, err := strconv.ParseInt(seg[:dash], 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}
