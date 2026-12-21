package exhentai

import (
	"bytes"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/yusgsysh/manga-reader-public/exhentai/htmlscan"
)

// listVariant identifies the three upstream listing table layouts, plus the
// unclassed search-results table fallback.
type listVariant int

const (
	variantNone listVariant = iota
	variantCompact
	variantThumbnail
	variantExtended
	variantPlain
)

var listVariantOrder = [...]listVariant{variantCompact, variantThumbnail, variantExtended, variantPlain}

type listPageScan struct {
	results [variantPlain + 1][]SearchResult
	rows    [variantPlain + 1]int
	nav     ListingNav
	nextURL string

	searchTotal   int
	searchTotalOK bool
	noHits        string
}

// selected returns the result list of the first table layout that had rows,
// matching the old selector order (#gltc, #gltm, #glte, then the search
// fallback table). A table with rows but no valid entries still wins and
// yields an empty, non-nil slice.
func (p listPageScan) selected() ([]SearchResult, bool) {
	for _, v := range listVariantOrder {
		if p.rows[v] == 0 {
			continue
		}
		out := make([]SearchResult, 0, p.rows[v])
		return append(out, p.results[v]...), true
	}
	return nil, false
}

// divCapture collects the text of one open div. Records are ordered by the
// element's start position so date/page extraction sees the same document
// order as goquery's Find("div").Each.
type divCapture struct {
	depth int
	order int
	b     strings.Builder
}

type divText struct {
	order int
	text  string
}

type tagRecord struct {
	order int
	title string
	text  string
}

type listRow struct {
	variant    listVariant
	tableDepth int
	depth      int

	hasCover bool
	hasInfo  bool
	hasName  bool

	gURL          string
	cat           strings.Builder
	title         strings.Builder
	cover         string
	upTime        string
	pagesStr      string
	stars         string
	uploader      strings.Builder
	uploaderSet   bool
	uploaderDepth int

	tags []string

	cell          string
	cellDepth     int
	directDivs    int
	firstDivDepth int
	divOrder      int

	divCaps   []divCapture
	divTexts  []divText
	tagCaps   []divCapture
	tagTitles []string
	tagOrder  []int
}

type tableFrame struct {
	depth   int
	variant listVariant
}

type anchorState struct {
	active bool
	depth  int
	href   string
	id     string
	rel    string
	text   strings.Builder
}

// scanListPage is the single tokenizer pass shared by listing and search. It
// extracts result rows for every candidate table layout, the Jump/Seek nav
// script metadata, the next-page link, and the search-only banner/no-hits
// fields.
func scanListPage(data []byte, search bool) listPageScan {
	var p listPageScan
	s := htmlscan.New(data)

	var (
		tables      []tableFrame
		row         *listRow
		script      bytes.Buffer
		idoDepth    int
		idoChild    int
		secondDiv   int
		noHitsDepth int
		searchDepth int
		searchText  strings.Builder
		noHitsText  strings.Builder
		anchor      anchorState

		unext, dnext, relNext, labelNext string
	)

	finishAnchor := func() {
		if !anchor.active {
			return
		}
		if anchor.href != "" {
			switch {
			case anchor.id == "unext" && unext == "":
				unext = anchor.href
			case anchor.id == "dnext" && dnext == "":
				dnext = anchor.href
			case anchor.rel == "next" && relNext == "":
				relNext = anchor.href
			}
			if labelNext == "" && anchor.text.String() == "Next >" {
				labelNext = anchor.href
			}
		}
		anchor.active = false
		anchor.text.Reset()
	}

	closeDivCaps := func(depth int) {
		if row == nil {
			return
		}
		for len(row.divCaps) > 0 && row.divCaps[len(row.divCaps)-1].depth > depth {
			c := row.divCaps[len(row.divCaps)-1]
			row.divCaps = row.divCaps[:len(row.divCaps)-1]
			row.divTexts = append(row.divTexts, divText{order: c.order, text: c.b.String()})
		}
		for len(row.tagCaps) > 0 && row.tagCaps[len(row.tagCaps)-1].depth > depth {
			c := row.tagCaps[len(row.tagCaps)-1]
			row.tagCaps = row.tagCaps[:len(row.tagCaps)-1]
			title := ""
			if n := len(row.tagTitles); n > 0 {
				title = row.tagTitles[n-1]
				row.tagTitles = row.tagTitles[:n-1]
			}
			row.tagOrder = append(row.tagOrder, c.order)
			row.tags = append(row.tags, tagText(title, c.b.String()))
		}
	}

	finishRow := func() {
		if row == nil {
			return
		}
		closeDivCaps(-1)
		r := row
		row = nil
		if r.variant == variantExtended {
			if !r.hasCover || !r.hasInfo {
				return
			}
		} else if !r.hasName {
			return
		}

		sort.SliceStable(r.divTexts, func(i, j int) bool { return r.divTexts[i].order < r.divTexts[j].order })
		for _, dt := range r.divTexts {
			text := dt.text
			if r.upTime == "" && len(text) >= 10 && text[4] == '-' && text[7] == '-' {
				r.upTime = text
			}
			if len(text) > 6 && text[len(text)-6:] == " pages" {
				r.pagesStr = text
			}
		}

		tags := r.tags
		if len(r.tagOrder) == len(tags) {
			type orderedTag struct {
				order int
				tag   string
			}
			ordered := make([]orderedTag, 0, len(tags))
			for i := range tags {
				ordered = append(ordered, orderedTag{order: r.tagOrder[i], tag: tags[i]})
			}
			sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].order < ordered[j].order })
			tags = tags[:0]
			for _, ot := range ordered {
				if ot.tag != "" {
					tags = append(tags, ot.tag)
				}
			}
		} else {
			clean := tags[:0]
			for _, tag := range tags {
				if tag != "" {
					clean = append(clean, tag)
				}
			}
			tags = clean
		}

		pagesStr := strings.TrimSuffix(r.pagesStr, " pages")
		pagesNum, _ := strconv.Atoi(pagesStr)
		domain, gID, gToken := ParseGalleryURL(r.gURL)
		gIDNum, _ := strconv.Atoi(gID)

		p.results[r.variant] = append(p.results[r.variant], SearchResult{
			Domain:    domain,
			GalleryID: gIDNum,
			Token:     gToken,
			Cat:       r.cat.String(),
			Cover:     r.cover,
			Posted:    r.upTime,
			Rating:    ParseStars(r.stars),
			URL:       r.gURL,
			Title:     r.title.String(),
			Tags:      tags,
			Uploader:  r.uploader.String(),
			Pages:     pagesNum,
		})
	}

	for s.Next() {
		tok := s.Token()
		switch tok.Type {
		case html.StartTagToken, html.SelfClosingTagToken:
			// Track the second direct child div of div.ido for the search
			// banner and no-hits selectors.
			if tok.Tag == "div" && tok.ClassHas("ido") && s.ParentIs("body") {
				idoDepth = s.Depth()
				idoChild = 0
				secondDiv = 0
			} else if idoDepth > 0 && s.Depth()-1 == idoDepth {
				idoChild++
				if idoChild == 2 {
					secondDiv = s.Depth()
				}
			}

			if tok.Tag == "table" {
				v := variantNone
				switch {
				case tok.ClassHas("gltc"):
					v = variantCompact
				case tok.ClassHas("gltm"):
					v = variantThumbnail
				case tok.ClassHas("glte"):
					v = variantExtended
				case search && secondDiv > 0 && s.Depth()-1 == secondDiv:
					v = variantPlain
				}
				tables = append(tables, tableFrame{depth: s.Depth(), variant: v})
			}

			if tok.Tag == "div" && tok.ClassHas("searchtext") && secondDiv > 0 && s.Depth()-1 == secondDiv {
				searchDepth = s.Depth()
			}
			if tok.Tag == "p" && secondDiv > 0 && s.Depth()-1 == secondDiv {
				noHitsDepth = s.Depth()
			}

			if tok.Tag == "a" {
				finishAnchor()
				anchor.active = true
				anchor.depth = s.Depth()
				anchor.href, _ = tok.Attr("href")
				anchor.id = tok.ID()
				anchor.rel, _ = tok.Attr("rel")
				anchor.text.Reset()
			}

			if tok.Tag == "tr" && len(tables) > 0 {
				top := tables[len(tables)-1]
				if top.variant != variantNone {
					finishRow()
					p.rows[top.variant]++
					row = &listRow{variant: top.variant, tableDepth: top.depth, depth: s.Depth()}
				}
			}

			if row != nil {
				if tok.Tag == "td" && len(tables) > 0 && tables[len(tables)-1].depth == row.tableDepth {
					row.cell = ""
					row.cellDepth = s.Depth()
					row.directDivs = 0
					row.firstDivDepth = 0
					row.uploaderDepth = 0
					row.divCaps = row.divCaps[:0]
					row.tagCaps = row.tagCaps[:0]
					row.tagTitles = row.tagTitles[:0]
					switch row.variant {
					case variantCompact, variantPlain:
						switch {
						case tok.ClassHas("gl1c"):
							row.cell = "cat"
						case tok.ClassHas("gl2c"):
							row.cell = "media"
						case tok.ClassHas("gl3c"):
							row.cell = "name"
							row.hasName = true
						case tok.ClassHas("gl4c"):
							row.cell = "uploader"
						}
					case variantThumbnail:
						switch {
						case tok.ClassHas("gl1m"):
							row.cell = "cat"
						case tok.ClassHas("gl2m"):
							row.cell = "media"
						case tok.ClassHas("gl3m"):
							row.cell = "name"
							row.hasName = true
						case tok.ClassHas("gl5m"):
							row.cell = "uploader"
						}
					case variantExtended:
						switch {
						case tok.ClassHas("gl1e"):
							row.cell = "cover"
							row.hasCover = true
						case tok.ClassHas("gl2e"):
							row.cell = "info"
							row.hasInfo = true
						}
					}
					if row.cell != "" {
						continue
					}
				}

				switch tok.Tag {
				case "div":
					if row.cell == "media" || (row.cell == "info" && s.InClass("gl3e")) {
						row.divCaps = append(row.divCaps, divCapture{
							depth: s.Depth(),
							order: row.divOrder,
							b:     strings.Builder{},
						})
						row.divOrder++
					}
					if (row.cell == "name" && tok.ClassHas("gt")) ||
						(row.cell == "info" && s.InClass("gl4e") && s.InTag("tr") &&
							len(tables) > 0 && tables[len(tables)-1].variant == variantNone) {
						title, _ := tok.Attr("title")
						row.tagCaps = append(row.tagCaps, divCapture{
							depth: s.Depth(),
							order: row.divOrder,
							b:     strings.Builder{},
						})
						row.tagTitles = append(row.tagTitles, title)
						row.divOrder++
					}
					if row.cell == "uploader" && s.Depth()-1 == row.cellDepth {
						row.directDivs++
						if row.directDivs == 1 {
							row.firstDivDepth = s.Depth()
						}
					}
				case "img":
					if row.cover == "" {
						switch {
						case (row.cell == "media") && s.InClass("glthumb") && row.variant == variantThumbnail:
							row.cover = tok.AttrOr("data-src", "")
							if row.cover == "" {
								row.cover = tok.AttrOr("src", "")
							}
						case row.cell == "media" && s.InClass("glthumb"):
							row.cover = tok.AttrOr("src", "")
						case row.cell == "cover":
							row.cover = tok.AttrOr("src", "")
						}
					}
				}

				switch {
				case tok.Tag == "div" && tok.ClassHas("ir") && row.stars == "":
					if row.cell == "media" || (row.cell == "info" && s.InClass("gl3e")) {
						row.stars, _ = tok.Attr("style")
					}
				}

				if tok.Tag == "a" {
					href, _ := tok.Attr("href")
					switch row.variant {
					case variantCompact, variantPlain:
						if row.cell == "name" && row.gURL == "" {
							row.gURL = href
						}
						if row.cell == "uploader" && !row.uploaderSet && row.firstDivDepth > 0 && s.Depth()-1 == row.firstDivDepth {
							row.uploaderSet = true
							row.uploaderDepth = s.Depth()
						}
					case variantThumbnail:
						if row.cell == "name" && row.gURL == "" {
							row.gURL = href
						}
						if row.cell == "uploader" && !row.uploaderSet && row.firstDivDepth > 0 && s.Depth()-1 == row.firstDivDepth {
							row.uploaderSet = true
							row.uploaderDepth = s.Depth()
						}
					case variantExtended:
						if row.cell == "info" && s.InClass("gl2e") && row.gURL == "" && strings.Contains(href, "/g/") {
							row.gURL = href
						}
						if row.cell == "info" && s.InClass("gl3e") && s.ParentIs("div") &&
							!row.uploaderSet && strings.Contains(href, "/uploader/") {
							row.uploaderSet = true
							row.uploaderDepth = s.Depth()
						}
					}
				}
			}

		case html.TextToken:
			if s.InTag("script") {
				script.WriteString(tok.Text)
			}
			if searchDepth != 0 && s.Depth() >= searchDepth && s.InClass("searchtext") {
				searchText.WriteString(tok.Text)
			}
			if noHitsDepth != 0 && s.Depth() >= noHitsDepth {
				noHitsText.WriteString(tok.Text)
			}
			if anchor.active {
				anchor.text.WriteString(tok.Text)
			}
			if row == nil {
				continue
			}
			for i := range row.divCaps {
				row.divCaps[i].b.WriteString(tok.Text)
			}
			for i := range row.tagCaps {
				row.tagCaps[i].b.WriteString(tok.Text)
			}
			switch row.variant {
			case variantCompact, variantPlain:
				switch row.cell {
				case "cat":
					if s.InClass("cn") {
						row.cat.WriteString(tok.Text)
					}
				case "name":
					if s.InClass("glink") {
						row.title.WriteString(tok.Text)
					}
				case "uploader":
					if row.uploaderDepth != 0 && s.InTag("a") {
						row.uploader.WriteString(tok.Text)
					}
				}
			case variantThumbnail:
				switch row.cell {
				case "cat":
					if s.InClass("cs") {
						row.cat.WriteString(tok.Text)
					}
				case "name":
					if s.InClass("glink") {
						row.title.WriteString(tok.Text)
					}
				case "uploader":
					if row.uploaderDepth != 0 && s.InTag("a") {
						row.uploader.WriteString(tok.Text)
					}
				}
			case variantExtended:
				if row.cell == "info" {
					if s.InClass("gl3e") && s.InClass("cn") {
						row.cat.WriteString(tok.Text)
					}
					if s.InClass("gl4e") && s.InClass("glink") {
						row.title.WriteString(tok.Text)
					}
					if row.uploaderDepth != 0 && s.InTag("a") {
						row.uploader.WriteString(tok.Text)
					}
				}
			}

		case html.EndTagToken:
			if tok.Tag == "a" && anchor.active && s.Depth()+1 == anchor.depth {
				finishAnchor()
			}
			if tok.Tag == "p" && noHitsDepth != 0 && s.Depth()+1 == noHitsDepth {
				noHitsDepth = 0
			}
			if tok.Tag == "div" && searchDepth != 0 && s.Depth()+1 == searchDepth {
				searchDepth = 0
			}
			if row != nil {
				closeDivCaps(s.Depth())
				if tok.Tag == "a" && row.uploaderDepth != 0 && s.Depth()+1 == row.uploaderDepth {
					row.uploaderDepth = 0
				}
				if tok.Tag == "td" && row.cellDepth != 0 && s.Depth()+1 == row.cellDepth {
					row.cell = ""
					row.cellDepth = 0
					row.uploaderDepth = 0
				}
				if tok.Tag == "tr" && len(tables) > 0 && tables[len(tables)-1].depth == row.tableDepth && s.Depth()+1 == row.depth {
					finishRow()
				}
			}
			if tok.Tag == "div" && idoDepth > 0 && s.Depth()+1 == idoDepth {
				idoDepth = 0
				secondDiv = 0
			}
			if tok.Tag == "table" {
				for len(tables) > 0 && tables[len(tables)-1].depth > s.Depth() {
					tables = tables[:len(tables)-1]
				}
				if row != nil && row.tableDepth > s.Depth() {
					finishRow()
				}
			}
		}
	}
	finishAnchor()
	finishRow()

	p.nextURL = unext
	if p.nextURL == "" {
		p.nextURL = dnext
	}
	if p.nextURL == "" {
		p.nextURL = relNext
	}
	if p.nextURL == "" {
		p.nextURL = labelNext
	}

	p.nav = ParseListingNavBytes(script.Bytes())
	p.searchTotal, p.searchTotalOK = ParseSearchTotalText(searchText.String())
	p.noHits = noHitsText.String()
	return p
}

func tagText(title, text string) string {
	if title != "" {
		return title
	}
	return text
}

// ParseListPage tokenizes one listing or search page and returns the selected
// result table (first layout with rows, in selector order), navigation
// metadata, next-page cursor, search banner fields and no-hits message from a
// single pass.
func ParseListPage(data []byte, search bool) ListPage {
	p := scanListPage(data, search)
	page := ListPage{
		Nav:           p.nav,
		NextURL:       p.nextURL,
		SearchTotal:   p.searchTotal,
		SearchTotalOK: p.searchTotalOK,
		NoHits:        p.noHits,
	}
	page.Results, page.ResultsFound = p.selected()
	return page
}

func ParseGalleryList(data []byte) ([]SearchResult, error) {
	p := scanListPage(data, false)
	results, ok := p.selected()
	if !ok {
		return nil, fmt.Errorf("empty gallery list")
	}
	return results, nil
}

func ParseSearchResults(data []byte) ([]SearchResult, error) {
	p := scanListPage(data, true)
	results, ok := p.selected()
	if !ok {
		return nil, fmt.Errorf("empty results table")
	}
	return results, nil
}

func ParseSearchTotal(data []byte) (int, bool) {
	p := scanListPage(data, true)
	return p.searchTotal, p.searchTotalOK
}

func ParseSearchTotalText(text string) (int, bool) {
	matches := foundReg.FindStringSubmatch(text)
	if len(matches) == 0 {
		if foundThousandsReg.MatchString(text) {
			return 9999, true
		}
		return 0, false
	}
	totalStr := strings.ReplaceAll(matches[1], ",", "")
	total, err := strconv.Atoi(totalStr)
	if err != nil {
		return 0, false
	}
	return total, true
}

func ParseListingNav(data []byte) ListingNav {
	p := scanListPage(data, false)
	return p.nav
}

func ParseListingNavText(text string) ListingNav {
	return ParseListingNavBytes([]byte(text))
}

// parseListingNavBytes reads the site's seven navigation assignments directly
// from the script buffer. This avoids copying the whole script to a string and
// running seven regexp passes just to extract small scalar values.
func ParseListingNavBytes(data []byte) ListingNav {
	nav := ListingNav{
		Prev:    cursorFromURL(string(listingNavString(data, "var prevurl=\""))),
		Next:    cursorFromURL(string(listingNavString(data, "var nexturl=\""))),
		MinDate: string(listingNavString(data, "var mindate=\"")),
		MaxDate: string(listingNavString(data, "var maxdate=\"")),
	}
	nav.RangeMin = listingNavInt(data, "var rangemin=")
	nav.RangeMax = listingNavInt(data, "var rangemax=")
	nav.RangeSpan = listingNavInt(data, "var rangespan=")
	return nav
}

func listingNavValue(data []byte, assignment string) []byte {
	start := bytes.Index(data, []byte(assignment))
	if start < 0 {
		return nil
	}
	return data[start+len(assignment):]
}

func listingNavString(data []byte, assignment string) []byte {
	value := listingNavValue(data, assignment)
	if end := bytes.IndexByte(value, '"'); end >= 0 {
		return value[:end]
	}
	return nil
}

func listingNavInt(data []byte, assignment string) int {
	value := listingNavValue(data, assignment)
	end := 0
	for end < len(value) && value[end] >= '0' && value[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0
	}
	n, _ := strconv.Atoi(string(value[:end]))
	return n
}

func ExtractNextURL(data []byte) string {
	p := scanListPage(data, false)
	return p.nextURL
}
