package exhentai

import (
	"net/url"
	"regexp"

	"golang.org/x/net/html"

	"github.com/yusgsysh/manga-reader-public/exhentai/htmlscan"
)

var nlReg = regexp.MustCompile(`nl\('(.+?)'\)`)

// ParsePageImage extracts the full-size image src and the nl fallback onclick
// from a page document. It reports false when the document has no #img src.
func ParsePageImage(data []byte) (imgURL, onclick string, ok bool) {
	s := htmlscan.New(data)
	imgSeen, loadfailSeen := false, false
	for s.Next() {
		tok := s.Token()
		if tok.Type != html.StartTagToken && tok.Type != html.SelfClosingTagToken {
			continue
		}
		switch tok.ID() {
		case "img":
			if !imgSeen {
				imgSeen = true
				imgURL, _ = tok.Attr("src")
			}
		case "loadfail":
			if !loadfailSeen {
				loadfailSeen = true
				onclick, _ = tok.Attr("onclick")
			}
		}
	}
	if imgURL == "" {
		return "", "", false
	}
	return imgURL, onclick, true
}

// BuildNlFallbackURL builds the retry URL for a page whose full-size image
// failed to load by copying the nl() token from the fail anchor's onclick.
func BuildNlFallbackURL(pageURL, onclick string) string {
	if onclick == "" {
		return ""
	}
	matches := nlReg.FindStringSubmatch(onclick)
	if len(matches) == 0 {
		return ""
	}
	u, err := url.Parse(pageURL)
	if err != nil {
		return ""
	}
	nl := matches[1]
	if u.RawQuery != "" {
		u.RawQuery += "&nl=" + nl
	} else {
		u.RawQuery = "nl=" + nl
	}
	return u.String()
}
