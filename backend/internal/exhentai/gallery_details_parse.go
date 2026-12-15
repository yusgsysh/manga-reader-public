package exhentai

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"manga-reader/internal/metrics"
	"manga-reader/internal/model"
)

// galleryDetailClass is the outcome of the lightweight content classification
// that runs while the detail page is tokenized.
type galleryDetailClass int

const (
	detailOK galleryDetailClass = iota
	detailSadPanda
	detailIPBanned
)

var ipBannedMarker = []byte("This IP address has been temporarily banned")

// voidElements are never pushed on the open-element stack; they have no end tag.
var voidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

// scrapeGalleryDetails fetches the gallery page and extracts its fields with a
// single streaming pass. Unlike the previous goquery implementation it never
// builds a DOM: the tokenizer emits tags and text in document order and a small
// state machine copies the fields into buffers.
func scrapeGalleryDetails(ctx context.Context, client *http.Client, galleryURL string) (model.GalleryDetail, error) {
	data, status, err := fetchGalleryDetailBytes(ctx, client, galleryURL)
	if err != nil {
		return model.GalleryDetail{}, err
	}
	if status != http.StatusOK {
		metrics.ObserveClassification(metrics.Endpoint(galleryURL), metrics.OutcomeHTTPError, status)
		return model.GalleryDetail{}, &httpStatusError{code: status}
	}
	detail, class := parseGalleryDetail(galleryURL, data)

	if class == detailSadPanda {
		metrics.ObserveClassification(metrics.Endpoint(galleryURL), metrics.OutcomeSadPanda, status)
		// A stale igneous cookie is the usual cause; retry once without it,
		// matching the document fetch path.
		if gate := healGateFor(client); gate.allow() && dropIgneous(client, galleryURL) {
			slog.Warn("exhentai rejected the igneous cookie; retrying without it",
				"url", galleryURL,
				"hint", "the user should re-save the cookie in settings to stop the extra round trip")
			if data, status, err = fetchGalleryDetailBytes(ctx, client, galleryURL); err != nil {
				return model.GalleryDetail{}, err
			}
			if status != http.StatusOK {
				metrics.ObserveClassification(metrics.Endpoint(galleryURL), metrics.OutcomeHTTPError, status)
				return model.GalleryDetail{}, &httpStatusError{code: status}
			}
			detail, class = parseGalleryDetail(galleryURL, data)
			gate.record(class != detailSadPanda)
		}
	}
	switch class {
	case detailSadPanda:
		return model.GalleryDetail{}, ErrSadPanda
	case detailIPBanned:
		metrics.ObserveClassification(metrics.Endpoint(galleryURL), metrics.OutcomeIPBanned, status)
		return model.GalleryDetail{}, ErrIPBanned
	}
	return detail, nil
}

func fetchGalleryDetailBytes(ctx context.Context, client *http.Client, target string) ([]byte, int, error) {
	resp, err := httpGet(ctx, client, target)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDocBytes))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if len(data) >= maxDocBytes {
		return nil, resp.StatusCode, fmt.Errorf("upstream document exceeds %d bytes", maxDocBytes)
	}
	return data, resp.StatusCode, nil
}

// parseGalleryDetail tokenizes data once and extracts every field the details
// endpoint exposes. Text capture is scoped by the open-element stack; nested
// tags (the translated span, tag anchors) are handled by depth counters.
func parseGalleryDetail(galleryURL string, data []byte) (model.GalleryDetail, galleryDetailClass) {
	z := html.NewTokenizer(bytes.NewReader(data))
	type openElement struct{ tag, id string }
	var stack []openElement
	push := func(tag, id string) {
		if !voidElements[tag] {
			stack = append(stack, openElement{tag: tag, id: id})
		}
	}
	pop := func(tag string) {
		for i := len(stack) - 1; i >= 0; i-- {
			if stack[i].tag == tag {
				stack = stack[:i]
				return
			}
		}
	}

	var (
		title, titleJpn, category, uploader strings.Builder
		cover                               string

		gddCells     [7]string
		gddNoSpan    [7]string
		gddSpan      [7]string
		cellCount    int
		cellDepth    int
		cellFull     strings.Builder
		cellPlain    strings.Builder
		spanDepth    int
		gdcDivDiv    int
		gdnAnchor    int
		inTagList    bool
		tagListDep   int
		tagListTag   string
		tdIndex      int
		ns           strings.Builder
		anchorBuf    strings.Builder
		anchorDep    int
		torrentDep   int
		torrentBuf   strings.Builder
		ratingBuf    strings.Builder
		ratingCnt    strings.Builder
		spanBuf      strings.Builder
		tags         []model.TagItem
		torrentCount int
		headText     bool
		bodyText     bool
		ipBanned     bool
	)

	inTag := func(tag string) bool {
		for i := len(stack) - 1; i >= 0; i-- {
			if stack[i].tag == tag {
				return true
			}
		}
		return false
	}
	childOf := func(id string) bool {
		return len(stack) > 0 && stack[len(stack)-1].id == id
	}
	inID := func(id string) bool {
		for i := len(stack) - 1; i >= 0; i-- {
			if stack[i].id == id {
				return true
			}
		}
		return false
	}

	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			if z.Err() == io.EOF {
				break
			}
			return model.GalleryDetail{}, detailOK
		}
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			nameBytes, hasAttr := z.TagName()
			tag := string(nameBytes)
			var id, class, style, onclick string
			for hasAttr {
				var k, v []byte
				k, v, hasAttr = z.TagAttr()
				switch string(k) {
				case "id":
					id = string(v)
				case "class":
					class = string(v)
				case "style":
					style = string(v)
				case "onclick":
					onclick = string(v)
				}
			}

			depth := len(stack) + 1
			switch {
			case tag == "div" && childOf("gd1"):
				if m := coverUrlReg.FindStringSubmatch(style); len(m) > 1 {
					cover = m[1]
				}
			case tag == "div" && childOf("gdc"):
				gdcDivDiv = depth
			case tag == "a" && childOf("gdn") && gdnAnchor == 0:
				gdnAnchor = depth
			// Upstream omits <tbody>; a DOM parser inserts it, but the
			// tokenizer sees the raw source, so match the table instead.
			case tag == "td" && classHas(class, "gdt2") && inID("gdd") && inTag("table"):
				if cellDepth == 0 {
					cellDepth = depth
					cellFull.Reset()
					cellPlain.Reset()
					spanBuf.Reset()
					spanDepth = 0
				}
			case tag == "span" && cellDepth != 0 && spanDepth == 0:
				spanDepth = depth
			case tag == "a" && onclick != "" && strings.Contains(onclick, "gallerytorrents.php") && torrentDep == 0:
				torrentDep = depth
				torrentBuf.Reset()
			case id == "taglist":
				inTagList = true
				tagListDep = depth
				tagListTag = tag
			case tag == "tr" && inTagList && inTag("table"):
				tdIndex = 0
				ns.Reset()
				anchorDep = 0
			case tag == "td" && inTagList && inTag("table"):
				tdIndex++
			case tag == "a" && inTagList && tdIndex >= 2 && anchorDep == 0:
				anchorDep = depth
				anchorBuf.Reset()
			}

			switch id {
			case "gn":
				title.Reset()
			case "gj":
				titleJpn.Reset()
			case "gdc":
				category.Reset()
			case "gdn":
				uploader.Reset()
			case "rating_count":
				ratingCnt.Reset()
			case "rating_label":
				ratingBuf.Reset()
			}
			push(tag, id)

		case html.TextToken:
			text := z.Text()
			trimmed := bytes.TrimSpace(text)
			if len(trimmed) > 0 {
				if inTag("head") {
					headText = true
				}
				if inTag("body") {
					bodyText = true
				}
			}
			if inTag("body") && bytes.Contains(text, ipBannedMarker) {
				ipBanned = true
			}
			if inID("gn") {
				title.Write(text)
			}
			if inID("gj") {
				titleJpn.Write(text)
			}
			if gdcDivDiv != 0 {
				category.Write(text)
			}
			if gdnAnchor != 0 {
				uploader.Write(text)
			}
			if inID("rating_count") {
				ratingCnt.Write(text)
			}
			if inID("rating_label") {
				ratingBuf.Write(text)
			}
			if cellDepth != 0 {
				cellFull.Write(text)
				if spanDepth == 0 {
					cellPlain.Write(text)
				} else {
					spanBuf.Write(text)
				}
			}
			if torrentDep != 0 {
				torrentBuf.Write(text)
			}
			if inTagList {
				if tdIndex == 1 {
					ns.Write(text)
				} else if tdIndex >= 2 && anchorDep != 0 {
					anchorBuf.Write(text)
				}
			}

		case html.EndTagToken:
			nameBytes, _ := z.TagName()
			tag := string(nameBytes)

			if cellDepth != 0 && tag == "td" && len(stack) == cellDepth {
				if cellCount < len(gddCells) {
					gddCells[cellCount] = cellFull.String()
					gddNoSpan[cellCount] = cellPlain.String()
					gddSpan[cellCount] = spanBuf.String()
					cellCount++
				}
				cellDepth = 0
				spanDepth = 0
			}
			if spanDepth != 0 && tag == "span" && len(stack) == spanDepth {
				spanDepth = 0
			}
			if torrentDep != 0 && tag == "a" && len(stack) == torrentDep {
				if m := torrentCountReg.FindStringSubmatch(torrentBuf.String()); len(m) == 2 {
					torrentCount, _ = strconv.Atoi(m[1])
				}
				torrentDep = 0
			}
			if anchorDep != 0 && tag == "a" && len(stack) == anchorDep {
				if tagName := anchorBuf.String(); tagName != "" {
					tags = append(tags, model.TagItem{
						Namespace: strings.TrimSuffix(ns.String(), ":"),
						Name:      tagName,
					})
				}
				anchorDep = 0
			}
			if gdcDivDiv != 0 && tag == "div" && len(stack) == gdcDivDiv {
				gdcDivDiv = 0
			}
			if gdnAnchor != 0 && tag == "a" && len(stack) == gdnAnchor {
				gdnAnchor = 0
			}
			if tag == "tr" && inTagList {
				tdIndex = 0
				ns.Reset()
			}
			if inTagList && tag == tagListTag && len(stack) == tagListDep {
				inTagList = false
				tagListDep = 0
				tagListTag = ""
			}
			pop(tag)
		}
	}

	posted := gddCells[0]
	parent, _ := strconv.Atoi(gddCells[1])
	visible := gddCells[2]
	language := strings.TrimSpace(gddNoSpan[3])
	translated := gddSpan[3]
	fileSize := gddCells[4]
	length := parseSuffixCount(gddCells[5], "page")
	favorited := parseSuffixCount(gddCells[6], "time")
	ratingCount, _ := strconv.Atoi(strings.TrimSpace(ratingCnt.String()))
	ratingStr := strings.TrimSpace(strings.TrimPrefix(ratingBuf.String(), "Average: "))
	rating, _ := strconv.ParseFloat(ratingStr, 64)

	domain := ""
	if strings.Contains(galleryURL, "exhentai.org") {
		domain = "exhentai.org"
	} else if strings.Contains(galleryURL, "e-hentai.org") {
		domain = "e-hentai.org"
	}
	gIDStr, gTokenStr := "", ""
	if d, gid, tok := ParseGalleryURL(galleryURL); d != "" {
		domain = d
		gIDStr = gid
		gTokenStr = tok
	}
	gID, _ := strconv.Atoi(gIDStr)

	class := detailOK
	switch {
	case !headText && !bodyText:
		class = detailSadPanda
	case ipBanned:
		class = detailIPBanned
	}

	return model.GalleryDetail{
		Domain:       domain,
		GalleryID:    gID,
		Token:        gTokenStr,
		Cover:        cover,
		Title:        title.String(),
		TitleJpn:     titleJpn.String(),
		Cat:          category.String(),
		Uploader:     uploader.String(),
		Posted:       posted,
		Parent:       parent,
		Visible:      visible,
		Language:     language,
		Translated:   translated,
		FileSize:     fileSize,
		Length:       length,
		Favorited:    favorited,
		RatingCount:  ratingCount,
		Rating:       rating,
		TorrentCount: torrentCount,
		Tags:         tags,
	}, class
}

// parseSuffixCount reads a metadata value such as "24 pages" or "1 page".
// Upstream omits the plural suffix for a count of one.
func parseSuffixCount(raw, unit string) int {
	value := strings.TrimSpace(raw)
	value = strings.TrimSuffix(value, " "+unit+"s")
	value = strings.TrimSuffix(value, " "+unit)
	n, _ := strconv.Atoi(strings.TrimSpace(value))
	return n
}

func classHas(class, want string) bool {
	for _, f := range strings.Fields(class) {
		if f == want {
			return true
		}
	}
	return false
}
